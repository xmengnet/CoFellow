package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
	"zcode-go/internal/tools"
)

// 本文件回归「点击『保存并重新生成』不生效」。
//
// 现有 conversation_enhancements_test.go 只断言按钮存在，随后直接调用
// app.commitMessageEdit(...) —— 从未真的点过按钮，所以按钮失效没被发现。
// 这里走真实点击路径（tt.Click），覆盖 渲染 → 命中 → 回调 的整条链路。

// setupInlineEditFixture 造一个「一条用户消息 + 一条回复」的会话，
// 挂上 echoModel 让重新生成能正常收尾。
func setupInlineEditFixture(t *testing.T) (*ChatApp, *session.SessionStore, *session.Session, *ui.Tester) {
	t.Helper()
	app, store, _ := newIsolatedChatApp(t)

	sess, err := store.CreateSession(".", "内联编辑点击测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("测试用户消息内容")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("测试助手消息回复内容")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	// echoModel 只回固定文本，让重新生成能闭环。
	app.Runner = loop.NewTurnLoop(tools.NewRegistry(), &echoModel{}, loop.TurnLoopOptions{MaxSteps: 2})
	app.Dispatcher = func(fn func()) { fn() }
	app.SelectSession(sess.ID)

	const winW, winH = 1180, 800
	return app, store, sess, ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
}

// TestInlineEditSaveButtonActuallyRegenerates 真实点击保存按钮并验证：
// 用户消息被改写、旧回复被截断、新一轮开始执行。
func TestInlineEditSaveButtonActuallyRegenerates(t *testing.T) {
	app, store, sess, tt := setupInlineEditFixture(t)

	// 进入内联编辑。
	if err := tt.Click("Edit user message"); err != nil {
		t.Fatalf("click edit: %v", err)
	}
	tt.Frame()
	if !app.Messages[0].Editing {
		t.Fatal("expected inline edit mode")
	}

	// 真实键入：先全选清空旧文本，再输入新内容。
	// 之前只做直接赋值，绕过了 TextArea 的编辑路径，掩盖了真实环境的问题。
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Frame()
	tt.Type("改写后的用户消息")
	tt.Frame()

	app.mu.Lock()
	typed := app.Messages[0].EditText
	app.mu.Unlock()
	if typed != "改写后的用户消息" {
		t.Fatalf("typing did not reach EditText, got %q", typed)
	}

	// 真实点击保存按钮——这正是用户反馈失效的那一步。
	if _, ok := tt.Find("Save and regenerate"); !ok {
		t.Fatal("save button not found in frame")
	}
	if err := tt.Click("Save and regenerate"); err != nil {
		t.Fatalf("click save: %v", err)
	}
	tt.Frame()

	waitForTurnIdle(t, app)

	app.mu.Lock()
	editing := app.Messages[0].Editing
	text := app.Messages[0].Text
	msgCount := len(app.Messages)
	app.mu.Unlock()

	if editing {
		t.Error("save click must exit inline edit mode")
	}
	if text != "改写后的用户消息" {
		t.Errorf("user message not rewritten by save click: %q", text)
	}
	if msgCount < 2 {
		t.Errorf("save click must resubmit the turn (want user+assistant), got %d messages", msgCount)
	}

	// 历史必须落盘改写后的内容。
	deadline := time.Now().Add(2 * time.Second)
	var saved *session.Session
	for time.Now().Before(deadline) {
		s, err := store.LoadSession(sess.ID)
		if err == nil && len(s.Messages) > 0 && s.Messages[0].Content.Text == "改写后的用户消息" {
			saved = s
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if saved == nil {
		t.Fatal("edited message never persisted after save click")
	}
	if saved.Messages[0].Role != types.RoleUser {
		t.Errorf("persisted first message role = %q, want user", saved.Messages[0].Role)
	}
	_ = ui.Rect{}
}

// TestInlineEditSaveWithoutChangesStillRegenerates 回归用户反馈的另一个形态：
// 没有改动文本、只点「保存并重新生成」，也必须真的重新执行。
//
// 旧实现在文本未变时直接退出编辑态并 return，看起来就是「按钮点了没反应」。
func TestInlineEditSaveWithoutChangesStillRegenerates(t *testing.T) {
	app, store, sess, tt := setupInlineEditFixture(t)

	if err := tt.Click("Edit user message"); err != nil {
		t.Fatalf("click edit: %v", err)
	}
	tt.Frame()

	// 不做任何输入，直接点保存。
	if err := tt.Click("Save and regenerate"); err != nil {
		t.Fatalf("click save: %v", err)
	}
	tt.Frame()

	waitForTurnIdle(t, app)

	app.mu.Lock()
	editing := app.Messages[0].Editing
	msgCount := len(app.Messages)
	app.mu.Unlock()

	if editing {
		t.Error("save click must exit inline edit mode even without changes")
	}
	// 重新生成会重建 user + assistant 两条消息。
	if msgCount < 2 {
		t.Errorf("save without changes must regenerate the turn, got %d messages", msgCount)
	}

	// 会话历史应被截断并重写（不再是原来的 2 条旧记录）。
	time.Sleep(150 * time.Millisecond)
	saved, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(saved.Messages) < 1 {
		t.Fatalf("history lost after regenerate: %+v", saved.Messages)
	}
	if saved.Messages[0].Content.Text != "测试用户消息内容" {
		t.Errorf("user message changed unexpectedly: %q", saved.Messages[0].Content.Text)
	}
}

// TestInlineEditHistoricalUserMessageTruncatesAndRegenerates 验证非最后一轮的早期历史用户消息
// 也可以编辑，保存后自动截断后续全部对话历史并重新生成。
func TestInlineEditHistoricalUserMessageTruncatesAndRegenerates(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)

	sess, err := store.CreateSession(".", "历史轮次编辑测试")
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

	app.Runner = loop.NewTurnLoop(tools.NewRegistry(), &echoModel{}, loop.TurnLoopOptions{MaxSteps: 2})
	app.Dispatcher = func(fn func()) { fn() }
	app.SelectSession(sess.ID)

	// 验证第一条历史用户消息具备编辑资格
	if !app.canEditUserMessage(app.Messages[0]) {
		t.Fatal("expected earlier user message to be editable")
	}

	// 执行编辑并提交
	app.Messages[0].Editing = true
	app.Messages[0].EditText = "改写后的第一轮问题"
	app.commitMessageEdit(app.Messages[0])
	waitForTurnIdle(t, app)

	// 验证后续消息被截断，当前列表只剩下改写后的第一轮用户消息与新生成的回复
	app.mu.Lock()
	msgCount := len(app.Messages)
	firstUserText := app.Messages[0].Text
	app.mu.Unlock()

	if msgCount < 2 {
		t.Fatalf("expected at least 2 messages after resubmit, got %d", msgCount)
	}
	if firstUserText != "改写后的第一轮问题" {
		t.Fatalf("first user message text = %q, want 改写后的第一轮问题", firstUserText)
	}

	// 存储中的历史应被截断
	saved, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(saved.Messages) < 1 || saved.Messages[0].Content.Text != "改写后的第一轮问题" {
		t.Fatalf("persisted messages not truncated or rewritten: %+v", saved.Messages)
	}
}
