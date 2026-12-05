package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 回归：点击错误卡上的「重试」会闪退。
//
// 根因不是重试本身，而是重试动作在 View 里同步执行：帧首 List 已按
// len(app.Messages)=3 建好，渲染到最后一条错误卡时按钮点击回调把 Messages
// 截断到 2 条，mygo 随后仍按旧下标回调 ListState.Key（focusedRow），
// app.Messages[2] 越界，整个进程 panic。
//
// 旧用例都是直接调用 app.retryLastTurn()，绕过了「渲染中点击」这条真实路径，
// 所以没暴露。这里必须走 tt.Click。
func TestRetryClickDuringRenderDoesNotPanic(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "重试闪退")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	// 历史里保留 system，让 retry 的 TruncateAt 有真实下标。
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("sys")},
		{Role: types.RoleUser, Content: types.NewTextContent("你好")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("……")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	// 重试要真的重跑一轮，才能覆盖 Submit → OnStarted 同步追加消息的路径。
	app.Runner = loop.NewTurnLoop(tools.NewRegistry(), &echoModel{}, loop.TurnLoopOptions{MaxSteps: 2})
	// 点击后后台轮次仍在跑：Dispatcher 保持生产语义（只投递、UI 线程执行），
	// 否则收尾闭包会在轮次协程上改 Messages，与测试主协程的渲染竞争。
	disp := &testUIDispatcher{}
	app.Dispatcher = disp.Post
	app.SelectSession(sess.ID)

	// 用户反馈现场：一条提问后面跟了两条失败的助手消息，最后一条带「重试」。
	// 3 行 List + 点击截断到 2 条，正是崩溃报告里的 [2] with length 2。
	app.mu.Lock()
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "你好", Done: true, SourceIndex: 1},
		{ID: 2, Role: types.RoleAssistant, Done: true, SourceIndex: -1, Failed: true},
		{ID: 3, Role: types.RoleAssistant, Done: true, SourceIndex: -1,
			Failed: true, ErrorTitle: "请求过于频繁", ErrorDetail: "rate limited", ErrorRetryable: true},
	}
	app.nextMsgID = 3
	app.mu.Unlock()

	tt := ui.NewTesterWith(disp.View(app.View), 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click 重试: %v", err)
	}
	waitForTurnIdlePumping(t, app, disp.Drain)
	tt.Frame()

	// 重试语义也要保持：截断旧的失败轮次，按原提问重新跑出用户消息与回复。
	app.mu.Lock()
	msgs := append([]*ChatMessageItem(nil), app.Messages...)
	app.mu.Unlock()
	if len(msgs) != 2 || msgs[0].Role != types.RoleUser || msgs[0].Text != "你好" {
		t.Fatalf("retry should replay the question, got %+v", msgs)
	}
	if msgs[1].Role != types.RoleAssistant || msgs[1].Text != "pong" {
		t.Fatalf("retry should append a fresh assistant reply, got %+v", msgs[1])
	}
}

// TestUserRetryButtonRegenerates 点击用户消息栏的「重试」：
// 重新发送本轮提问并生成新回复；点击发生在渲染帧内也不能 panic。
func TestUserRetryButtonRegenerates(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "用户消息重试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("你好")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("旧的回复")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	app.Runner = loop.NewTurnLoop(tools.NewRegistry(), &echoModel{}, loop.TurnLoopOptions{MaxSteps: 2})
	disp := &testUIDispatcher{}
	app.Dispatcher = disp.Post
	app.SelectSession(sess.ID)

	tt := ui.NewTesterWith(disp.View(app.View), 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Retry user message") {
		t.Fatal("expected retry button on the latest user message")
	}
	if err := tt.Click("Retry user message"); err != nil {
		t.Fatalf("click retry: %v", err)
	}
	waitForTurnIdlePumping(t, app, disp.Drain)
	tt.Frame()

	app.mu.Lock()
	msgs := append([]*ChatMessageItem(nil), app.Messages...)
	app.mu.Unlock()
	if len(msgs) != 2 || msgs[0].Role != types.RoleUser || msgs[0].Text != "你好" {
		t.Fatalf("retry should keep the question, got %+v", msgs)
	}
	if msgs[1].Role != types.RoleAssistant || msgs[1].Text != "pong" {
		t.Fatalf("retry should append a fresh reply, got %+v", msgs)
	}
}
