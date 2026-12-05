package loop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/machine"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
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
//
// 这里必须用**不可恢复**的错误（HTTP 401）：流中途断线现在会自动重开
// （见 stream_recovery_test.go），拿它当失败样本会变成恢复成功、断言失效。
func TestTurnLoop_RecoversAfterModelError(t *testing.T) {
	model := &scriptedModelClient{steps: []scriptedStep{
		{err: &statusErr{code: 401}},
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

// TestTurnLoop_EmptyModelResponseFails 确认 2xx 空响应不会被当成正常完成。
// 原缺陷：SSE 里的 provider error 与空 choices 被吞掉后，UI 只显示一轮空白。
func TestTurnLoop_EmptyModelResponseFails(t *testing.T) {
	model := &scriptedModelClient{steps: []scriptedStep{
		{resp: &ModelStepResponse{FinishReason: "content_filter"}},
		{resp: &ModelStepResponse{Text: "recovered"}},
	}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{})

	if _, err := l.ExecuteTurn(context.Background(), "first", nil); err == nil {
		t.Fatal("expected empty model response to fail")
	} else if !strings.Contains(err.Error(), "content_filter") {
		t.Fatalf("expected finish_reason in error, got %v", err)
	}

	history, err := l.ExecuteTurn(context.Background(), "second", nil)
	if err != nil {
		t.Fatalf("second turn must recover, got %v", err)
	}
	if got := history[len(history)-1].Content.Text; got != "recovered" {
		t.Fatalf("recovery reply = %q", got)
	}
}

// TestTurnLoop_AbnormalFinishReasonFailsEvenWithPartialOutput 确认上游用失败语义
// 收尾（finish_reason=error）时不会被当成成功轮次。
//
// 现场：网关把超过生成时限的流补了 finish_reason=error，半轮思考已经收到、
// usage 也非零，于是「空响应」守卫和正常收尾两条路都放过了它，界面上只剩
// 「已工作 7 分 54 秒」和半截思考、没有任何错误卡片。
func TestTurnLoop_AbnormalFinishReasonFailsEvenWithPartialOutput(t *testing.T) {
	usage := &types.TokenUsage{CompletionTokens: 128}
	model := &scriptedModelClient{steps: []scriptedStep{
		{resp: &ModelStepResponse{Reasoning: "想了很久", FinishReason: "error", Usage: usage}},
		{resp: &ModelStepResponse{Text: "recovered"}},
	}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{})

	history, err := l.ExecuteTurn(context.Background(), "first", nil)
	if err == nil {
		t.Fatal("finish_reason=error must fail the turn even with partial output")
	}
	var abortErr *types.StreamAbortError
	if !errors.As(err, &abortErr) || abortErr.FinishReason != "error" {
		t.Fatalf("expected StreamAbortError with finish_reason=error, got %v", err)
	}
	// 半轮思考仍进历史，用户能看到模型想到哪里；但它必须标成 Incomplete，
	// 下一次模型请求的投影才能把这段失败推理排除。
	if len(history) == 0 || history[len(history)-1].Reasoning != "想了很久" {
		t.Fatalf("partial reasoning should stay in history, got %+v", history)
	}
	if !history[len(history)-1].Incomplete {
		t.Fatal("partial assistant from failed stream must be marked Incomplete")
	}
	if got := l.Machine().Phase(); got != machine.PhaseError {
		t.Fatalf("expected PhaseError after aborted stream, got %s", got)
	}

	// 下一轮仍能正常恢复（状态机走错误自愈）。
	next, err := l.ExecuteTurn(context.Background(), "second", nil)
	if err != nil {
		t.Fatalf("second turn must recover, got %v", err)
	}
	if got := next[len(next)-1].Content.Text; got != "recovered" {
		t.Fatalf("recovery reply = %q", got)
	}
}

// TestTurnLoop_LengthFinishReasonStillCompletes 确认只把明确的失败语义当失败：
// length 这类「有内容但被截断」的收尾维持原行为，避免误判兼容端点。
func TestTurnLoop_LengthFinishReasonStillCompletes(t *testing.T) {
	model := &scriptedModelClient{steps: []scriptedStep{
		{resp: &ModelStepResponse{Text: "被截断但可用", FinishReason: "length"}},
	}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{})

	if _, err := l.ExecuteTurn(context.Background(), "truncated", nil); err != nil {
		t.Fatalf("length finish reason should not fail the turn: %v", err)
	}
}

// TestTurnLoop_ContentFilterWithTextCompletes 确认兼容层「给出完整回答但带
// content_filter」时不被整轮作废：只有没有任何正文才算失败。
func TestTurnLoop_ContentFilterWithTextCompletes(t *testing.T) {
	model := &scriptedModelClient{steps: []scriptedStep{
		{resp: &ModelStepResponse{Text: "完整回答", FinishReason: "content_filter"}},
	}}
	l := NewTurnLoop(tools.NewRegistry(), model, TurnLoopOptions{})

	if _, err := l.ExecuteTurn(context.Background(), "filtered", nil); err != nil {
		t.Fatalf("content_filter with usable text should not fail the turn: %v", err)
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
//
// 同样用不可恢复错误（401）：可恢复的断流会被自动重开，不会留下 PhaseError。
func TestTurnLoop_RecoversAfterRepeatedErrors(t *testing.T) {
	model := &scriptedModelClient{steps: []scriptedStep{
		{err: &statusErr{code: 401}},
		{err: &statusErr{code: 403}},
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

// TestTurnLoop_RecoversAfterLoopGuardTrip 验证重复调用提醒后轮次照常收口。
//
// 旧实现会熔断到 PhaseError；现在对齐原版只提醒，轮次继续跑。
// 保留原测试名是为了让「曾经熔断过的场景仍能正常结束」这条回归继续存在。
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

	history, err := l.ExecuteTurn(context.Background(), "loop forever", nil)
	if err != nil {
		t.Fatalf("repeated calls must not fail the turn, got %v", err)
	}
	if got := l.Machine().Phase(); got != machine.PhaseIdle {
		t.Fatalf("expected PhaseIdle after natural finish, got %s", got)
	}
	if len(history) == 0 || history[len(history)-1].Content.Text != "guard recovered" {
		t.Fatalf("unexpected history: %+v", history)
	}

	// 下一轮仍需正常（提醒不留下状态）。
	model2 := &scriptedModelClient{steps: []scriptedStep{
		{resp: &ModelStepResponse{Text: "second turn ok"}},
	}}
	l.SetModel(model2)
	history, err = l.ExecuteTurn(context.Background(), "fresh start", nil)
	if err != nil {
		t.Fatalf("next turn must succeed, got %v", err)
	}
	if got := l.Machine().Phase(); got != machine.PhaseIdle {
		t.Fatalf("expected PhaseIdle, got %s", got)
	}
	if len(history) == 0 || history[len(history)-1].Content.Text != "second turn ok" {
		t.Fatalf("unexpected history: %+v", history)
	}
}
