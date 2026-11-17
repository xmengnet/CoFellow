package loop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"zcode-go/internal/core/machine"
	"zcode-go/internal/core/types"
	"zcode-go/internal/tools"
)

// scriptedStep 是脚本化模型的一步输出：正常响应或错误二选一。
type scriptedStep struct {
	resp *ModelStepResponse
	err  error
}

// scriptedModelClient 按固定脚本依次返回，用于验证跨轮状态。
type scriptedModelClient struct {
	steps []scriptedStep
	index int
}

func (c *scriptedModelClient) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*ModelStepResponse, error) {
	if c.index >= len(c.steps) {
		return &ModelStepResponse{Text: "script exhausted"}, nil
	}
	step := c.steps[c.index]
	c.index++
	if step.err != nil {
		return nil, step.err
	}
	if step.resp == nil {
		return &ModelStepResponse{Text: "empty step"}, nil
	}
	return step.resp, nil
}

// noopReadTool 供 LoopGuard 测试使用：只读、可并发、无副作用。
type noopReadTool struct{}

func (noopReadTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "noop_read",
		ReadOnly:       true,
		ConcurrentSafe: true,
	}
}

func (noopReadTool) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	return "ok", nil
}

// TestTurnLoop_RecoversAfterModelError 验证模型错误把状态机留在 PhaseError 后，
// 下一条用户消息仍能正常执行（修复前会在第一步 Transition 直接失败）。
func TestTurnLoop_RecoversAfterModelError(t *testing.T) {
	model := &scriptedModelClient{steps: []scriptedStep{
		{err: errors.New("upstream 502")},
		{resp: &ModelStepResponse{Text: "recovered"}},
	}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{})

	if _, err := l.ExecuteTurn(context.Background(), "first", nil); err == nil {
		t.Fatal("expected first turn to fail on model error")
	}
	if got := l.Machine().Phase(); got != machine.PhaseError {
		t.Fatalf("expected PhaseError after model failure, got %s", got)
	}

	history, err := l.ExecuteTurn(context.Background(), "second", nil)
	if err != nil {
		t.Fatalf("second turn must recover from previous PhaseError, got %v", err)
	}
	if got := l.Machine().Phase(); got != machine.PhaseIdle {
		t.Fatalf("expected PhaseIdle after recovery, got %s", got)
	}
	if len(history) == 0 || history[len(history)-1].Content.Text != "recovered" {
		t.Fatalf("unexpected history after recovery: %+v", history)
	}
}

// TestTurnLoop_RecoversAfterCanceledTurn 验证用户取消后同样能继续下一轮。
func TestTurnLoop_RecoversAfterCanceledTurn(t *testing.T) {
	model := &scriptedModelClient{steps: []scriptedStep{
		{resp: &ModelStepResponse{Text: "after cancel"}},
	}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := l.ExecuteTurn(ctx, "canceled", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if got := l.Machine().Phase(); got != machine.PhaseError {
		t.Fatalf("expected PhaseError after cancel, got %s", got)
	}

	history, err := l.ExecuteTurn(context.Background(), "retry", nil)
	if err != nil {
		t.Fatalf("turn after cancel must succeed, got %v", err)
	}
	if got := l.Machine().Phase(); got != machine.PhaseIdle {
		t.Fatalf("expected PhaseIdle, got %s", got)
	}
	if len(history) == 0 || history[len(history)-1].Content.Text != "after cancel" {
		t.Fatalf("unexpected history: %+v", history)
	}
}

// TestTurnLoop_RecoversAfterRepeatedErrors 验证连续失败不会累积脏状态，第三轮仍可成功。
func TestTurnLoop_RecoversAfterRepeatedErrors(t *testing.T) {
	model := &scriptedModelClient{steps: []scriptedStep{
		{err: errors.New("first failure")},
		{err: errors.New("second failure")},
		{resp: &ModelStepResponse{Text: "third time works"}},
	}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{})

	for i := 0; i < 2; i++ {
		if _, err := l.ExecuteTurn(context.Background(), "failing", nil); err == nil {
			t.Fatalf("turn %d expected to fail", i+1)
		}
		if got := l.Machine().Phase(); got != machine.PhaseError {
			t.Fatalf("turn %d expected PhaseError, got %s", i+1, got)
		}
	}

	history, err := l.ExecuteTurn(context.Background(), "works now", nil)
	if err != nil {
		t.Fatalf("third turn must succeed, got %v", err)
	}
	if got := l.Machine().Phase(); got != machine.PhaseIdle {
		t.Fatalf("expected PhaseIdle, got %s", got)
	}
	if len(history) == 0 || history[len(history)-1].Content.Text != "third time works" {
		t.Fatalf("unexpected history: %+v", history)
	}
}

// TestTurnLoop_RecoversAfterLoopGuardTrip 验证死循环熔断后下一轮可恢复。
func TestTurnLoop_RecoversAfterLoopGuardTrip(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(noopReadTool{})

	identicalCall := types.ModelToolCall{
		ID:    "call_same",
		Name:  "noop_read",
		Input: RawJSON(map[string]string{"file_path": "same.txt"}),
	}
	model := &scriptedModelClient{steps: []scriptedStep{
		{resp: &ModelStepResponse{ToolCalls: []types.ModelToolCall{identicalCall}}},
		{resp: &ModelStepResponse{ToolCalls: []types.ModelToolCall{identicalCall}}},
		{resp: &ModelStepResponse{ToolCalls: []types.ModelToolCall{identicalCall}}},
		{resp: &ModelStepResponse{Text: "guard recovered"}},
	}}
	l := NewTurnLoop(reg, model, TurnLoopOptions{MaxSteps: 10})

	_, err := l.ExecuteTurn(context.Background(), "loop forever", nil)
	if err == nil || !strings.Contains(err.Error(), "Loop guard") {
		t.Fatalf("expected Loop guard error, got %v", err)
	}
	if got := l.Machine().Phase(); got != machine.PhaseError {
		t.Fatalf("expected PhaseError after loop guard, got %s", got)
	}

	history, err := l.ExecuteTurn(context.Background(), "fresh start", nil)
	if err != nil {
		t.Fatalf("turn after loop guard must succeed, got %v", err)
	}
	if got := l.Machine().Phase(); got != machine.PhaseIdle {
		t.Fatalf("expected PhaseIdle, got %s", got)
	}
	if len(history) == 0 || history[len(history)-1].Content.Text != "guard recovered" {
		t.Fatalf("unexpected history: %+v", history)
	}
}
