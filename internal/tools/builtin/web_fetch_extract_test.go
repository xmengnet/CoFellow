package builtin

import (
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestExtractContent_PlainTextAndJSON(t *testing.T) {
	plain := "Hello, ZCode!\nThis is a plain text response."
	res, err := ExtractContent([]byte(plain), "text/plain; charset=utf-8")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res != plain {
		t.Errorf("got %q, want %q", res, plain)
	}

	jsonStr := `{"status": "ok", "count": 42}`
	resJSON, err := ExtractContent([]byte(jsonStr), "application/json")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resJSON != jsonStr {
		t.Errorf("got %q, want %q", resJSON, jsonStr)
	}
}

func TestExtractContent_HTMLToMarkdown(t *testing.T) {
	htmlDoc := `
<!DOCTYPE html>
<html>
<head>
    <title>Test Page</title>
    <style>body { font-family: sans-serif; }</style>
    <script>console.log("ignore me");</script>
</head>
<body>
    <header>
        <nav><a href="/home">Home</a> | <a href="/about">About</a></nav>
    </header>
    <main>
        <h1>Main Heading</h1>
        <p>This is the first paragraph with a <a href="https://example.com">link text</a> and <strong>bold text</strong>.</p>
        <h2>Section 2</h2>
        <ul>
            <li>First item</li>
            <li>Second item with <code>inline_code</code></li>
        </ul>
        <pre><code>def foo():
    return 42</code></pre>
        <blockquote>Quoted wisdom here</blockquote>
    </main>
    <footer>
        <p>Copyright 2026</p>
    </footer>
</body>
</html>
`

	md, err := ExtractContent([]byte(htmlDoc), "text/html; charset=utf-8")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 验证噪音标签被过滤
	if strings.Contains(md, "console.log") {
		t.Errorf("script tag was not filtered")
	}
	if strings.Contains(md, "font-family") {
		t.Errorf("style tag was not filtered")
	}

	// 验证标题转换
	if !strings.Contains(md, "# Main Heading") {
		t.Errorf("h1 missing or wrong in markdown: %q", md)
	}
	if !strings.Contains(md, "## Section 2") {
		t.Errorf("h2 missing or wrong in markdown: %q", md)
	}

	// 验证链接与格式
	if !strings.Contains(md, "[link text](https://example.com)") {
		t.Errorf("a link missing or wrong: %q", md)
	}
	if !strings.Contains(md, "**bold text**") {
		t.Errorf("strong tag missing or wrong: %q", md)
	}

	// 验证列表
	if !strings.Contains(md, "- First item") {
		t.Errorf("list item missing: %q", md)
	}

	// 验证代码块
	if !strings.Contains(md, "def foo():") {
		t.Errorf("code block missing: %q", md)
	}

	// 验证引用
	if !strings.Contains(md, "> Quoted wisdom here") {
		t.Errorf("blockquote missing: %q", md)
	}
}

// TestSliceContent_PaginatesWholeArticle 钉住长文可通过 offset 续读拿到全文。
func TestSliceContent_PaginatesWholeArticle(t *testing.T) {
	// 三段各 10 字符，用空行分隔。
	content := "AAAAAAAAAA\n\nBBBBBBBBBB\n\nCCCCCCCCCC"

	first := SliceContent(content, 0, 10)
	if !first.Truncated {
		t.Fatal("expected first window to be truncated")
	}
	if first.EndChar <= first.Offset {
		t.Fatalf("first window made no progress: %+v", first)
	}
	if !strings.Contains(first.Content, "offset_chars=") {
		t.Fatalf("first window missing next offset: %q", first.Content)
	}
	if first.TotalChars != len([]rune(content)) {
		t.Fatalf("TotalChars = %d, want %d", first.TotalChars, len([]rune(content)))
	}

	// 模拟模型按提示续读：用上一窗口的 EndChar 作为下一次 offset。
	second := SliceContent(content, first.EndChar, 10)
	if second.Offset != first.EndChar {
		t.Fatalf("second window offset = %d, want %d", second.Offset, first.EndChar)
	}

	// 一页页翻到底，把每页正文拼起来（去掉分页提示），忽略被吞掉的边界空行。
	var joined strings.Builder
	offset := 0
	for i := 0; i < 100; i++ {
		w := SliceContent(content, offset, 10)
		body := w.Content
		if idx := strings.Index(body, "\n\n[WebFetch 分页"); idx >= 0 {
			body = body[:idx]
		}
		joined.WriteString(body)
		if !w.Truncated {
			break
		}
		if w.EndChar <= offset {
			t.Fatalf("pagination stalled at %d", offset)
		}
		offset = w.EndChar
	}

	squash := func(s string) string { return strings.Join(strings.Fields(s), "") }
	if got, want := squash(joined.String()), squash(content); got != want {
		t.Fatalf("paginated read lost content:\n got %q\nwant %q", got, want)
	}
}

// TestSliceContent_PrefersParagraphBoundary 截断点优先落在空行，而不是词中间。
func TestSliceContent_PrefersParagraphBoundary(t *testing.T) {
	content := strings.Repeat("a", 50) + "\n\n" + strings.Repeat("b", 50)
	w := SliceContent(content, 0, 56)
	body := w.Content
	if idx := strings.Index(body, "\n\n[WebFetch 分页"); idx >= 0 {
		body = body[:idx]
	}
	if strings.Contains(body, "b") {
		t.Fatalf("expected cut at paragraph boundary, got %q", body)
	}
	if len(body) != 50 {
		t.Fatalf("expected 50 chars before boundary, got %d", len(body))
	}
}

// TestSliceContent_OffsetBeyondEnd 越界 offset 不应 panic，返回空正文。
func TestSliceContent_OffsetBeyondEnd(t *testing.T) {
	w := SliceContent("short", 999, 10)
	if w.Truncated {
		t.Fatal("out-of-range offset should not report more content")
	}
	if strings.TrimSpace(w.Content) != "" {
		t.Fatalf("expected empty content, got %q", w.Content)
	}
}

// TestExtractContent_DecodesGBK 中文站点常用 GBK，提取结果必须是可读 UTF-8。
func TestExtractContent_DecodesGBK(t *testing.T) {
	plain := `<html><head><meta charset="gbk"></head><body><p>中文正文</p></body></html>`
	gbkBody, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(plain))
	if err != nil {
		t.Fatalf("encode gbk: %v", err)
	}

	out, err := ExtractContent(gbkBody, "text/html")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(out, "�") {
		t.Fatalf("decoded content contains replacement chars: %q", out)
	}
	if !strings.Contains(out, "中文正文") {
		t.Fatalf("expected decoded Chinese text, got %q", out)
	}
}
