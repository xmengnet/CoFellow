package automation

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestScheduler(t *testing.T, runner TaskRunner) (*Scheduler, *Store) {
	t.Helper()
	store, err := NewStore(filepath.Join(t.TempDir(), "automations.json"))
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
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
		t.Fatalf("status = %s, want failed", updated.Status)
	}
	if !strings.Contains(updated.LastError, "no runner attached") {
		t.Fatalf("unexpected error: %q", updated.LastError)
	}
	if updated.LastOutput != "" {
		t.Fatalf("must not fake success output, got %q", updated.LastOutput)
	}
}

// TestScheduler_TriggerIsAsyncAndNonReentrant 验证手动触发异步执行且不会重入。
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
		t.Fatal("expected duplicate trigger to be rejected")
	}

	close(release)
	sched.taskWG.Wait()
	updated, _ := store.Get(auto.ID)
	if updated.Status != StatusCompleted || updated.LastOutput != "done" {
		t.Fatalf("unexpected final state: %+v", updated)
	}
}

// TestScheduler_StopCancelsRunningTask 验证 Close/Stop 会取消正在运行的任务并等待退出。
func TestScheduler_StopCancelsRunningTask(t *testing.T) {
	started := make(chan struct{}, 1)
	runner := func(ctx context.Context, auto *Automation) (string, error) {
		started <- struct{}{}
		<-ctx.Done()
		return "", ctx.Err()
	}
	sched, store := newTestScheduler(t, runner)
	sched.SetCheckInterval(10 * time.Millisecond)
	auto := dueOneShot(t, sched, store)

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
	if updated.Status != StatusFailed {
		t.Fatalf("status = %s, want failed", updated.Status)
	}
	if !strings.Contains(updated.LastError, "context canceled") {
		t.Fatalf("unexpected error: %q", updated.LastError)
	}
}
