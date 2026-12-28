package loop

import (
	"context"
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

type steerModel struct {
	step     int
	gotSteer bool
}

func (m *steerModel) Chat(_ context.Context, msgs []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	m.step++
	if m.step == 1 {
		// 第一步调用一个工具
		return &ModelStepResponse{
			ToolCalls: []types.ModelToolCall{
				{ID: "call_1", Name: "dummy_tool", Input: json.RawMessage(`{}`)},
			},
		}, nil
	}
	// 第二步检查历史中是否收到了引导消息
	for _, msg := range msgs {
		if msg.Role == types.RoleUser && msg.Content.PlainText() == "user steer message" {
			m.gotSteer = true
			break
		}
	}
	return &ModelStepResponse{Text: "all finished with steer"}, nil
}

type dummyTool struct{}

func (d *dummyTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: "dummy_tool", Description: "dummy"}
}

func (d *dummyTool) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	return "done", nil
}

func TestTurnLoop_SteerInjectsUserMessage(t *testing.T) {
	reg := tools.NewRegistry()
	reg.Register(&dummyTool{})

	model := &steerModel{}
	tl := NewTurnLoop(reg, model, TurnLoopOptions{MaxSteps: 5})

	// 在工具执行前/后注入 steer
	tl.opts.OnToolStart = func(ev ToolEvent) {
		_ = tl.Steer(types.NewTextContent("user steer message"))
	}

	ctx := types.WithTurnSink(context.Background(), &types.SeqSink{})
	history, err := tl.ExecuteTurnWithContent(ctx, types.NewTextContent("initial task"), nil)
	if err != nil {
		t.Fatalf("turn failed: %v", err)
	}

	if !model.gotSteer {
		t.Fatal("expected model in step 2 to receive the steered message")
	}

	foundSteerInHistory := false
	for _, msg := range history {
		if msg.Role == types.RoleUser && msg.Content.PlainText() == "user steer message" {
			foundSteerInHistory = true
			break
		}
	}
	if !foundSteerInHistory {
		t.Fatal("expected steered user message to be recorded in history")
	}
}
