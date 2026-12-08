package context

// 二次压缩：旧摘要必须被新摘要吸收，不能并列留两条。
//
// 摘要与系统提示词同为 system 角色（Anthropic 只接受顶层 system），
// 若不区分，压缩后的投影会变成「旧摘要 + 新摘要 + 保留段」，
// 模型读到两份互相独立的历史叙述，且 token 持续膨胀。

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

func TestCompactWithSummaryAbsorbsPriorSummary(t *testing.T) {
	history := []types.ModelMessage{
		types.NewCompactSummaryMessage("FIRST SUMMARY"),
		{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{ID: "a1", Role: types.RoleAssistant, Content: types.NewTextContent("a1")},
		{ID: "u2", Role: types.RoleUser, Content: types.NewTextContent("q2")},
		{ID: "a2", Role: types.RoleAssistant, Content: types.NewTextContent("a2")},
		{ID: "u3", Role: types.RoleUser, Content: types.NewTextContent("CURRENT")},
	}
	sum := &fakeSummarizer{out: "<summary>SECOND SUMMARY</summary>"}
	projected, _, err := CompactWithSummary(context.Background(), history,
		BudgetOptions{KeepRecentGroups: 1}, sum, "auto", "")
	if err != nil {
		t.Fatalf("compact: %v", err)
	}

	summaries := 0
	for _, m := range projected {
		if m.CompactSummary {
			summaries++
		}
	}
	if summaries != 1 {
		t.Fatalf("projection has %d summary messages, want 1: %+v", summaries, projected)
	}
	// 旧摘要必须进入摘要模型输入（否则最早那段历史永久消失）。
	if !summarizerSaw(sum.got, "FIRST SUMMARY") {
		t.Fatalf("prior summary not folded into new summary input: %+v", textsOf(sum.got))
	}
	// 真正的系统提示词仍留在前缀最前面。
	if len(projected) == 0 || projected[0].Role != types.RoleSystem || !projected[0].CompactSummary {
		t.Fatalf("unexpected projection head: %+v", projected[0])
	}
}

// 系统提示词与旧摘要同时存在时：提示词留在前面，摘要被吸收。
func TestCompactWithSummaryKeepsPromptAndAbsorbsSummary(t *testing.T) {
	history := []types.ModelMessage{
		{ID: "sys", Role: types.RoleSystem, Content: types.NewTextContent("BASE PROMPT")},
		types.NewCompactSummaryMessage("FIRST SUMMARY"),
		{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{ID: "a1", Role: types.RoleAssistant, Content: types.NewTextContent("a1")},
		{ID: "u2", Role: types.RoleUser, Content: types.NewTextContent("q2")},
		{ID: "a2", Role: types.RoleAssistant, Content: types.NewTextContent("a2")},
		{ID: "u3", Role: types.RoleUser, Content: types.NewTextContent("CURRENT")},
	}
	sum := &fakeSummarizer{out: "<summary>SECOND</summary>"}
	projected, _, err := CompactWithSummary(context.Background(), history,
		BudgetOptions{KeepRecentGroups: 1}, sum, "auto", "")
	if err != nil {
		t.Fatalf("compact: %v", err)
	}
	if len(projected) < 2 {
		t.Fatalf("projection too short: %+v", projected)
	}
	if projected[0].Role != types.RoleSystem || projected[0].CompactSummary ||
		!strings.Contains(projected[0].Content.Text, "BASE PROMPT") {
		t.Fatalf("system prompt must stay first and unmarked: %+v", projected[0])
	}
	if !projected[1].CompactSummary {
		t.Fatalf("summary must follow the prompt: %+v", projected[1])
	}
	summaries := 0
	for _, m := range projected {
		if m.CompactSummary {
			summaries++
		}
	}
	if summaries != 1 {
		t.Fatalf("projection has %d summaries, want 1", summaries)
	}
}
