package components

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"zcode-go/internal/automation"
	"zcode-go/internal/core/plan"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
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
	if !tt.HasText("Active") || !tt.HasText("+new") {
		t.Errorf("badge or diff view text missing in frame")
	}
}

func TestComponents_PlanCardAndToolCard(t *testing.T) {
	approved := false
	expanded := false

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			PlanCard(c, "Step 1: Test", "pending_review", func() {
				approved = true
			}, nil, &expanded)

			ToolCard(c, "read", types.ToolStateCompleted, "file content", &expanded)
		})
	}, 600, 400)

	// 1. 点击「批准方案」按钮
	if err := tt.Click("批准方案"); err != nil {
		t.Fatalf("failed to click 批准方案: %v", err)
	}
	if !approved {
		t.Errorf("expected approved callback to be invoked")
	}

	// 2. 点击 Expand 工具卡片
	if err := tt.Click("Expand"); err != nil {
		t.Fatalf("failed to click Expand: %v", err)
	}
	if !expanded {
		t.Errorf("expected expanded to be true")
	}
}

func TestComponents_Sidebar(t *testing.T) {
	sessions := []session.SessionMeta{
		{ID: "sess_01", Title: "First Task", UpdatedAt: time.Now()},
		{ID: "sess_02", Title: "Second Task", UpdatedAt: time.Now()},
	}

	selectedID := ""
	newClicked := false

	tt := ui.NewTester(func(c *ui.Context) {
		Sidebar(c, sessions, "sess_01", func(id string) {
			selectedID = id
		}, func() {
			newClicked = true
		}, nil)
	}, 300, 500)

	if err := tt.Click("+ New Task"); err != nil {
		t.Fatalf("failed to click + New Task: %v", err)
	}
	if !newClicked {
		t.Errorf("expected new task clicked")
	}

	if err := tt.Click("Second Task"); err != nil {
		t.Fatalf("failed to click Second Task: %v", err)
	}
	if selectedID != "sess_02" {
		t.Errorf("expected sess_02 selected, got %q", selectedID)
	}
}

func TestComponents_ReasoningCard(t *testing.T) {
	isOpen := false
	reasoning := "Analysing project structure and calculating token budget..."

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			ReasoningCard(c, reasoning, false, &isOpen)
		})
	}, 500, 300)

	tt.Frame()
	if !tt.HasText("Thought Process") {
		t.Errorf("expected 'Thought Process' header")
	}

	// 展开思考过程
	if err := tt.Click("Expand Thought"); err != nil {
		t.Fatalf("failed to click Expand Thought: %v", err)
	}
	if !isOpen {
		t.Errorf("expected isOpen to be true")
	}

	tt.Frame()
	if !tt.HasText(reasoning) {
		t.Errorf("expected reasoning text visible when expanded")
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

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			QuestionCard(c, questions, answers, func(qText, label string, multi bool) {
				answers[qText] = label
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
	if err := tt.Click("Submit Answers"); err != nil {
		t.Fatalf("failed to click Submit Answers: %v", err)
	}
	if !submitted {
		t.Errorf("expected submitted to be true")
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
			Path:    "docs/README.md",
			Type:    "markdown",
			Title:   "README.md",
			Content: "# Hello CoFellow\nWelcome!",
		},
	}

	selectedID := "art_1"

	tt := ui.NewTester(func(c *ui.Context) {
		ArtifactViewer(c, artifacts, selectedID, func(id string) {
			selectedID = id
		}, MarkdownDarkTheme())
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
