package loop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/scheduler"
)

// silentTool 模拟「成功执行但没有任何输出」的工具。
//
// 真实对应：`cat >> f <<'EOF'`、`mkdir`、无输出的 `go build`、
// 无匹配的 `grep | head`——它们退出码 0、stdout 为空。
type silentTool struct{}

func (silentTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: "silent", ReadOnly: true, ConcurrentSafe: true}
}

func (silentTool) Execute(context.Context, json.RawMessage) (string, error) {
	return "", nil
}

// TestTurnLoop_EmptyToolOutputIsNotInterrupt 验证「成功但无输出」不会被写成中断。
//
// 回归背景：appendToolBatch 曾把「空输出 + 无错误」一律当成中断，
// 于是静默命令的 ToolResult 变成 [interrupted by user]，日志记成
// tool.call.failed，用户看到大量「没插手却被中断」。
func TestTurnLoop_EmptyToolOutputIsNotInterrupt(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(silentTool{})

	mock := &mockModelClient{steps: []*ModelStepResponse{
		{ToolCalls: []types.ModelToolCall{{ID: "call_silent", Name: "silent", Input: json.RawMessage(`{}`)}}},
		{Text: "done"},
	}}

	l := NewTurnLoop(reg, mock, TurnLoopOptions{MaxSteps: 5})
	history, err := l.ExecuteTurn(context.Background(), "run a silent command", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}

	var toolMsg *types.ModelMessage
	for i := range history {
		if history[i].Role == types.RoleTool && history[i].ToolCallID == "call_silent" {
			toolMsg = &history[i]
			break
		}
	}
	if toolMsg == nil {
		t.Fatalf("tool result missing from history: %+v", history)
	}
	if strings.Contains(toolMsg.Content.Text, "interrupted") {
		t.Fatalf("静默工具被误判为中断: %q", toolMsg.Content.Text)
	}
	if toolMsg.Content.Text != emptyToolOutput {
		t.Fatalf("空输出应写成中性占位 %q，实际 %q", emptyToolOutput, toolMsg.Content.Text)
	}

	// 成功调用不能计入失败率。
	detail := l.LastTurnDetail(types.TurnUsageCompleted)
	if detail.ToolErrors != 0 {
		t.Fatalf("静默工具不应计入失败: toolErrors=%d", detail.ToolErrors)
	}
	if detail.ToolCalls != 1 {
		t.Fatalf("toolCalls = %d, want 1", detail.ToolCalls)
	}
}

// TestTurnLoop_MissingToolResultStaysInterrupt 验证真正的「没有结算信息」
// 仍然按中断处理：这是铁律 2（工具历史闭合）的兜底，不能因为上面的修复被削弱。
func TestTurnLoop_MissingToolResultStaysInterrupt(t *testing.T) {
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{MaxSteps: 1})

	calls := []types.ModelToolCall{{ID: "call_lost", Name: "bash"}}
	var history []types.ModelMessage
	// results 为空：调度器没有给出任何结算信息。
	l.appendToolBatch(context.Background(), "turn_test", &history, TurnLoopOptions{}, 1, calls, nil)

	if len(history) != 1 {
		t.Fatalf("want 1 tool message, got %d", len(history))
	}
	if history[0].ToolCallID != "call_lost" {
		t.Fatalf("tool call id = %q, want call_lost", history[0].ToolCallID)
	}
	if history[0].Content.Text != scheduler.InterruptedOutput {
		t.Fatalf("无结算信息应写中断标记，实际 %q", history[0].Content.Text)
	}
}
