package ui

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
)

// 自动化主视图：列表 → 编辑 → 保存 → 历史 → 删除的完整交互回归。
//
// 这些用例直接驱动 ChatApp.View（真实渲染 + 真实点击），因此同时覆盖：
//   - 页面路由（列表 / 编辑 / 闲时编辑）；
//   - 表单校验与领域层写入；
//   - 终态任务的动作可见性（不可 toggle 复活、失败可重排）。

// newAutomationTestApp 构造一个带真实 SQLite 自动化存储的 ChatApp。
func newAutomationTestApp(t *testing.T) (*ChatApp, *automation.Scheduler, *automation.OffPeakQueue) {
	t.Helper()
	dir := t.TempDir()
	prevHome := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	store, err := automation.NewStore(filepath.Join(dir, "automations.json"))
	if err != nil {
		t.Fatalf("automation.NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	sched := automation.NewScheduler(store, nil)
	offPeak := automation.NewOffPeakQueueWithStore(store)

	sessStore, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("session.NewSessionStore: %v", err)
	}
	sess, err := sessStore.CreateSession(filepath.Join(dir, "ws"), "测试会话")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	app := NewChatApp(nil, sessStore, nil, nil)
	app.Scheduler = sched
	app.OffPeakQueue = offPeak
	app.SelectSession(sess.ID)
	app.ActiveTab = 1
	return app, sched, offPeak
}

// 列表页渲染任务卡片，并暴露「新建定时任务」入口。
func TestAutomationListRendersCardsAndCreateEntry(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	auto, err := sched.CreateAutomation(automation.CreateOptions{
		Title:        "每日巡检",
		Prompt:       "run lint and report",
		IntervalUnit: automation.UnitDaily,
		Interval:     1,
		Cron:         "0 9 * * *",
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}

	tt := ui.NewTesterWith(app.View, 1180, 820, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("每日巡检") {
		t.Fatal("expected the task card in the automation list")
	}
	if !tt.HasText("每 1 day") && !tt.HasText("daily") && !tt.HasText("已运行 0 次") {
		t.Errorf("expected schedule summary and run count on the card")
	}
	if !tt.HasText("定时任务") || !tt.HasText("闲时任务") {
		t.Error("expected both page tabs")
	}

	if err := tt.Click("新建定时任务"); err != nil {
		t.Fatalf("click 新建定时任务: %v", err)
	}
	if app.automationPage.View != AutomationViewEditCron {
		t.Fatalf("expected edit view after clicking create, got %v", app.automationPage.View)
	}
	if !app.automationPage.Draft.IsNew {
		t.Error("create entry must open a new draft")
	}
	_ = auto
}

// 编辑已有任务：打开后表单回填真实字段，保存只提交改动。
func TestAutomationEditLoadsAndSaves(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	auto, err := sched.CreateAutomation(automation.CreateOptions{
		Title:        "原始标题",
		Prompt:       "original prompt",
		IntervalUnit: automation.UnitHourly,
		Interval:     3,
		Cron:         "* * * * *",
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}
	originalNext := auto.NextRun

	app.OpenAutomationEdit(auto.ID)
	draft := app.automationPage.Draft
	if draft.IsNew {
		t.Fatal("editing an existing task must not be treated as new")
	}
	if draft.Title != "原始标题" || draft.Prompt != "original prompt" {
		t.Fatalf("draft not loaded from the task: %+v", draft)
	}
	if draft.Interval != 3 || draft.IntervalUnit != automation.UnitHourly {
		t.Fatalf("schedule not loaded from ScheduleRule: %+v", draft)
	}
	if draft.ScheduleKind != AutomationScheduleInterval {
		t.Fatalf("schedule kind = %v, want interval", draft.ScheduleKind)
	}

	// 只改标题：保存后调度不能被重算（NextRun 必须保持原值）。
	app.automationPage.Draft.Title = "改名后的任务"
	app.automationPage.Draft.Prompt = "updated prompt"
	app.SaveAutomationDraft()

	if app.automationPage.Draft.Error != "" {
		t.Fatalf("save failed: %s", app.automationPage.Draft.Error)
	}
	updated, ok := sched.Store().Get(auto.ID)
	if !ok {
		t.Fatal("automation disappeared after save")
	}
	if updated.Title != "改名后的任务" || updated.Prompt != "updated prompt" {
		t.Fatalf("fields not persisted: %+v", updated)
	}
	if updated.NextRun.UnixMilli() != originalNext.UnixMilli() {
		t.Fatalf("title-only edit must not reschedule: %s -> %s", originalNext, updated.NextRun)
	}
}

// 编辑调度：把任务改成「从现在起 N 分钟后跑一次」，必须变为一次性任务。
func TestAutomationEditSwitchToDelayOnce(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	auto, err := sched.CreateAutomation(automation.CreateOptions{
		Title:        "改成延迟",
		Prompt:       "do it",
		IntervalUnit: automation.UnitMinute,
		Interval:     30,
		Cron:         "* * * * *",
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}

	app.OpenAutomationEdit(auto.ID)
	app.automationPage.Draft.ScheduleKind = AutomationScheduleOnce
	app.automationPage.Draft.DelayMinutes = 12
	app.automationPage.Draft.ScheduleEdited = true
	app.SaveAutomationDraft()

	if app.automationPage.Draft.Error != "" {
		t.Fatalf("save failed: %s", app.automationPage.Draft.Error)
	}
	updated, _ := sched.Store().Get(auto.ID)
	if updated.Recurring {
		t.Error("delay-once edit must make the task one-shot")
	}
	if updated.DelayMinutes != 12 {
		t.Fatalf("delay_minutes = %d, want 12", updated.DelayMinutes)
	}
	if updated.ScheduleRule == nil || updated.ScheduleRule.Unit != automation.UnitMinute {
		t.Fatalf("one-shot task should carry a minute-anchored rule: %+v", updated.ScheduleRule)
	}
	// 目标时刻应落在 ~12 分钟后（留 2 分钟渲染/执行余量）。
	delta := time.Until(updated.NextRun)
	if delta < 10*time.Minute || delta > 14*time.Minute {
		t.Fatalf("next run = %s (in %s), want ~12m", updated.NextRun, delta)
	}
}

// 表单校验：空标题 / 空指令 / 非法 cron 必须在写库前被拒绝。
func TestAutomationEditValidation(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)
	app.OpenAutomationCreate()

	// 空标题
	app.automationPage.Draft.Title = ""
	app.automationPage.Draft.Prompt = "x"
	app.SaveAutomationDraft()
	if app.automationPage.Draft.Error == "" {
		t.Fatal("empty title must be rejected")
	}

	// 空指令
	app.automationPage.Draft.Title = "title"
	app.automationPage.Draft.Prompt = "  "
	app.SaveAutomationDraft()
	if app.automationPage.Draft.Error == "" {
		t.Fatal("empty prompt must be rejected")
	}

	// 非法 cron
	app.automationPage.Draft.Prompt = "do it"
	app.automationPage.Draft.ScheduleKind = AutomationScheduleCron
	app.automationPage.Draft.Cron = "not a cron"
	app.SaveAutomationDraft()
	if app.automationPage.Draft.Error == "" {
		t.Fatal("invalid cron must be rejected")
	}

	// 全部校验失败都不能落库。
	if list := sched.Store().List(); len(list) != 0 {
		t.Fatalf("rejected drafts must not persist anything, got %d rows", len(list))
	}
}

// 新建任务：默认是「每 1 天」，保存后进入列表并出现在卡片里。
func TestAutomationCreateSavesAndReturnsToList(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)
	app.OpenAutomationCreate()

	app.automationPage.Draft.Title = "新建的每日任务"
	app.automationPage.Draft.Prompt = "daily check"
	app.SaveAutomationDraft()

	if app.automationPage.Draft.Error != "" {
		t.Fatalf("create failed: %s", app.automationPage.Draft.Error)
	}
	if app.automationPage.View != AutomationViewList {
		t.Fatalf("expected to return to the list, got view %v", app.automationPage.View)
	}
	list := sched.Store().List()
	if len(list) != 1 {
		t.Fatalf("expected 1 automation, got %d", len(list))
	}
	if list[0].Title != "新建的每日任务" {
		t.Fatalf("unexpected title: %s", list[0].Title)
	}
	// 归属由 UI 从当前会话注入。
	if list[0].OriginSessionID == "" {
		t.Error("UI-created automation should be bound to the current session")
	}

	tt := ui.NewTesterWith(app.View, 1180, 820, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("新建的每日任务") {
		t.Fatal("expected the new task in the list after saving")
	}
}

// 运行历史页：渲染真实台账（触发来源、派发状态、结果）。
func TestAutomationHistoryRendersRuns(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	auto, err := sched.CreateAutomation(automation.CreateOptions{
		Title:     "历史任务",
		Prompt:    "do it",
		Recurring: false,
		Cron:      "0 9 * * *",
		MaxRuns:   1,
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}

	now := time.Now()
	schedAt := now.Add(-time.Hour)
	runID := auto.ID + ":1234567890"
	if err := sched.Store().UpsertRunClaimed(runID, auto.ID, "", &schedAt, automation.TriggerSchedule, now); err != nil {
		t.Fatalf("UpsertRunClaimed: %v", err)
	}
	if err := sched.Store().MarkRunDispatch(runID, automation.RunDispatchDispatched, "sess_x", "", "", now); err != nil {
		t.Fatalf("MarkRunDispatch: %v", err)
	}
	if err := sched.Store().MarkRunOutcome(runID, automation.OutcomeSucceeded, "sess_x", "ok", "", now); err != nil {
		t.Fatalf("MarkRunOutcome: %v", err)
	}

	app.OpenAutomationEdit(auto.ID)
	app.automationPage.EditTab = AutomationEditTabHistory
	app.LoadAutomationRuns(auto.ID)

	if len(app.automationPage.History.Runs) != 1 {
		t.Fatalf("expected 1 run in history, got %d", len(app.automationPage.History.Runs))
	}

	tt := ui.NewTesterWith(app.View, 1180, 820, ui.TesterOptions{Dark: true})
	tt.Frame()
	for _, want := range []string{"运行历史（1 条）", "定时", "已派发", "成功"} {
		if !tt.HasText(want) {
			t.Errorf("history view missing %q", want)
		}
	}
}

// 新建任务的历史页显示空态（还没有运行记录）。
func TestAutomationHistoryEmptyForNewDraft(t *testing.T) {
	app, _, _ := newAutomationTestApp(t)
	app.OpenAutomationCreate()
	app.automationPage.EditTab = AutomationEditTabHistory

	tt := ui.NewTesterWith(app.View, 1180, 820, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("任务尚未保存") {
		t.Error("new draft should explain that run history needs a saved task")
	}
}

// 删除确认：列表页删除按钮先弹确认，确认后才真正删除。
func TestAutomationDeleteRequiresConfirmation(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	auto, err := sched.CreateAutomation(automation.CreateOptions{
		Title:     "待删除任务",
		Prompt:    "do it",
		Recurring: true,
		Cron:      "0 9 * * *",
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}

	tt := ui.NewTesterWith(app.View, 1180, 820, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("click 删除: %v", err)
	}
	if app.automationPage.DeleteConfirmID != auto.ID {
		t.Fatalf("delete should require confirmation, got confirm id %q", app.automationPage.DeleteConfirmID)
	}
	if _, ok := sched.Store().Get(auto.ID); !ok {
		t.Fatal("task must not be deleted before the user confirms")
	}

	// 确认框渲染后再点确认
	tt.Frame()
	if !tt.HasText("删除定时任务？") {
		t.Fatal("expected the delete confirmation dialog")
	}
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("confirm delete: %v", err)
	}
	if _, ok := sched.Store().Get(auto.ID); ok {
		t.Fatal("task should be deleted after confirmation")
	}
}

// 终态任务在列表页不提供「立即运行 / 暂停」，失败任务提供「重新启动」。
func TestAutomationListTerminalActions(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	now := time.Now()
	failed := &automation.Automation{
		ID: "auto_failed", Title: "失败任务", Prompt: "x",
		Status: automation.StatusFailed, Enabled: false,
		CreatedAt: now, UpdatedAt: now, LastError: "model not configured",
	}
	if err := sched.Store().Add(failed); err != nil {
		t.Fatalf("seed failed automation: %v", err)
	}

	tt := ui.NewTesterWith(app.View, 1180, 820, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("失败任务") {
		t.Fatal("expected the failed task card")
	}
	if _, ok := tt.Find("立即运行"); ok {
		t.Error("failed task must not offer 立即运行")
	}
	if _, ok := tt.Find("暂停"); ok {
		t.Error("failed task must not offer 暂停 (two-step revival)")
	}
	if err := tt.Click("重新启动"); err != nil {
		t.Fatalf("failed task should offer 重新启动: %v", err)
	}

	restarted, _ := sched.Store().Get("auto_failed")
	if restarted.Status != automation.StatusActive {
		t.Fatalf("restart should reactivate the task, got %s", restarted.Status)
	}
}

// 状态筛选与页签切换。
func TestAutomationListFilterAndTabs(t *testing.T) {
	app, sched, offPeak := newAutomationTestApp(t)

	now := time.Now()
	paused := &automation.Automation{
		ID: "auto_paused", Title: "暂停中的任务", Prompt: "x",
		Status: automation.StatusPaused, Enabled: false,
		CreatedAt: now, UpdatedAt: now,
	}
	active := &automation.Automation{
		ID: "auto_active", Title: "运行中的任务", Prompt: "x",
		Status: automation.StatusActive, Enabled: true,
		Cron: "0 9 * * *", NextRun: now.Add(time.Hour),
		CreatedAt: now, UpdatedAt: now,
	}
	for _, a := range []*automation.Automation{paused, active} {
		if err := sched.Store().Add(a); err != nil {
			t.Fatalf("seed %s: %v", a.ID, err)
		}
	}
	if _, _, err := offPeak.EnqueueWithOptions(automation.OffPeakEnqueueOptions{
		Title: "闲时任务甲", Prompt: "do it", PermissionMode: "build",
	}); err != nil {
		t.Fatalf("enqueue offpeak: %v", err)
	}

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("暂停中的任务") || !tt.HasText("运行中的任务") {
		t.Fatal("expected both tasks on 全部 filter")
	}

	// 点「已暂停」筛选
	if err := tt.Click("已暂停"); err != nil {
		t.Fatalf("click 已暂停 filter: %v", err)
	}
	if app.automationPage.StatusFilter != AutomationFilterPaused {
		t.Fatalf("status filter = %v, want paused", app.automationPage.StatusFilter)
	}
	tt.Frame()
	if !tt.HasText("暂停中的任务") {
		t.Error("expected paused task under the paused filter")
	}
	if tt.HasText("运行中的任务") {
		t.Error("active task must be filtered out")
	}

	// 切到闲时任务页：筛选复位，展示闲时行
	if err := tt.Click("闲时任务"); err != nil {
		t.Fatalf("click 闲时任务 tab: %v", err)
	}
	if app.automationPage.PageTab != AutomationTabOffPeak {
		t.Fatalf("page tab = %v, want off-peak", app.automationPage.PageTab)
	}
	if app.automationPage.StatusFilter != AutomationFilterAll {
		t.Error("switching tabs must reset the status filter")
	}
	tt.Frame()
	if !tt.HasText("闲时任务甲") {
		t.Error("expected the off-peak task row")
	}
}

// 闲时任务：新建后进入队列并落在闲时页。
func TestOffPeakCreateSavesIntoQueue(t *testing.T) {
	app, _, offPeak := newAutomationTestApp(t)

	app.OpenOffPeakCreate()
	app.automationPage.OffPeakDraft.Title = "闲时重构"
	app.automationPage.OffPeakDraft.Prompt = "refactor utils"
	app.SaveOffPeakDraft()

	if app.automationPage.OffPeakDraft.Error != "" {
		t.Fatalf("off-peak create failed: %s", app.automationPage.OffPeakDraft.Error)
	}
	if app.automationPage.View != AutomationViewList {
		t.Fatalf("expected to return to the list, got %v", app.automationPage.View)
	}
	if app.automationPage.PageTab != AutomationTabOffPeak {
		t.Error("should land on the off-peak tab after creating one")
	}
	list := offPeak.List()
	if len(list) != 1 || list[0].Title != "闲时重构" {
		t.Fatalf("unexpected off-peak queue: %+v", list)
	}
	// 空权限不得隐式提权到 yolo。
	if list[0].PermissionMode == "yolo" {
		t.Error("off-peak task must not default to yolo")
	}

	tt := ui.NewTesterWith(app.View, 1180, 820, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("闲时重构") {
		t.Fatal("expected the off-peak task in the list")
	}
}

// 权限档位：UI 里选择的档位必须写进任务定义（模型不可改，用户可选）。
func TestAutomationCreatePersistsChosenPermission(t *testing.T) {
	app, sched, _ := newAutomationTestApp(t)

	app.OpenAutomationCreate()
	app.automationPage.Draft.Title = "权限任务"
	app.automationPage.Draft.Prompt = "do it"
	app.automationPage.Draft.PermissionMode = "guarded"
	app.SaveAutomationDraft()

	if app.automationPage.Draft.Error != "" {
		t.Fatalf("create failed: %s", app.automationPage.Draft.Error)
	}
	list := sched.Store().List()
	if len(list) != 1 {
		t.Fatalf("expected 1 automation, got %d", len(list))
	}
	if list[0].PermissionMode != "guarded" {
		t.Fatalf("permission mode = %q, want the one chosen in the UI", list[0].PermissionMode)
	}
}
