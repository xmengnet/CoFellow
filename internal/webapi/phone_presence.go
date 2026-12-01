package webapi

// phone_presence.go 记录「手机最近一次请求我们是什么时候」。
//
// 桌面端要显示「手机在线」就靠它：手机 App 的每条 /api 请求与 SSE 建连
// 都会带上 X-CoFellow-Phone 头（见 mobile/src/api/client.ts、sse.ts），
// 中间件看到这个头就把时间刷成现在。
//
// 为什么用「最近请求时间 + 窗口」而不是精确的连接计数：
//   - 手机连的是 SSE 长连接 + 零散 REST，没有单一「已连接」事件可靠；
//   - 切后台、锁屏、网络切换都会让连接悄悄断掉，却不一定有断开事件；
//   - 反过来，只要窗口内收到过任何请求，就一定有一条活着的连接
//     （手机前后台心跳都会落在窗口内，见 mobile/src/app/_layout.tsx）。
//
// 这个口径天然带一点延迟（最多窗口长度），换来的是一般不会误报「离线」——
// 对「有没有手机连着」这个问题，宁可晚几秒说断，也不要闪来闪去。

import (
	"net/http"
	"sync"
	"time"
)

// PhoneOnlineWindow 是「最近这么多秒内收到过手机请求」算在线。
//
// 60 秒的依据：手机前台心跳 10s、后台心跳 30s（见 app/_layout.tsx 的
// health 定时器），取两倍后台间隔留出调度抖动；再说 SSE 的 keep-alive
// 是服务端→客户端，不会刷新这里的「收到请求」时间，不能按 15s 心跳算。
// 代价是断开后最多晚 1 分钟变黄，对侧栏图标足够。
const PhoneOnlineWindow = 60 * time.Second

// phoneClientHeader 与 mobile/src/api/client.ts 的 PHONE_CLIENT_HEADER 必须一致。
//
// 为什么两处各写一份而不是共享：手机端是 TypeScript，桌面端是 Go，
// 没有可共享的常量来源。两处各写一份的成本是一个字符串，而为了它
// 引入代码生成/契约包的成本更高；改动时记得同时改两边。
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
