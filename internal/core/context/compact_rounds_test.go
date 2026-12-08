package context

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 尾部 synthetic 公告（日期/项目指令/技能/召回）是宿主注入的上下文，
// 不是用户提问。分组若按「user 起始」，公告会独占最后一组，
// 于是「保留最近 1 组」保住的是公告、当前用户提问反而被摘要吸收。
//
// 原版按 assistant 起始分组（compact/rounds.ts），保留的是
// 「最近一条 assistant + 其后的工具结果 + 当前提问」，语义正确。
func TestCompactWithSummaryKeepsCurrentQuestionWithSyntheticNotice(t *testing.T) {
	history := []types.ModelMessage{
		{ID: "sys", Role: types.RoleSystem, Content: types.NewTextContent("sys")},
		{ID: "u0", Role: types.RoleUser, Content: types.NewTextContent("q0")},
		{ID: "a0", Role: types.RoleAssistant, Content: types.NewTextContent("a0")},
		{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent("CURRENT QUESTION")},
		{ID: "ann", Role: types.RoleUser, Synthetic: true, Content: types.NewTextContent("[System Note: The current date is 2026-12-08.]")},
	}
	sum := &fakeSummarizer{out: "<summary>s</summary>"}
	projected, boundary, err := CompactWithSummary(context.Background(), history,
		BudgetOptions{KeepRecentGroups: 1}, sum, "auto", "")
	if err != nil {
		t.Fatalf("compact: %v", err)
	}

	if !projectedHasText(projected, "CURRENT QUESTION") {
		t.Fatalf("current user question was summarized away: %+v", textsOf(projected))
	}
	if boundary.PreservedFromID != "a0" {
		t.Fatalf("preserved segment should start at the last assistant, got %q", boundary.PreservedFromID)
	}
	// 当前提问不能进摘要输入：那会让摘要误以为用户在要求设置日期。
	if summarizerSaw(sum.got, "CURRENT QUESTION") {
		t.Fatalf("current question leaked into summarizer input: %+v", textsOf(sum.got))
	}
}

// 保留段必须始终以 assistant 起始：以 user 起始说明分组把
// 「工具现场」和「当前提问」切开了，模型会丢掉最近一次执行的证据。
func TestCompactWithSummaryPreservedSegmentStartsAtAssistant(t *testing.T) {
	history := []types.ModelMessage{
		{ID: "sys", Role: types.RoleSystem, Content: types.NewTextContent("sys")},
		{ID: "u0", Role: types.RoleUser, Content: types.NewTextContent("q0")},
		{ID: "a0", Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "read"}}},
		{ID: "t0", Role: types.RoleTool, ToolCallID: "c1", Content: types.NewTextContent("file body")},
		{ID: "a1", Role: types.RoleAssistant, Content: types.NewTextContent("reviewed")},
		{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent("CURRENT QUESTION")},
	}
	sum := &fakeSummarizer{out: "<summary>s</summary>"}
	projected, boundary, err := CompactWithSummary(context.Background(), history,
		BudgetOptions{KeepRecentGroups: 1}, sum, "auto", "")
	if err != nil {
		t.Fatalf("compact: %v", err)
	}
	first := firstRoleOf(projected, boundary.PreservedFromID)
	if first != types.RoleAssistant {
		t.Fatalf("preserved segment starts with %q, want assistant: %+v", first, textsOf(projected))
	}
	// 当前提问必须跟着它所属的 assistant 一起留在保留段里。
	if !projectedHasText(projected, "CURRENT QUESTION") || !projectedHasText(projected, "reviewed") {
		t.Fatalf("last assistant round missing from preserved segment: %+v", textsOf(projected))
	}

	// 保留 2 组时，最近一次工具现场必须整组留下，不能被切在 tool 结果中间。
	sum2 := &fakeSummarizer{out: "<summary>s</summary>"}
	projected2, _, err := CompactWithSummary(context.Background(), history,
		BudgetOptions{KeepRecentGroups: 2}, sum2, "auto", "")
	if err != nil {
		t.Fatalf("compact keep 2: %v", err)
	}
	if !projectedHasText(projected2, "file body") {
		t.Fatalf("tool result dropped when preserving two groups: %+v", textsOf(projected2))
	}
}

// 没有任何 assistant 的历史不能被总结：压缩的目标是「把做过的事
// 折成摘要」，纯用户消息既没有可总结的结论，也很可能只是刚开场。
func TestCompactWithSummaryRejectsHistoryWithoutAssistant(t *testing.T) {
	history := []types.ModelMessage{
		{ID: "sys", Role: types.RoleSystem, Content: types.NewTextContent("sys")},
		{ID: "u0", Role: types.RoleUser, Content: types.NewTextContent("q0")},
		{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent("q1")},
	}
	if _, _, err := CompactWithSummary(context.Background(), history,
		BudgetOptions{KeepRecentGroups: 1}, &fakeSummarizer{out: "s"}, "auto", ""); err == nil {
		t.Fatalf("history without assistant must not compact")
	}
}

func textsOf(messages []types.ModelMessage) []string {
	out := make([]string, 0, len(messages))
	for _, m := range messages {
		out = append(out, string(m.Role)+":"+m.Content.Text)
	}
	return out
}

func projectedHasText(messages []types.ModelMessage, want string) bool {
	for _, m := range messages {
		if strings.Contains(m.Content.Text, want) {
			return true
		}
	}
	return false
}

func summarizerSaw(messages []types.ModelMessage, want string) bool {
	return projectedHasText(messages, want)
}

func firstRoleOf(messages []types.ModelMessage, id string) types.RoleType {
	if id == "" {
		return ""
	}
	for _, m := range messages {
		if m.ID == id {
			return m.Role
		}
	}
	return ""
}
