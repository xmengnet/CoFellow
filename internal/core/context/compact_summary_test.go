package context

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

type fakeSummarizer struct {
	out string
	err error
	got []types.ModelMessage
	// instructions 记录 /compact 传入的自定义摘要要求，供透传链路断言。
	instructions string
}

func (f *fakeSummarizer) Summarize(_ context.Context, messages []types.ModelMessage, instructions string) (string, error) {
	f.got = messages
	f.instructions = instructions
	return f.out, f.err
}

func buildHistory(rounds int) []types.ModelMessage {
	out := []types.ModelMessage{{Role: types.RoleSystem, Content: types.NewTextContent("sys")}}
	for i := 0; i < rounds; i++ {
		out = append(out,
			types.ModelMessage{ID: fmt.Sprintf("u%d", i), Role: types.RoleUser, Content: types.NewTextContent(fmt.Sprintf("q%d", i))},
			types.ModelMessage{ID: fmt.Sprintf("a%d", i), Role: types.RoleAssistant, Content: types.NewTextContent(fmt.Sprintf("a%d", i))},
		)
	}
	return out
}

func TestCompactWithSummaryKeepsPrefixAndTail(t *testing.T) {
	history := buildHistory(4)
	sum := &fakeSummarizer{out: "<analysis>x</analysis><summary>did work</summary>"}
	got, boundary, err := CompactWithSummary(context.Background(), history, BudgetOptions{KeepRecentGroups: 1}, sum, "auto", "")
	if err != nil {
		t.Fatalf("compact: %v", err)
	}
	if !strings.Contains(boundary.Summary, "did work") || strings.Contains(boundary.Summary, "analysis") {
		t.Fatalf("summary not cleaned: %q", boundary.Summary)
	}
	// 按 assistant 起始分组：一组 = assistant + 其后内容，直到下一条 assistant。
	// buildHistory(4) 的正文分组是 [u0] [a0 u1] [a1 u2] [a2 u3] [a3]，
	// 保留最后 1 组 = [a3]；system + summary + 这一组。
	if len(got) != 3 {
		t.Fatalf("projection len = %d, want 3: %+v", len(got), got)
	}
	if got[0].Content.Text != "sys" || got[1].Role != types.RoleSystem || got[2].Content.Text != "a3" {
		t.Fatalf("projection shape wrong: %+v", got)
	}
	if boundary.PreservedFromID != "a3" || boundary.CoverFromID != "u0" || boundary.CoverToID != "u3" {
		t.Fatalf("boundary ids wrong: %+v", boundary)
	}
	// 摘要输入包含 system 与保留段之前的全部内容（最后一条是 u3 的提问正文）
	if len(sum.got) == 0 || sum.got[len(sum.got)-1].Content.Text != "q3" {
		t.Fatalf("summarizer input should stop before preserved tail: %+v", sum.got)
	}
}

func TestCompactWithSummaryRejectsEmptyAndError(t *testing.T) {
	history := buildHistory(3)
	if _, _, err := CompactWithSummary(context.Background(), history, BudgetOptions{}, &fakeSummarizer{out: "  "}, "auto", ""); err == nil {
		t.Fatalf("empty summary must fail")
	}
	if _, _, err := CompactWithSummary(context.Background(), history, BudgetOptions{}, &fakeSummarizer{err: errors.New("boom")}, "auto", ""); err == nil {
		t.Fatalf("summarizer error must surface")
	}
}

func TestCompactWithSummaryNeedsEnoughHistory(t *testing.T) {
	history := []types.ModelMessage{{Role: types.RoleUser, Content: types.NewTextContent("only one")}}
	if _, _, err := CompactWithSummary(context.Background(), history, BudgetOptions{}, &fakeSummarizer{out: "x"}, "auto", ""); err == nil {
		t.Fatalf("single message history must not compact")
	}
}

func TestCompactWithSummaryDoesNotSplitToolBatch(t *testing.T) {
	history := []types.ModelMessage{
		{ID: "s0", Role: types.RoleSystem, Content: types.NewTextContent("sys")},
		{ID: "u1", Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{ID: "a1", Role: types.RoleAssistant, ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "read"}, {ID: "c2", Name: "read"}}},
		{ID: "t1", Role: types.RoleTool, ToolCallID: "c1", Content: types.NewTextContent("out1")},
		{ID: "t2", Role: types.RoleTool, ToolCallID: "c2", Content: types.NewTextContent("out2")},
		{ID: "u2", Role: types.RoleUser, Content: types.NewTextContent("q2")},
		{ID: "a2", Role: types.RoleAssistant, Content: types.NewTextContent("done")},
	}
	got, _, err := CompactWithSummary(context.Background(), history, BudgetOptions{KeepRecentGroups: 1}, &fakeSummarizer{out: "s"}, "auto", "")
	if err != nil {
		t.Fatalf("compact: %v", err)
	}
	// 保留最后一组必须同时含 u2/a2；被总结段含 a1 的两个 tool 结果，不被拆开。
	pending := map[string]bool{}
	for _, m := range got {
		for _, c := range m.ToolCalls {
			pending[c.ID] = true
		}
		if m.Role == types.RoleTool {
			delete(pending, m.ToolCallID)
		}
	}
	if len(pending) != 0 {
		t.Fatalf("dangling tool calls after compact: %+v", pending)
	}
}
