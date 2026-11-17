package agent

import (
	"context"
	"testing"
	"time"

	"zcode-go/internal/automation"
	"zcode-go/internal/config"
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

func waitAutomationDone(t *testing.T, store *automation.Store, id string) *automation.Automation {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		a, ok := store.Get(id)
		if ok && (a.Status == automation.StatusCompleted || a.Status == automation.StatusFailed) {
			return a
		}
		time.Sleep(10 * time.Millisecond)
	}
	a, _ := store.Get(id)
	t.Fatalf("automation did not finish in time: %+v", a)
	return nil
}

// TestRuntime_AutomationRunnerExecutes 验证 Cron 任务真的跑了一轮 Agent 并落盘会话。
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
	auto.NextRun = time.Now().Add(-time.Second)
	if err := rt.Scheduler.Store().Update(auto); err != nil {
		t.Fatalf("failed to update automation: %v", err)
	}

	if err := rt.Scheduler.Trigger(context.Background(), auto.ID); err != nil {
		t.Fatalf("Trigger failed: %v", err)
	}
	updated := waitAutomationDone(t, rt.Scheduler.Store(), auto.ID)

	if updated.Status != automation.StatusCompleted {
		t.Fatalf("status = %s, error = %q", updated.Status, updated.LastError)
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
}

// TestRuntime_RunNextOffPeak 验证闲时队列有真实消费入口。
func TestRuntime_RunNextOffPeak(t *testing.T) {
	rt := newTestRuntime(t)

	task, pos := rt.OffPeakQueue.Enqueue("offpeak test", "hello from offpeak", "yolo")
	if pos != 1 {
		t.Fatalf("queue position = %d, want 1", pos)
	}
	finished, err := rt.RunNextOffPeak(context.Background())
	if err != nil {
		t.Fatalf("RunNextOffPeak failed: %v", err)
	}
	if finished == nil || finished.ID != task.ID {
		t.Fatalf("unexpected finished task: %+v", finished)
	}
	if finished.Status != automation.OffPeakCompleted {
		t.Fatalf("status = %s, error = %q", finished.Status, finished.Error)
	}
	if finished.Output == "" {
		t.Fatal("expected offpeak output")
	}
}
