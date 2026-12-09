// capauth.go：局域网直连模式的 capability 鉴权。
//
// # 为什么需要这一层（与网关模式的根本差异）
//
// 网关模式下，桌面侧 webapi 只监听回环，capability 由网关校验并把前缀
// 剥掉再转发——webapi 因此完全不用管凭据（见 internal/gateway/phone.go
// 的说明：「桌面侧的 web 服务不需要知道 capability」）。
//
// 一旦放开局域网绑定，回环这道边界消失，而 webapi 的接口等价于桌面完全
// 控制权（提交 prompt、跑终端命令、批准工具调用）。此时必须自己校验凭据，
// 否则同一局域网内任何人扫一下端口就是这台机器的主人。
//
// # 凭据怎么传
//
// 沿用网关的形态：capability 放在路径段 `/c/<cap>/...`。原因有三：
//   - 手机端的配对链接解析（mobile/src/api/link.ts）已支持带前缀的形态，
//     局域网与网关两种连接方式共用同一套「粘贴链接」入口；
//   - SSE 走 EventSource，**无法附加自定义请求头**，凭据只能放在 URL 或
//     cookie 里；放 URL 时前缀天然满足这一点；
//   - 浏览器刷进首屏后，页面内请求可以带 cookie，避免把凭据留在地址栏。
//
// 因此这里接受三种来源，优先级从高到低：路径段 → cookie → 请求头。
package webapi

import (
	"net/http"
	"strings"

	"liyp.cc/cofellow/internal/remote"
)

// CapabilityCookieName 是局域网直连时保存凭据的 cookie 名。
//
// 用 cookie 而不是只靠 URL：首屏带着 `/c/<cap>/` 打开后，前端把凭据写进
// cookie 并跳到干净的路径，之后地址栏里不再有凭据（截图/分享时不会泄露）。
const CapabilityCookieName = "cofellow_capability"

// CapabilityHeader 是显式传凭据的请求头名。
//
// 给非浏览器客户端（脚本、调试工具）用；浏览器里 EventSource 加不了头，
// 所以它不能作为唯一手段。
const CapabilityHeader = "X-CoFellow-Capability"

// CapAuth 用 remote.State 的设备表校验 capability。
//
// Devices 是取值函数而不是快照：设备批准、轮换、吊销都在运行中发生，
// 抓一份副本会让「刚点了允许」要等到下次重启才生效。
type CapAuth struct {
	Devices func() []remote.Device
	// PathPrefix 是网关使用的前缀，固定 "/c/"。留成字段是为了测试可注入。
	PathPrefix string
}

// NewCapAuth 构造鉴权器。
func NewCapAuth(devices func() []remote.Device) *CapAuth {
	return &CapAuth{Devices: devices, PathPrefix: "/c/"}
}

// capabilityFrom 依次从路径段、cookie、请求头取凭据。
//
// 路径优先：它同时兼作「路由前缀」，命中时说明客户端用的是配对链接。
func (a *CapAuth) capabilityFrom(r *http.Request) (capability string, hasPathPrefix bool) {
	prefix := a.PathPrefix
	if prefix == "" {
		prefix = "/c/"
	}
	if strings.HasPrefix(r.URL.Path, prefix) {
		rest := strings.TrimPrefix(r.URL.Path, prefix)
		// 段内不能再有斜杠：`/c/abc/def` 是「凭据 abc + 路径 /def」。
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
	return "", false
}

// Authorize 实现 Authenticator。
func (a *CapAuth) Authorize(r *http.Request) (authorized bool, needsApproval bool) {
	capability, _ := a.capabilityFrom(r)
	if capability == "" {
		return false, false
	}
	// 先用格式筛一遍，避免对每条垃圾请求都遍历设备表
	// （也避免把明显非法的超长串拿去比较）。
	if !remote.ValidCapability(capability) {
		return false, false
	}
	for _, device := range a.Devices() {
		if device.Capability != capability {
			continue
		}
		// 凭据命中：区分「已批准」与「等待批准」。
		// 后者回 403（而不是 401），手机端据此显示等待界面。
		return device.IsApproved(), device.PendingApproval()
	}
	return false, false
}

// RewritePath 实现 Authenticator：剥掉 `/c/<cap>` 段。
//
// 只有「路径里确实带着前缀」时才改写；靠 cookie / 请求头传凭据的请求
// 路径本来就没有前缀，返回空串表示不用改。
//
// 与网关的 rest 计算同一口径：`/c/abc/api/sessions` → `/api/sessions`，
// `/c/abc` 与 `/c/abc/` 都映射到 `/`。这样前端无论从哪个子路径进来，
// 静态产物与 SPA 回退都能正常工作。
func (a *CapAuth) RewritePath(r *http.Request) string {
	path := r.URL.Path
	prefix := a.PathPrefix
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
