package context

import (
	"liyp.cc/cofellow/internal/core/types"
	"strings"
	"testing"
)

func TestMicrocompact_PreservesInvariantsAndClearsOldResults(t *testing.T) {
	// 构造多轮会话：包含 4 个工具调用与结果
	longOldOutput1 := strings.Repeat("Long log line 1\n", 500)
	longOldOutput2 := strings.Repeat("Long log line 2\n", 500)
	recentOutput3 := "Recent short tool output"
	recentOutput4 := "Latest tool output"

	messages := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "Step 1"}},
		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{ID: "call_1", Name: "read"}}},
		{Role: types.RoleTool, ToolCallID: "call_1", Content: types.ModelMessageContent{IsText: true, Text: longOldOutput1}},

		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{ID: "call_2", Name: "bash"}}},
		{Role: types.RoleTool, ToolCallID: "call_2", Content: types.ModelMessageContent{IsText: true, Text: longOldOutput2}},

		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{ID: "call_3", Name: "read"}}},
		{Role: types.RoleTool, ToolCallID: "call_3", Content: types.ModelMessageContent{IsText: true, Text: recentOutput3}},

		{Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{ID: "call_4", Name: "edit"}}},
		{Role: types.RoleTool, ToolCallID: "call_4", Content: types.ModelMessageContent{IsText: true, Text: recentOutput4}},
	}

	initialTokens := EstimateTokens(messages)
	if initialTokens < 1000 {
		t.Fatalf("expected high initial tokens, got %d", initialTokens)
	}

	// 触发微压缩：最大预算设为 500 Token，保留最近 2 个工具结果
	opts := BudgetOptions{
		MaxTokens:           500,
		KeepRecentToolTurns: 2,
	}

	compacted, modified := Microcompact(messages, opts)
	if !modified {
		t.Fatalf("expected microcompact to trigger modification")
	}

	// 验证 1: 早期工具输出已被清除
	if compacted[2].Content.Text != ClearedToolResultMarker {
		t.Fatalf("expected tool 1 output to be cleared, got: %s", compacted[2].Content.Text[:30])
	}
	if compacted[4].Content.Text != ClearedToolResultMarker {
		t.Fatalf("expected tool 2 output to be cleared, got: %s", compacted[4].Content.Text[:30])
	}

	// 验证 2: 最近保留窗口内的工具输出完好无损
	if compacted[6].Content.Text != recentOutput3 {
		t.Fatalf("expected tool 3 output to be preserved, got: %s", compacted[6].Content.Text)
	}
	if compacted[8].Content.Text != recentOutput4 {
		t.Fatalf("expected tool 4 output to be preserved, got: %s", compacted[8].Content.Text)
	}

	// 验证 3: 铁律不变式 —— ToolCallID 绝对完好保留
	if compacted[2].ToolCallID != "call_1" || compacted[4].ToolCallID != "call_2" {
		t.Fatalf("ToolCallID corrupted during microcompact")
	}

	compactedTokens := EstimateTokens(compacted)
	if compactedTokens >= initialTokens {
		t.Fatalf("tokens not reduced after microcompact: before=%d, after=%d", initialTokens, compactedTokens)
	}
}

func TestAssembleSystemPrompt(t *testing.T) {
	base := "You are CoFellow, a helpful AI coding partner."
	ws := "/workspace/my-project"
	memories := "<system-reminder>\nUser prefers pure Go\n</system-reminder>"

	msg := AssembleSystemPrompt(base, ws, memories)
	if msg.Role != types.RoleSystem {
		t.Fatalf("expected role system, got %s", msg.Role)
	}
	text := msg.Content.Text
	if !strings.Contains(text, base) || !strings.Contains(text, ws) || !strings.Contains(text, "User prefers pure Go") {
		t.Fatalf("assembled prompt missing expected components: %s", text)
	}
}

func TestEnforceBudget_SlidingWindowTruncation(t *testing.T) {
	sys := types.ModelMessage{Role: types.RoleSystem, Content: types.ModelMessageContent{IsText: true, Text: "System instructions"}}
	m1 := types.ModelMessage{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: strings.Repeat("Long historical user query\n", 50)}}
	m2 := types.ModelMessage{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: strings.Repeat("Long assistant response\n", 50)}}
	m3 := types.ModelMessage{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: strings.Repeat("Another query\n", 50)}}
	m4 := types.ModelMessage{Role: types.RoleAssistant, Content: types.ModelMessageContent{IsText: true, Text: "Recent response"}}
	m5 := types.ModelMessage{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "Active turn prompt"}}

	messages := []types.ModelMessage{sys, m1, m2, m3, m4, m5}

	opts := BudgetOptions{
		MaxTokens:           150,
		KeepRecentToolTurns: 1,
	}

	result, modified := EnforceBudget(messages, opts)
	if !modified {
		t.Fatalf("expected budget truncation")
	}

	// 验证系统提示词保留在第 0 位
	if result[0].Role != types.RoleSystem || result[0].Content.Text != "System instructions" {
		t.Fatalf("system message not preserved: %+v", result[0])
	}

	// 验证插入了预算截断通知
	if !strings.Contains(result[1].Content.Text, "truncated") {
		t.Fatalf("truncation notice missing: %s", result[1].Content.Text)
	}

	// 验证活跃的最新一条还在
	lastMsg := result[len(result)-1]
	if lastMsg.Content.Text != "Active turn prompt" {
		t.Fatalf("active user prompt missing from tail: %+v", lastMsg)
	}
}

// TestLoopGuard_RemindsInsteadOfTripping 重复调用只提醒、不熔断。
//
// 原版语义（model-anomaly-fallbacks.md §四）：重复工具调用是 loop 信号，
// 但「只给模型警告，不因为重复本身硬停」。阈值处提醒一次，之后同一 streak
// 不再重复提醒（否则每步都往上下文塞同样的警告）。
func TestLoopGuard_RemindsInsteadOfTripping(t *testing.T) {
	guard := NewLoopGuard(3)

	tc := types.ModelToolCall{
		ID:    "call_repeat_1",
		Name:  "read",
		Input: []byte(`{"file_path":"missing.txt"}`),
	}

	// 第 1、2 次：还不够阈值，不提醒。
	for i := 1; i <= 2; i++ {
		if reason := guard.RecordAndCheck([]types.ModelToolCall{tc}); reason != "" {
			t.Fatalf("call %d should not warn yet, got %q", i, reason)
		}
	}

	// 第 3 次命中阈值 -> 提醒一次。
	reason := guard.RecordAndCheck([]types.ModelToolCall{tc})
	if reason == "" {
		t.Fatalf("expected a reminder on the 3rd identical call")
	}
	if !strings.Contains(reason, "read") {
		t.Fatalf("reminder should name the tool, got: %s", reason)
	}

	// 第 4 次同一个 streak：不重复提醒。
	if reason := guard.RecordAndCheck([]types.ModelToolCall{tc}); reason != "" {
		t.Fatalf("same streak must not warn twice, got %q", reason)
	}

	// 换成不同参数后重新计数，再次达到阈值仍能提醒（新 streak）。
	other := types.ModelToolCall{ID: "call_repeat_2", Name: "read", Input: []byte(`{"file_path":"other.txt"}`)}
	guard.RecordAndCheck([]types.ModelToolCall{other}) // 打断 streak
	for i := 1; i <= 2; i++ {
		if reason := guard.RecordAndCheck([]types.ModelToolCall{tc}); reason != "" {
			t.Fatalf("new streak call %d should not warn yet, got %q", i, reason)
		}
	}
	if reason := guard.RecordAndCheck([]types.ModelToolCall{tc}); reason == "" {
		t.Fatalf("a fresh streak reaching the threshold must warn again")
	}
}
