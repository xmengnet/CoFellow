package automation

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAutomation_StoreLifecycleAndPersistence(t *testing.T) {
	tempDir := t.TempDir()
	storeFile := filepath.Join(tempDir, "automations.json")

	store1, err := NewStore(storeFile)
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}

	auto1 := &Automation{
		ID:        "auto_test_01",
		Title:     "Build Checker",
		Prompt:    "go build ./...",
		Recurring: false,
		Status:    StatusActive,
		CreatedAt: time.Now(),
	}

	if err := store1.Add(auto1); err != nil {
		t.Fatalf("failed to add automation: %v", err)
	}

	// 验证持久化重新加载
	store2, err := NewStore(storeFile)
	if err != nil {
		t.Fatalf("failed to reload store: %v", err)
	}

	loaded, ok := store2.Get("auto_test_01")
	if !ok {
		t.Fatal("expected automation to exist after reload")
	}
	if loaded.Title != "Build Checker" {
		t.Errorf("expected title 'Build Checker', got %q", loaded.Title)
	}

	// 删除验证
	if err := store2.Delete("auto_test_01"); err != nil {
		t.Fatalf("failed to delete: %v", err)
	}
	if len(store2.List()) != 0 {
		t.Errorf("expected 0 automations, got %d", len(store2.List()))
	}

	// 验证脱离 JSON 文件运行：
	auto2 := &Automation{
		ID:        "auto_sqlite_only",
		Title:     "SQLite Only Task",
		Prompt:    "echo hello",
		Status:    StatusActive,
		CreatedAt: time.Now(),
	}
	if err := store2.Add(auto2); err != nil {
		t.Fatalf("failed to add auto2: %v", err)
	}

	// 模拟手动移除/移走 automations.json
	_ = store2.Close()
	if err := os.Remove(storeFile); err != nil {
		t.Fatalf("remove automations.json: %v", err)
	}

	// 重新打开 Store：此时只有 db.sqlite，没有 automations.json
	store3, err := NewStore(storeFile)
	if err != nil {
		t.Fatalf("failed to load store3 without json file: %v", err)
	}
	defer store3.Close()

	survived, ok := store3.Get("auto_sqlite_only")
	if !ok || survived.Title != "SQLite Only Task" {
		t.Fatalf("expected automation to survive from db.sqlite without json file, got %+v", survived)
	}
}

func TestAutomation_SchedulerExecution(t *testing.T) {
	tempDir := t.TempDir()
	storeFile := filepath.Join(tempDir, "automations.json")
	store, _ := NewStore(storeFile)

	var runCount int32
	runner := func(ctx context.Context, auto *Automation) (string, error) {
		atomic.AddInt32(&runCount, 1)
		return "Done building", nil
	}

	sched := NewScheduler(store, runner)
	sched.SetCheckInterval(20 * time.Millisecond)

	// 创建一个已经到期的单次任务 (NextRun 在过去)
	auto, err := sched.CreateAutomation(CreateOptions{
		Title:        "Immediate One-shot",
		Prompt:       "run once",
		Recurring:    false,
		DelayMinutes: 0,
	})
	if err != nil {
		t.Fatalf("failed to create: %v", err)
	}

	// 将 NextRun 调整为过去的时刻以模拟到期
	auto.NextRun = time.Now().Add(-1 * time.Second)
	_ = store.Update(auto)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched.Start(ctx)

	// 等待调度器触发
	time.Sleep(80 * time.Millisecond)
	sched.Stop()

	if atomic.LoadInt32(&runCount) != 1 {
		t.Errorf("expected runCount == 1, got %d", runCount)
	}

	updated, _ := store.Get(auto.ID)
	if updated.Status != StatusCompleted {
		t.Errorf("expected status completed, got %v", updated.Status)
	}
	if updated.LastOutput != "Done building" {
		t.Errorf("unexpected output: %s", updated.LastOutput)
	}
}

func TestAutomation_ToolsExecution(t *testing.T) {
	tempDir := t.TempDir()
	storeFile := filepath.Join(tempDir, "automations.json")
	store, _ := NewStore(storeFile)
	sched := NewScheduler(store, nil)

	createTool := NewCronCreateTool(sched)
	listTool := NewCronListTool(sched)
	deleteTool := NewCronDeleteTool(sched)

	// 1. CronCreate
	createInput, _ := json.Marshal(CreateOptions{
		Title:           "每10分钟提醒喝水",
		Prompt:          "remind me to drink water",
		Recurring:       true,
		IntervalMinutes: 10,
	})

	outCreate, err := createTool.Execute(context.Background(), createInput)
	if err != nil {
		t.Fatalf("CronCreate failed: %v", err)
	}
	if !strings.Contains(outCreate, "Successfully scheduled automation") {
		t.Errorf("unexpected create output: %s", outCreate)
	}

	// 2. CronList
	outList, err := listTool.Execute(context.Background(), nil)
	if err != nil {
		t.Fatalf("CronList failed: %v", err)
	}
	if !strings.Contains(outList, "每10分钟提醒喝水") || !strings.Contains(outList, "recurring (10m)") {
		t.Errorf("unexpected list output: %s", outList)
	}

	// 提取 ID
	autos := store.List()
	if len(autos) != 1 {
		t.Fatalf("expected 1 auto, got %d", len(autos))
	}
	autoID := autos[0].ID

	// 3. CronDelete
	delInput, _ := json.Marshal(CronDeleteInput{ID: autoID})
	outDel, err := deleteTool.Execute(context.Background(), delInput)
	if err != nil {
		t.Fatalf("CronDelete failed: %v", err)
	}
	if !strings.Contains(outDel, "deleted successfully") {
		t.Errorf("unexpected delete output: %s", outDel)
	}

	if len(store.List()) != 0 {
		t.Errorf("expected 0 automations after delete, got %d", len(store.List()))
	}
}
