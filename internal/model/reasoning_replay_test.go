package model

import (
	"encoding/json"
	"strings"
	"testing"

	"zcode-go/internal/core/types"
)

// TestOpenAIRequestDoesNotReplayOfficialReasoning 钉住协议边界：
// OpenAI 官方模型没有标准历史 reasoning 字段，不得把思考当 reasoning_content
// 或正文回传。
func TestOpenAIRequestDoesNotReplayOfficialReasoning(t *testing.T) {
	client := NewClient(Config{BaseURL: "http://example.com/v1", Model: "m"}, nil)
	body, err := client.buildRequestBody([]types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{
			Role:      types.RoleAssistant,
			Content:   types.NewTextContent("a1"),
			Reasoning: "secret chain of thought",
		},
		{Role: types.RoleUser, Content: types.NewTextContent("q2")},
	}, nil, false)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if strings.Contains(string(body), "secret chain of thought") ||
		strings.Contains(string(body), "reasoning_content") {
		t.Fatalf("reasoning must not be replayed to OpenAI: %s", body)
	}
}

// DeepSeek V4 的多轮 tool-call 历史必须回放 reasoning_content；
// 原版 ZCode 也明确按 deepseek-v4 能力发送，而不是一律丢弃。
func TestOpenAIRequestReplaysDeepSeekV4Reasoning(t *testing.T) {
	client := NewClient(Config{BaseURL: "http://example.com/v1", Model: "deepseek-v4.1-flash"}, nil)
	body, err := client.buildRequestBody([]types.ModelMessage{
		{
			Role:      types.RoleAssistant,
			Content:   types.NewTextContent("a1"),
			Reasoning: "reasoning for tool call",
			ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "read", Input: []byte(`{}`)}},
		},
		{Role: types.RoleTool, ToolCallID: "c1", Content: types.NewTextContent("ok")},
	}, nil, false)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	var payload struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(payload.Messages) == 0 || payload.Messages[0]["reasoning_content"] != "reasoning for tool call" {
		t.Fatalf("deepseek reasoning_content missing: %s", body)
	}
}

// MiMo 的 thinking + tool call 续轮同样依赖 reasoning_content。
func TestOpenAIRequestReplaysMiMoReasoningByProvider(t *testing.T) {
	client := NewClient(Config{
		BaseURL: "http://example.com/v1", Model: "some-alias", ProviderID: "mimo",
	}, nil)
	body, err := client.buildRequestBody([]types.ModelMessage{
		{Role: types.RoleAssistant, Content: types.NewTextContent("a"), Reasoning: "mimo thought"},
	}, nil, false)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if !strings.Contains(string(body), `"reasoning_content":"mimo thought"`) {
		t.Fatalf("mimo reasoning_content missing: %s", body)
	}
}

// Anthropic 同样不回传 Reasoning：没有签名的 thinking 文本不能当正文/thinking 块回放。
func TestAnthropicRequestDoesNotReplayReasoning(t *testing.T) {
	client := NewAnthropicClient(Config{BaseURL: "https://example.org", Model: "m"}, nil)
	body, err := client.buildRequestBody([]types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{
			Role:      types.RoleAssistant,
			Content:   types.NewTextContent("a1"),
			Reasoning: "secret chain of thought",
		},
	}, nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if strings.Contains(string(body), "secret chain of thought") ||
		strings.Contains(string(body), "thinking") {
		t.Fatalf("reasoning must not be replayed to Anthropic: %s", body)
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
}
