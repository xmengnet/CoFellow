package gateway

import (
	"io"
	"net/http"
	"testing"

	"liyp.cc/cofellow/internal/remote"
)

// 这一组测试钉住网关的职责边界：它只按配对码路由，**不判断设备是否被批准**。
// 设备准入（新设备待批准 / 403 device-pending-approval）现在发生在桌面内嵌 web
// 的鉴权闸门里（见 internal/webapi 的 deviceauth_test.go），网关对此无感。

// TestGatewayForwardsRegardlessOfDeviceApproval 验证：网关只看配对码。
//
// 未带任何设备身份头、也没被「批准」过的请求，只要配对码有桌面声明，网关就转发。
// 是否放行由桌面内嵌 web 决定（网关不持有设备白名单）。
func TestGatewayForwardsRegardlessOfDeviceApproval(t *testing.T) {
	gw, _ := startGateway(t)

	code := deviceFor(t)
	_ = startFakeDesktop(t, gw.URL, code)

	resp, err := http.Get(gw.URL + "/c/" + code + "/echo")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (gateway routes by pairing code only)", resp.StatusCode)
	}
	if got := resp.Header.Get("X-CoFellow-Pending-Approval"); got != "" {
		t.Errorf("gateway must not inject the approval header, got %q", got)
	}
}

// TestGatewayUnknownCodeIs404 验证未知配对码仍是 404。
func TestGatewayUnknownCodeIs404(t *testing.T) {
	gw, _ := startGateway(t)

	code, err := remote.GeneratePairingCode()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(gw.URL + "/c/" + code + "/api/sessions")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	if got := resp.Header.Get("X-CoFellow-Pending-Approval"); got != "" {
		t.Errorf("404 must not advertise the approval header, got %q", got)
	}
}
