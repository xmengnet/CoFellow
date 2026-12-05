package bash

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/tools"
)

// TestBackgroundManager_StopOwner 验证按 owner 清理：只停目标子代理的命令，
// 主会话与其它子代理的任务不受影响。
func TestBackgroundManager_StopOwner(t *testing.T) {
	m := NewBackgroundManager(t.TempDir())
	defer m.Close()

	start := func(owner string) *BackgroundTask {
		ctx := tools.ContextWithTaskOwner(
			tools.ContextWithSession(context.Background(), "sess_owner"),
			owner,
		)
		task, err := m.Start(ctx, "sleep 30", "", t.TempDir())
		if err != nil {
			t.Fatalf("Start(%q): %v", owner, err)
		}
		return task
	}
	owned := start("agent_a")
	other := start("agent_b")
	main := start("")
	defer func() {
		_ = m.Stop(other.ID)
		_ = m.Stop(main.ID)
	}()

	if n := m.StopOwner("agent_a"); n != 1 {
		t.Fatalf("StopOwner stopped %d, want 1", n)
	}
	waitBackgroundDone(t, owned)
	if snap, ok := m.SnapshotByID(owned.ID); !ok || !snap.Canceled {
		t.Fatalf("owned task not cancelled: %+v", snap)
	}
	if snap, _ := m.SnapshotByID(other.ID); !snap.Running {
		t.Fatal("StopOwner must not touch another owner's task")
	}
	if snap, _ := m.SnapshotByID(main.ID); !snap.Running {
		t.Fatal("StopOwner must not touch main-session tasks")
	}
	if n := m.StopOwner(""); n != 0 {
		t.Fatalf("empty owner stopped %d tasks", n)
	}
}

// TestBackgroundManager_OwnerRuntimeLimit 验证子代理后台命令到达上限
// 被自动终止；主会话任务不受同一上限约束。
func TestBackgroundManager_OwnerRuntimeLimit(t *testing.T) {
	old := subagentBackgroundMaxRuntime
	subagentBackgroundMaxRuntime = 60 * time.Millisecond
	defer func() { subagentBackgroundMaxRuntime = old }()

	m := NewBackgroundManager(t.TempDir())
	defer m.Close()

	ctx := tools.ContextWithTaskOwner(context.Background(), "agent_limit")
	task, err := m.Start(ctx, "sleep 30", "", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitBackgroundDone(t, task)
	if snap, ok := m.SnapshotByID(task.ID); !ok || !snap.Canceled {
		t.Fatalf("task should be cancelled by owner limit: %+v", snap)
	}
}

// TestPruneRemovesOutputFile 验证任务记录被淘汰时日志文件一起删除。
func TestPruneRemovesOutputFile(t *testing.T) {
	dir := t.TempDir()
	m := NewBackgroundManager(dir)
	path := filepath.Join(dir, "old.log")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	base := time.Now().Add(-time.Hour)
	m.mu.Lock()
	m.tasks["bg_old"] = &BackgroundTask{
		ID: "bg_old", OutputPath: path, StartedAt: base,
		finished: true, notified: true, done: make(chan struct{}),
	}
	for i := 0; i < 99; i++ {
		id := fmt.Sprintf("bg_%02d", i)
		m.tasks[id] = &BackgroundTask{
			ID: id, StartedAt: base.Add(time.Duration(i+1) * time.Minute),
			finished: true, notified: true, done: make(chan struct{}),
		}
	}
	m.pruneLocked()
	_, stillThere := m.tasks["bg_old"]
	m.mu.Unlock()

	if stillThere {
		t.Fatal("oldest finished task should be pruned")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("pruned task output file should be removed, stat err = %v", err)
	}
}

// TestCleanupStaleOutputs 验证启动时只清理过期的、无人引用的 .log。
func TestCleanupStaleOutputs(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "stale.log")
	newPath := filepath.Join(dir, "fresh.log")
	otherPath := filepath.Join(dir, "keep.txt")
	for _, p := range []string{oldPath, newPath, otherPath} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stale := time.Now().Add(-outputFileRetention - time.Hour)
	if err := os.Chtimes(oldPath, stale, stale); err != nil {
		t.Fatal(err)
	}

	m := NewBackgroundManager(dir)
	m.cleanupStaleOutputs()

	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("stale log should be removed, err = %v", err)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("fresh log should remain: %v", err)
	}
	if _, err := os.Stat(otherPath); err != nil {
		t.Fatalf("non-log file must not be touched: %v", err)
	}
	// 正在被任务持有的文件即使过期也不能删。
	held := filepath.Join(dir, "held.log")
	if err := os.WriteFile(held, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(held, stale, stale)
	m.mu.Lock()
	m.tasks["bg_held"] = &BackgroundTask{ID: "bg_held", OutputPath: held}
	m.mu.Unlock()
	m.cleanupStaleOutputs()
	if _, err := os.Stat(held); err != nil {
		t.Fatalf("in-use log must be kept: %v", err)
	}
}
