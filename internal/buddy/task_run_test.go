package buddy

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func newTaskRunTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestStore_SaveTaskRun_RoundTripAndUpsert(t *testing.T) {
	store := newTaskRunTestStore(t)
	ctx := context.Background()
	started := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	run := &TaskRun{
		TaskSessionID: "sess_task",
		BuddyID:       "buddy_1",
		Title:         "调研任务",
		Status:        TaskRunRunning,
		Step:          3,
		Activity:      "bash go test ./...",
		ActivityCode:  true,
		StartedAt:     started,
		UpdatedAt:     time.Now().Truncate(time.Millisecond),
	}
	if err := store.SaveTaskRun(ctx, run); err != nil {
		t.Fatalf("SaveTaskRun: %v", err)
	}
	got, err := store.TaskRunFor(ctx, "sess_task")
	if err != nil {
		t.Fatalf("TaskRunFor: %v", err)
	}
	if got.Title != "调研任务" || got.Status != TaskRunRunning || got.Step != 3 ||
		got.Activity != "bash go test ./..." || !got.ActivityCode {
		t.Fatalf("unexpected run: %+v", got)
	}
	if !got.StartedAt.Equal(started) {
		t.Fatalf("StartedAt roundtrip: got %v want %v", got.StartedAt, started)
	}
	if got.Terminal() {
		t.Fatalf("running run must not be terminal")
	}

	// 同任务再次保存（终态）：upsert 覆盖同一行。
	finished := time.Now().Truncate(time.Millisecond)
	run.Status = TaskRunFailed
	run.Error = "模型请求超时"
	run.FinishedAt = finished
	run.Activity = ""
	run.ActivityCode = false
	if err := store.SaveTaskRun(ctx, run); err != nil {
		t.Fatalf("SaveTaskRun(overwrite): %v", err)
	}
	list, err := store.TaskRuns(ctx, "buddy_1", 10)
	if err != nil {
		t.Fatalf("TaskRuns: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("upsert should keep one row, got %d", len(list))
	}
	if list[0].Status != TaskRunFailed || list[0].Error != "模型请求超时" ||
		!list[0].FinishedAt.Equal(finished) || !list[0].Terminal() {
		t.Fatalf("unexpected overwritten run: %+v", list[0])
	}

	// 另一个伙伴的任务不混入。
	if err := store.SaveTaskRun(ctx, &TaskRun{
		TaskSessionID: "sess_other", BuddyID: "buddy_2", Status: TaskRunRunning,
	}); err != nil {
		t.Fatalf("SaveTaskRun other: %v", err)
	}
	only, err := store.TaskRuns(ctx, "buddy_1", 10)
	if err != nil {
		t.Fatalf("TaskRuns filter: %v", err)
	}
	if len(only) != 1 || only[0].TaskSessionID != "sess_task" {
		t.Fatalf("buddy filter broken: %+v", only)
	}
}

func TestStore_TaskBuddyIDAndDelegatedTasks(t *testing.T) {
	store := newTaskRunTestStore(t)
	ctx := context.Background()
	if err := store.LinkSession(ctx, &Link{BuddyID: "b1", SessionID: "s_canon", Role: RoleCanonical}); err != nil {
		t.Fatalf("link canonical: %v", err)
	}
	if err := store.LinkSession(ctx, &Link{BuddyID: "b1", SessionID: "s_task1", Role: RoleDelegation}); err != nil {
		t.Fatalf("link task1: %v", err)
	}
	if err := store.LinkSession(ctx, &Link{BuddyID: "b1", SessionID: "s_task2", Role: RoleDelegation}); err != nil {
		t.Fatalf("link task2: %v", err)
	}
	if id, ok := store.TaskBuddyID(ctx, "s_task1"); !ok || id != "b1" {
		t.Fatalf("TaskBuddyID(task1) = %q,%v", id, ok)
	}
	if _, ok := store.TaskBuddyID(ctx, "s_canon"); ok {
		t.Fatalf("canonical session must not be a delegated task")
	}
	if _, ok := store.TaskBuddyID(ctx, "unknown"); ok {
		t.Fatalf("unknown session must not be a task")
	}
	ids, err := store.DelegatedTaskIDs(ctx, "b1")
	if err != nil {
		t.Fatalf("DelegatedTaskIDs: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("got %v", ids)
	}
}
