package loop

import (
	"context"
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// captureParentModelTool 把工具执行时 ctx 里的父模型身份记下来。
// 子代理默认继承父轮模型靠的就是这份 ctx 值，注入点漏了就会静默回落到全局模型。
type captureParentModelTool struct {
	got *tools.ParentModel
}

func (t *captureParentModelTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:        "capture_parent_model",
		Description: "record the parent model carried by ctx",
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
		ReadOnly:    true,
	}
}

func (t *captureParentModelTool) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	captured := tools.ParentModelFromContext(ctx)
	*t.got = captured
	return "ok", nil
}

// TestTurnLoop_InjectsParentModelIntoContext 验证每轮入口会把当前模型身份
// 下发给工具：Agent 工具据此让子代理继承父轮模型，而不是进程级全局默认。
func TestTurnLoop_InjectsParentModelIntoContext(t *testing.T) {
	reg := tools.NewRegistry()
	captured := tools.ParentModel{}
	_ = reg.Register(&captureParentModelTool{got: &captured})

	mock := &mockModelClient{
		steps: []*ModelStepResponse{
			{
				ToolCalls: []types.ModelToolCall{{
					ID:    "call_capture",
					Name:  "capture_parent_model",
					Input: RawJSON(map[string]any{}),
				}},
			},
			{Text: "done"},
		},
	}

	turnLoop := NewTurnLoop(reg, mock, TurnLoopOptions{MaxSteps: 3})
	// 会话自己的模型：故意与任何「全局默认」不同。
	turnLoop.SetModelInfo("session-provider", "session-model")
	turnLoop.SetModelReasoningLevel("high")

	if _, err := turnLoop.ExecuteTurn(context.Background(), "capture the model", nil); err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}

	want := tools.ParentModel{ProviderID: "session-provider", ModelID: "session-model", ReasoningLevel: "high"}
	if captured != want {
		t.Fatalf("parent model in ctx = %+v, want %+v", captured, want)
	}
}

// TestTurnLoop_NoModelIdentitySkipsInjection 没有模型身份时不注入零值：
// 注入空身份会让下游误以为「父模型存在但为空」，掩盖真正的「未设置」。
func TestTurnLoop_NoModelIdentitySkipsInjection(t *testing.T) {
	reg := tools.NewRegistry()
	captured := tools.ParentModel{ProviderID: "sentinel"}
	_ = reg.Register(&captureParentModelTool{got: &captured})

	mock := &mockModelClient{
		steps: []*ModelStepResponse{
			{
				ToolCalls: []types.ModelToolCall{{
					ID:    "call_capture",
					Name:  "capture_parent_model",
					Input: RawJSON(map[string]any{}),
				}},
			},
			{Text: "done"},
		},
	}

	turnLoop := NewTurnLoop(reg, mock, TurnLoopOptions{MaxSteps: 3})
	if _, err := turnLoop.ExecuteTurn(context.Background(), "capture the model", nil); err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}
	if captured.ProviderID != "" || captured.ModelID != "" {
		t.Fatalf("ctx should carry no parent model, got %+v", captured)
	}
}
