package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
)

// TestDeleteMessageTruncatesUIAndStore 删除早期用户消息时：
// UI 列表、内存会话与磁盘存储都从该条起截断，后续消息一个不留。
func TestDeleteMessageTruncatesUIAndStore(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)

	sess, err := store.CreateSession(".", "删除消息测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("第一轮问题")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("第一轮回答")},
		{Role: types.RoleUser, Content: types.NewTextContent("第二轮问题")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("第二轮回答")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	firstUser := app.Messages[0]
	if firstUser.Role != types.RoleUser {
		t.Fatalf("fixture first message = %v, want user", firstUser.Role)
	}
	if !app.canDeleteMessageFrom(firstUser) {
		t.Fatal("first user message should be deletable")
	}

	app.deleteMessageFrom(firstUser)

	if len(app.Messages) != 0 {
		t.Fatalf("UI messages after delete = %d, want 0", len(app.Messages))
	}
	saved, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(saved.Messages) != 0 {
		t.Fatalf("persisted messages after delete = %d, want 0", len(saved.Messages))
	}
}

// TestDeleteLatestUserMessageKeepsEarlierTurns 删除最新一轮的用户消息时，
// 只截掉该轮及之后，前面的历史保留。
func TestDeleteLatestUserMessageKeepsEarlierTurns(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)

	sess, err := store.CreateSession(".", "删除最新消息测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("第一轮问题")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("第一轮回答")},
		{Role: types.RoleUser, Content: types.NewTextContent("第二轮问题")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("第二轮回答")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	var latestUser *ChatMessageItem
	for _, m := range app.Messages {
		if m.Role == types.RoleUser {
			latestUser = m
		}
	}
	if latestUser == nil {
		t.Fatal("fixture has no user message")
	}

	app.deleteMessageFrom(latestUser)

	if len(app.Messages) != 2 {
		t.Fatalf("UI messages after delete = %d, want first turn only", len(app.Messages))
	}
	saved, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(saved.Messages) != 2 {
		t.Fatalf("persisted messages after delete = %d, want first turn only", len(saved.Messages))
	}
	if saved.Messages[0].Content.Text != "第一轮问题" {
		t.Fatalf("kept history changed: %+v", saved.Messages)
	}
}

// TestDeleteMessageConfirmFlow 点删除按钮先弹确认框，确认后才真正截断。
func TestDeleteMessageConfirmFlow(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)

	sess, err := store.CreateSession(".", "删除确认测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("要删的问题")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("要删的回答")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	tt := ui.NewTesterWith(app.View, 900, 700, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("Delete message") {
		t.Fatal("expected a delete button on the user message")
	}
	if err := tt.Click("Delete message"); err != nil {
		t.Fatalf("click delete: %v", err)
	}
	tt.Frame()
	if !app.DeleteMessageConfirmOpen {
		t.Fatal("expected delete confirmation modal")
	}
	if len(app.Messages) != 2 {
		t.Fatalf("messages changed before confirmation: %d", len(app.Messages))
	}

	if err := tt.Click("删除"); err != nil {
		t.Fatalf("confirm delete: %v", err)
	}
	tt.Frame()
	app.mu.Lock()
	remaining := len(app.Messages)
	app.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("messages after confirmed delete = %d, want 0", remaining)
	}
	if app.DeleteMessageConfirmOpen {
		t.Fatal("delete confirmation modal should close after confirm")
	}
}
