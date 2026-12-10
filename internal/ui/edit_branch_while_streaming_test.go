package ui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

// firstBlockThenReplyModel 第一次调用阻塞到 ctx 取消（复刻「模型等响应时用户点保存」），
// 之后立即返回固定文本。
type firstBlockThenReplyModel struct {
	calls    atomic.Int32
	blockNow atomic.Bool
	reply    string
}

func (m *firstBlockThenReplyModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	if m.calls.Add(1) == 1 && m.blockNow.Load() {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &loop.ModelStepResponse{Text: m.reply}, nil
}

// 驱动轮次起跑：等模型第一次被调用。
func waitModelCalled(t *testing.T, disp *testUIDispatcher, m *firstBlockThenReplyModel) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && m.calls.Load() == 0 {
		disp.Drain()
		time.Sleep(5 * time.Millisecond)
	}
	if m.calls.Load() == 0 {
		t.Fatal("model was never called")
	}
}

// 运行中编辑本轮提问：保存时先停当前轮，收尾落定后按新文本重放。
// 对齐原版 ZCode 的 preemptActiveTurnAndWait：用户不必等这一轮跑完再改提问。
func TestEditWhileStreamingStopsThenReplays(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "运行中编辑")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	_ = store.SaveSession(sess)

	model := &firstBlockThenReplyModel{reply: "第二次回复"}
	model.blockNow.Store(true)
	app.Runner = loop.NewTurnLoop(tools.NewRegistry(), model, loop.TurnLoopOptions{MaxSteps: 2})
	disp := &testUIDispatcher{}
	app.Dispatcher = disp.Post
	app.SelectSession(sess.ID)

	app.SubmitPrompt("原始提问")
	waitModelCalled(t, disp, model)

	// 运行中：本轮用户气泡在 app.Messages 里，但尚未落盘（SourceID 未回填）。
	app.mu.Lock()
	if !app.isStreamingLocked() {
		app.mu.Unlock()
		t.Fatal("expected session streaming")
	}
	var latest *ChatMessageItem
	for i := len(app.Messages) - 1; i >= 0; i-- {
		if app.Messages[i].Role == types.RoleUser {
			latest = app.Messages[i]
			break
		}
	}
	if latest == nil {
		app.mu.Unlock()
		t.Fatal("expected a running user message")
	}
	// 能力上应当可编辑（运行中＋最新提问），且此刻还定位不到落盘历史。
	if !app.canEditUserMessage(latest) {
		app.mu.Unlock()
		t.Fatal("running latest user message should be editable")
	}
	if app.transcriptIndexOf(latest) >= 0 {
		app.mu.Unlock()
		t.Fatal("running user message should not be on disk yet")
	}
	latest.EditText = "改写后的提问"
	app.mu.Unlock()

	// 保存：应先停当前轮并登记待执行编辑，此刻仍未重放。
	model.blockNow.Store(false) // 重放轮立即返回
	app.commitMessageEdit(latest)

	app.mu.Lock()
	_, pending := app.pendingEdit[sess.ID]
	app.mu.Unlock()
	if !pending {
		t.Fatal("commitMessageEdit during streaming should register pendingEdit")
	}

	// 驱动到完全空闲：停止收尾 → 重放 → 重放轮收尾。
	deadline := time.Now().Add(4 * time.Second)
	var saved *session.Session
	for time.Now().Before(deadline) {
		disp.Drain()
		waitForTurnIdlePumping(t, app, disp.Drain)
		s, e := store.LoadSession(sess.ID)
		if e == nil {
			saved = s
			// 重放完成：历史里应出现「改写后的提问」+ 新回复，且旧提问不再存在。
			var hasNewUser, hasReply, hasOld bool
			for _, m := range s.Messages {
				text := strings.TrimSpace(m.Content.PlainText())
				switch {
				case m.Role == types.RoleUser && text == "改写后的提问":
					hasNewUser = true
				case m.Role == types.RoleUser && text == "原始提问":
					hasOld = true
				case m.Role == types.RoleAssistant && text == "第二次回复":
					hasReply = true
				}
			}
			if hasNewUser && hasReply && !hasOld {
				goto done
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if saved != nil {
		t.Fatalf("edit did not replay correctly:\n%s", dumpHistory(saved.Messages))
	}
	t.Fatal("could not load session after edit")

done:
	app.mu.Lock()
	_, stillPending := app.pendingEdit[sess.ID]
	app.mu.Unlock()
	if stillPending {
		t.Fatal("pendingEdit should be cleared after replay")
	}
}

// 运行中分支已完成的历史轮：别的轮还在跑时也能复制历史前缀。
// 对齐原版 ZCode：fork 只复制已完成前缀，运行中的那一轮不在 transcript 里。
func TestBranchHistoricalTurnWhileStreaming(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)

	// 造两轮已完成历史：account 已完成的历史前缀。
	sess, err := store.CreateSession(".", "运行中分支")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{ID: "m0", Role: types.RoleUser, Content: types.NewTextContent("第一问")},
		{ID: "m1", Role: types.RoleAssistant, Content: types.NewTextContent("第一答")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	model := &firstBlockThenReplyModel{reply: "不应到达"}
	model.blockNow.Store(true)
	app.Runner = loop.NewTurnLoop(tools.NewRegistry(), model, loop.TurnLoopOptions{MaxSteps: 2})
	disp := &testUIDispatcher{}
	app.Dispatcher = disp.Post
	app.SelectSession(sess.ID)

	// 起第三轮（仍在跑）。
	app.SubmitPrompt("第二问")
	waitModelCalled(t, disp, model)

	// 找到已完成的「第一答」气泡并分支。
	app.mu.Lock()
	if !app.isStreamingLocked() {
		app.mu.Unlock()
		t.Fatal("expected session streaming")
	}
	var firstAnswer *ChatMessageItem
	for _, item := range app.Messages {
		if item.Role == types.RoleAssistant && strings.TrimSpace(item.Text) == "第一答" {
			firstAnswer = item
			break
		}
	}
	if firstAnswer == nil {
		app.mu.Unlock()
		t.Fatal("expected historical assistant message '第一答'")
	}
	if !app.canBranchFromMessage(firstAnswer) {
		app.mu.Unlock()
		t.Fatal("historical completed turn should be branchable while streaming")
	}
	parentID := sess.ID
	app.mu.Unlock()

	app.BranchFromMessage(firstAnswer)

	// 分支后当前会话应切到新会话，且新会话只含「第一问/第一答」前缀。
	app.mu.Lock()
	if app.CurrentSession == nil || app.CurrentSession.ID == parentID {
		app.mu.Unlock()
		t.Fatal("branching should activate a new session")
	}
	branchID := app.CurrentSession.ID
	app.mu.Unlock()

	branch, err := store.LoadSession(branchID)
	if err != nil {
		t.Fatalf("load branch: %v", err)
	}
	if len(branch.Messages) != 2 {
		t.Fatalf("branch should copy only completed prefix (2 msgs), got %d:\n%s",
			len(branch.Messages), dumpHistory(branch.Messages))
	}
	if strings.TrimSpace(branch.Messages[1].Content.PlainText()) != "第一答" {
		t.Fatalf("branch tail should be first answer, got %q", branch.Messages[1].Content.PlainText())
	}

	// 收尾：停止父会话的第三轮，避免测试结束时后台协程残留。
	app.SelectSession(parentID)
	app.StopCurrentTurn()
	model.blockNow.Store(false)
	waitForTurnIdlePumping(t, app, disp.Drain)
}
