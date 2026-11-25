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

	"zcode-go/internal/core/types"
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

// TestOpenAIRateLimitNotRetried 确认 429 直接交给上层，不在读取流之前自动重发。
//
// 429 是供应商明确要求降速，自动重试只会加重限流；上层据此停止本轮并提示用户，
// 由用户决定何时再试。
func TestOpenAIRateLimitNotRetried(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":"rate limited"}`)
	}))
	defer server.Close()

	client := NewClient(Config{BaseURL: server.URL, Model: "mock"}, nil)
	_, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hello")},
	}, nil)
	if err == nil {
		t.Fatal("expected 429 to surface")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 APIError, got %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("429 must not be retried automatically, got %d attempts", got)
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
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected APIError, got %T: %v", err, err)
	}
	if !strings.Contains(apiErr.Body, "unsupported model gpt-x") || !strings.Contains(apiErr.Body, "model_not_found") {
		t.Fatalf("stream error body lost provider detail: %q", apiErr.Body)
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
	body, err := client.buildRequestBody([]types.ModelMessage{{Role: types.RoleUser, Content: content}}, nil, true)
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

	body, err := client.buildRequestBody([]types.ModelMessage{{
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
