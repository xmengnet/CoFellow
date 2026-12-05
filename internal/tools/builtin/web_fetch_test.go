package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// TestWebFetchTool_TavilyExtractFallback 验证直连失败后走 Tavily Extract，
// 并把 extract_depth 从配置透传给请求体。
func TestWebFetchTool_TavilyExtractFallback(t *testing.T) {
	var gotBody map[string]any
	tavily := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tavily-key" {
			t.Errorf("unexpected auth: %q", r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"url":"https://example.com/page","raw_content":"# Extracted\n\nbody"}]}`))
	}))
	defer tavily.Close()

	directCalls := 0
	directClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		directCalls++
		return nil, io.ErrUnexpectedEOF
	})}

	tool := NewWebFetchTool()
	tool.allowPrivateForTest = true
	tool.directHTTPClient = directClient
	tool.HTTPClient = tavily.Client()
	tool.WebSearchConfigProvider = func() config.WebSearchConfig {
		return config.WebSearchConfig{
			TavilyExtractDepth: config.WebSearchDepthAdvanced,
			Providers: []config.WebSearchProviderConfig{
				{ID: config.WebSearchProviderTavily, APIKey: "tavily-key"},
			},
		}
	}
	tool.tavilyExtractEndpoint = tavily.URL

	input, _ := json.Marshal(map[string]any{"url": "https://example.com/page"})
	out, err := tool.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("expected Tavily fallback success, got %v", err)
	}
	if directCalls != 1 {
		t.Fatalf("direct fetch calls = %d, want 1", directCalls)
	}
	if !strings.Contains(out, "Tavily Extract fallback") || !strings.Contains(out, "# Extracted") {
		t.Fatalf("unexpected fallback output: %s", out)
	}
	if gotBody["extract_depth"] != config.WebSearchDepthAdvanced {
		t.Fatalf("extract_depth = %v, want advanced", gotBody["extract_depth"])
	}
	if urls, ok := gotBody["urls"].(string); !ok || urls != "https://example.com/page" {
		t.Fatalf("urls = %v, want target URL", gotBody["urls"])
	}
}

// TestWebFetchTool_TavilyFallbackKeepsRootCause 未配置 Tavily Key 时必须返回直连错误，
// 不能伪装成“Tavily 不可用”。
func TestWebFetchTool_TavilyFallbackKeepsRootCause(t *testing.T) {
	t.Setenv("TAVILY_API_KEY", "")
	tool := NewWebFetchTool()
	tool.allowPrivateForTest = true
	tool.directHTTPClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF
	})}
	tool.WebSearchConfigProvider = func() config.WebSearchConfig {
		return config.WebSearchConfig{}
	}

	input, _ := json.Marshal(map[string]any{"url": "https://example.com/page"})
	_, err := tool.Execute(context.Background(), input)
	if err == nil || !strings.Contains(err.Error(), "unexpected EOF") {
		t.Fatalf("expected direct error, got %v", err)
	}
	if strings.Contains(err.Error(), "Tavily") {
		t.Fatalf("must not mention Tavily without a key: %v", err)
	}
}

// TestWebFetchTool_Execute_PaginationReadsWholeLongPage 钉住长文可以靠 offset_chars
// 分页读完，并且第二次请求命中缓存、不再打网络。
func TestWebFetchTool_Execute_PaginationReadsWholeLongPage(t *testing.T) {
	paragraphs := make([]string, 0, 40)
	for i := 0; i < 40; i++ {
		paragraphs = append(paragraphs, fmt.Sprintf("PARAGRAPH-%02d %s", i, strings.Repeat("x", 100)))
	}
	page := strings.Join(paragraphs, "\n\n")
	var hits int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	defer ts.Close()

	tool := NewWebFetchTool()
	tool.allowPrivateForTest = true
	ctx := context.Background()

	// 第一页：窗口 500 字符，必然被分页。
	firstJSON, _ := json.Marshal(map[string]interface{}{
		"url":       ts.URL + "/long",
		"max_chars": 500,
	})
	first, err := tool.Execute(ctx, firstJSON)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if !strings.Contains(first, "Chars: 0-") {
		t.Fatalf("first page missing Chars header: %q", first)
	}
	offset := parseNextOffset(t, first)
	if offset <= 0 {
		t.Fatalf("first page missing usable next offset: %q", first)
	}
	if strings.Contains(first, "PARAGRAPH-39") {
		t.Fatal("first page unexpectedly contains the tail")
	}

	// 第二页：从提示的 offset 续读，必须命中缓存并读到后段内容。
	secondJSON, _ := json.Marshal(map[string]interface{}{
		"url":          ts.URL + "/long",
		"max_chars":    500,
		"offset_chars": offset,
	})
	second, err := tool.Execute(ctx, secondJSON)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if !strings.Contains(second, "[Cache Hit") {
		t.Errorf("pagination should reuse the cached full text, got %q", second)
	}
	if strings.Contains(second, "PARAGRAPH-00") {
		t.Errorf("second page must not restart from the head: %q", second)
	}
	if hits != 1 {
		t.Errorf("server should be hit once, got %d", hits)
	}

	// 一路翻到底必须能拿到最后一段。
	seenTail := strings.Contains(second, "PARAGRAPH-39")
	cursor := offset
	for i := 0; i < 50 && !seenTail; i++ {
		body, _ := json.Marshal(map[string]interface{}{
			"url":          ts.URL + "/long",
			"max_chars":    500,
			"offset_chars": cursor,
		})
		out, err := tool.Execute(ctx, body)
		if err != nil {
			t.Fatalf("page at %d: %v", cursor, err)
		}
		if strings.Contains(out, "PARAGRAPH-39") {
			seenTail = true
			break
		}
		next := parseNextOffset(t, out)
		if next <= cursor {
			t.Fatalf("pagination stalled at %d", cursor)
		}
		cursor = next
	}
	if !seenTail {
		t.Fatal("paging never reached the final paragraph")
	}
}

// parseNextOffset 从分页提示里取出 offset_chars=N。
func parseNextOffset(t *testing.T, output string) int {
	t.Helper()
	const marker = "offset_chars="
	idx := strings.LastIndex(output, marker)
	if idx < 0 {
		return 0
	}
	rest := output[idx+len(marker):]
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	n, err := strconv.Atoi(rest[:end])
	if err != nil {
		t.Fatalf("bad offset %q: %v", rest[:end], err)
	}
	return n
}
