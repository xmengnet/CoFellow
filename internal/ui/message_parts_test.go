package ui

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件锁定「助手消息有序 parts」的语义（docs/ui/message-stream-rendering-spec.md §3.2）。
//
// 触发场景：用户截图里工具卡全堆在上面、所有文字挤在下面。
// 根因是旧模型只有三个无序桶；parts 落地后事件到达顺序必须完整保留。

// 交错到达：思考 → 工具 → 文本 → 工具 → 文本，必须产生 5 个 part 且顺序正确。
func TestPartsPreserveInterleavedOrder(t *testing.T) {
	m := &ChatMessageItem{Role: types.RoleAssistant}

	appendReasoning(m, "先看看有哪些文件")
	upsertToolStart(m, "call-1", "Read", `{"file_path":"a.go"}`)
	upsertToolEnd(m, "call-1", "Read", "package a", false)
	appendText(m, "看完了，现在改代码")
	upsertToolStart(m, "call-2", "Edit", `{"file_path":"a.go"}`)
	upsertToolEnd(m, "call-2", "Edit", "ok", false)
	appendText(m, "改完了。")

	want := []PartKind{PartReasoning, PartTool, PartText, PartTool, PartText}
	if len(m.Parts) != len(want) {
		t.Fatalf("expected %d parts, got %d: %+v", len(want), len(m.Parts), kindsOf(m))
	}
	for i, k := range want {
		if m.Parts[i].Kind != k {
			t.Fatalf("part %d: got %q, want %q (all: %v)", i, m.Parts[i].Kind, k, kindsOf(m))
		}
	}
}

// 工具之后的旁白必须独立成段，不能被拼回开头那一段。
// 这正是旧实现做不到的事：Text 是一个字符串，两段旁白被直接连起来。
func TestPartsKeepNarrationAfterToolSeparate(t *testing.T) {
	m := &ChatMessageItem{Role: types.RoleAssistant}
	appendText(m, "第一段")
	upsertToolStart(m, "c1", "Bash", "{}")
	upsertToolEnd(m, "c1", "Bash", "ok", false)
	appendText(m, "第二段")

	if n := len(m.Parts); n != 3 {
		t.Fatalf("expected 3 parts, got %d: %v", n, kindsOf(m))
	}
	rebuildDerived(m)
	// 派生 Text 用空行分隔，两段仍在，但 parts 边界保留了「中间有工具」这一事实。
	if !strings.Contains(m.Text, "第一段") || !strings.Contains(m.Text, "第二段") {
		t.Fatalf("derived text lost narration: %q", m.Text)
	}
}

// 连续同类必须合并，否则一次长回复会产生成百上千个 part。
func TestPartsMergeConsecutiveSameKind(t *testing.T) {
	m := &ChatMessageItem{Role: types.RoleAssistant}
	appendText(m, "你")
	appendText(m, "好")
	appendText(m, "呀")
	if len(m.Parts) != 1 || m.Parts[0].Text != "你好呀" {
		t.Fatalf("consecutive text not merged: %+v", m.Parts)
	}

	appendReasoning(m, "想")
	appendReasoning(m, "一下")
	if len(m.Parts) != 2 || m.Parts[1].Text != "想一下" {
		t.Fatalf("consecutive reasoning not merged: %+v", m.Parts)
	}
}

// 派生视图必须与 parts 一致：这是既有读者（复制、历史、快照）不改动的前提。
func TestRebuildDerivedMatchesParts(t *testing.T) {
	m := &ChatMessageItem{Role: types.RoleAssistant}
	appendReasoning(m, "思考A")
	upsertToolStart(m, "c1", "Read", "{}")
	upsertToolEnd(m, "c1", "Read", "内容1", false)
	appendText(m, "正文1")
	upsertToolStart(m, "c2", "Bash", "{}")
	upsertToolEnd(m, "c2", "Bash", "失败", true)
	appendText(m, "正文2")
	rebuildDerived(m)

	if m.Reasoning != "思考A" {
		t.Fatalf("reasoning derived wrong: %q", m.Reasoning)
	}
	if m.Text != "正文1\n\n正文2" {
		t.Fatalf("text derived wrong: %q", m.Text)
	}
	if len(m.Tools) != 2 {
		t.Fatalf("tools derived wrong: %d", len(m.Tools))
	}
	if m.Tools[0].ToolCallID != "c1" || m.Tools[1].ToolCallID != "c2" {
		t.Fatalf("tool order lost: %+v", m.Tools)
	}
	if m.Tools[0].State != types.ToolStateCompleted {
		t.Fatalf("tool 0 state wrong: %v", m.Tools[0].State)
	}
	if m.Tools[1].State != types.ToolStateError {
		t.Fatalf("failed tool not marked: %v", m.Tools[1].State)
	}
}

// start 事件缺失时 end 必须补建一张卡（中断兜底），且只补一次。
func TestToolEndWithoutStartCreatesCard(t *testing.T) {
	m := &ChatMessageItem{Role: types.RoleAssistant}
	upsertToolEnd(m, "orphan", "Bash", "执行结果", false)

	rebuildDerived(m)
	if len(m.Tools) != 1 {
		t.Fatalf("expected 1 tool card, got %d", len(m.Tools))
	}
	if m.Tools[0].ToolCallID != "orphan" || m.Tools[0].Output != "执行结果" {
		t.Fatalf("orphan card wrong: %+v", m.Tools[0])
	}
}

// 重复 start（同一 callID）必须复用同一张卡，不能出两张。
func TestToolStartIdempotent(t *testing.T) {
	m := &ChatMessageItem{Role: types.RoleAssistant}
	upsertToolStart(m, "c1", "Read", `{"a":1}`)
	upsertToolStart(m, "c1", "Read", `{"a":2}`)
	rebuildDerived(m)
	if len(m.Tools) != 1 {
		t.Fatalf("duplicate start created %d cards", len(m.Tools))
	}
	if m.Tools[0].Input != `{"a":2}` {
		t.Fatalf("start did not update input: %q", m.Tools[0].Input)
	}
}

// 折叠边界必须落在最后一个 text part 上。
func TestLastTextPartIndex(t *testing.T) {
	m := &ChatMessageItem{Role: types.RoleAssistant}
	if got := lastTextPartIndex(m); got != -1 {
		t.Fatalf("empty message: got %d, want -1", got)
	}

	appendReasoning(m, "r")
	upsertToolStart(m, "c1", "Read", "{}")
	if got := lastTextPartIndex(m); got != -1 {
		t.Fatalf("no text part: got %d, want -1", got)
	}

	appendText(m, "最终答复")
	want := len(m.Parts) - 1
	if got := lastTextPartIndex(m); got != want {
		t.Fatalf("got %d, want %d", got, want)
	}

	// 之后的工具/旁白不影响「最后一个 text」的位置判定（新旁白会更新它）。
	upsertToolStart(m, "c2", "Bash", "{}")
	if got := lastTextPartIndex(m); got != want {
		t.Fatalf("tool after text moved boundary: got %d, want %d", got, want)
	}
	appendText(m, "补充")
	if got := lastTextPartIndex(m); got != len(m.Parts)-1 {
		t.Fatalf("new text should become boundary: got %d, want %d", got, len(m.Parts)-1)
	}
}

// 空 chunk 不得制造空 part。
func TestEmptyChunkIgnored(t *testing.T) {
	m := &ChatMessageItem{Role: types.RoleAssistant}
	appendText(m, "")
	appendReasoning(m, "")
	if len(m.Parts) != 0 {
		t.Fatalf("empty chunks created parts: %+v", m.Parts)
	}
}

// 验证流式过程中，当模型开始调用工具或输出正文时，前序思考段的 Streaming 状态自动置为完成，
// 避免因为整轮未完成（m.Done == false）导致思考卡永久处于「正在思考」与扫光动画中。
func TestReasoningPartsStreamingFinishesOnTextOrTool(t *testing.T) {
	m := &ChatMessageItem{Role: types.RoleAssistant, Done: false}

	// 1. 思考段 1 开始输出
	appendReasoning(m, "思考第一步")
	if len(m.Parts) != 1 || m.Parts[0].Kind != PartReasoning {
		t.Fatalf("expected 1 reasoning part: %+v", m.Parts)
	}
	r1 := m.Parts[0].Reasoning
	if r1 == nil || !r1.Streaming {
		t.Fatalf("expected reasoning 1 to be streaming")
	}

	// 2. 调用工具开始：思考段 1 必须立即退出 Streaming
	upsertToolStart(m, "call-1", "Read", `{"path":"a.txt"}`)
	if r1.Streaming {
		t.Fatalf("expected reasoning 1 to stop streaming after tool start")
	}

	// 3. 工具结束后又进行第二段思考
	appendReasoning(m, "思考第二步")
	if len(m.Parts) != 3 || m.Parts[2].Kind != PartReasoning {
		t.Fatalf("expected 3 parts with reasoning at index 2: %+v", m.Parts)
	}
	r2 := m.Parts[2].Reasoning
	if r2 == nil || !r2.Streaming {
		t.Fatalf("expected reasoning 2 to be streaming")
	}
	if r1.Streaming {
		t.Fatalf("reasoning 1 should remain non-streaming")
	}

	// 4. 正文开始吐字：思考段 2 必须立即退出 Streaming
	appendText(m, "这是正文")
	if r2.Streaming {
		t.Fatalf("expected reasoning 2 to stop streaming after text append")
	}
}

func kindsOf(m *ChatMessageItem) []PartKind {
	out := make([]PartKind, 0, len(m.Parts))
	for _, p := range m.Parts {
		out = append(out, p.Kind)
	}
	return out
}
