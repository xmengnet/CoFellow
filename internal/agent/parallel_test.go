package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归多会话并行（docs/kernel/p1-session-seat-steps.md S5 的核心风险）：
// 不同工作区的会话必须能**同时**执行轮次，而不是阻塞在共享 TurnLoop 的 turnMu 上。
//
// 串行化的症状是：界面停在 Thinking...，直到另一个会话跑完，且没有任何提示——
// 这正是「共用一个 TurnLoop」的必然结果（loop.go 的 turnMu 串行化轮次）。

// gateModel 在 Chat 里等所有调用方都到达后才放行。
//
// 这是判定「真并行」的可靠方式：如果两个 runner 共用一把锁（或共用实例），
// 第一个会一直等到超时，第二个永远到不了 barrier。
type gateModel struct {
	mu      sync.Mutex
	arrived int
	total   int
	release chan struct{}
}

func newGateModel(total int) *gateModel {
	return &gateModel{total: total, release: make(chan struct{})}
}

func (m *gateModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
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
		// 超时说明另一方没能进入 Chat——即被串行化了。
		return nil, context.DeadlineExceeded
	}
	return &loop.ModelStepResponse{Text: "done"}, nil
}

// 不同工作区必须拿到不同 runner；同工作区复用（turnMu 让它们排队是安全的）。
func TestNewSessionRunnerIsolatesWorkspaces(t *testing.T) {
	rt := newTestRuntime(t)
	wsA, wsB := t.TempDir(), t.TempDir()
	_ = wsB

	runnerA := rt.NewSessionRunner("sess_a", wsA)
	runnerB := rt.NewSessionRunner("sess_b", wsB)
	if runnerA == nil || runnerB == nil {
		t.Fatal("NewSessionRunner must return a runner")
	}
	if runnerA == runnerB {
		t.Fatal("different workspaces must get different runners")
	}
	// 同会话同工作区复用；同工作区不同会话必须各自一个（它们要并行）。
	if again := rt.NewSessionRunner("sess_a", wsA); again != runnerA {
		t.Fatal("same session+workspace should reuse the runner instance")
	}
	if sameWS := rt.NewSessionRunner("sess_c", wsA); sameWS == runnerA {
		t.Fatal("different sessions in the same workspace must not share a runner (they would serialize)")
	}
	if rt.SessionRunner("sess_a", wsA) != runnerA {
		t.Fatal("SessionRunner should return the existing instance")
	}
}

// 核心回归：两个不同工作区的会话**同时**执行，必须都能进入模型调用。
// 若共用一把 turnMu，gateModel 的 barrier 永远不会满，必然超时失败。
func TestParallelTurnsDoNotSerialize(t *testing.T) {
	gate := newGateModel(2)

	// 直接构造两个独立的 TurnLoop（等价于 Runtime.NewSessionRunner 的产物），
	// 避免 Runtime 初始化带来的副作用与噪音。
	newRunner := func(root string) *loop.TurnLoop {
		return loop.NewTurnLoop(tools.NewRegistry().For(root), gate, loop.TurnLoopOptions{
			MaxSteps:      1,
			WorkspacePath: root,
			SystemPrompt:  "sys",
		})
	}
	runnerA := newRunner(t.TempDir())
	runnerB := newRunner(t.TempDir())

	sinkA := &collectSink{}
	sinkB := &collectSink{}
	ctxA := types.WithTurnSink(context.Background(), &types.SeqSink{SessionID: "sess_a", Next: sinkA})
	ctxB := types.WithTurnSink(context.Background(), &types.SeqSink{SessionID: "sess_b", Next: sinkB})

	var wg sync.WaitGroup
	wg.Add(2)
	errs := make([]error, 2)
	go func() {
		defer wg.Done()
		_, errs[0] = runnerA.ExecuteTurn(ctxA, "task A", nil)
	}()
	go func() {
		defer wg.Done()
		_, errs[1] = runnerB.ExecuteTurn(ctxB, "task B", nil)
	}()
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("turn %d failed (runners were serialized?): %v", i, err)
		}
	}
	if sinkA.count() == 0 || sinkB.count() == 0 {
		t.Fatal("both sessions should receive their own events")
	}
}

// 反向验证：同一个 runner 上并发执行确实会被串行化（这是设计，不是缺陷），
// 借此确认上面的测试不是因为「模型本来就不阻塞」而通过的。
func TestSameRunnerSerializesTurns(t *testing.T) {
	gate := newGateModel(2)
	runner := loop.NewTurnLoop(tools.NewRegistry(), gate, loop.TurnLoopOptions{
		MaxSteps:      1,
		WorkspacePath: t.TempDir(),
		SystemPrompt:  "sys",
	})

	var wg sync.WaitGroup
	wg.Add(2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = runner.ExecuteTurn(context.Background(), "task", nil)
		}(i)
	}
	wg.Wait()

	// barrier 需要两个调用同时到达；共用 runner 时第二个被 turnMu 挡住，
	// 先到者超时失败。因此这里**期望**至少一个失败——它证明串行化真实存在。
	failed := 0
	for _, err := range errs {
		if err != nil {
			failed++
		}
	}
	if failed == 0 {
		t.Fatal("concurrent turns on the same runner must serialize; gate should have timed out")
	}
}
