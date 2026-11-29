package remote

import (
	"testing"
	"time"
)

// TestNewDeviceIsPendingApproval 钉住核心约束：新设备默认未批准。
//
// capability 可能泄露（截图、剪贴板、转发的聊天记录），
// 「知道串」不等于「允许使用」——新设备必须先在本机被批准。
func TestNewDeviceIsPendingApproval(t *testing.T) {
	st, dev, err := AddDevice(State{}, "Pixel 9")
	if err != nil {
		t.Fatal(err)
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

	// 状态里的那一份也必须一致（AddDevice 返回的是副本）。
	if st.Devices[0].IsApproved() {
		t.Error("the device stored in state must not be approved")
	}
}

// TestLegacyDeviceIsApproved 验证升级兼容：分界时间之前创建设备视为已批准。
//
// 没有这条，升级到本版本的那一刻所有在用手机都会被锁在门外。
func TestLegacyDeviceIsApproved(t *testing.T) {
	legacy := Device{
		DeviceID:   "dev_old",
		Capability: "cap",
		CreatedAt:  ApprovalCutover.Add(-24 * time.Hour),
	}
	if !legacy.IsApproved() {
		t.Error("a device created before the cutover must be treated as approved")
	}

	fresh := Device{
		DeviceID:   "dev_new",
		Capability: "cap",
		CreatedAt:  ApprovalCutover.Add(24 * time.Hour),
	}
	if fresh.IsApproved() {
		t.Error("a device created after the cutover must not be approved")
	}
}

// TestApproveIsIdempotent 验证重复批准保留首次信息。
//
// 用户在桌面上可能连点两下「允许」；第二次不该改写批准时间与来源。
func TestApproveIsIdempotent(t *testing.T) {
	d := Device{DeviceID: "dev_1", CreatedAt: ApprovalCutover.Add(time.Hour)}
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

// TestApprovedDeviceStaysApprovedAfterRotate 验证轮换 capability 不改变批准状态。
//
// 轮换是「换一把钥匙」，不是「重新授权」——用户换串之后还要再点一次允许
// 会让人以为轮换把设备踢掉了。
func TestApprovedDeviceStaysApprovedAfterRotate(t *testing.T) {
	st, dev, err := AddDevice(State{}, "Pixel")
	if err != nil {
		t.Fatal(err)
	}
	st.Devices[0].Approve("192.168.1.9", time.Now())

	rotated, _, err := RotateDevice(st, dev.DeviceID)
	if err != nil {
		t.Fatal(err)
	}
	got := rotated.Devices[0]
	if got.Capability == dev.Capability {
		t.Fatal("capability did not change")
	}
	if !got.IsApproved() {
		t.Error("rotation must not revoke the approval")
	}
}
