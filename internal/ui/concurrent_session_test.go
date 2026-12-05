package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

// gatedModel 阻塞到 release 关闭，用来观察「执行中」的行为。
type gatedModel struct {
	release chan struct{}
	once    sync.Once
}

func newGatedModel() *gatedModel { return &gatedModel{release: make(chan struct{})} }

func (m *gatedModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	// 真实模型先流式产出正文（走 sink 到 UI），然后才卡在等待上。
	types.EmitTurnEvent(ctx, types.EventText, types.DeltaPayload{Text: "部分输出"})
	select {
	case <-m.release:
		return &loop.ModelStepResponse{Text: "done"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(5 * time.Second):
		return nil, context.DeadlineExceeded
	}
}

func (m *gatedModel) finish() { m.once.Do(func() { close(m.release) }) }

// finishAndWait 放行模型后等待两个会话的轮次真正结束。
//
// 用例在断言完成时就返回（依赖 testing 的 TempDir 清理），但执行协程还持有该轮
// 历史、随后才异步落盘。落盘晚于清理时 TempDir 报 "directory not empty"，
// 表现为与本用例语义无关的偶发失败。这里显式等运行态归零再交回控制权。
func finishAndWait(t *testing.T, app *ChatApp, model *gatedModel, sessions ...*session.Session) {
	t.Helper()
	model.finish()
	for _, sess := range sessions {
		if sess == nil {
			continue
		}
		waitUntil(t, 3*time.Second, func() bool {
			app.mu.Lock()
			defer app.mu.Unlock()
			return !app.isSessionRunningLocked(sess.ID)
		})
	}
	WaitBackgroundWrites()
}

func newReproApp(t *testing.T, model loop.ModelClient) (*ChatApp, *session.SessionStore, *session.Session, *session.Session) {
	t.Helper()
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.RunnerFactory = func(sessionID, workspacePath string) agentsession.TurnRunner {
		return loop.NewTurnLoop(tools.NewRegistry(), model, loop.TurnLoopOptions{
			MaxSteps: 5, WorkspacePath: workspacePath, SystemPrompt: "sys",
		})
	}
	a, _ := store.CreateSession(t.TempDir(), "A")
	b, _ := store.CreateSession(t.TempDir(), "B")
	return app, store, a, b
}

// 切走再切回，正在跑的会话内容必须仍在列表里（回归：hydrate 重建 Messages 后活跃消息变孤儿）。
func TestConcurrentSwitchAwayAndBackKeepsRunningMessage(t *testing.T) {
	model := newGatedModel()
	app, _, a, b := newReproApp(t, model)

	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()
	app.SubmitPrompt("问题 A")

	// 等流式开始
	waitUntil(t, 2*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.isSessionRunningLocked(a.ID)
	})

	// 切到 B，再切回 A
	app.mu.Lock()
	app.activateSessionLocked(b, false)
	app.mu.Unlock()
	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()

	// 关键断言：A 的活跃 assistant 消息必须仍在 app.Messages 里。
	app.mu.Lock()
	active := app.activeAssistFor(a.ID)
	inList := false
	for _, m := range app.Messages {
		if m == active {
			inList = true
			break
		}
	}
	app.mu.Unlock()

	if active != nil && !inList {
		model.finish()
		t.Fatal("active assist message is orphaned: stream deltas will never render")
	}
	finishAndWait(t, app, model, a, b)
}

// 停止必须真正终止轮次（回归：cancel 未登记导致 Stop 是空操作）。
func TestConcurrentStopActuallyCancels(t *testing.T) {
	model := newGatedModel()
	app, _, a, _ := newReproApp(t, model)

	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()
	app.SubmitPrompt("问题 A")

	waitUntil(t, 2*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.isSessionRunningLocked(a.ID)
	})

	app.StopCurrentTurn()

	// 停止后轮次必须在合理时间内结束（执行协程的 defer 会清运行态）。
	stopped := waitUntil(t, 3*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.isSessionRunningLocked(a.ID)
	})
	if !stopped {
		model.finish()
		t.Fatal("StopCurrentTurn did not end the turn")
	}
}

// 两个会话必须能同时跑并各自完成（回归：共用 runner 时第二个卡在 turnMu）。
func TestConcurrentTwoSessionsBothMakeProgress(t *testing.T) {
	model := newGatedModel()
	app, _, a, b := newReproApp(t, model)

	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()
	app.SubmitPrompt("问题 A")

	app.mu.Lock()
	app.activateSessionLocked(b, false)
	app.mu.Unlock()
	app.SubmitPrompt("问题 B")

	waitUntil(t, 3*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.isSessionRunningLocked(a.ID) && app.isSessionRunningLocked(b.ID)
	})

	app.mu.Lock()
	bothRunning := app.isSessionRunningLocked(a.ID) && app.isSessionRunningLocked(b.ID)
	app.mu.Unlock()
	if !bothRunning {
		t.Fatal("both sessions should be running at the same time")
	}

	model.finish()

	bothDone := waitUntil(t, 5*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.isSessionRunningLocked(a.ID) && !app.isSessionRunningLocked(b.ID)
	})
	if !bothDone {
		t.Fatal("turns never finished")
	}
}

func waitUntil(t *testing.T, d time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

// 症状 3 根因：切换会话时把「当前显示会话是否在跑」当作重绑条件。
// A 正在跑、切到空闲的 B 时条件为 false，于是重绑了 Runtime 级共享的工具根，
// 把 A 正在用的目录换成了 B 的。
func TestConcurrentNoRebindWhileAnySessionRuns(t *testing.T) {
	model := newGatedModel()
	app, _, a, b := newReproApp(t, model)

	var mu sync.Mutex
	var rebound []string
	app.OnWorkspaceChanged = func(executionDir, _ string) *store.MemoryStore {
		mu.Lock()
		rebound = append(rebound, executionDir)
		mu.Unlock()
		return nil
	}

	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()
	app.SubmitPrompt("问题 A")
	waitUntil(t, 2*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.isSessionRunningLocked(a.ID)
	})

	// 记录切换前的次数：前面激活 A 时引擎空闲，那次重绑是合理的。
	mu.Lock()
	before := len(rebound)
	mu.Unlock()

	// A 在跑时切到 B：不得再触发重绑。
	app.mu.Lock()
	app.activateSessionLocked(b, false)
	app.mu.Unlock()

	mu.Lock()
	count := len(rebound)
	mu.Unlock()
	if count != before {
		model.finish()
		t.Fatalf("rebind fired while another session is running: %v", rebound[before:])
	}

	// A 结束后再切回 B：此时重绑应生效。
	model.finish()
	waitUntil(t, 3*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.isSessionRunningLocked(a.ID)
	})
	app.mu.Lock()
	app.activateSessionLocked(b, false)
	app.mu.Unlock()

	mu.Lock()
	after := len(rebound)
	mu.Unlock()
	if after == 0 {
		t.Fatal("rebind should happen once the engine is idle")
	}
}

// toolGateModel 第一步返回一个工具调用，第二步阻塞。
// 真实任务大多是多步的：停止必须能在工具执行阶段生效，而不只是在等模型时。
type toolGateModel struct {
	mu      sync.Mutex
	step    int
	release chan struct{}
	once    sync.Once
}

func newToolGateModel() *toolGateModel {
	return &toolGateModel{release: make(chan struct{})}
}

func (m *toolGateModel) finish() {
	m.once.Do(func() {
		close(m.release)
	})
}

func (m *toolGateModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.mu.Lock()
	m.step++
	step := m.step
	m.mu.Unlock()

	types.EmitTurnEvent(ctx, types.EventText, types.DeltaPayload{Text: "第一段"})

	if step == 1 {
		return &loop.ModelStepResponse{
			Text: "先读个文件",
			ToolCalls: []types.ModelToolCall{{
				ID: "c1", Name: "read", Input: []byte(`{"file_path":"nope.txt"}`),
			}},
		}, nil
	}
	select {
	case <-m.release:
		return &loop.ModelStepResponse{Text: "done"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(5 * time.Second):
		return nil, context.DeadlineExceeded
	}
}

// 多步轮次中停止必须生效，且半轮内容保留。
func TestConcurrentStopWorksInMultiStepTurn(t *testing.T) {
	model := newToolGateModel()
	app, store, a, _ := newReproApp(t, model)

	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()
	app.SubmitPrompt("多步任务")

	// 等进入第二步（工具已执行完，正在等模型）
	waitUntil(t, 3*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.isSessionRunningLocked(a.ID)
	})

	app.StopCurrentTurn()

	stopped := waitUntil(t, 5*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.isSessionRunningLocked(a.ID)
	})
	if !stopped {
		model.release <- struct{}{}
		t.Fatal("stop did not end a multi-step turn")
	}

	// 半轮内容必须落盘（用户能看到自己叫停前的结果），并带中断标记。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		loaded, err := store.LoadSession(a.ID)
		if err == nil && len(loaded.Messages) > 0 {
			last := loaded.Messages[len(loaded.Messages)-1]
			if last.Role == types.RoleUser && last.Content.Text == agentsession.InterruptNotice {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	loaded, _ := store.LoadSession(a.ID)
	t.Fatalf("interrupted turn was not persisted with notice: %+v", loaded.Messages)
}

// 在输出答案或调用工具期间切换到别的会话，后台轮次不得崩溃且输出内容不得丢失。
func TestConcurrentSwitchSessionDuringStreamingDoesNotBreakTurnOrLoseOutput(t *testing.T) {
	model := newToolGateModel()
	app, store, a, b := newReproApp(t, model)

	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()
	app.SubmitPrompt("多步带工具任务")

	// 等 A 会话进入运行态（第一步输出中或执行工具中）
	waitUntil(t, 3*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.isSessionRunningLocked(a.ID)
	})

	// 用户随手切换到了会话 B（此时会话 B 空闲）
	app.mu.Lock()
	app.activateSessionLocked(b, true)
	app.mu.Unlock()

	// 此时若误调用 resetTurnMachineLocked 会破坏共享状态机；释放门禁让 A 完成第二步
	model.finish()

	// 等待 A 会话在后台完整跑完
	finished := waitUntil(t, 5*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.isSessionRunningLocked(a.ID)
	})
	if !finished {
		t.Fatal("session A did not finish after release")
	}

	// 验证 A 的落盘结果：必须包含完整的工具调用与最终 "done" 答复，没有丢失
	loadedA, err := store.LoadSession(a.ID)
	if err != nil {
		t.Fatalf("load session A: %v", err)
	}
	if len(loadedA.Messages) < 3 {
		t.Fatalf("expected at least 3 messages (user, tool, done), got %d: %+v", len(loadedA.Messages), loadedA.Messages)
	}
	last := loadedA.Messages[len(loadedA.Messages)-1]
	if last.Role != types.RoleAssistant || last.Content.Text != "done" {
		t.Fatalf("expected final assistant reply 'done', got: %+v", last)
	}

	// 切回 A 会话，UI Messages 必须把内容完整展现出来
	app.mu.Lock()
	app.activateSessionLocked(loadedA, true)
	app.mu.Unlock()

	if len(app.Messages) == 0 {
		t.Fatal("expected UI messages populated after activating session A")
	}
	lastUI := app.Messages[len(app.Messages)-1]
	if lastUI.Role != types.RoleAssistant || !strings.Contains(lastUI.Text, "done") {
		t.Fatalf("expected last UI message to contain 'done', got %q", lastUI.Text)
	}
}

// 验证切回会话后紧接着发下一条消息，不会用旧内存副本把刚落盘的历史覆盖冲掉。
func TestConcurrentSwitchAndNextTurnDoesNotOverwritePreviousTurn(t *testing.T) {
	model := newGatedModel()
	app, store, a, b := newReproApp(t, model)

	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()
	app.SubmitPrompt("第一轮问题")

	// 等 A 开始输出
	waitUntil(t, 3*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.isSessionRunningLocked(a.ID)
	})

	// 切到 B，再切回 A（此时 A 仍在跑，切回时从磁盘读取的是半截会话）
	app.mu.Lock()
	app.activateSessionLocked(b, true)
	loadedBeforeFinish, _ := store.LoadSession(a.ID)
	app.activateSessionLocked(loadedBeforeFinish, true)
	app.mu.Unlock()

	// 释放 A 完成第一轮
	model.finish()
	waitUntil(t, 5*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.isSessionRunningLocked(a.ID)
	})

	// 此时 app.CurrentSession 必须已同步最新历史；发第二轮消息（通道已 close，第二轮模型直接完成）
	app.SubmitPrompt("第二轮问题")
	waitUntil(t, 5*time.Second, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.isSessionRunningLocked(a.ID)
	})

	// 验证最终落盘：必须包含两轮完整的问答，第一轮的内容没有被冲掉
	finalA, err := store.LoadSession(a.ID)
	if err != nil {
		t.Fatalf("load final A: %v", err)
	}
	var nonSystem []types.ModelMessage
	for _, m := range finalA.Messages {
		if m.Role == types.RoleSystem {
			continue
		}
		// 动态上下文公告是 synthetic user，不属于问答轮次。
		if m.Role == types.RoleUser && m.Synthetic {
			continue
		}
		nonSystem = append(nonSystem, m)
	}
	if len(nonSystem) < 4 {
		t.Fatalf("expected at least 4 non-system messages (2 full turns), got %d: %+v", len(nonSystem), nonSystem)
	}
	if nonSystem[0].Content.Text != "第一轮问题" {
		t.Fatalf("turn 1 user message lost: %+v", nonSystem[0])
	}
	if nonSystem[1].Content.Text != "done" {
		t.Fatalf("turn 1 assistant reply lost: %+v", nonSystem[1])
	}
	if nonSystem[2].Content.Text != "第二轮问题" {
		t.Fatalf("turn 2 user message lost: %+v", nonSystem[2])
	}
	if nonSystem[3].Content.Text != "done" {
		t.Fatalf("turn 2 assistant reply lost: %+v", nonSystem[3])
	}
}
