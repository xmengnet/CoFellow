package loop

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// recordingModel 记录每一次模型请求看到的历史，并可按脚本返回。
// 用于验证「提醒是否出现在下一步请求里」以及「出现了几次」。
type recordingModel struct {
	steps []*ModelStepResponse
	index int
	seen  [][]types.ModelMessage
	final string
}

func (m *recordingModel) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*ModelStepResponse, error) {
	cp := append([]types.ModelMessage(nil), messages...)
	m.seen = append(m.seen, cp)
	if m.index < len(m.steps) {
		step := m.steps[m.index]
		m.index++
		return step, nil
	}
	text := m.final
	if text == "" {
		text = "done"
	}
	return &ModelStepResponse{Text: text}, nil
}

// countReminders 统计某一步请求里出现了几条步数提醒。
func countReminders(msgs []types.ModelMessage, marker string) int {
	n := 0
	for _, m := range msgs {
		if strings.Contains(m.Content.PlainText(), marker) {
			n++
		}
	}
	return n
}

// TestReminderMessagesAreSynthetic 提醒只给模型看，不能渲染成用户气泡。
// 子代理终态落盘会把 history 全量写进子会话，缺少 Synthetic 时详情页会
// 出现一条伪造的 user 消息。
func TestReminderMessagesAreSynthetic(t *testing.T) {
	if msg := stepLimitReminderMessage(3, 2); !msg.Synthetic {
		t.Fatal("step limit reminder must be synthetic")
	}
	if msg := loopGuardReminderMessage("repeat"); !msg.Synthetic {
		t.Fatal("loop guard reminder must be synthetic")
	}
}

// TestHasStepLimitReminder 只认宿主注入的 synthetic 提醒：真实用户复述文案
// 不能阻止补插，已有提醒也不能被重复插入。
func TestHasStepLimitReminder(t *testing.T) {
	userCopy := types.ModelMessage{
		Role:    types.RoleUser,
		Content: types.NewTextContent("configured step reminder threshold"),
	}
	if hasStepLimitReminder([]types.ModelMessage{userCopy}) {
		t.Fatal("real user text must not count as a host reminder")
	}
	if !hasStepLimitReminder([]types.ModelMessage{stepLimitReminderMessage(3, 2)}) {
		t.Fatal("synthetic reminder must be detected")
	}
}

// TestTurnLoop_StepLimitWarnsOnceAndContinues 步数超过阈值不中断轮次：
// 只提醒一次，之后继续跑直到模型自然收口。
func TestTurnLoop_StepLimitWarnsOnceAndContinues(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(noopReadTool{})

	// 5 步都请求工具，第 6 步收口。MaxSteps=2 意味着第 3 步开始超过阈值。
	var steps []*ModelStepResponse
	for i := 0; i < 5; i++ {
		steps = append(steps, &ModelStepResponse{
			ToolCalls: []types.ModelToolCall{{
				ID:    "call_" + string(rune('a'+i)),
				Name:  "noop_read",
				Input: RawJSON(map[string]string{"file_path": "f" + string(rune('a'+i)) + ".txt"}),
			}},
		})
	}
	model := &recordingModel{steps: steps, final: "finished after warnings"}
	tl := NewTurnLoop(reg, model, TurnLoopOptions{MaxSteps: 2})

	history, err := tl.ExecuteTurn(context.Background(), "explore", nil)
	if err != nil {
		t.Fatalf("step limit must not fail the turn, got: %v", err)
	}
	if len(history) == 0 || !strings.Contains(history[len(history)-1].Content.PlainText(), "finished after warnings") {
		t.Fatalf("turn should finish naturally, got %+v", history[len(history)-1])
	}
	// 6 次请求：5 次工具 + 1 次收口。
	if len(model.seen) != 6 {
		t.Fatalf("expected 6 model requests, got %d", len(model.seen))
	}

	// 提醒一旦插入就留在本轮请求历史里（与压缩提示一致），
	// 因此断言「每条请求里最多一条」且「首次出现于越阈值的那一步」。
	firstSeenAt := -1
	for i, seen := range model.seen {
		n := countReminders(seen, stepLimitReminderMarker)
		if n > 1 {
			t.Fatalf("step %d carries %d reminders, want at most 1", i+1, n)
		}
		if n == 1 && firstSeenAt < 0 {
			firstSeenAt = i + 1
		}
	}
	if firstSeenAt != 3 {
		t.Fatalf("reminder should first appear at step 3 (first step past MaxSteps=2), got %d", firstSeenAt)
	}

	// 提醒只影响本轮请求历史，不能污染 transcript。
	for _, added := range tl.TurnAddedMessages() {
		if strings.Contains(added.Content.PlainText(), stepLimitReminderMarker) {
			t.Fatalf("reminder must not be persisted into transcript: %+v", added)
		}
	}
}

// TestTurnLoop_RepeatedToolCallWarnsWithoutFailing 连续相同调用只提醒不熔断。
func TestTurnLoop_RepeatedToolCallWarnsWithoutFailing(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(noopReadTool{})

	identical := types.ModelToolCall{
		ID:    "call_same",
		Name:  "noop_read",
		Input: RawJSON(map[string]string{"file_path": "same.txt"}),
	}
	model := &recordingModel{
		steps: []*ModelStepResponse{
			{ToolCalls: []types.ModelToolCall{identical}},
			{ToolCalls: []types.ModelToolCall{identical}},
			{ToolCalls: []types.ModelToolCall{identical}},
			{ToolCalls: []types.ModelToolCall{identical}},
			{ToolCalls: []types.ModelToolCall{identical}},
		},
		final: "recovered",
	}
	// MaxSteps 给足，单独验证重复调用提醒。
	tl := NewTurnLoop(reg, model, TurnLoopOptions{MaxSteps: 20})

	history, err := tl.ExecuteTurn(context.Background(), "loop", nil)
	if err != nil {
		t.Fatalf("repeated identical calls must not fail the turn, got: %v", err)
	}
	if len(history) == 0 || !strings.Contains(history[len(history)-1].Content.PlainText(), "recovered") {
		t.Fatalf("turn should finish naturally, got %+v", history[len(history)-1])
	}

	// 第 3 次重复时提醒一次；之后同一 streak 不再重复提醒。
	// 提醒插入后留在本轮请求历史里，因此断言「每条请求最多一条」+「首次出现于第 4 步」。
	firstSeenAt := -1
	for i, seen := range model.seen {
		n := countReminders(seen, "with the same input")
		if n > 1 {
			t.Fatalf("step %d carries %d repeated-call reminders, want at most 1", i+1, n)
		}
		if n == 1 && firstSeenAt < 0 {
			firstSeenAt = i + 1
		}
	}
	// 第 3 次重复发生在第 3 步工具批次，提醒在第 4 步请求前注入。
	if firstSeenAt != 4 {
		t.Fatalf("repeated-call reminder should first appear at step 4, got %d", firstSeenAt)
	}
}

// TestTurnLoop_StepLimitDoesNotBreakToolClosure 超阈值后仍是完整闭合的
// ToolCall/ToolResult 序列（铁律 2）。
func TestTurnLoop_StepLimitDoesNotBreakToolClosure(t *testing.T) {
	reg := tools.NewRegistry()
	_ = reg.Register(noopReadTool{})

	var steps []*ModelStepResponse
	for i := 0; i < 3; i++ {
		steps = append(steps, &ModelStepResponse{
			ToolCalls: []types.ModelToolCall{{
				ID:    "call_" + string(rune('a'+i)),
				Name:  "noop_read",
				Input: RawJSON(map[string]string{"file_path": "f" + string(rune('a'+i)) + ".txt"}),
			}},
		})
	}
	model := &recordingModel{steps: steps, final: "done"}
	tl := NewTurnLoop(reg, model, TurnLoopOptions{MaxSteps: 1})

	history, err := tl.ExecuteTurn(context.Background(), "explore", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	open := map[string]bool{}
	for _, m := range history {
		for _, tc := range m.ToolCalls {
			open[tc.ID] = true
		}
		if m.Role == types.RoleTool {
			if !open[m.ToolCallID] {
				t.Fatalf("tool result without matching call: %s", m.ToolCallID)
			}
			delete(open, m.ToolCallID)
		}
	}
	if len(open) != 0 {
		t.Fatalf("dangling tool calls remain: %v", open)
	}
}
