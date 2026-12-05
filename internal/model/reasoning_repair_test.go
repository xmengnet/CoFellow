package model

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// provider 明确拒绝历史 reasoning 时，剥离 reasoning 重试一次；
// 第二次请求不能再出现 reasoning_content，也不能再出现思考原文。
func TestOpenAIReasoningRejectionRetriesWithoutReasoning(t *testing.T) {
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		if len(bodies) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"reasoning_content is not supported","type":"invalid_request_error"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client := NewClient(Config{BaseURL: server.URL, Model: "deepseek-v4.1-flash"}, nil)
	resp, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q")},
		{
			Role:      types.RoleAssistant,
			Content:   types.NewTextContent(""),
			Reasoning: "secret thought",
			ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "read", Input: []byte(`{}`)}},
		},
		{Role: types.RoleTool, ToolCallID: "c1", Content: types.NewTextContent("ok")},
	}, nil)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if resp.Text != "ok" {
		t.Fatalf("response text = %q, want ok", resp.Text)
	}
	if len(bodies) != 2 {
		t.Fatalf("requests = %d, want 2（首次 + 剥离 reasoning 重试）", len(bodies))
	}
	if !strings.Contains(bodies[0], "reasoning_content") {
		t.Fatalf("first request should carry reasoning_content: %s", bodies[0])
	}
	if strings.Contains(bodies[1], "reasoning_content") || strings.Contains(bodies[1], "secret thought") {
		t.Fatalf("retry must strip reasoning: %s", bodies[1])
	}
}

func TestIsReasoningRejectionError_OnlyMatchesNarrowPhrases(t *testing.T) {
	reasoningErr := &APIError{
		StatusCode: http.StatusBadRequest,
		Body:       `{"error":{"message":"thinking block is not allowed","type":"invalid_request_error"}}`,
	}
	if !isReasoningRejectionError(reasoningErr) {
		t.Fatal("thinking block rejection should be recognized")
	}
	otherErr := &APIError{
		StatusCode: http.StatusBadRequest,
		Body:       `{"error":{"message":"temperature out of range","type":"invalid_request_error"}}`,
	}
	if isReasoningRejectionError(otherErr) {
		t.Fatal("unrelated 400 must not trigger reasoning repair")
	}
}

func TestStripReasoningForRetry_MarksOmitted(t *testing.T) {
	in := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q")},
		{
			Role:      types.RoleAssistant,
			Content:   types.NewTextContent(""),
			Reasoning: "thought",
			ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "read", Input: []byte(`{}`)}},
		},
	}
	out := stripReasoningForRetry(in)
	if out[1].Reasoning != "" || !out[1].ReasoningOmitted {
		t.Fatalf("reasoning not stripped/omitted: %+v", out[1])
	}
	if in[1].Reasoning != "thought" {
		t.Fatal("stripReasoningForRetry must not mutate input")
	}
}
