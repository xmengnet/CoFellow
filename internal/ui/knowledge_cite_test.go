package ui

import (
	"strings"
	"testing"
)

func TestExtractKBCitations(t *testing.T) {
	out := `1. [cite:kc_a] 《手册》 片段#0 相关度 0.9
2. [cite:kc_b] 《手册》 片段#1 相关度 0.8

正文内容`
	cites := extractKBCitations(out)
	if len(cites) != 2 {
		t.Fatalf("citations = %d, want 2", len(cites))
	}
	if cites[0].ChunkID != "kc_a" || cites[1].ChunkID != "kc_b" {
		t.Errorf("ids = %q %q", cites[0].ChunkID, cites[1].ChunkID)
	}
	if out[cites[0].Start:cites[0].End] != "[cite:kc_a]" {
		t.Errorf("span = %q", out[cites[0].Start:cites[0].End])
	}

	body := stripKBCitations(out)
	if strings.Contains(body, "[cite:") {
		t.Errorf("citations not stripped: %q", body)
	}
	if !strings.Contains(body, "《手册》") {
		t.Errorf("body lost: %q", body)
	}
}

func TestExtractKBCitations_NoMatch(t *testing.T) {
	if got := extractKBCitations("没有引用"); got != nil {
		t.Errorf("expected nil, got %v", got)
	}
}

func TestIsKBSearchTool(t *testing.T) {
	for _, name := range []string{"kb_search", "KB_SEARCH", " kb_search "} {
		if !isKBSearchTool(name) {
			t.Errorf("%q should be recognized", name)
		}
	}
	if isKBSearchTool("kb_read") {
		t.Error("kb_read is not a search tool")
	}
}

// kb_search 的工具卡必须把引用渲染成可点按钮，而不是把 [cite:...] 直接画出来。
func TestKBCitationCard_RendersLinks(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tool := &ToolDisplayItem{
		ToolName: "kb_search",
		Output: `1. [cite:kc_a] 《手册》 片段#0 相关度 0.9
住宿费标准为每晚 600 元。`,
	}
	if !app.renderKBCitationCard(nil, nil, tool) {
		t.Fatal("kb_search card should be handled")
	}
}

func TestKBCitationCard_IgnoresOtherTools(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	if app.renderKBCitationCard(nil, nil, &ToolDisplayItem{ToolName: "read", Output: "x"}) {
		t.Error("non-kb tools must not use the citation card")
	}
}
