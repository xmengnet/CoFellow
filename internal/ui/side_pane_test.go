package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"zcode-go/internal/core/types"
	"zcode-go/internal/ui/components"
)

func TestSidePaneOpenAndClose(t *testing.T) {
	app := &ChatApp{
		SidePaneWidth: SidePaneDefaultWidth,
	}

	if app.SidePaneOpen {
		t.Fatalf("expected SidePane to be closed initially")
	}

	// 展开
	app.OpenSidePane()
	if !app.SidePaneOpen {
		t.Fatalf("expected SidePane to be open after OpenSidePane")
	}
	if app.SidePaneWidth != SidePaneDefaultWidth {
		t.Fatalf("expected SidePaneWidth %f, got %f", SidePaneDefaultWidth, app.SidePaneWidth)
	}

	// 切换收起
	app.ToggleSidePane()
	if app.SidePaneOpen {
		t.Fatalf("expected SidePane to be closed after ToggleSidePane")
	}

	// 再次切换展开
	app.ToggleSidePane()
	if !app.SidePaneOpen {
		t.Fatalf("expected SidePane to be open after ToggleSidePane")
	}

	// 显式收起
	app.CloseSidePane()
	if app.SidePaneOpen {
		t.Fatalf("expected SidePane to be closed after CloseSidePane")
	}
}

func TestSidePaneTabsLifecycle(t *testing.T) {
	app := &ChatApp{
		SidePaneWidth: SidePaneDefaultWidth,
	}

	// 1. 打开第一个 Diff 标签
	app.OpenDiffTab("pkg/main.go", "@@ -1 +1 @@\n-old\n+new")
	if !app.SidePaneOpen {
		t.Fatalf("expected SidePane to auto open when tab is opened")
	}
	if len(app.SidePaneTabs) != 1 {
		t.Fatalf("expected 1 tab, got %d", len(app.SidePaneTabs))
	}
	if app.ActiveSidePaneTabID != "diff:pkg/main.go" {
		t.Fatalf("expected active tab diff:pkg/main.go, got %s", app.ActiveSidePaneTabID)
	}

	// 2. 打开第二个 File 标签
	app.OpenFileTab("README.md", "# Hello World")
	if len(app.SidePaneTabs) != 2 {
		t.Fatalf("expected 2 tabs, got %d", len(app.SidePaneTabs))
	}
	if app.ActiveSidePaneTabID != "file:README.md" {
		t.Fatalf("expected active tab file:README.md, got %s", app.ActiveSidePaneTabID)
	}

	// 3. 再次打开第一个 Diff 标签（验证去重激活）
	app.OpenDiffTab("pkg/main.go", "@@ -1 +1 @@\n-old\n+updated")
	if len(app.SidePaneTabs) != 2 {
		t.Fatalf("expected still 2 tabs after duplicate open, got %d", len(app.SidePaneTabs))
	}
	if app.ActiveSidePaneTabID != "diff:pkg/main.go" {
		t.Fatalf("expected active tab to switch back to diff:pkg/main.go, got %s", app.ActiveSidePaneTabID)
	}

	// 4. 关闭当前选中的 Tab（应当平滑选定剩余的 file:README.md）
	app.CloseSidePaneTab("diff:pkg/main.go")
	if len(app.SidePaneTabs) != 1 {
		t.Fatalf("expected 1 tab left, got %d", len(app.SidePaneTabs))
	}
	if app.ActiveSidePaneTabID != "file:README.md" {
		t.Fatalf("expected active tab file:README.md after close, got %s", app.ActiveSidePaneTabID)
	}

	// 5. 关闭最后一个 Tab
	app.CloseSidePaneTab("file:README.md")
	if len(app.SidePaneTabs) != 0 {
		t.Fatalf("expected 0 tabs, got %d", len(app.SidePaneTabs))
	}
	if app.ActiveSidePaneTabID != "" {
		t.Fatalf("expected empty active tab ID, got %s", app.ActiveSidePaneTabID)
	}
}

func TestSidePaneConversationToolLinkage(t *testing.T) {
	app := &ChatApp{
		SidePaneWidth: SidePaneDefaultWidth,
	}

	// 1. 模拟对话中工具调用：edit/diff 工具输出
	editTool := &ToolDisplayItem{
		ToolCallID: "tc-1",
		ToolName:   "edit",
		State:      types.ToolStateCompleted,
		Output:     "--- a/file.go\n+++ b/file.go\n@@ -1,3 +1,3 @@\n-hello\n+world",
	}
	app.openToolInSidePane(editTool)

	if !app.SidePaneOpen {
		t.Fatalf("expected SidePane to open for diff tool")
	}
	if app.ActiveSidePaneTabID != "diff:edit" {
		t.Fatalf("expected diff tab to be active, got %s", app.ActiveSidePaneTabID)
	}

	// 2. 模拟对话中工具调用：bash 终端输出
	bashTool := &ToolDisplayItem{
		ToolCallID: "tc-2",
		ToolName:   "bash",
		State:      types.ToolStateCompleted,
		Output:     "$ go test ./...\nPASS\nok  zcode-go  0.42s",
	}
	app.openToolInSidePane(bashTool)

	if app.ActiveSidePaneTabID != "terminal:tc-2" {
		t.Fatalf("expected terminal tab to be active, got %s", app.ActiveSidePaneTabID)
	}
}

func TestSidePaneReviewChangesCount(t *testing.T) {
	app := &ChatApp{
		SidePaneWidth: SidePaneDefaultWidth,
		Artifacts: []*components.ArtifactItem{
			{ID: "1", Path: "main.go", Type: "diff", DiffText: "+1\n-1"},
			{ID: "2", Path: "test.go", Type: "diff", DiffText: "+5"},
		},
	}

	if count := app.GetChangesCount(); count != 2 {
		t.Fatalf("expected 2 changes, got %d", count)
	}

	app.OpenChangesTab()
	if !app.SidePaneOpen {
		t.Fatalf("expected SidePane to open")
	}
	if app.ActiveSidePaneTabID != "sidepane:changes" {
		t.Fatalf("expected active tab sidepane:changes, got %s", app.ActiveSidePaneTabID)
	}
}

func TestSidePaneReviewInlineDiffToggle(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Artifacts = []*components.ArtifactItem{
		{
			ID:       "art-1",
			Path:     "internal/ui/chat.go",
			Title:    "chat.go",
			Type:     "diff",
			DiffText: "--- a/chat.go\n+++ b/chat.go\n@@ -10,3 +10,4 @@\n-oldLine\n+newLine1\n+newLine2",
		},
	}

	app.OpenChangesTab()

	tt := ui.NewTester(app.View, 1000, 700)
	tt.Frame()

	// 1. 验证 Review 头部统计
	if !tt.HasText("审查变更") {
		t.Fatalf("expected review title in side pane")
	}

	// 2. 默认应展开该文件的 Diff 内容，显示剥离符号后的代码
	if !tt.HasText("newLine1") || !tt.HasText("newLine2") {
		t.Fatalf("expected diff content to be visible by default")
	}

	// 3. 点击卡片头折叠
	if err := tt.Click("切换 chat.go"); err != nil {
		t.Fatalf("failed to click toggle header: %v", err)
	}
	tt.Frame()

	// 4. 再次点击卡片头重新展开
	if err := tt.Click("切换 chat.go"); err != nil {
		t.Fatalf("failed to re-expand header: %v", err)
	}
	tt.Frame()
	if !tt.HasText("newLine1") {
		t.Fatalf("expected diff content visible after re-expand")
	}
}
