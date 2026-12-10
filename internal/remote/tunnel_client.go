// tunnel_client.go：桌面侧连网关的隧道客户端。
//
// 职责：把「桌面在家用 NAT 后面、网关连不进来」这件事，变成「桌面主动拨出去，
// 然后由网关把请求送进来」。
//
// 这个文件里最需要理解的是**为什么要一条连接承载全部请求**：
// 每台手机、每一条 HTTP 请求都单独开一条 WS 会让网关的连接表爆炸
// （一台手机开着 SSE 时每条轮询都要一条），而桌面上的内嵌 web 服务
// 本来就是并发的——它不需要「一条连接一个请求」。
//
// 因此隧道是**多路复用**的：一条 WS 上跑多个并发请求，靠 ID 关联。
// 桌面侧收到 FrameHTTPRequest 就起一个 goroutine 去打本机 web，
// 把结果拆成 start/chunk/end 三帧回送。
package remote

import (
	"bytes"
	"context"

	"fmt"
	"io"
	"net"
	"net/http"

	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// 桌面侧的连接与心跳常量。
const (
	// tunnelWriteWait 是单次写帧的超时。
	tunnelWriteWait = 10 * time.Second
	// tunnelPongWait 是等待网关 pong 的上限。
	tunnelPongWait = 60 * time.Second
	// tunnelPingPeriod 是主动 ping 间隔（必须小于 pongWait）。
	tunnelPingPeriod = 25 * time.Second
	// tunnelReadyTimeout 是连接建立后等待首帧的时限（这里不需要，
	// 但保留给「网关先发 welcome」的未来扩展）。
	//
	// 重连退避：初始 1s，翻倍到 30s 封顶（与 paseo 的
	// min(30s, 1s × attempt) 同量级）。
	tunnelBackoffMin = 1 * time.Second
	tunnelBackoffMax = 30 * time.Second
)

// TunnelClient 是一条桌面到网关的隧道连接。
type TunnelClient struct {
	// GatewayURL 是桌面控制端点，如 wss://cofellow-gateway.your-domain.example/agent。
	GatewayURL string
	// InstanceID 是本机的稳定标识（不参与授权，只用于运维展示与重连识别）。
	InstanceID string
	// Label 是人读名称（如「liyp 的笔记本」），可空。
	Label string
	// LocalBase 是桌面内嵌 web 的基址，如 http://127.0.0.1:54321。
	LocalBase string
	// PairingCode 返回当前配对码（本桌面与网关之间的路由键）。
	// 每次重连都会重新调用：重置配对码后新码在下一次重连生效。
	PairingCode func() string

	// Logf 可注入日志；nil 时用 log.Printf。
	Logf func(format string, args ...any)
	// OnConnState 可选：连接状态变化时回调（true=已注册，false=断开）。
	// 供 UI 区分「开关开着但网关连不上」与「已连上」。
	OnConnState func(connected bool)

	mu sync.Mutex
	// connected 表示已向网关成功发送 register 帧。
	// 它是「网关知道这台桌面」的近似，不是双向实时确认。
	connected bool
	conn      *websocket.Conn
	writeMu   sync.Mutex
	// inflight 是请求 ID → 取消函数，用于处理 abort 与断开清理。
	inflight map[string]context.CancelFunc
	// client 是打本机 web 的 HTTP 客户端。
	client *http.Client
}

// Run 阻塞运行隧道直到 ctx 取消。
//
// 重连策略：任何连接错误都进入退避重连（1s → 30s 封顶）。
// 不做「致命错误停止重连」的分类：网关重启、网络切换都是常态，
// 而区分它们需要额外的语义（就像 paseo 对 4002/4003 的处理），
// R1 阶段不值得——反正重连本身是无害的。
func (t *TunnelClient) Run(ctx context.Context) error {
	backoff := tunnelBackoffMin
	for {
		if ctx.Err() != nil {
			return nil
		}

		err := t.connectOnce(ctx)
		if ctx.Err() != nil {
			return nil
		}

		t.logf("tunnel: disconnected: %v", err)

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = nextBackoff(backoff)
	}
}

// connectOnce 建立一次连接并运行到断开。
func (t *TunnelClient) connectOnce(ctx context.Context) error {
	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
		// 用 subprotocol 带凭据：浏览器 WS 不能设 header，这里虽然能用 header，
		// 但统一走 subprotocol 让桌面端与手机端行为一致，也更容易排查。
		// 不再携带任何凭据：网关是哑路由器，授权完全由 capability 承担
		// （见 internal/gateway/auth.go 的说明）。
		// 这里仍用 Dialer 而不是裸 Dial，是为了保留 HandshakeTimeout。
	}

	conn, _, err := dialer.DialContext(ctx, t.GatewayURL, nil)
	if err != nil {
		return fmt.Errorf("dial %s: %w", t.GatewayURL, err)
	}

	// ctx 的取消必须能关掉**已经建立**的连接。
	//
	// DialContext 的 ctx 只管握手：握手成功之后再 cancel 不会关闭 socket，
	// 下面的 ReadMessage 会一直阻塞到读超时。表现是 Stop/RestartTunnel 之后
	// 隧道仍在转发（甚至还在给 UI 回写连接状态），而网关侧已经换了一条新连接
	// ——「网关明明连着，界面却报离线」正是由此而来。
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClose()

	t.mu.Lock()
	t.conn = conn
	t.inflight = make(map[string]context.CancelFunc)
	t.mu.Unlock()
	defer t.closeConn()

	// 首帧必须是 register。它只声明一条配对码：网关按码路由，
	// 不再关心设备（设备白名单在桌面内嵌 web 那层校验）。
	code := ""
	if t.PairingCode != nil {
		code = t.PairingCode()
	}
	if err := t.sendTunnel(TunnelFrame{
		Type:        FrameRegister,
		PairingCode: code,
		InstanceID:  t.InstanceID,
		Label:       t.Label,
	}); err != nil {
		return fmt.Errorf("send register: %w", err)
	}
	t.logf("tunnel: registered pairing code")

	// 心跳与读取并行：写 ping 与读帧不能互相阻塞。
	pingCtx, stopPing := context.WithCancel(ctx)
	defer stopPing()
	go t.pingLoop(pingCtx, conn)

	t.setConnected(true)
	defer t.setConnected(false)

	conn.SetReadLimit(8 << 20)
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(tunnelPongWait))
	})
	_ = conn.SetReadDeadline(time.Now().Add(tunnelPongWait))

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		frame, err := DecodeTunnelFrame(data)
		if err != nil {
			t.logf("tunnel: bad frame: %v", err)
			continue
		}
		switch frame.Type {
		case FrameHTTPRequest:
			go t.handleRequest(frame)
		case FrameHTTPAbort:
			t.abort(frame.ID)
		default:
			t.logf("tunnel: unexpected frame %q from gateway", frame.Type)
		}
	}
}

// setConnected 记录连接状态并在变化时回调。
func (t *TunnelClient) setConnected(connected bool) {
	t.mu.Lock()
	if t.connected == connected {
		t.mu.Unlock()
		return
	}
	t.connected = connected
	hook := t.OnConnState
	t.mu.Unlock()
	if hook != nil {
		hook(connected)
	}
}

// Connected 报告当前是否已向网关注册成功。
func (t *TunnelClient) Connected() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.connected
}

// closeConn 关闭连接并取消全部在途请求。
//
// 必须取消：连接断了之后那些 goroutine 还在打本机 web，
// 它们的结果也送不回去了——留着只是白占资源与拖慢重连。
func (t *TunnelClient) closeConn() {
	t.mu.Lock()
	conn := t.conn
	cancels := t.inflight
	t.conn = nil
	t.inflight = nil
	t.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
}

// pingLoop 主动 ping 网关。
func (t *TunnelClient) pingLoop(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(tunnelPingPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := t.writePing(conn); err != nil {
				return
			}
		}
	}
}

// writePing 写一条 WS ping。
func (t *TunnelClient) writePing(conn *websocket.Conn) error {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(tunnelWriteWait))
	return conn.WriteMessage(websocket.PingMessage, nil)
}

// sendTunnel 发送一条隧道帧。
func (t *TunnelClient) sendTunnel(frame TunnelFrame) error {
	data, err := EncodeTunnelFrame(frame)
	if err != nil {
		return err
	}

	t.mu.Lock()
	conn := t.conn
	t.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("tunnel: not connected")
	}

	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(tunnelWriteWait))
	return conn.WriteMessage(websocket.TextMessage, data)
}

// handleRequest 把一条请求转发给本机内嵌 web，并流式回送响应。
func (t *TunnelClient) handleRequest(frame TunnelFrame) {
	ctx, cancel := context.WithCancel(context.Background())

	t.mu.Lock()
	if t.inflight == nil {
		t.mu.Unlock()
		cancel()
		return
	}
	t.inflight[frame.ID] = cancel
	t.mu.Unlock()

	defer func() {
		t.mu.Lock()
		if t.inflight != nil {
			delete(t.inflight, frame.ID)
		}
		t.mu.Unlock()
		cancel()
	}()

	body := bytes.NewReader(frame.Body)
	req, err := http.NewRequestWithContext(ctx, frame.Method, t.localURL(frame.Path), body)
	if err != nil {
		t.sendError(frame.ID, err)
		return
	}
	// 逐跳头不转发：Connection / Upgrade 等由各自的连接层管理。
	for k, vv := range http.Header(frame.Headers) {
		switch http.CanonicalHeaderKey(k) {
		case "Connection", "Keep-Alive", "Upgrade", "Transfer-Encoding",
			"Proxy-Authenticate", "Proxy-Authorization":
			continue
		}
		for _, v := range vv {
			req.Header.Add(k, v)
		}
	}

	// 盖上「经隧道」标记，并把配对码交给桌面侧的内嵌 web。
	//
	// 内嵌 web 只监听回环，隧道转发一律来自 127.0.0.1——单看对端地址无法区分
	// 「本机浏览器（免鉴权）」与「经隧道进来的手机（必须鉴权）」。这个头让
	// webapi 把隧道流量当作「远程」，与绑定在局域网上的外部请求一视同仁。
	//
	// 配对码：网关已经在它那层用它路由，但为让桌面侧鉴权统一走「从路径/头取码」
	// 的逻辑（局域网模式同样如此），这里显式转交。设备身份头（Device-Id/Name/Kind）
	// 由网关原样保留在 Headers 里，桌面侧据此登记与放行。
	req.Header.Set(ViaTunnelHeader, "1")
	if t.PairingCode != nil {
		if code := t.PairingCode(); code != "" {
			req.Header.Set(PairingCodeHeader, code)
		}
	}
	// 隧道来自回环，给一个可展示的来源占位（网关侧真正的外网地址在转发头里）。
	if req.Header.Get("X-Forwarded-For") != "" {
		req.Header.Set("X-CoFellow-Remote-Addr", req.Header.Get("X-Forwarded-For"))
	}

	resp, err := t.httpClient().Do(req)
	if err != nil {
		t.sendError(frame.ID, err)
		return
	}
	defer resp.Body.Close()

	// 先送响应头：SSE 靠这一步才能让手机立刻看到「连接已建立」。
	if err := t.sendTunnel(TunnelFrame{
		Type:    FrameHTTPResponseStart,
		ID:      frame.ID,
		Status:  resp.StatusCode,
		Headers: resp.Header,
	}); err != nil {
		return
	}

	// 逐块转发正文。用 32 KiB 而不是默认缓冲的原因：
	// SSE 的每条事件通常很小，过大缓冲会把多个事件攒在一起，
	// 手机侧看起来就是「一次蹦出一大段」而不是流式。
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if err := t.sendTunnel(TunnelFrame{
				Type:  FrameHTTPResponseChunk,
				ID:    frame.ID,
				Chunk: buf[:n],
			}); err != nil {
				return
			}
		}
		if err == io.EOF {
			_ = t.sendTunnel(TunnelFrame{Type: FrameHTTPResponseEnd, ID: frame.ID})
			return
		}
		if err != nil {
			if ctx.Err() != nil {
				return // 被 abort 取消，不算错误
			}
			t.sendError(frame.ID, err)
			return
		}
	}
}

// abort 取消一条在途请求。
func (t *TunnelClient) abort(id string) {
	t.mu.Lock()
	cancel := t.inflight[id]
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// sendError 回送一条不可产生响应的错误。
func (t *TunnelClient) sendError(id string, err error) {
	_ = t.sendTunnel(TunnelFrame{
		Type:  FrameHTTPResponseError,
		ID:    id,
		Error: err.Error(),
	})
}

// localURL 把桌面侧路径拼成本机内嵌 web 的绝对地址。
//
// LocalBase 是 http://127.0.0.1:PORT 形式；path 里可能带 query
// （网关把 RawQuery 拼回了 Path）。这里直接字符串拼接：
// 网关传来的 Path 已经是「已编码的原始路径 + 原始 query」，
// 再交给 url.Parse 反而会把 %2F 之类的转义再解析一遍，导致语义变化。
func (t *TunnelClient) localURL(path string) string {
	base := strings.TrimSuffix(t.LocalBase, "/")
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return base + path
}

// httpClient 返回打本机的客户端（惰性构造一次）。
func (t *TunnelClient) httpClient() *http.Client {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.client == nil {
		t.client = &http.Client{
			Transport: &http.Transport{
				// 本机回环不需要代理，也不该走系统代理设置。
				Proxy: nil,
				DialContext: (&net.Dialer{
					Timeout:   5 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				MaxIdleConns:        32,
				MaxIdleConnsPerHost: 16,
				IdleConnTimeout:     60 * time.Second,
				// 不设 ResponseHeaderTimeout：SSE 的首字节可能很久才来
				// （例如 Agent 正在思考），超时由网关那一层控制。
			},
			// 不设 Timeout：它是「整个请求+正文读完」的上限，
			// 对 SSE 等于把长连接掐断。逐请求的取消靠 ctx。
		}
	}
	return t.client
}

// logf 输出日志。
func (t *TunnelClient) logf(format string, args ...any) {
	if t.Logf != nil {
		t.Logf(format, args...)
	}
}

// nextBackoff 计算下一次重连退避（翻倍，封顶 30s）。
func nextBackoff(cur time.Duration) time.Duration {
	next := cur * 2
	if next > tunnelBackoffMax {
		next = tunnelBackoffMax
	}
	return next
}
