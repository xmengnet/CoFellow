package model

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"zcode-go/internal/config"
	"zcode-go/internal/core/types"
)

// 本文件回归「思考强度真的进了请求体」。
//
// 此前 `config.ModelConfig.ReasoningLevel` 只在 UI/设置草稿里流转，
// NewProvider 没把它传给客户端，两种协议的请求体里都没有思考字段，
// Composer 胶囊上的「高/中/低」是纯装饰。

// TestOpenAIReasoningEffortInRequest 断言 OpenAI 兼容端点收到 reasoning_effort。
func TestOpenAIReasoningEffortInRequest(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", `{"choices":[{"delta":{"content":"ok"}}]}`)
		fmt.Fprintf(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client := NewClient(Config{
		BaseURL:         server.URL,
		Model:           "gpt-5",
		ReasoningLevel:  config.ReasoningHigh,
		ReasoningLevels: []string{config.ReasoningLow, config.ReasoningMedium, config.ReasoningHigh},
	}, nil)
	if _, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
	}, nil); err != nil {
		t.Fatalf("chat failed: %v", err)
	}

	if got, _ := body["reasoning_effort"].(string); got != "high" {
		t.Fatalf("reasoning_effort = %q, want high (body=%v)", got, body)
	}
}

// TestOpenAIReasoningEffortOmittedWhenUnsupported 断言不支持档位的模型不发该字段。
// 否则部分兼容端点会因未知参数直接 400。
func TestOpenAIReasoningEffortOmittedWhenUnsupported(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client := NewClient(Config{
		BaseURL:        server.URL,
		Model:          "deepseek-chat",
		ReasoningLevel: config.ReasoningHigh, // 未声明档位的模型即使配了值也不生效
	}, nil)
	if _, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
	}, nil); err != nil {
		t.Fatalf("chat failed: %v", err)
	}

	if _, ok := body["reasoning_effort"]; ok {
		t.Fatalf("reasoning_effort must be omitted for models without reasoning levels: %v", body)
	}
}

// TestOpenAIReasoningEffortPassesThroughExtendedLevels 验证四档以上模型不会被压回三档。
//
// 回归背景：远端真实会返回 low/medium/high/xhigh/max、low/medium/high/xhigh/max/ultra、
// none/low/high/max 等组合；旧实现只认三档，max/xhigh/ultra 会被清空成“不发字段”，
// 表现为界面有档位、请求实际没有思考强度。
func TestOpenAIReasoningEffortPassesThroughExtendedLevels(t *testing.T) {
	levels := []string{
		config.ReasoningNone,
		config.ReasoningLow,
		config.ReasoningMedium,
		config.ReasoningHigh,
		config.ReasoningXHigh,
		config.ReasoningMax,
		config.ReasoningUltra,
	}
	for _, level := range levels {
		continueLevel := level
		t.Run(continueLevel, func(t *testing.T) {
			var body map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewDecoder(r.Body).Decode(&body)
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: [DONE]\n\n")
			}))
			defer server.Close()

			client := NewClient(Config{
				BaseURL:         server.URL,
				Model:           "gpt-6-sol",
				ReasoningLevel:  continueLevel,
				ReasoningLevels: levels,
			}, nil)
			if _, err := client.Chat(context.Background(), []types.ModelMessage{
				{Role: types.RoleUser, Content: types.NewTextContent("hi")},
			}, nil); err != nil {
				t.Fatalf("chat failed: %v", err)
			}
			if got, _ := body["reasoning_effort"].(string); got != continueLevel {
				t.Fatalf("reasoning_effort = %q, want %q (body=%v)", got, continueLevel, body)
			}
		})
	}
}

// TestOpenAIReasoningEffortRejectsUndeclaredLevel 确保没声明的档位不会被塞进请求。
func TestOpenAIReasoningEffortRejectsUndeclaredLevel(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client := NewClient(Config{
		BaseURL:         server.URL,
		Model:           "gpt-6-sol",
		ReasoningLevel:  config.ReasoningMax,
		ReasoningLevels: []string{config.ReasoningLow, config.ReasoningHigh},
	}, nil)
	if _, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
	}, nil); err != nil {
		t.Fatalf("chat failed: %v", err)
	}
	if got, ok := body["reasoning_effort"]; ok {
		t.Fatalf("undeclared level must be omitted, got %v", got)
	}
}

// TestOpenAIReasoningEffortDowngradesRejectedExtension 验证：
// 网关目录声明 max 但端点 400 说 reasoning_effort 不支持时，降为 high 重试一次；
// 其它 400 不应被吞掉。
func TestOpenAIReasoningEffortDowngradesRejectedExtension(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		level, _ := body["reasoning_effort"].(string)
		got = append(got, level)
		if level == config.ReasoningMax {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"unsupported reasoning_effort max"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client := NewClient(Config{
		BaseURL:         server.URL,
		Model:           "gpt-6-sol",
		ReasoningLevel:  config.ReasoningMax,
		ReasoningLevels: []string{config.ReasoningLow, config.ReasoningHigh, config.ReasoningMax},
	}, nil)
	if _, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
	}, nil); err != nil {
		t.Fatalf("chat failed after downgrade: %v", err)
	}
	if len(got) != 2 || got[0] != config.ReasoningMax || got[1] != config.ReasoningHigh {
		t.Fatalf("request levels = %v, want [max high]", got)
	}
}

// TestOpenAIReasoningEffortKeepsUnrelatedBadRequest 验证非档位类 400 照常暴露。
func TestOpenAIReasoningEffortKeepsUnrelatedBadRequest(t *testing.T) {
	var attempts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid model"}}`))
	}))
	defer server.Close()

	client := NewClient(Config{
		BaseURL:         server.URL,
		Model:           "gpt-6-sol",
		ReasoningLevel:  config.ReasoningMax,
		ReasoningLevels: []string{config.ReasoningLow, config.ReasoningHigh, config.ReasoningMax},
	}, nil)
	_, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
	}, nil)
	if err == nil {
		t.Fatal("expected unrelated 400 to surface")
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1 (no reasoning downgrade)", attempts)
	}
}

// TestAnthropicThinkingBudgetInRequest 断言 Anthropic 收到 thinking 配置且预算合法。
func TestAnthropicThinkingBudgetInRequest(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", `{"type":"message_stop"}`)
	}))
	defer server.Close()

	client := NewAnthropicClient(Config{
		BaseURL:         server.URL,
		Model:           "claude-sonnet-4-5",
		MaxTokens:       6000,
		ReasoningLevel:  config.ReasoningHigh,
		ReasoningLevels: []string{config.ReasoningLow, config.ReasoningMedium, config.ReasoningHigh},
	}, nil)
	if _, err := client.Chat(context.Background(), []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("hi")},
	}, nil); err != nil {
		t.Fatalf("chat failed: %v", err)
	}

	thinking, ok := body["thinking"].(map[string]any)
	if !ok {
		t.Fatalf("thinking missing from anthropic body: %v", body)
	}
	if thinking["type"] != "enabled" {
		t.Fatalf("thinking.type = %v, want enabled", thinking["type"])
	}
	budget, _ := thinking["budget_tokens"].(float64)
	maxTokens, _ := body["max_tokens"].(float64)
	if budget < 1024 {
		t.Fatalf("budget_tokens = %v, must be >= 1024", budget)
	}
	// thinking 预算必须小于 max_tokens，否则 API 会拒绝（还要留出输出空间）。
	if budget >= maxTokens {
		t.Fatalf("budget_tokens = %v must be < max_tokens = %v", budget, maxTokens)
	}
}

// TestAnthropicThinkingBudgetMath 覆盖预算换算的边界：小窗口不启用、档位递增。
func TestAnthropicThinkingBudgetMath(t *testing.T) {
	levels := []string{config.ReasoningLow, config.ReasoningMedium, config.ReasoningHigh}

	if got := anthropicThinkingBudget(Config{MaxTokens: 1000, ReasoningLevel: config.ReasoningHigh, ReasoningLevels: levels}); got != 0 {
		t.Errorf("max_tokens too small should disable thinking, got %d", got)
	}
	if got := anthropicThinkingBudget(Config{MaxTokens: 6000, ReasoningLevel: "", ReasoningLevels: levels}); got != 0 {
		t.Errorf("empty level should disable thinking, got %d", got)
	}
	if got := anthropicThinkingBudget(Config{MaxTokens: 6000, ReasoningLevel: "turbo", ReasoningLevels: levels}); got != 0 {
		t.Errorf("unknown level should disable thinking, got %d", got)
	}
	if got := anthropicThinkingBudget(Config{MaxTokens: 6000, ReasoningLevel: config.ReasoningHigh}); got != 0 {
		t.Errorf("model without declared levels should disable thinking, got %d", got)
	}

	low := anthropicThinkingBudget(Config{MaxTokens: 6000, ReasoningLevel: config.ReasoningLow, ReasoningLevels: levels})
	mid := anthropicThinkingBudget(Config{MaxTokens: 6000, ReasoningLevel: config.ReasoningMedium, ReasoningLevels: levels})
	high := anthropicThinkingBudget(Config{MaxTokens: 6000, ReasoningLevel: config.ReasoningHigh, ReasoningLevels: levels})
	if !(low < mid && mid < high) {
		t.Fatalf("budget must grow with level: low=%d mid=%d high=%d", low, mid, high)
	}
	if high >= 6000 {
		t.Fatalf("high budget %d must stay below max_tokens 6000", high)
	}
}

// TestAnthropicThinkingBudgetExtendedLevels 验证五/六档组合逐级递增。
func TestAnthropicThinkingBudgetExtendedLevels(t *testing.T) {
	levels := []string{
		config.ReasoningNone,
		config.ReasoningLow,
		config.ReasoningMedium,
		config.ReasoningHigh,
		config.ReasoningXHigh,
		config.ReasoningMax,
		config.ReasoningUltra,
	}
	var budgets []int
	for _, level := range levels[1:] {
		budgets = append(budgets, anthropicThinkingBudget(Config{
			MaxTokens: 12000, ReasoningLevel: level, ReasoningLevels: levels,
		}))
	}
	for i := 1; i < len(budgets); i++ {
		if budgets[i] <= budgets[i-1] {
			t.Fatalf("budget must grow across extended levels: %v", budgets)
		}
	}
	if got := anthropicThinkingBudget(Config{
		MaxTokens: 12000, ReasoningLevel: config.ReasoningNone, ReasoningLevels: levels,
	}); got != 0 {
		t.Fatalf("none level must disable thinking, got %d", got)
	}
}

// TestNewProviderCarriesReasoning 断言工厂把档位透传给客户端（此前这里断了）。
func TestNewProviderCarriesReasoning(t *testing.T) {
	cfg := config.ModelConfig{
		BaseURL:         "https://api.openai.com/v1",
		APIKey:          "secret",
		ModelName:       "gpt-5",
		ReasoningLevel:  config.ReasoningMedium,
		ReasoningLevels: []string{config.ReasoningLow, config.ReasoningMedium, config.ReasoningHigh},
	}
	client, ok := NewProvider(cfg, nil).(*Client)
	if !ok {
		t.Fatalf("expected *Client for openai-compatible config")
	}
	if client.cfg.ReasoningLevel != config.ReasoningMedium {
		t.Fatalf("client level = %q, want %q", client.cfg.ReasoningLevel, config.ReasoningMedium)
	}
	if len(client.cfg.ReasoningLevels) != 3 {
		t.Fatalf("client levels = %v, want 3 entries", client.cfg.ReasoningLevels)
	}
}
