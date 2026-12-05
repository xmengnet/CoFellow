package gateway

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/remote"
)

// TestGatewayBlocksPendingDevice 钉住准入拦截：
// 未在本机批准过的设备，请求必须停在网关，不进入桌面。
//
// 这是「capability 泄露也不等于能用」的唯一实现点：
// 知道串的人能发出请求，但桌面收不到任何东西。
func TestGatewayBlocksPendingDevice(t *testing.T) {
	gw, _ := startGateway(t)

	dev, cap := deviceFor(t)
	dev.Pending = true
	// 记录桌面收到的请求数：被拦下的请求不该出现在这里。
	var reached int
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached++
		_, _ = w.Write([]byte("should not happen"))
	})
	_ = startFakeDesktopWith(t, gw.URL, []remote.RegisteredDevice{dev}, handler)

	resp, err := http.Get(gw.URL + "/c/" + cap + "/api/sessions")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	if reached != 0 {
		t.Errorf("the request reached the desktop %d time(s), want 0", reached)
	}
	if got := resp.Header.Get("X-CoFellow-Pending-Approval"); got != "1" {
		t.Errorf("X-CoFellow-Pending-Approval = %q, want 1", got)
	}

	body, _ := io.ReadAll(resp.Body)
	text := string(body)
	if !strings.Contains(text, "device-pending-approval") {
		t.Errorf("body has no machine-readable code: %s", text)
	}
	if !strings.Contains(text, "允许") {
		t.Errorf("body gives no actionable hint: %s", text)
	}
}

// TestGatewayAllowsApprovedDevice 验证已批准设备照常转发。
//
// 与上一条成对：只测「拦住」不测「放行」，一个恒返回 403 的实现也能通过。
func TestGatewayAllowsApprovedDevice(t *testing.T) {
	gw, _ := startGateway(t)

	dev, cap := deviceFor(t)
	dev.Pending = false // 已批准
	_ = startFakeDesktop(t, gw.URL, []remote.RegisteredDevice{dev})

	resp, err := http.Get(gw.URL + "/c/" + cap + "/api/sessions")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusForbidden {
		t.Fatal("an approved device was blocked")
	}
}

// TestGatewayUnknownCapabilityStill404 验证不存在的串仍是 404。
//
// 404 与 403 的区别是有意的：前者不透露「这个串存在」，
// 后者只发给已经证明持有有效串的人。
func TestGatewayUnknownCapabilityStill404(t *testing.T) {
	gw, _ := startGateway(t)

	cap, err := remote.GenerateCapability()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(gw.URL + "/c/" + cap + "/api/sessions")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	if got := resp.Header.Get("X-CoFellow-Pending-Approval"); got != "" {
		t.Errorf("404 must not advertise the approval header, got %q", got)
	}
}
