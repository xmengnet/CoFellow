package remote

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestTunnelRunStopsWhenContextCancelled 钉住「取消必须真的断开」。
//
// DialContext 的 ctx 只在握手期间生效：握手成功后 cancel 不会关闭 socket，
// 读循环会一直阻塞到读超时（60 秒）。这曾经让 Stop / RestartTunnel
// 之后隧道继续转发，旧隧道的断开回调也迟到地覆盖新连接状态。
func TestTunnelRunStopsWhenContextCancelled(t *testing.T) {
	var registered atomic.Bool

	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		if _, _, err := conn.ReadMessage(); err == nil {
			registered.Store(true)
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	client := &TunnelClient{
		GatewayURL:  "ws" + strings.TrimPrefix(srv.URL, "http"),
		InstanceID:  "test",
		PairingCode: func() string { return "ignored" },
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = client.Run(ctx)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for !registered.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !registered.Load() {
		t.Fatal("tunnel never registered")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after ctx cancel: the established connection was not closed")
	}
}

// TestTunnelRequestCarriesIdentity 验证转发给本机的请求带上：隧道标记、配对码，
// 以及网关原样透传的设备身份头。这些是桌面内嵌 web 鉴权与设备登记的依据。
func TestTunnelRequestCarriesIdentity(t *testing.T) {
	var captured http.Header
	var mu sync.Mutex
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		captured = r.Header.Clone()
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer local.Close()

	client := &TunnelClient{
		LocalBase:   local.URL,
		PairingCode: func() string { return "the-pairing-code" },
	}
	// handleRequest 在 inflight 为 nil 时提前返回；初始化它让请求真正发出。
	client.inflight = make(map[string]context.CancelFunc)

	client.handleRequest(TunnelFrame{
		Type:   FrameHTTPRequest,
		ID:     "r1",
		Method: "GET",
		Path:   "/api/health",
		Headers: map[string][]string{
			DeviceIDHeader:   {"inst_phone"},
			DeviceNameHeader: {"Pixel 9"},
			DeviceKindHeader: {KindMobile},
		},
	})

	// 请求在 goroutine 里可能尚未完成，稍微等一下（httptest 本地极快）。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := captured != nil
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if captured == nil {
		t.Fatal("local web never received the forwarded request")
	}
	if captured.Get(ViaTunnelHeader) != "1" {
		t.Errorf("%s = %q, want 1", ViaTunnelHeader, captured.Get(ViaTunnelHeader))
	}
	if got := captured.Get(PairingCodeHeader); got != "the-pairing-code" {
		t.Errorf("%s = %q, want the-pairing-code", PairingCodeHeader, got)
	}
	if got := captured.Get(DeviceIDHeader); got != "inst_phone" {
		t.Errorf("%s = %q, want inst_phone", DeviceIDHeader, got)
	}
	if got := captured.Get(DeviceKindHeader); got != KindMobile {
		t.Errorf("%s = %q, want %s", DeviceKindHeader, got, KindMobile)
	}
}
