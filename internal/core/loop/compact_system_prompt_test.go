package loop

// compact_system_prompt_test.go：压缩之后系统提示词必须仍然注入。
//
// 回归的真实现象：长会话压缩一次后，模型请求里只剩「摘要 + 保留段」，
// 基础提示词、AGENTS.md、Memory 说明与 MEMORY.md 索引、技能清单全部消失，
// 而且不会自愈——TurnLoop 用 history[0] 的 role 判断系统提示词是否已装配，
// 摘要（system 角色）让它恒为真。
//
// 修法：摘要以带 CompactSummary 标记的 system 消息承载（Anthropic 只接受
// 顶层 system），hasSystem 判定跳过它，于是每轮仍会重新装配真正的提示词。

import (
	"context"
	"strings"
	"testing"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

const probeSystemPrompt = "BASE SYSTEM PROMPT"

// 「上一轮已经压过一次」的会话：history 以摘要 system 消息开头。
func TestTurnLoop_SystemPromptInjectedAfterCompaction(t *testing.T) {
	var seen []types.ModelMessage
	client := &capturingClient{onChat: func(msgs []types.ModelMessage) { seen = msgs }}
	l := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{
		MaxSteps:     2,
		SystemPrompt: probeSystemPrompt,
		BudgetOpts:   corecontext.BudgetOptions{MaxTokens: 100000},
	})

	summary := types.NewCompactSummaryMessage("earlier work")
	history := []types.ModelMessage{
		summary,
		{ID: "p1", Role: types.RoleUser, Content: types.NewTextContent("earlier question")},
		{ID: "p2", Role: types.RoleAssistant, Content: types.NewTextContent("earlier answer")},
	}
	if _, err := l.ExecuteTurn(context.Background(), "next question", history); err != nil {
		t.Fatalf("turn: %v", err)
	}

	if len(seen) == 0 {
		t.Fatalf("model was never called")
	}
	// 摘要仍在，但真正的系统提示词也必须出现。
	var hasSummary, hasSystemPrompt bool
	for _, m := range seen {
		if m.Role != types.RoleSystem {
			continue
		}
		if m.CompactSummary {
			hasSummary = true
			continue
		}
		if strings.Contains(m.Content.Text, probeSystemPrompt) {
			hasSystemPrompt = true
		}
	}
	if !hasSummary {
		t.Fatalf("compaction summary lost from request: %+v", seen)
	}
	if !hasSystemPrompt {
		t.Fatalf("system prompt not re-injected after compaction: %+v", seen)
	}
}

// 压缩摘要必须排在系统提示词之前：摘要是「更早的对话」，指令要比它更靠近请求尾部。
func TestTurnLoop_SystemPromptFollowsSummary(t *testing.T) {
	var seen []types.ModelMessage
	client := &capturingClient{onChat: func(msgs []types.ModelMessage) { seen = msgs }}
	l := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{
		MaxSteps:     2,
		SystemPrompt: probeSystemPrompt,
		BudgetOpts:   corecontext.BudgetOptions{MaxTokens: 100000},
	})
	history := []types.ModelMessage{
		types.NewCompactSummaryMessage("earlier work"),
		{ID: "p1", Role: types.RoleUser, Content: types.NewTextContent("earlier question")},
		{ID: "p2", Role: types.RoleAssistant, Content: types.NewTextContent("earlier answer")},
	}
	if _, err := l.ExecuteTurn(context.Background(), "next question", history); err != nil {
		t.Fatalf("turn: %v", err)
	}
	summaryIdx, promptIdx := -1, -1
	for i, m := range seen {
		if m.Role != types.RoleSystem {
			continue
		}
		if m.CompactSummary {
			summaryIdx = i
			continue
		}
		if strings.Contains(m.Content.Text, probeSystemPrompt) && promptIdx < 0 {
			promptIdx = i
		}
	}
	if summaryIdx < 0 || promptIdx < 0 {
		t.Fatalf("missing summary(%d) or prompt(%d): %+v", summaryIdx, promptIdx, seen)
	}
	if promptIdx <= summaryIdx {
		t.Fatalf("system prompt at %d must follow summary at %d", promptIdx, summaryIdx)
	}
}

// 同一轮内再次触发压缩时，摘要不能把系统提示词替换掉。
func TestTurnLoop_AutoCompactKeepsSystemPrompt(t *testing.T) {
	var seen []types.ModelMessage
	client := &capturingClient{onChat: func(msgs []types.ModelMessage) { seen = msgs }}
	l := NewTurnLoop(tools.NewRegistry(), client, TurnLoopOptions{
		MaxSteps:     2,
		SystemPrompt: probeSystemPrompt,
		BudgetOpts:   corecontext.BudgetOptions{MaxTokens: 200, KeepRecentGroups: 1},
		Summarizer:   &fixedSummarizer{out: "<summary>condensed</summary>"},
	})
	history := []types.ModelMessage{
		{ID: "u0", Role: types.RoleUser, Content: types.NewTextContent(strings.Repeat("x", 600))},
		{ID: "a0", Role: types.RoleAssistant, Content: types.NewTextContent("a0")},
		{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent(strings.Repeat("y", 600))},
		{ID: "a1", Role: types.RoleAssistant, Content: types.NewTextContent("a1")},
	}
	if _, err := l.ExecuteTurn(context.Background(), "CURRENT QUESTION", history); err != nil {
		t.Fatalf("turn: %v", err)
	}
	if b := l.TurnCompactBoundary(); b == nil {
		t.Fatalf("expected auto compaction to happen")
	}
	hasPrompt := false
	for _, m := range seen {
		if m.Role == types.RoleSystem && !m.CompactSummary && strings.Contains(m.Content.Text, probeSystemPrompt) {
			hasPrompt = true
		}
	}
	if !hasPrompt {
		t.Fatalf("system prompt lost after auto compaction: %+v", seen)
	}
}
