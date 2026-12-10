// Package gateway 是手机远控的中继：把手机的请求配对转发给桌面。
//
// 它刻意**不懂业务**——不解析 REST、SSE、TurnEvent，也不缓存会话数据。
// 这一点抄自 paseo 的 relay 设计（packages/server/src/server/relay-transport.ts）：
// 中继只认「哪条连接属于哪台桌面」，业务协议演进时它永远不需要改。
//
// # 为什么是「桌面出站」而不是「网关拨入」
//
// 桌面在家用 NAT 后面，网关**无法主动连它**。所以桌面必须出站拨到网关，
// 网关再把手机的请求送进这条已建立的连接。这是本包所有设计的起点。
//
// # 连接模型
//
//	/agent               桌面控制连接（每台桌面一条，长期保持）
//	/c/{cap}/ws          手机 WebSocket 连接（由隧道承载）
//	/c/{cap}/…           手机 HTTP 请求（由隧道承载，含 SSE 长连接）
//
// 桌面连接上跑的是 internal/remote.TunnelFrame 协议：桌面注册设备能力后，
// 网关按 capability 把请求帧发给对应桌面，桌面回送响应帧。
//
// # 为什么 HTTP 也要走隧道而不是直接反代
//
// 网关根本到达不了桌面的内嵌 web 服务——那台机器在 NAT 后面。
// 隧道里的 http.request / http.response.* 帧代替了 TCP 反代。
package gateway

import (
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"liyp.cc/cofellow/internal/remote"
)

// 常量取自 paseo 的 relay-transport（在产线验证过的量级）。
const (
	// writeWait 是单次写操作的超时。
	writeWait = 10 * time.Second
	// pongWait 是等待对端 pong 的上限；配套 ping 间隔必须小于它。
	pongWait = 60 * time.Second
	// pingPeriod 是主动 ping 的间隔（必须小于 pongWait，否则会误判）。
	pingPeriod = 25 * time.Second
	// maxFrameBytes 是单条隧道帧的上限。
	// 手机上传附件是主要压力来源；4 MiB 覆盖常见图片，
	// 更大的走 web 端自己的分片上传（那边限制 32 MiB）。
	maxFrameBytes = 4 << 20
	// agentReadyTimeout 是桌面连接建立后等待 register 帧的时限。
	agentReadyTimeout = 10 * time.Second
	// phoneIdleTimeout 是手机连接的空闲上限。比桌面宽——
	// 手机弱网比固网更容易出现短暂静默。
	phoneIdleTimeout = 90 * time.Second
)

// Server 是网关的运行时。
type Server struct {
	// mu 保护 agents / pending。
	mu sync.RWMutex
	// pending 是请求 ID → 等待中的响应通道。
	pending map[string]*pendingRequest
	// live 是当前已注册的桌面连接集合，供运维接口统计「几台桌面在线」。
	//
	// 不用 instanceID 做键的原因：同机多实例（开发时的两个进程、
	// 同一台机器上的两个工作区）会共用主机名，按 ID 去重会把它们
	// 当成「同一台重连」而互相顶掉——那是真实存在的场景，
	// 也是多桌面支持的核心用例。
	live map[*agentConn]struct{}
	// routes 是 pairingCode → 桌面连接（路由用，热路径）。
	routes map[string]*agentConn

	upgrader websocket.Upgrader
	// logf 可注入，便于测试静默。
	logf func(format string, args ...any)
}

// agentConn 是一台桌面的连接状态。
type agentConn struct {
	conn *websocket.Conn
	// instanceID 是桌面自己上报的稳定标识（通常是机器名或随机串）。
	//
	// 它只用于运维展示与「同一桌面重连」的识别，**不参与授权**：
	// 任何值都被接受，因为授权完全由 capability 承担（见 auth.go）。
	instanceID string
	// label 是桌面上报的人读名称（如「liyp 的 MacBook」）。
	label string

	mu sync.RWMutex
	// pairingCode 是本桌面声明的配对码（路由键）。空表示尚未 register。
	// 网关只按它路由：`/c/<code>/` 的请求发给声明了该码的那条连接。
	pairingCode string
	// ready 在收到首个 register 帧后置真。
	// 未 ready 的桌面上不派发任何请求——否则会拿空路由匹配，全部 404，
	// 表现为「手机连上了但什么都不能做」，比直接报错更难排查。
	ready bool
	// writeMu 串行化对 conn 的写操作（gorilla 不允许并发写）。
	writeMu sync.Mutex
}

// pendingRequest 是一条在途请求的响应通道。
type pendingRequest struct {
	ch chan remote.TunnelFrame
	// pairingCode 记录它属于哪台桌面，用于取消时定位。
	pairingCode string
}

// NewServer 构造网关实例。
func NewServer() *Server {
	return &Server{
		pending: make(map[string]*pendingRequest),
		live:    make(map[*agentConn]struct{}),
		routes:  make(map[string]*agentConn),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			CheckOrigin:     func(*http.Request) bool { return true },
		},
		logf: log.Printf,
	}
}

// RegisterRoutes 把网关端点挂到 mux 上。
//
// 用标准库 ServeMux 的路径模式（Go 1.22+）而不是第三方路由：
// 端点只有四个，标准库的通配符匹配已经够用。
func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/agent", s.handleAgent)
	mux.HandleFunc("/c/{cap}/ws", s.handlePhoneWS)
	mux.HandleFunc("/c/{cap}/", s.handlePhoneHTTP)
	mux.HandleFunc("/healthz", s.handleHealth)
}

// handleHealth 是运维探针，不暴露任何凭据信息。
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	agents := 0
	for a := range s.live {
		a.mu.RLock()
		if a.ready {
			agents++
		}
		a.mu.RUnlock()
	}
	routes := len(s.routes)
	s.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"ok":true,"agents":%d,"routes":%d}`, agents, routes)
}

// handleAgent 是桌面出站连接的入口。
//
// 鉴权模型：网关是**哑路由器**，register 帧声明的配对码就是路由键，不做
// 额外校验。冒充桌面只有一种收益——声明一个别人持有的配对码，从而截获
// 发往那台桌面的请求；但要做到这点必须先知道那条码，而知道码本身就等于
// 掌握了那台桌面的接入权（见 internal/gateway/auth.go）。链路的保密性由
// TLS（wss）保证。设备级授权不在这里——它在桌面内嵌 web 的设备白名单里。
func (s *Server) handleAgent(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.logf("gateway: agent upgrade: %v", err)
		return
	}
	defer conn.Close()

	conn.SetReadLimit(maxFrameBytes)
	ac := &agentConn{conn: conn}

	// 先等 register：没有配对码的桌面无法服务任何请求。
	_ = conn.SetReadDeadline(time.Now().Add(agentReadyTimeout))
	_, data, err := conn.ReadMessage()
	if err != nil {
		s.logf("gateway: agent read register: %v", err)
		return
	}
	frame, err := remote.DecodeTunnelFrame(data)
	if err != nil || frame.Type != remote.FrameRegister {
		s.logf("gateway: agent first frame must be register: %v", err)
		return
	}

	_ = conn.SetReadDeadline(time.Time{})
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(pongWait))
	})

	ac.instanceID = frame.InstanceID
	ac.label = frame.Label
	s.applyRegister(ac, frame.PairingCode)
	s.logf("gateway: agent %q registered routing", ac.describe())

	defer s.dropAgent(ac)
	go s.agentPingLoop(ac)
	s.agentReadLoop(ac)
}

// describe 返回桌面的可读标识，供日志用。
//
// 日志里**不能**出现配对码：它是等价于桌面接入权的凭据，
// 而网关日志通常会被收集到集中式日志系统。
func (ac *agentConn) describe() string {
	switch {
	case ac.label != "" && ac.instanceID != "":
		return ac.label + " (" + ac.instanceID + ")"
	case ac.label != "":
		return ac.label
	case ac.instanceID != "":
		return ac.instanceID
	default:
		return "unnamed"
	}
}

// applyRegister 用 register 帧更新桌面的配对码与全局路由索引。
//
// 两台桌面声明同一配对码时**后注册者接管**：这对应「同一台机器上重启桌面」，
// 也覆盖「同一条码被复制到另一台机器」的误用——真发生了也是明确的一方接管，
// 不会两边轮流抢请求。
//
// 重置配对码语义：register 帧总是全量声明当前码，旧码在这一帧到达的瞬间
// 从索引里消失，不需要额外踢连接动作。
func (s *Server) applyRegister(ac *agentConn, pairingCode string) {
	ac.mu.Lock()
	ac.pairingCode = pairingCode
	ac.ready = true
	ac.mu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()

	s.live[ac] = struct{}{}

	// 接管语义按 **配对码** 而不是按实例标识：同一条码被新连接声明时，
	// 新连接接管。不用 instanceID 去重的原因见 Server.live 的注释：
	// 同机多实例会共用主机名，按 ID 去重会把它们互相顶掉。
	if pairingCode != "" {
		s.routes[pairingCode] = ac
	}
}

// dropAgent 清理一台桌面断开后的索引。
//
// 只删**指向自己**的条目：若同一 capability 已被新连接接管，
// 不能因为旧连接断开就把新连接从索引里删掉（paseo 文档里
// 「旧连接异步 close 不得移除新 owner」那条不变量的同一条要求）。
func (s *Server) dropAgent(ac *agentConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.detachLocked(ac)
}

// detachLocked 把 ac 从两张索引里摘掉。调用方必须持有 s.mu。
func (s *Server) detachLocked(ac *agentConn) {
	for code, owner := range s.routes {
		if owner == ac {
			delete(s.routes, code)
		}
	}
	delete(s.live, ac)
	ac.mu.Lock()
	ac.ready = false
	ac.mu.Unlock()
}

// agentReadLoop 读取桌面发来的响应帧，分派给等待中的请求。
func (s *Server) agentReadLoop(ac *agentConn) {
	for {
		_, data, err := ac.conn.ReadMessage()
		if err != nil {
			return
		}
		frame, err := remote.DecodeTunnelFrame(data)
		if err != nil {
			s.logf("gateway: agent frame: %v", err)
			continue
		}
		switch frame.Type {
		case remote.FrameHTTPResponseStart, remote.FrameHTTPResponseChunk,
			remote.FrameHTTPResponseEnd, remote.FrameHTTPResponseError:
			s.deliver(frame)
		default:
			// 桌面不该发请求类帧；忽略但不中断连接（可能是未来版本的前向帧）。
			s.logf("gateway: agent sent unexpected frame %q", frame.Type)
		}
	}
}

// agentPingLoop 主动 ping 桌面，用于发现半开连接。
//
// 没有它的话，家用网络的路由器静默丢包时 conn 永远不会报错，
// 网关会一直把请求发进一条死连接——手机侧表现为「永远转圈」。
func (s *Server) agentPingLoop(ac *agentConn) {
	ticker := time.NewTicker(pingPeriod)
	defer ticker.Stop()
	for range ticker.C {
		ac.writeMu.Lock()
		_ = ac.conn.SetWriteDeadline(time.Now().Add(writeWait))
		err := ac.conn.WriteMessage(websocket.PingMessage, nil)
		ac.writeMu.Unlock()
		if err != nil {
			// 必须主动关闭：只 return 的话 agentReadLoop 仍阻塞在 ReadMessage 上，
			// 这条死连接会被 live/caps 索引一直引用——手机请求全部打到它上面超时。
			_ = ac.conn.Close()
			return
		}
	}
}

// deliver 把一条响应帧投给等待中的请求。
//
// 用非阻塞发送 + 丢弃：等待方若已经因超时/取消离开，通道无人读，
// 阻塞会让整个 agentReadLoop 停住，连带这台桌面的其它请求全部卡死。
func (s *Server) deliver(frame remote.TunnelFrame) {
	s.mu.RLock()
	p, ok := s.pending[frame.ID]
	s.mu.RUnlock()
	if !ok {
		return
	}
	select {
	case p.ch <- frame:
	default:
	}
}

// sendToAgent 把一条请求帧写给桌面。
func (ac *agentConn) send(frame remote.TunnelFrame) error {
	data, err := remote.EncodeTunnelFrame(frame)
	if err != nil {
		return err
	}
	ac.writeMu.Lock()
	defer ac.writeMu.Unlock()
	_ = ac.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return ac.conn.WriteMessage(websocket.TextMessage, data)
}

// lookupAgent 按配对码找到在线、已注册的桌面连接。
//
// 网关只看「哪条连接声明了这条码」，不判断设备是否被批准——设备白名单在
// 桌面内嵌 web 那层校验（见 internal/webapi 的鉴权中间件）。因此这里只有
// 「找得到 / 找不到」两种结果，没有「待批准」这一态。
func (s *Server) lookupAgent(pairingCode string) (*agentConn, bool) {
	if !remote.ValidPairingCode(pairingCode) {
		// 先做格式筛查：不对每条垃圾请求都去查表，
		// 也避免把明显非法的超长路径写进日志。
		return nil, false
	}
	s.mu.RLock()
	ac, ok := s.routes[pairingCode]
	s.mu.RUnlock()
	if !ok {
		return nil, false
	}
	ac.mu.RLock()
	ready := ac.ready
	ac.mu.RUnlock()
	if !ready {
		return nil, false
	}
	return ac, true
}

// newRequestID 生成一个请求关联键。
//
// 不用 crypto/rand 的原因：它只用于本次连接内的配对，
// 不需要不可预测性；用单调整数能让日志更易读，也避免额外的随机开销。
var requestSeq struct {
	sync.Mutex
	n uint64
}

func newRequestID() string {
	requestSeq.Lock()
	requestSeq.n++
	n := requestSeq.n
	requestSeq.Unlock()
	return fmt.Sprintf("r%d", n)
}
