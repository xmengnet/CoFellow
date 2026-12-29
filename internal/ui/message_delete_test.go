package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// TestDeleteFirstMessageDeletesSession 删除会话第一条消息时，整个会话一起删除：
// 只截断会留下一个空壳会话（侧栏仍占一行、点进去什么都没有）。
func TestDeleteFirstMessageDeletesSession(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)

	sess, err := store.CreateSession(".", "删除首条消息测试")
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
	if app.CurrentSession != nil {
		t.Fatalf("current session should be cleared after deleting its first message")
	}
	if _, err := store.LoadSession(sess.ID); err == nil {
		t.Fatal("session should be deleted from store after deleting its first message")
	}
}

// TestDeleteFirstRealTurnWithSyntheticPrefixDeletesSession 会话开头先有 synthetic
// 公告（唤醒轮通知/动态上下文）时，删掉第一条真实用户消息同样应删除整个会话：
// 只按位置判断会留下一个点进去什么都没有的空壳会话。
func TestDeleteFirstRealTurnWithSyntheticPrefixDeletesSession(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)

	sess, err := store.CreateSession(".", "synthetic 前缀删除测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("后台唤醒通知"), Synthetic: true},
		{Role: types.RoleUser, Content: types.NewTextContent("真实第一问")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("回答")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	// synthetic 公告不渲染成用户气泡，UI 列表里第一条就是真实用户消息。
	if len(app.Messages) == 0 || app.Messages[0].Role != types.RoleUser {
		t.Fatalf("fixture first UI message = %+v, want the real user message", app.Messages)
	}
	firstReal := app.Messages[0]

	app.deleteMessageFrom(firstReal)

	if app.CurrentSession != nil {
		t.Fatalf("current session should be cleared after deleting its first real turn")
	}
	if _, err := store.LoadSession(sess.ID); err == nil {
		t.Fatal("session should be deleted when no real user turn remains")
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
// 这里删的是会话第一条消息，确认框应换成「删除任务」的措辞，确认后整会话删除。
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
	if !app.deleteMessageWholeSession {
		t.Fatal("deleting the first message should be treated as deleting the session")
	}
	if !tt.HasText("删除任务？") {
		t.Fatal("expected the session-delete wording for the first message")
	}
	if len(app.Messages) != 2 {
		t.Fatalf("messages changed before confirmation: %d", len(app.Messages))
	}

	if err := tt.Click("永久删除"); err != nil {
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
	if _, err := store.LoadSession(sess.ID); err == nil {
		t.Fatal("session should be deleted after confirming deletion of its first message")
	}
}

// TestDeleteFirstMessageOfAuxiliarySessionTruncatesInsteadOfDeleting 附属会话
// （辅助对话/子智能体）由父会话持有：删掉首条消息只能截断，不能整会话删除，
// 否则会留下悬空的右侧页签，点进去是空壳或直接报错。
func TestDeleteFirstMessageOfAuxiliarySessionTruncatesInsteadOfDeleting(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)

	sess, err := store.CreateSession(".", "附属会话删除测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.TaskType = session.SubagentTaskType
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("附属第一问")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("附属第一答")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)
	if app.CurrentSession == nil || app.CurrentSession.ID != sess.ID {
		t.Fatalf("SelectSession did not open the auxiliary session")
	}
	if app.canDeleteWholeSessionLocked() {
		t.Fatal("auxiliary session must not be deletable as a whole")
	}

	first := app.Messages[0]
	if first.Role != types.RoleUser {
		t.Fatalf("fixture first message = %v, want user", first.Role)
	}
	// 确认框措辞也要跟着退回「删除消息」，不能提示「删除任务」。
	app.requestDeleteMessage(first)
	if app.deleteMessageWholeSession {
		t.Fatal("deleting the first message of an auxiliary session must not escalate to whole-session delete")
	}
	app.DeleteMessageConfirmOpen = false
	app.deleteMessageTarget = nil

	app.deleteMessageFrom(first)

	if app.CurrentSession == nil || app.CurrentSession.ID != sess.ID {
		t.Fatal("auxiliary session must survive deleting its first message")
	}
	if len(app.Messages) != 0 {
		t.Fatalf("UI messages after delete = %d, want 0", len(app.Messages))
	}
	saved, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("auxiliary session should still exist in store: %v", err)
	}
	if len(saved.Messages) != 0 {
		t.Fatalf("persisted messages after delete = %d, want 0", len(saved.Messages))
	}
}
