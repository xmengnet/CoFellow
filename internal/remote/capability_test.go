package remote

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tempStatePath 让本测试文件里的每个用例都拿到独立的 remote.json，
// 并保证退出时恢复包级覆盖（避免测试之间互相污染）。
func tempStatePath(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, RemoteFileName)
	restore := SetStatePath(path)
	t.Cleanup(restore)
	return path
}

func TestGenerateCapability_Shape(t *testing.T) {
	cap, err := GenerateCapability()
	if err != nil {
		t.Fatalf("GenerateCapability: %v", err)
	}
	if len(cap) != CapabilityEncodedLen() {
		t.Fatalf("length = %d, want %d (base64url of %d bytes)",
			len(cap), CapabilityEncodedLen(), CapabilityBytes)
	}
	if !ValidCapability(cap) {
		t.Fatalf("ValidCapability(%q) = false, want true", cap)
	}
}

func TestGenerateCapability_Unique(t *testing.T) {
	const n = 200
	seen := make(map[string]struct{}, n)
	for i := 0; i < n; i++ {
		cap, err := GenerateCapability()
		if err != nil {
			t.Fatalf("GenerateCapability: %v", err)
		}
		if _, dup := seen[cap]; dup {
			t.Fatalf("duplicate capability after %d generations: %q", i, cap)
		}
		seen[cap] = struct{}{}
	}
}

func TestValidCapability_Rejects(t *testing.T) {
	valid, err := GenerateCapability()
	if err != nil {
		t.Fatalf("GenerateCapability: %v", err)
	}

	cases := []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"too short", valid[:len(valid)-1]},
		{"too long", valid + "A"},
		{"contains slash (path traversal shape)", strings.Replace(valid, valid[:1], "/", 1)},
		{"contains dot", "." + valid[1:]},
		{"contains percent", "%" + valid[1:]},
		{"contains non-ascii", "é" + valid[1:]},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if ValidCapability(tc.in) {
				t.Fatalf("ValidCapability(%q) = true, want false", tc.in)
			}
		})
	}
}

func TestLoad_MissingFileIsZeroState(t *testing.T) {
	tempStatePath(t)

	st, err := Load()
	if err != nil {
		t.Fatalf("Load on missing file returned error: %v", err)
	}
	if st.Enabled {
		t.Fatalf("Enabled = true on fresh state, want false")
	}
	if len(st.Devices) != 0 {
		t.Fatalf("Devices = %d on fresh state, want 0", len(st.Devices))
	}
}

func TestLoad_CorruptFileIsError(t *testing.T) {
	path := tempStatePath(t)
	if err := os.WriteFile(path, []byte(`{"enabled":true,"devices":[`), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}

	// 半截 JSON 必须报错而不是回落零值：回落会静默吊销全部设备，
	// 用户下次发现手机连不上却查不到原因。
	if _, err := Load(); err == nil {
		t.Fatalf("Load on corrupt file returned nil error, want an error")
	}
}

func TestSave_RoundTripAndPermission(t *testing.T) {
	path := tempStatePath(t)

	st, dev, err := AddDevice(State{Enabled: true, Gateway: "wss://gw/agent"}, "Pixel 9")
	if err != nil {
		t.Fatalf("AddDevice: %v", err)
	}
	if err := Save(st); err != nil {
		t.Fatalf("Save: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("permission = %o, want 0600 (capability equals desktop control)", perm)
	}

	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !got.Enabled || got.Gateway != "wss://gw/agent" {
		t.Fatalf("round-trip lost top-level fields: %+v", got)
	}
	if len(got.Devices) != 1 || got.Devices[0].DeviceID != dev.DeviceID {
		t.Fatalf("round-trip devices = %+v, want the one added", got.Devices)
	}
	if got.Devices[0].Capability != dev.Capability {
		t.Fatalf("capability changed across round-trip")
	}
}

func TestAddDevice_InitialState(t *testing.T) {
	_, dev, err := AddDevice(State{}, "test")
	if err != nil {
		t.Fatalf("AddDevice: %v", err)
	}
	if !ValidCapability(dev.Capability) {
		t.Fatalf("capability %q is not a valid capability", dev.Capability)
	}
	if dev.Generation != 1 {
		t.Fatalf("initial Generation = %d, want 1", dev.Generation)
	}
	if !strings.HasPrefix(dev.DeviceID, "dev_") {
		t.Fatalf("DeviceID = %q, want a dev_ prefix", dev.DeviceID)
	}
}

func TestRotateDevice_InvalidatesOldCapability(t *testing.T) {
	st, dev, err := AddDevice(State{}, "test")
	if err != nil {
		t.Fatalf("AddDevice: %v", err)
	}
	oldCap := dev.Capability

	rotated, newDev, err := RotateDevice(st, dev.DeviceID)
	if err != nil {
		t.Fatalf("RotateDevice: %v", err)
	}

	if newDev.Capability == oldCap {
		t.Fatalf("capability unchanged after rotate")
	}
	if newDev.Generation != 2 {
		t.Fatalf("Generation = %d after rotate, want 2", newDev.Generation)
	}
	if !newDev.LastSeenAt.IsZero() {
		t.Fatalf("LastSeenAt not reset after rotate: %v", newDev.LastSeenAt)
	}

	// 旧串必须查不到：这是轮换的全部意义。
	if _, ok := FindByCapability(rotated, oldCap); ok {
		t.Fatalf("old capability still resolves after rotate")
	}
	if found, ok := FindByCapability(rotated, newDev.Capability); !ok || found.DeviceID != dev.DeviceID {
		t.Fatalf("new capability does not resolve to the same device")
	}
}

func TestRotateDevice_UnknownDevice(t *testing.T) {
	_, _, err := RotateDevice(State{}, "dev_nope")
	if err == nil {
		t.Fatalf("RotateDevice on unknown device returned nil error")
	}
	if !errorsIs(err, ErrNoDevice) {
		t.Fatalf("RotateDevice error = %v, want ErrNoDevice", err)
	}
}

func TestRemoveDevice(t *testing.T) {
	var st State
	var ids []string
	for i := 0; i < 3; i++ {
		var dev Device
		var err error
		st, dev, err = AddDevice(st, "phone")
		if err != nil {
			t.Fatalf("AddDevice: %v", err)
		}
		ids = append(ids, dev.DeviceID)
	}

	st, err := RemoveDevice(st, ids[1])
	if err != nil {
		t.Fatalf("RemoveDevice: %v", err)
	}
	if len(st.Devices) != 2 {
		t.Fatalf("Devices = %d after remove, want 2", len(st.Devices))
	}
	for _, d := range st.Devices {
		if d.DeviceID == ids[1] {
			t.Fatalf("removed device still present: %s", ids[1])
		}
	}

	if _, err := RemoveDevice(st, ids[1]); err == nil {
		t.Fatalf("RemoveDevice on already-removed device returned nil error")
	}
}

func TestFindByCapability_EmptyNeverMatches(t *testing.T) {
	var st State
	st, _, err := AddDevice(st, "phone")
	if err != nil {
		t.Fatalf("AddDevice: %v", err)
	}

	// 空串绝不能命中任何设备：网关会把「未带 capability」的请求也送进来，
	// 若空串能匹配就会变成一个后门。
	if _, ok := FindByCapability(st, ""); ok {
		t.Fatalf("empty capability matched a device")
	}
}

func TestFindByCapability_ReturnsCopy(t *testing.T) {
	var st State
	st, dev, err := AddDevice(st, "phone")
	if err != nil {
		t.Fatalf("AddDevice: %v", err)
	}

	got, ok := FindByCapability(st, dev.Capability)
	if !ok {
		t.Fatalf("FindByCapability missed the device")
	}
	got.Capability = "tampered"

	// 返回副本的语义：调用方改它不能影响状态。
	if st.Devices[0].Capability == "tampered" {
		t.Fatalf("FindByCapability returned a shared pointer, not a copy")
	}
}

func TestTouchDevice(t *testing.T) {
	var st State
	st, dev, err := AddDevice(st, "phone")
	if err != nil {
		t.Fatalf("AddDevice: %v", err)
	}

	at := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	st, err = TouchDevice(st, dev.DeviceID, at)
	if err != nil {
		t.Fatalf("TouchDevice: %v", err)
	}
	if !st.Devices[0].LastSeenAt.Equal(at) {
		t.Fatalf("LastSeenAt = %v, want %v", st.Devices[0].LastSeenAt, at)
	}

	if _, err := TouchDevice(st, "dev_nope", at); err == nil {
		t.Fatalf("TouchDevice on unknown device returned nil error")
	}
}

func TestState_NormalizeSortsByCreatedAt(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	st := State{Devices: []Device{
		{DeviceID: "dev_ccc", CreatedAt: base.Add(2 * time.Hour)},
		{DeviceID: "dev_aaa", CreatedAt: base},
		{DeviceID: "dev_bbb", CreatedAt: base.Add(time.Hour)},
	}}

	// normalize 是 Load 的收敛步骤；这里直接调它以覆盖排序逻辑。
	st.normalize()

	want := []string{"dev_aaa", "dev_bbb", "dev_ccc"}
	for i, d := range st.Devices {
		if d.DeviceID != want[i] {
			t.Fatalf("Devices[%d] = %s, want %s", i, d.DeviceID, want[i])
		}
	}
}

func TestState_NormalizeStableOnEqualCreatedAt(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	st := State{Devices: []Device{
		{DeviceID: "dev_zzz", CreatedAt: at},
		{DeviceID: "dev_aaa", CreatedAt: at},
	}}
	st.normalize()

	// 时间相同时按 DeviceID 排序：否则同一份状态两次 Load 的顺序可能不同，
	// 网关的同步帧与 UI 列表会看到不一致的顺序。
	if st.Devices[0].DeviceID != "dev_aaa" || st.Devices[1].DeviceID != "dev_zzz" {
		t.Fatalf("normalize not stable on equal CreatedAt: %+v", st.Devices)
	}
}

func TestSave_JSONShape(t *testing.T) {
	path := tempStatePath(t)

	var st State
	var err error
	st, _, err = AddDevice(State{Enabled: true}, "Pixel 9")
	if err != nil {
		t.Fatalf("AddDevice: %v", err)
	}
	if err := Save(st); err != nil {
		t.Fatalf("Save: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// 顶层字段名必须与文档 §4.4 一致；改名字会破坏手机/网关的兼容读取。
	for _, key := range []string{"enabled", "devices"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("remote.json missing top-level key %q; got keys %v", key, keysOf(raw))
		}
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// errorsIs 是 errors.Is 的薄包装，避免本文件再 import errors 只为两处断言。
func errorsIs(err, target error) bool {
	for err != nil {
		if err == target {
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
