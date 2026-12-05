package model

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

func testHistoryMessage(role types.RoleType, text string) types.ModelMessage {
	return types.ModelMessage{Role: role, Content: types.NewTextContent(text)}
}

func testToolCallAssistant(reasoning, callID string) types.ModelMessage {
	return types.ModelMessage{
		Role:      types.RoleAssistant,
		Content:   types.NewTextContent(""),
		Reasoning: reasoning,
		ToolCalls: []types.ModelToolCall{{ID: callID, Name: "read", Input: []byte(`{}`)}},
	}
}

func testToolResult(callID string) types.ModelMessage {
	return types.ModelMessage{
		Role:       types.RoleTool,
		ToolCallID: callID,
		Content:    types.NewTextContent("ok"),
	}
}

// 失败轮的半轮 assistant 只用于 UI 回看：请求投影必须把它和它的
// tool result 一起丢掉，不能留下无主工具结果。
func TestProjectHistory_DropsIncompleteAssistantAndToolResults(t *testing.T) {
	cfg := Config{Model: "deepseek-v4.1-flash"}
	incomplete := testToolCallAssistant("half thought", "c1")
	incomplete.Incomplete = true
	messages := []types.ModelMessage{
		testHistoryMessage(types.RoleUser, "q1"),
		incomplete,
		testToolResult("c1"),
		testHistoryMessage(types.RoleUser, "q2"),
	}

	got := projectHistoryMessages(messages, cfg)
	if len(got) != 2 {
		t.Fatalf("projected length = %d, want 2: %+v", len(got), got)
	}
	for _, m := range got {
		if m.Role == types.RoleAssistant || m.Role == types.RoleTool {
			t.Fatalf("incomplete assistant/tool result survived projection: %+v", m)
		}
	}
}

// 空正文、无 tool call 的纯 reasoning 消息对模型没有信息量，必须丢弃。
func TestProjectHistory_DropsReasoningOnlyBlank(t *testing.T) {
	cfg := Config{Model: "deepseek-v4.1-flash"}
	messages := []types.ModelMessage{
		testHistoryMessage(types.RoleUser, "q1"),
		{Role: types.RoleAssistant, Content: types.NewTextContent(""), Reasoning: "only thought"},
		testHistoryMessage(types.RoleUser, "q2"),
	}

	got := projectHistoryMessages(messages, cfg)
	if len(got) != 2 {
		t.Fatalf("projected length = %d, want 2: %+v", len(got), got)
	}
}

// DeepSeek V4 只回放当前轮 tool-call 的 reasoning；上一轮即使也有
// tool call，也不再回放。
func TestProjectHistory_CurrentTurnOnly(t *testing.T) {
	cfg := Config{Model: "deepseek-v4.1-flash"}
	messages := []types.ModelMessage{
		testHistoryMessage(types.RoleUser, "q1"),
		testToolCallAssistant("old thought", "c1"),
		testToolResult("c1"),
		testHistoryMessage(types.RoleAssistant, "done"),
		testHistoryMessage(types.RoleUser, "q2"),
		testToolCallAssistant("new thought", "c2"),
		testToolResult("c2"),
	}

	got := projectHistoryMessages(messages, cfg)
	var oldReasoning, newReasoning string
	for _, m := range got {
		if m.Role != types.RoleAssistant {
			continue
		}
		switch {
		case len(m.ToolCalls) > 0 && m.ToolCalls[0].ID == "c1":
			oldReasoning = m.Reasoning
		case len(m.ToolCalls) > 0 && m.ToolCalls[0].ID == "c2":
			newReasoning = m.Reasoning
		}
	}
	if oldReasoning != "" {
		t.Fatalf("previous turn reasoning replayed: %q", oldReasoning)
	}
	if newReasoning != "new thought" {
		t.Fatalf("current turn reasoning missing: %q", newReasoning)
	}
}

// 换模型后不再回放旧模型产生的 reasoning。
func TestProjectHistory_DropsCrossModelReasoning(t *testing.T) {
	cfg := Config{ProviderID: "magpie", Model: "deepseek-v4.1-flash"}
	assistant := testToolCallAssistant("glm thought", "c1")
	assistant.ProviderID = "other"
	assistant.ModelID = "glm-5"
	messages := []types.ModelMessage{
		testHistoryMessage(types.RoleUser, "q"),
		assistant,
		testToolResult("c1"),
	}

	got := projectHistoryMessages(messages, cfg)
	for _, m := range got {
		if m.Role == types.RoleAssistant && m.Reasoning != "" {
			t.Fatalf("cross-model reasoning replayed: %+v", m)
		}
	}
}

// tool-round 模式只保留最后一个 tool-call assistant 的 reasoning。
func TestProjectHistory_ToolRoundKeepsOnlyLast(t *testing.T) {
	cfg := Config{Model: "deepseek-v4.1-flash", ReasoningReplay: string(ReasoningReplayToolRound)}
	messages := []types.ModelMessage{
		testHistoryMessage(types.RoleUser, "q"),
		testToolCallAssistant("first thought", "c1"),
		testToolResult("c1"),
		testToolCallAssistant("second thought", "c2"),
		testToolResult("c2"),
	}

	got := projectHistoryMessages(messages, cfg)
	var first, second string
	for _, m := range got {
		if m.Role != types.RoleAssistant || len(m.ToolCalls) == 0 {
			continue
		}
		switch m.ToolCalls[0].ID {
		case "c1":
			first = m.Reasoning
		case "c2":
			second = m.Reasoning
		}
	}
	if first != "" {
		t.Fatalf("first tool round reasoning kept: %q", first)
	}
	if second != "second thought" {
		t.Fatalf("last tool round reasoning missing: %q", second)
	}
}

// 没有 user 消息的辅助调用保持旧语义：按当前轮处理，不误删 reasoning。
func TestProjectHistory_NoUserKeepsCurrentTurnReasoning(t *testing.T) {
	cfg := Config{Model: "deepseek-v4.1-flash"}
	messages := []types.ModelMessage{
		testToolCallAssistant("aux thought", "c1"),
		testToolResult("c1"),
	}

	got := projectHistoryMessages(messages, cfg)
	if len(got) == 0 || got[0].Reasoning != "aux thought" {
		t.Fatalf("no-user auxiliary history lost reasoning: %+v", got)
	}
}

// reasoning 总量超过预算时，从旧到新丢弃整条消息的 reasoning；
// 不截半截（半截推理比没有更糟）。
func TestProjectHistory_ReasoningBudget(t *testing.T) {
	cfg := Config{Model: "deepseek-v4.1-flash"}
	big := strings.Repeat("思", maxReplayedReasoningChars)
	messages := []types.ModelMessage{
		testHistoryMessage(types.RoleUser, "q"),
		testToolCallAssistant(big, "c1"),
		testToolResult("c1"),
		testToolCallAssistant(big, "c2"),
		testToolResult("c2"),
	}

	got := projectHistoryMessages(messages, cfg)
	var kept int
	for _, m := range got {
		if m.Role == types.RoleAssistant && m.Reasoning != "" {
			kept++
		}
	}
	if kept != 1 {
		t.Fatalf("reasoning budget kept %d messages, want 1", kept)
	}
}

// 投影不能修改调用方的 transcript。
func TestProjectHistory_DoesNotMutateInput(t *testing.T) {
	cfg := Config{Model: "deepseek-v4.1-flash"}
	messages := []types.ModelMessage{
		testHistoryMessage(types.RoleUser, "q1"),
		testToolCallAssistant("old thought", "c1"),
		testToolResult("c1"),
		testHistoryMessage(types.RoleUser, "q2"),
	}
	before := messages[1].Reasoning

	_ = projectHistoryMessages(messages, cfg)
	if messages[1].Reasoning != before {
		t.Fatalf("projection mutated input reasoning: %q -> %q", before, messages[1].Reasoning)
	}
}

// 只有 tool call、没有 tool result 的 assistant 是失败轮残留：
// 回放它会让模型看到一个永远等不到结果的调用，必须丢弃。
func TestProjectHistory_DropsDanglingToolCall(t *testing.T) {
	cfg := Config{Model: "deepseek-v4.1-flash"}
	messages := []types.ModelMessage{
		testHistoryMessage(types.RoleUser, "q"),
		testToolCallAssistant("dangling thought", "c1"),
	}

	got := projectHistoryMessages(messages, cfg)
	if len(got) != 1 || got[0].Role != types.RoleUser {
		t.Fatalf("dangling tool call survived projection: %+v", got)
	}
}
