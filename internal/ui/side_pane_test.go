package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/ui/components"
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

	// 5. 关闭最后一个 Tab：面板必须同时收起，不能留一个常驻空面板。
	app.CloseSidePaneTab("file:README.md")
	if len(app.SidePaneTabs) != 0 {
		t.Fatalf("expected 0 tabs, got %d", len(app.SidePaneTabs))
	}
	if app.ActiveSidePaneTabID != "" {
		t.Fatalf("expected empty active tab ID, got %s", app.ActiveSidePaneTabID)
	}
	if app.SidePaneOpen {
		t.Fatal("closing the last tab must collapse the side pane")
	}

	// 6. 再次展开：回到空态启动页而不是恢复已关闭的 Tab。
	app.ToggleSidePane()
	if !app.SidePaneOpen {
		t.Fatal("explicit toggle must reopen the pane")
	}
	if len(app.SidePaneTabs) != 0 || app.ActiveSidePaneTabID != "" {
		t.Fatalf("reopened pane must be empty: tabs=%d active=%q",
			len(app.SidePaneTabs), app.ActiveSidePaneTabID)
	}
}

// TestSidePaneCloseLastTabDoesNotAffectOtherSessions 验证自动收起只作用于
// 「当前所有者的工作副本」：其他会话先前保存的 Tab 快照不受影响。
func TestSidePaneCloseLastTabDoesNotAffectOtherSessions(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	sessA := &session.Session{ID: "sess_pane_close_a", WorkspacePath: "."}
	sessB := &session.Session{ID: "sess_pane_close_b", WorkspacePath: "."}

	app.mu.Lock()
	app.activateSessionLocked(sessA, false)
	app.mu.Unlock()
	app.OpenFileTab("a.go", "package a")

	// B 打开过文件后再全关：A 的快照必须仍在。
	app.mu.Lock()
	app.activateSessionLocked(sessB, false)
	app.mu.Unlock()
	app.OpenFileTab("b.go", "package b")
	app.CloseSidePaneTab("file:b.go")
	if app.SidePaneOpen {
		t.Fatal("closing B's last tab must collapse the pane")
	}

	app.mu.Lock()
	app.activateSessionLocked(sessA, false)
	app.mu.Unlock()
	if !app.SidePaneOpen || app.ActiveSidePaneTabID != "file:a.go" {
		t.Fatalf("session A snapshot lost after B closed its tabs: open=%v active=%q",
			app.SidePaneOpen, app.ActiveSidePaneTabID)
	}
}

func TestSidePaneStateIsPerSession(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	sessA := &session.Session{ID: "sess_pane_a", WorkspacePath: "."}
	sessB := &session.Session{ID: "sess_pane_b", WorkspacePath: "."}

	app.mu.Lock()
	app.activateSessionLocked(sessA, false)
	app.mu.Unlock()
	app.OpenFileTab("a.go", "package a")
	if !app.SidePaneOpen || app.ActiveSidePaneTabID != "file:a.go" {
		t.Fatalf("session A pane state not established: open=%v active=%q", app.SidePaneOpen, app.ActiveSidePaneTabID)
	}

	app.mu.Lock()
	app.activateSessionLocked(sessB, false)
	app.mu.Unlock()
	if app.SidePaneOpen || len(app.SidePaneTabs) != 0 || app.ActiveSidePaneTabID != "" {
		t.Fatalf("session B inherited A's side pane: open=%v tabs=%d active=%q",
			app.SidePaneOpen, len(app.SidePaneTabs), app.ActiveSidePaneTabID)
	}
	app.OpenDiffTab("b.go", "@@ -1 +1 @@\n-old\n+new")

	app.mu.Lock()
	app.activateSessionLocked(sessA, false)
	app.mu.Unlock()
	if !app.SidePaneOpen || app.ActiveSidePaneTabID != "file:a.go" {
		t.Fatalf("session A pane not restored: open=%v active=%q", app.SidePaneOpen, app.ActiveSidePaneTabID)
	}
	for _, tab := range app.SidePaneTabs {
		if tab.ID == "diff:b.go" {
			t.Fatal("session A must not see B's diff tab")
		}
	}

	app.mu.Lock()
	app.activateSessionLocked(sessB, false)
	app.mu.Unlock()
	if app.ActiveSidePaneTabID != "diff:b.go" {
		t.Fatalf("session B pane not restored: active=%q", app.ActiveSidePaneTabID)
	}

	// 新建任务使用独立草稿所有者，不能继承 B 的面板。
	app.NewTask()
	if app.SidePaneOpen || len(app.SidePaneTabs) != 0 {
		t.Fatalf("new task inherited side pane: open=%v tabs=%d", app.SidePaneOpen, len(app.SidePaneTabs))
	}
}

func TestDraftSidePanePromotesToCreatedSession(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	app.OpenFileTab("draft.go", "package draft")
	if app.sidePaneOwnerKey != draftKeyNewTask {
		t.Fatalf("draft pane owner = %q, want %q", app.sidePaneOwnerKey, draftKeyNewTask)
	}

	app.mu.Lock()
	app.promoteDraftSidePaneStateLocked("sess_created")
	app.mu.Unlock()

	if app.sidePaneOwnerKey != "sess_created" {
		t.Fatalf("promoted owner = %q", app.sidePaneOwnerKey)
	}
	if !app.SidePaneOpen || app.ActiveSidePaneTabID != "file:draft.go" {
		t.Fatalf("promotion should keep draft tabs: open=%v active=%q", app.SidePaneOpen, app.ActiveSidePaneTabID)
	}
	if _, ok := app.sidePaneOwners[draftKeyNewTask]; ok {
		t.Fatal("draft snapshot must be removed after promotion")
	}
}

func TestSidePaneDeleteSessionDropsSnapshot(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sessA, err := store.CreateSession(".", "A")
	if err != nil {
		t.Fatalf("create sessA: %v", err)
	}
	sessB, err := store.CreateSession(".", "B")
	if err != nil {
		t.Fatalf("create sessB: %v", err)
	}

	app.SelectSession(sessA.ID)
	app.OpenFileTab("secret.go", "package secret")
	app.SelectSession(sessB.ID)
	app.SelectSession(sessA.ID)

	app.DeleteSession(sessA.ID)

	app.mu.Lock()
	_, leaked := app.sidePaneOwners[sessA.ID]
	ownerKey := app.sidePaneOwnerKey
	open := app.SidePaneOpen
	tabCount := len(app.SidePaneTabs)
	app.mu.Unlock()

	if leaked {
		t.Fatalf("deleted session %q must not be written back into sidePaneOwners", sessA.ID)
	}
	if ownerKey != sessB.ID {
		t.Fatalf("sidePaneOwnerKey = %q, want %q", ownerKey, sessB.ID)
	}
	if open || tabCount != 0 {
		t.Fatalf("next session inherited deleted session pane: open=%v tabs=%d", open, tabCount)
	}
}

func TestBackgroundToolDoesNotPolluteCurrentArtifacts(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }

	sessA := &session.Session{ID: "sess_bg_a", WorkspacePath: "."}
	sessB := &session.Session{ID: "sess_fg_b", WorkspacePath: "."}

	app.mu.Lock()
	app.activateSessionLocked(sessA, false)
	app.setActiveAssistLocked(sessA.ID, &ChatMessageItem{ID: 1, Role: types.RoleAssistant})
	app.activateSessionLocked(sessB, false)
	app.mu.Unlock()

	app.AppendToolStartFor(sessA.ID, "call_a_1", "write", `{"file_path":"a_only.go","content":"package a"}`)
	app.AppendToolEndFor(sessA.ID, "call_a_1", "write", "ok", false)

	app.mu.Lock()
	defer app.mu.Unlock()
	if len(app.Artifacts) != 0 {
		t.Fatalf("background session A tool polluted foreground session B artifacts: %+v", app.Artifacts)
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
		Output:     "$ go test ./...\nPASS\nok  liyp.cc/cofellow  0.42s",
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

func TestDetectCodeLanguage(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"internal/core/machine_test.go", "go"},
		{"web/src/App.tsx", "tsx"},
		{"web/src/main.ts", "typescript"},
		{"script/build.py", "python"},
		{"deploy/Dockerfile", "dockerfile"},
		{"Makefile", "makefile"},
		{"config.yaml", "yaml"},
		{"README.md", "markdown"},
		{"unknown.xyz", "xyz"},
	}
	for _, tc := range cases {
		if got := detectCodeLanguage(tc.path); got != tc.want {
			t.Errorf("detectCodeLanguage(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestSidePaneFileViewWithLanguageHighlight(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenFileTab("internal/core/machine_test.go", "package machine\nfunc TestA() {}")

	tt := ui.NewTester(app.View, 1000, 700)
	tt.Frame()

	// 验证顶栏包含文件路径与识别出的语言标签
	if !tt.HasText("internal/core/machine_test.go") {
		t.Fatalf("expected file path in file view")
	}
	if !tt.HasText("go") {
		t.Fatalf("expected language tag 'go' in file view")
	}
	if !tt.HasText("2 行") {
		t.Fatalf("expected line count '2 行' in file view")
	}
	if !tt.HasText("package machine") {
		t.Fatalf("expected code content in file view")
	}
}

func TestSidePaneNewFileOpenFromEditCard(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	writeTool := &ToolDisplayItem{
		ToolCallID: "tc-write-1",
		ToolName:   "write",
		Input:      `{"file_path":"docs/kernel/runtime-flow-spec.md","content":"# 学习指南\n## 第一步\nfor {}"}`,
		Output:     "File successfully written to docs/kernel/runtime-flow-spec.md (35 bytes)",
		State:      types.ToolStateCompleted,
	}

	// 1. 测试直接调用 openToolFileInSidePane 能打开侧栏并建立 FileTab
	app.openToolFileInSidePane("docs/kernel/runtime-flow-spec.md", writeTool)
	if !app.SidePaneOpen {
		t.Fatalf("expected side pane to be open")
	}
	if !strings.HasSuffix(app.ActiveSidePaneTabID, "docs/kernel/runtime-flow-spec.md") {
		t.Fatalf("expected active tab to end with docs/kernel/runtime-flow-spec.md, got %s", app.ActiveSidePaneTabID)
	}

	// 2. 验证渲染卡片包含「新建」与「在侧栏预览」按钮
	tt := ui.NewTester(func(c *ui.Context) {
		tk := theme.TokensOf(c)
		app.renderEditDiffCard(c, tk, writeTool)
	}, 800, 400)
	tt.Frame()

	if !tt.HasText("新建") {
		t.Fatalf("expected badge '新建' for write tool card")
	}
	if !tt.HasText("runtime-flow-spec.md") {
		t.Fatalf("expected file name in card")
	}
	if !tt.HasText("在侧栏预览") {
		t.Fatalf("expected '在侧栏预览' button in card")
	}
}

func TestArtifactsRebuildAndSyncCreatedFiles(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	history := []types.ModelMessage{
		{
			Role:    types.RoleUser,
			Content: types.ModelMessageContent{Text: "请创建指南文档"},
		},
		{
			Role: types.RoleAssistant,
			ToolCalls: []types.ModelToolCall{
				{
					ID:    "call-w1",
					Name:  "write",
					Input: []byte(`{"file_path":"docs/kernel/runtime-flow-spec.md","content":"# 学习指南\n第1行\n第2行"}`),
				},
			},
		},
		{
			Role:       types.RoleTool,
			ToolCallID: "call-w1",
			Content:    types.ModelMessageContent{Text: "File successfully written to docs/kernel/runtime-flow-spec.md (26 bytes)"},
		},
	}

	// 1. 验证历史重建：rebuildArtifactsLocked 提取新建文件
	app.rebuildArtifactsLocked(history)
	if len(app.Artifacts) != 1 {
		t.Fatalf("expected 1 artifact, got %d", len(app.Artifacts))
	}
	art := app.Artifacts[0]
	if art.Path != "docs/kernel/runtime-flow-spec.md" {
		t.Fatalf("expected artifact path docs/kernel/runtime-flow-spec.md, got %s", art.Path)
	}
	if art.Title != "runtime-flow-spec.md" {
		t.Fatalf("expected artifact title runtime-flow-spec.md, got %s", art.Title)
	}
	if !strings.Contains(art.DiffText, "--- /dev/null") || !strings.Contains(art.DiffText, "+# 学习指南") {
		t.Fatalf("expected synthesized unified diff, got %s", art.DiffText)
	}

	// 2. 验证统计：GetChangesCount 能够正确计入
	if count := app.GetChangesCount(); count != 1 {
		t.Fatalf("expected changes count 1, got %d", count)
	}

	// 3. 验证实时事件 upsertArtifactFromToolLocked
	app.upsertArtifactFromToolLocked("call-w2", "write", `{"file_path":"main.go","content":"package main\nfunc main(){}"}`, "File successfully written to main.go (26 bytes)")
	if len(app.Artifacts) != 2 {
		t.Fatalf("expected 2 artifacts after real-time tool end, got %d", len(app.Artifacts))
	}
	if app.GetChangesCount() != 2 {
		t.Fatalf("expected changes count 2, got %d", app.GetChangesCount())
	}
}
