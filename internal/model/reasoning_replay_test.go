package model

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// TestOpenAIRequestDoesNotReplayOfficialReasoning 钉住协议边界：
// OpenAI 官方模型没有标准历史 reasoning 字段，不得把思考当 reasoning_content
// 或正文回传。
func TestOpenAIRequestDoesNotReplayOfficialReasoning(t *testing.T) {
	client := NewClient(Config{BaseURL: "http://example.com/v1", Model: "m"}, nil)
	body, err := client.buildRequestBody(context.Background(), []types.ModelMessage{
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
	body, err := client.buildRequestBody(context.Background(), []types.ModelMessage{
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
	body, err := client.buildRequestBody(context.Background(), []types.ModelMessage{
		{
			Role:      types.RoleAssistant,
			Content:   types.NewTextContent("a"),
			Reasoning: "mimo thought",
			ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "read", Input: []byte(`{}`)}},
		},
		{Role: types.RoleTool, ToolCallID: "c1", Content: types.NewTextContent("ok")},
	}, nil, false)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if !strings.Contains(string(body), `"reasoning_content":"mimo thought"`) {
		t.Fatalf("mimo reasoning_content missing: %s", body)
	}
}

// 没有 tool call 的最终回答不需要 reasoning_content：回放它只会让模型
// 在下一轮读到自己以前的思考，增加复读/跑偏的概率。
func TestOpenAIRequestDoesNotReplayReasoningWithoutToolCall(t *testing.T) {
	client := NewClient(Config{BaseURL: "http://example.com/v1", Model: "deepseek-v4.1-flash"}, nil)
	body, err := client.buildRequestBody(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("answer"), Reasoning: "old thought"},
		{Role: types.RoleUser, Content: types.NewTextContent("q2")},
	}, nil, false)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if strings.Contains(string(body), "reasoning_content") || strings.Contains(string(body), "old thought") {
		t.Fatalf("plain assistant reasoning must not be replayed: %s", body)
	}
}

// 已完成轮次的 tool-call reasoning 也不再回放：DeepSeek 的续轮契约只需要
// 当前轮，跨轮回放会把长会话变成模型自己的旧思考展览。
func TestOpenAIRequestDoesNotReplayPreviousTurnReasoning(t *testing.T) {
	client := NewClient(Config{BaseURL: "http://example.com/v1", Model: "deepseek-v4.1-flash"}, nil)
	body, err := client.buildRequestBody(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{
			Role:      types.RoleAssistant,
			Content:   types.NewTextContent(""),
			Reasoning: "previous turn thought",
			ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "read", Input: []byte(`{}`)}},
		},
		{Role: types.RoleTool, ToolCallID: "c1", Content: types.NewTextContent("ok")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("done")},
		{Role: types.RoleUser, Content: types.NewTextContent("q2")},
	}, nil, false)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if strings.Contains(string(body), "previous turn thought") {
		t.Fatalf("previous turn reasoning must not be replayed: %s", body)
	}
}

// Anthropic 同样不回传 Reasoning：没有签名的 thinking 文本不能当正文/thinking 块回放。
func TestAnthropicRequestDoesNotReplayReasoning(t *testing.T) {
	client := NewAnthropicClient(Config{BaseURL: "https://example.org", Model: "m"}, nil)
	body, err := client.buildRequestBody(context.Background(), []types.ModelMessage{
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

// 上一轮的 tool-call assistant 即使原本没有 reasoning，也不该补空字段：
// “没有该字段”和“空 reasoning_content”在部分 provider 上语义不同。
func TestOpenAIRequestDoesNotSendEmptyReasoningForPreviousTurn(t *testing.T) {
	client := NewClient(Config{BaseURL: "http://example.com/v1", Model: "deepseek-v4.1-flash"}, nil)
	body, err := client.buildRequestBody(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{
			Role:      types.RoleAssistant,
			Content:   types.NewTextContent(""),
			ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "read", Input: []byte(`{}`)}},
		},
		{Role: types.RoleTool, ToolCallID: "c1", Content: types.NewTextContent("ok")},
		{Role: types.RoleUser, Content: types.NewTextContent("q2")},
	}, nil, false)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if strings.Contains(string(body), "reasoning_content") {
		t.Fatalf("previous-turn empty reasoning must not be sent: %s", body)
	}
}
