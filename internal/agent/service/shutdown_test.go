package service

import (
	"context"
	"sync"
	"testing"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
)

// shutdown_test.go：退出前轮次收尾的验收。
//
// 用户缺陷：点「退出 CoFellow」时如果有轮次在跑，本轮输出全丢——用户消息
// 已落盘，回复一条都没有。ShutdownTurns 必须先中断、再等 seat 收敛。

// shutdownRunner 阻塞到 ctx 取消，然后交回「半轮」内容，模拟 TurnLoop 的中断路径。
type shutdownRunner struct {
	mu      sync.Mutex
	started chan struct{}
	added   []types.ModelMessage
}

func newShutdownRunner() *shutdownRunner {
	return &shutdownRunner{started: make(chan struct{}, 1)}
}

func (r *shutdownRunner) ExecuteTurnWithContent(ctx context.Context, _ types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	select {
	case r.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	half := types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent("被打断的半轮")}
	r.mu.Lock()
	r.added = append(r.added, half)
	r.mu.Unlock()
	return append(history, half), ctx.Err()
}

func (r *shutdownRunner) TurnAddedMessages() []types.ModelMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]types.ModelMessage(nil), r.added...)
}

func (r *shutdownRunner) TurnCompactBoundary() *types.CompactBoundary { return nil }
func (r *shutdownRunner) Steer(types.ModelMessageContent) error       { return nil }
func (r *shutdownRunner) LastTurnDetail(status types.TurnUsageStatus) types.TurnUsageRecord {
	return types.TurnUsageRecord{Status: status}
}
func (r *shutdownRunner) LastTurnUsage() types.TokenUsage { return types.TokenUsage{} }
func (r *shutdownRunner) LastPromptTokens() int           { return 0 }
func (r *shutdownRunner) LastContextBreakdown() types.ContextBreakdown {
	return types.ContextBreakdown{}
}
func (r *shutdownRunner) SetModel(loop.ModelClient)                            {}
func (r *shutdownRunner) SetModelInfo(string, string)                          {}
func (r *shutdownRunner) UpdateOptions(func(*loop.TurnLoopOptions))            {}
func (r *shutdownRunner) SetMemory(loop.MemoryRetriever, loop.MemoryExtractor) {}
func (r *shutdownRunner) HasMemory() bool                                      { return false }
func (r *shutdownRunner) ModelIdentity() (string, string)                      { return "", "" }
func (r *shutdownRunner) ResetMachine()                                        {}

// 通过 RunnerOverride 路径跑一轮：不依赖 runner 工厂，起跑即阻塞。
func TestShutdownTurnsInterruptsAndSettles(t *testing.T) {
	runner := newShutdownRunner()
	svc := New(Deps{CheckpointInterval: -1})
	// 与 TurnRunner 接口一致的类型断言在编译期检查。
	var _ agentsession.TurnRunner = runner

	done := make(chan TurnDone, 1)
	go func() {
		result, err := svc.Execute(context.Background(), Submission{
			SessionID:      "sess_shutdown",
			Content:        types.NewTextContent("跑一个长任务"),
			RunnerOverride: runner,
		})
		if err != nil {
			done <- TurnDone{Err: err}
			return
		}
		done <- result
	}()

	select {
	case <-runner.started:
	case <-time.After(3 * time.Second):
		t.Fatalf("runner never started")
	}
	if svc.Seats().Get("sess_shutdown").State() != agentsession.SeatRunning {
		t.Fatalf("seat should be running before shutdown")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if ok := svc.ShutdownTurns(ctx); !ok {
		t.Fatalf("ShutdownTurns should settle within timeout")
	}
	if state := svc.Seats().Get("sess_shutdown").State(); state != agentsession.SeatIdle {
		t.Fatalf("seat should be idle after shutdown, got %v", state)
	}
	select {
	case result := <-done:
		// Execute 的错误经 TurnDone.Err 返回：中断轮必须以 context.Canceled 收尾，
		// 否则调用方（自动化/闲时）会把用户主动停止记成业务失败。
		if result.Err == nil {
			t.Fatalf("interrupted turn should report an error")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("turn never returned after shutdown")
	}
}

// 没有在跑的轮次时立即返回（退出路径不能无故卡 5 秒）。
func TestShutdownTurnsNoRunningTurns(t *testing.T) {
	svc := New(Deps{CheckpointInterval: -1})
	start := time.Now()
	if ok := svc.ShutdownTurns(context.Background()); !ok {
		t.Fatalf("ShutdownTurns with no running turns should return true")
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("ShutdownTurns should return immediately, took %v", elapsed)
	}
}
