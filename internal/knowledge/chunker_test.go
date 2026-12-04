package knowledge

import (
	"strings"
	"testing"
)

func TestEstimateTokens_CJKHeavierThanASCII(t *testing.T) {
	cjk := EstimateTokens("知识库检索")
	ascii := EstimateTokens("knowledge")

	if cjk < 4 {
		t.Errorf("expected ~1 token per CJK rune, got %d for 5 runes", cjk)
	}
	if ascii >= cjk {
		t.Errorf("ASCII should be lighter than CJK: ascii=%d cjk=%d", ascii, cjk)
	}
}

func TestSplitText_OffsetsMatchSlice(t *testing.T) {
	text := strings.Repeat("# 标题\n\n这是一段用于测试分块偏移的中文内容。\n\n", 80)
	chunks := SplitText(text, SplitOptions{ChunkSize: 60, ChunkOverlap: 10})

	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i, chunk := range chunks {
		if got := text[chunk.Start:chunk.End]; got != chunk.Text {
			t.Fatalf("chunk %d violates slice invariant\n got: %q\nwant: %q", i, got, chunk.Text)
		}
		if strings.TrimSpace(chunk.Text) == "" {
			t.Fatalf("chunk %d is blank", i)
		}
	}
}

func TestSplitText_PrefersHeadingBreak(t *testing.T) {
	// 每个段落约 30 字；目标块大小 40 tokens，断点窗口会覆盖第二个标题。
	text := "# 第一章\n\n" + strings.Repeat("甲", 30) + "\n\n# 第二章\n\n" + strings.Repeat("乙", 30) + "\n\n# 第三章\n\n" + strings.Repeat("丙", 30)
	chunks := SplitText(text, SplitOptions{ChunkSize: 40, ChunkOverlap: 5})

	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i, chunk := range chunks[:len(chunks)-1] {
		if strings.Contains(chunk.Text, "# 第二章") && !strings.HasPrefix(strings.TrimSpace(chunk.Text), "#") {
			t.Errorf("chunk %d should not carry the next heading mid-chunk: %q", i, chunk.Text)
		}
	}
	foundHeadingAtStart := false
	for _, chunk := range chunks[1:] {
		if strings.HasPrefix(strings.TrimSpace(chunk.Text), "#") {
			foundHeadingAtStart = true
			break
		}
	}
	if !foundHeadingAtStart {
		t.Errorf("expected at least one chunk to start at a heading, chunks=%q", chunkTexts(chunks))
	}
}

func TestSplitText_DoesNotCutInsideCodeFence(t *testing.T) {
	code := strings.Repeat("fmt.Println(\"hello world\")\n", 40)
	text := "介绍\n\n```go\n" + code + "```\n\n结束"
	chunks := SplitText(text, SplitOptions{ChunkSize: 60, ChunkOverlap: 10})

	for i, chunk := range chunks {
		hasOpen := strings.Count(chunk.Text, "```")
		if hasOpen%2 != 0 {
			t.Errorf("chunk %d splits a code fence (odd number of fences): %q", i, chunk.Text)
		}
	}
}

func TestSplitText_Overlap(t *testing.T) {
	text := strings.Repeat("甲乙丙丁戊己庚辛壬癸", 40)
	chunks := SplitText(text, SplitOptions{ChunkSize: 20, ChunkOverlap: 5})

	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i := 1; i < len(chunks); i++ {
		prev := []rune(chunks[i-1].Text)
		cur := []rune(chunks[i].Text)
		if len(prev) < 3 || len(cur) < 3 {
			continue
		}
		// 重叠区域至少共享前一块末尾的 2 个字符。
		tail := string(prev[len(prev)-2:])
		if !strings.Contains(string(cur), tail) {
			t.Errorf("chunk %d does not overlap previous tail %q: %q", i, tail, string(cur[:min(10, len(cur))]))
		}
		if chunks[i].Start >= chunks[i-1].End {
			t.Errorf("chunk %d starts at %d, previous ends at %d: no overlap", i, chunks[i].Start, chunks[i-1].End)
		}
	}
}

func chunkTexts(chunks []TextChunk) []string {
	out := make([]string, len(chunks))
	for i, c := range chunks {
		out[i] = c.Text
	}
	return out
}
