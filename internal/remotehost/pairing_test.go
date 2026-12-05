package remotehost

import (
	"bytes"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/remote"
	"liyp.cc/cofellow/internal/webapi"
)

// newControllerWithState 构造一个使用独立 remote.json 的 Controller。
//
// 与 controller_test.go 的 setupController 重复是刻意的：两个文件覆盖
// 不同关注点（开关语义 vs 配对载荷），各自独立可读比共享 helper 更重要。
func newControllerWithState(t *testing.T) *Controller {
	t.Helper()
	path := t.TempDir() + "/" + remote.RemoteFileName
	restore := remote.SetStatePath(path)
	t.Cleanup(restore)
	return NewController(webapi.Mounted{}, "", "", func(string, ...any) {})
}

func TestLastSeenText(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		{"never", time.Time{}, "从未连接"},
		{"just now", now.Add(-10 * time.Second), "刚刚"},
		{"minutes", now.Add(-3 * time.Minute), "3 分钟前"},
		{"hours", now.Add(-2 * time.Hour), "2 小时前"},
		{"days", now.Add(-50 * time.Hour), "2 天前"},
		{"future clock skew", now.Add(time.Minute), "刚刚"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LastSeenText(tc.at, now); got != tc.want {
				t.Fatalf("LastSeenText = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPairingQR_NoDevice(t *testing.T) {
	c := newControllerWithState(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}

	p := c.PairingQR()
	// 没有设备时不该产生二维码：手机扫一个空码比看到明确的「无设备」更糟。
	if p.PNG != nil {
		t.Fatalf("PNG generated without a device")
	}
	if p.Err == nil {
		t.Fatalf("Err is nil for a state without devices")
	}
}

func TestPairingQR_ProducesPNG(t *testing.T) {
	c := newControllerWithState(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}

	c.mu.Lock()
	st := c.state
	st.Gateway = "wss://cofellow-gateway.your-domain.example/agent"
	var err error
	st, _, err = remote.AddDevice(st, "Pixel 9")
	if err != nil {
		c.mu.Unlock()
		t.Fatalf("AddDevice: %v", err)
	}
	c.state = st
	c.mu.Unlock()
	if err := remote.Save(st); err != nil {
		t.Fatalf("Save: %v", err)
	}

	p := c.PairingQR()
	if p.Err != nil {
		t.Fatalf("PairingQR: %v", p.Err)
	}
	if p.URL == "" {
		t.Fatalf("URL is empty")
	}
	// PNG 魔数：89 50 4E 47
	if len(p.PNG) < 4 || !bytes.Equal(p.PNG[:4], []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("PNG does not start with PNG magic")
	}
	// 256px 的单色二维码 PNG 压缩后只有几百字节——这是正常的。
	// 阈值只用来区分「真实位图」与「几乎是空的文件」。
	if len(p.PNG) < 200 {
		t.Fatalf("PNG suspiciously small: %d bytes", len(p.PNG))
	}
}

func TestStatus_ReflectsState(t *testing.T) {
	c := newControllerWithState(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}

	c.mu.Lock()
	st := c.state
	st.Gateway = "wss://gw.example/agent"
	var dev remote.Device
	st, dev, _ = remote.AddDevice(st, "Pixel 9")
	c.state = st
	c.mu.Unlock()

	s := c.Status()
	if s.Running {
		t.Fatalf("Running = true before Start")
	}
	if s.DeviceCount != 1 {
		t.Fatalf("DeviceCount = %d, want 1", s.DeviceCount)
	}
	if s.DeviceID != dev.DeviceID {
		t.Fatalf("DeviceID = %q, want %q", s.DeviceID, dev.DeviceID)
	}
	if s.GatewayURL != "wss://gw.example/agent" {
		t.Fatalf("GatewayURL = %q", s.GatewayURL)
	}
	if s.PairingURL == "" {
		t.Fatalf("PairingURL empty with a device and gateway")
	}
}
