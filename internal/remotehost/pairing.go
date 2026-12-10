package remotehost

// pairing.go：配对二维码与状态摘要。
//
// 这一层刻意放在 remotehost 而不是 internal/ui：二维码内容是「部署事实
// + 配对码」的组合（网关域名来自 buildinfo，配对码来自 remote.json），
// 与渲染无关。UI 只负责把 PNG 画出来，不该自己拼 URL——否则将来加入口时
// 又要重拼一遍，两处必然漂移。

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
//
// 一码多设备模型下，二维码/配对链接是**全局唯一**的一条（按配对码生成），
// 不再「按设备」。设备列表另走 Controller.State().Devices。
type Status struct {
	// Enabled 是用户开关状态（经网关从外网可达）。
	Enabled bool
	// Running 表示内嵌 web 与隧道是否真的在跑。
	Running bool
	// AgentConnected 表示网关侧已经看到这台桌面。
	AgentConnected bool
	// DeviceCount 是白名单里的设备数。
	DeviceCount int
	// PendingCount 是等待批准的设备数（UI 可据此提示「有新设备请求接入」）。
	PendingCount int
	// PhoneOnline 表示最近窗口期内有手机请求过内嵌 web。
	PhoneOnline bool
	// GatewayURL 是当前使用的网关端点。
	GatewayURL string
	// LocalURL 是内嵌 web 的本地地址（仅调试可见）。
	LocalURL string
	// PairingURL 是当前用于扫码的完整 URL（全局一条）。
	PairingURL string
	// LANAccess 表示是否允许局域网直连。
	LANAccess bool
	// LANPort 是局域网模式监听的端口（0 表示默认 5735）。
	LANPort int
	// LANURL 是局域网可访问的配对链接（含配对码前缀）。未开启或取不到地址时为空。
	LANURL string
	// LANAddrs 是本机所有可用于局域网的 IPv4 地址。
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
	for _, d := range st.Devices {
		if d.PendingApproval() {
			status.PendingCount++
		}
	}
	if st.LANAccess && st.PairingCode != "" {
		status.LANAddrs = LANIPv4Addrs()
		status.LANURL = LANPairingURL(st, st.PairingCode)
	}
	if st.PairingCode != "" {
		status.PairingURL = c.PairingURL()
	}
	if mgr != nil {
		status.AgentConnected = mgr.AgentConnected()
	}
	return status
}

// PairingQR 生成「当前配对码」的二维码（全局一条，所有设备共用）。
//
// 返回 Pairing 而不是直接返回错误：URL 是主信息，二维码只是它的可视化。
// 二维码生成失败（例如 URL 超长）时 UI 应降级成「显示链接让人手输」，
// 而不是整块面板报错——手机扫码失败是很常见的现场问题。
func (c *Controller) PairingQR() Pairing {
	url := c.PairingURL()
	if url == "" {
		return Pairing{Err: fmt.Errorf("remotehost: no pairing url (gateway or code missing)")}
	}
	png, err := qrcode.Encode(url, qrcode.Medium, QRSize)
	if err != nil {
		return Pairing{URL: url, Err: fmt.Errorf("remotehost: encode qr: %w", err)}
	}
	return Pairing{URL: url, PNG: png}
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

// DeviceKindText 把设备类型渲染成人读文案。
func DeviceKindText(kind string) string {
	switch kind {
	case remote.KindMobile:
		return "手机"
	case remote.KindWeb:
		return "浏览器"
	default:
		return "设备"
	}
}
