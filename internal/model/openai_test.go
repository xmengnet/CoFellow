package model

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"zcode-go/internal/config"
	"zcode-go/internal/core/types"
	"zcode-go/internal/tools"
)

func TestClient_StreamingAndToolCallsCoalescing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		chunks := []string{
			`{"choices":[{"delta":{"role":"assistant","reasoning_content":"Thinking about file path..."}}]}`,
			`{"choices":[{"delta":{"content":"I will inspect "}}]}`,
			`{"choices":[{"delta":{"content":"the config."}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_read_999","type":"function","function":{"name":"read","arguments":""}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"file_path\":\"config"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":".json\",\"limit\":10}"}}]}}]}`,
		}

		flusher, _ := w.(http.Flusher)
		for _, ch := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", ch)
			flusher.Flush()
		}
		fmt.Fprintf(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer server.Close()

	var streamedReasoning strings.Builder
	var streamedText strings.Builder

	handler := &StreamHandler{
		OnReasoning: func(chunk string) {
			streamedReasoning.WriteString(chunk)
		},
		OnText: func(chunk string) {
			streamedText.WriteString(chunk)
		},
	}

	client := NewClient(Config{
		BaseURL: server.URL,
		Model:   "deepseek-reasoner",
	}, handler)

	// 流归属是 fail-closed：只有显式标记为父轮的调用才会把增量写进 handler。
	// 裸 context.Background() 现在代表「内部辅助调用」（记忆召回/提炼），必须静默；
	// 语义见 docs/message-stream-rendering-spec.md §3.1 与 stream_scope_test.go。
	ctx := types.WithParentTurn(context.Background())
	messages := []types.ModelMessage{
		{
			Role: types.RoleUser,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   "Please read config.json",
			},
		},
	}
	toolDefs := []tools.ToolMetadata{
		{Name: "read", Description: "Read a file"},
	}

	resp, err := client.Chat(ctx, messages, toolDefs)
	if err != nil {
		t.Fatalf("Chat failed: %v", err)
	}

	if resp.Reasoning != "Thinking about file path..." {
		t.Fatalf("unexpected reasoning: %s", resp.Reasoning)
	}
	if streamedReasoning.String() != "Thinking about file path..." {
		t.Fatalf("streamed reasoning mismatch: %s", streamedReasoning.String())
	}

	if resp.Text != "I will inspect the config." {
		t.Fatalf("unexpected text: %s", resp.Text)
	}
	if streamedText.String() != "I will inspect the config." {
		t.Fatalf("streamed text mismatch: %s", streamedText.String())
	}

	if len(resp.ToolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(resp.ToolCalls))
	}
	call := resp.ToolCalls[0]
	if call.ID != "call_read_999" || call.Name != "read" {
		t.Fatalf("unexpected tool call info: %+v", call)
	}
	expectedInput := `{"file_path":"config.json","limit":10}`
	if string(call.Input) != expectedInput {
		t.Fatalf("coalesced arguments mismatch: got %s, expected %s", string(call.Input), expectedInput)
	}
}

func TestAnthropicClient_StreamingAndToolCalls(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		events := []string{
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Claude is analyzing..."}}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"text"}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Executing bash command."}}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"call_bash_123","name":"bash"}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"ls\"}"}}`,
			`{"type":"message_stop"}`,
		}

		flusher, _ := w.(http.Flusher)
		for _, ev := range events {
			fmt.Fprintf(w, "data: %s\n\n", ev)
			flusher.Flush()
		}
	}))
	defer server.Close()

	var thought strings.Builder
	var text strings.Builder
	handler := &StreamHandler{
		OnReasoning: func(c string) { thought.WriteString(c) },
		OnText:      func(c string) { text.WriteString(c) },
	}

	client := NewAnthropicClient(Config{
		BaseURL: server.URL,
		Model:   "claude-3-7-sonnet-20250219",
		APIKey:  "test-key",
	}, handler)

	resp, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "List files"}},
	}, []tools.ToolMetadata{
		{Name: "bash", Description: "Run command"},
	})
	if err != nil {
		t.Fatalf("anthropic chat failed: %v", err)
	}

	if resp.Reasoning != "Claude is analyzing..." {
		t.Errorf("expected Claude reasoning, got %q", resp.Reasoning)
	}
	if resp.Text != "Executing bash command." {
		t.Errorf("expected text, got %q", resp.Text)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "bash" {
		t.Fatalf("expected tool call bash, got %+v", resp.ToolCalls)
	}
}

func TestNewProvider_Routing(t *testing.T) {
	// 1. 无 Key 无 URL -> HelperClient
	h := NewProvider(config.ModelConfig{}, nil)
	if _, ok := h.(*HelperClient); !ok {
		t.Errorf("expected HelperClient for empty config")
	}

	// 2. Claude -> AnthropicClient
	c := NewProvider(config.ModelConfig{
		BaseURL:   "https://api.anthropic.com/v1",
		APIKey:    "test-key",
		ModelName: "claude-3-5-sonnet",
	}, nil)
	if _, ok := c.(*AnthropicClient); !ok {
		t.Errorf("expected AnthropicClient for anthropic url")
	}

	// 3. DeepSeek / OpenAI -> Client
	d := NewProvider(config.ModelConfig{
		BaseURL:   "https://api.deepseek.com/v1",
		APIKey:    "test-key",
		ModelName: "deepseek-chat",
	}, nil)
	if _, ok := d.(*Client); !ok {
		t.Errorf("expected Client for deepseek")
	}
}
