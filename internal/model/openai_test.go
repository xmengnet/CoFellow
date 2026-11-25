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

	// 父轮正文走 ctx 里的 TurnSink（kernel-ui-decoupling-spec.md §3），
	// 不再由 StreamHandler 的 OnText/OnReasoning 承载。
	sink := &types.SeqSink{OnEvent: func(ev types.TurnEvent) {
		var p types.DeltaPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		switch ev.Kind {
		case types.EventReasoning:
			streamedReasoning.WriteString(p.Text)
		case types.EventText:
			streamedText.WriteString(p.Text)
		}
	}}
	handler := &StreamHandler{}

	client := NewClient(Config{
		BaseURL: server.URL,
		Model:   "deepseek-reasoner",
	}, handler)

	// 流归属是 fail-closed：只有 ctx 里带 sink 的调用才会产生事件。
	// 裸 context.Background() 代表「内部辅助调用」（记忆召回/提炼），必须静默；
	// 语义见 docs/ui/message-stream-rendering-spec.md §3.1 与 stream_scope_test.go。
	ctx := types.WithTurnSink(context.Background(), sink)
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

	// 本用例只断言响应聚合结果（resp.Reasoning / resp.Text），不关心流式分派；
	// ctx 没有 sink，因此这里既不会产生事件，也不再需要父轮回调。
	handler := &StreamHandler{}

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
