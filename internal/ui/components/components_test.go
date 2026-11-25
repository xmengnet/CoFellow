package components

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zcode-go/internal/automation"
	"zcode-go/internal/core/plan"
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

func TestComponents_PlanCard(t *testing.T) {
	approved := false
	expanded := false

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			PlanCard(c, "Step 1: Test", "pending_review", nil, func() {
				approved = true
			}, nil, &expanded)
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

	answers := make(map[string]string)
	submitted := false
	questionIndex := 0

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			QuestionCard(c, questions, questionIndex, answers, func(qText, label string, multi bool) {
				answers[qText] = label
			}, func(index int) {
				questionIndex = index
			}, func() {
				submitted = true
			})
		})
	}, 600, 400)

	tt.Frame()
	if !tt.HasText("Which authentication method?") {
		t.Errorf("expected question text in frame")
	}

	// 点击选项
	if err := tt.Click("OAuth2"); err != nil {
		t.Fatalf("failed to click OAuth2 option: %v", err)
	}
	if answers["Which authentication method?"] != "OAuth2" {
		t.Errorf("expected OAuth2 selected, got %q", answers["Which authentication method?"])
	}

	// 点击提交
	tt.Frame()
	if err := tt.Click("提交答案"); err != nil {
		t.Fatalf("failed to click 提交答案: %v", err)
	}
	if !submitted {
		t.Errorf("expected submitted to be true")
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
	answers := make(map[string]string)
	questionIndex := 0
	submitted := 0

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			QuestionCard(c, questions, questionIndex, answers, func(qText, label string, multi bool) {
				answers[qText] = label
			}, func(index int) {
				questionIndex = index
			}, func() {
				submitted++
			})
		})
	}, 640, 520)

	tt.Frame()
	if !tt.HasText("Choose a scope") {
		t.Fatal("first question should be visible")
	}
	if tt.HasText("Choose storage") {
		t.Fatal("second question must not be stacked in the first page")
	}
	if !tt.HasText("第 1 / 2 题") {
		t.Fatal("progress badge should show the first step")
	}
	if _, ok := tt.Find("提交答案"); ok {
		t.Fatal("non-final step must not expose submit")
	}

	if err := tt.Click("Small"); err != nil {
		t.Fatalf("select first answer: %v", err)
	}
	if err := tt.Click("下一题"); err != nil {
		t.Fatalf("go to next question: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Choose storage") || tt.HasText("Choose a scope") {
		t.Fatal("only the second question should be visible after advancing")
	}
	if !tt.HasText("第 2 / 2 题") {
		t.Fatal("progress badge should show the second step")
	}
	if _, ok := tt.Find("下一题"); ok {
		t.Fatal("final step must not expose next")
	}

	if err := tt.Click("Remote"); err != nil {
		t.Fatalf("select second answer: %v", err)
	}
	if err := tt.Click("提交答案"); err != nil {
		t.Fatalf("submit answers: %v", err)
	}
	if submitted != 1 {
		t.Fatalf("submit called %d times, want 1", submitted)
	}
	if answers["Choose a scope"] != "Small" || answers["Choose storage"] != "Remote" {
		t.Fatalf("answers lost while stepping: %+v", answers)
	}

	// 返回上一题时已选答案仍在。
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
		},
	}
	offPeakTasks := []*automation.OffPeakTask{
		{
			ID:        "op_01",
			Title:     "Refactor Utils",
			Status:    automation.OffPeakQueued,
			CreatedAt: now,
		},
	}

	deletedID := ""
	pausedID := ""
	ranID := ""
	cancelledOffPeakID := ""
	tt := ui.NewTester(func(c *ui.Context) {
		AutomationView(c, cronTasks, offPeakTasks, AutomationActions{
			OnCreateCron:    func() {},
			OnCreateOffPeak: func() {},
			OnDeleteCron: func(id string) {
				deletedID = id
			},
			OnTogglePause: func(id string) {
				pausedID = id
			},
			OnRunNow: func(id string) {
				ranID = id
			},
			OnCancelOffPeak: func(id string) {
				cancelledOffPeakID = id
			},
		})
	}, 900, 620)

	tt.Frame()
	if !tt.HasText("Health Check") || !tt.HasText("Refactor Utils") {
		t.Errorf("expected automation titles in frame")
	}

	// 立即运行 / 暂停 / 删除三个入口都可用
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

	// 闲时排队任务支持取消排队
	tt.Frame()
	if err := tt.Click("取消排队"); err != nil {
		t.Fatalf("failed to click 取消排队: %v", err)
	}
	if cancelledOffPeakID != "op_01" {
		t.Errorf("expected op_01 cancelled, got %s", cancelledOffPeakID)
	}
}
