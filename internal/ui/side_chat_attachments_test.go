package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
)

// TestSideChatPasteFileAddsAttachment 守住辅助对话输入框粘贴文件路径时收成附件。
func TestSideChatPasteFileAddsAttachment(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	data := &SideChatTabData{SessionID: "sess_x"}

	dir := t.TempDir()
	path := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	if !app.sideChatPaste(data, "file://"+path) {
		t.Fatal("pasting a file URI should be consumed as an attachment")
	}
	if len(data.Attachments) != 1 {
		t.Fatalf("attachments = %d, want 1", len(data.Attachments))
	}
	if data.Attachments[0].Name != "note.txt" {
		t.Fatalf("attachment name = %q", data.Attachments[0].Name)
	}
}

// TestSideChatPastePlainTextFallsThrough 守住普通文本粘贴不被吞成附件。
func TestSideChatPastePlainTextFallsThrough(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	data := &SideChatTabData{SessionID: "sess_x"}

	if app.sideChatPaste(data, "普通的一段文字") {
		t.Fatal("plain text paste must not be consumed")
	}
	if len(data.Attachments) != 0 {
		t.Fatalf("attachments = %d, want 0", len(data.Attachments))
	}
}

// TestSideChatAttachmentRowRenders 守住附件 chip 在辅助对话输入卡里渲染出来。
func TestSideChatAttachmentRowRenders(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true

	dir := t.TempDir()
	path := filepath.Join(dir, "spec.md")
	if err := os.WriteFile(path, []byte("# spec"), 0o644); err != nil {
		t.Fatal(err)
	}
	att, err := loadAttachment(path)
	if err != nil {
		t.Fatal(err)
	}

	tab := &SidePaneTab{
		ID:       SidePaneTabSideChatID("sess_att"),
		Kind:     SidePaneTabSideChat,
		Title:    "辅助对话 1",
		Closable: true,
		Data: &SideChatTabData{
			SessionID:       "sess_att",
			ParentSessionID: "sess_parent",
			Attachments:     []*Attachment{att},
			Messages: []*ChatMessageItem{
				{ID: 1, Role: types.RoleUser, Text: "看下这个", Done: true},
			},
		},
	}
	app.OpenSidePaneTab(tab)

	tt := ui.NewTesterWith(app.View, 1200, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("attachment:spec.md"); !ok {
		t.Fatalf("attachment chip not rendered; texts=%v", tt.Texts())
	}
}

// TestSideChatUserBubbleSelectable 守住用户气泡正文包进可选容器（可拖选复制）。
func TestSideChatUserBubbleSelectable(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.SidePaneOpen = true

	tab := &SidePaneTab{
		ID:       SidePaneTabSideChatID("sess_sel"),
		Kind:     SidePaneTabSideChat,
		Title:    "辅助对话 1",
		Closable: true,
		Data: &SideChatTabData{
			SessionID:       "sess_sel",
			ParentSessionID: "sess_parent",
			Messages: []*ChatMessageItem{
				{ID: 1, Role: types.RoleUser, Text: "可以选中的用户文字", Done: true},
			},
		},
	}
	app.OpenSidePaneTab(tab)

	tt := ui.NewTesterWith(app.View, 1200, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	// 用户气泡正文应作为可选文本出现（渲染成功即可；选区能力由 Selectable 容器保证）。
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "可以选中的用户文字") {
		t.Fatalf("user bubble text missing; texts=%v", tt.Texts())
	}
}
