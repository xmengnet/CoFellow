package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// TestOpenAIUsageOnlyChunk 确认 usage-only chunk（choices 为空）不会被丢弃。
func TestOpenAIUsageOnlyChunk(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"hi"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":3,"total_tokens":15,"prompt_tokens_details":{"cached_tokens":4}}}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client := NewClient(Config{BaseURL: server.URL, Model: "mock"}, nil)
	resp, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hello")},
	}, nil)
	if err != nil {
		t.Fatalf("chat failed: %v", err)
	}
	if resp.Usage == nil {
		t.Fatal("expected usage to be parsed")
	}
	if resp.Usage.PromptTokens != 12 || resp.Usage.CompletionTokens != 3 || resp.Usage.TotalTokens != 15 || resp.Usage.CachedTokens != 4 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
}

// TestOpenAIUsageDeepSeekCacheFields 验证 DeepSeek 风格的缓存字段：
// 它只返回 prompt_cache_hit_tokens / prompt_cache_miss_tokens，
// 不返回 prompt_tokens_details.cached_tokens。只认后者会恒显示 0% 缓存。
func TestOpenAIUsageDeepSeekCacheFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"hi"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":3,"total_tokens":103,"prompt_cache_hit_tokens":80,"prompt_cache_miss_tokens":20}}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client := NewClient(Config{BaseURL: server.URL, Model: "deepseek-chat"}, nil)
	resp, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hello")},
	}, nil)
	if err != nil {
		t.Fatalf("chat failed: %v", err)
	}
	if resp.Usage == nil {
		t.Fatal("expected usage")
	}
	if resp.Usage.PromptTokens != 100 || resp.Usage.CachedTokens != 80 {
		t.Fatalf("unexpected deepseek usage: %+v", resp.Usage)
	}
}

// TestOpenAIRateLimitRetried 确认普通 429 会按重试预算自动重发。
//
// 对齐原版 failure-classifier.ts:198：供应商要求降速，但它会给出 Retry-After，
// 按该时长等待是唯一正确的响应方式。改造前这里直接失败，中转渠道一次并发限流
// 就能把几分钟的长任务整轮打断。
// 配额类终止码不在此列，见 TestOpenAIRateLimitQuotaNotRetried。
func TestOpenAIRateLimitRetried(t *testing.T) {
	// 缩短退避基数：本用例要验证的是「会不会重试」，不是退避时长。
	// 用生产值 2s 会让这一个用例跑十几秒。
	oldBase := streamRetryBase
	streamRetryBase = time.Millisecond
	t.Cleanup(func() { streamRetryBase = oldBase })

	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"error":"rate limited"}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client := NewClient(Config{BaseURL: server.URL, Model: "mock"}, nil)
	resp, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hello")},
	}, nil)
	if err != nil {
		t.Fatalf("429 应被重试后成功, got %v", err)
	}
	if resp == nil || resp.Text != "ok" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Fatalf("attempts = %d, want 3（两次限流 + 一次成功）", got)
	}
}

// TestOpenAIRateLimitQuotaNotRetried 确认配额/套餐类 429 直接失败。
//
// 这类不是「稍后再试」：要用户充值或改套餐。当成普通限流重试会连撞十次、
// 白等几分钟，最后仍然失败，用户看到的还只是一句含糊的「请求过于频繁」。
func TestOpenAIRateLimitQuotaNotRetried(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"type":"insufficient_quota","message":"You exceeded your current quota"}}`)
	}))
	defer server.Close()

	client := NewClient(Config{BaseURL: server.URL, Model: "mock"}, nil)
	_, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hello")},
	}, nil)
	if err == nil {
		t.Fatal("配额类 429 应直接失败")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 APIError, got %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("配额类 429 不应重试, got %d attempts", got)
	}
}

// TestIsTerminalRateLimit 覆盖终止码判定的边界。
func TestIsTerminalRateLimit(t *testing.T) {
	cases := []struct {
		name string
		err  *APIError
		want bool
	}{
		{"普通限流", &APIError{StatusCode: 429, Body: `{"error":"rate limit reached"}`}, false},
		{"可重试文案不误判", &APIError{StatusCode: 429, Body: `{"error":"quota exceeded, retry later"}`}, false},
		{"结构化 insufficient_quota", &APIError{StatusCode: 429, ErrorCode: "insufficient_quota"}, true},
		{"结构化 2056", &APIError{StatusCode: 429, ErrorCode: "2056"}, true},
		{"响应体兜底", &APIError{StatusCode: 429, Body: "credit_balance_exhausted"}, true},
		// 同样的 code 出现在别的状态码下语义不同，不按终止处理。
		{"非 429 不看 code", &APIError{StatusCode: 500, ErrorCode: "insufficient_quota"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isTerminalRateLimit(c.err); got != c.want {
				t.Fatalf("isTerminalRateLimit = %v, want %v", got, c.want)
			}
		})
	}
}

// TestOpenAIStreamOptionsFallback 确认端点拒绝 stream_options 时会降级重发。
func TestOpenAIStreamOptionsFallback(t *testing.T) {
	var calls int32
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"unknown field stream_options"}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"}}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client := NewClient(Config{BaseURL: server.URL, Model: "mock"}, nil)
	if _, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hello")},
	}, nil); err != nil {
		t.Fatalf("chat failed: %v", err)
	}
	if len(bodies) != 2 {
		t.Fatalf("expected 2 request bodies, got %d", len(bodies))
	}
	if !strings.Contains(bodies[0], "stream_options") {
		t.Fatalf("first request should include stream_options: %s", bodies[0])
	}
	if strings.Contains(bodies[1], "stream_options") {
		t.Fatalf("fallback request must drop stream_options: %s", bodies[1])
	}
}

// TestOpenAIStreamErrorEventSurfaces 确认 HTTP 200 的 SSE error 会变成结构化错误，
// 而不是被空 choices 吞掉后被上层误判为成功。
func TestOpenAIStreamErrorEventSurfaces(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"error":{"message":"unsupported model gpt-x","type":"invalid_request_error","code":"model_not_found"}}`+"\n\n")
	}))
	defer server.Close()

	client := NewClient(Config{BaseURL: server.URL, Model: "mock"}, nil)
	_, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hello")},
	}, nil)
	if err == nil {
		t.Fatal("expected stream error to surface")
	}
	var streamErr *ProviderStreamError
	if !errors.As(err, &streamErr) {
		t.Fatalf("expected ProviderStreamError, got %T: %v", err, err)
	}
	if !strings.Contains(streamErr.Message, "unsupported model gpt-x") ||
		streamErr.ErrorCode != "model_not_found" {
		t.Fatalf("stream error lost provider detail: %+v", streamErr)
	}
	if streamErr.Retryable {
		t.Fatal("invalid_request_error must not be retryable")
	}
}

// TestOpenAIEmptyStreamIsNotSuccess 确认 2xx 空流返回空响应，交由 TurnLoop 判定失败。
func TestOpenAIEmptyStreamIsNotSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client := NewClient(Config{BaseURL: server.URL, Model: "mock"}, nil)
	resp, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hello")},
	}, nil)
	if err != nil {
		t.Fatalf("empty stream should return empty response, not error: %v", err)
	}
	if resp.Text != "" || len(resp.ToolCalls) != 0 || resp.Usage != nil {
		t.Fatalf("expected empty response, got %+v", resp)
	}
}

// TestOpenAIContentBlocksSerialization 确认图片/文本文件会转成 content 数组。
func TestOpenAIContentBlocksSerialization(t *testing.T) {
	client := NewClient(Config{BaseURL: "http://example.com", Model: "mock"}, nil)
	content := types.ModelMessageContent{IsText: false, Blocks: []types.ContentBlock{
		{Type: types.BlockText, Text: "look at this"},
		{Type: types.BlockImage, MediaType: "image/png", DataURL: "data:image/png;base64,AAAA"},
		{Type: types.BlockFile, Name: "a.txt", MediaType: "text/plain", Text: "hello file"},
	}}
	body, err := client.buildRequestBody(context.Background(), []types.ModelMessage{{Role: types.RoleUser, Content: content}}, nil, true)
	if err != nil {
		t.Fatalf("build body: %v", err)
	}
	var payload struct {
		Messages []struct {
			Content []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				ImageURL *struct {
					URL string `json:"url"`
				} `json:"image_url"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}
	if len(payload.Messages) != 1 || len(payload.Messages[0].Content) != 3 {
		t.Fatalf("unexpected content parts: %s", body)
	}
	parts := payload.Messages[0].Content
	if parts[1].ImageURL == nil || parts[1].ImageURL.URL != "data:image/png;base64,AAAA" {
		t.Fatalf("image part missing: %+v", parts[1])
	}
	if !strings.Contains(parts[2].Text, `<file name="a.txt">`) || !strings.Contains(parts[2].Text, "hello file") {
		t.Fatalf("file part missing: %q", parts[2].Text)
	}
}

// TestAnthropicUsageAndImageBlocks 覆盖 Anthropic 的 usage 事件与图片块序列化。
func TestAnthropicUsageAndImageBlocks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":2}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
			`{"type":"message_delta","usage":{"output_tokens":7}}`,
			`{"type":"message_stop"}`,
		}
		for _, ev := range events {
			fmt.Fprintf(w, "data: %s\n\n", ev)
		}
	}))
	defer server.Close()

	client := NewAnthropicClient(Config{BaseURL: server.URL, Model: "claude", APIKey: "k"}, nil)
	resp, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
	}, nil)
	if err != nil {
		t.Fatalf("chat failed: %v", err)
	}
	if resp.Usage == nil || resp.Usage.PromptTokens != 12 || resp.Usage.CompletionTokens != 7 || resp.Usage.TotalTokens != 19 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}

	body, err := client.buildRequestBody(context.Background(), []types.ModelMessage{{
		Role: types.RoleUser,
		Content: types.ModelMessageContent{IsText: false, Blocks: []types.ContentBlock{
			{Type: types.BlockText, Text: "see image"},
			{Type: types.BlockImage, MediaType: "image/png", DataURL: "data:image/png;base64,AAAA"},
			{Type: types.BlockFile, Name: "a.txt", Text: "body"},
		}},
	}}, nil)
	if err != nil {
		t.Fatalf("build body: %v", err)
	}
	var payload struct {
		Messages []struct {
			Content []struct {
				Type   string `json:"type"`
				Source *struct {
					MediaType string `json:"media_type"`
					Data      string `json:"data"`
				} `json:"source"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}
	blocks := payload.Messages[0].Content
	if len(blocks) != 3 || blocks[1].Type != "image" || blocks[1].Source == nil ||
		blocks[1].Source.MediaType != "image/png" || blocks[1].Source.Data != "AAAA" {
		t.Fatalf("unexpected anthropic blocks: %s", body)
	}
}
