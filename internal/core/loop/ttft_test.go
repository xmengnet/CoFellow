package loop

import (
	"context"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// firstTokenClient 先等 delay 再吐正文增量，模拟「模型首字迟迟不来」。
// 增量必须经 ctx 里的 TurnSink 发出，才和真实流式路径一致。
type firstTokenClient struct {
	delay time.Duration
	kind  types.EventKind
}

func (c *firstTokenClient) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	time.Sleep(c.delay)
	kind := c.kind
	if kind == "" {
		kind = types.EventText
	}
	types.EmitTurnEvent(ctx, kind, types.DeltaPayload{Text: "你"})
	types.EmitTurnEvent(ctx, kind, types.DeltaPayload{Text: "好"})
	return &ModelStepResponse{Text: "你好"}, nil
}

// TestTurnLoop_RecordsFirstTokenLatency 首字时间按「请求发出 → 第一个正文增量」
// 记进步骤与整轮明细，且装饰 sink 不能吞掉下游事件。
func TestTurnLoop_RecordsFirstTokenLatency(t *testing.T) {
	const delay = 30 * time.Millisecond
	sink := &eventSink{}
	tl := NewTurnLoop(tools.NewRegistry(), &firstTokenClient{delay: delay}, TurnLoopOptions{SystemPrompt: "sys"})

	if _, err := tl.ExecuteTurn(types.WithTurnSink(context.Background(), sink), "hi", nil); err != nil {
		t.Fatalf("execute turn: %v", err)
	}

	rec := tl.LastTurnDetail(types.TurnUsageCompleted)
	if len(rec.Steps) != 1 {
		t.Fatalf("steps = %d, want 1", len(rec.Steps))
	}
	step := rec.Steps[0]
	if step.TTFTMs < delay.Milliseconds() {
		t.Fatalf("step TTFT = %dms, want >= %dms", step.TTFTMs, delay.Milliseconds())
	}
	if step.DurationMs > 0 && step.TTFTMs > step.DurationMs {
		t.Fatalf("step TTFT %dms must not exceed step duration %dms", step.TTFTMs, step.DurationMs)
	}
	if rec.TTFTMs != step.TTFTMs {
		t.Fatalf("turn TTFT = %dms, want first step %dms", rec.TTFTMs, step.TTFTMs)
	}

	// 包装后的 sink 必须原样转发正文增量，否则界面会从首字起就静默。
	var deltas int
	sink.mu.Lock()
	for _, ev := range sink.events {
		if ev.Kind == types.EventText {
			deltas++
		}
	}
	sink.mu.Unlock()
	if deltas != 2 {
		t.Fatalf("forwarded text deltas = %d, want 2", deltas)
	}
}

// TestTurnLoop_FirstTokenLatencyCountsReasoning 思考增量也是用户能看到的
// 第一个输出，必须计入首字时间。
func TestTurnLoop_FirstTokenLatencyCountsReasoning(t *testing.T) {
	tl := NewTurnLoop(tools.NewRegistry(), &firstTokenClient{delay: 10 * time.Millisecond, kind: types.EventReasoning},
		TurnLoopOptions{SystemPrompt: "sys"})

	if _, err := tl.ExecuteTurn(types.WithTurnSink(context.Background(), &eventSink{}), "hi", nil); err != nil {
		t.Fatalf("execute turn: %v", err)
	}
	rec := tl.LastTurnDetail(types.TurnUsageCompleted)
	if len(rec.Steps) != 1 || rec.Steps[0].TTFTMs < 10 {
		t.Fatalf("reasoning TTFT not recorded: %+v", rec.Steps)
	}
}

// TestTurnLoop_NoOutputLeavesTTFTEmpty 没有任何正文/思考增量的请求不伪造
// 首字时间：轮尾指标行据此隐藏该字段，而不是显示 0s。
func TestTurnLoop_NoOutputLeavesTTFTEmpty(t *testing.T) {
	tl := NewTurnLoop(tools.NewRegistry(), &captureClient{step: &ModelStepResponse{Text: "done"}},
		TurnLoopOptions{SystemPrompt: "sys"})

	if _, err := tl.ExecuteTurn(context.Background(), "hi", nil); err != nil {
		t.Fatalf("execute turn: %v", err)
	}
	rec := tl.LastTurnDetail(types.TurnUsageCompleted)
	if len(rec.Steps) != 1 || rec.Steps[0].TTFTMs != 0 || rec.TTFTMs != 0 {
		t.Fatalf("TTFT must stay empty without output events: %+v", rec)
	}
}
