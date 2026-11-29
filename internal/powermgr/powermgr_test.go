package powermgr

import "testing"

// fakeKeeper 记录 Acquire 次数，并统计 release 的实际调用次数。
type fakeKeeper struct {
	acquires int
	releases int
	reasons  []string
}

func (f *fakeKeeper) Acquire(reason string) func() {
	f.acquires++
	f.reasons = append(f.reasons, reason)
	var once bool
	return func() {
		if once {
			return
		}
		once = true
		f.releases++
	}
}

// 开关打开持锁、关闭放锁，且正好成对。
func TestManagerAcquireReleasePairs(t *testing.T) {
	k := &fakeKeeper{}
	m := New(k)

	if !m.SetEnabled(true) {
		t.Fatal("首次开启应报告状态变化")
	}
	if k.acquires != 1 {
		t.Fatalf("开启后 Acquire 次数 = %d, want 1", k.acquires)
	}
	if !m.Enabled() {
		t.Fatal("Enabled 应为 true")
	}

	if !m.SetEnabled(false) {
		t.Fatal("关闭应报告状态变化")
	}
	if k.releases != 1 {
		t.Fatalf("关闭后 release 次数 = %d, want 1", k.releases)
	}
	if m.Enabled() {
		t.Fatal("Enabled 应为 false")
	}
}

// 重复设置同一状态不应重复调用平台能力。
//
// 配置热更新每帧都可能走这条路径；重复 Acquire 会让系统电源面板反复刷新。
func TestManagerIdempotentSetEnabled(t *testing.T) {
	k := &fakeKeeper{}
	m := New(k)

	if !m.SetEnabled(true) {
		t.Fatal("首次开启应报告变化")
	}
	for i := 0; i < 5; i++ {
		if m.SetEnabled(true) {
			t.Fatal("重复开启不应报告变化")
		}
	}
	if k.acquires != 1 {
		t.Fatalf("重复开启后 Acquire 次数 = %d, want 1", k.acquires)
	}

	// 从 true 切到 false 是一次真实变化，必须报告；其后的重复关闭不应再报。
	if !m.SetEnabled(false) {
		t.Fatal("true→false 应报告变化")
	}
	for i := 0; i < 4; i++ {
		if m.SetEnabled(false) {
			t.Fatal("重复关闭不应报告变化")
		}
	}
	if k.releases != 1 {
		t.Fatalf("重复关闭后 release 次数 = %d, want 1", k.releases)
	}
}

// 开关开→关→开，第二次开启要重新拿到锁，且第一次的 release 已被调用。
func TestManagerReacquireAfterToggle(t *testing.T) {
	k := &fakeKeeper{}
	m := New(k)

	m.SetEnabled(true)
	m.SetEnabled(false)
	m.SetEnabled(true)

	if k.acquires != 2 {
		t.Errorf("来回切换后 Acquire 次数 = %d, want 2", k.acquires)
	}
	if k.releases != 1 {
		t.Errorf("释放次数 = %d, want 1（第二次的锁还应持有）", k.releases)
	}
	if !m.Enabled() {
		t.Error("最终应为持锁状态")
	}
}

// 没有平台能力时（Web / CLI / 无头测试）整体惰性，不 panic。
func TestManagerWithoutKeeperIsInert(t *testing.T) {
	m := New(nil)

	if !m.SetEnabled(true) {
		t.Fatal("状态仍应记录，便于界面回显")
	}
	if !m.Enabled() {
		t.Fatal("Enabled 应为 true")
	}
	if !m.SetEnabled(false) {
		t.Fatal("关闭应报告变化")
	}
}

// nil Manager 可安全调用：宿主某些路径（CLI）不会注入。
func TestNilManagerIsSafe(t *testing.T) {
	var m *Manager
	if m.SetEnabled(true) {
		t.Error("nil Manager 不应报告变化")
	}
	if m.Enabled() {
		t.Error("nil Manager 的 Enabled 应为 false")
	}
}

// Acquire 拿到的 reason 应可读，便于用户理解是谁在阻止休眠。
func TestManagerPassesReadableReason(t *testing.T) {
	k := &fakeKeeper{}
	m := New(k)
	m.SetEnabled(true)

	if len(k.reasons) != 1 {
		t.Fatalf("reasons = %v", k.reasons)
	}
	if k.reasons[0] == "" {
		t.Error("reason 不能为空，否则系统电源面板里无法识别来源")
	}
}
