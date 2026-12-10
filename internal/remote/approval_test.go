package remote

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestNewDeviceIsPendingApproval 钉住核心约束：新设备默认未批准。
//
// 配对码可能泄露（截图、剪贴板、转发的聊天记录），
// 「知道码」不等于「允许使用」——新设备必须先在本机被批准。
func TestNewDeviceIsPendingApproval(t *testing.T) {
	info := DeviceInfo{DeviceID: "inst_a", Name: "Pixel 9", Kind: KindMobile}
	st, dev, created := RegisterDevice(State{}, info, time.Now())
	if !created {
		t.Fatal("first registration must report created=true")
	}
	if dev.Approved {
		t.Error("a new device must not start approved")
	}
	if !dev.PendingApproval() {
		t.Error("PendingApproval must be true for a new device")
	}
	if dev.IsApproved() {
		t.Error("IsApproved must be false for a new device")
	}
	if st.Devices[0].IsApproved() {
		t.Error("the device stored in state must not be approved")
	}
}

// TestRegisterDeviceIsIdempotent 同一 deviceId 再次出现只刷新描述，不新建。
func TestRegisterDeviceIsIdempotent(t *testing.T) {
	st, dev, _ := RegisterDevice(State{}, DeviceInfo{DeviceID: "inst_a"}, time.Now())
	st.Devices[0].Approve("", time.Now())

	later := time.Now().Add(time.Hour)
	st2, dev2, created := RegisterDevice(st, DeviceInfo{DeviceID: "inst_a", Name: "Pixel 9", UserAgent: "UA"}, later)
	if created {
		t.Fatal("re-registering the same device must not create a new entry")
	}
	if len(st2.Devices) != 1 {
		t.Fatalf("device count = %d, want 1", len(st2.Devices))
	}
	if !dev2.IsApproved() {
		t.Error("re-registration must preserve approval")
	}
	if dev2.Name != "Pixel 9" || dev2.UserAgent != "UA" {
		t.Errorf("description not refreshed: name=%q ua=%q", dev2.Name, dev2.UserAgent)
	}
	if !dev2.LastSeenAt.Equal(later) {
		t.Error("LastSeenAt not refreshed")
	}
	_ = dev
}

// TestApproveIsIdempotent 验证重复批准保留首次信息。
func TestApproveIsIdempotent(t *testing.T) {
	d := Device{DeviceID: "inst_1"}
	first := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	d.Approve("192.168.1.9", first)

	if !d.Approved || !d.IsApproved() {
		t.Fatal("device not approved after Approve")
	}
	if !d.ApprovedAt.Equal(first) || d.ApprovedFrom != "192.168.1.9" {
		t.Fatalf("approval record = %v from %q", d.ApprovedAt, d.ApprovedFrom)
	}

	// 第二次批准：时间与来源都不变。
	d.Approve("10.0.0.1", first.Add(time.Hour))
	if !d.ApprovedAt.Equal(first) || d.ApprovedFrom != "192.168.1.9" {
		t.Errorf("second Approve overwrote the record: %v from %q", d.ApprovedAt, d.ApprovedFrom)
	}
}

// TestApprovedDeviceStaysApprovedAfterReset 验证重置配对码不改变设备批准状态。
//
// 重置是「换一把锁」，不是「驱逐屋子里的人」——已批准设备拿到新链接重新配对
// 后仍是已批准，不必再次点头。
func TestApprovedDeviceStaysApprovedAfterReset(t *testing.T) {
	st, dev, _ := RegisterDevice(State{}, DeviceInfo{DeviceID: "inst_a"}, time.Now())
	st.Devices[0].Approve("192.168.1.9", time.Now())
	oldCode, _ := GeneratePairingCode()
	st.PairingCode = oldCode

	reset, newCode, err := ResetPairingCode(st)
	if err != nil {
		t.Fatal(err)
	}
	if newCode == oldCode {
		t.Fatal("pairing code did not change")
	}
	got, ok := FindDevice(reset, dev.DeviceID)
	if !ok {
		t.Fatal("device disappeared after reset")
	}
	if !got.IsApproved() {
		t.Error("reset must not revoke the approval")
	}
}

// TestRemoveDeviceRemovesOne 吊销只影响目标设备。
func TestRemoveDeviceRemovesOne(t *testing.T) {
	st, _, _ := RegisterDevice(State{}, DeviceInfo{DeviceID: "a"}, time.Now())
	st, _, _ = RegisterDevice(st, DeviceInfo{DeviceID: "b"}, time.Now())
	st, err := RemoveDevice(st, "a")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Devices) != 1 || st.Devices[0].DeviceID != "b" {
		t.Fatalf("after remove: %+v", st.Devices)
	}
	if _, err := RemoveDevice(st, "missing"); err == nil {
		t.Fatal("removing a missing device must error")
	}
}

// TestMigrationFromLegacyCapabilityModel 验证旧格式（每设备一条 capability）迁移：
// 取第一条 capability 作配对码，清空旧设备表。
func TestMigrationFromLegacyCapabilityModel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, RemoteFileName)
	restore := SetStatePath(path)
	t.Cleanup(restore)

	legacyJSON := `{
      "enabled": true,
      "gateway": "wss://gw.example/agent",
      "devices": [
        {"deviceId":"dev_old","capability":"LEGACYCODE_abcdefghijklmnopqrstuvwxyz012345","generation":1,"createdAt":"2026-12-01T00:00:00Z","approved":true}
      ]
    }`
	if err := os.WriteFile(path, []byte(legacyJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if st.PairingCode != "LEGACYCODE_abcdefghijklmnopqrstuvwxyz012345" {
		t.Errorf("pairing code = %q, want migrated legacy capability", st.PairingCode)
	}
	if len(st.Devices) != 0 {
		t.Errorf("legacy devices must be cleared, got %d", len(st.Devices))
	}
}

// TestSaveRoundTrip 落盘后再读回，设备与配对码保持。
func TestSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, RemoteFileName)
	restore := SetStatePath(path)
	t.Cleanup(restore)

	code, _ := GeneratePairingCode()
	st := State{PairingCode: code}
	st, _, _ = RegisterDevice(st, DeviceInfo{DeviceID: "inst_a", Name: "Pixel"}, time.Now())
	st.Devices[0].Approve("", time.Now())
	if err := Save(st); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// mode 0600：同机其他账号不能读配对码。
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("perm = %o, want 600", perm)
	}

	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.PairingCode != code {
		t.Errorf("pairing code = %q, want %q", got.PairingCode, code)
	}
	if len(got.Devices) != 1 || !got.Devices[0].IsApproved() {
		t.Errorf("device round-trip failed: %+v", got.Devices)
	}

	// 落盘里不应再写 legacy capability 字段。
	raw, _ := os.ReadFile(path)
	var probe map[string]any
	_ = json.Unmarshal(raw, &probe)
	if devs, ok := probe["devices"].([]any); ok && len(devs) > 0 {
		if _, has := devs[0].(map[string]any)["capability"]; has {
			t.Error("saved device must not carry legacy capability field")
		}
	}
}
