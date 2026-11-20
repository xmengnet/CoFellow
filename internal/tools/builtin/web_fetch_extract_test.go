package builtin

import (
	"strings"
	"testing"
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

func TestTruncateContent(t *testing.T) {
	content := "1234567890abcdefghij"
	truncated, wasTruncated := TruncateContent(content, 10)
	if !wasTruncated {
		t.Errorf("expected truncated to be true")
	}
	if !strings.HasPrefix(truncated, "1234567890") {
		t.Errorf("expected prefix '1234567890', got %q", truncated)
	}
	if !strings.Contains(truncated, "[WebFetch 内容已截断") {
		t.Errorf("expected truncation suffix, got %q", truncated)
	}

	// 不超限时不截断
	notTruncated, wasTruncated2 := TruncateContent(content, 100)
	if wasTruncated2 {
		t.Errorf("expected wasTruncated to be false")
	}
	if notTruncated != content {
		t.Errorf("expected original content, got %q", notTruncated)
	}
}
