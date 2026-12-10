// capauth.go：内嵌 web 的鉴权闸门（配对码 + 设备白名单）。
//
// # 为什么鉴权要放在这里（而不是网关）
//
// 远控有两种接入形态：经公网网关、或局域网直连。网关只按配对码把请求路由到
// 桌面，它不懂设备；而「这台设备是否被人点过允许」是桌面本机的决定。把设备
// 白名单放在内嵌 web 这一层，两种接入形态（手机经网关、浏览器经局域网）就共用
// 同一套鉴权，不会出现「网关拦了、局域网没拦」的分叉。
//
// # 三层判据（缺一不可）
//
//  1. **本机放行**：请求来自本机（回环 / 本机网卡）且不是经隧道转发进来的，
//     直接放行——用户在自己机器上开浏览器调试不该还要配对码。
//     隧道转发虽来自回环，但带 X-CoFellow-Via-Tunnel 标记，按「远程」处理。
//  2. **配对码**：远程请求必须带当前配对码（路径段 / cookie / 头，见
//     capabilityFrom）。码不对 → 401。码只证明「够得到这台桌面」。
//  3. **设备批准**：`/api/` 请求还要带设备身份（X-CoFellow-Device-Id 头或
//     cofellow_device_id cookie）。未批准的设备 → 403 + device-pending-approval，
//     与网关旧切法逐字一致，手机端据此显示「等待你允许」。
//
// 静态资源（非 /api/）只过第 1、2 层、不过第 3 层：一个刚扫码的浏览器要先
// 把 index.html 与 JS 加载下来，才有机会写设备 cookie、再调 /api。若静态也
// 卡设备批准，页面永远白屏、用户看不到「等待允许」的界面。
package webapi

import (
	"crypto/subtle"
	"net"
	"net/http"
	"strings"

	"liyp.cc/cofellow/internal/remote"
)

// CapabilityCookieName 是局域网直连时保存配对码的 cookie 名。
//
// 用 cookie 而不是只靠 URL：首屏带着 `/c/<code>/` 打开后，服务端把它写进
// cookie，之后页面内请求（根相对路径）自动带上，地址栏里不再有码。
const CapabilityCookieName = "cofellow_capability"

// CapabilityHeader 是显式传配对码的请求头名。
//
// 给非浏览器客户端（脚本、调试工具）用；浏览器里 EventSource 加不了头，
// 所以它不能作为唯一手段。
const CapabilityHeader = "X-CoFellow-Capability"

// DeviceCookieName 是保存设备安装标识的 cookie 名。
//
// 浏览器 EventSource 不能设自定义头，所以 Web 端的设备身份要靠 cookie 带上；
// 手机端（RN）每个请求都能设头，直接用 X-CoFellow-Device-Id。
const DeviceCookieName = "cofellow_device_id"

// AuthResult 是鉴权闸门的判定结果。
type AuthResult struct {
	// Allow 表示放行。
	Allow bool
	// NeedsApproval 区分拒绝的两种成因（仅当 Allow=false 时有意义）：
	//   - false：配对码无效/缺失 → 401，客户端应重新配对；
	//   - true ：配对码有效但设备未批准 → 403 + device-pending-approval。
	NeedsApproval bool
	// SetCodeCookie 非空时要求中间件把配对码写进 cookie。
	//
	// 触发条件：配对码来自路径段（说明是首屏 `/c/<code>/` 访问），局域网模式下
	// BASE_PATH 为空、页面内请求是根相对路径，不写 cookie 后续全丢码。
	SetCodeCookie string
}

// DeviceGate 用配对码 + 设备白名单校验请求。
type DeviceGate struct {
	// PairingCode 返回当前的配对码（取值函数，重置后立刻生效）。
	PairingCode func() string
	// Devices 返回设备白名单（取值函数，批准后立刻生效）。
	Devices func() []remote.Device
	// Register upsert 一台设备的身份信息并返回更新后的条目。
	//
	// 由控制器实现：新设备写入并落盘（让它出现在桌面「待批准」列表里），
	// 老设备刷新名字/UA/最后活跃（带节流）。返回值里的 Approved 决定放行。
	Register func(info remote.DeviceInfo) remote.Device
	// PathPrefix 是配对码前缀，固定 "/c/"。留字段便于测试注入。
	PathPrefix string
}

// NewDeviceGate 构造鉴权闸门。
func NewDeviceGate(code func() string, devices func() []remote.Device, register func(remote.DeviceInfo) remote.Device) *DeviceGate {
	return &DeviceGate{
		PairingCode: code,
		Devices:     devices,
		Register:    register,
		PathPrefix:  "/c/",
	}
}

// capabilityFrom 依次从路径段、cookie、请求头取配对码。
//
// 路径优先：它同时兼作「路由前缀」，命中时说明客户端用的是配对链接。
// 第二个返回值指示「码是否来自路径段」，用于决定要不要把码写进 cookie。
func (g *DeviceGate) capabilityFrom(r *http.Request) (code string, fromPath bool) {
	prefix := g.PathPrefix
	if prefix == "" {
		prefix = "/c/"
	}
	if strings.HasPrefix(r.URL.Path, prefix) {
		rest := strings.TrimPrefix(r.URL.Path, prefix)
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			rest = rest[:i]
		}
		if rest != "" {
			return rest, true
		}
	}
	if c, err := r.Cookie(CapabilityCookieName); err == nil && c.Value != "" {
		return c.Value, false
	}
	if v := r.Header.Get(CapabilityHeader); v != "" {
		return v, false
	}
	// 网关模式：网关已按码路由，并把码放进专用头转发给桌面。
	if v := r.Header.Get(remote.PairingCodeHeader); v != "" {
		return v, false
	}
	return "", false
}

// Authorize 实现 Authenticator。
func (g *DeviceGate) Authorize(r *http.Request) AuthResult {
	// 第 1 层：本机放行（且非隧道）。
	if remote.IsLocalRequest(r) {
		return AuthResult{Allow: true}
	}

	// 第 2 层：配对码。
	code, fromPath := g.capabilityFrom(r)
	if code == "" {
		return AuthResult{}
	}
	if !remote.ValidPairingCode(code) {
		return AuthResult{}
	}
	want := ""
	if g.PairingCode != nil {
		want = g.PairingCode()
	}
	if want == "" || subtle.ConstantTimeCompare([]byte(code), []byte(want)) != 1 {
		return AuthResult{}
	}

	res := AuthResult{}
	if fromPath {
		// 首屏经 `/c/<code>/` 进入：写 cookie，让后续根相对请求也带码。
		res.SetCodeCookie = code
	}

	// 第 3 层：设备批准（仅 /api/）。
	if !strings.Contains(r.URL.Path, "/api/") {
		// 静态资源：只到第 2 层就放行。页面需要先加载才能写设备 cookie。
		res.Allow = true
		return res
	}

	info := deviceInfoFrom(r)
	if info.DeviceID == "" {
		// /api 请求缺设备身份：客户端没上报安装 ID。当作未授权处理，
		// 让客户端补上身份后重试（手机端与 Web 端都应始终携带）。
		return AuthResult{}
	}
	var dev remote.Device
	if g.Register != nil {
		dev = g.Register(info)
	} else {
		dev, _ = remote.FindDevice(g.snapshot(), info.DeviceID)
	}
	if !dev.IsApproved() {
		res.NeedsApproval = true
		return res
	}
	res.Allow = true
	return res
}

// snapshot 取当前设备表副本。
func (g *DeviceGate) snapshot() remote.State {
	if g.Devices == nil {
		return remote.State{}
	}
	return remote.State{Devices: g.Devices()}
}

// RewritePath 实现 Authenticator：剥掉 `/c/<code>` 段。
func (g *DeviceGate) RewritePath(r *http.Request) string {
	path := r.URL.Path
	prefix := g.PathPrefix
	if prefix == "" {
		prefix = "/c/"
	}
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(path, prefix)
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[i:]
	} else {
		rest = "/"
	}
	if rest == "" {
		return "/"
	}
	return rest
}

// deviceInfoFrom 从请求里提取设备身份信息。
//
// DeviceID 优先取头（手机端每请求都设），其次 cookie（浏览器 EventSource）；
// Name/Kind 取客户端上报，UA 恒取 User-Agent；来源取 X-Forwarded-For 首段。
func deviceInfoFrom(r *http.Request) remote.DeviceInfo {
	info := remote.DeviceInfo{
		DeviceID:  strings.TrimSpace(r.Header.Get(remote.DeviceIDHeader)),
		Name:      strings.TrimSpace(r.Header.Get(remote.DeviceNameHeader)),
		Kind:      strings.TrimSpace(r.Header.Get(remote.DeviceKindHeader)),
		UserAgent: strings.TrimSpace(r.UserAgent()),
	}
	if info.DeviceID == "" {
		if c, err := r.Cookie(DeviceCookieName); err == nil {
			info.DeviceID = strings.TrimSpace(c.Value)
		}
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.IndexByte(xff, ','); i >= 0 {
			info.RemoteAddr = strings.TrimSpace(xff[:i])
		} else {
			info.RemoteAddr = strings.TrimSpace(xff)
		}
	} else if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		info.RemoteAddr = host
	}
	if info.Kind == "" {
		// 兜底：没有上报 Kind 时，UA 里带 CoFellow-Mobile 视为手机。
		if strings.Contains(info.UserAgent, "CoFellow-Mobile") {
			info.Kind = remote.KindMobile
		} else {
			info.Kind = remote.KindWeb
		}
	}
	return info
}
