package remotehost

// controller.go：把「用户开关 + remote.json 状态 + Manager 生命周期」连起来。
//
// 为什么需要这一层：Manager 只管进程内资源，而「手机访问是否开启」这个
// 事实存在 remote.json 里（跨进程存活）。桌面启动时要读它、用户切开关时
// 要写它、capability 轮换后要重启隧道——这三件事都需要同一把锁去协调
// 文件与运行时，否则会出现「开关显示开着但隧道没连」的不一致。

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/buildinfo"
	"liyp.cc/cofellow/internal/remote"
	"liyp.cc/cofellow/internal/webapi"
)

// Controller 协调 remote.State 与 Manager。
type Controller struct {
	mounted webapi.Mounted
	// staticDir / workspacePath 透传给 Manager。
	staticDir     string
	workspacePath string

	mu      sync.Mutex
	mgr     *Manager
	state   remote.State
	baseURL string
	logf    func(format string, args ...any)
	// lastTouch 是上次把「最后活跃」落盘的时刻，用于节流。
	//
	// 手机每发一条请求都会触发一次回写，而一个对话页开着 SSE 时
	// 心跳与事件是持续的——不节流就是每条请求一次 fsync。
	lastTouch time.Time
}

// NewController 构造控制器（不启动）。
func NewController(mounted webapi.Mounted, staticDir, workspacePath string, logf func(string, ...any)) *Controller {
	return &Controller{
		mounted:       mounted,
		staticDir:     staticDir,
		workspacePath: workspacePath,
		logf:          logf,
	}
}

// LoadState 读取 remote.json 并保证桌面级 secret 存在。
//
// 返回是否需要落盘（新建了 secret）。首次运行时置 Enabled=false：
// 远控是可选功能，不该在用户没点开的情况下默认对外开端口。
func (c *Controller) LoadState() (remote.State, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	st, err := remote.Load()
	if err != nil {
		return remote.State{}, err
	}
	c.state = st
	return st, nil
}

// State 返回当前内存状态（副本）。
func (c *Controller) State() remote.State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneState(c.state)
}

// SetLANAccess 开启/关闭局域网直连，并按需重启内嵌 web。
//
// 与 SetEnabled 独立：那个开关控制「经网关从外网可达」，这个控制
// 「同一局域网内可达」。两者可以只开一个，也可以都开。
//
// 开启时会自动确保至少有一台设备——没有设备就没有凭据，局域网模式
// 会拒绝一切请求（webapi 强制鉴权）。这与 SetEnabled 的既有行为一致：
// 用户点「开启」期待「现在就能连上」，而不是先手动添加设备。
//
// port 传 0 表示用默认端口；换端口同样会重启监听。
func (c *Controller) SetLANAccess(ctx context.Context, enabled bool, port int) (remote.State, error) {
	c.mu.Lock()
	st := c.state
	if enabled && len(st.Devices) == 0 {
		var err error
		st, _, err = remote.AddDevice(st, "")
		if err != nil {
			c.mu.Unlock()
			return c.state, fmt.Errorf("remotehost: add device: %w", err)
		}
	}
	st.LANAccess = enabled
	if port > 0 {
		st.LANPort = port
	}
	if err := remote.Save(st); err != nil {
		c.mu.Unlock()
		return c.state, fmt.Errorf("remotehost: save state: %w", err)
	}
	c.state = st
	mgr := c.mgr
	c.mu.Unlock()

	// 运行中改了这个设置必须重启：监听地址与鉴权链都是 Start 时定的，
	// 不重启就会出现「开关显示开着、实际没生效」。
	if mgr == nil {
		// 没有 Manager 说明当前什么都没起。只有「本来就靠网关跑着」
		// 时才需要在这里拉起；否则保持「设置已保存、下次开启时生效」。
		if st.Enabled {
			return c.startManager(ctx)
		}
		return c.state, nil
	}
	if _, err := c.stopManager(ctx); err != nil {
		return c.state, err
	}
	return c.startManager(ctx)
}

// SetEnabled 开启/关闭手机访问，并按需启停 Manager。
//
// 开启前必须已有至少一台设备；没有设备时自动生成一台（Label 留空，
// 等手机首次连接后再由手机上报真实名字）。这个行为是有意的：
// 用户点「开启」期待的是「现在就能扫码连上」，而不是先手动「添加设备」。
func (c *Controller) SetEnabled(ctx context.Context, enabled bool) (remote.State, error) {
	c.mu.Lock()
	st := c.state
	if enabled && len(st.Devices) == 0 {
		var err error
		st, _, err = remote.AddDevice(st, "")
		if err != nil {
			c.mu.Unlock()
			return c.state, fmt.Errorf("remotehost: add device: %w", err)
		}
	}
	st.Enabled = enabled
	if enabled && st.Gateway == "" {
		st.Gateway = DefaultGatewayURL
	}
	if err := remote.Save(st); err != nil {
		c.mu.Unlock()
		return c.state, fmt.Errorf("remotehost: save state: %w", err)
	}
	c.state = st
	mgr := c.mgr
	c.mu.Unlock()

	if enabled {
		if mgr == nil {
			return c.startManager(ctx)
		}
		mgr.UpdateGateway(st.Gateway, "", "",
			func() []remote.RegisteredDevice { return registeredFromState(c.State()) })
		return c.state, mgr.RestartTunnel(ctx)
	}
	return c.stopManager(ctx)
}

// RotateDevice 轮换一台设备的 capability 并落盘。
//
// 轮换后必须重启隧道：网关只在收到 register 帧时才更新能力表，
// 不重连的话旧串在网关侧会一直有效，轮换就形同虚设。
func (c *Controller) RotateDevice(ctx context.Context, deviceID string) (remote.State, error) {
	c.mu.Lock()
	st := c.state
	rotated, _, err := remote.RotateDevice(st, deviceID)
	if err != nil {
		c.mu.Unlock()
		return c.state, err
	}
	if err := remote.Save(rotated); err != nil {
		c.mu.Unlock()
		return c.state, fmt.Errorf("remotehost: save state: %w", err)
	}
	c.state = rotated
	mgr := c.mgr
	c.mu.Unlock()

	if mgr != nil {
		mgr.UpdateGateway(rotated.Gateway, "", "",
			func() []remote.RegisteredDevice { return registeredFromState(c.State()) })
		return rotated, mgr.RestartTunnel(ctx)
	}
	return rotated, nil
}

// AddDevice 新增一台待配对的设备，并立刻重启隧道把它声明给网关。
//
// 为什么必须重启隧道：网关的能力表完全来自 register 帧。不发新帧的话，
// 新链接在网关侧根本不存在，手机打开就是 404——比「需要批准」更难理解。
//
// 新设备从「未批准」开始（remote.AddDevice 的契约），所以扫码的手机
// 会先收到 403，桌面上出现「允许」按钮——这正是设备准入想表达的流程。
func (c *Controller) AddDevice(ctx context.Context, label string) (remote.State, remote.Device, error) {
	c.mu.Lock()
	st, dev, err := remote.AddDevice(c.state, label)
	if err != nil {
		c.mu.Unlock()
		return c.state, remote.Device{}, err
	}
	if err := remote.Save(st); err != nil {
		c.mu.Unlock()
		return c.state, remote.Device{}, fmt.Errorf("remotehost: save state: %w", err)
	}
	c.state = st
	mgr := c.mgr
	c.mu.Unlock()

	if mgr != nil {
		mgr.UpdateGateway(st.Gateway, "", "",
			func() []remote.RegisteredDevice { return registeredFromState(c.State()) })
		if err := mgr.RestartTunnel(ctx); err != nil {
			return c.State(), dev, err
		}
	}
	return c.State(), dev, nil
}

// touchDevice 回写一台设备的「最后活跃」。
//
// 由隧道在收到请求时调用（网关把 deviceId 写进了请求帧）。节流到
// lastSeenThrottle：一个开着事件流的对话页每秒都有请求，逐条 fsync
// 没有意义，而「最后活跃」的精度本来就是分钟级展示。
//
// 落盘失败只记日志：这是展示信息，不该让一次手机请求因此失败。
func (c *Controller) touchDevice(deviceID string) {
	if deviceID == "" {
		return
	}
	c.mu.Lock()
	if time.Since(c.lastTouch) < lastSeenThrottle {
		c.mu.Unlock()
		return
	}
	st, err := remote.TouchDevice(c.state, deviceID, time.Now())
	if err != nil {
		// 设备可能刚被吊销：不是错误路径，忽略。
		c.mu.Unlock()
		return
	}
	c.state = st
	c.lastTouch = time.Now()
	c.mu.Unlock()

	if err := remote.Save(st); err != nil && c.logf != nil {
		c.logf("remotehost: save lastSeen: %v", err)
	}
}

// lastSeenThrottle 是「最后活跃」的落盘间隔。
const lastSeenThrottle = 30 * time.Second

// ApproveDevice 批准一台待准入的设备，让它可以使用远控。
// 需要重启隧道：网关的 register 帧是「全量声明」，只有重连才会把
// 这台设备的 Pending 从 true 变成 false。不重启的话，手机会一直
// 收到 403 直到下次隧道自然重连——那可能几小时之后。
//
// from 是网关观察到的客户端地址（可空），仅用于在界面上说明
// 「从哪个网络批准的」，不参与授权判断。
func (c *Controller) ApproveDevice(ctx context.Context, deviceID, from string) (remote.State, error) {
	c.mu.Lock()
	st := c.state
	idx := -1
	for i := range st.Devices {
		if st.Devices[i].DeviceID == deviceID {
			idx = i
			break
		}
	}
	if idx < 0 {
		c.mu.Unlock()
		return c.state, remote.ErrNoDevice
	}
	if st.Devices[idx].IsApproved() {
		// 已经批准过：幂等返回，不重启隧道（避免无谓地打断在用连接）。
		cur := c.state
		c.mu.Unlock()
		return cur, nil
	}
	st.Devices[idx].Approve(from, time.Now())
	if err := remote.Save(st); err != nil {
		c.mu.Unlock()
		return c.state, fmt.Errorf("remotehost: save state: %w", err)
	}
	c.state = st
	mgr := c.mgr
	c.mu.Unlock()

	if mgr != nil {
		mgr.UpdateGateway(st.Gateway, "", "",
			func() []remote.RegisteredDevice { return registeredFromState(c.State()) })
		return st, mgr.RestartTunnel(ctx)
	}
	return st, nil
}

// RemoveDevice 吊销一台设备。
//
// 同样需要重启隧道——否则网关会把已吊销串的请求继续转发。
func (c *Controller) RemoveDevice(ctx context.Context, deviceID string) (remote.State, error) {
	c.mu.Lock()
	st := c.state
	removed, err := remote.RemoveDevice(st, deviceID)
	if err != nil {
		c.mu.Unlock()
		return c.state, err
	}
	if err := remote.Save(removed); err != nil {
		c.mu.Unlock()
		return c.state, fmt.Errorf("remotehost: save state: %w", err)
	}
	c.state = removed
	mgr := c.mgr
	c.mu.Unlock()

	if mgr != nil {
		mgr.UpdateGateway(removed.Gateway, "", "",
			func() []remote.RegisteredDevice { return registeredFromState(c.State()) })
		return removed, mgr.RestartTunnel(ctx)
	}
	return removed, nil
}

// SetDeviceLabel 更新设备展示名（手机首次连接后上报名字用）。
func (c *Controller) SetDeviceLabel(deviceID, label string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.state
	for i := range st.Devices {
		if st.Devices[i].DeviceID == deviceID {
			st.Devices[i].Label = label
			if err := remote.Save(st); err != nil {
				return fmt.Errorf("remotehost: save state: %w", err)
			}
			c.state = st
			return nil
		}
	}
	return fmt.Errorf("%w: %s", remote.ErrNoDevice, deviceID)
}

// LocalURL 返回内嵌 web 的基址（未运行时为空）。
func (c *Controller) LocalURL() string {
	c.mu.Lock()
	mgr := c.mgr
	c.mu.Unlock()
	if mgr == nil {
		return ""
	}
	return mgr.LocalURL()
}

// PairingURL 构造手机扫码用的完整 URL。
//
// 形态与网关一致：`<gateway base>/c/<capability>/`。
// 网关地址默认是从 wss:// 换成 https:// 得到的（同一域名的两个端口不重要，
// Nginx 按路径分流），因此这里只替换 scheme。
func (c *Controller) PairingURL(deviceID string) string {
	c.mu.Lock()
	st := c.state
	c.mu.Unlock()

	dev, ok := findDeviceByID(st, deviceID)
	if !ok {
		return ""
	}
	base := httpBaseFromGateway(st.Gateway)
	if base == "" {
		return ""
	}
	return base + "/c/" + dev.Capability + "/"
}

// startManager 启动 Manager 并记录它。
func (c *Controller) startManager(_ context.Context) (remote.State, error) {
	c.mu.Lock()
	st := c.state
	c.mu.Unlock()

	mgr := New(Config{
		Mounted:       c.mounted,
		StaticDir:     c.staticDir,
		WorkspacePath: c.workspacePath,
		GatewayURL:    st.Gateway,
		Devices:       func() []remote.RegisteredDevice { return registeredFromState(c.state) },
		OnDeviceSeen:  c.touchDevice,
		Logf:          c.logf,
		// 局域网开关与设备表：开启时 webapi 会挂 capability 鉴权，
		// 设备表按值函数传入，界面上点「允许」立刻生效。
		LANAccess: st.LANAccess,
		LANPort:   st.LANPort,
		DevAuth:   func() []remote.Device { return c.State().Devices },
	})

	url, err := mgr.Start()
	if err != nil {
		return c.state, err
	}

	c.mu.Lock()
	c.mgr = mgr
	c.baseURL = url
	c.mu.Unlock()
	return c.state, nil
}

// stopManager 停掉 Manager。
func (c *Controller) stopManager(ctx context.Context) (remote.State, error) {
	c.mu.Lock()
	mgr := c.mgr
	c.mgr = nil
	c.baseURL = ""
	c.mu.Unlock()
	if mgr == nil {
		return c.State(), nil
	}

	shutdownCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return c.State(), mgr.Stop(shutdownCtx)
}

// Shutdown 关闭 Manager（进程退出时调用）。
func (c *Controller) Shutdown(ctx context.Context) error {
	_, err := c.stopManager(ctx)
	return err
}

// cloneState 深拷贝状态：调用方会拿去渲染或被跨协程读取，
// 共享 Devices 切片会让「轮换」与「读取」在无锁情况下互相踩。
func cloneState(st remote.State) remote.State {
	out := st
	if len(st.Devices) > 0 {
		out.Devices = make([]remote.Device, len(st.Devices))
		copy(out.Devices, st.Devices)
	}
	return out
}

// registeredFromState 把设备表转成隧道 register 帧需要的形态。
//
// 包含 capability、世代与准入状态：网关不关心 Label 以外的东西，
// 而 Label 存在只是为了运维展示，不影响授权。
func registeredFromState(st remote.State) []remote.RegisteredDevice {
	out := make([]remote.RegisteredDevice, 0, len(st.Devices))
	for _, d := range st.Devices {
		out = append(out, remote.RegisteredDevice{
			DeviceID:   d.DeviceID,
			Capability: d.Capability,
			Generation: d.Generation,
			Label:      d.Label,
			// 未批准的设备上报 pending，网关据此把请求挡在桌面之外。
			Pending: d.PendingApproval(),
		})
	}
	return out
}

// findDeviceByID 按 DeviceID 查设备。
func findDeviceByID(st remote.State, deviceID string) (remote.Device, bool) {
	for _, d := range st.Devices {
		if d.DeviceID == deviceID {
			return d, true
		}
	}
	return remote.Device{}, false
}

// httpBaseFromGateway 把网关端点换成手机可访问的 HTTP 基址。
//
// 网关与静态页面同域不同路径（`/agent` vs `/c/`），所以只换 scheme：
//
//	wss://host/agent → https://host
//	ws://host/agent  → http://host
//	https://host/agent → https://host   （用户可能直接填 HTTP 形式）
//	http://host/agent  → http://host
//
// 早期只认 ws/wss，遇到 http:// 就静默返回空串，导致配对 URL 为空、
// 二维码生成失败、界面只显示「二维码不可用」——用户看不出是地址写错了。
func httpBaseFromGateway(gateway string) string {
	for _, p := range []struct{ from, to string }{
		{"wss://", "https://"},
		{"ws://", "http://"},
		{"https://", "https://"},
		{"http://", "http://"},
	} {
		if strings.HasPrefix(gateway, p.from) {
			return p.to + trimAtSlash(gateway[len(p.from):])
		}
	}
	return ""
}

// trimAtSlash 截掉第一个 '/' 之后的部分（含 query）。
func trimAtSlash(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '/' {
			return s[:i]
		}
	}
	return s
}

// DefaultGatewayURL 是首次开启远控时使用的网关端点。
//
// 它来自 internal/buildinfo（可由 ldflags 在打包时注入）。注意这只是**初值**：
// 用户第一次开启远控后地址就写进 remote.json，此后以文件为准，并可在
// 「设置 → 远程设备 → 网关地址」随时修改并即时生效（见 SetGateway）。
//
// 为什么不放 config.json：那个文件会被插件（如 Magpie）与热更新频繁改写，
// 而网关地址需要能精确对应「当前隧道连着谁」，混在一起会让排查变成猜谜。
// remote.json 本就是远控自己的状态文件（设备与凭据），地址放在这里同源。
var DefaultGatewayURL = buildinfo.GatewayURL

// SetGateway 更新网关端点并落盘。运行中的 Manager 会重启隧道。
//
// 输入按 NormalizeGatewayURL 规范化：接受 `example.com`、`https://example.com`
// 这类常见粘贴形式，统一成隧道能拨的 ws/wss。规范化为空串是合法语义
// （不连网关，只保留本机 web）。
//
// 规范化失败时**不落盘**并返回错误、保持原状态：填错地址不该被写进文件，
// 否则下次启动会拿一个坏地址无限重连，而界面只显示「网关离线」。
func (c *Controller) SetGateway(ctx context.Context, gatewayURL string) (remote.State, error) {
	normalized, err := NormalizeGatewayURL(gatewayURL)
	if err != nil {
		return c.State(), err
	}

	c.mu.Lock()
	st := c.state
	st.Gateway = normalized
	if err := remote.Save(st); err != nil {
		c.mu.Unlock()
		return c.state, fmt.Errorf("remotehost: save state: %w", err)
	}
	c.state = st
	mgr := c.mgr
	c.mu.Unlock()

	if mgr != nil {
		mgr.UpdateGateway(st.Gateway, "", "",
			func() []remote.RegisteredDevice { return registeredFromState(c.State()) })
		return st, mgr.RestartTunnel(ctx)
	}
	return st, nil
}

// ResetGateway 把网关端点恢复为构建时注入的默认值（DefaultGatewayURL）。
//
// 「默认」指的是打包者在构建时给的部署地址，而不是「清空」：用户把地址改坏
// 之后想回到的通常是那个可用值，而不是「不连网关」。确实想清空的人可以把
// 输入框留空再保存（SetGateway("")），那条路仍然保留。
//
// 复用 SetGateway 而不是另写一遍落盘与重启：重置在这套语义里就是「用默认值
// 做一次普通保存」，两者的持久化、隧道重启、二维码失效必须完全一致；
// 分成两条路径迟早会走偏。SetGateway 会顺带规范化 DefaultGatewayURL——
// 打包者用 `make app GATEWAY_URL=域名` 只填域名时也能拨得通。
func (c *Controller) ResetGateway(ctx context.Context) (remote.State, error) {
	return c.SetGateway(ctx, DefaultGatewayURL)
}
