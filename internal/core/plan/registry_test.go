package plan

import (
	"context"
	"testing"
	"time"
)

// 计划模式必须按会话隔离（多会话并行后这是必然冲突点）：
// A 会话进入计划模式不能拦住 B 的写操作，两个会话的审批等待通道也不能互相覆盖。

func TestRegistryIsolatesPlanMode(t *testing.T) {
	reg := NewRegistry(nil)

	a := reg.For("sess_a")
	// 建 B 的 Controller，确认它不被 A 的计划模式影响。
	_ = reg.For("sess_b")

	if err := a.EnterPlanMode(); err != nil {
		t.Fatalf("enter plan mode failed: %v", err)
	}

	if !reg.IsInPlanModeFor("sess_a") {
		t.Fatal("A should be in plan mode")
	}
	if reg.IsInPlanModeFor("sess_b") {
		t.Fatal("B must not inherit A's plan mode")
	}
	// 无会话身份时退化为「任意会话」——这是 CLI/测试的历史路径。
	if !reg.IsInPlanModeFor("") {
		t.Fatal("empty session should fall back to any-session check")
	}
	if !reg.IsAnyInPlanMode() {
		t.Fatal("IsAnyInPlanMode should see A")
	}
}

// 两个会话可以同时提交方案并各自等待审批，互不覆盖。
func TestRegistryConcurrentApprovalsAreIndependent(t *testing.T) {
	reg := NewRegistry(nil)
	a := reg.For("sess_a")
	b := reg.For("sess_b")

	for _, c := range []*Controller{a, b} {
		if err := c.EnterPlanMode(); err != nil {
			t.Fatalf("enter plan mode failed: %v", err)
		}
	}
	if err := a.ExitPlanMode("plan A", nil); err != nil {
		t.Fatalf("A submit failed: %v", err)
	}
	if err := b.ExitPlanMode("plan B", nil); err != nil {
		t.Fatalf("B submit failed: %v", err)
	}

	// 分别等待：若共用通道，先回答的会唤醒错误的等待者。
	type res struct {
		approval Approval
		err      error
	}
	chA := make(chan res, 1)
	chB := make(chan res, 1)
	go func() { ap, err := a.AwaitApproval(context.Background()); chA <- res{ap, err} }()
	go func() { ap, err := b.AwaitApproval(context.Background()); chB <- res{ap, err} }()

	// 等两个都进入等待。
	time.Sleep(50 * time.Millisecond)

	if err := b.ApprovePlan(); err != nil {
		t.Fatalf("approve B failed: %v", err)
	}
	if err := a.RejectPlan("no"); err != nil {
		t.Fatalf("reject A failed: %v", err)
	}

	pick := func(ch chan res, wantApproved bool, who string) {
		select {
		case r := <-ch:
			if r.err != nil {
				t.Fatalf("%s await failed: %v", who, r.err)
			}
			if r.approval.Approved != wantApproved {
				t.Fatalf("%s approved = %v, want %v", who, r.approval.Approved, wantApproved)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s never resumed", who)
		}
	}
	pick(chB, true, "B")
	pick(chA, false, "A")
}

// 回收会话必须解除它的阻塞等待（否则执行协程永久挂起）。
func TestRegistryCloseUnblocksWaiters(t *testing.T) {
	reg := NewRegistry(nil)
	a := reg.For("sess_a")
	if err := a.EnterPlanMode(); err != nil {
		t.Fatalf("enter plan mode failed: %v", err)
	}
	if err := a.ExitPlanMode("plan A", nil); err != nil {
		t.Fatalf("submit failed: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := a.AwaitApproval(context.Background())
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)

	reg.Close("sess_a")

	select {
	case <-done:
		// 解除即可，具体错误不关心。
	case <-time.After(2 * time.Second):
		t.Fatal("closing the session must unblock AwaitApproval")
	}
	if reg.Get("sess_a") != nil {
		t.Fatal("closed session should be removed from the registry")
	}
}

// 每个会话的 Controller 绑定自己的身份（方案落盘按会话分文件）。
func TestRegistryBindsSessionIdentity(t *testing.T) {
	reg := NewRegistry(nil)
	a := reg.For("sess_a")
	b := reg.For("sess_b")
	if a == b {
		t.Fatal("different sessions must get different controllers")
	}
	if again := reg.For("sess_a"); again != a {
		t.Fatal("same session should reuse its controller")
	}
}
