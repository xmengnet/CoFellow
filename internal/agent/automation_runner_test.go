package agent

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/config"
)

func newTestRuntime(t *testing.T) *Runtime {
	t.Helper()
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	rt, err := NewRuntime(context.Background(), RuntimeConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	t.Cleanup(rt.Close)
	return rt
}

func waitAutomationRunCount(t *testing.T, store *automation.Store, id string, want int) *automation.Automation {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		a, ok := store.Get(id)
		if ok && a.RunCount >= want && !a.Running {
			return a
		}
		time.Sleep(10 * time.Millisecond)
	}
	a, _ := store.Get(id)
	t.Fatalf("automation did not finish in time: %+v", a)
	return nil
}

// TestRuntime_AutomationRunnerExecutes 验证定时任务真的跑了一轮 Agent 并落盘会话。
//
// 「立即运行」语义（automation-parity-spec §2.2 #6）：手动触发只累计展示次数与
// last_run，不推进原定时计划，也不把有限次任务收口成 completed。
func TestRuntime_AutomationRunnerExecutes(t *testing.T) {
	rt := newTestRuntime(t)

	auto, err := rt.Scheduler.CreateAutomation(automation.CreateOptions{
		Title:          "runner test",
		Prompt:         "hello from automation",
		PermissionMode: "yolo",
	})
	if err != nil {
		t.Fatalf("CreateAutomation failed: %v", err)
	}
	plannedNext := auto.NextRun

	if err := rt.Scheduler.Trigger(context.Background(), auto.ID); err != nil {
		t.Fatalf("Trigger failed: %v", err)
	}
	updated := waitAutomationRunCount(t, rt.Scheduler.Store(), auto.ID, 1)

	if updated.LastError != "" {
		t.Fatalf("automation failed: %q", updated.LastError)
	}
	if updated.LastOutput == "" {
		t.Fatal("expected automation output")
	}
	if updated.SessionID == "" {
		t.Fatal("expected automation to bind a session")
	}
	if _, err := rt.SessStore.LoadSession(updated.SessionID); err != nil {
		t.Fatalf("automation session was not persisted: %v", err)
	}
	if updated.Status != automation.StatusActive {
		t.Fatalf("manual run must not close the plan, status = %s", updated.Status)
	}
	if updated.ScheduledRunCount != 0 {
		t.Fatalf("manual run must not consume scheduled quota, got %d", updated.ScheduledRunCount)
	}
	if updated.NextRun.UnixMilli() != plannedNext.UnixMilli() {
		t.Fatalf("manual run moved the plan: %s -> %s", plannedNext, updated.NextRun)
	}

	// 运行台账必须能解释这一次执行。
	runs, err := rt.Scheduler.Store().ListRuns(auto.ID, 10)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected 1 run record, got %d", len(runs))
	}
	if runs[0].Trigger != automation.TriggerManual {
		t.Fatalf("trigger = %s, want manual", runs[0].Trigger)
	}
	if runs[0].Outcome != automation.OutcomeSucceeded {
		t.Fatalf("outcome = %s, want succeeded", runs[0].Outcome)
	}
	if runs[0].SessionID != updated.SessionID {
		t.Fatalf("run session = %q, want %q", runs[0].SessionID, updated.SessionID)
	}
}

// TestRuntime_RunNextOffPeak 验证闲时队列有真实消费入口，且无模型配置时也能明确报错。
func TestRuntime_RunNextOffPeak(t *testing.T) {
	rt := newTestRuntime(t)

	if _, _, err := rt.OffPeakQueue.EnqueueWithOptions(automation.OffPeakEnqueueOptions{
		Title:          "offpeak test",
		Prompt:         "hello from offpeak",
		PermissionMode: "guarded",
		WorkspacePath:  rt.workspacePath,
	}); err != nil {
		t.Fatalf("enqueue failed: %v", err)
	}

	finished, err := rt.RunNextOffPeak(context.Background())
	if err != nil {
		// 没有配置模型时这里必须是明确错误，不能伪装成成功。
		if finished == nil || finished.Status != automation.OffPeakFailed {
			t.Fatalf("unexpected failure state: %+v (err=%v)", finished, err)
		}
		return
	}
	if finished == nil {
		t.Fatal("expected a consumed off-peak task")
	}
	if finished.Status != automation.OffPeakCompleted && finished.Status != automation.OffPeakQueued {
		t.Fatalf("status = %s, want completed (or requeued on transient failure)", finished.Status)
	}
	if finished.Status == automation.OffPeakCompleted && finished.Output == "" {
		t.Fatal("expected offpeak output")
	}
}

// 闲时队列的权限档位不能为空即 yolo：空值必须收敛到安全档位。
func TestOffPeakEnqueueRejectsImplicitYolo(t *testing.T) {
	rt := newTestRuntime(t)

	task, _, err := rt.OffPeakQueue.EnqueueWithOptions(automation.OffPeakEnqueueOptions{
		Title:  "perm",
		Prompt: "check",
	})
	if err != nil {
		t.Fatalf("enqueue failed: %v", err)
	}
	if task.PermissionMode == "yolo" {
		t.Fatal("empty permission must not default to yolo (privilege escalation)")
	}
	if task.PermissionMode != "build" {
		t.Fatalf("permission = %q, want safe default build", task.PermissionMode)
	}
}

func TestTruncateDetachedOutput_UTF8Safe(t *testing.T) {
	s := strings.Repeat("中", 30000)
	got := truncateDetachedOutput(s)
	if !utf8.ValidString(got) {
		t.Fatal("truncateDetachedOutput returned invalid UTF-8")
	}
}
