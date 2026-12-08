package remotehost

// controller_test.go：桌面侧装配的正确性。
//
// 这里覆盖的是「不该出错的地方」而不是链路性能：
//   - 开关语义（开启自动建设备、关闭保留设备）
//   - 轮换/吊销后必须重启隧道（否则网关侧旧串仍然有效）
//   - endpoint.json 的写入与清理
//
// 完整的「手机→网关→桌面」字节链路在 internal/gateway/server_test.go 里验证，
// 那边用的是真实的 TunnelClient，不需要在这里重复。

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
// 结果缓存进包级变量（internal/config/env.go:38-60），所以同一进程内
// 后续测试看到的仍是第一个 home。必须显式覆盖 remote.json 的路径，
// 否则测试之间会共享设备表（表现为「remove 之后还剩 2 台设备」）。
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
	// 空状态不该自带设备：设备由用户点「开启」时才生成（见 SetEnabled）。
	if len(st.Devices) != 0 {
		t.Fatalf("Devices = %d on fresh state, want 0", len(st.Devices))
	}

	// 再读一次应当一致（没有隐式写入）。
	st2, err := c.LoadState()
	if err != nil {
		t.Fatalf("LoadState (second): %v", err)
	}
	if st2.Enabled != st.Enabled || len(st2.Devices) != len(st.Devices) {
		t.Fatalf("state changed between loads: %+v vs %+v", st, st2)
	}
}

func TestController_PairingURL(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}

	// 手动注入一个设备与网关地址（不经过 SetEnabled，因为它会真的起服务）。
	c.mu.Lock()
	st := c.state
	st.Gateway = "wss://cofellow-gateway.your-domain.example/agent"
	var dev remote.Device
	st, dev, _ = remote.AddDevice(st, "Pixel 9")
	c.state = st
	c.mu.Unlock()

	if err := remote.Save(st); err != nil {
		t.Fatalf("Save: %v", err)
	}

	url := c.PairingURL(dev.DeviceID)
	want := "https://cofellow-gateway.your-domain.example/c/" + dev.Capability + "/"
	if url != want {
		t.Fatalf("PairingURL = %q, want %q", url, want)
	}
}

func TestController_PairingURLEmptyForUnknownDevice(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if got := c.PairingURL("dev_nope"); got != "" {
		t.Fatalf("PairingURL(unknown) = %q, want empty", got)
	}
}

func TestController_RotateUpdatesGeneration(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}

	c.mu.Lock()
	st := c.state
	var dev remote.Device
	st, dev, _ = remote.AddDevice(st, "test")
	c.state = st
	c.mu.Unlock()
	if err := remote.Save(st); err != nil {
		t.Fatalf("Save: %v", err)
	}

	oldCap := dev.Capability
	rotated, err := c.RotateDevice(context.Background(), dev.DeviceID)
	if err != nil {
		t.Fatalf("RotateDevice: %v", err)
	}

	found := false
	for _, d := range rotated.Devices {
		if d.DeviceID == dev.DeviceID {
			found = true
			if d.Capability == oldCap {
				t.Fatalf("capability unchanged after rotate")
			}
			if d.Generation != 2 {
				t.Fatalf("Generation = %d, want 2", d.Generation)
			}
		}
	}
	if !found {
		t.Fatalf("device missing after rotate")
	}

	// 落盘必须持久：重启桌面后轮换结果要还在。
	reloaded, err := remote.Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	for _, d := range reloaded.Devices {
		if d.DeviceID == dev.DeviceID && d.Capability == oldCap {
			t.Fatalf("rotate not persisted: old capability still on disk")
		}
	}
}

func TestController_RemoveDevice(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}

	c.mu.Lock()
	st := c.state
	var dev remote.Device
	st, dev, _ = remote.AddDevice(st, "test")
	c.state = st
	c.mu.Unlock()
	if err := remote.Save(st); err != nil {
		t.Fatalf("Save: %v", err)
	}

	removed, err := c.RemoveDevice(context.Background(), dev.DeviceID)
	if err != nil {
		t.Fatalf("RemoveDevice: %v", err)
	}
	if len(removed.Devices) != 0 {
		t.Fatalf("Devices = %d after remove, want 0", len(removed.Devices))
	}
}

func TestController_SetDeviceLabel(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}

	c.mu.Lock()
	st := c.state
	var dev remote.Device
	st, dev, _ = remote.AddDevice(st, "")
	c.state = st
	c.mu.Unlock()
	if err := remote.Save(st); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if err := c.SetDeviceLabel(dev.DeviceID, "Pixel 9"); err != nil {
		t.Fatalf("SetDeviceLabel: %v", err)
	}
	got := c.State()
	for _, d := range got.Devices {
		if d.DeviceID == dev.DeviceID && d.Label != "Pixel 9" {
			t.Fatalf("Label = %q, want Pixel 9", d.Label)
		}
	}

	if err := c.SetDeviceLabel("dev_nope", "x"); err == nil {
		t.Fatalf("SetDeviceLabel on unknown device returned nil error")
	}
}

// TestController_SetGateway_NormalizesAndPersists 钉住「设置页改地址」的落盘语义。
//
// 三件事必须同时成立：
//   - 存进 remote.json 的是隧道能拨的 ws/wss 形式（否则启动时无限重连失败）；
//   - 再次 LoadState 读到的是同一个值（用户改完重启仍生效）；
//   - 非法地址不落盘、原值不变（填错不该污染配置）。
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

	// 重新从磁盘读：地址必须持久化，否则用户改完重启就回到编译期默认值。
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
	after, err := remote.Load()
	if err != nil {
		t.Fatalf("remote.Load after failed SetGateway: %v", err)
	}
	if after.Gateway != "wss://gw.example/agent" {
		t.Fatalf("persisted Gateway = %q after failed SetGateway, want unchanged", after.Gateway)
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
//
// 「默认」的定义容易写偏：不是「清空」，而是打包者注入的那个部署地址。
// 这里同时钉住两件事——值回到 DefaultGatewayURL（且已规范化），
// 以及加载路径上的 NormalizedDefaultGatewayURL 与之口径一致
// （界面靠后者判断「要不要显示恢复默认」）。
func TestController_ResetGateway_RestoresBuiltinDefault(t *testing.T) {
	prev := DefaultGatewayURL
	t.Cleanup(func() { DefaultGatewayURL = prev })
	// 打包者只填域名是合法写法：重置路径必须顺带规范化。
	DefaultGatewayURL = "gw.example"

	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	// 先改成一个偏离默认的地址。
	if _, err := c.SetGateway(context.Background(), "wss://custom.example/agent"); err != nil {
		t.Fatalf("SetGateway: %v", err)
	}

	st, err := c.ResetGateway(context.Background())
	if err != nil {
		t.Fatalf("ResetGateway: %v", err)
	}
	if st.Gateway != "wss://gw.example/agent" {
		t.Fatalf("Gateway = %q after reset, want wss://gw.example/agent", st.Gateway)
	}

	// 持久化：重置之后重启（重新读文件）仍是默认值。
	reloaded, err := remote.Load()
	if err != nil {
		t.Fatalf("remote.Load: %v", err)
	}
	if reloaded.Gateway != "wss://gw.example/agent" {
		t.Fatalf("persisted Gateway = %q after reset, want the default", reloaded.Gateway)
	}

	// 界面判断「是否偏离默认」用的口径必须与保存结果一致。
	if got := NormalizedDefaultGatewayURL(); got != "wss://gw.example/agent" {
		t.Fatalf("NormalizedDefaultGatewayURL() = %q, want the normalized default", got)
	}
}

// TestController_ResetGateway_NoBuiltinDefaultClears 没有构建期默认值时重置等于清空。
//
// 公开仓库的默认值是空串（不自建远控）。此时「恢复默认」语义就是
// 「不连网关，只留本机服务」——而不是把按钮藏起来却留一个错误地址。
func TestController_ResetGateway_NoBuiltinDefaultClears(t *testing.T) {
	prev := DefaultGatewayURL
	t.Cleanup(func() { DefaultGatewayURL = prev })
	DefaultGatewayURL = ""

	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if _, err := c.SetGateway(context.Background(), "wss://custom.example/agent"); err != nil {
		t.Fatalf("SetGateway: %v", err)
	}

	st, err := c.ResetGateway(context.Background())
	if err != nil {
		t.Fatalf("ResetGateway: %v", err)
	}
	if st.Gateway != "" {
		t.Fatalf("Gateway = %q after reset with no builtin default, want empty", st.Gateway)
	}
	if got := NormalizedDefaultGatewayURL(); got != "" {
		t.Fatalf("NormalizedDefaultGatewayURL() = %q, want empty", got)
	}
}

// TestController_ResetGateway_InvalidBuiltinFallsBackToEmpty 默认值非法时不崩、不回落到坏值。
func TestController_ResetGateway_InvalidBuiltinFallsBackToEmpty(t *testing.T) {
	prev := DefaultGatewayURL
	t.Cleanup(func() { DefaultGatewayURL = prev })
	DefaultGatewayURL = "ftp://gw.example"

	if got := NormalizedDefaultGatewayURL(); got != "" {
		t.Fatalf("NormalizedDefaultGatewayURL() = %q for invalid default, want empty", got)
	}

	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if _, err := c.SetGateway(context.Background(), "wss://custom.example/agent"); err != nil {
		t.Fatalf("SetGateway: %v", err)
	}
	// 默认值非法时 ResetGateway 会把它交给 SetGateway，后者返回错误且不落盘。
	if _, err := c.ResetGateway(context.Background()); err == nil {
		t.Fatalf("ResetGateway with invalid builtin default returned nil error")
	}
	if got := c.State().Gateway; got != "wss://custom.example/agent" {
		t.Fatalf("Gateway = %q after failed reset, want unchanged", got)
	}
}

func TestController_SetEnabledFalseKeepsDevices(t *testing.T) {
	c := setupController(t)
	if _, err := c.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}

	c.mu.Lock()
	st := c.state
	var dev remote.Device
	st, dev, _ = remote.AddDevice(st, "keep me")
	c.state = st
	c.mu.Unlock()
	if err := remote.Save(st); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// 关闭必须保留设备：关闭功能 ≠ 撤销授权。
	// 用户下次重新开启时不该被迫重新配对。
	stAfter, err := c.SetEnabled(context.Background(), false)
	if err != nil {
		t.Fatalf("SetEnabled(false): %v", err)
	}
	if len(stAfter.Devices) != 1 {
		t.Fatalf("Devices = %d after disable, want 1 (must be kept)", len(stAfter.Devices))
	}
	if stAfter.Devices[0].Capability != dev.Capability {
		t.Fatalf("capability changed by disable")
	}
}

func TestHTTPBaseFromGateway(t *testing.T) {
	cases := []struct{ in, want string }{
		{"wss://cofellow-gateway.your-domain.example/agent", "https://cofellow-gateway.your-domain.example"},
		{"ws://127.0.0.1:5745/agent", "http://127.0.0.1:5745"},
		{"wss://host/agent?x=1", "https://host"},
		// 用户可能直接填 HTTP 形式的网关地址（浏览器里复制来的）。
		// 早期只认 ws/wss，这种写法会静默返回空串，导致二维码生成失败。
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
	// endpoint.json 的路径来自 config.AppHome()，它缓存了首次解析结果，
	// 因此这里同样用 SetCustomAppHome 显式重定向（而不是 t.Setenv）。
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

	// endpoint.json 里**绝不能**出现 capability：那是手机凭据，
	// 而这个文件是给本机调试工具读的（用户可能随手分享出去）。
	if strings.Contains(string(data), "capability") {
		t.Fatalf("endpoint.json contains a capability field; got:\n%s", data)
	}

	removeEndpoint()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("endpoint file still exists after removeEndpoint")
	}
}

func TestController_ShutdownIsIdempotent(t *testing.T) {
	c := setupController(t)
	// 从未启动过也要能安全关闭。
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown on never-started controller: %v", err)
	}
	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown (second): %v", err)
	}
}

// TestControllerTouchDeviceUpdatesLastSeen 验证「最后活跃」回写与节流。
//
// 界面上的「从未连接」曾长期存在，因为 LastSeenAt 没有任何写入方：
// 网关不把 deviceId 告诉桌面，桌面也没有回调。这里钉住三件事：
// 写入生效、未知设备不产生副作用、短时间内的重复上报被节流。
func TestControllerTouchDeviceUpdatesLastSeen(t *testing.T) {
	isolateRemoteState(t)

	ctrl := NewController(webapi.Mounted{}, "", t.TempDir(), nil)
	if _, err := ctrl.LoadState(); err != nil {
		t.Fatal(err)
	}
	st, dev, err := ctrl.AddDevice(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Devices) != 1 || !st.Devices[0].LastSeenAt.IsZero() {
		t.Fatalf("new device should start with zero lastSeen, got %+v", st.Devices)
	}

	ctrl.touchDevice(dev.DeviceID)

	first := ctrl.State().Devices[0].LastSeenAt
	if first.IsZero() {
		t.Fatal("LastSeenAt was not written")
	}
	if time.Since(first) > time.Minute {
		t.Errorf("LastSeenAt = %v, want about now", first)
	}

	// 节流窗口内的再次上报不改写（否则每个 SSE 事件都是一次 fsync）。
	ctrl.touchDevice(dev.DeviceID)
	if got := ctrl.State().Devices[0].LastSeenAt; !got.Equal(first) {
		t.Errorf("touches must be throttled: %v -> %v", first, got)
	}

	// 未知设备不产生副作用（设备可能刚被吊销）。
	ctrl.lastTouch = time.Time{}
	ctrl.touchDevice("dev_missing")
	if got := ctrl.State().Devices[0].LastSeenAt; !got.Equal(first) {
		t.Error("touching an unknown device must not change the state")
	}
}

// TestRemoveEndpointKeepsOtherProcessesFile 钉住发现文件的归属判断。
//
// 桌面重启时旧进程的注销可能晚于新进程的 Start。无条件删除会让
// 新进程刚写的 endpoint.json 消失——现场表现为「远控开着，但
// endpoint.json 不存在」，本机调试工具找不到地址。
func TestRemoveEndpointKeepsOtherProcessesFile(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	path := EndpointFilePath()

	// 另一个进程写的文件：本进程的注销不能删它。
	other := Endpoint{Addr: "127.0.0.1:1", PID: os.Getpid() + 1, StartedAt: time.Now().UTC()}
	if err := writeEndpoint(other); err != nil {
		t.Fatal(err)
	}
	removeEndpoint()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("removeEndpoint deleted another process's file: %v", err)
	}

	// 本进程写的文件：照常删除。
	mine := other
	mine.PID = os.Getpid()
	if err := writeEndpoint(mine); err != nil {
		t.Fatal(err)
	}
	removeEndpoint()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("removeEndpoint did not delete our own file (err=%v)", err)
	}
}
