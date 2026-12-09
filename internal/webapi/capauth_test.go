package webapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"liyp.cc/cofellow/internal/remote"
)

// testCap 生成一条合法长度的 capability（GenerateCapability 返回 error，
// 测试里出错就没必要继续跑）。
func testCap(t *testing.T) string {
	t.Helper()
	cap, err := remote.GenerateCapability()
	if err != nil {
		t.Fatalf("生成 capability 失败: %v", err)
	}
	return cap
}

func approvedDevice(capability string) remote.Device {
	return remote.Device{
		DeviceID:   "dev_approved",
		Capability: capability,
		Approved:   true,
		ApprovedAt: remote.ApprovalCutover.AddDate(0, 0, 1),
		CreatedAt:  remote.ApprovalCutover.AddDate(0, 0, 1),
	}
}

func pendingDevice(capability string) remote.Device {
	return remote.Device{
		DeviceID:   "dev_pending",
		Capability: capability,
		CreatedAt:  remote.ApprovalCutover.AddDate(0, 0, 1),
	}
}

// newAuth 构造一个带固定设备表的鉴权器。capability 长度必须合法，
// 否则会在格式筛查阶段就被拒，测不到设备表分支。
func newAuth(devices ...remote.Device) *CapAuth {
	return NewCapAuth(func() []remote.Device { return devices })
}

func TestCapAuth_ApprovedDeviceInPath(t *testing.T) {
	cap := testCap(t)
	auth := newAuth(approvedDevice(cap))

	r := httptest.NewRequest(http.MethodGet, "/c/"+cap+"/api/sessions", nil)
	ok, pending := auth.Authorize(r)
	if !ok || pending {
		t.Fatalf("已批准设备应放行，得到 authorized=%v pending=%v", ok, pending)
	}
	if got := auth.RewritePath(r); got != "/api/sessions" {
		t.Fatalf("路径应剥掉前缀，得到 %q", got)
	}
}

func TestCapAuth_PendingDeviceNeedsApproval(t *testing.T) {
	cap := testCap(t)
	auth := newAuth(pendingDevice(cap))

	r := httptest.NewRequest(http.MethodGet, "/c/"+cap+"/api/sessions", nil)
	ok, pending := auth.Authorize(r)
	if ok {
		t.Fatal("未批准设备不应放行")
	}
	if !pending {
		t.Fatal("未批准设备应标记 needsApproval，让手机端显示等待界面")
	}
}

func TestCapAuth_UnknownCapabilityIsUnauthorized(t *testing.T) {
	auth := newAuth(approvedDevice(testCap(t)))
	unknown := testCap(t)

	r := httptest.NewRequest(http.MethodGet, "/c/"+unknown+"/api/sessions", nil)
	ok, pending := auth.Authorize(r)
	if ok {
		t.Fatal("未知凭据必须拒绝")
	}
	if pending {
		t.Fatal("未知凭据不是「待批准」，而是无效——两者提示不同")
	}
}

func TestCapAuth_MissingCapabilityIsUnauthorized(t *testing.T) {
	auth := newAuth(approvedDevice(testCap(t)))
	r := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	ok, pending := auth.Authorize(r)
	if ok || pending {
		t.Fatalf("没有凭据应拒绝且不算待批准，得到 authorized=%v pending=%v", ok, pending)
	}
}

func TestCapAuth_MalformedCapabilityRejected(t *testing.T) {
	auth := newAuth(approvedDevice(testCap(t)))
	r := httptest.NewRequest(http.MethodGet, "/c/too-short/api/sessions", nil)
	if ok, _ := auth.Authorize(r); ok {
		t.Fatal("格式非法的凭据应直接拒绝，不该进入设备表比对")
	}
}

// 靠 cookie 传凭据：浏览器首屏之后不该把凭据留在地址栏。
func TestCapAuth_CookieCredential(t *testing.T) {
	cap := testCap(t)
	auth := newAuth(approvedDevice(cap))

	r := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	r.AddCookie(&http.Cookie{Name: CapabilityCookieName, Value: cap})
	ok, _ := auth.Authorize(r)
	if !ok {
		t.Fatal("cookie 里的有效凭据应放行")
	}
	if got := auth.RewritePath(r); got != "" {
		t.Fatalf("靠 cookie 的请求路径没有前缀，不该改写，得到 %q", got)
	}
}

func TestCapAuth_HeaderCredential(t *testing.T) {
	cap := testCap(t)
	auth := newAuth(approvedDevice(cap))

	r := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	r.Header.Set(CapabilityHeader, cap)
	if ok, _ := auth.Authorize(r); !ok {
		t.Fatal("请求头里的有效凭据应放行")
	}
}

// 设备表在运行中变化（用户点了「允许」）必须立刻生效：
// 取值函数每次调用都重新读，而不是抓一份快照。
func TestCapAuth_ApprovalTakesEffectImmediately(t *testing.T) {
	cap := testCap(t)
	var devices []remote.Device
	auth := NewCapAuth(func() []remote.Device { return devices })

	r := httptest.NewRequest(http.MethodGet, "/c/"+cap+"/api/sessions", nil)
	devices = []remote.Device{pendingDevice(cap)}
	if ok, pending := auth.Authorize(r); ok || !pending {
		t.Fatalf("批准前应拒绝并标记待批准，得到 ok=%v pending=%v", ok, pending)
	}

	// 模拟用户在桌面点了「允许」。
	devices = []remote.Device{approvedDevice(cap)}
	if ok, _ := auth.Authorize(r); !ok {
		t.Fatal("批准后应立刻放行，不该等重启")
	}
}

func TestCapAuth_RewritePathVariants(t *testing.T) {
	auth := newAuth()
	cap := testCap(t)
	cases := []struct {
		path string
		want string
	}{
		{"/c/" + cap + "/api/sessions", "/api/sessions"},
		{"/c/" + cap, "/"},
		{"/c/" + cap + "/", "/"},
		{"/api/sessions", ""},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if got := auth.RewritePath(r); got != tc.want {
			t.Errorf("%s → %q，期望 %q", tc.path, got, tc.want)
		}
	}
}

// 未配置 Auth 时中间件必须原样放行：回环模式的既有行为不能变。
func TestAuthMiddleware_NoAuthPassesThrough(t *testing.T) {
	s := &Server{cfg: ServerConfig{}}
	handler := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sessions", nil))
	if rec.Code != http.StatusTeapot {
		t.Fatalf("未配置鉴权时应直接放行，得到 %d", rec.Code)
	}
}

func TestAuthMiddleware_RejectionShapes(t *testing.T) {
	cases := []struct {
		name       string
		devices    []remote.Device
		capability string
		wantCode   int
		wantHeader string
	}{
		{
			name:       "无效凭据回 401",
			devices:    nil,
			capability: testCap(t),
			wantCode:   http.StatusUnauthorized,
		},
		{
			name:       "待批准回 403 并带标记头",
			devices:    nil,
			capability: "", // 下面单独构造
			wantCode:   http.StatusForbidden,
			wantHeader: "1",
		},
	}

	// 第一例：未知凭据。
	t.Run(cases[0].name, func(t *testing.T) {
		s := &Server{cfg: ServerConfig{Auth: newAuth()}}
		handler := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Error("不该放行")
		}))
		r := httptest.NewRequest(http.MethodGet, "/c/"+cases[0].capability+"/api/sessions", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != cases[0].wantCode {
			t.Fatalf("得到 %d，期望 %d", rec.Code, cases[0].wantCode)
		}
	})

	// 第二例：有效凭据但未批准。
	t.Run(cases[1].name, func(t *testing.T) {
		cap := testCap(t)
		s := &Server{cfg: ServerConfig{Auth: newAuth(pendingDevice(cap))}}
		handler := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Error("不该放行")
		}))
		r := httptest.NewRequest(http.MethodGet, "/c/"+cap+"/api/sessions", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code != cases[1].wantCode {
			t.Fatalf("得到 %d，期望 %d", rec.Code, cases[1].wantCode)
		}
		if got := rec.Header().Get("X-CoFellow-Pending-Approval"); got != cases[1].wantHeader {
			t.Fatalf("待批准标记头应为 %q，得到 %q", cases[1].wantHeader, got)
		}
	})
}

// 鉴权通过后中间件要把剥掉前缀的路径交给下游。
func TestAuthMiddleware_RewritesPathForHandler(t *testing.T) {
	cap := testCap(t)
	s := &Server{cfg: ServerConfig{Auth: newAuth(approvedDevice(cap))}}

	var seen string
	handler := s.authMiddleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = r.URL.Path
	}))
	handler.ServeHTTP(
		httptest.NewRecorder(),
		httptest.NewRequest(http.MethodGet, "/c/"+cap+"/api/sessions", nil),
	)
	if seen != "/api/sessions" {
		t.Fatalf("下游应看到剥掉前缀的路径，得到 %q", seen)
	}
}
