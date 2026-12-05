package ui

import (
	"context"
	"sync"
	"testing"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归「长时间运行的轮次 + 多会话切换 + 停止」这条组合路径。
//
// 用户实测报障：两个任务都在跑，来回切换后都没回答、加载动画也没了、也停不下来。
// 根因是 StopCurrentTurn 在**持有 app.mu 时**调用 cancel()：
//   - Dispatcher 同步实现（测试/无头）→ 立刻死锁，停止永久卡住；
//   - Dispatcher 异步实现（postMain）→ 不死锁，但回调堆积，表现为
//     「点了停止没反应」，后续切换也会因为锁被长时间占用而失去响应。

// streamingModel 持续流式输出直到 ctx 取消，模拟真实的长回答。
type streamingModel struct {
	mu    sync.Mutex
	calls int
}

func (m *streamingModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.mu.Lock()
	m.calls++
	m.mu.Unlock()

	types.EmitTurnEvent(ctx, types.EventText, types.DeltaPayload{Text: "输出中"})
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			types.EmitTurnEvent(ctx, types.EventText, types.DeltaPayload{Text: "."})
		}
	}
}

func newStreamingApp(t *testing.T) (*ChatApp, *session.Session, *session.Session) {
	t.Helper()
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	model := &streamingModel{}
	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.RunnerFactory = func(sessionID, workspacePath string) agentsession.TurnRunner {
		return loop.NewTurnLoop(tools.NewRegistry(), model, loop.TurnLoopOptions{
			MaxSteps: 3, WorkspacePath: workspacePath, SystemPrompt: "sys",
		})
	}
	a, _ := store.CreateSession(t.TempDir(), "A")
	b, _ := store.CreateSession(t.TempDir(), "B")
	return app, a, b
}

// 两个长轮次并行：来回切换后仍在跑、仍有输出、都能停。
func TestLongTurnsSurviveRepeatedSwitching(t *testing.T) {
	app, a, b := newStreamingApp(t)

	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()
	app.SubmitPrompt("A")

	app.mu.Lock()
	app.activateSessionLocked(b, false)
	app.mu.Unlock()
	app.SubmitPrompt("B")

	if !waitUntil(t, 3*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.isSessionRunningLocked(a.ID) && app.isSessionRunningLocked(b.ID)
	}) {
		t.Fatal("both sessions should start running")
	}

	// 来回切换四次（用户的实际操作）。
	for i := 0; i < 4; i++ {
		app.mu.Lock()
		app.activateSessionLocked(a, false)
		app.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		app.mu.Lock()
		app.activateSessionLocked(b, false)
		app.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}

	app.mu.Lock()
	aRunning := app.isSessionRunningLocked(a.ID)
	bRunning := app.isSessionRunningLocked(b.ID)
	aActive := app.activeAssistFor(a.ID)
	bActive := app.activeAssistFor(b.ID)
	app.mu.Unlock()

	if !aRunning || !bRunning {
		t.Fatalf("sessions stopped running after switching: A=%v B=%v", aRunning, bRunning)
	}
	if aActive == nil || bActive == nil {
		t.Fatal("active assist message lost after switching")
	}
	// 切换期间两个会话都必须在继续接收输出。
	if len(aActive.Text) == 0 || len(bActive.Text) == 0 {
		t.Fatalf("streaming output lost: A=%q B=%q", aActive.Text, bActive.Text)
	}

	// 停止当前显示的会话（B）。
	app.StopCurrentTurn()
	if !waitUntil(t, 5*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.isSessionRunningLocked(b.ID)
	}) {
		t.Fatal("stop did not end the displayed session")
	}

	// 切回 A 并停止。
	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()
	app.StopCurrentTurn()
	if !waitUntil(t, 5*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.isSessionRunningLocked(a.ID)
	}) {
		t.Fatal("stop did not end the other session")
	}
}

// StopCurrentTurn 不能在持锁时调用 cancel：
// Dispatcher 同步实现下这会立刻死锁（用户看到的「停不下来」）。
func TestStopCurrentTurnDoesNotDeadlockWithSyncDispatcher(t *testing.T) {
	app, a, _ := newStreamingApp(t)

	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()
	app.SubmitPrompt("A")

	if !waitUntil(t, 3*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.isSessionRunningLocked(a.ID)
	}) {
		t.Fatal("turn did not start")
	}

	done := make(chan struct{})
	go func() {
		app.StopCurrentTurn()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("StopCurrentTurn deadlocked (cancel called while holding app.mu)")
	}

	if !waitUntil(t, 3*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.isSessionRunningLocked(a.ID)
	}) {
		t.Fatal("turn did not end after stop")
	}
}
