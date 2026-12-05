package model

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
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

// TestListRemoteModelsPreservesUpstreamOrder 验证保留供应商返回的顺序，
// 设置页同步时会按这个顺序重排本地模型清单。
func TestListRemoteModelsPreservesUpstreamOrder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"z-model"},{"id":"a-model"}]}`))
	}))
	defer srv.Close()

	models, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, Protocol: "openai",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(models) != 2 || models[0].ID != "z-model" || models[1].ID != "a-model" {
		t.Fatalf("upstream order must be preserved, got %+v", models)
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
		 "modalities":{"input":["text","image"],"output":["text","image"]},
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
		t.Error("modalities.input 含 image，应识别为支持视觉")
	}
	if !rich.SupportsImageOutput {
		t.Error("modalities.output 含 image，应识别为支持出图")
	}
	if !rich.SupportsTools {
		t.Error("tool_call / supported_parameters 含 tools，应识别为支持工具")
	}
	if rich.Name != "DeepSeek V4.1 Flash" {
		t.Errorf("display name = %q, want 供应商给的展示名", rich.Name)
	}
	// 远端真实档位必须原样保留：low/high/max 是三档，不能把 max 折叠成 high。
	// 旧实现会把这里压成 low/high 两档，导致设置页与 Composer 少一档、
	// 选 max 时请求体也静默不下发 reasoning_effort。
	wantLevels := []string{config.ReasoningLow, config.ReasoningHigh, config.ReasoningMax}
	if len(rich.ReasoningLevels) != len(wantLevels) {
		t.Fatalf("reasoning levels = %v, want %v", rich.ReasoningLevels, wantLevels)
	}
	for i, want := range wantLevels {
		if rich.ReasoningLevels[i] != want {
			t.Errorf("reasoning levels[%d] = %q, want %q (all=%v)", i, rich.ReasoningLevels[i], want, rich.ReasoningLevels)
		}
	}

	// 只给 id 的模型：不能编造能力，全部留零值。
	plain := byID["plain-model"]
	if plain.ContextWindow != 0 || plain.MaxOutputTokens != 0 || plain.SupportsTools || plain.SupportsVision || plain.SupportsImageOutput {
		t.Errorf("plain model must not get invented metadata: %+v", plain)
	}

	// 只给上下文的模型：输出上限保持 0，交给界面提示补齐。
	if got := byID["no-output"]; got.ContextWindow != 131072 || got.MaxOutputTokens != 0 {
		t.Errorf("partial model = %+v, want context only", got)
	}
}

// TestListRemoteModelsDoesNotInventReasoningLevels 验证只有 reasoning=true、
// 没有档位列表的模型不会被补成 low/medium/high。
//
// 回归背景：网关（以及 Magpie 插件目录里 efforts 为空的模型）用 reasoning=true
// 表示「这个模型会思考」，但不代表「档位可选」。旧实现按三档兜底，等于凭空造出
// 一档能力并让请求层真的下发 reasoning_effort；严格校验的上游会因此 400。
// 原版 ZCode 对这类模型只给 disabled/enabled 两档且 map 为空（请求体不加字段）。
func TestListRemoteModelsDoesNotInventReasoningLevels(t *testing.T) {
	const body = `{"data":[
		{"id":"agy-cli/gpt-oss-120b","reasoning":true,"supported_parameters":["tools","reasoning"]},
		{"id":"auto/glm-5.2","reasoning":true,"reasoning_levels":[]},
		{"id":"plain-model"}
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
	for _, m := range models {
		if len(m.ReasoningLevels) != 0 {
			t.Fatalf("%s must not get invented reasoning levels, got %v", m.ID, m.ReasoningLevels)
		}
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

// TestListRemoteModelsKeepsWideReasoningLevels 验证真实 /v1/models 形态下的 4~7 档模型。
//
// 回归背景：opendesign/deepseek-v4.1-flash 返回 low/high/max 三档，
// gpt-6-sol 返回 low/medium/high/xhigh/max/ultra；旧实现把前者压成两档、
// 后者压成三档，用户刷新模型后设置页与 Composer 都少档。
func TestListRemoteModelsKeepsWideReasoningLevels(t *testing.T) {
	const body = `{"data":[
		{"id":"opendesign/deepseek-v4.1-flash","reasoning":true,
		 "reasoning_levels":["low","high","max"],
		 "supported_reasoning_levels":[{"effort":"low"},{"effort":"high"},{"effort":"max"}]},
		{"id":"auto/gpt-6-sol","reasoning":true,
		 "reasoning_levels":["low","medium","high","xhigh","max","ultra"]},
		{"id":"workbuddy/deepseek-v4.1-flash","reasoning":true,
		 "reasoning_levels":["none","low","high","max"]}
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
	byID := map[string][]string{}
	for _, m := range models {
		byID[m.ID] = m.ReasoningLevels
	}

	want := map[string][]string{
		"opendesign/deepseek-v4.1-flash": {"low", "high", "max"},
		"auto/gpt-6-sol":                 {"low", "medium", "high", "xhigh", "max", "ultra"},
		"workbuddy/deepseek-v4.1-flash":  {"none", "low", "high", "max"},
	}
	for id, expected := range want {
		got := byID[id]
		if len(got) != len(expected) {
			t.Fatalf("%s levels = %v, want %v", id, got, expected)
		}
		for i := range expected {
			if got[i] != expected[i] {
				t.Fatalf("%s levels[%d] = %q, want %q (all=%v)", id, i, got[i], expected[i], got)
			}
		}
	}
}

// TestListRemoteModelsOpenRouterArchitecture 验证 OpenRouter 的
// architecture.output_modalities 也能识别出图能力（字段名与 NewAPI 不同）。
func TestListRemoteModelsOpenRouterArchitecture(t *testing.T) {
	const body = `{"data":[
		{"id":"google/gemini-2.5-flash-image-preview",
		 "architecture":{"input_modalities":["text","image"],"output_modalities":["image","text"]}},
		{"id":"openai/gpt-4o",
		 "architecture":{"input_modalities":["text","image"],"output_modalities":["text"]}}
	]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	models, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, APIKey: "sk-test", Protocol: "openai",
	})
	if err != nil {
		t.Fatalf("ListRemoteModels: %v", err)
	}
	byID := map[string]config.ModelSpec{}
	for _, m := range models {
		byID[m.ID] = m
	}
	gemini := byID["google/gemini-2.5-flash-image-preview"]
	if !gemini.SupportsImageOutput {
		t.Error("output_modalities 含 image，应识别为支持出图")
	}
	if !gemini.SupportsVision {
		t.Error("input_modalities 含 image，应识别为支持视觉")
	}
	gpt := byID["openai/gpt-4o"]
	if !gpt.SupportsVision || gpt.SupportsImageOutput {
		t.Errorf("gpt-4o = vision:%v output:%v，应只读不写", gpt.SupportsVision, gpt.SupportsImageOutput)
	}
}

// 远端没有 type 字段时按命名族归类；显式声明优先。
func TestListRemoteModelsClassifiesEmbeddingModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[
			{"id":"glm-4-flash","object":"model"},
			{"id":"mistral/mistral-embed","object":"model"},
			{"id":"something-unknown","object":"model","type":"embedding"}
		]}`))
	}))
	defer srv.Close()

	models, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, ModelName: "glm-4-flash",
	})
	if err != nil {
		t.Fatalf("ListRemoteModels: %v", err)
	}
	byID := map[string]config.ModelSpec{}
	for _, m := range models {
		byID[m.ID] = m
	}
	if byID["glm-4-flash"].Kind != "" {
		t.Errorf("glm-4-flash should stay a chat model, got kind %q", byID["glm-4-flash"].Kind)
	}
	if byID["mistral/mistral-embed"].Kind != config.ModelKindEmbedding {
		t.Error("mistral-embed should be classified by name")
	}
	if byID["something-unknown"].Kind != config.ModelKindEmbedding {
		t.Error("explicit type=embedding should win")
	}
}

// 网关的 kind 字段与 ?kind=embedding 过滤：嵌入模型必须能被自动发现。
func TestListRemoteModelsDiscoversEmbeddingKind(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		if r.URL.Query().Get("kind") == "embedding" {
			_, _ = w.Write([]byte(`{"data":[{"id":"mistral/mistral-embed","kind":"embedding"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"auto/glm-5.2"}]}`))
	}))
	defer srv.Close()

	models, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, Protocol: "openai",
	})
	if err != nil {
		t.Fatalf("ListRemoteModels: %v", err)
	}
	var emb []string
	for _, m := range models {
		if m.IsEmbedding() {
			emb = append(emb, m.ID)
		}
	}
	if len(emb) != 1 || emb[0] != "mistral/mistral-embed" {
		t.Fatalf("embedding models = %v, want [mistral/mistral-embed]", emb)
	}
	if len(paths) != 2 || !strings.Contains(paths[1], "kind=embedding") {
		t.Errorf("requests = %v, want a second request with kind=embedding", paths)
	}
}

// Anthropic 原生协议不支持用途过滤，不应多发一次请求。
func TestListRemoteModelsSkipsEmbeddingProbeForAnthropic(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-sonnet-4-5"}]}`))
	}))
	defer srv.Close()

	if _, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, Protocol: "anthropic",
	}); err != nil {
		t.Fatalf("ListRemoteModels: %v", err)
	}
	if len(paths) != 1 {
		t.Errorf("requests = %v, want exactly one for Anthropic", paths)
	}
}

// TestListRemoteModelsRequestsAllKinds 守住「拉全所有用途」：
// Magpie 等网关的 /models 默认只返回对话模型，必须带 kind=all，
// 否则嵌入/图像/语音模型都拉不到。
func TestListRemoteModelsRequestsAllKinds(t *testing.T) {
	// 只记录主请求：随后的 ?kind=embedding 兼容探测不算。
	var firstKind string
	first := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if first {
			firstKind = r.URL.Query().Get("kind")
			first = false
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"}]}`))
	}))
	defer srv.Close()

	if _, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, Protocol: "openai",
	}); err != nil {
		t.Fatalf("ListRemoteModels: %v", err)
	}
	if firstKind != "all" {
		t.Fatalf("first kind query = %q, want all", firstKind)
	}
}

// TestListRemoteModelsFallsBackWhenKindRejected 守住兼容性：
// 个别严格端点会拒绝未知 query，必须去掉参数重试而不是整个拉取失败。
func TestListRemoteModelsFallsBackWhenKindRejected(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.RawQuery)
		if r.URL.Query().Get("kind") != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"unknown query kind"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"}]}`))
	}))
	defer srv.Close()

	models, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, Protocol: "openai",
	})
	if err != nil {
		t.Fatalf("ListRemoteModels: %v", err)
	}
	if len(models) != 1 || models[0].ID != "gpt-4o" {
		t.Fatalf("models = %+v, want gpt-4o", models)
	}
	if len(calls) < 2 || calls[0] == "" {
		t.Fatalf("requests = %v, want a kind=all try then a bare retry", calls)
	}
}

// TestListRemoteModelsClassifiesGatewayKinds 守住网关条目的用途归类：
// kind=image 标成纯图片模型、kind=video 略过、kind=transcription 进语音。
func TestListRemoteModelsClassifiesGatewayKinds(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("kind") == "embedding" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[
			{"id":"chat-1","kind":"chat"},
			{"id":"img-1","kind":"image"},
			{"id":"vid-1","kind":"video"},
			{"id":"stt-1","kind":"transcription"}
		]}`))
	}))
	defer srv.Close()

	models, err := ListRemoteModels(context.Background(), config.ModelConfig{
		BaseURL: srv.URL, Protocol: "openai",
	})
	if err != nil {
		t.Fatalf("ListRemoteModels: %v", err)
	}
	byID := map[string]config.ModelSpec{}
	for _, m := range models {
		byID[m.ID] = m
	}
	if _, ok := byID["vid-1"]; ok {
		t.Fatal("video model should be skipped")
	}
	if !byID["img-1"].ImageGeneration {
		t.Fatal("kind=image model should be marked as pure image generation")
	}
	if byID["stt-1"].Kind != config.ModelKindTranscription {
		t.Fatalf("stt kind = %q, want transcription", byID["stt-1"].Kind)
	}
}
