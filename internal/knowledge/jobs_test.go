package knowledge

import (
	"context"
	"os"
	"path/filepath"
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
