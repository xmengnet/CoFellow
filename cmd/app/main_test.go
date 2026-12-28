package main

import (
	"testing"

	"liyp.cc/cofellow/internal/powermgr"
)

// fakeKeeper 记录平台能力调用次数；Acquire 在应用就绪前被调用即视为回归。
type fakeKeeper struct {
	acquires int
}

func (f *fakeKeeper) Acquire(string) func() {
	f.acquires++
	return func() {}
}

// TestApplyKeepAwakeOnReady_DefersUntilReady 锁定启动顺序：
// keepAwake=true 的用户在应用未就绪时不得调用平台能力，
// 否则 mygo 的 needsApp 会 panic，进程以退出码 2 静默退出。
func TestApplyKeepAwakeOnReady_DefersUntilReady(t *testing.T) {
	k := &fakeKeeper{}
	mgr := powermgr.New(k)

	var scheduled []func()
	applyKeepAwakeOnReady(mgr, func(fn func()) { scheduled = append(scheduled, fn) }, func() bool { return true })

	if k.acquires != 0 {
		t.Fatalf("应用就绪前调用了 Acquire %d 次；mygo 会在此时 panic", k.acquires)
	}
	if len(scheduled) != 1 {
		t.Fatalf("应恰好登记 1 个就绪回调，got %d", len(scheduled))
	}

	scheduled[0]()
	if k.acquires != 1 {
		t.Fatalf("就绪后 Acquire 次数 = %d, want 1", k.acquires)
	}
}

// TestApplyKeepAwakeOnReady_ReadsLatestConfig 回调里读到的必须是
// 就绪时刻的最新配置，而不是装配时刻的快照。
func TestApplyKeepAwakeOnReady_ReadsLatestConfig(t *testing.T) {
	k := &fakeKeeper{}
	mgr := powermgr.New(k)

	on := false
	var scheduled []func()
	applyKeepAwakeOnReady(mgr, func(fn func()) { scheduled = append(scheduled, fn) }, func() bool { return on })

	on = true // 装配完成到应用就绪之间，配置被外部改开（热更新链路）。
	scheduled[0]()

	if k.acquires != 1 {
		t.Fatalf("就绪回调应读到最新配置；Acquire 次数 = %d, want 1", k.acquires)
	}
}

// TestApplyKeepAwakeOnReady_DisabledIsInert 关闭时不应触碰平台能力。
func TestApplyKeepAwakeOnReady_DisabledIsInert(t *testing.T) {
	k := &fakeKeeper{}
	mgr := powermgr.New(k)

	var scheduled []func()
	applyKeepAwakeOnReady(mgr, func(fn func()) { scheduled = append(scheduled, fn) }, func() bool { return false })
	scheduled[0]()

	if k.acquires != 0 {
		t.Fatalf("关闭状态下 Acquire 次数 = %d, want 0", k.acquires)
	}
	if mgr.Enabled() {
		t.Fatal("关闭状态下不应处于持锁状态")
	}
}

// TestACPSubcommandArgs 锁定「acp 子命令在单实例锁之前被识别」。
//
// 识别晚了会怎样：第二个编辑器窗口启动的 Agent 抢不到 GUI 单实例锁，
// 直接静默退出，编辑器里表现为「Agent 起不来」。
func TestACPSubcommandArgs(t *testing.T) {
	cases := []struct {
		name    string
		argv    []string
		wantOK  bool
		wantArg []string
	}{
		{"无参数", []string{"cofellow"}, false, nil},
		{"普通启动", []string{"cofellow", "--flag"}, false, nil},
		{"acp 无附加参数", []string{"cofellow", "acp"}, true, []string{}},
		{"acp 带 cwd", []string{"cofellow", "acp", "--cwd", "/tmp"}, true, []string{"--cwd", "/tmp"}},
		{"acp 带 login", []string{"cofellow", "acp", "--login"}, true, []string{"--login"}},
		{"acp 不在首位", []string{"cofellow", "--flag", "acp"}, false, nil},
	}
	for _, c := range cases {
		args, ok := acpSubcommandArgs(c.argv)
		if ok != c.wantOK {
			t.Errorf("%s: ok = %v，期望 %v", c.name, ok, c.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if len(args) != len(c.wantArg) {
			t.Errorf("%s: args = %v，期望 %v", c.name, args, c.wantArg)
			continue
		}
		for i := range args {
			if args[i] != c.wantArg[i] {
				t.Errorf("%s: args[%d] = %q，期望 %q", c.name, i, args[i], c.wantArg[i])
			}
		}
	}
}
