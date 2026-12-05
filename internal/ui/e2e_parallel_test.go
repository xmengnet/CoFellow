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

// barrierModel 让 N 个并发调用互相等待，直到全部到达才返回。
//
// 这是判定「UI 层多会话真并行」的唯一可靠方式：如果两个会话共用一把锁
// （或共用 runner），第一个会等到超时，第二个永远到不了 barrier。
type barrierModel struct {
	mu      sync.Mutex
	arrived int
	total   int
	release chan struct{}
}

func newBarrierModel(total int) *barrierModel {
	return &barrierModel{total: total, release: make(chan struct{})}
}

func (m *barrierModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.mu.Lock()
	m.arrived++
	if m.arrived == m.total {
		close(m.release)
	}
	m.mu.Unlock()
	select {
	case <-m.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(3 * time.Second):
		return nil, context.DeadlineExceeded
	}
	return &loop.ModelStepResponse{Text: "done"}, nil
}

// 两个会话同时提交，必须都能进入模型调用（而不是一个等另一个跑完）。
func TestTwoSessionsRunConcurrently(t *testing.T) {
	withTempHome(t)

	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	model := newBarrierModel(2)

	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	// 每会话一个 runner：这是并行的前提。
	app.RunnerFactory = func(sessionID, workspacePath string) agentsession.TurnRunner {
		return loop.NewTurnLoop(tools.NewRegistry(), model, loop.TurnLoopOptions{
			MaxSteps:      1,
			WorkspacePath: workspacePath,
			SystemPrompt:  "sys",
		})
	}

	sessA, _ := store.CreateSession(t.TempDir(), "会话 A")
	sessB, _ := store.CreateSession(t.TempDir(), "会话 B")

	// 会话 A 提交
	app.mu.Lock()
	app.activateSessionLocked(sessA, false)
	app.mu.Unlock()
	app.SubmitPrompt("A 的问题")

	// 会话 B 提交（A 还在跑）
	app.mu.Lock()
	app.activateSessionLocked(sessB, false)
	app.mu.Unlock()
	app.SubmitPrompt("B 的问题")

	// barrier 需要两个调用同时到达。若串行，先到者 3 秒后超时。
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		bothDone := !app.isSessionRunningLocked(sessA.ID) && !app.isSessionRunningLocked(sessB.ID)
		app.mu.Unlock()
		if bothDone {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	app.mu.Lock()
	aRunning := app.isSessionRunningLocked(sessA.ID)
	bRunning := app.isSessionRunningLocked(sessB.ID)
	app.mu.Unlock()
	if aRunning || bRunning {
		t.Fatalf("turns did not finish: a=%v b=%v (runners likely serialized)", aRunning, bRunning)
	}

	// 两个会话都必须收到自己的回复。
	loadedA, err := store.LoadSession(sessA.ID)
	if err != nil {
		t.Fatalf("load A: %v", err)
	}
	loadedB, err := store.LoadSession(sessB.ID)
	if err != nil {
		t.Fatalf("load B: %v", err)
	}
	if !hasAssistantText(loadedA.Messages, "done") {
		t.Fatalf("session A missing assistant reply: %+v", loadedA.Messages)
	}
	if !hasAssistantText(loadedB.Messages, "done") {
		t.Fatalf("session B missing assistant reply: %+v", loadedB.Messages)
	}
}

func hasAssistantText(msgs []types.ModelMessage, want string) bool {
	for _, m := range msgs {
		if m.Role == types.RoleAssistant && m.Content.Text == want {
			return true
		}
	}
	return false
}
