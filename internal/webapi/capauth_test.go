package webapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"liyp.cc/cofellow/internal/remote"
)

// testCode 生成一条合法配对码（GeneratePairingCode 返回 error，测试里出错就没必要继续跑）。
func testCode(t *testing.T) string {
	t.Helper()
	code, err := remote.GeneratePairingCode()
	if err != nil {
		t.Fatalf("生成配对码失败: %v", err)
	}
	return code
}

// gateWith 构造一个固定配对码 + 设备白名单的鉴权闸门。
//
// Register 回调直接读给定白名单；未见过的设备一律当作「未批准」返回。
func gateWith(code string, devices ...remote.Device) *DeviceGate {
	return NewDeviceGate(
		func() string { return code },
		func() []remote.Device { return devices },
		func(info remote.DeviceInfo) remote.Device {
			if d, ok := remote.FindDevice(remote.State{Devices: devices}, info.DeviceID); ok {
				return d
			}
			return remote.Device{DeviceID: info.DeviceID} // 未批准
		},
	)
}

func approved(id string) remote.Device {
	return remote.Device{DeviceID: id, Approved: true}
}

// remoteReq 造一条「来自外部设备」的请求（非本机）：RemoteAddr 用 TEST-NET-1，
// Host 用公网域名，避免触发本机放行。
func remoteReq(method, target string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr = "192.0.2.10:5555"
	r.Host = "cofellow-gateway.your-domain.example"
	return r
}

// TestDeviceGate_LocalBypass 本机请求免鉴权。
func TestDeviceGate_LocalBypass(t *testing.T) {
	gate := gateWith("") // 连配对码都没有
	r := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	r.Host = "127.0.0.1:5735"
	if res := gate.Authorize(r); !res.Allow {
		t.Fatalf("本机请求应免鉴权放行, got %+v", res)
	}
}

// TestDeviceGate_TunnelRequestIsRemote 隧道转发（即使来自回环）不算本机。
func TestDeviceGate_TunnelRequestIsRemote(t *testing.T) {
	gate := gateWith("")
	r := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	r.Host = "127.0.0.1:5735"
	r.Header.Set(remote.ViaTunnelHeader, "1")
	if res := gate.Authorize(r); res.Allow {
		t.Fatal("隧道转发请求不应被当作本机放行")
	}
}

// TestDeviceGate_WrongCodeRejected 配对码不对 → 拒绝（401）。
func TestDeviceGate_WrongCodeRejected(t *testing.T) {
	code := testCode(t)
	gate := gateWith(code)
	r := remoteReq(http.MethodGet, "/c/"+testCode(t)+"/api/sessions")
	if res := gate.Authorize(r); res.Allow || res.NeedsApproval {
		t.Fatalf("错误配对码应被拒(非待批准), got %+v", res)
	}
}

// TestDeviceGate_StaticPassesWithoutDevice 静态资源只校验配对码，不需要设备。
func TestDeviceGate_StaticPassesWithoutDevice(t *testing.T) {
	code := testCode(t)
	gate := gateWith(code)
	r := remoteReq(http.MethodGet, "/c/"+code+"/assets/app.js")
	res := gate.Authorize(r)
	if !res.Allow {
		t.Fatalf("静态资源应放行(仅校验配对码), got %+v", res)
	}
	if res.SetCodeCookie != code {
		t.Errorf("路径段进入应要求写配对码 cookie, got %q", res.SetCodeCookie)
	}
}

// TestDeviceGate_APINeedsDeviceAndApproval /api 需要设备身份 + 已批准。
func TestDeviceGate_APINeedsDeviceAndApproval(t *testing.T) {
	code := testCode(t)

	// 无设备身份 → 401。
	gate := gateWith(code)
	r := remoteReq(http.MethodGet, "/c/"+code+"/api/sessions")
	if res := gate.Authorize(r); res.Allow || res.NeedsApproval {
		t.Fatalf("缺设备身份应被拒(非待批准), got %+v", res)
	}

	// 未批准设备 → 待批准。
	r = remoteReq(http.MethodGet, "/c/"+code+"/api/sessions")
	r.Header.Set(remote.DeviceIDHeader, "inst_pending")
	if res := gate.Authorize(r); res.Allow || !res.NeedsApproval {
		t.Fatalf("未批准设备应待批准, got %+v", res)
	}

	// 已批准设备 → 放行。
	gate = gateWith(code, approved("inst_ok"))
	r = remoteReq(http.MethodGet, "/c/"+code+"/api/sessions")
	r.Header.Set(remote.DeviceIDHeader, "inst_ok")
	if res := gate.Authorize(r); !res.Allow {
		t.Fatalf("已批准设备应放行, got %+v", res)
	}
}

// TestDeviceGate_DeviceIDFromCookie 浏览器无头时设备 ID 来自 cookie（供 EventSource）。
func TestDeviceGate_DeviceIDFromCookie(t *testing.T) {
	code := testCode(t)
	gate := gateWith(code, approved("web_abc"))
	r := remoteReq(http.MethodGet, "/c/"+code+"/api/sessions?x=1")
	r.Header.Del(remote.DeviceIDHeader)
	r.AddCookie(&http.Cookie{Name: DeviceCookieName, Value: "web_abc"})
	if res := gate.Authorize(r); !res.Allow {
		t.Fatalf("cookie 携带的已批准设备应放行, got %+v", res)
	}
}

// TestDeviceGate_CodeFromPairingHeader 网关模式：配对码来自转发头。
func TestDeviceGate_CodeFromPairingHeader(t *testing.T) {
	code := testCode(t)
	gate := gateWith(code, approved("inst_ok"))
	r := remoteReq(http.MethodGet, "/api/sessions") // 路径无前缀（网关已剥）
	r.Header.Set(remote.PairingCodeHeader, code)
	r.Header.Set(remote.DeviceIDHeader, "inst_ok")
	res := gate.Authorize(r)
	if !res.Allow {
		t.Fatalf("网关转发头携带配对码应放行, got %+v", res)
	}
	if res.SetCodeCookie != "" {
		t.Error("来自请求头（非路径段）的码不应要求写 cookie")
	}
}

// TestAuthMiddleware_RejectsPendingWith403 验证 403 device-pending-approval 的响应形态。
func TestAuthMiddleware_RejectsPendingWith403(t *testing.T) {
	code := testCode(t)
	gate := gateWith(code) // 无已批准设备
	s := &Server{cfg: ServerConfig{Auth: gate}}
	h := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))

	r := remoteReq(http.MethodGet, "/c/"+code+"/api/sessions")
	r.Header.Set(remote.DeviceIDHeader, "inst_pending")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if got := rec.Header().Get("X-CoFellow-Pending-Approval"); got != "1" {
		t.Errorf("X-CoFellow-Pending-Approval = %q, want 1", got)
	}
}

// TestAuthMiddleware_WrongCode401 配对码无效 → 401。
func TestAuthMiddleware_WrongCode401(t *testing.T) {
	gate := gateWith(testCode(t))
	s := &Server{cfg: ServerConfig{Auth: gate}}
	h := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	r := remoteReq(http.MethodGet, "/c/"+testCode(t)+"/api/sessions")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

// TestAuthMiddleware_SetsCodeCookie 路径段进入时写入配对码 cookie 并剥路径。
func TestAuthMiddleware_SetsCodeCookie(t *testing.T) {
	code := testCode(t)
	gate := gateWith(code, approved("inst_ok"))
	s := &Server{cfg: ServerConfig{Auth: gate}}
	var seenPath string
	h := s.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
	}))
	r := remoteReq(http.MethodGet, "/c/"+code+"/api/sessions")
	r.Header.Set(remote.DeviceIDHeader, "inst_ok")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)

	if seenPath != "/api/sessions" {
		t.Fatalf("路径未剥前缀, handler 看到 %q", seenPath)
	}
	found := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == CapabilityCookieName && c.Value == code {
			found = true
		}
	}
	if !found {
		t.Errorf("未写入配对码 cookie: %v", rec.Result().Cookies())
	}
}
