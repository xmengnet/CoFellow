package loop

import (
	"context"
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

type stopTurnTool struct{}

func (stopTurnTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: "stop_turn", ReadOnly: true, ConcurrentSafe: true}
}

func (stopTurnTool) Execute(context.Context, json.RawMessage) (string, error) {
	return "The plan was not approved by the user.", tools.ErrStopTurn
}

// 工具返回 ErrStopTurn 时：结果仍写入历史（ToolCall 闭合），但不再请求模型。
func TestTurnLoop_StopTurnAfterToolResult(t *testing.T) {
	reg := tools.NewRegistry()
	if err := reg.Register(stopTurnTool{}); err != nil {
		t.Fatalf("register stop tool: %v", err)
	}
	mock := &mockModelClient{steps: []*ModelStepResponse{
		{ToolCalls: []types.ModelToolCall{{ID: "call_stop", Name: "stop_turn", Input: json.RawMessage(`{}`)}}},
		{Text: "should not be requested"},
	}}
	l := NewTurnLoop(reg, mock, TurnLoopOptions{MaxSteps: 5})

	history, err := l.ExecuteTurn(context.Background(), "approve plan", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}
	if mock.index != 1 {
		t.Fatalf("model called %d times, want 1 (stop after tool result)", mock.index)
	}
	var toolMsg *types.ModelMessage
	for i := range history {
		if history[i].Role == types.RoleTool && history[i].ToolCallID == "call_stop" {
			toolMsg = &history[i]
			break
		}
	}
	if toolMsg == nil {
		t.Fatalf("tool result missing from history: %+v", history)
	}
	if toolMsg.Content.Text != "The plan was not approved by the user." {
		t.Fatalf("tool result = %q", toolMsg.Content.Text)
	}
	if detail := l.LastTurnDetail(types.TurnUsageCompleted); detail.ToolErrors != 0 {
		t.Fatalf("stop-turn must not count as a tool error: %+v", detail)
	}
}
