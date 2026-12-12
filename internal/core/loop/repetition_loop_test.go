package loop

import (
	"context"
	"strings"
	"sync"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// repetitionLoopModel 模拟「模型回复退化成重复循环」。
//
// failWhileObserved 时只在 ctx 带观测器（即还有重发预算）时失败，
// 预算用尽后 detector 不装、模型正常返回——这正是原版「用尽后放行」的语义。
type repetitionLoopModel struct {
	mu                sync.Mutex
	calls             int
	failWhileObserved bool
}

func (m *repetitionLoopModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	m.mu.Lock()
	m.calls++
	observed := types.RepetitionObserverFrom(ctx) != nil
	m.mu.Unlock()

	if m.failWhileObserved && observed {
		return nil, &types.ModelRepetitionLoopError{Detection: types.RepetitionLoopDetection{
			Kind:             types.RepetitionKindCompressibleTail,
			Stream:           types.RepetitionStreamText,
			CompressionRatio: 0.01,
			GeneratedChars:   5000,
			UnitPreview:      "Go. Emit. Now.",
		}}
	}
	return &ModelStepResponse{Text: "正常完成"}, nil
}

func (m *repetitionLoopModel) counts() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

func TestTurnLoop_ModelRepetitionLoop_ResendsAndRecovers(t *testing.T) {
	m := &repetitionLoopModel{failWhileObserved: true}
	sink := newCaptureSink()
	ctx := types.WithTurnSink(context.Background(), sink)
	tl := NewTurnLoop(tools.NewRegistry(), m, TurnLoopOptions{MaxSteps: 20, SystemPrompt: "sys"})

	history, err := tl.ExecuteTurn(ctx, "hello", nil)
	if err != nil {
		t.Fatalf("重复循环应被重发恢复: %v", err)
	}
	if got := m.counts(); got != 3 {
		t.Fatalf("模型调用次数 = %d, want 3（2 次重复 + 1 次成功）", got)
	}
	// 半截输出不能留在历史里。
	for _, msg := range history {
		if msg.Role == types.RoleAssistant && strings.Contains(msg.Content.PlainText(), "Go. Emit. Now.") {
			t.Fatalf("重复循环的半截输出被写进了历史: %q", msg.Content.PlainText())
		}
	}
	if got := sink.countOf(types.EventModelAnomalyWarning); got != 2 {
		t.Fatalf("model.anomaly_warning 事件数 = %d, want 2", got)
	}
	var counts []int
	for _, ev := range sink.events() {
		if ev.Kind != types.EventModelAnomalyWarning {
			continue
		}
		var p types.ModelAnomalyWarningPayload
		if err := ev.DecodePayload(&p); err != nil {
			t.Fatalf("解析 payload 失败: %v", err)
		}
		if p.Category != "repetition_loop" {
			t.Fatalf("category = %q", p.Category)
		}
		if p.WarningInjected {
			t.Fatalf("repetition_loop 不应注入提醒")
		}
		counts = append(counts, p.ObservedCount)
	}
	if len(counts) != 2 || counts[0] != 1 || counts[1] != 2 {
		t.Fatalf("ObservedCount 序列 = %v, want [1 2]", counts)
	}
	if got := sink.countOf(types.EventStreamDiscarded); got != 2 {
		t.Fatalf("stream.discarded 事件数 = %d, want 2", got)
	}
}

// streamingRepeatModel 走真实的观测器链路：通过 ctx 里的 observer 喂重复文本，
// 命中后返回错误——验证 model 层接入与 loop 的恢复链路能对上。
type streamingRepeatModel struct{}

func (m *streamingRepeatModel) Chat(ctx context.Context, _ []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	observer := types.RepetitionObserverFrom(ctx)
	if observer == nil {
		return &ModelStepResponse{Text: "正常完成"}, nil
	}
	for i := 0; i < 600; i++ {
		if err := observer.ObserveTextDelta("Go. Emit. Now. "); err != nil {
			return nil, err
		}
	}
	return &ModelStepResponse{Text: "正常完成"}, nil
}

func TestTurnLoop_ModelRepetitionLoop_RealObserverChain(t *testing.T) {
	sink := newCaptureSink()
	ctx := types.WithTurnSink(context.Background(), sink)
	tl := NewTurnLoop(tools.NewRegistry(), &streamingRepeatModel{}, TurnLoopOptions{MaxSteps: 20})

	if _, err := tl.ExecuteTurn(ctx, "hello", nil); err != nil {
		t.Fatalf("真实观测器链路应被恢复: %v", err)
	}
	if got := sink.countOf(types.EventModelAnomalyWarning); got != 2 {
		t.Fatalf("异常事件数 = %d, want 2", got)
	}
}

func TestTurnLoop_ModelRepetitionLoop_BudgetResetAfterSuccess(t *testing.T) {
	// 一次成功（无工具调用）后预算清零：下一轮同样能重发两次。
	m := &repetitionLoopModel{failWhileObserved: true}
	tl := NewTurnLoop(tools.NewRegistry(), m, TurnLoopOptions{MaxSteps: 20})

	for i := 0; i < 2; i++ {
		if _, err := tl.ExecuteTurn(context.Background(), "hello", nil); err != nil {
			t.Fatalf("第 %d 轮应重发恢复: %v", i+1, err)
		}
	}
	if got := m.counts(); got != 6 {
		t.Fatalf("两轮各 3 次调用，实际 %d", got)
	}
}
