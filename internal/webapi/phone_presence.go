package webapi

// phone_presence.go 记录「手机最近一次请求我们是什么时候」。
//
// 桌面端要显示「手机在线」就靠它：手机 App 的每条 /api 请求都会带上
// X-CoFellow-Phone 头（见 internal/mobileapp/proxy.go），
// 中间件看到这个头就把时间刷成现在。
//
// 为什么用「最近请求时间 + 窗口」而不是精确的连接计数：
//   - 手机连的是 SSE 长连接 + 零散 REST，没有单一「已连接」事件可靠；
//   - 切后台、锁屏、网络切换都会让连接悄悄断掉，却不一定有断开事件；
//   - 反过来，只要 30 秒内收到过任何请求，就一定有一条活着的连接
//     （SSE 的 keep-alive 足以维持这个频率）。
//
// 这个口径天然带一点延迟（最多窗口长度），换来的是一定不会误报「离线」——
// 对「有没有手机连着」这个问题，宁可晚几秒说断，也不要闪来闪去。

import (
	"net/http"
	"sync"
	"time"
)

// PhoneOnlineWindow 是「最近这么多秒内收到过手机请求」算在线。
//
// 30 秒的依据：SSE 的心跳间隔远小于它（服务端每 15 秒一条 keep-alive），
// 所以只要连接活着就一定会刷新；而手机切后台被挂起后，30 秒内必然掉线，
// 界面上不会长时间显示一个已经不存在的连接。
const PhoneOnlineWindow = 30 * time.Second

// phoneClientHeader 与 internal/mobileapp.PhoneClientHeader 必须一致。
//
// 为什么在这里重复一份字符串而不是 import mobileapp：
// mobileapp 是手机 App 的包（依赖 mygo 的 App 生命周期），
// 让服务端包反向依赖它会把这些拖进桌面/CLI 的依赖图。
// 两处各写一份的成本是一个常量，而跨包依赖的成本是整个 App 运行时。
const phoneClientHeader = "X-CoFellow-Phone"

// phonePresence 是进程级的手机活跃时间。
//
// 用包级变量而不是 Server 字段：一个进程只有一个桌面、一套远控，
// 而 Server 在内嵌形态下可能被重建（改端口、重启隧道），
// 重建时把在线状态清零会让桌面上的指示灯无故闪一下灰。
var phonePresence struct {
	mu   sync.Mutex
	last time.Time
}

// touchPhonePresence 记下「刚刚有手机请求过」。
func touchPhonePresence() {
	phonePresence.mu.Lock()
	phonePresence.last = time.Now()
	phonePresence.mu.Unlock()
}

// PhoneOnline 报告窗口期内是否有手机请求过。
func PhoneOnline() bool {
	phonePresence.mu.Lock()
	last := phonePresence.last
	phonePresence.mu.Unlock()
	if last.IsZero() {
		return false
	}
	return time.Since(last) < PhoneOnlineWindow
}

// phonePresenceMiddleware 在请求带上手机标识时刷新在线时间。
//
// 放在 CORS 之后、路由之前：任何路径都算（包括 SSE 与附件下载），
// 因为「手机连着」与「手机在干什么」是两件事。
func (s *Server) phonePresenceMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(phoneClientHeader) != "" {
			touchPhonePresence()
		}
		next.ServeHTTP(w, r)
	})
}
