package builtin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWebFetchTool_Metadata(t *testing.T) {
	tool := NewWebFetchTool()
	meta := tool.Metadata()

	if meta.Name != "web_fetch" {
		t.Errorf("expected name 'web_fetch', got %q", meta.Name)
	}
	if !meta.ReadOnly {
		t.Errorf("expected ReadOnly to be true")
	}
	if !meta.ConcurrentSafe {
		t.Errorf("expected ConcurrentSafe to be true")
	}
	if meta.Destructive {
		t.Errorf("expected Destructive to be false")
	}
}

func TestWebFetchTool_Execute_SSRFBlocked(t *testing.T) {
	tool := NewWebFetchTool()
	ctx := context.Background()

	// 尝试请求私有地址或 localhost
	inputJSON, _ := json.Marshal(map[string]interface{}{
		"url": "http://127.0.0.1:8080/secret",
	})
	_, err := tool.Execute(ctx, inputJSON)
	if err == nil {
		t.Fatalf("expected SSRF error, got nil")
	}
	if !strings.Contains(err.Error(), "egress blocked") {
		t.Errorf("expected 'egress blocked' error, got %v", err)
	}
}

func TestWebFetchTool_Execute_MockServer(t *testing.T) {
	// 启动一个测试服务
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/404" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`
			<html>
				<head><title>Test Blog</title></head>
				<body>
					<h1>Hello ZCode</h1>
					<p>This is a test article with <a href="https://example.com/more">read more</a>.</p>
				</body>
			</html>
		`))
	}))
	defer ts.Close()

	tool := NewWebFetchTool()
	// 测试模式允许本地 httptest.Server
	tool.allowPrivateForTest = true
	ctx := context.Background()

	// 1. 成功请求并提炼为 Markdown
	inputJSON, _ := json.Marshal(map[string]interface{}{
		"url": ts.URL + "/article",
	})
	output, err := tool.Execute(ctx, inputJSON)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(output, "# Hello ZCode") {
		t.Errorf("expected markdown heading, got %q", output)
	}
	if !strings.Contains(output, "[read more](https://example.com/more)") {
		t.Errorf("expected markdown link, got %q", output)
	}

	// 2. 再次请求命中缓存
	outputCached, err := tool.Execute(ctx, inputJSON)
	if err != nil {
		t.Fatalf("unexpected error on second fetch: %v", err)
	}
	if !strings.Contains(outputCached, "[Cache Hit") {
		t.Errorf("expected cache hit indicator, got %q", outputCached)
	}

	// 3. 404 Not Found
	notFoundInput, _ := json.Marshal(map[string]interface{}{
		"url": ts.URL + "/404",
	})
	_, err = tool.Execute(ctx, notFoundInput)
	if err == nil {
		t.Fatalf("expected error for 404, got nil")
	}
	if !strings.Contains(err.Error(), "404") {
		t.Errorf("expected 404 in error message, got %v", err)
	}
}

func TestWebFetchTool_Execute_PromptHeader(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("Package version 2.4.0 released."))
	}))
	defer ts.Close()

	tool := NewWebFetchTool()
	tool.allowPrivateForTest = true
	ctx := context.Background()

	inputJSON, _ := json.Marshal(map[string]interface{}{
		"url":    ts.URL + "/version",
		"prompt": "Find the latest release version",
	})
	output, err := tool.Execute(ctx, inputJSON)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(output, "Prompt/Focus: Find the latest release version") {
		t.Errorf("expected prompt header in output, got %q", output)
	}
	if !strings.Contains(output, "Package version 2.4.0 released.") {
		t.Errorf("expected content in output, got %q", output)
	}
}

func TestWebFetchTool_Execute_LargePayloadTruncation(t *testing.T) {
	// 生成超长文本
	hugeText := strings.Repeat("A quick brown fox jumps over the lazy dog. ", 3000) // ~129KB
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte(hugeText))
	}))
	defer ts.Close()

	tool := NewWebFetchTool()
	tool.allowPrivateForTest = true
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	inputJSON, _ := json.Marshal(map[string]interface{}{
		"url":       ts.URL + "/huge",
		"max_bytes": 10240, // 限制 10KB
	})
	output, err := tool.Execute(ctx, inputJSON)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(output) > 20000 {
		t.Errorf("output was not bounded properly, length: %d", len(output))
	}
}
