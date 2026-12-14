package model

import "testing"

func kbToolPart(output string) MessagePart {
	return MessagePart{Kind: PartTool, Tool: &ToolDisplayItem{ToolName: "kb_search", Output: output}}
}

// TestCollectKnowledgeCitations_OrderAndTitle: 按工具输出出现顺序编号，并抓取《标题》。
func TestCollectKnowledgeCitations_OrderAndTitle(t *testing.T) {
	output := "1. [cite:kc_a] 《员工手册》 片段#0 字节 0-120 相关度 0.016\n正文…\n\n" +
		"2. [cite:kc_b] 《FAQ》 片段#3 字节 5-9 相关度 0.010\n正文…"
	refs := CollectKnowledgeCitations([]MessagePart{kbToolPart(output)})
	if got := refs["kc_a"]; got.Num != 1 || got.Title != "员工手册" {
		t.Fatalf("kc_a = %+v, want num 1 title 员工手册", got)
	}
	if got := refs["kc_b"]; got.Num != 2 || got.Title != "FAQ" {
		t.Fatalf("kc_b = %+v, want num 2 title FAQ", got)
	}
}

// TestCollectKnowledgeCitations_DedupKeepsFirstNum: 同一片段多次出现共用首次编号。
func TestCollectKnowledgeCitations_DedupKeepsFirstNum(t *testing.T) {
	output := "1. [cite:kc_a] 《手册》\n…\n2. [cite:kc_a] 《手册》"
	refs := CollectKnowledgeCitations([]MessagePart{kbToolPart(output)})
	if len(refs) != 1 {
		t.Fatalf("dedup expected 1 ref, got %d: %+v", len(refs), refs)
	}
	if refs["kc_a"].Num != 1 {
		t.Fatalf("dedup num = %d, want 1", refs["kc_a"].Num)
	}
}

// TestCollectKnowledgeCitations_IgnoresNonKBTool: 非 kb_search 工具输出不参与。
func TestCollectKnowledgeCitations_IgnoresNonKBTool(t *testing.T) {
	part := MessagePart{Kind: PartTool, Tool: &ToolDisplayItem{ToolName: "bash", Output: "[cite:kc_a] 《x》"}}
	if refs := CollectKnowledgeCitations([]MessagePart{part}); len(refs) != 0 {
		t.Fatalf("non-kb tool should be ignored, got %+v", refs)
	}
}

// TestApplyKnowledgeCitations_RewritesKnownAndStripsUnknown: 已知 id 换成内部角标链接，
// 未知 id 去掉字面。
func TestApplyKnowledgeCitations_RewritesKnownAndStripsUnknown(t *testing.T) {
	refs := map[string]KnowledgeCitation{"kc_a": {ChunkID: "kc_a", Num: 1}}
	got := ApplyKnowledgeCitations("甲。[cite:kc_a]乙。[cite:kc_zzz]丙。", refs)
	want := "甲。[¹](#kb-cite-kc_a)乙。丙。"
	if got != want {
		t.Fatalf("apply = %q, want %q", got, want)
	}
}

// TestApplyKnowledgeCitations_NoMarkerUnchanged: 无标记原样返回；有标记但 refs 空时全去掉。
func TestApplyKnowledgeCitations_NoMarkerUnchanged(t *testing.T) {
	if got := ApplyKnowledgeCitations("纯文本", nil); got != "纯文本" {
		t.Fatalf("plain text changed: %q", got)
	}
	if got := ApplyKnowledgeCitations("甲。[cite:kc_a]", nil); got != "甲。" {
		t.Fatalf("marker with empty refs = %q, want stripped", got)
	}
}
