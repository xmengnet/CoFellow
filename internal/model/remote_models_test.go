package model

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"zcode-go/internal/config"
)

func TestListRemoteModelsOpenAI(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"},{"id":"gpt-4o"}]}`))
	}))
	defer srv.Close()

	models, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, APIKey: "sk-test", Protocol: "openai",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotPath != "/models" {
		t.Fatalf("expected /models path, got %s", gotPath)
	}
	if gotAuth != "Bearer sk-test" {
		t.Fatalf("expected bearer auth, got %q", gotAuth)
	}
	if len(models) != 2 {
		t.Fatalf("expected deduplicated 2 ids, got %v", models)
	}
	if models[0].ID != "gpt-4o" || models[1].ID != "gpt-4o-mini" {
		t.Fatalf("unexpected ids order: %v", models)
	}
}

func TestListRemoteModelsAnthropic(t *testing.T) {
	var gotPath, gotKey, gotVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-sonnet-4-5"},{"id":"claude-3-7-sonnet-20250219"}]}`))
	}))
	defer srv.Close()

	models, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, APIKey: "sk-ant", Protocol: "anthropic",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotPath != "/v1/models" {
		t.Fatalf("expected /v1/models path, got %s", gotPath)
	}
	if gotKey != "sk-ant" || gotVersion != "2023-06-01" {
		t.Fatalf("anthropic headers missing: key=%q version=%q", gotKey, gotVersion)
	}
	if len(models) != 2 {
		t.Fatalf("expected 2 ids, got %v", models)
	}
}

func TestListRemoteModelsErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer srv.Close()

	_, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, APIKey: "bad", Protocol: "openai",
	})
	if err == nil {
		t.Fatalf("expected error for 401 response")
	}
	if !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected status code in error, got %v", err)
	}

	if _, err := ListRemoteModels(context.Background(), config.ModelConfig{}); err == nil {
		t.Fatalf("expected error for empty base url")
	}

	emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer emptySrv.Close()
	if _, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: emptySrv.URL, Protocol: "openai",
	}); err == nil {
		t.Fatalf("expected error for empty model list")
	}
}

// TestListRemoteModelsParsesMetadata 验证供应商返回的元数据被解析下来。
//
// 用真实的 NewAPI / magpie 响应结构：它带 context_length、max_input_tokens、
// max_output_tokens、modalities、supported_parameters、reasoning_levels。
// 旧实现只取 id，这些字段全部丢失，导入后模型只剩一行「上下文 —」。
func TestListRemoteModelsParsesMetadata(t *testing.T) {
	const body = `{"data":[
		{"id":"auto/deepseek-v4.1-flash","display_name":"DeepSeek V4.1 Flash",
		 "context_length":1048576,"max_input_tokens":1048576,"max_output_tokens":384000,
		 "modalities":{"input":["text","image"],"output":["text"]},
		 "reasoning":true,"reasoning_levels":["low","high","max"],
		 "supported_parameters":["tools","tool_choice","reasoning"],"tool_call":true},
		{"id":"plain-model"},
		{"id":"no-output","context_length":131072}
	]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	models, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL + "/v1", APIKey: "sk-test", Protocol: "openai",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(models) != 3 {
		t.Fatalf("expected 3 models, got %d", len(models))
	}

	byID := map[string]config.ModelSpec{}
	for _, m := range models {
		byID[m.ID] = m
	}

	rich := byID["auto/deepseek-v4.1-flash"]
	if rich.ContextWindow != 1048576 {
		t.Errorf("context window = %d, want 1048576", rich.ContextWindow)
	}
	if rich.MaxOutputTokens != 384000 {
		t.Errorf("max output = %d, want 384000", rich.MaxOutputTokens)
	}
	if !rich.SupportsVision {
		t.Error("modalities 含 image，应识别为支持视觉")
	}
	if !rich.SupportsTools {
		t.Error("tool_call / supported_parameters 含 tools，应识别为支持工具")
	}
	if rich.Name != "DeepSeek V4.1 Flash" {
		t.Errorf("display name = %q, want 供应商给的展示名", rich.Name)
	}
	// 远端 "low"/"high"/"max" 只有三档中的两档可表示：max 收敛到 high，
	// 与已有 high 合并，最终是 low/high 两档且有序。宁可不显示档位，
	// 也不把本地体系里不存在的档位写进配置。
	if len(rich.ReasoningLevels) != 2 {
		t.Errorf("reasoning levels = %v, want 2 (low, high)", rich.ReasoningLevels)
	} else if rich.ReasoningLevels[0] != config.ReasoningLow ||
		rich.ReasoningLevels[1] != config.ReasoningHigh {
		t.Errorf("reasoning levels not normalized/ordered: %v", rich.ReasoningLevels)
	}

	// 只给 id 的模型：不能编造能力，全部留零值。
	plain := byID["plain-model"]
	if plain.ContextWindow != 0 || plain.MaxOutputTokens != 0 || plain.SupportsTools || plain.SupportsVision {
		t.Errorf("plain model must not get invented metadata: %+v", plain)
	}

	// 只给上下文的模型：输出上限保持 0，交给界面提示补齐。
	if got := byID["no-output"]; got.ContextWindow != 131072 || got.MaxOutputTokens != 0 {
		t.Errorf("partial model = %+v, want context only", got)
	}
}

// TestListRemoteModelsTextOnlyNotVision 验证纯文本模型不被误判为视觉模型。
func TestListRemoteModelsTextOnlyNotVision(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"m","modalities":{"input":["text"]}}]}`))
	}))
	defer srv.Close()

	models, err := ListRemoteModels(context.Background(), config.ModelConfig{BaseURL: srv.URL, Protocol: "openai"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if models[0].SupportsVision {
		t.Error("input 只有 text，不应判为支持视觉")
	}
}

// TestListRemoteModelsDisplayNameFallsBack 验证没有 display_name 时展示名留空，
// 由界面回落到模型 ID（不重复存一份与 ID 相同的名字）。
func TestListRemoteModelsDisplayNameFallsBack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"m","display_name":"m"}]}`))
	}))
	defer srv.Close()

	models, err := ListRemoteModels(context.Background(), config.ModelConfig{BaseURL: srv.URL, Protocol: "openai"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if models[0].Name != "" {
		t.Errorf("display name identical to id should be dropped, got %q", models[0].Name)
	}
}
