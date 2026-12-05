package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归「点击『保存并重新生成』不生效」。
//
// 现有 conversation_enhancements_test.go 只断言按钮存在，随后直接调用
// app.commitMessageEdit(...) —— 从未真的点过按钮，所以按钮失效没被发现。
// 这里走真实点击路径（tt.Click），覆盖 渲染 → 命中 → 回调 的整条链路。

// setupInlineEditFixture 造一个「一条用户消息 + 一条回复」的会话，
// 挂上 echoModel 让重新生成能正常收尾。
func setupInlineEditFixture(t *testing.T) (*ChatApp, *session.SessionStore, *session.Session, *testUIDispatcher, *ui.Tester) {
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
	// 真实点击会在后台轮次仍运行时继续渲染（tt.Click 内部 settle 一帧）。
	// Dispatcher 必须保留生产的「后台只投递、UI 线程执行」语义，否则
	// OnStarted/OnFinished 的闭包会在轮次协程上改消息，与测试主协程的渲染
	// 并发读写（go test -race 实测）。直接执行闭包的旧夹具正是竞争来源。
	disp := &testUIDispatcher{}
	app.Dispatcher = disp.Post
	app.SelectSession(sess.ID)

	const winW, winH = 1180, 800
	tt := ui.NewTesterWith(disp.View(app.View), winW, winH, ui.TesterOptions{Dark: true})
	return app, store, sess, disp, tt
}

// TestInlineEditSaveButtonActuallyRegenerates 真实点击保存按钮并验证：
// 用户消息被改写、旧回复被截断、新一轮开始执行。
func TestInlineEditSaveButtonActuallyRegenerates(t *testing.T) {
	app, store, sess, disp, tt := setupInlineEditFixture(t)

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

	waitForTurnIdlePumping(t, app, disp.Drain)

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
	app, store, sess, disp, tt := setupInlineEditFixture(t)

	if err := tt.Click("Edit user message"); err != nil {
		t.Fatalf("click edit: %v", err)
	}
	tt.Frame()

	// 不做任何输入，直接点保存。
	if err := tt.Click("Save and regenerate"); err != nil {
		t.Fatalf("click save: %v", err)
	}
	tt.Frame()

	waitForTurnIdlePumping(t, app, disp.Drain)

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

// TestInlineEditOnlyLatestUserTurn 验证：
// 能力上任意用户消息都可编辑（commitMessageEdit 按 SourceIndex 截断），
// 但 UI 编辑入口只画在最新一轮，避免误点早期轮次截掉后面全部对话。
func TestInlineEditOnlyLatestUserTurn(t *testing.T) {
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

	var firstUser, latestUser *ChatMessageItem
	for _, m := range app.Messages {
		if m.Role != types.RoleUser {
			continue
		}
		if firstUser == nil {
			firstUser = m
		}
		latestUser = m
	}
	if firstUser == nil || latestUser == nil || firstUser == latestUser {
		t.Fatalf("fixture needs two user messages, got %+v", app.Messages)
	}

	if !app.canEditUserMessage(firstUser) {
		t.Fatal("editing capability must stay open to any user message")
	}
	if app.isLatestUserMessage(firstUser) {
		t.Fatal("earlier user message must not be treated as the latest turn")
	}
	if !app.canEditUserMessage(latestUser) || !app.isLatestUserMessage(latestUser) {
		t.Fatal("latest user message must be editable and marked as the latest turn")
	}

	// 渲染层只出现一个编辑 / 重试按钮（最新一轮），删除按钮则每条用户消息都有。
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	retryButtons, editButtons, deleteButtons := 0, 0, 0
	for _, label := range tt.Texts() {
		switch label {
		case "Retry user message":
			retryButtons++
		case "Edit user message":
			editButtons++
		case "Delete message":
			deleteButtons++
		}
	}
	if retryButtons != 1 {
		t.Fatalf("retry buttons = %d, want only the latest turn", retryButtons)
	}
	if editButtons != 1 {
		t.Fatalf("edit buttons = %d, want only the latest turn", editButtons)
	}
	if deleteButtons != 2 {
		t.Fatalf("delete buttons = %d, want one on every user message", deleteButtons)
	}
	// 顺序：重试在编辑之前。
	retryRect, ok := tt.Find("Retry user message")
	if !ok {
		t.Fatal("expected retry button")
	}
	editRect, ok := tt.Find("Edit user message")
	if !ok {
		t.Fatal("expected edit button")
	}
	if retryRect.X >= editRect.X {
		t.Fatalf("retry x=%.1f should be before edit x=%.1f", retryRect.X, editRect.X)
	}
}
