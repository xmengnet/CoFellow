package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// repeatResultModel 连续两步调用同一个工具（相同参数），第三步收尾。
// 它记录每次请求里看到的「相同调用+相同结果」提醒，供断言注入时机。
type repeatResultModel struct {
	mu        sync.Mutex
	step      int
	reminders []string
}

func (m *repeatResultModel) Chat(_ context.Context, msgs []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	m.mu.Lock()
	m.step++
	step := m.step
	for _, msg := range msgs {
		if msg.Role != types.RoleUser {
			continue
		}
		text := msg.Content.PlainText()
		if strings.Contains(text, "exactly the same input as an earlier call") {
			m.reminders = append(m.reminders, text)
		}
	}
	m.mu.Unlock()

	if step <= 2 {
		return &ModelStepResponse{ToolCalls: []types.ModelToolCall{{
			ID:    fmt.Sprintf("call_%d", step),
			Name:  "repeat_tool",
			Input: json.RawMessage(`{"path":"a"}`),
		}}}, nil
	}
	return &ModelStepResponse{Text: "finished"}, nil
}

func (m *repeatResultModel) reminderCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.reminders)
}

// repeatResultTool 每次返回完全相同的输出。
type repeatResultTool struct{}

func (t *repeatResultTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: "repeat_tool", Description: "returns a stable result"}
}

func (t *repeatResultTool) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	return "stable output", nil
}

func TestTurnLoop_RepeatedToolResult_WarnsOnceOnSameResult(t *testing.T) {
	reg := tools.NewRegistry()
	if err := reg.Register(&repeatResultTool{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	m := &repeatResultModel{}
	tl := NewTurnLoop(reg, m, TurnLoopOptions{MaxSteps: 10, SystemPrompt: "sys"})

	if _, err := tl.ExecuteTurn(context.Background(), "hello", nil); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	if got := m.reminderCount(); got != 1 {
		t.Fatalf("提醒注入次数 = %d, want 1（第二次相同调用后注入一次）", got)
	}
}

func TestTurnLoop_RepeatedToolResult_EmitsWarningEvent(t *testing.T) {
	reg := tools.NewRegistry()
	if err := reg.Register(&repeatResultTool{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	sink := newCaptureSink()
	ctx := types.WithTurnSink(context.Background(), sink)
	tl := NewTurnLoop(reg, &repeatResultModel{}, TurnLoopOptions{MaxSteps: 10})

	if _, err := tl.ExecuteTurn(ctx, "hello", nil); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	var found *types.ModelAnomalyWarningPayload
	for _, ev := range sink.events() {
		if ev.Kind != types.EventModelAnomalyWarning {
			continue
		}
		var p types.ModelAnomalyWarningPayload
		if err := ev.DecodePayload(&p); err != nil {
			t.Fatalf("payload: %v", err)
		}
		if p.Category == "repeated_tool_result" {
			found = &p
		}
	}
	if found == nil {
		t.Fatalf("未发出 repeated_tool_result 事件")
	}
	if found.ObservedCount != 2 || found.Threshold != 2 {
		t.Fatalf("observed=%d threshold=%d", found.ObservedCount, found.Threshold)
	}
	if !found.WarningInjected {
		t.Fatalf("预算内应标记为已注入")
	}
	if found.ToolName != "repeat_tool" {
		t.Fatalf("toolName = %q", found.ToolName)
	}
}

func TestTurnLoop_RepeatedToolResult_NoWarnForDifferentResults(t *testing.T) {
	reg := tools.NewRegistry()
	if err := reg.Register(&varyingResultTool{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	m := &repeatResultModel{}
	tl := NewTurnLoop(reg, m, TurnLoopOptions{MaxSteps: 10})
	if _, err := tl.ExecuteTurn(context.Background(), "hello", nil); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	if got := m.reminderCount(); got != 0 {
		t.Fatalf("结果不同不应注入提醒，实际 %d", got)
	}
}

// varyingResultTool 每次返回不同输出（模拟轮询中状态真的在变）。
type varyingResultTool struct{ n int }

func (t *varyingResultTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: "repeat_tool", Description: "returns varying results"}
}

func (t *varyingResultTool) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	t.n++
	return fmt.Sprintf("output-%d", t.n), nil
}
