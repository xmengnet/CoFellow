package webapi

// 手机在线探针的回归测试。
//
// 桌面侧栏的手机图标靠它变绿：带 X-CoFellow-Phone 头的请求刷新时间戳，
// PhoneOnline 在窗口内返回 true。之前 RN 客户端漏发这个头，桌面一直显示
// 「已开启但没手机」，所以这里把「有没有头」与「窗口过期」都钉住。

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func resetPhonePresence(t *testing.T) {
	t.Helper()
	phonePresence.mu.Lock()
	phonePresence.last = time.Time{}
	phonePresence.mu.Unlock()
	t.Cleanup(func() {
		phonePresence.mu.Lock()
		phonePresence.last = time.Time{}
		phonePresence.mu.Unlock()
	})
}

func servePresence(t *testing.T, header string) {
	t.Helper()
	h := (&Server{}).phonePresenceMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	if header != "" {
		req.Header.Set(phoneClientHeader, header)
	}
	h.ServeHTTP(httptest.NewRecorder(), req)
}

func TestPhonePresence_IgnoresRequestsWithoutHeader(t *testing.T) {
	resetPhonePresence(t)

	servePresence(t, "")

	if PhoneOnline() {
		t.Fatal("没有手机标识头的请求不应把手机标记为在线")
	}
}

func TestPhonePresence_MarksRequestsWithHeader(t *testing.T) {
	resetPhonePresence(t)

	servePresence(t, "rn")

	if !PhoneOnline() {
		t.Fatal("带手机标识头的请求应把手机标记为在线")
	}
}

func TestPhonePresence_ExpiresAfterWindow(t *testing.T) {
	resetPhonePresence(t)

	phonePresence.mu.Lock()
	phonePresence.last = time.Now().Add(-PhoneOnlineWindow - time.Second)
	phonePresence.mu.Unlock()

	if PhoneOnline() {
		t.Fatal("超过在线窗口后应回落到离线")
	}
}
