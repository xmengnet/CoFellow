package model

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// TestAuxiliaryConfig_ClampsReasoningAndTokens 锁定辅助调用口径：
// 档位降到最弱（有 none 用 none），输出上限压到 5000。
func TestAuxiliaryConfig_ClampsReasoningAndTokens(t *testing.T) {
	cfg := Config{
		Model:           "deepseek-v4.1-flash",
		ReasoningLevel:  "max",
		ReasoningLevels: []string{"low", "high", "max"},
		MaxTokens:       328000,
	}
	got := auxiliaryConfig(cfg)
	if got.ReasoningLevel != "low" {
		t.Fatalf("reasoning level = %q, want low（最弱声明档）", got.ReasoningLevel)
	}
	if got.MaxTokens != auxiliaryMaxOutputTokens {
		t.Fatalf("max tokens = %d, want %d", got.MaxTokens, auxiliaryMaxOutputTokens)
	}

	// 声明了 none 时优先用它：这是「关闭思考」，比 low 更省时间。
	withNone := auxiliaryConfig(Config{
		ReasoningLevel:  "max",
		ReasoningLevels: []string{"low", "max", "none"},
		MaxTokens:       4096,
	})
	if withNone.ReasoningLevel != "none" {
		t.Fatalf("reasoning level = %q, want none", withNone.ReasoningLevel)
	}
	// 用户本来配得更小时保持更小值，不放大。
	if withNone.MaxTokens != 4096 {
		t.Fatalf("max tokens = %d, want 4096（只减不增）", withNone.MaxTokens)
	}

	// 没有声明档位时不发思考字段。
	plain := auxiliaryConfig(Config{ReasoningLevel: "max", MaxTokens: 100})
	if plain.ReasoningLevel != "" {
		t.Fatalf("undeclared model must not send reasoning: %q", plain.ReasoningLevel)
	}
}

// TestAuxiliaryClient_OmitsReasoningEffort 端到端验证请求体：
// 主客户端发 max 档，辅助客户端不发 reasoning_effort 且 max_tokens 被压到上限。
func TestAuxiliaryClient_OmitsReasoningEffort(t *testing.T) {
	bodies := make(chan map[string]any, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		bodies <- body
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	main := NewClient(Config{
		BaseURL:         server.URL,
		Model:           "deepseek-v4.1-flash",
		ReasoningLevel:  "max",
		ReasoningLevels: []string{"none", "low", "max"},
		MaxTokens:       328000,
	}, nil)

	msg := []types.ModelMessage{{Role: types.RoleUser, Content: types.NewTextContent("hi")}}
	if _, err := main.Chat(context.Background(), msg, nil); err != nil {
		t.Fatalf("main chat: %v", err)
	}
	mainBody := <-bodies
	if mainBody["reasoning_effort"] != "max" {
		t.Fatalf("main request must keep max effort: %v", mainBody["reasoning_effort"])
	}

	aux, ok := main.AuxiliaryClient().(*Client)
	if !ok {
		t.Fatal("AuxiliaryClient must return a *Client")
	}
	if _, err := aux.Chat(context.Background(), msg, nil); err != nil {
		t.Fatalf("aux chat: %v", err)
	}
	auxBody := <-bodies
	// none 档在 toggle/off 语义下不发 reasoning_effort（enabled 值不是强度）。
	if effort, ok := auxBody["reasoning_effort"]; ok && effort != "" {
		t.Fatalf("aux request must not send reasoning_effort: %v", effort)
	}
	if got := auxBody["max_tokens"]; got != float64(auxiliaryMaxOutputTokens) {
		t.Fatalf("aux max_tokens = %v, want %d", got, auxiliaryMaxOutputTokens)
	}
	if strings, _ := auxBody["messages"].([]any); len(strings) == 0 {
		t.Fatalf("aux request lost messages: %v", auxBody)
	}
}

// TestAuxiliaryModel_FallsBackToSelf 没有实现能力的客户端原样返回。
func TestAuxiliaryModel_FallsBackToSelf(t *testing.T) {
	// 用一个只实现 Chat 的桩（不实现 AuxiliaryModelClient）验证兜底。
	var plain plainClient
	got := loop.AuxiliaryModel(plain)
	if _, ok := got.(plainClient); !ok {
		t.Fatalf("AuxiliaryModel must return the original client, got %T", got)
	}
	if loop.AuxiliaryModel(nil) != nil {
		t.Fatal("AuxiliaryModel(nil) must be nil")
	}
}

// plainClient 只实现 loop.ModelClient，用于验证降档兜底。
type plainClient struct{}

func (plainClient) Chat(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	return &loop.ModelStepResponse{}, nil
}
