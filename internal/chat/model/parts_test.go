package model

import (
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// fakeItem 是 model.Parts 的最小实现：它模拟原生客户端的行模型——
// 只持有片段与派生缓存，不带任何 UI 框架。外壳的 ChatMessageItem 是另一个实现，
// 两者共用本包推导规则正是这个包存在的理由。
type fakeItem struct {
	parts     []MessagePart
	text      string
	reasoning string
	tools     []*ToolDisplayItem
}

func (f *fakeItem) PartsList() []MessagePart     { return f.parts }
func (f *fakeItem) SetPartsList(p []MessagePart) { f.parts = p }
func (f *fakeItem) SetDerived(t, r string, ts []*ToolDisplayItem) {
	f.text, f.reasoning, f.tools = t, r, ts
}

// TestPartsKeepArrivalOrder 钉住核心不变式：片段顺序 = 事件到达顺序。
//
// 这是整个包存在的理由。改造前三桶模型会把 思考→文本→工具 压成
// 固定输出顺序，用户看到的是一屏工具卡 + 全部文字挤在最后。
func TestPartsKeepArrivalOrder(t *testing.T) {
	m := &fakeItem{}
	AppendReasoning(m, "think-1")
	AppendText(m, "say-1")
	UpsertToolStart(m, "call-1", "Read", `{"path":"a"}`)
	UpsertToolEnd(m, "call-1", "Read", "ok", false)
	AppendText(m, "say-2")

	want := []PartKind{PartReasoning, PartText, PartTool, PartText}
	if len(m.parts) != len(want) {
		t.Fatalf("got %d parts, want %d: %+v", len(m.parts), len(want), m.parts)
	}
	for i, k := range want {
		if m.parts[i].Kind != k {
			t.Errorf("part %d = %s, want %s", i, m.parts[i].Kind, k)
		}
	}
}

// TestAppendMergesOnlyAdjacentSameKind 钉住「末尾同类才追加」的边界规则。
func TestAppendMergesOnlyAdjacentSameKind(t *testing.T) {
	m := &fakeItem{}
	AppendText(m, "a")
	AppendText(m, "b")
	if len(m.parts) != 1 || m.parts[0].Text != "ab" {
		t.Fatalf("adjacent text should merge: %+v", m.parts)
	}
	AppendReasoning(m, "r")
	AppendText(m, "c")
	if len(m.parts) != 3 {
		t.Fatalf("kind switch must start a new part: %+v", m.parts)
	}
	if m.parts[2].Text != "c" {
		t.Errorf("third part text = %q, want c", m.parts[2].Text)
	}
}

// TestRebuildDerivedProjectsParts 验证派生缓存只由片段决定。
func TestRebuildDerivedProjectsParts(t *testing.T) {
	m := &fakeItem{}
	AppendReasoning(m, "r1")
	AppendText(m, "t1")
	UpsertToolStart(m, "c1", "Bash", "{}")
	AppendText(m, "t2")
	RebuildDerived(m)

	if m.reasoning != "r1" {
		t.Errorf("reasoning = %q", m.reasoning)
	}
	if m.text != "t1\n\nt2" {
		t.Errorf("text = %q, want paragraphs joined", m.text)
	}
	if len(m.tools) != 1 || m.tools[0].ToolCallID != "c1" {
		t.Errorf("tools = %+v", m.tools)
	}
}

// TestReasoningStreamingEndsOnTransition 验证切换片段类型时前序思考被结算。
//
// 不结算的话，一个多段思考的轮次里所有前序思考会一直显示「正在思考」。
func TestReasoningStreamingEndsOnTransition(t *testing.T) {
	m := &fakeItem{}
	AppendReasoning(m, "r1")
	AppendText(m, "t1")

	if m.parts[0].Reasoning.Streaming {
		t.Error("reasoning still streaming after text arrived")
	}
	if m.parts[0].Reasoning.Duration <= 0 {
		t.Errorf("duration = %v, want a settled non-zero value", m.parts[0].Reasoning.Duration)
	}
	// 后到达的正文不受影响。
	if m.parts[1].Kind != PartText {
		t.Errorf("part 1 = %s", m.parts[1].Kind)
	}
}

// TestToolResultWithoutStartStillLands 验证中断兜底：start 没送到也不丢结果。
func TestToolResultWithoutStartStillLands(t *testing.T) {
	m := &fakeItem{}
	UpsertToolEnd(m, "c1", "Read", "output", false)
	if len(m.parts) != 1 {
		t.Fatalf("expected a synthesized tool part: %+v", m.parts)
	}
	tool := m.parts[0].Tool
	if tool.ToolCallID != "c1" || tool.Output != "output" || tool.State != types.ToolStateCompleted {
		t.Fatalf("tool = %+v", tool)
	}
}

// TestUpsertToolEndMarksFailure 验证失败态与成功态区分。
func TestUpsertToolEndMarksFailure(t *testing.T) {
	m := &fakeItem{}
	UpsertToolStart(m, "c1", "Bash", "{}")
	UpsertToolEnd(m, "c1", "Bash", "boom", true)
	if got := m.parts[0].Tool.State; got != types.ToolStateError {
		t.Errorf("state = %s, want error", got)
	}
}

// TestUpsertToolStartReusesPart 验证同一 callID 的 start 不新建片段。
func TestUpsertToolStartReusesPart(t *testing.T) {
	m := &fakeItem{}
	UpsertToolStart(m, "c1", "Read", "{}")
	UpsertToolStart(m, "c1", "Read", `{"path":"b"}`)
	if len(m.parts) != 1 {
		t.Fatalf("parts = %d, want 1", len(m.parts))
	}
	if m.parts[0].Tool.Input != `{"path":"b"}` {
		t.Errorf("input = %q, want the later input", m.parts[0].Tool.Input)
	}
}

// TestAppendMemoryRecallDoesNotAffectDerived 验证记忆行不进正文。
func TestAppendMemoryRecallDoesNotAffectDerived(t *testing.T) {
	m := &fakeItem{}
	AppendText(m, "answer")
	AppendMemoryRecall(m, []types.RecalledMemoryItem{{Filename: "a.md", Title: "A"}})
	RebuildDerived(m)

	if len(m.parts) != 2 || m.parts[1].Kind != PartMemoryRecall {
		t.Fatalf("parts = %+v", m.parts)
	}
	if m.text != "answer" {
		t.Errorf("text = %q, memory recall must not leak into the answer", m.text)
	}
}

// TestLastTextPartIndex 折叠边界据此切分。
func TestLastTextPartIndex(t *testing.T) {
	if got := LastTextPartIndex(nil); got != -1 {
		t.Errorf("empty = %d, want -1", got)
	}
	parts := []MessagePart{
		{Kind: PartReasoning},
		{Kind: PartText},
		{Kind: PartTool},
		{Kind: PartText},
		{Kind: PartTool},
	}
	if got := LastTextPartIndex(parts); got != 3 {
		t.Errorf("got %d, want 3", got)
	}
}

// TestEmptyAppendsAreNoOps 验证空增量不产碎片段。
func TestEmptyAppendsAreNoOps(t *testing.T) {
	m := &fakeItem{}
	AppendText(m, "")
	AppendReasoning(m, "")
	UpsertToolStart(m, "", "Read", "{}")
	AppendMemoryRecall(m, nil)
	if len(m.parts) != 0 {
		t.Fatalf("parts = %+v, want empty", m.parts)
	}
}

// TestNilReceiverIsSafe 验证对外壳的 nil 消息不会 panic。
//
// 外壳里大量地方（历史回填、事件乱序）可能拿到 nil 消息项。
func TestNilReceiverIsSafe(t *testing.T) {
	RebuildDerived(nil)
	FinishStreamingReasoning(nil)
	AppendText(nil, "x")
	AppendReasoning(nil, "x")
	UpsertToolStart(nil, "c", "n", "i")
	UpsertToolEnd(nil, "c", "n", "o", false)
	AppendMemoryRecall(nil, []types.RecalledMemoryItem{{Filename: "a"}})
	// 走到这里没有 panic 即通过。
}

// TestReasoningDurationSettlesOnce 验证耗时不会被后续调用反复覆盖。
func TestReasoningDurationSettlesOnce(t *testing.T) {
	m := &fakeItem{}
	AppendReasoning(m, "r")
	FinishStreamingReasoning(m)
	first := m.parts[0].Reasoning.Duration
	time.Sleep(time.Millisecond)
	FinishStreamingReasoning(m)
	if got := m.parts[0].Reasoning.Duration; got != first {
		t.Errorf("duration changed on second settle: %v -> %v", first, got)
	}
}

// TestDiscardTail_TrimsUncommittedTail 验证断流恢复时按字符数精确倒摘。
//
// 口径必须与内核一致：内核算 rune，界面也按 rune 摘。曾经用 len() 的版本
// 会把 4 个中文字算成 12 个字符，界面因此多摘两倍内容。
func TestDiscardTail_TrimsUncommittedTail(t *testing.T) {
	m := &fakeItem{}
	AppendReasoning(m, "思考一下")
	AppendText(m, "前半段")
	AppendText(m, "后半段")

	// "前半段" + "后半段" 会合并成同一段（追加时末尾都是正文），共 6 个字符；
	// 摘掉最后 3 个后剩 "前半段"。
	DiscardTail(m, 3, 4)

	if got := m.text; got != "前半段" {
		t.Errorf("text = %q, want %q", got, "前半段")
	}
	if got := m.reasoning; got != "" {
		t.Errorf("reasoning = %q, want empty", got)
	}
	// 被摘空的思考片段必须移除，否则末尾判定会出错。
	for _, p := range m.parts {
		if p.Kind == PartReasoning {
			t.Errorf("空思考片段未移除: %+v", p)
		}
	}
}

// TestDiscardTail_SpansMultipleParts 验证半截输出跨段时逐段倒摘。
func TestDiscardTail_SpansMultipleParts(t *testing.T) {
	m := &fakeItem{}
	AppendText(m, "aa")
	UpsertToolStart(m, "c1", "Read", "{}")
	UpsertToolEnd(m, "c1", "Read", "ok", false)
	AppendText(m, "bb")

	// 摘 3 个字符：先摘掉 "bb" 的 2 个，再往前摘 "aa" 的 1 个。
	DiscardTail(m, 3, 0)

	if got := m.text; got != "a" {
		t.Errorf("text = %q, want %q", got, "a")
	}
	// 工具卡不受影响：半截工具调用从未结算，已结算的卡必须保留。
	var tools int
	for _, p := range m.parts {
		if p.Kind == PartTool {
			tools++
		}
	}
	if tools != 1 {
		t.Errorf("工具卡数量 = %d, want 1", tools)
	}
}

// TestDiscardTail_NoopOnZero 验证 0 字符时不改动任何片段。
func TestDiscardTail_NoopOnZero(t *testing.T) {
	m := &fakeItem{}
	AppendText(m, "keep")
	DiscardTail(m, 0, 0)
	// 断言片段本身而不是派生缓存：AppendText 只写片段，派生缓存由 RebuildDerived 填充，
	// 而 DiscardTail 在 0 字符时直接返回、不应触发一次无谓的重建。
	if len(m.parts) != 1 || m.parts[0].Text != "keep" {
		t.Errorf("片段被改动: %+v", m.parts)
	}
}
