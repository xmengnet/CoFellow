package loop

import (
	"context"
	"sync"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归「子代理事件不得污染父会话事件流」。
//
// 背景：子代理的 childLoop 继承父轮 ctx（含 TurnSink），它发出的 model.step /
// tool.start / tool.end 事件会带着父会话 ID 进父会话事件流。UI 的上下文容量
// 圆环改为「每步实时更新」后，这些事件会把子代理的 token 水位写进主会话面板。
// 原版 ZCode 在 product-projection.ts 里用 isMainTurn 守卫 contextWindowState，
// 这里对齐：非父轮（StreamScope 非空）的循环不向 TurnSink 发事件。
//
// 子代理自己的进度走 subagent.Manager 的 observe 通道（OnToolStart/OnToolEnd
// 回调 + OnScopedText），不依赖 TurnSink。

type scopedSinkProbe struct {
	mu     sync.Mutex
	events []types.TurnEvent
}

func (s *scopedSinkProbe) Emit(ev types.TurnEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, ev)
}

func (s *scopedSinkProbe) kinds() map[types.EventKind]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[types.EventKind]int)
	for _, ev := range s.events {
		out[ev.Kind]++
	}
	return out
}

type scopedStepClient struct{ calls int }

func (c *scopedStepClient) Chat(_ context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	c.calls++
	return &ModelStepResponse{
		Text:  "ok",
		Usage: &types.TokenUsage{PromptTokens: 100, CompletionTokens: 10},
	}, nil
}

// TestScopedLoopDoesNotEmitParentEvents：带 StreamScope 的轮次（子代理）不向
// TurnSink 发 model.step / tool.start / tool.end / turn.* 事件。
func TestScopedLoopDoesNotEmitParentEvents(t *testing.T) {
	sink := &scopedSinkProbe{}
	l := NewTurnLoop(tools.NewRegistry(), &scopedStepClient{}, TurnLoopOptions{MaxSteps: 3})
	ctx := types.WithTurnSink(context.Background(), sink)
	ctx = types.WithStreamScope(ctx, "agent_1")
	if _, err := l.ExecuteTurn(ctx, "hi", nil); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	kinds := sink.kinds()
	for _, kind := range []types.EventKind{
		types.EventModelStep, types.EventToolStart, types.EventToolEnd,
		types.EventTurnStarted, types.EventTurnFinished,
	} {
		if n := kinds[kind]; n > 0 {
			t.Fatalf("scoped loop leaked %d %q events into parent sink", n, kind)
		}
	}
}

// TestUnscopedLoopStillEmitsModelStep：父轮（无 StreamScope）行为不变，
// model.step 照常发出——守卫不能误伤主轮次。
func TestUnscopedLoopStillEmitsModelStep(t *testing.T) {
	sink := &scopedSinkProbe{}
	l := NewTurnLoop(tools.NewRegistry(), &scopedStepClient{}, TurnLoopOptions{MaxSteps: 3})
	ctx := types.WithTurnSink(context.Background(), sink)
	if _, err := l.ExecuteTurn(ctx, "hi", nil); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	if n := sink.kinds()[types.EventModelStep]; n != 1 {
		t.Fatalf("parent loop model.step count = %d, want 1", n)
	}
}
