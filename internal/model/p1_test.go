package model

import (
	"context"
	"encoding/json"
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

// TestOpenAIRetriesRateLimit 确认 429 会在读取流之前重试。
func TestOpenAIRetriesRateLimit(t *testing.T) {
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"error":"rate limited"}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"}}]}`+"\n\n")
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
	if resp.Text != "ok" {
		t.Fatalf("unexpected text: %q", resp.Text)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("expected 2 attempts, got %d", got)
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
