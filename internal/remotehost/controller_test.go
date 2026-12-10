package remotehost

// controller_test.go：桌面侧装配的正确性。
//
// 覆盖「不该出错的地方」：
//   - 开关语义（开启生成配对码、关闭保留设备）
//   - 批准/吊销即时落盘
//   - 重置配对码保留设备批准
//   - 设备注册刷新描述与最后活跃
//
// 完整的「手机→网关→桌面」字节链路在 internal/gateway/server_test.go 里验证。

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/remote"
	"liyp.cc/cofellow/internal/webapi"
)

// setupController 构造一个使用独立 remote.json 的 Controller。
//
// 不能只靠 t.Setenv("COFELLOW_HOME")：config.AppHome() 会把第一次解析的
// 结果缓存进包级变量，所以同一进程内后续测试看到的仍是第一个 home。
// 必须显式覆盖 remote.json 的路径。
func setupController(t *testing.T) *Controller {
	t.Helper()

	path := filepath.Join(t.TempDir(), remote.RemoteFileName)
	restore := remote.SetStatePath(path)
	t.Cleanup(restore)

	return NewController(webapi.Mounted{}, "", "", func(string, ...any) {})
}

func TestController_LoadStateDefaultsToDisabled(t *testing.T) {
	c := setupController(t)

	st, err := c.LoadState()
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	// 默认必须关闭：远控是可选功能，不该在用户没点开时对外开端口。
	if st.Enabled {
		t.Fatalf("Enabled = true on fresh state, want false")
	}
	// LoadState 会确保配对码存在（否则 UI 无码可展示），但不应带设备。
	if !remote.ValidPairingCode(st.PairingCode) {
		t.Fatalf("fresh state should have a valid pairing code, got %q", st.PairingCode)
	}
	if len(st.Devices) != 0 {
		t.Fatalf("Devices = %d on fresh state, want 0", len(st.Devices))
	}

	// 再读一次：配对码稳定（ensureCode 幂等），而不是每次 LoadState 换一条。
	st2, err := c.LoadState()
	if err != nil {
		t.Fatalf("LoadState (second): %v", err)
	}
	if st2.PairingCode != st.PairingCode {
		t.Fatalf("pairing code changed between loads: %q vs %q", st.PairingCode, st2.PairingCode)
	}
}

func TestController_PairingURL(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}

	c.mu.Lock()
	st := c.state
	st.Gateway = "wss://cofellow-gateway.your-domain.example/agent"
	c.state = st
	c.mu.Unlock()
	if err := remote.Save(st); err != nil {
		t.Fatalf("Save: %v", err)
	}

	url := c.PairingURL()
	want := "https://cofellow-gateway.your-domain.example/c/" + st.PairingCode + "/"
	if url != want {
		t.Fatalf("PairingURL = %q, want %q", url, want)
	}
}

func TestController_PairingURLEmptyWithoutCode(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	// 清掉配对码与网关：任一缺失都应返回空（没有可扫的链接）。
	c.mu.Lock()
	st := c.state
	st.PairingCode = ""
	st.Gateway = ""
	c.state = st
	c.mu.Unlock()
	if got := c.PairingURL(); got != "" {
		t.Fatalf("PairingURL(no code/gateway) = %q, want empty", got)
	}
}

func TestController_RemoveDevice(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	dev := c.RegisterDevice(remote.DeviceInfo{DeviceID: "inst_a", Name: "test"})

	removed, err := c.RemoveDevice(context.Background(), dev.DeviceID)
	if err != nil {
		t.Fatalf("RemoveDevice: %v", err)
	}
	if len(removed.Devices) != 0 {
		t.Fatalf("Devices = %d after remove, want 0", len(removed.Devices))
	}
}

func TestController_RegisterDeviceUpdatesAndApproves(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}

	// 首次注册：未批准。
	dev := c.RegisterDevice(remote.DeviceInfo{DeviceID: "inst_a", Name: "Pixel", UserAgent: "UA"})
	if dev.IsApproved() {
		t.Fatal("a freshly registered device must not be approved")
	}

	// 批准后落盘。
	if _, err := c.ApproveDevice(context.Background(), dev.DeviceID, "1.2.3.4"); err != nil {
		t.Fatalf("ApproveDevice: %v", err)
	}
	got := c.State().Devices
	if len(got) != 1 || !got[0].IsApproved() {
		t.Fatalf("device not approved after ApproveDevice: %+v", got)
	}

	// 再次注册：保留批准状态，刷新描述。
	dev2 := c.RegisterDevice(remote.DeviceInfo{DeviceID: "inst_a", Name: "Pixel 9"})
	if !dev2.IsApproved() {
		t.Error("re-registration must preserve approval")
	}
	if dev2.Name != "Pixel 9" {
		t.Errorf("name not refreshed: %q", dev2.Name)
	}

	// 落盘持久：重新 Load 后仍是已批准。
	reloaded, err := remote.Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(reloaded.Devices) != 1 || !reloaded.Devices[0].IsApproved() {
		t.Fatalf("approval not persisted: %+v", reloaded.Devices)
	}
}

func TestController_ResetPairingCodeKeepsDevices(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	dev := c.RegisterDevice(remote.DeviceInfo{DeviceID: "inst_a"})
	if _, err := c.ApproveDevice(context.Background(), dev.DeviceID, ""); err != nil {
		t.Fatal(err)
	}
	oldCode := c.PairingCode()

	st, newCode, err := c.ResetPairingCode(context.Background())
	if err != nil {
		t.Fatalf("ResetPairingCode: %v", err)
	}
	if newCode == oldCode {
		t.Fatal("pairing code did not change")
	}
	if st.PairingCode != newCode {
		t.Fatal("state not updated with new code")
	}
	// 设备保留且仍批准。
	if len(st.Devices) != 1 || !st.Devices[0].IsApproved() {
		t.Fatalf("reset must keep approved devices: %+v", st.Devices)
	}
}

// TestController_SetGateway_NormalizesAndPersists 钉住「设置页改地址」的落盘语义。
func TestController_SetGateway_NormalizesAndPersists(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}

	st, err := c.SetGateway(context.Background(), "https://gw.example")
	if err != nil {
		t.Fatalf("SetGateway: %v", err)
	}
	if st.Gateway != "wss://gw.example/agent" {
		t.Fatalf("Gateway = %q, want wss://gw.example/agent", st.Gateway)
	}

	reloaded, err := remote.Load()
	if err != nil {
		t.Fatalf("remote.Load: %v", err)
	}
	if reloaded.Gateway != "wss://gw.example/agent" {
		t.Fatalf("persisted Gateway = %q, want wss://gw.example/agent", reloaded.Gateway)
	}

	// 非法协议：返回错误且不改变已存的值。
	if _, err := c.SetGateway(context.Background(), "ftp://gw.example"); err == nil {
		t.Fatalf("SetGateway with ftp scheme returned nil error")
	}
	if got := c.State().Gateway; got != "wss://gw.example/agent" {
		t.Fatalf("Gateway = %q after failed SetGateway, want unchanged", got)
	}
}

// TestController_SetGateway_EmptyMeansLocalOnly 空串是合法输入（只起本地 web）。
func TestController_SetGateway_EmptyMeansLocalOnly(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if _, err := c.SetGateway(context.Background(), "wss://gw.example/agent"); err != nil {
		t.Fatalf("SetGateway: %v", err)
	}

	st, err := c.SetGateway(context.Background(), "  ")
	if err != nil {
		t.Fatalf("SetGateway with blank: %v", err)
	}
	if st.Gateway != "" {
		t.Fatalf("Gateway = %q, want empty", st.Gateway)
	}
}

// TestController_ResetGateway_RestoresBuiltinDefault 重置必须回到构建期默认值。
func TestController_ResetGateway_RestoresBuiltinDefault(t *testing.T) {
	prev := DefaultGatewayURL
	t.Cleanup(func() { DefaultGatewayURL = prev })
	DefaultGatewayURL = "gw.example"

	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	st, err := c.ResetGateway(context.Background())
	if err != nil {
		t.Fatalf("ResetGateway: %v", err)
	}
	if st.Gateway != "wss://gw.example/agent" {
		t.Fatalf("Gateway = %q, want wss://gw.example/agent", st.Gateway)
	}
}

func TestController_SetEnabledFalseKeepsDevices(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	dev := c.RegisterDevice(remote.DeviceInfo{DeviceID: "inst_keep", Name: "keep me"})

	// 关闭必须保留设备：关闭功能 ≠ 撤销授权。
	stAfter, err := c.SetEnabled(context.Background(), false)
	if err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	if len(stAfter.Devices) != 1 {
		t.Fatalf("Devices = %d after disable, want 1 (must be kept)", len(stAfter.Devices))
	}
	if stAfter.Devices[0].DeviceID != dev.DeviceID {
		t.Fatalf("device changed by disable")
	}
}

func TestHTTPBaseFromGateway(t *testing.T) {
	cases := []struct{ in, want string }{
		{"wss://cofellow-gateway.your-domain.example/agent", "https://cofellow-gateway.your-domain.example"},
		{"ws://127.0.0.1:5745/agent", "http://127.0.0.1:5745"},
		{"wss://host/agent?x=1", "https://host"},
		{"https://host/agent", "https://host"},
		{"http://host:1234/agent", "http://host:1234"},
		{"", ""},
		{"nonsense", ""},
	}
	for _, tc := range cases {
		if got := httpBaseFromGateway(tc.in); got != tc.want {
			t.Fatalf("httpBaseFromGateway(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWriteAndRemoveEndpoint(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	ep := Endpoint{
		Addr:      "127.0.0.1:12345",
		BaseURL:   "http://127.0.0.1:12345",
		PID:       os.Getpid(),
		StartedAt: time.Now().UTC(),
	}
	if err := writeEndpoint(ep); err != nil {
		t.Fatalf("writeEndpoint: %v", err)
	}

	path := EndpointFilePath()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read endpoint file: %v", err)
	}
	var got Endpoint
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Addr != ep.Addr {
		t.Fatalf("Addr = %q, want %q", got.Addr, ep.Addr)
	}

	// endpoint.json 里**绝不能**出现配对码：那是手机接入凭据，
	// 而这个文件是给本机调试工具读的（用户可能随手分享出去）。
	if strings.Contains(string(data), "pairingCode") || strings.Contains(string(data), "capability") {
		t.Fatalf("endpoint.json contains a credential field; got:\n%s", data)
	}

	removeEndpoint()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("endpoint file still exists after removeEndpoint")
	}
}

func TestController_ShutdownIsIdempotent(t *testing.T) {
	c := setupController(t)
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown on never-started controller: %v", err)
	}
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown (second): %v", err)
	}
}

// TestControllerRegisterDeviceRefreshesLastSeen 验证「最后活跃」由设备注册回写。
func TestControllerRegisterDeviceRefreshesLastSeen(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatal(err)
	}
	dev := c.RegisterDevice(remote.DeviceInfo{DeviceID: "inst_seen"})
	if dev.LastSeenAt.IsZero() {
		t.Fatal("LastSeenAt was not set on registration")
	}
	if time.Since(dev.LastSeenAt) > time.Minute {
		t.Errorf("LastSeenAt = %v, want about now", dev.LastSeenAt)
	}
}
