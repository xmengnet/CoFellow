package automation

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func newTestScheduler(t *testing.T, runner TaskRunner) (*Scheduler, *Store) {
	t.Helper()
	store, err := NewStore(filepath.Join(t.TempDir(), "automations.json"))
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return NewScheduler(store, runner), store
}

func dueOneShot(t *testing.T, sched *Scheduler, store *Store) *Automation {
	t.Helper()
	auto, err := sched.CreateAutomation(CreateOptions{
		Title:  "test task",
		Prompt: "do it",
	})
	if err != nil {
		t.Fatalf("failed to create automation: %v", err)
	}
	auto.NextRun = time.Now().Add(-time.Second)
	if err := store.Update(auto); err != nil {
		t.Fatalf("failed to update automation: %v", err)
	}
	return auto
}

// TestScheduler_NoRunnerMarksFailure 验证没有 runner 时明确失败，不再写「已执行」。
func TestScheduler_NoRunnerMarksFailure(t *testing.T) {
	sched, store := newTestScheduler(t, nil)
	auto := dueOneShot(t, sched, store)

	sched.CheckAndRunDue(context.Background())
	sched.taskWG.Wait()

	updated, _ := store.Get(auto.ID)
	if updated.Status != StatusFailed {
		t.Fatalf("status = %s, want failed (err=%q)", updated.Status, updated.LastError)
	}
	if !contains(updated.LastError, "no runner attached") {
		t.Fatalf("unexpected error: %q", updated.LastError)
	}
	if updated.LastOutput != "" {
		t.Fatalf("must not fake success output, got %q", updated.LastOutput)
	}
	if updated.Enabled {
		t.Fatal("permanently failed automation must be disabled")
	}
}

// TestScheduler_TriggerIsAsyncAndNonReentrant 验证手动触发异步执行、不会重入，
// 且「立即运行」不推进原定时计划、不消耗有限次数额度（parity §2.2 #6）。
func TestScheduler_TriggerIsAsyncAndNonReentrant(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	runner := func(ctx context.Context, auto *Automation) (string, error) {
		started <- struct{}{}
		<-release
		return "done", nil
	}
	sched, store := newTestScheduler(t, runner)
	auto := dueOneShot(t, sched, store)
	plannedNext := auto.NextRun

	ctx := context.Background()
	if err := sched.Trigger(ctx, auto.ID); err != nil {
		t.Fatalf("Trigger failed: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("runner did not start")
	}
	if err := sched.Trigger(ctx, auto.ID); err == nil {
		t.Fatal("expected duplicate trigger to be rejected by the single-flight lock")
	}

	close(release)
	sched.taskWG.Wait()

	updated, _ := store.Get(auto.ID)
	if updated.LastOutput != "done" {
		t.Fatalf("unexpected output: %q", updated.LastOutput)
	}
	if updated.RunCount != 1 {
		t.Fatalf("run_count = %d, want 1", updated.RunCount)
	}
	if updated.ScheduledRunCount != 0 {
		t.Fatalf("manual run must not consume scheduled quota, got %d", updated.ScheduledRunCount)
	}
	if updated.NextRun.UnixMilli() != plannedNext.UnixMilli() {
		t.Fatalf("manual run moved the plan: %s -> %s", plannedNext, updated.NextRun)
	}
	if updated.Status != StatusActive {
		t.Fatalf("manual run must not close the plan, status = %s", updated.Status)
	}
	if updated.Running {
		t.Fatal("manual single-flight lock should be released")
	}
}

// TestScheduler_StopReleasesClaimsWithoutFailure 验证 Close/Stop 会取消在跑任务并等待退出，
// 但「应用关闭」不是业务失败：任务保持活跃、认领被释放、next_run 不推进。
func TestScheduler_StopReleasesClaimsWithoutFailure(t *testing.T) {
	started := make(chan struct{}, 1)
	runner := func(ctx context.Context, auto *Automation) (string, error) {
		started <- struct{}{}
		<-ctx.Done()
		return "", ctx.Err()
	}
	sched, store := newTestScheduler(t, runner)
	sched.SetCheckInterval(10 * time.Millisecond)
	auto := dueOneShot(t, sched, store)
	plannedNext := auto.NextRun

	sched.Start(context.Background())
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("runner did not start")
	}

	done := make(chan struct{})
	go func() {
		sched.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not cancel running task")
	}

	updated, _ := store.Get(auto.ID)
	if updated.Status != StatusActive {
		t.Fatalf("shutdown must not mark the automation failed, got status = %s", updated.Status)
	}
	if updated.Running {
		t.Fatal("claim must be released on shutdown")
	}
	if updated.NextRun.UnixMilli() != plannedNext.UnixMilli() {
		t.Fatalf("shutdown must not advance the schedule: %s -> %s", plannedNext, updated.NextRun)
	}

	// 运行台账要能解释「这次为什么没跑完」。
	runs, err := store.ListRuns(auto.ID, 10)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if len(runs) == 0 {
		t.Fatal("shutdown run must be recorded in the ledger")
	}
	if runs[0].Outcome != OutcomeStopped {
		t.Fatalf("run outcome = %s, want stopped", runs[0].Outcome)
	}
}

func contains(haystack, needle string) bool {
	if needle == "" {
		return true
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
