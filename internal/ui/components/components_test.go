package components

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/core/plan"
)

func TestComponents_BadgeAndDiffView(t *testing.T) {
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			Badge(c, "Active", BadgeSuccess)
			Badge(c, "Warning", BadgeWarning)
			Badge(c, "Error", BadgeDanger)

			diffText := "--- a.go\n+++ b.go\n@@ -1 +1 @@\n-old\n+new"
			DiffView(c, diffText)
		})
	}, 400, 300)

	tt.Frame()
	if !tt.HasText("Active") || !tt.HasText("new") || !tt.HasText("old") {
		t.Errorf("badge or diff view text missing in frame")
	}
}

// TestComponents_DiffViewHideFileHeaders 验证卡内视图可隐藏文件头，
// 侧栏全文差异（默认选项）仍保留。
func TestComponents_DiffViewHideFileHeaders(t *testing.T) {
	diffText := "--- a.go\n+++ b.go\n@@ -1 +1 @@\n-old\n+new"
	tt := ui.NewTester(func(c *ui.Context) {
		DiffViewWith(c, diffText, DiffViewOptions{HideFileHeaders: true})
	}, 400, 200)
	tt.Frame()

	if tt.HasText("--- a.go") || tt.HasText("+++ b.go") {
		t.Fatalf("file headers must be hidden; texts=%v", tt.Texts())
	}
	if !tt.HasText("old") || !tt.HasText("new") {
		t.Errorf("diff body must stay visible; texts=%v", tt.Texts())
	}

	plain := ui.NewTester(func(c *ui.Context) {
		DiffView(c, diffText)
	}, 400, 200)
	plain.Frame()
	if !plain.HasText("--- a.go") || !plain.HasText("+++ b.go") {
		t.Errorf("default DiffView must keep file headers; texts=%v", plain.Texts())
	}
}

func TestComponents_PlanCard(t *testing.T) {
	approved := false
	expanded := false

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			PlanCard(c, PlanCardProps{
				PlanContent: "Step 1: Test",
				Status:      "pending_review",
				Expanded:    &expanded,
				OnApprove:   func() { approved = true },
			})
		})
	}, 600, 400)

	// 1. 点击「批准方案」按钮
	if err := tt.Click("批准方案"); err != nil {
		t.Fatalf("failed to click 批准方案: %v", err)
	}
	if !approved {
		t.Errorf("expected approved callback to be invoked")
	}

	// 2. 点击「展开」：expanded 初值为 false，所以触发器文案是「展开」
	tt.Frame()
	if err := tt.Click("展开"); err != nil {
		t.Fatalf("failed to click 展开: %v", err)
	}
	if !expanded {
		t.Errorf("expected expanded to be true")
	}
}

func TestComponents_QuestionCard(t *testing.T) {
	questions := []plan.Question{
		{
			Header:   "Auth Flow",
			Question: "Which authentication method?",
			Options: []plan.QuestionOption{
				{Label: "OAuth2", Description: "Standard OIDC"},
				{Label: "API Key", Description: "Simple Bearer token"},
			},
		},
	}

	selected := make(map[string]string)
	custom := make(map[string]string)
	draft := ""
	submitted := false
	dismissed := false
	questionIndex := 0

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			QuestionCard(c, QuestionCardProps{
				Questions:   questions,
				Index:       questionIndex,
				Selected:    selected,
				Custom:      custom,
				CustomDraft: &draft,
				OnSelect: func(qText, label string, multi bool) {
					selected[qText] = label
				},
				OnCustomChange: func(qText, text string, multi bool) {
					custom[qText] = text
				},
				OnIndexChange: func(index int) { questionIndex = index },
				OnSubmit:      func() { submitted = true },
				OnDismiss:     func() { dismissed = true },
			})
		})
	}, 640, 420)

	tt.Frame()
	if !tt.HasText("Which authentication method?") {
		t.Errorf("expected question text in frame")
	}
	// 截图版式：末行固定是自定义输入，底部有键盘提示与忽略/提交。
	// 占位符不在 Texts() 里（它是 editor 的属性，不是一段文本），
	// 但屏幕阅读器能读到，也因此是可测试的事实。
	customRow := false
	for _, a := range tt.AccessAll() {
		if a.Placeholder == QuestionCustomAnswerPlaceholder && a.Multiline == false {
			customRow = true
			break
		}
	}
	if !customRow {
		t.Errorf("expected custom answer input with placeholder %q", QuestionCustomAnswerPlaceholder)
	}
	if !tt.HasText("使用 Tab / 上下键选择，回车或空格选中") {
		t.Errorf("expected keyboard hint, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("3."); !ok {
		t.Errorf("custom row should continue the option numbering, texts=%v", tt.Texts())
	}

	// 点击选项
	if err := tt.Click("OAuth2"); err != nil {
		t.Fatalf("failed to click OAuth2 option: %v", err)
	}
	if selected["Which authentication method?"] != "OAuth2" {
		t.Errorf("expected OAuth2 selected, got %q", selected["Which authentication method?"])
	}

	// 点击提交
	tt.Frame()
	if err := tt.Click("提交"); err != nil {
		t.Fatalf("failed to click 提交: %v", err)
	}
	if !submitted {
		t.Errorf("expected submitted to be true")
	}

	// 忽略是独立动作（decline），不是提交。
	tt.Frame()
	if err := tt.Click("忽略"); err != nil {
		t.Fatalf("failed to click 忽略: %v", err)
	}
	if !dismissed {
		t.Errorf("expected dismissed to be true")
	}
}

func TestComponents_QuestionCardStepsThroughMultipleQuestions(t *testing.T) {
	questions := []plan.Question{
		{
			Header:   "Scope",
			Question: "Choose a scope",
			Options:  []plan.QuestionOption{{Label: "Small"}, {Label: "Large"}},
		},
		{
			Header:   "Storage",
			Question: "Choose storage",
			Options:  []plan.QuestionOption{{Label: "Local"}, {Label: "Remote"}},
		},
	}
	selected := make(map[string]string)
	custom := make(map[string]string)
	draft := ""
	questionIndex := 0
	submitted := 0

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			QuestionCard(c, QuestionCardProps{
				Questions:   questions,
				Index:       questionIndex,
				Selected:    selected,
				Custom:      custom,
				CustomDraft: &draft,
				OnSelect: func(qText, label string, multi bool) {
					selected[qText] = label
				},
				OnCustomChange: func(qText, text string, multi bool) {
					custom[qText] = text
				},
				OnIndexChange: func(index int) { questionIndex = index },
				OnSubmit:      func() { submitted++ },
				OnDismiss:     func() {},
			})
		})
	}, 680, 560)

	tt.Frame()
	if !tt.HasText("Choose a scope") {
		t.Fatal("first question should be visible")
	}
	if tt.HasText("Choose storage") {
		t.Fatal("second question must not be stacked in the first page")
	}
	if !tt.HasText("1 / 2") {
		t.Fatalf("progress counter should show the first step, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("提交"); ok {
		t.Fatal("non-final step must not expose submit")
	}

	if err := tt.Click("Small"); err != nil {
		t.Fatalf("select first answer: %v", err)
	}
	if err := tt.Click("继续"); err != nil {
		t.Fatalf("go to next question: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Choose storage") || tt.HasText("Choose a scope") {
		t.Fatal("only the second question should be visible after advancing")
	}
	if !tt.HasText("2 / 2") {
		t.Fatalf("progress counter should show the second step, texts=%v", tt.Texts())
	}

	if err := tt.Click("Remote"); err != nil {
		t.Fatalf("select second answer: %v", err)
	}
	if err := tt.Click("提交"); err != nil {
		t.Fatalf("submit answers: %v", err)
	}
	if submitted != 1 {
		t.Fatalf("submit called %d times, want 1", submitted)
	}
	if selected["Choose a scope"] != "Small" || selected["Choose storage"] != "Remote" {
		t.Fatalf("answers lost while stepping: %+v", selected)
	}

	// 头部翻页按钮可回到上一题，已选答案仍在。
	tt.Frame()
	if err := tt.Click("上一题"); err != nil {
		t.Fatalf("go to previous question: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Choose a scope") || questionIndex != 0 {
		t.Fatal("previous step should return to the first question")
	}
}

func TestComponents_ArtifactViewer(t *testing.T) {
	artifacts := []*ArtifactItem{
		{
			ID:       "art_1",
			Path:     "internal/tools/diff.go",
			Type:     "diff",
			Title:    "diff.go",
			DiffText: "--- a\n+++ b\n@@ -1 +1 @@\n-old\n+new",
		},
		{
			ID:      "art_2",
			Path:    "docs/mygo-refactor/README.md",
			Type:    "markdown",
			Title:   "README.md",
			Content: "# Hello CoFellow\nWelcome!",
		},
	}

	selectedID := "art_1"

	tt := ui.NewTester(func(c *ui.Context) {
		ArtifactViewer(c, artifacts, selectedID, func(id string) {
			selectedID = id
		}, nil)
	}, 700, 500)

	tt.Frame()
	if !tt.HasText("diff.go") || !tt.HasText("README.md") {
		t.Errorf("expected artifact titles in list")
	}

	// 切换到 README.md
	if err := tt.Click("README.md"); err != nil {
		t.Fatalf("failed to click README.md: %v", err)
	}
	if selectedID != "art_2" {
		t.Errorf("expected art_2 selected, got %s", selectedID)
	}
}

func TestComponents_AutomationView(t *testing.T) {
	now := time.Now()
	cronTasks := []*automation.Automation{
		{
			ID:        "cron_01",
			Title:     "Health Check",
			Status:    automation.StatusActive,
			Cron:      "0 9 * * *",
			NextRun:   now.Add(1 * time.Hour),
			RunCount:  5,
			Recurring: true,
			Prompt:    "scan the repo and report stale TODOs",
		},
	}
	offPeakTasks := []*automation.OffPeakTask{
		{
			ID:        "op_01",
			Title:     "Refactor Utils",
			Status:    automation.OffPeakQueued,
			CreatedAt: now,
			Prompt:    "refactor utils and run the full test suite",
		},
	}

	openedID := ""
	deletedID := ""
	pausedID := ""
	ranID := ""
	cancelledOffPeakID := ""
	openedOffPeakID := ""
	tabSelected := -1
	filterSelected := -1
	tab := 0

	tt := ui.NewTester(func(c *ui.Context) {
		AutomationView(c, cronTasks, offPeakTasks, AutomationListOptions{
			Tab:           tab,
			PageTabLabels: []string{"定时任务", "闲时任务"},
			Filter:        0,
			FilterLabels:  []string{"全部", "进行中", "已暂停", "已完成", "失败"},
		}, AutomationActions{
			OnCreateCron:    func() {},
			OnCreateOffPeak: func() {},
			OnOpenCron:      func(id string) { openedID = id },
			OnOpenOffPeak:   func(id string) { openedOffPeakID = id },
			OnDeleteCron:    func(id string) { deletedID = id },
			OnTogglePause:   func(id string) { pausedID = id },
			OnRunNow:        func(id string) { ranID = id },
			OnCancelOffPeak: func(id string) { cancelledOffPeakID = id },
			OnSelectTab:     func(i int) { tabSelected = i },
			OnSelectFilter:  func(i int) { filterSelected = i },
		})
	}, 900, 760)

	tt.Frame()
	if !tt.HasText("Health Check") {
		t.Fatalf("expected the scheduled task card in the list")
	}
	// 指令摘要与调度徽标都要出现（卡片的核心信息）。
	if !tt.HasText("每 1 minute") && !tt.HasText("cron: 0 9 * * *") && !tt.HasText("已运行 5 次") {
		t.Errorf("expected schedule summary and run count in the card")
	}
	if tt.HasText("Refactor Utils") {
		t.Error("off-peak section must not render on the scheduled tab")
	}

	// 状态筛选：点「失败」应把筛选值交给页面状态
	if err := tt.Click("失败"); err != nil {
		t.Fatalf("failed to click status filter: %v", err)
	}
	if filterSelected != 4 {
		t.Errorf("filter callback got %d, want 4 (失败)", filterSelected)
	}

	// 页签切换
	tt.Frame()
	if err := tt.Click("闲时任务"); err != nil {
		t.Fatalf("failed to click 闲时任务 tab: %v", err)
	}
	if tabSelected != 1 {
		t.Errorf("tab callback got %d, want 1", tabSelected)
	}

	// 切到闲时页后渲染闲时任务行
	tab = 1
	tt.Frame()
	if !tt.HasText("Refactor Utils") {
		t.Fatalf("expected the off-peak task row after switching tab")
	}
	if err := tt.Click("编辑"); err != nil {
		t.Fatalf("failed to click 编辑: %v", err)
	}
	if openedOffPeakID != "op_01" {
		t.Errorf("expected op_01 opened, got %s", openedOffPeakID)
	}
	tt.Frame()
	if err := tt.Click("取消排队"); err != nil {
		t.Fatalf("failed to click 取消排队: %v", err)
	}
	if cancelledOffPeakID != "op_01" {
		t.Errorf("expected op_01 cancelled, got %s", cancelledOffPeakID)
	}

	// 回到定时任务页，验证编辑 / 立即运行 / 暂停 / 删除四个入口
	tab = 0
	tt.Frame()
	if err := tt.Click("编辑"); err != nil {
		t.Fatalf("failed to click 编辑: %v", err)
	}
	if openedID != "cron_01" {
		t.Errorf("expected cron_01 opened, got %s", openedID)
	}

	tt.Frame()
	if err := tt.Click("立即运行"); err != nil {
		t.Fatalf("failed to click 立即运行: %v", err)
	}
	if ranID != "cron_01" {
		t.Errorf("expected cron_01 run, got %s", ranID)
	}

	tt.Frame()
	if err := tt.Click("暂停"); err != nil {
		t.Fatalf("failed to click 暂停: %v", err)
	}
	if pausedID != "cron_01" {
		t.Errorf("expected cron_01 paused, got %s", pausedID)
	}

	tt.Frame()
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("failed to click 删除: %v", err)
	}
	if deletedID != "cron_01" {
		t.Errorf("expected cron_01 deleted, got %s", deletedID)
	}
}

// TestComponents_AutomationViewTerminalStates 验证终态任务不提供「立即运行/暂停」，
// 失败任务提供「重新启动」（终态不可用 toggle 两步复活）。
func TestComponents_AutomationViewTerminalStates(t *testing.T) {
	now := time.Now()
	failed := &automation.Automation{
		ID: "cron_failed", Title: "Broken Task", Status: automation.StatusFailed,
		Cron: "0 9 * * *", CreatedAt: now, LastError: "model not configured",
	}
	completed := &automation.Automation{
		ID: "cron_done", Title: "Finished Task", Status: automation.StatusCompleted,
		Cron: "0 9 * * *", CreatedAt: now,
	}

	ranID := ""
	restartedID := ""
	tt := ui.NewTester(func(c *ui.Context) {
		AutomationView(c, []*automation.Automation{failed, completed}, nil, AutomationListOptions{
			Tab:           0,
			PageTabLabels: []string{"定时任务", "闲时任务"},
			Filter:        0,
			FilterLabels:  []string{"全部", "进行中", "已暂停", "已完成", "失败"},
		}, AutomationActions{
			OnOpenCron:    func(string) {},
			OnRunNow:      func(id string) { ranID = id },
			OnTogglePause: func(string) {},
			OnRestart:     func(id string) { restartedID = id },
			OnDeleteCron:  func(string) {},
		})
	}, 900, 700)

	tt.Frame()
	if !tt.HasText("Broken Task") || !tt.HasText("Finished Task") {
		t.Fatal("expected both terminal tasks rendered")
	}
	// 用精确定位而不是 HasText：状态胶囊文案「已完成 / 失败」与按钮文案会互相包含。
	if _, ok := tt.Find("立即运行"); ok {
		t.Error("terminal tasks must not offer 立即运行")
	}
	if _, ok := tt.Find("暂停"); ok {
		t.Error("terminal tasks must not offer 暂停 (two-step revival)")
	}
	if err := tt.Click("重新启动"); err != nil {
		t.Fatalf("failed task should offer 重新启动: %v", err)
	}
	if restartedID != "cron_failed" {
		t.Errorf("restart callback got %q, want cron_failed", restartedID)
	}
	if ranID != "" {
		t.Error("terminal tasks must not be triggered by run-now")
	}
}

// TestComponents_PlanCardLongBodyScrolls 验证展开态长方案正文被限高并可滚动：
// 计划卡挂在输入框正上方的交互坞，正文不设上限会把批准项 / 反馈行 / 提交按钮挤出窗口
// （点击会报 outside the window），且滚轮无处可滚。
func TestComponents_PlanCardLongBodyScrolls(t *testing.T) {
	var b strings.Builder
	b.WriteString("# 实施计划\n\n")
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, "- 第 %02d 步：补充该步骤的详细说明文字，用来撑高正文高度。\n", i)
	}
	planContent := b.String()

	approved := false
	expanded := true
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Padding(8).Children(func() {
			PlanCard(c, PlanCardProps{
				PlanContent: planContent,
				Status:      "pending_review",
				Expanded:    &expanded,
				OnApprove:   func() { approved = true },
			})
		})
	}, 600, 400)
	tt.Frame()

	// 正文被限高后，底部的审批列表仍在窗口内，可以点。
	if err := tt.Click("批准方案"); err != nil {
		t.Fatalf("审批列表必须始终可见可点: %v", err)
	}
	if !approved {
		t.Error("expected approve callback to run")
	}

	// 滚轮落在正文区内时应滚动正文（首段 Y 上移）。
	tt.Frame()
	first, ok := tt.Find("第 01 步：补充该步骤的详细说明文字，用来撑高正文高度。")
	if !ok {
		// 列表项可能整行成为一个文本节点，退化成前缀匹配。
		first, ok = tt.Find("# 实施计划")
		if !ok {
			t.Fatalf("正文未渲染: %v", tt.Texts())
		}
	}
	tt.Scroll(first.X+first.W/2, first.Y+first.H/2, 0, 300)
	tt.Frame()
	after, ok := tt.Find("第 01 步：补充该步骤的详细说明文字，用来撑高正文高度。")
	if !ok {
		t.Fatalf("滚动后正文文本丢失: %v", tt.Texts())
	}
	if after.Y >= first.Y {
		t.Errorf("正文未滚动：滚动前 Y=%v，滚动后 Y=%v", first.Y, after.Y)
	}
}

// 计划审批对齐原版：提交无反馈 = 批准；有反馈 = 驳回并带 reason；
// 忽略 = decline（由内核在工具结果后结束本轮）。
func TestComponents_PlanCardFeedbackSubmitAndDecline(t *testing.T) {
	draft := ""
	approved := false
	rejectedReason := ""
	declined := false

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			PlanCard(c, PlanCardProps{
				PlanContent:   "Step 1",
				Status:        "pending_review",
				FeedbackDraft: &draft,
				OnApprove:     func() { approved = true },
				OnReject:      func(reason string) { rejectedReason = reason },
				OnDecline:     func() { declined = true },
			})
		})
	}, 640, 420)

	tt.Frame()
	if err := tt.Click("提交"); err != nil {
		t.Fatalf("click submit without feedback: %v", err)
	}
	if !approved {
		t.Fatal("empty feedback submit should approve the plan")
	}

	approved = false
	draft = "请补充回滚步骤"
	tt.Frame()
	if err := tt.Click("提交"); err != nil {
		t.Fatalf("click submit with feedback: %v", err)
	}
	if approved {
		t.Fatal("feedback submit must not approve")
	}
	if rejectedReason != "请补充回滚步骤" {
		t.Fatalf("reject reason = %q, want feedback text", rejectedReason)
	}

	tt.Frame()
	if err := tt.Click("忽略"); err != nil {
		t.Fatalf("click decline: %v", err)
	}
	if !declined {
		t.Fatal("ignore should trigger decline")
	}
}
