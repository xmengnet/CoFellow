package loop

// manual_compact_instructions_test.go：/compact [instructions] 的语义。
//
// 对齐原版 ZCode 的 Manual 压缩（runtime/methods/compact.ts +
// compact/prompt.ts buildCompactPrompt）：
//   - 用户写的指令以 Additional Instructions 追加进摘要提示词；
//   - 手动压缩保留 0 组（连最后一段一起总结），因为用户的目的就是腾空上下文。
//
// 这两点此前都缺失：命令目录声明了 `/compact [instructions]`，
// 但参数被丢弃，且保留了 1 组（与自动压缩相同）。

import (
	"context"
	"strings"
	"testing"

	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

func TestCompactNow_PassesInstructionsToSummarizer(t *testing.T) {
	sum := &fixedSummarizer{out: "<summary>s</summary>"}
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		Summarizer: sum,
		BudgetOpts: corecontext.DefaultBudgetOptions(),
	})
	if _, _, err := l.CompactNow(context.Background(), historyOfRounds(3), "keep test output verbatim"); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if sum.lastInstructions != "keep test output verbatim" {
		t.Fatalf("instructions not forwarded: %q", sum.lastInstructions)
	}
}

// 手动压缩必须把最后一段也总结掉（保留 0 组），否则「腾空上下文」的目标打折。
func TestCompactNow_SummarizesLastGroup(t *testing.T) {
	sum := &fixedSummarizer{out: "<summary>s</summary>"}
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		Summarizer: sum,
		BudgetOpts: corecontext.DefaultBudgetOptions(),
	})
	history := []types.ModelMessage{
		{ID: "u0", Role: types.RoleUser, Content: types.NewTextContent("q0")},
		{ID: "a0", Role: types.RoleAssistant, Content: types.NewTextContent("a0")},
		{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{ID: "a1", Role: types.RoleAssistant, Content: types.NewTextContent("LAST ANSWER")},
	}
	projected, boundary, err := l.CompactNow(context.Background(), history, "")
	if err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if boundary.PreservedFromID != "" {
		t.Fatalf("manual compaction must preserve 0 groups, got %q", boundary.PreservedFromID)
	}
	// 正文全部进摘要，投影只剩摘要一条。
	for _, m := range projected {
		if m.Role == types.RoleSystem && m.CompactSummary {
			continue
		}
		t.Fatalf("body message survived manual compaction: %+v", m)
	}
	// 最后一段必须出现在摘要输入里，否则「全部总结」是假的。
	if !summarizerSawMessages(sum.got, "LAST ANSWER") {
		t.Fatalf("last group not summarized: %+v", sum.got)
	}
}

// 自动压缩（阈值触发）不接受指令：用户不在场，规则应保持单一。
func TestAutoCompactHasNoInstructions(t *testing.T) {
	sum := &fixedSummarizer{out: "<summary>s</summary>"}
	l := NewTurnLoop(tools.NewRegistry(), &mockModelClient{}, TurnLoopOptions{
		MaxSteps:     2,
		SystemPrompt: "sys",
		BudgetOpts:   corecontext.BudgetOptions{MaxTokens: 200, KeepRecentGroups: 1},
		Summarizer:   sum,
	})
	history := []types.ModelMessage{
		{ID: "u0", Role: types.RoleUser, Content: types.NewTextContent(strings.Repeat("x", 600))},
		{ID: "a0", Role: types.RoleAssistant, Content: types.NewTextContent("a0")},
		{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent(strings.Repeat("y", 600))},
		{ID: "a1", Role: types.RoleAssistant, Content: types.NewTextContent("a1")},
	}
	if _, err := l.ExecuteTurn(context.Background(), "CURRENT", history); err != nil {
		t.Fatalf("turn: %v", err)
	}
	if l.TurnCompactBoundary() == nil {
		t.Fatalf("expected auto compaction")
	}
	if sum.lastInstructions != "" {
		t.Fatalf("auto compaction must not carry instructions, got %q", sum.lastInstructions)
	}
}

func summarizerSawMessages(messages []types.ModelMessage, want string) bool {
	for _, m := range messages {
		if strings.Contains(m.Content.Text, want) {
			return true
		}
	}
	return false
}
