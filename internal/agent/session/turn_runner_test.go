package session

import (
	"context"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 编译期断言：*loop.TurnLoop 必须满足 TurnRunner，且不依赖适配器。
// 这是 S1 的核心价值——后面「每会话一个 TurnLoop」时，UI 侧不需要任何改动。
var _ TurnRunner = (*loop.TurnLoop)(nil)

// echoModel 一轮就结束的模型，用来冒烟接口本身可用。
type echoModel struct{}

func (m *echoModel) Chat(_ context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	return &loop.ModelStepResponse{Text: "ok"}, nil
}

// TestTurnRunnerIsUsableThroughInterface 通过接口跑一轮，确认抽象没漏方法。
func TestTurnRunnerIsUsableThroughInterface(t *testing.T) {
	runner := TurnRunner(loop.NewTurnLoop(tools.NewRegistry(), &echoModel{},
		loop.TurnLoopOptions{MaxSteps: 2, SystemPrompt: "sys"}))
	runner.SetModelInfo("p", "m")

	ctx := types.WithTurnSink(context.Background(), &types.SeqSink{})
	history, err := runner.ExecuteTurnWithContent(ctx, types.NewTextContent("hi"), nil)
	if err != nil {
		t.Fatalf("ExecuteTurnWithContent failed: %v", err)
	}
	if len(history) == 0 {
		t.Fatal("expected non-empty history")
	}

	// 用量与上下文分类必须能从接口读到（adapter 落盘要用）。
	if detail := runner.LastTurnDetail(types.TurnUsageCompleted); detail.Status != types.TurnUsageCompleted {
		t.Fatalf("unexpected detail: %+v", detail)
	}
	_ = runner.LastTurnUsage()
	_ = runner.LastPromptTokens()
	_ = runner.LastContextBreakdown()

	// 热更新路径同样要通过接口可用。
	runner.SetModel(&echoModel{})
	runner.UpdateOptions(func(o *loop.TurnLoopOptions) { o.MaxSteps = 3 })

	// 验证未运行时 Steer 报错
	if err := runner.Steer(types.NewTextContent("steer")); err == nil {
		t.Fatal("expected error steering an idle runner")
	}
}
