package knowledge

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStartImport_RunsJobAndNotifies(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "job", "")

	dir := t.TempDir()
	var paths []string
	for _, name := range []string{"a.md", "b.md"} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("# "+name+"\n\n内容 "+name), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}

	var mu sync.Mutex
	var events []ImportJob
	svc.SetImportNotifier(func(j ImportJob) {
		mu.Lock()
		events = append(events, j)
		mu.Unlock()
	})

	job, err := svc.StartImport(ctx, base.ID, paths)
	if err != nil {
		t.Fatalf("StartImport: %v", err)
	}
	if job.ID == "" || !job.Running {
		t.Fatalf("job = %+v", job)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j, ok := svc.Job(job.ID)
		if ok && !j.Running {
			if j.Done != 2 {
				t.Fatalf("done = %d, want 2", j.Done)
			}
			items, _ := svc.ListItems(ctx, base.ID)
			if len(items) != 2 {
				t.Fatalf("items = %d", len(items))
			}
			mu.Lock()
			if len(events) == 0 {
				t.Error("notifier should fire")
			}
			mu.Unlock()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("import job did not finish")
}

func TestStartImport_RejectsConcurrentJob(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "job", "")
	path := filepath.Join(t.TempDir(), "a.md")
	if err := os.WriteFile(path, []byte("# a\n\n内容"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 直接在队列里放一个「正在跑」的任务：比用阻塞 notifier 模拟更稳定，
	// 也不会让测试协程卡在回调里。
	svc.queue.mu.Lock()
	svc.queue.running = &ImportJob{ID: "kj_test", Running: true}
	svc.queue.mu.Unlock()

	if _, err := svc.StartImport(ctx, base.ID, []string{path}); err == nil {
		t.Error("second concurrent import should be rejected")
	}
}

// 重启后「做了一半」的条目要变成 interrupted，且不会被自动重跑。
func TestRecoverInterrupted(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "recover", "")
	item, err := svc.ImportText(ctx, base.ID, "a.md", "内容：白鹭。")
	if err != nil {
		t.Fatal(err)
	}
	// 模拟中断：进度停在 40%，状态仍是 ready。
	if err := svc.store.setItemProgress(ctx, item.ID, 40, StatusReady); err != nil {
		t.Fatal(err)
	}

	n, err := svc.RecoverInterrupted(ctx)
	if err != nil {
		t.Fatalf("RecoverInterrupted: %v", err)
	}
	if n != 1 {
		t.Fatalf("recovered = %d, want 1", n)
	}
	got, err := svc.ReadItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusInterrupted {
		t.Errorf("status = %q, want interrupted", got.Status)
	}
	if got.Progress != 0 {
		t.Errorf("progress = %d, want 0", got.Progress)
	}
}

// TestRecoverInterrupted_ZeroProgress 回归：第一批嵌入完成前退出的条目也要被标记。
//
// 原先条件是 progress > 0 AND progress < 100，progress=0 的条目会永远停在
// 「就绪 0%」，重启也救不回来。
func TestRecoverInterrupted_ZeroProgress(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "recover-zero", "")
	item, err := svc.ImportText(ctx, base.ID, "a.md", "内容：白鹭。")
	if err != nil {
		t.Fatal(err)
	}
	// 模拟「第一批嵌入还没写完就退出」：进度 0，状态 ready。
	if err := svc.store.setItemProgress(ctx, item.ID, 0, StatusReady); err != nil {
		t.Fatal(err)
	}

	n, err := svc.RecoverInterrupted(ctx)
	if err != nil {
		t.Fatalf("RecoverInterrupted: %v", err)
	}
	if n != 1 {
		t.Fatalf("recovered = %d, want 1", n)
	}
	got, err := svc.ReadItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusInterrupted {
		t.Errorf("status = %q, want interrupted", got.Status)
	}
}

// TestRecoverInterrupted_LeavesCompletedAlone 已完成的条目不能被误标。
func TestRecoverInterrupted_LeavesCompletedAlone(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "recover-done", "")
	item, err := svc.ImportText(ctx, base.ID, "a.md", "内容：白鹭。")
	if err != nil {
		t.Fatal(err)
	}
	// 纯 BM25 库导入后 progress=100，重启不应把它标成中断。
	n, err := svc.RecoverInterrupted(ctx)
	if err != nil {
		t.Fatalf("RecoverInterrupted: %v", err)
	}
	if n != 0 {
		t.Fatalf("recovered = %d, want 0", n)
	}
	got, err := svc.ReadItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusReady {
		t.Errorf("status = %q, want ready", got.Status)
	}
}

// TestService_CloseWaitsForRunningImport 关闭服务必须等导入协程退出。
//
// 回归：Close 原先只关 DB，后台 runImport 会继续写已关闭的库，
// 拿到「database is closed」并丢掉任务终态。
func TestService_CloseWaitsForRunningImport(t *testing.T) {
	svc, err := Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "关闭", "")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}

	// 造一个足够大的文件，让导入在 Close 时仍在进行。
	path := filepath.Join(t.TempDir(), "big.md")
	var b strings.Builder
	for i := 0; i < 4000; i++ {
		fmt.Fprintf(&b, "## 小节 %d\n\n这是第 %d 段内容，用于拉长导入时间。\n\n", i, i)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	job, err := svc.StartImport(ctx, base.ID, []string{path})
	if err != nil {
		t.Fatalf("StartImport: %v", err)
	}

	// Close 必须返回，且返回后任务已不在运行。
	done := make(chan error, 1)
	go func() { done <- svc.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return within 10s")
	}

	got, ok := svc.Job(job.ID)
	if !ok {
		t.Fatal("job should still be recorded")
	}
	if got.Running {
		t.Error("job should be finished after Close")
	}
}
