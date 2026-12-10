// Package remotehost 是「桌面内嵌 Web 服务 + 连网关」的生命周期管理器。
//
// 它把三件需要协同的事收在一处：
//
//  1. 在回环上以**随机端口**起 internal/webapi（避免 5735 被占用，也避免多个
//     桌面实例抢同一端口）；
//  2. 把本地地址写进 ~/.cofellow/endpoint.json，供其他组件（未来的 CLI、
//     调试工具）发现；
//  3. 起 internal/remote.TunnelClient 出站连网关，把手机请求带进来。
//
// 为什么不把这三件事摊在 cmd/app 里：它们有明确的生命周期耦合
// （web 必须先起来，隧道才能转发；关掉隧道后 web 应继续留给本机浏览器用），
// 而且需要可测试（cmd/app 是 main 包，测不了）。收进一个包之后，
// 「手机访问」开关就是 Start/Stop 两个幂等方法，UI 侧接线只剩一行。
package remotehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/remote"
	"liyp.cc/cofellow/internal/webapi"
)

// EndpointFileName 是本地地址发现文件，位于 AppHome 下。
const EndpointFileName = "endpoint.json"

// Endpoint 是 endpoint.json 的内容。
//
// 只写回环地址与端口，**不写 capability**：这个文件是给本机调试工具用的，
// 而 capability 属于手机凭据，混进来会扩大暴露面（0600 只管住其他账号，
// 管不住用户自己误传文件）。
type Endpoint struct {
	// Addr 是 web 服务监听的完整地址（127.0.0.1:PORT）。
	Addr string `json:"addr"`
	// BaseURL 是可直接访问的基址（http://127.0.0.1:PORT）。
	BaseURL string `json:"baseUrl"`
	// PID 是写入时刻的进程号，便于排查「哪个进程占着这个文件」。
	PID int `json:"pid"`
	// StartedAt 是启动时间。
	StartedAt time.Time `json:"startedAt"`
}

// Config 是 Manager 的启动参数。
type Config struct {
	// Mounted 是宿主已有的内核设施（Runtime / Service / Broker）。
	// 必填——见 internal/webapi.Mounted 的说明：桌面已经有一份，
	// 再建一份会让手机和桌面活在不同的会话世界里。
	Mounted webapi.Mounted
	// StaticDir 可选：外部前端构建产物目录。
	StaticDir string
	// WorkspacePath 是默认工作区（给终端与新建会话用）。
	WorkspacePath string

	// GatewayURL 是网关控制端点（wss://…/agent）。为空表示「只起本地 web，
	// 不连网关」——这对应「手机访问」关闭但用户仍想在本机浏览器调试的状态。
	GatewayURL string
	// InstanceID 是本机对网关上报的稳定标识（不参与授权）。
	//
	// 空了也能连——网关接受任何值。但填上它能让运维侧区分多台桌面，
	// 并让同一桌面重连时网关先摘掉旧连接的索引。默认用机器名。
	InstanceID string
	// Label 是人读名称，可空。
	Label string
	// PairingCode 返回当前配对码（网关路由键 + 内嵌 web 的接入凭据）。
	// 每次隧道重连都会重新调用，因此重置配对码后的新码自动生效。
	PairingCode func() string
	// Devices 返回设备白名单（鉴权用）。取值函数而非快照：点「允许」后立刻生效。
	Devices func() []remote.Device
	// Register upsert 一台设备身份并返回更新后的条目（鉴权时调用）。
	// 新设备写入并落盘（出现在桌面「待批准」列表），老设备刷新描述。
	Register func(info remote.DeviceInfo) remote.Device

	// Logf 可注入日志；nil 时用 log.Printf。
	Logf func(format string, args ...any)

	// LANAccess 控制是否允许局域网访问内嵌 web。
	//
	// 关闭（默认）时只监听 127.0.0.1：局域网连不到这个端口。
	// 但无论开关如何，内嵌 web 都**强制**挂配对码 + 设备白名单鉴权：
	// 经隧道转发进来的手机请求来自回环，单看绑定地址无法与「本机浏览器」区分，
	// 必须靠鉴权闸门的隧道标记来区分。关闭时普通本机浏览器访问凭「本机放行」直接通过。
	LANAccess bool
	// LANPort 是局域网模式下监听的端口。
	//
	// 与回环模式不同，这里**不能**用 0（内核随机分配）：手机要手输
	// `http://ip:端口`，每次都变的端口没法输入。默认 5735。
	LANPort int
}

// Manager 管理内嵌 web 与隧道的生命周期。
//
// 所有导出的方法都可在任意协程调用；Start/Stop 幂等。
type Manager struct {
	cfg Config

	mu      sync.Mutex
	srv     *webapi.Server
	addr    string
	baseURL string
	tunnel  *remote.TunnelClient
	cancel  context.CancelFunc
	running bool
	// agentConnected 由隧道回调写入，供 UI 区分「开着但连不上」。
	agentConnected bool
}

// New 构造管理器（不启动）。
func New(cfg Config) *Manager {
	return &Manager{cfg: cfg}
}

// Start 启动内嵌 web，并在配置了网关时连上隧道。
//
// # 为什么不接收 ctx（这是曾经踩过的坑）
//
// 早期签名是 Start(ctx)。调用方（cmd/app）传的是
// `context.WithTimeout(ctx, 20*time.Second)` 一类**启动超时**，
// 那个 ctx 一路传到 tunnel.Run —— 20 秒后隧道退出，
// 而桌面开关仍显示「已开启」，界面报「网关离线」、网关 healthz 一直是 agents:0。
//
// 现在：隧道绑在 Manager 自己的 ctx 上（startTunnelLocked 内部
// context.Background 派生），只有 Stop / RestartTunnel 能结束它。
// 因此 Start 没有 ctx 可用，也不需要——它做的事（绑端口、写发现文件、
// 起 goroutine）都是同步且极快的，没有需要超时约束的部分。
func (m *Manager) Start() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return m.baseURL, nil
	}

	// 鉴权闸门必须有配对码与设备表：没有它们就无法判断「够不够得到、批没批准」。
	// 在启动时挡住而不是运行时空转，让错误在「点开关」那一刻就暴露出来。
	if m.cfg.PairingCode == nil || m.cfg.Devices == nil || m.cfg.Register == nil {
		return "", fmt.Errorf("remotehost: 远控需要配对码/设备表/注册回调（PairingCode/Devices/Register）")
	}

	host, port, listenAddr := m.bindTargetLocked()

	cfg := webapi.ServerConfig{
		Host:          host,
		Port:          port,
		WorkspacePath: m.cfg.WorkspacePath,
		StaticDir:     m.cfg.StaticDir,
		// 手机端 /api/system 靠这里自动学会「另一条路」：网关 origin 与
		// 局域网 origin。只回 origin，配对码仍由手机自己持有。
		RemoteEndpoints: m.remoteEndpoints,
	}
	// 无论局域网开关如何，内嵌 web 都挂配对码 + 设备白名单鉴权：
	// 经隧道转发进来的手机请求来自回环，只有鉴权闸门能靠隧道标记把它们与
	// 「本机浏览器」区分开。本机浏览器访问凭「本机放行」直接通过，用户无感。
	cfg.Auth = webapi.NewDeviceGate(m.cfg.PairingCode, m.cfg.Devices, m.cfg.Register)

	srv, err := webapi.NewServerWithRuntime(cfg, m.cfg.Mounted)
	if err != nil {
		return "", fmt.Errorf("remotehost: start web: %w", err)
	}

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		if m.cfg.LANAccess {
			return "", fmt.Errorf("remotehost: listen %s（端口可能已被占用，可在设置里换一个）: %w", listenAddr, err)
		}
		return "", fmt.Errorf("remotehost: listen: %w", err)
	}
	addr := ln.Addr().String()

	// 直接 Serve 我们自己的 listener：webapi.Server.Start 会自己 Listen，
	// 那样拿不到「先绑定再算地址」的机会（端口 0 时地址只有绑定后才知道）。
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.logf("remotehost: web serve: %v", err)
		}
	}()
	m.srv = srv
	m.addr = addr
	m.baseURL = "http://" + addr

	if err := writeEndpoint(Endpoint{
		Addr:      addr,
		BaseURL:   m.baseURL,
		PID:       os.Getpid(),
		StartedAt: time.Now().UTC(),
	}); err != nil {
		// 写发现文件失败不算致命：手机侧靠 capability 而不是这个文件。
		m.logf("remotehost: write endpoint file: %v", err)
	}

	// 起隧道。未配置网关时只留下本地 web（本机浏览器可用）。
	m.startTunnelLocked()

	m.running = true
	m.logf("remotehost: web on %s", m.baseURL)
	return m.baseURL, nil
}

// bindTargetLocked 计算监听的地址、端口与 Listen 用的串。调用方必须持有 m.mu。
//
// 两种模式的取舍：
//   - 回环：端口 0 让内核分配。固定 5735 会在多开桌面或与 cmd/web 同时
//     运行时冲突，而手机访问是可选功能，不该因为端口冲突就让用户的桌面起不来。
//   - 局域网：必须固定端口。手机要手输 `http://ip:端口`，随机端口没法输入；
//     端口被占用时给出可操作提示（换端口），而不是让桌面起不来。
func (m *Manager) bindTargetLocked() (host string, port int, listenAddr string) {
	if !m.cfg.LANAccess {
		return "127.0.0.1", 0, "127.0.0.1:0"
	}
	port = m.cfg.LANPort
	if port <= 0 {
		port = webapi.DefaultPort
	}
	// 绑 0.0.0.0 而不是某个具体网卡：用户的 IP 会变（换 WiFi、DHCP），
	// 绑死一张网卡会让「今天能连、明天不能连」变成玄学。
	// 暴露面由 capability 鉴权控制，而不是靠绑定地址。
	return "0.0.0.0", port, fmt.Sprintf("0.0.0.0:%d", port)
}

// startTunnelLocked 启动隧道。调用方必须持有 m.mu。
//
// **ctx 不来自调用方**（见 Start 的注释）：隧道绑在 Manager 自己的
// 取消函数上，只有 Stop / RestartTunnel 会取消它。
//
// 单独成方法而不是内联在 Start 里，是因为它不依赖 web 服务——
// 测试可以只验证「隧道是否活着」，不必拉起整个 Runtime。
func (m *Manager) startTunnelLocked() {
	if m.cfg.GatewayURL == "" {
		return
	}
	inner, cancel := context.WithCancel(context.Background())
	m.cancel = cancel

	tunnel := &remote.TunnelClient{
		GatewayURL: m.cfg.GatewayURL,
		// 用 instanceIDLocked：本方法持有 m.mu，而 instanceID 会再取一次锁
		// ——sync.Mutex 不可重入，直接调用会死锁（曾经真的发生过：
		// 开启远控时界面卡死，因为 Start 持锁后又调了 instanceID）。
		InstanceID:  m.instanceIDLocked(),
		Label:       m.cfg.Label,
		LocalBase:   m.baseURL,
		PairingCode: m.cfg.PairingCode,
		Logf:        m.cfg.Logf,
	}
	tunnel.OnConnState = m.connStateHook(tunnel)
	m.tunnel = tunnel
	go func() {
		if err := tunnel.Run(inner); err != nil {
			m.logf("remotehost: tunnel: %v", err)
		}
	}()
}

// Stop 关闭隧道与内嵌 web，并删除发现文件。幂等。
//
// 顺序：先停隧道再停 web。反过来会让隧道在 web 已关的情况下
// 继续接收请求，每个请求都以 502 结束——手机上看到一串错误。
func (m *Manager) Stop(ctx context.Context) error {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return nil
	}
	cancel := m.cancel
	srv := m.srv
	m.running = false
	m.tunnel = nil
	m.srv = nil
	m.cancel = nil
	// 停掉之后「网关已连上」不再是事实；置 false 让任何残留的
	// 状态读取（面板尚未刷新）也立即转为离线。
	m.agentConnected = false
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	removeEndpoint()

	if srv == nil {
		return nil
	}
	return srv.Stop(ctx)
}

// UpdateGateway 更新隧道相关配置（网关地址、实例标识、配对码提供者）。
//
// 与 RestartTunnel 配合使用：先 UpdateGateway，再 RestartTunnel。
// 分开两个方法而不是合成一个，是因为「只改配置不重连」也是合法状态
// （例如用户刚改完地址但还没点确认）。
func (m *Manager) UpdateGateway(gatewayURL, instanceID, label string, pairingCode func() string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.GatewayURL = gatewayURL
	m.cfg.InstanceID = instanceID
	m.cfg.Label = label
	if pairingCode != nil {
		m.cfg.PairingCode = pairingCode
	}
}

// LocalURL 返回当前内嵌 web 的基址；未运行时为空。
func (m *Manager) LocalURL() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.baseURL
}

// remoteEndpoints 回报远控接入 origin：网关 + 局域网候选地址。
//
// 给内嵌 web 的 /api/system 用：手机端存的是「一台桌面多条地址」，
// 经任意一条路连上后都能在这里学到另一条，DHCP 换 IP 也能自愈。
// 局域网地址按当前网卡实时枚举（不缓存）：手机请求频率很低，而缓存会在
// 切换 WiFi/插网线后短暂给出错误地址。
func (m *Manager) remoteEndpoints() webapi.RemoteEndpoints {
	m.mu.Lock()
	gateway := m.cfg.GatewayURL
	lanEnabled := m.cfg.LANAccess
	port := m.cfg.LANPort
	m.mu.Unlock()

	out := webapi.RemoteEndpoints{
		Gateway:    httpBaseFromGateway(gateway),
		LANEnabled: lanEnabled,
	}
	if !lanEnabled {
		return out
	}
	if port <= 0 {
		port = DefaultLANPort
	}
	for _, addr := range LANIPv4Addrs() {
		out.LAN = append(out.LAN, fmt.Sprintf("http://%s:%d", addr, port))
	}
	return out
}

// connStateHook 是给某条隧道用的连接状态回调。
//
// # 为什么必须按隧道实例区分
//
// RestartTunnel（轮换凭据、改网关地址、批准设备都会调它）先 cancel 旧隧道
// 再起新的。旧隧道的 goroutine 可能晚一拍才退出，它的 `defer setConnected(false)`
// 就会在新隧道已经 `setConnected(true)` 之后到达——一个陈旧的 false 把
// 「已连上」覆盖成「网关离线」，而且之后没有任何事件会把它改回来。
//
// 现场表现就是：手机明明能用（经网关转发），桌面却一直红字「网关离线」。
// 修法是让回调带上身份：只有**当前**这条隧道的状态才作数。
func (m *Manager) connStateHook(tunnel *remote.TunnelClient) func(bool) {
	return func(connected bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.tunnel != tunnel {
			return
		}
		m.agentConnected = connected
	}
}

// AgentConnected 报告网关是否已看到这台桌面。
func (m *Manager) AgentConnected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.agentConnected
}

// Running 报告是否在运行。
func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

// RestartTunnel 用**当前的** cfg 重连隧道，不动 web 服务。
//
// 用途：用户在设置里改了网关地址，或者轮换了 capability。
// 重启整个 web 会打断本机浏览器的连接，没必要。
//
// 注意两点：
//
//  1. 必须读 m.cfg（而不是闭包捕获的旧值）：调用方在改完
//     GatewayURL / PairingCode 后调用本方法，读旧值会让改动不生效。
//  2. 新隧道**不接收调用方的 ctx**（参数只为保持签名一致与将来可能的
//     启动超时；实际用 Manager 自己的取消函数）。用调用方的 ctx 会让
//     隧道随它的短期超时退出，与 Start 里同一个坑。
func (m *Manager) RestartTunnel(_ context.Context) error {
	m.mu.Lock()
	cancel := m.cancel
	base := m.baseURL
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running {
		return nil
	}
	cfg := m.cfg
	if cfg.GatewayURL == "" {
		return nil
	}
	inner, newCancel := context.WithCancel(context.Background())
	m.cancel = newCancel
	t := &remote.TunnelClient{
		GatewayURL:  cfg.GatewayURL,
		InstanceID:  m.instanceIDLocked(),
		Label:       cfg.Label,
		LocalBase:   base,
		PairingCode: cfg.PairingCode,
		Logf:        cfg.Logf,
	}
	t.OnConnState = m.connStateHook(t)
	m.tunnel = t
	go func() {
		if err := t.Run(inner); err != nil {
			m.logf("remotehost: tunnel: %v", err)
		}
	}()
	return nil
}

// instanceIDLocked 是 instanceID 的无锁版本。调用方必须持有 m.mu。
//
// 存在的唯一理由：startTunnelLocked 在持锁状态下需要它。
// 任何在持锁路径里调 instanceID 的代码都会死锁。
func (m *Manager) instanceIDLocked() string {
	if id := m.cfg.InstanceID; id != "" {
		return id
	}
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	return host
}

// instanceID 返回上报给网关的实例标识。
//
// 优先用 cfg 里显式指定的；否则回落到主机名——它足够区分同一用户的多台机器，
// 且不需要用户配置。取不到主机名时留空（网关接受空值）。
func (m *Manager) instanceID() string {
	m.mu.Lock()
	id := m.cfg.InstanceID
	m.mu.Unlock()
	if id != "" {
		return id
	}
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	return host
}

// logf 输出日志。
func (m *Manager) logf(format string, args ...any) {
	if m.cfg.Logf != nil {
		m.cfg.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

// EndpointFilePath 返回 endpoint.json 的绝对路径。
func EndpointFilePath() string {
	return filepath.Join(config.AppHome(), EndpointFileName)
}

// writeEndpoint 原子写 endpoint.json。
//
// 不需要 0600：文件里只有回环地址与端口，没有凭据
// （capability 刻意不写进去，见 Endpoint 的注释）。
func writeEndpoint(ep Endpoint) error {
	path := EndpointFilePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(ep, "", "  ")
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".endpoint-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// removeEndpoint 删除发现文件，但**只在它确实由本进程写入时**。
//
// 桌面重启时旧进程的注销可能晚于新进程的 Start：无条件删除会把
// 新进程刚写好的 endpoint.json 删掉，本机调试工具从此看不到地址
// （现场表现就是「远控明明开着，endpoint.json 却不存在」）。
// Endpoint 里带 PID 正是为了这种归属判断。
func removeEndpoint() {
	path := EndpointFilePath()
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var ep Endpoint
	if json.Unmarshal(data, &ep) == nil && ep.PID != 0 && ep.PID != os.Getpid() {
		return
	}
	_ = os.Remove(path)
}

// WriteEndpointFile 写出 endpoint.json（供独立入口使用）。
//
// 内嵌形态（Manager）内部已经会写；独立入口（cmd/remote）自己管理
// webapi.Server 时也要写，因此把写盘逻辑导出。
func WriteEndpointFile(ep Endpoint) error {
	return writeEndpoint(ep)
}

// RemoveEndpointFile 删除 endpoint.json（供独立入口使用）。
func RemoveEndpointFile() {
	removeEndpoint()
}
