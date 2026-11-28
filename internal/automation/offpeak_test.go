package automation

import (
	"context"
	"testing"
	"time"
)

// 闲时任务的状态机：认领 single-flight、启动恢复、退避重试、终态不可逆。
func TestOffPeakStateMachine(t *testing.T) {
	q, store := newOffPeakTestQueue(t)
	now := time.Now()

	if _, _, err := q.EnqueueWithOptions(OffPeakEnqueueOptions{
		Title: "task", Prompt: "do it", PermissionMode: "build", WorkspacePath: "/tmp/ws",
	}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	_ = store

	claimed, err := q.ClaimNext(now)
	if err != nil {
		t.Fatalf("ClaimNext: %v", err)
	}
	if claimed == nil {
		t.Fatal("expected a claimed task")
	}
	if claimed.Status != OffPeakRunning {
		t.Fatalf("status = %s, want running", claimed.Status)
	}

	// single-flight：已有 running 任务时不再认领第二个（串行消费，不抢资源）。
	if _, _, err := q.EnqueueWithOptions(OffPeakEnqueueOptions{
		Title: "second", Prompt: "do it", PermissionMode: "build", WorkspacePath: "/tmp/ws",
	}); err != nil {
		t.Fatalf("enqueue second: %v", err)
	}
	alsoClaimed, err := q.ClaimNext(now.Add(time.Second))
	if err != nil {
		t.Fatalf("ClaimNext #2: %v", err)
	}
	if alsoClaimed != nil {
		t.Fatal("off-peak execution must be serial: no second claim while one is running")
	}

	done, err := q.MarkCompleted(claimed.ID, "sess_1", "finished", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("MarkCompleted: %v", err)
	}
	if done.Status != OffPeakCompleted || done.Output != "finished" {
		t.Fatalf("unexpected completed task: %+v", done)
	}
	if done.SessionID != "sess_1" {
		t.Fatalf("session id = %q, want sess_1", done.SessionID)
	}

	// 终态不可逆：再次标记失败不得改写。
	again, err := q.MarkFailed(claimed.ID, "", "late error", false, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("MarkFailed on terminal task: %v", err)
	}
	if again.Status != OffPeakCompleted {
		t.Fatalf("terminal state was rewritten to %s", again.Status)
	}
}

// 进程崩溃残留的 running 任务在启动时恢复为 queued（保留会话供续跑）。
func TestOffPeakRecoverInterrupted(t *testing.T) {
	q, _ := newOffPeakTestQueue(t)
	now := time.Now()

	if _, _, err := q.EnqueueWithOptions(OffPeakEnqueueOptions{
		Title: "interrupted", Prompt: "do it", PermissionMode: "build",
	}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, err := q.ClaimNext(now); err != nil {
		t.Fatalf("ClaimNext: %v", err)
	}

	recovered, err := q.RecoverInterrupted(now.Add(time.Minute))
	if err != nil {
		t.Fatalf("RecoverInterrupted: %v", err)
	}
	if recovered != 1 {
		t.Fatalf("recovered = %d, want 1", recovered)
	}
	list := q.List()
	if len(list) != 1 || list[0].Status != OffPeakQueued {
		t.Fatalf("expected one queued task after recovery, got %+v", list)
	}

	// 恢复后可以再次认领。
	again, err := q.ClaimNext(now.Add(2 * time.Minute))
	if err != nil {
		t.Fatalf("ClaimNext after recovery: %v", err)
	}
	if again == nil {
		t.Fatal("recovered task should be claimable again")
	}
}

// 瞬时失败退避重排队，超出上限或永久失败才进终态。
func TestOffPeakRetryBackoff(t *testing.T) {
	q, _ := newOffPeakTestQueue(t)
	now := time.Now()

	task, _, err := q.EnqueueWithOptions(OffPeakEnqueueOptions{
		Title: "flaky", Prompt: "do it", PermissionMode: "build",
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if _, err := q.ClaimNext(now); err != nil {
		t.Fatalf("ClaimNext: %v", err)
	}
	retried, err := q.MarkFailed(task.ID, "", "temporarily unavailable", false, now)
	if err != nil {
		t.Fatalf("MarkFailed: %v", err)
	}
	if retried.Status != OffPeakQueued {
		t.Fatalf("transient failure should requeue, got %s", retried.Status)
	}
	if retried.RetryAt == nil || !retried.RetryAt.After(now) {
		t.Fatalf("retry_at not scheduled: %+v", retried.RetryAt)
	}
	// 退避期内不认领。
	claimed, err := q.ClaimNext(now.Add(time.Second))
	if err != nil {
		t.Fatalf("ClaimNext during backoff: %v", err)
	}
	if claimed != nil {
		t.Fatal("task must not be claimed during backoff")
	}
	// 退避到期后可以认领。
	later, err := q.ClaimNext(*retried.RetryAt)
	if err != nil {
		t.Fatalf("ClaimNext at retry time: %v", err)
	}
	if later == nil {
		t.Fatal("task should be claimable once backoff expires")
	}

	// 永久失败直接终态。
	if _, err := q.MarkFailed(later.ID, "", "model not configured", true, now.Add(time.Minute)); err != nil {
		t.Fatalf("MarkFailed permanent: %v", err)
	}
	final, ok := q.Get(task.ID)
	if !ok || final.Status != OffPeakFailed {
		t.Fatalf("permanent failure should be terminal, got %+v", final)
	}
}

// 队列有上限，防止模型批量写入后台任务打爆进程。
func TestOffPeakQueueLimit(t *testing.T) {
	q, _ := newOffPeakTestQueue(t)
	for i := 0; i < MaxOffPeakQueueActive; i++ {
		if _, _, err := q.EnqueueWithOptions(OffPeakEnqueueOptions{
			Title: "t", Prompt: "p", PermissionMode: "build",
		}); err != nil {
			t.Fatalf("enqueue #%d: %v", i+1, err)
		}
	}
	if _, _, err := q.EnqueueWithOptions(OffPeakEnqueueOptions{
		Title: "overflow", Prompt: "p", PermissionMode: "build",
	}); err == nil {
		t.Fatal("expected queue limit error")
	}
}

func newOffPeakTestQueue(t *testing.T) (*OffPeakQueue, *Store) {
	t.Helper()
	store := newLeaseTestStore(t)
	return NewOffPeakQueueWithStore(store), store
}

var _ = context.Background

// 闲时任务归属项目与模型必须持久化，重启后仍可读回（编辑页依赖它恢复选择）。
func TestOffPeakPersistsProjectAndModel(t *testing.T) {
	dir := t.TempDir()
	storeFile := dir + "/automations.json"
	store, err := NewStore(storeFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	q := NewOffPeakQueueWithStore(store)

	task, _, err := q.EnqueueWithOptions(OffPeakEnqueueOptions{
		Title:          "项目闲时",
		Prompt:         "do it",
		PermissionMode: "build",
		WorkspacePath:  "/tmp/proj-ws",
		ProjectID:      "proj_persist",
		ModelSelection: &ModelSelection{ProviderID: "p", ModelID: "m", ReasoningLevel: "high"},
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	_ = store.Close()

	reopened, err := NewStore(storeFile)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer reopened.Close()
	q2 := NewOffPeakQueueWithStore(reopened)

	task2, ok := q2.Get(task.ID)
	if !ok {
		t.Fatal("off-peak task lost after reopen")
	}
	if task2.ProjectID != "proj_persist" {
		t.Fatalf("project id = %q, want proj_persist", task2.ProjectID)
	}
	if task2.ModelSelection == nil || task2.ModelSelection.ModelID != "m" {
		t.Fatalf("model selection lost: %+v", task2.ModelSelection)
	}
	if task2.ModelSelection.ReasoningLevel != "high" {
		t.Fatalf("reasoning level = %q, want high", task2.ModelSelection.ReasoningLevel)
	}
	if task2.WorkspacePath != NormalizeWorkspacePath("/tmp/proj-ws") {
		t.Fatalf("workspace = %q", task2.WorkspacePath)
	}
}
