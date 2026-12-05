package ui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

// stopThenRetryModel 首次调用阻塞到 ctx 取消（复刻「模型等响应时用户点停止」），
// 之后调用立即返回。
type stopThenRetryModel struct {
	calls    atomic.Int32
	blockNow atomic.Bool
}

func (m *stopThenRetryModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	if m.calls.Add(1) == 1 && m.blockNow.Load() {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &loop.ModelStepResponse{Text: "pong"}, nil
}

// 回归：发送 → 立即取消 → 立刻点重试。停止收尾尚未落定时点重试，
// 旧实现静默 return；现在应登记 pendingRetry，并在本轮收尾后自动重放。
func TestRetryAfterImmediateStopAutoReplays(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "发送即取消重试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	_ = store.SaveSession(sess)

	model := &stopThenRetryModel{}
	model.blockNow.Store(true)
	app.Runner = loop.NewTurnLoop(tools.NewRegistry(), model, loop.TurnLoopOptions{MaxSteps: 2})
	disp := &testUIDispatcher{}
	app.Dispatcher = disp.Post
	app.SelectSession(sess.ID)

	app.SubmitPrompt("第一条消息")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && model.calls.Load() == 0 {
		disp.Drain()
		time.Sleep(5 * time.Millisecond)
	}
	if model.calls.Load() == 0 {
		t.Fatal("model was never called")
	}

	// 点停止：cancel 生效，收尾闭包入队但未排空。
	app.StopCurrentTurn()

	// 不排空就点重试（复刻「发送完立即取消、马上点」的手速）。
	app.mu.Lock()
	streamingAtClick := app.isStreamingLocked()
	app.mu.Unlock()
	if !streamingAtClick {
		t.Log("note: seat already idle at click; replay path may differ, still assert final result")
	}
	model.blockNow.Store(false) // 后续调用立即返回
	app.retryLastTurn()

	// 现在驱动到完全空闲：停止收尾 → 自动重放 → 重放轮收尾。
	// waitForTurnIdlePumping 在停止收尾后即返回（此时重放可能刚入队），
	// 因此继续循环驱动，直到历史里出现 pong 或超时。
	deadline = time.Now().Add(3 * time.Second)
	var saved *session.Session
	for time.Now().Before(deadline) {
		disp.Drain()
		waitForTurnIdlePumping(t, app, disp.Drain)
		s, e := store.LoadSession(sess.ID)
		if e == nil {
			saved = s
			for _, m := range s.Messages {
				if m.Role == types.RoleAssistant && m.Content.PlainText() == "pong" {
					return // 重放成功
				}
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if saved != nil {
		t.Fatalf("retry did not replay: no assistant 'pong' in history:\n%s", dumpHistory(saved.Messages))
	}
	t.Fatal("retry did not replay: could not load session")
}

func dumpHistory(msgs []types.ModelMessage) string {
	s := ""
	for i, m := range msgs {
		s += "  [" + itoa(i) + "] " + string(m.Role) + ": " + m.Content.PlainText() + "\n"
	}
	return s
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}
