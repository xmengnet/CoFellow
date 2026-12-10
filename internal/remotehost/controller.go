package remotehost

// controller.go：把「用户开关 + remote.json 状态 + Manager 生命周期」连起来。
//
// 为什么需要这一层：Manager 只管进程内资源，而「远控是否开启」「配对码是什么」
// 「哪些设备被批准」这些事实存在 remote.json 里（跨进程存活）。桌面启动时读它、
// 用户切开关时写它、批准/吊销/重置配对码后要落盘并让隧道重连——这些都需要同一
// 把锁去协调文件与运行时，否则会出现「开关显示开着但隧道没连」的不一致。
//
// # 一码多设备的职责划分
//
//   - 配对码（State.PairingCode）：所有设备共用，网关按它路由、内嵌 web 按它鉴权。
//   - 设备白名单（State.Devices）：按客户端上报的 deviceId 维护，逐台批准/吊销。
//
// 鉴权发生在内嵌 web 那层（webapi.DeviceGate），它回调本控制器的 Register 与
// Devices 来 upsert 设备、读取批准状态。网关不判断设备，只搬字节。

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

// LoadState 读取 remote.json 并保证配对码存在。
//
// 首次运行时置 Enabled=false：远控是可选功能，不该在用户没点开的情况下
// 默认对外开端口。配对码在开关打开或首次访问时才确保存在（见 ensureCode）。
func (c *Controller) LoadState() (remote.State, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	st, err := remote.Load()
	if err != nil {
		return remote.State{}, err
	}
	// 旧数据/首次运行可能没有配对码：在这里补一条并落盘，保证后续 UI 有码可展示。
	if changed := c.ensureCodeLocked(&st); changed {
		if err := remote.Save(st); err != nil {
			return remote.State{}, fmt.Errorf("remotehost: save state: %w", err)
		}
	}
	c.state = st
	return cloneState(st), nil
}

// ensureCodeLocked 确保 st 里有合法配对码，返回是否新建。调用方持有 c.mu。
func (c *Controller) ensureCodeLocked(st *remote.State) bool {
	next, created, err := remote.EnsurePairingCode(*st)
	if err != nil {
		// 生成随机码理论上不会失败；失败时保持原状态，下次再试。
		return false
	}
	*st = next
	return created
}

// State 返回当前内存状态（副本）。
func (c *Controller) State() remote.State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneState(c.state)
}

// PairingCode 返回当前配对码（空表示尚未生成）。
func (c *Controller) PairingCode() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state.PairingCode
}

// Devices 返回设备白名单副本（供 webapi 鉴权读取）。
func (c *Controller) Devices() []remote.Device {
	return c.State().Devices
}

// RegisterDevice 由 webapi 鉴权闸门回调：upsert 一台设备身份并返回最新条目。
//
// 语义见 remote.RegisterDevice：新设备写入未批准；老设备刷新描述与最后活跃。
// 落盘按 lastSeenThrottle 节流（一个开着 SSE 的手机每秒都在请求，逐条 fsync
// 没有意义）。新设备**立即落盘**——它要尽快出现在桌面「待批准」列表里。
func (c *Controller) RegisterDevice(info remote.DeviceInfo) remote.Device {
	if info.DeviceID == "" {
		return remote.Device{}
	}
	c.mu.Lock()
	st, dev, created := remote.RegisterDevice(c.state, info, time.Now())
	if created {
		// 新设备立刻落盘：让桌面「待批准」列表尽快出现它。
		c.state = st
		c.lastTouch = time.Now()
		c.mu.Unlock()
		if err := remote.Save(st); err != nil && c.logf != nil {
			c.logf("remotehost: save new device: %v", err)
		}
		return dev
	}
	// 老设备：刷新描述后按节流落盘。
	stale := time.Since(c.lastTouch) >= lastSeenThrottle
	if stale {
		c.state = st
		c.lastTouch = time.Now()
	}
	c.mu.Unlock()
	if stale {
		if err := remote.Save(st); err != nil && c.logf != nil {
			c.logf("remotehost: save device seen: %v", err)
		}
	}
	return dev
}

// lastSeenThrottle 是「最后活跃 / 设备描述」落盘的最小间隔。
const lastSeenThrottle = 30 * time.Second

// SetEnabled 开启/关闭手机访问，并按需启停 Manager。
//
// 开启时确保配对码存在（没有就生成一条）。用户点「开启」期待的是「现在就能
// 扫码连上」，所以不必先手动添加设备——设备在首次请求时自动登记为待批准。
func (c *Controller) SetEnabled(ctx context.Context, enabled bool) (remote.State, error) {
	c.mu.Lock()
	st := c.state
	c.ensureCodeLocked(&st)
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
		mgr.UpdateGateway(st.Gateway, "", "", c.PairingCode)
		return c.state, mgr.RestartTunnel(ctx)
	}
	return c.stopManager(ctx)
}

// SetLANAccess 开启/关闭局域网直连，并按需重启内嵌 web。
//
// 与 SetEnabled 独立：那个控制「经网关从外网可达」，这个控制「同一局域网内
// 可达」。开启时确保配对码存在（没有码就没有接入凭据）。
//
// port 传 0 表示用默认端口；换端口同样会重启监听。
func (c *Controller) SetLANAccess(ctx context.Context, enabled bool, port int) (remote.State, error) {
	c.mu.Lock()
	st := c.state
	c.ensureCodeLocked(&st)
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
		return c.State(), nil
	}
	if _, err := c.stopManager(ctx); err != nil {
		return c.state, err
	}
	return c.startManager(ctx)
}

// ResetPairingCode 换一条新的配对码并落盘，随后重连隧道让网关立即换路由。
//
// 语义：旧链接全部失效（老码在网关侧随这次重连消失）。**保留**设备白名单——
// 已批准设备拿到新链接重新配对后仍是已批准；想连人也清空，请逐台吊销。
func (c *Controller) ResetPairingCode(ctx context.Context) (remote.State, string, error) {
	c.mu.Lock()
	st, code, err := remote.ResetPairingCode(c.state)
	if err != nil {
		c.mu.Unlock()
		return c.state, "", fmt.Errorf("remotehost: reset pairing code: %w", err)
	}
	if err := remote.Save(st); err != nil {
		c.mu.Unlock()
		return c.state, "", fmt.Errorf("remotehost: save state: %w", err)
	}
	c.state = st
	mgr := c.mgr
	c.mu.Unlock()

	if mgr != nil {
		mgr.UpdateGateway(st.Gateway, "", "", c.PairingCode)
		if err := mgr.RestartTunnel(ctx); err != nil {
			return c.State(), code, err
		}
	}
	return c.State(), code, nil
}

// ApproveDevice 批准一台待准入设备。
//
// 与旧的「重启隧道」不同：设备批准在内嵌 web 层生效（Register 每次都读最新
// 设备表），**不需要**重连隧道——手机的 403 会在下一次请求时消失。这让批准
// 几乎瞬时生效，也不打断其它设备的连接。
func (c *Controller) ApproveDevice(_ context.Context, deviceID, from string) (remote.State, error) {
	c.mu.Lock()
	approved, err := remote.ApproveDevice(c.state, deviceID, from)
	if err != nil {
		c.mu.Unlock()
		return c.state, err
	}
	if err := remote.Save(approved); err != nil {
		c.mu.Unlock()
		return c.state, fmt.Errorf("remotehost: save state: %w", err)
	}
	c.state = approved
	st := cloneState(approved)
	c.mu.Unlock()
	return st, nil
}

// RemoveDevice 吊销一台设备（从白名单移除）。同样即时生效，不重启隧道。
func (c *Controller) RemoveDevice(_ context.Context, deviceID string) (remote.State, error) {
	c.mu.Lock()
	removed, err := remote.RemoveDevice(c.state, deviceID)
	if err != nil {
		c.mu.Unlock()
		return c.state, err
	}
	if err := remote.Save(removed); err != nil {
		c.mu.Unlock()
		return c.state, fmt.Errorf("remotehost: save state: %w", err)
	}
	c.state = removed
	st := cloneState(removed)
	c.mu.Unlock()
	return st, nil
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
// 形态与网关一致：`<gateway base>/c/<pairingCode>/`。所有设备共用这一条链接。
// 网关地址默认是从 wss:// 换成 https:// 得到的（Nginx 按路径分流），只替换 scheme。
func (c *Controller) PairingURL() string {
	c.mu.Lock()
	st := c.state
	c.mu.Unlock()

	base := httpBaseFromGateway(st.Gateway)
	if base == "" || st.PairingCode == "" {
		return ""
	}
	return base + "/c/" + st.PairingCode + "/"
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
		PairingCode:   c.PairingCode,
		Devices:       c.Devices,
		Register:      c.RegisterDevice,
		Logf:          c.logf,
		LANAccess:     st.LANAccess,
		LANPort:       st.LANPort,
	})

	url, err := mgr.Start()
	if err != nil {
		return c.state, err
	}

	c.mu.Lock()
	c.mgr = mgr
	c.baseURL = url
	c.mu.Unlock()
	return c.State(), nil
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
// 共享 Devices 切片会让「批准」与「读取」在无锁情况下互相踩。
func cloneState(st remote.State) remote.State {
	out := st
	if len(st.Devices) > 0 {
		out.Devices = make([]remote.Device, len(st.Devices))
		copy(out.Devices, st.Devices)
	}
	return out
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
// remote.json 本就是远控自己的状态文件（配对码与设备），地址放在这里同源。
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
		mgr.UpdateGateway(st.Gateway, "", "", c.PairingCode)
		return c.State(), mgr.RestartTunnel(ctx)
	}
	return c.State(), nil
}

// ResetGateway 把网关端点恢复为构建时注入的默认值（DefaultGatewayURL）。
//
// 「默认」指的是打包者在构建时给的部署地址，而不是「清空」：用户把地址改坏
// 之后想回到的通常是那个可用值，而不是「不连网关」。确实想清空的人可以把
// 输入框留空再保存（SetGateway("")），那条路仍然保留。
//
// 复用 SetGateway 而不是另写一遍落盘与重启：重置在这套语义里就是「用默认值
// 做一次普通保存」，两者的持久化、隧道重启、二维码失效必须完全一致；
// 分成两条路径迟早会走偏。
func (c *Controller) ResetGateway(ctx context.Context) (remote.State, error) {
	return c.SetGateway(ctx, DefaultGatewayURL)
}
