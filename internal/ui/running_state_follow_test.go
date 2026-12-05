package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/session"
)

// 本文件回归「运行态属于会话而不是全局」这条语义。
//
// 改造前 IsStreaming 是一个不带身份的 bool：
//   - 用户切走会话后，新会话的消息被误判为流式中，内联编辑/重试/分支全部禁用；
//   - 输入框显示停止按钮而不是发送按钮；
//   - 侧栏无法表达「哪个任务在跑」。
//
// 现在 RunningSessionID 是唯一事实，IsStreaming 是它相对当前会话的派生值。

func newAppWithSessions(t *testing.T) (*ChatApp, *session.Session, *session.Session) {
	t.Helper()
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }

	running, err := store.CreateSession(t.TempDir(), "正在跑的任务")
	if err != nil {
		t.Fatalf("create running session: %v", err)
	}
	other, err := store.CreateSession(t.TempDir(), "另一个任务")
	if err != nil {
		t.Fatalf("create other session: %v", err)
	}
	return app, running, other
}

// 用户在 A 会话里发起轮次，随后切到 B：B 不能被当成流式中。
func TestRunningStateFollowsSessionNotGlobal(t *testing.T) {
	app, running, other := newAppWithSessions(t)

	app.mu.Lock()
	app.activateSessionLocked(running, false)
	app.mu.Unlock()
	markSessionRunning(app, running)

	app.mu.Lock()
	inRunning := app.isStreamingLocked()
	app.mu.Unlock()
	if !inRunning {
		t.Fatal("session running a turn should report streaming")
	}

	// 切到另一个会话：A 的轮次仍在跑，但 B 的界面必须回到可编辑状态。
	app.mu.Lock()
	app.activateSessionLocked(other, false)
	app.mu.Unlock()

	app.mu.Lock()
	inOther := app.isStreamingLocked()
	stillRunning := app.RunningSessionID
	app.mu.Unlock()

	if inOther {
		t.Fatal("switching to another session must not inherit the streaming state")
	}
	if stillRunning != running.ID {
		t.Fatalf("turn ownership must stay with the origin session: got %q want %q", stillRunning, running.ID)
	}

	// 切回 A：运行态应当恢复（它的轮次从未结束）。
	app.mu.Lock()
	app.activateSessionLocked(running, false)
	app.mu.Unlock()
	app.mu.Lock()
	back := app.isStreamingLocked()
	app.mu.Unlock()
	if !back {
		t.Fatal("switching back to the running session should restore streaming state")
	}
}

// 迟到的收尾不能抹掉新一轮的运行态。
func TestStaleTeardownDoesNotClearNewTurn(t *testing.T) {
	app, running, other := newAppWithSessions(t)

	app.mu.Lock()
	app.setRunningTurnLocked(other.ID, func(error) {})
	// 旧轮次（running）的 defer 迟到一步：它不该清掉 other 的归属。
	app.clearRunningTurnLocked(running.ID)
	owner := app.RunningSessionID
	app.mu.Unlock()

	if owner != other.ID {
		t.Fatalf("stale teardown cleared the current turn: owner = %q", owner)
	}
}

// 侧栏要为正在跑的任务显示加载指示，且不与该任务的未读点同时出现。
func TestSidebarShowsSpinnerForRunningSession(t *testing.T) {
	app, running, other := newAppWithSessions(t)

	// 两个任务都在列表里；running 有未读点，但它正在跑，因此应显示 spinner。
	list, err := app.SessionStore.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	for i := range list {
		list[i].Unread = list[i].ID == running.ID
	}

	app.mu.Lock()
	app.activateSessionLocked(other, false)
	app.mu.Unlock()
	markSessionRunning(app, running)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{})
	tt.Frame()
	tt.Frame()

	// spinner 用 Label 暴露给辅助技术，同时是 UI 测试里唯一稳定的定位方式。
	if _, ok := tt.Find("正在跑的任务 正在运行"); !ok {
		t.Fatal("sidebar should mark the running session with a spinner labelled by its title")
	}
}

// TestAdmissionIsPerSession 回归「多会话并行」的准入语义。
//
// 每会话一个 TurnRunner（各自 turnMu），因此 A 会话跑着时在 B 发消息必须
// 立即开跑，而不是排队等 A 结束——这正是并行的用户可见效果。
// 改造前共用一个 TurnLoop，B 的消息会阻塞在 turnMu 上，界面停在 Thinking...。
func TestAdmissionIsPerSession(t *testing.T) {
	app, running, other := newAppWithSessions(t)

	app.mu.Lock()
	app.activateSessionLocked(other, false)
	app.mu.Unlock()
	markSessionRunning(app, running)

	app.mu.Lock()
	displayStreaming := app.isStreamingLocked()
	ownerRunning := app.isSessionRunningLocked(running.ID)
	app.mu.Unlock()

	// B 没有在跑，展示态必须是空闲；A 仍在跑，它自己的运行态不能丢。
	if displayStreaming {
		t.Fatal("B is not running, display state must be idle")
	}
	if !ownerRunning {
		t.Fatal("A must keep its running state")
	}

	// 准入按本会话判定 → B 可以立即开跑（不排队）。
	app.mu.Lock()
	queuedBefore := len(app.queuedForCurrentLocked())
	app.mu.Unlock()
	if queuedBefore != 0 {
		t.Fatalf("no queue expected before submit, got %d", queuedBefore)
	}

	// 两个会话可以同时处于运行态。
	app.mu.Lock()
	app.setRunningTurnLocked(other.ID, func(error) {})
	count := app.runningCountLocked()
	aRunning := app.isSessionRunningLocked(running.ID)
	bRunning := app.isSessionRunningLocked(other.ID)
	app.mu.Unlock()

	if count != 2 || !aRunning || !bRunning {
		t.Fatalf("both sessions should run in parallel: count=%d a=%v b=%v", count, aRunning, bRunning)
	}
}

// 同一会话内再发一条仍然排队（队列语义在多会话下不变）。
func TestQueueStaysPerSession(t *testing.T) {
	app, running, other := newAppWithSessions(t)

	app.mu.Lock()
	app.activateSessionLocked(other, false)
	app.enqueuePromptLocked("", "ref_b1", "queued in B", nil)
	app.mu.Unlock()
	markSessionRunning(app, running)

	// A 在跑不影响 B 的队列：B 空闲，队首可取。
	item, ok := app.takeQueuedForCurrent()
	if !ok || item.Text != "queued in B" {
		t.Fatalf("B is idle, its queue should drain independent of A: %+v ok=%v", item, ok)
	}

	// B 自己跑起来之后，再发才排队。
	app.mu.Lock()
	app.setRunningTurnLocked(other.ID, func(error) {})
	app.enqueuePromptLocked("", "ref_b2", "second in B", nil)
	queued := app.queuedForCurrentLocked()
	app.mu.Unlock()
	if len(queued) != 1 || queued[0].Text != "second in B" {
		t.Fatalf("same session should queue while running: %+v", queued)
	}
}
