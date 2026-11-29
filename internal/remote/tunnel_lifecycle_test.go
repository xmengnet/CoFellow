package remote

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestTunnelRunStopsWhenContextCancelled 钉住「取消必须真的断开」。
//
// DialContext 的 ctx 只在握手期间生效：握手成功后 cancel 不会关闭 socket，
// 读循环会一直阻塞到读超时（60 秒）。这曾经让 Stop / RestartTunnel
// 之后隧道继续转发，旧隧道的断开回调也迟到地覆盖新连接状态
// ——界面报「网关离线」，手机却还能用。
func TestTunnelRunStopsWhenContextCancelled(t *testing.T) {
	var registered atomic.Bool

	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		// 读到 register 帧就标记，然后一直挂着不回任何东西：
		// 这模拟「网关安静地保持连接」，客户端只能靠取消来退出。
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
		GatewayURL: "ws" + strings.TrimPrefix(srv.URL, "http"),
		InstanceID: "test",
		Devices:    func() []RegisteredDevice { return nil },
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

// TestTunnelRequestReportsDeviceSeen 验证请求帧的 deviceId 会回调给桌面。
//
// 这是「最后活跃」唯一的来源：桌面看不到 capability，网关不告诉它
// 是哪台设备，界面上就只能永远显示「从未连接」。
func TestTunnelRequestReportsDeviceSeen(t *testing.T) {
	var got []string
	client := &TunnelClient{
		OnDeviceSeen: func(deviceID string) { got = append(got, deviceID) },
	}

	// 零值 TunnelClient 的 inflight 为 nil：handleRequest 在回调后立即返回，
	// 正好用来只验证回调语义（不涉及真实 HTTP 转发）。
	client.handleRequest(TunnelFrame{Type: FrameHTTPRequest, ID: "r1", Method: "GET", Path: "/", DeviceID: "dev_1"})
	client.handleRequest(TunnelFrame{Type: FrameHTTPRequest, ID: "r2", Method: "GET", Path: "/"})

	if len(got) != 1 || got[0] != "dev_1" {
		t.Fatalf("OnDeviceSeen calls = %v, want [dev_1]", got)
	}
}
