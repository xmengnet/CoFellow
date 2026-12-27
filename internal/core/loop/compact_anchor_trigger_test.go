package loop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// largeOutputTool 返回固定大输出，用来让工具结果把上下文推过阈值。
type largeOutputTool struct{}

func (t *largeOutputTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: "large_tool", Description: "large output"}
}

func (t *largeOutputTool) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	return strings.Repeat("x", 3000), nil
}

// usageToolModel 前两步返回带真实 usage 的工具调用，最后返回正文。
type usageToolModel struct {
	steps []*ModelStepResponse
	index int
}

func (m *usageToolModel) Chat(_ context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	if m.index >= len(m.steps) {
		return &ModelStepResponse{Text: "done"}, nil
	}
	resp := m.steps[m.index]
	m.index++
	return resp, nil
}

// TestAutoCompactUsesProviderUsageAnchor 钉住「真实 usage 锚点」的触发口径：
//
// 纯字符估算会把 6000 字符估成 2000 token，工具结果再加 1000 就超过阈值 2500；
// 但真实 usage 只有 1000/2100，锚点 + 增量在第一步仍低于阈值。
// 如果实现退回纯估算，第一步就会压缩；测试用「第一步不压、第二步才压」区分两者。
func TestAutoCompactUsesProviderUsageAnchor(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(&largeOutputTool{})

	model := &usageToolModel{steps: []*ModelStepResponse{
		{
			ToolCalls: []types.ModelToolCall{{ID: "c0", Name: "large_tool", Input: RawJSON(map[string]string{})}},
			Usage:     &types.TokenUsage{PromptTokens: 1000, CompletionTokens: 100},
		},
		{
			ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "large_tool", Input: RawJSON(map[string]string{})}},
			Usage:     &types.TokenUsage{PromptTokens: 2100, CompletionTokens: 100},
		},
	}}
	loop := NewTurnLoop(reg, model, TurnLoopOptions{
		MaxSteps:   5,
		BudgetOpts: corecontext.BudgetOptions{MaxTokens: 2500, KeepRecentGroups: 1},
		Summarizer: &fixedSummarizer{out: "<summary>summary</summary>"},
	})
	sink := &eventSink{}
	ctx := types.WithTurnSink(context.Background(), sink)

	history := []types.ModelMessage{
		{ID: "sys", Role: types.RoleSystem, Content: types.NewTextContent("sys")},
		{ID: "u0", Role: types.RoleUser, Content: types.NewTextContent(strings.Repeat("x", 3000))},
		{ID: "a0", Role: types.RoleAssistant, Content: types.NewTextContent("ok")},
		{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent(strings.Repeat("y", 3000))},
		{ID: "a1", Role: types.RoleAssistant, Content: types.NewTextContent("ok")},
	}
	if _, err := loop.ExecuteTurn(ctx, "continue", history); err != nil {
		t.Fatalf("turn failed: %v", err)
	}

	var started int
	for _, ev := range sink.events {
		if ev.Kind != types.EventContextCompacting {
			continue
		}
		var p types.ContextCompactingPayload
		if err := ev.DecodePayload(&p); err == nil && p.Status == types.ContextCompactingStarted {
			started++
		}
	}
	// 第一步锚点 1100 + 工具结果 1000 = 2100 < 2500，不压；
	// 第二步锚点 2200 + 工具结果 1000 = 3200 > 2500，压一次。
	if started != 1 {
		t.Fatalf("auto compact started %d times, want exactly 1 (anchor must delay the first trigger)", started)
	}
}
