package model

import "testing"

// TestReferencedKnowledgeCitations_OnlyUsedSorted: 只返回正文真正引用到、且有工具结果
// 支撑的条目，并按展示编号排序。
func TestReferencedKnowledgeCitations_OnlyUsedSorted(t *testing.T) {
	refs := map[string]KnowledgeCitation{
		"kc_a": {ChunkID: "kc_a", Num: 1, Title: "手册"},
		"kc_b": {ChunkID: "kc_b", Num: 2, Title: "FAQ"},
		"kc_c": {ChunkID: "kc_c", Num: 3, Title: "未被引用"},
	}
	texts := []string{"先。[cite:kc_b]后。[cite:kc_a]", "再来一次。[cite:kc_a]"}
	got := ReferencedKnowledgeCitations(texts, refs)
	if len(got) != 2 {
		t.Fatalf("expected 2 used refs, got %d: %+v", len(got), got)
	}
	if got[0].ChunkID != "kc_a" || got[1].ChunkID != "kc_b" {
		t.Fatalf("refs not sorted by num: %+v", got)
	}
}

// TestReferencedKnowledgeCitations_Empty: 无 refs 或正文无标记时返回 nil。
func TestReferencedKnowledgeCitations_Empty(t *testing.T) {
	if got := ReferencedKnowledgeCitations([]string{"无标记"}, nil); got != nil {
		t.Fatalf("nil refs should yield nil, got %+v", got)
	}
	refs := map[string]KnowledgeCitation{"kc_a": {ChunkID: "kc_a", Num: 1}}
	if got := ReferencedKnowledgeCitations([]string{"无标记"}, refs); got != nil {
		t.Fatalf("no marker should yield nil, got %+v", got)
	}
}
