package context

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// TestFormatSummary_ExtractsSummaryAndDropsAnalysis 钉住摘要清洗口径：
// 去掉 analysis、提取 summary 正文、$ 不被当成替换语法。
func TestFormatSummary_ExtractsSummaryAndDropsAnalysis(t *testing.T) {
	raw := "<analysis>secret reasoning</analysis>\n<summary>keep $1 and $& and $$</summary>"
	got := FormatSummary(raw)
	if strings.Contains(got, "secret reasoning") {
		t.Fatalf("analysis block leaked into summary: %q", got)
	}
	if !strings.Contains(got, "Summary:\nkeep $1 and $& and $$") {
		t.Fatalf("summary body not preserved verbatim: %q", got)
	}
}

// TestFormatSummary_AcceptsPlainText：模型没按标签输出时，非空正文原样接受。
func TestFormatSummary_AcceptsPlainText(t *testing.T) {
	if got := FormatSummary("  plain summary  "); got != "plain summary" {
		t.Fatalf("plain summary = %q", got)
	}
}

// TestHasCompactSummaryBlock：只有真正的 summary 块才算摘要，
// 模型先说的「Let me read the file first.」不能当摘要。
func TestHasCompactSummaryBlock(t *testing.T) {
	if HasCompactSummaryBlock("Let me read the file first.") {
		t.Fatal("plain sentence must not be treated as a summary block")
	}
	if !HasCompactSummaryBlock("<analysis>x</analysis><summary>ok</summary>") {
		t.Fatal("paired summary block must be detected")
	}
	if !HasCompactSummaryBlock("<summary>\nline") {
		t.Fatal("line-start summary tag must be detected")
	}
}

// TestStripMediaForCompact：去媒体后只保留文本块，图片 data URL 不进入摘要请求。
func TestStripMediaForCompact(t *testing.T) {
	msgs := []types.ModelMessage{
		{
			Role: types.RoleUser,
			Content: types.ModelMessageContent{
				Blocks: []types.ContentBlock{
					{Type: "text", Text: "look at this"},
					{Type: "image", DataURL: "data:image/png;base64,AAAA"},
				},
			},
		},
	}
	out := StripMediaForCompact(msgs)
	if len(out) != 1 {
		t.Fatalf("messages = %d", len(out))
	}
	if out[0].Content.HasBlocks() {
		t.Fatalf("media blocks not stripped: %+v", out[0].Content)
	}
	if out[0].Content.Text != "look at this" {
		t.Fatalf("text = %q", out[0].Content.Text)
	}
}
