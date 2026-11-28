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

	// SQLite 是唯一权威：不需要任何 JSON 文件即可重新读回。
	_ = store1.Close()
	if _, err := os.Stat(storeFile); err == nil {
		t.Fatal("automations.json must not be written as an authoritative copy anymore")
	}

	store2, err := NewStore(storeFile)
	if err != nil {
		t.Fatalf("failed to reload store: %v", err)
	}
	defer store2.Close()

	loaded, ok := store2.Get("auto_test_01")
	if !ok {
		t.Fatal("expected automation to exist after reload")
	}
	if loaded.Title != "Build Checker" {
		t.Errorf("expected title 'Build Checker', got %q", loaded.Title)
	}

	if err := store2.Delete("auto_test_01"); err != nil {
		t.Fatalf("failed to delete: %v", err)
	}
	if len(store2.List()) != 0 {
		t.Errorf("expected 0 automations, got %d", len(store2.List()))
	}
}

// 创建上限是全局硬边界：20 条定义（含终态）占满后第 21 条必须被拒绝且不落库。
func TestAutomation_CreateLimitIsGlobal(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "automations.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	for i := 0; i < AutomationCreateLimit; i++ {
		auto := &Automation{
			ID:        "auto_limit_" + string(rune('a'+i)),
			Title:     "task",
			Prompt:    "do it",
			Status:    StatusActive,
			CreatedAt: time.Now(),
		}
		if err := store.CreateWithLimit(auto); err != nil {
			t.Fatalf("create #%d failed: %v", i+1, err)
		}
	}

	extra := &Automation{ID: "auto_over_limit", Title: "overflow", Prompt: "do it", Status: StatusActive}
	if err := store.CreateWithLimit(extra); err == nil {
		t.Fatal("expected the 21st automation to be rejected")
	} else if !strings.Contains(err.Error(), AutomationCreateLimitErrorCode) {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.List()) != AutomationCreateLimit {
		t.Fatalf("limit breach changed the stored count: %d", len(store.List()))
	}
}

// Cron 字段必须真实参与调度计算，而不是退化成「1 分钟后一次」。
func TestAutomation_CronDrivesNextRun(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "automations.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)

	auto, err := sched.CreateAutomation(CreateOptions{
		Title:     "每天 09:00",
		Prompt:    "daily check",
		Cron:      "0 9 * * *",
		Recurring: true,
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}
	if auto.NextRun.Hour() != 9 || auto.NextRun.Minute() != 0 {
		t.Fatalf("cron was not honored: next run = %s", auto.NextRun.Format(time.RFC3339))
	}
	// 「每天 09:00」的下一轮必须落在 24 小时之内（不是滚到明年、也不是 1 分钟后）。
	if auto.NextRun.After(time.Now().Add(24 * time.Hour)) {
		t.Fatalf("next run should be the next 09:00 within 24h, got %s", auto.NextRun)
	}
	if !auto.NextRun.After(time.Now()) {
		t.Fatalf("next run must be in the future, got %s", auto.NextRun)
	}
}

// 有限次循环任务必须按 max_runs 收口为 completed，而不是永远 active。
func TestAutomation_RecurringRespectsMaxRuns(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "automations.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	now := time.Now()
	auto := &Automation{
		ID:        "auto_max_runs",
		Title:     "twice",
		Prompt:    "do it",
		Recurring: false,
		MaxRuns:   2,
		Enabled:   true,
		Status:    StatusActive,
		NextRun:   now.Add(-time.Second),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.CreateWithLimit(auto); err != nil {
		t.Fatalf("create: %v", err)
	}

	for i := 0; i < 2; i++ {
		next := now.Add(time.Minute)
		if err := store.MarkDispatched(auto.ID, now, &next, "sess_x", "ok"); err != nil {
			t.Fatalf("mark dispatched #%d: %v", i+1, err)
		}
	}

	updated, ok := store.Get(auto.ID)
	if !ok {
		t.Fatal("automation disappeared")
	}
	if updated.RunCount != 2 || updated.ScheduledRunCount != 2 {
		t.Fatalf("run counts = %d/%d, want 2/2", updated.RunCount, updated.ScheduledRunCount)
	}
	if updated.Status != StatusCompleted {
		t.Fatalf("status = %s, want completed after exhausting max_runs", updated.Status)
	}
	if updated.Enabled {
		t.Fatal("completed automation must be disabled")
	}
	if !updated.NextRun.IsZero() {
		t.Fatalf("completed automation must clear next_run, got %s", updated.NextRun)
	}
}

// 手动运行只累计展示次数，不推进定时计划、不消耗 max_runs 额度。
func TestAutomation_ManualRunDoesNotConsumeSchedule(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "automations.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	now := time.Now()
	scheduledNext := now.Add(time.Hour)
	auto := &Automation{
		ID:        "auto_manual",
		Title:     "manual",
		Prompt:    "do it",
		Recurring: false,
		MaxRuns:   1,
		Enabled:   true,
		Status:    StatusActive,
		NextRun:   scheduledNext,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.CreateWithLimit(auto); err != nil {
		t.Fatalf("create: %v", err)
	}

	claimed, run, err := store.RunNow(auto.ID, "", now)
	if err != nil {
		t.Fatalf("RunNow: %v", err)
	}
	if !claimed.Running {
		t.Fatal("manual claim must hold the single-flight lock")
	}
	if run.Trigger != TriggerManual {
		t.Fatalf("trigger = %s, want manual", run.Trigger)
	}

	if err := store.MarkManualRunDispatched(auto.ID, run.RunID, now, "sess_m", "done"); err != nil {
		t.Fatalf("MarkManualRunDispatched: %v", err)
	}

	updated, _ := store.Get(auto.ID)
	if updated.RunCount != 1 {
		t.Fatalf("run_count = %d, want 1", updated.RunCount)
	}
	if updated.ScheduledRunCount != 0 {
		t.Fatalf("scheduled_run_count = %d, want 0 (manual must not consume the plan)", updated.ScheduledRunCount)
	}
	if updated.NextRun.UnixMilli() != scheduledNext.UnixMilli() {
		t.Fatalf("next_run moved by manual run: %s, want %s", updated.NextRun, scheduledNext)
	}
	if updated.Status != StatusActive {
		t.Fatalf("status = %s, want active (manual must not close the plan)", updated.Status)
	}
	if updated.Running {
		t.Fatal("manual claim should be released after settlement")
	}
}

func TestAutomation_SchedulerExecution(t *testing.T) {
	tempDir := t.TempDir()
	storeFile := filepath.Join(tempDir, "automations.json")
	store, err := NewStore(storeFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	var runCount int32
	runner := func(ctx context.Context, auto *Automation) (string, error) {
		atomic.AddInt32(&runCount, 1)
		return "Done building", nil
	}

	sched := NewScheduler(store, runner)
	sched.SetCheckInterval(20 * time.Millisecond)

	auto, err := sched.CreateAutomation(CreateOptions{
		Title:        "Immediate One-shot",
		Prompt:       "run once",
		Recurring:    false,
		DelayMinutes: 0,
	})
	if err != nil {
		t.Fatalf("failed to create: %v", err)
	}

	auto.NextRun = time.Now().Add(-1 * time.Second)
	if err := store.Update(auto); err != nil {
		t.Fatalf("update: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched.Start(ctx)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if a, ok := store.Get(auto.ID); ok && a.Status == StatusCompleted {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	sched.Stop()

	if atomic.LoadInt32(&runCount) != 1 {
		t.Errorf("expected runCount == 1, got %d", runCount)
	}

	updated, _ := store.Get(auto.ID)
	if updated.Status != StatusCompleted {
		t.Errorf("expected status completed, got %v (err=%q)", updated.Status, updated.LastError)
	}
	if updated.LastOutput != "Done building" {
		t.Errorf("unexpected output: %s", updated.LastOutput)
	}
}

func TestAutomation_ToolsExecution(t *testing.T) {
	tempDir := t.TempDir()
	storeFile := filepath.Join(tempDir, "automations.json")
	store, err := NewStore(storeFile)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()
	sched := NewScheduler(store, nil)

	createTool := NewCronCreateTool(sched)
	listTool := NewCronListTool(sched)
	deleteTool := NewCronDeleteTool(sched)

	createInput, _ := json.Marshal(CronCreateInput{
		Title:        "每10分钟提醒喝水",
		Prompt:       "remind me to drink water",
		IntervalUnit: UnitMinute,
		Interval:     10,
		Cron:         "* * * * *",
	})

	outCreate, err := createTool.Execute(context.Background(), createInput)
	if err != nil {
		t.Fatalf("CronCreate failed: %v", err)
	}
	if !strings.Contains(outCreate, "Successfully scheduled automation") {
		t.Errorf("unexpected create output: %s", outCreate)
	}

	outList, err := listTool.Execute(context.Background(), nil)
	if err != nil {
		t.Fatalf("CronList failed: %v", err)
	}
	if !strings.Contains(outList, "每10分钟提醒喝水") || !strings.Contains(outList, "every 10 minute") {
		t.Errorf("unexpected list output: %s", outList)
	}

	autos := store.List()
	if len(autos) != 1 {
		t.Fatalf("expected 1 auto, got %d", len(autos))
	}
	autoID := autos[0].ID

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
