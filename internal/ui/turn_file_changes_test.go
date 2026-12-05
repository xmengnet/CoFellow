package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/filecheckpoint"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/ui/components"
)

// TestBuildTurnFileChangesScopesToCurrentTurn 确认文件摘要只取本轮工具调用，
// 且同一路径多次修改按最终结果去重。
func TestBuildTurnFileChangesScopesToCurrentTurn(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("first")},
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{
			ID: "old", Name: "write", Input: []byte(`{"file_path":"old.go","content":"package old"}`),
		}}},
		{Role: types.RoleTool, ToolCallID: "old", Content: types.NewTextContent("File successfully written to old.go (10 bytes)")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("done")},
		{Role: types.RoleUser, Content: types.NewTextContent("second")},
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{
			ID: "new1", Name: "edit", Input: []byte(`{"file_path":"new.go","old_string":"a","new_string":"b"}`),
		}}},
		{Role: types.RoleTool, ToolCallID: "new1", Content: types.NewTextContent("Successfully edited new.go (replaced 1 occurrence(s)):\n--- new.go\n+++ new.go\n@@ -1 +1 @@\n-a\n+b")},
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{
			ID: "new2", Name: "edit", Input: []byte(`{"file_path":"new.go","old_string":"b","new_string":"c"}`),
		}}},
		{Role: types.RoleTool, ToolCallID: "new2", Content: types.NewTextContent("Successfully edited new.go (replaced 1 occurrence(s)):\n--- new.go\n+++ new.go\n@@ -1 +1 @@\n-b\n+c")},
	}

	changes := buildTurnFileChanges(app, history, lastUserMessageIndex(history))
	if len(changes) != 1 || changes[0].Path != "new.go" {
		t.Fatalf("expected only current turn new.go, got %#v", changes)
	}
	if changes[0].Added != 1 || changes[0].Removed != 1 {
		t.Fatalf("expected final +1/-1, got +%d/-%d", changes[0].Added, changes[0].Removed)
	}
	// 撤销按调用 ID 找写前镜像：同一路径的每次成功写入都要保留。
	if got := strings.Join(changes[0].ToolCallIDs, ","); got != "new1,new2" {
		t.Fatalf("tool call ids = %q, want new1,new2", got)
	}

	// 按第一轮的 user 下标重建时只能看到 old.go，不能把第二轮的 new.go 带进来。
	firstChanges := buildTurnFileChanges(app, history, 0)
	if len(firstChanges) != 1 || firstChanges[0].Path != "old.go" {
		t.Fatalf("first turn must stop before next user, got %#v", firstChanges)
	}
}

// TestBuildTurnFileChangesIgnoresFailedWrites 确认失败的工具输出不会被算成文件变更。
func TestBuildTurnFileChangesIgnoresFailedWrites(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("edit")},
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{
			{ID: "bad", Name: "edit", Input: []byte(`{"file_path":"bad.go","old_string":"x","new_string":"y"}`)},
			{ID: "ok", Name: "write", Input: []byte(`{"file_path":"ok.go","content":"package ok"}`)},
		}},
		{Role: types.RoleTool, ToolCallID: "bad", Content: types.NewTextContent("old_string not found in bad.go")},
		{Role: types.RoleTool, ToolCallID: "ok", Content: types.NewTextContent("File successfully written to ok.go (11 bytes)")},
	}
	changes := buildTurnFileChanges(app, history, lastUserMessageIndex(history))
	if len(changes) != 1 || changes[0].Path != "ok.go" {
		t.Fatalf("failed write must be ignored, got %#v", changes)
	}
}

// TestBuildTurnFileChangesKeepsFilesBeforeInterruptNotice 确认中断标记不被当成下一轮，
// 中断前半轮已完成的文件改动仍要展示。
func TestBuildTurnFileChangesKeepsFilesBeforeInterruptNotice(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("edit")},
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{
			ID: "write", Name: "write", Input: []byte(`{"file_path":"a.go","content":"package a"}`),
		}}},
		{Role: types.RoleTool, ToolCallID: "write", Content: types.NewTextContent("File successfully written to a.go (9 bytes)")},
		{Role: types.RoleUser, Content: types.NewTextContent(agentsession.InterruptNotice)},
		{Role: types.RoleUser, Content: types.NewTextContent("next turn")},
	}
	changes := buildTurnFileChanges(app, history, 0)
	if len(changes) != 1 || changes[0].Path != "a.go" {
		t.Fatalf("interrupt must not cut the turn, got %#v", changes)
	}
}

// TestTurnFileSummaryRendersAndExpands 验证图三摘要顶栏与 <= 3 条默认直显。
func TestTurnFileSummaryRendersAndExpands(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = []*ChatMessageItem{
		{Role: types.RoleUser, Text: "改一下", Done: true},
		{
			ID: 2, Role: types.RoleAssistant, Done: true,
			Parts:       []MessagePart{{Kind: PartText, Text: "完成"}},
			FileChanges: []*TurnFileChange{{Path: "internal/ui/chat.go", FileName: "chat.go", Operation: "edited", Added: 3, Removed: 1}},
		},
	}
	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Frame()
	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "1 个文件已更改") {
		t.Fatalf("missing file summary: %q", tt.Texts())
	}
	if !tt.HasText("查看变更") || !tt.HasText("internal/ui/chat.go") {
		t.Fatalf("expected action button and direct file row: %q", tt.Texts())
	}
	if tt.HasText("再显示") {
		t.Fatalf("should not render overflow toggle for <= 3 files: %q", tt.Texts())
	}
}

// TestTurnFileSummaryCollapsesOverflowToTop3AndToggles 验证超过 3 个文件时默认折叠余项，可展开并收起。
func TestTurnFileSummaryCollapsesOverflowToTop3AndToggles(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = []*ChatMessageItem{
		{Role: types.RoleUser, Text: "改五个文件", Done: true},
		{
			ID: 2, Role: types.RoleAssistant, Done: true,
			Parts: []MessagePart{{Kind: PartText, Text: "完成"}},
			FileChanges: []*TurnFileChange{
				{Path: "apps/zcode-go/internal/ui/composer.go", FileName: "composer.go", Operation: "edited", Added: 5, Removed: 1},
				{Path: "apps/zcode-go/internal/ui/usage_view.go", FileName: "usage_view.go", Operation: "edited", Added: 18, Removed: 1},
				{Path: "apps/zcode-go/internal/usage/usage.go", FileName: "usage.go", Operation: "edited", Added: 14, Removed: 5},
				{Path: "apps/zcode-go/internal/ui/chat.go", FileName: "chat.go", Operation: "edited", Added: 2, Removed: 0},
				{Path: "apps/zcode-go/internal/ui/side_pane.go", FileName: "side_pane.go", Operation: "edited", Added: 9, Removed: 3},
			},
		},
	}
	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("5 个文件已更改") || !tt.HasText("再显示 2 个文件") {
		t.Fatalf("expected summary header and overflow toggle: %q", tt.Texts())
	}
	if !tt.HasText("composer.go") || !tt.HasText("usage_view.go") || !tt.HasText("usage.go") {
		t.Fatalf("expected top 3 files visible: %q", tt.Texts())
	}
	if tt.HasText("chat.go") || tt.HasText("side_pane.go") {
		t.Fatalf("files beyond top 3 should be hidden by default: %q", tt.Texts())
	}

	if err := tt.Click("再显示 2 个文件"); err != nil {
		t.Fatalf("expand overflow files: %v", err)
	}
	tt.Frame()
	if !tt.HasText("chat.go") || !tt.HasText("side_pane.go") || !tt.HasText("收起文件") {
		t.Fatalf("expected all files and collapse label after expand: %q", tt.Texts())
	}

	if err := tt.Click("收起文件"); err != nil {
		t.Fatalf("collapse overflow files: %v", err)
	}
	tt.Frame()
	if tt.HasText("chat.go") || !tt.HasText("再显示 2 个文件") {
		t.Fatalf("expected overflow files hidden after collapse: %q", tt.Texts())
	}
}

// TestTurnFileSummaryViewChangesOpensTurnScopedSidePane 验证点击「查看变更」只打开本轮变更文件，不混入其它轮次的 app.Artifacts。
func TestTurnFileSummaryViewChangesOpensTurnScopedSidePane(t *testing.T) {
	withTempHome(t)
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "turn_b.go"), []byte("package demo\nfunc B() {}\n"), 0644); err != nil {
		t.Fatalf("write turn_b.go: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_turn", WorkspacePath: ws}
	app.Artifacts = []*components.ArtifactItem{
		{
			ID:       "old-turn",
			Path:     "old_other_turn.go",
			Title:    "old_other_turn.go",
			Type:     "diff",
			DiffText: "--- a/old_other_turn.go\n+++ b/old_other_turn.go\n@@ -1 +1 @@\n-old\n+new",
		},
	}
	app.Messages = []*ChatMessageItem{
		{Role: types.RoleUser, Text: "修改本轮文件", Done: true},
		{
			ID: 2, Role: types.RoleAssistant, Done: true,
			Parts: []MessagePart{{Kind: PartText, Text: "已完成修改。"}},
			FileChanges: []*TurnFileChange{
				{
					Path:      "turn_a.go",
					FileName:  "turn_a.go",
					Operation: "edited",
					Added:     1,
					Removed:   1,
					Diff:      "--- a/turn_a.go\n+++ b/turn_a.go\n@@ -1 +1 @@\n-oldA\n+newA",
				},
				{
					Path:      "turn_b.go",
					FileName:  "turn_b.go",
					Operation: "created",
					Added:     2,
					Removed:   0,
					Diff:      "File successfully written to turn_b.go",
				},
			},
		},
	}

	tt := ui.NewTester(app.View, 1280, 900)
	tt.Frame()
	tt.Frame()

	if err := tt.Click("查看变更"); err != nil {
		t.Fatalf("click 查看变更: %v", err)
	}
	tt.Frame()
	if !app.SidePaneOpen || app.ActiveSidePaneTabID != "sidepane:turn-changes" {
		t.Fatalf("expected sidepane:turn-changes open, got open=%v active=%q", app.SidePaneOpen, app.ActiveSidePaneTabID)
	}
	if !tt.HasText("本轮变更 (2)") || !tt.HasText("newA") || !tt.HasText("func B() {}") {
		t.Fatalf("turn-scoped diff view missing expected changes: %q", tt.Texts())
	}
	if tt.HasText("old_other_turn.go") {
		t.Fatalf("turn-scoped view leaked session artifact old_other_turn.go: %q", tt.Texts())
	}

	app.OpenChangesTab()
	tt.Frame()
	if app.ActiveSidePaneTabID != "sidepane:changes" || !tt.HasText("审查变更 (1)") || !tt.HasText("old_other_turn.go") {
		t.Fatalf("global OpenChangesTab broken after turn-scoped view: active=%q texts=%q", app.ActiveSidePaneTabID, tt.Texts())
	}
}

// TestTurnFileSummaryUndoRestoresPreImage 验证「撤销」完整链路：
// 有写前快照时摘要出现撤销按钮，确认后文件还原、按钮转为「已撤销」。
func TestTurnFileSummaryUndoRestoresPreImage(t *testing.T) {
	withTempHome(t)
	ws := t.TempDir()
	path := filepath.Join(ws, "undo_me.go")
	if err := os.WriteFile(path, []byte("package v1\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// 模拟工具落盘前捕获写前镜像，随后文件被改写。
	ctx := tools.ContextWithSession(context.Background(), "sess_undo")
	ctx = tools.ContextWithCallID(ctx, "call_undo")
	filecheckpoint.Default().CapturePreImage(ctx, tools.PreImage{
		Path: path, Data: []byte("package v1\n"), Existed: true, Mode: 0o644,
	})
	if err := os.WriteFile(path, []byte("package v2\n"), 0o644); err != nil {
		t.Fatalf("write edited: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_undo", WorkspacePath: ws}
	app.Messages = []*ChatMessageItem{
		{Role: types.RoleUser, Text: "改一下", Done: true},
		{
			ID: 2, Role: types.RoleAssistant, Done: true,
			Parts: []MessagePart{{Kind: PartText, Text: "完成"}},
			FileChanges: []*TurnFileChange{{
				Path: "undo_me.go", FileName: "undo_me.go", Operation: "edited",
				Added: 1, Removed: 1, ToolCallIDs: []string{"call_undo"},
			}},
		},
	}
	app.Messages[1].UndoState = app.computeTurnUndoState(app.Messages[1].FileChanges)
	if app.Messages[1].UndoState != TurnUndoAvailable {
		t.Fatalf("expected undo available, got %v", app.Messages[1].UndoState)
	}

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("撤销") || !tt.HasText("审查") || !tt.HasText("打开") {
		t.Fatalf("expected undo/review/open actions: %q", tt.Texts())
	}

	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("click 撤销: %v", err)
	}
	tt.Frame()
	if !app.undoTurn.Open || !tt.HasText("撤销本轮文件修改？") {
		t.Fatalf("expected confirm dialog, texts=%q", tt.Texts())
	}

	if err := tt.Click("撤销修改"); err != nil {
		t.Fatalf("click 撤销修改: %v", err)
	}
	tt.Frame()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read restored: %v", err)
	}
	if string(data) != "package v1\n" {
		t.Fatalf("content = %q, want pre-image", data)
	}
	if app.Messages[1].UndoState != TurnUndoDone {
		t.Fatalf("expected undo done, got %v", app.Messages[1].UndoState)
	}
	if !tt.HasText("已撤销") {
		t.Fatalf("expected undone hint: %q", tt.Texts())
	}
}
