package ui

// queued_turn_stream_test.go：排队消息自动续发时的流式归属回归。
//
// 生产 dispatcher 是 win.Update(fn)：OnFinished 的收尾闭包只投递、不等待，
// 而 service 紧接着同步调用 OnStarted 起跑队首。若收尾闭包无条件清
// activeAssist / RunningSessionID，就会把**新一轮**刚登记的流式目标抹掉，
// 后续 text.delta 全部落空——界面停在「正在思考并执行任务…」，切走再切回
// 才靠 hydrate 从 transcript 补出正文。

import (
	"context"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// gatedStreamRunner 每轮：发 turn.started → 等该轮闸门 → 发正文增量 → 收尾。
// 闸门按用户正文区分，让测试能精确控制「第一轮结束、第二轮仍在跑」的窗口。
type gatedStreamRunner struct {
	mockSteerRunner
	mu      sync.Mutex
	started []string
	gates   map[string]chan struct{}
}

func (r *gatedStreamRunner) ExecuteTurnWithContent(ctx context.Context, content types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	text := content.PlainText()
	r.mu.Lock()
	r.started = append(r.started, text)
	gate := r.gates[text]
	r.mu.Unlock()

	turnID := types.TurnIDFromContext(ctx)
	if turnID == "" {
		turnID = "test-turn"
	}
	types.EmitTurnEventFor(ctx, turnID, types.EventTurnStarted, types.TurnStartedPayload{})
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return history, ctx.Err()
		}
	}
	types.EmitTurnEventFor(ctx, turnID, types.EventText, types.DeltaPayload{Text: "reply:" + text})
	types.EmitTurnEventFor(ctx, turnID, types.EventTurnFinished, types.TurnFinishedPayload{Status: "completed"})
	history = append(history, types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent("reply:" + text)})
	return history, nil
}

func (r *gatedStreamRunner) startedTexts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.started...)
}

func waitStreamRunnerText(t *testing.T, runner *gatedStreamRunner, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, got := range runner.startedTexts() {
			if got == want {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("runner did not start %q; started=%v", want, runner.startedTexts())
}

// 排队消息自动续发后，上一轮的收尾闭包不能清掉新一轮的流式目标。
func TestQueuedTurnAutoStartKeepsStreamingTarget(t *testing.T) {
	withTempHome(t)
	runner := &gatedStreamRunner{gates: map[string]chan struct{}{
		"first":  make(chan struct{}),
		"second": make(chan struct{}),
	}}
	disp := &testUIDispatcher{}
	app := NewChatApp(runner, nil, nil, disp.Post)
	app.Draft = false
	sess := &session.Session{ID: "sess_queued_stream"}
	app.CurrentSession = sess

	app.SubmitPrompt("first")
	app.mu.Lock()
	firstAssist := app.activeAssist[sess.ID]
	app.mu.Unlock()
	app.SubmitPrompt("second")

	// 放行第一轮：service 收尾后自动续发队首（第二轮）。
	close(runner.gates["first"])
	waitStreamRunnerText(t, runner, "second")

	// UI 线程处理上一轮的收尾闭包（生产里 win.Update 的异步投递）。
	disp.Drain()

	app.mu.Lock()
	active := app.activeAssist[sess.ID]
	running := app.RunningSessionID
	status := app.StatusMessage
	app.mu.Unlock()
	if active == nil {
		t.Fatal("queued turn lost its active assistant message after previous turn finished")
	}
	if active == firstAssist {
		t.Fatal("queued turn must get its own assistant message, not reuse the previous one")
	}
	if active.Done {
		t.Fatal("queued turn placeholder must stay open while it is running")
	}
	if running != sess.ID {
		t.Fatalf("RunningSessionID = %q, want %q", running, sess.ID)
	}
	if status != "Thinking..." {
		t.Fatalf("status = %q, want Thinking... while queued turn is running", status)
	}
	// 上一轮的增量必须写回它自己的消息，不能落进新一轮。
	if firstAssist == nil || firstAssist.Text != "reply:first" {
		t.Fatalf("previous turn delta misrouted: %+v", firstAssist)
	}

	// 第二轮的正文增量必须落到这条消息上。
	ev := turnEventWith(t, types.EventText, types.DeltaPayload{Text: "hello"})
	ev.SessionID = sess.ID
	app.applyTurnEvent(ev)
	disp.Drain()

	app.mu.Lock()
	got := active.Text
	app.mu.Unlock()
	if got != "hello" {
		t.Fatalf("streaming delta dropped after queued auto-start: %q", got)
	}

	close(runner.gates["second"])
	waitForTurnIdlePumping(t, app, disp.Drain)
}
