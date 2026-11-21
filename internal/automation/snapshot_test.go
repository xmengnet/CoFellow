package automation

import (
	"path/filepath"
	"testing"
	"time"
)

// TestStoreSnapshotsAreIndependent 回归 known-issues-2026-11-19 §2 的竞态根因。
//
// 修复前 Store 把活指针交给读方：executeTask 在任务协程里直接改字段
// （LastRun/Status/RunCount/...），测试轮询与调度扫描并发读同一对象，
// `go test -race ./internal/agent/ -run TestRuntime_AutomationRunnerExecutes` 稳定报红。
// 快照语义后：Get/List 返回独立副本，读方改写不影响 Store 内部对象；
// 写方在自己的副本上改完经 Update 提交，与并发读者互不干扰。
func TestStoreSnapshotsAreIndependent(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "automations.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	orig := &Automation{
		ID:        "auto_snap",
		Title:     "snapshot test",
		Status:    StatusActive,
		CreatedAt: time.Now(),
	}
	if err := store.Add(orig); err != nil {
		t.Fatalf("Add: %v", err)
	}

	// 读方拿到的快照改写后不能污染 Store 内部对象。
	snap, ok := store.Get("auto_snap")
	if !ok {
		t.Fatal("Get failed")
	}
	now := time.Now()
	snap.LastRun = &now
	snap.RunCount = 99
	snap.Status = StatusCompleted

	again, _ := store.Get("auto_snap")
	if again.RunCount != 0 || again.Status != StatusActive || again.LastRun != nil {
		t.Fatalf("snapshot mutation leaked into store: %+v", again)
	}

	// Update 提交后，后续快照可见新状态；旧快照保持原样（不受提交影响）。
	again.RunCount = 1
	if err := store.Update(again); err != nil {
		t.Fatalf("Update: %v", err)
	}
	final, _ := store.Get("auto_snap")
	if final.RunCount != 1 {
		t.Fatalf("Update not visible: %+v", final)
	}
	if snap.RunCount != 99 {
		t.Fatal("stored copy must not share memory with earlier snapshot")
	}

	// List 同样是快照：改 List 结果不影响 Store。
	list := store.List()
	if len(list) != 1 {
		t.Fatalf("List len = %d", len(list))
	}
	list[0].RunCount = 42
	after, _ := store.Get("auto_snap")
	if after.RunCount != 1 {
		t.Fatalf("List snapshot mutation leaked into store: %+v", after)
	}
}
