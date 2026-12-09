package remotehost

// pairing.go：配对二维码与状态摘要。
//
// 这一层刻意放在 remotehost 而不是 internal/ui：二维码内容是「部署事实
// + 凭据」的组合（网关域名来自 buildinfo，capability 来自 remote.json），
// 与渲染无关。UI 只负责把 PNG 画出来，不该自己拼 URL——否则将来加
// Bot Channel 之类的入口时又要重拼一遍，两处必然漂移。

import (
	"fmt"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"liyp.cc/cofellow/internal/remote"
)

// QRSize 是二维码位图的边长（像素）。
//
// 256 是常见手机相机的舒适扫描尺寸，也正好是 UI 面板里可以不经缩放
// 直接绘制的尺寸（不做缩放能避免插值模糊导致识别率下降）。
const QRSize = 256

// Status 是「手机访问」的当前状态摘要，供 UI 与状态栏图标使用。
type Status struct {
	// Enabled 是用户开关状态。
	Enabled bool
	// Running 表示内嵌 web 与隧道是否真的在跑。
	//
	// 与 Enabled 分开的原因：用户可能已经点开开关，但网关连不上
	// （例如域名写错或服务器没起）。UI 需要区分「关着」与「开着但连不上」。
	Running bool
	// AgentConnected 表示网关侧已经看到这台桌面。
	//
	// 注意：这个值来自 lastKnownAgentOnline，由隧道层回写；
	// 它是「网关说有连接」的近似，不是实时的双向确认。
	AgentConnected bool
	// DeviceCount 是已配对设备数。
	DeviceCount int
	// PhoneOnline 表示最近窗口期内有手机请求过内嵌 web。
	//
	// 与 AgentConnected 是两个不同的问题：AgentConnected 说的是
	// 「网关看到桌面了」，PhoneOnline 说的是「真的有一台手机在用」。
	// 指示灯要看的是后者——网关连着但手机没开的时候，
	// 显示「已连接」会让用户以为手机端在同步。
	//
	// 口径见 internal/web 的 phone_presence.go（最近 30 秒有请求算在线）。
	PhoneOnline bool
	// GatewayURL 是当前使用的网关端点。
	GatewayURL string
	// LocalURL 是内嵌 web 的本地地址（仅调试可见）。
	LocalURL string
	// PairingURL 是当前用于扫码的完整 URL（首台设备）。
	PairingURL string
	// DeviceID 是首台设备的 ID。
	DeviceID string
	// DeviceLabel 是首台设备的展示名。
	DeviceLabel string
	// LANAccess 表示是否允许局域网直连。
	LANAccess bool
	// LANPort 是局域网模式监听的端口（0 表示默认 5735）。
	LANPort int
	// LANURL 是局域网可访问的配对链接（含 capability 前缀）。
	// 未开启或取不到非回环地址时为空。
	LANURL string
	// LANAddrs 是本机所有可用于局域网的 IPv4 地址。
	//
	// 可能是多个（有线 + 无线 + 容器网桥）：让用户在界面上认领哪个，
	// 比自动挑一个猜错的地址更好——挑错了他会以为功能坏了。
	LANAddrs []string
}

// Pairing 是一次扫码配对的载荷。
type Pairing struct {
	URL string
	// PNG 是二维码位图；URL 为空或生成失败时为 nil。
	PNG []byte
	// Err 记录二维码生成失败的原因（URL 仍可用，UI 可降级成「只显示链接」）。
	Err error
}

// Status 返回当前状态摘要。
func (c *Controller) Status() Status {
	c.mu.Lock()
	st := c.state
	mgr := c.mgr
	baseURL := c.baseURL
	c.mu.Unlock()

	status := Status{
		Enabled:     st.Enabled,
		Running:     mgr != nil && mgr.Running(),
		DeviceCount: len(st.Devices),
		GatewayURL:  st.Gateway,
		LocalURL:    baseURL,
		LANAccess:   st.LANAccess,
		LANPort:     st.LANPort,
	}
	if st.LANAccess {
		status.LANAddrs = LANIPv4Addrs()
		if dev, ok := pairingTarget(st); ok {
			status.LANURL = LANPairingURL(st, dev.Capability)
		}
	}
	if dev, ok := pairingTarget(st); ok {
		status.DeviceID = dev.DeviceID
		status.DeviceLabel = dev.Label
		status.PairingURL = c.PairingURL(dev.DeviceID)
	}
	if mgr != nil {
		status.AgentConnected = mgr.AgentConnected()
	}
	return status
}

// pairingTarget 选出「现在该展示哪个二维码」的那台设备。
//
// 优先**待批准**的设备：用户刚点「添加设备」时，要扫的正是这一台；
// 其次是创建时间最新的一台（刚轮换过凭据的设备）。
//
// 不用「第一台」的原因：添加第二台设备后，二维码还是老的，
// 用户扫来扫去都是那台已批准的——新设备永远配不上。
func pairingTarget(st remote.State) (remote.Device, bool) {
	if len(st.Devices) == 0 {
		return remote.Device{}, false
	}
	var pending, newest *remote.Device
	for i := range st.Devices {
		d := &st.Devices[i]
		if d.PendingApproval() && (pending == nil || d.CreatedAt.After(pending.CreatedAt)) {
			pending = d
		}
		if newest == nil || d.CreatedAt.After(newest.CreatedAt) {
			newest = d
		}
	}
	if pending != nil {
		return *pending, true
	}
	return *newest, true
}

// PairingQR 生成「当前待配对设备」的二维码。
//
// 返回 Pairing 而不是直接返回错误：URL 是主信息，二维码只是它的可视化。
// 二维码生成失败（例如 URL 超长）时 UI 应该降级成「显示链接让人手输」，
// 而不是整块面板报错——手机扫码失败是很常见的现场问题。
func (c *Controller) PairingQR() Pairing {
	url := c.PairingURLForFirstDevice()
	if url == "" {
		return Pairing{Err: fmt.Errorf("remotehost: no pairing url (gateway or device missing)")}
	}
	png, err := qrcode.Encode(url, qrcode.Medium, QRSize)
	if err != nil {
		return Pairing{URL: url, Err: fmt.Errorf("remotehost: encode qr: %w", err)}
	}
	return Pairing{URL: url, PNG: png}
}

// PairingURLForFirstDevice 返回「当前待配对设备」的配对 URL；没有设备时为空。
//
// 名字沿用「FirstDevice」是为了不破坏既有调用点，语义已改为
// 「优先待批准、其次最新」——见 pairingTarget。
func (c *Controller) PairingURLForFirstDevice() string {
	c.mu.Lock()
	st := c.state
	c.mu.Unlock()
	dev, ok := pairingTarget(st)
	if !ok {
		return ""
	}
	return c.PairingURL(dev.DeviceID)
}

// LastSeenText 把设备的最后活跃时间渲染成人读文案。
//
// 放在这里而不是 UI 里：它能被日志、CLI、设置页共用，
// 且「几分钟前」的边界口径（1 分钟 / 1 小时 / 1 天）需要单点定义。
func LastSeenText(t time.Time, now time.Time) string {
	if t.IsZero() {
		return "从未连接"
	}
	d := now.Sub(t)
	switch {
	case d < 0:
		return "刚刚"
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(d.Hours()))
	default:
		return fmt.Sprintf("%d 天前", int(d.Hours()/24))
	}
}
