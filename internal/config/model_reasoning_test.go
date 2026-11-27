package config

import "testing"

// TestEnrichModelReasoningUsesCatalog 验证目录能补上空档位的模型。
//
// 用户的实际场景：magpie / new-api 这类中转的 /models 不返回 reasoning_levels，
// 刷新后模型全是空档位。补全要让它们拿到与 models.dev 一致的档位。
func TestEnrichModelReasoningUsesCatalog(t *testing.T) {
	cases := []struct {
		provider, model string
		wantMode        string
		wantSource      string
		wantLevels      []string
	}{
		{"zai", "glm-5.3-flash", ModelReasoningModeLevels, "catalog", []string{"low", "high", "max"}},
		{"openai", "gpt-6-luna", ModelReasoningModeLevels, "catalog", []string{"none", "low", "medium", "high", "xhigh", "max"}},
		{"zhipu", "glm-4.6", ModelReasoningModeToggle, "catalog", []string{"none", "enabled"}},
	}
	for _, c := range cases {
		spec := &ModelSpec{ID: c.model}
		if !EnrichModelReasoning(c.provider, spec) {
			t.Fatalf("%s/%s: 应发生补全", c.provider, c.model)
		}
		if spec.ReasoningMode != c.wantMode {
			t.Errorf("%s/%s: mode = %q, want %q", c.provider, c.model, spec.ReasoningMode, c.wantMode)
		}
		if spec.ReasoningSource != c.wantSource {
			t.Errorf("%s/%s: source = %q, want %q", c.provider, c.model, spec.ReasoningSource, c.wantSource)
		}
		if len(spec.ReasoningLevels) != len(c.wantLevels) {
			t.Fatalf("%s/%s: levels = %v, want %v", c.provider, c.model, spec.ReasoningLevels, c.wantLevels)
		}
		for i := range c.wantLevels {
			if spec.ReasoningLevels[i] != c.wantLevels[i] {
				t.Errorf("%s/%s: levels[%d] = %q, want %q", c.provider, c.model, i, spec.ReasoningLevels[i], c.wantLevels[i])
			}
		}
	}
}

// TestEnrichModelReasoningKeepsManualLevels 验证手填档位不被目录覆盖。
//
// 这是最重要的一条约束：用户在设置页辛苦填的档位，刷新模型列表或重启后
// 不能因为目录里是另一套值就被冲掉。
func TestEnrichModelReasoningKeepsManualLevels(t *testing.T) {
	spec := &ModelSpec{
		ID:              "gpt-6-luna",
		ReasoningLevels: []string{"low", "high"},
		ReasoningMode:   ModelReasoningModeLevels,
		ReasoningSource: "manual",
	}
	if EnrichModelReasoning("openai", spec) {
		t.Fatalf("不应覆盖手填档位，got %+v", spec)
	}
	if len(spec.ReasoningLevels) != 2 || spec.ReasoningSource != "manual" {
		t.Fatalf("手填值被改动: %+v", spec)
	}
}

// TestEnrichModelReasoningUnknownModel 验证查不到时什么都不做。
//
// 不能因为「补全失败」就写个空档位 + mode=none 上去：那会让 UI 从
// 「未知」变成「明确不支持」，而这两件事的语义不同（见 spec §6.3）。
func TestEnrichModelReasoningUnknownModel(t *testing.T) {
	spec := &ModelSpec{ID: "totally-unknown-model-xyz"}
	if EnrichModelReasoning("custom-1", spec) {
		t.Fatalf("未知模型不应被补全: %+v", spec)
	}
	if spec.ReasoningMode != "" || len(spec.ReasoningLevels) != 0 || spec.ReasoningSource != "" {
		t.Fatalf("未知模型不应被写入任何字段: %+v", spec)
	}
}

// TestEnrichReasoningCoversAllProviders 验证批量补全会遍历所有供应商。
func TestEnrichReasoningCoversAllProviders(t *testing.T) {
	cfg := &AppConfig{
		Providers: []ProviderConfig{
			{ID: "zai", Models: []ModelSpec{{ID: "glm-5.3"}}},
			{ID: "deepseek", Models: []ModelSpec{{ID: "deepseek-v4-flash"}, {ID: "unheard-of"}}},
		},
	}
	n := cfg.EnrichReasoning()
	if n != 2 {
		t.Fatalf("补全数量 = %d, want 2（glm-5.3 与 deepseek-v4-flash）", n)
	}
	if cfg.Providers[0].Models[0].ReasoningMode == "" {
		t.Errorf("zai/glm-5.3 未被补全")
	}
	if cfg.Providers[1].Models[0].ReasoningMode == "" {
		t.Errorf("deepseek/deepseek-v4-flash 未被补全")
	}
	// 未知模型保持未知。
	if cfg.Providers[1].Models[1].ReasoningMode != "" {
		t.Errorf("未知模型不应被补全: %+v", cfg.Providers[1].Models[1])
	}
}

// TestEffectiveReasoningMode 验证能力形态推断。
//
// 历史配置没有 ReasoningMode 字段，需要按档位列表回推，否则升级后
// 所有老配置的 UI 都会退化成「未知」。
func TestEffectiveReasoningMode(t *testing.T) {
	cases := []struct {
		name string
		spec ModelSpec
		want string
	}{
		{"无档位视为不支持", ModelSpec{}, ModelReasoningModeNone},
		{"三档视为可调档", ModelSpec{ReasoningLevels: []string{"low", "medium", "high"}}, ModelReasoningModeLevels},
		{"单 enabled 视为始终思考", ModelSpec{ReasoningLevels: []string{"enabled"}}, ModelReasoningModeAlways},
		{"none+enabled 视为开关", ModelSpec{ReasoningLevels: []string{"none", "enabled"}}, ModelReasoningModeToggle},
		{"显式 mode 优先", ModelSpec{ReasoningMode: ModelReasoningModeBudget, ReasoningLevels: []string{"low", "high"}}, ModelReasoningModeBudget},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := EffectiveReasoningMode(c.spec); got != c.want {
				t.Fatalf("EffectiveReasoningMode(%+v) = %q, want %q", c.spec, got, c.want)
			}
		})
	}
}

// TestIsToggleLevel 验证 toggle 开关值识别。
func TestIsToggleLevel(t *testing.T) {
	for _, level := range []string{"enabled", "Enabled", " enabled ", "on", "true"} {
		if !IsToggleLevel(level) {
			t.Errorf("%q 应识别为开关值", level)
		}
	}
	for _, level := range []string{"none", "low", "high", "max", ""} {
		if IsToggleLevel(level) {
			t.Errorf("%q 不应识别为开关值", level)
		}
	}
}

// TestReasoningModeFieldsRoundTrip 验证新字段能写盘并读回。
//
// wire schema 漏字段会导致「设置页改了、重启后丢失」这类只在保存路径失效的问题。
func TestReasoningModeFieldsRoundTrip(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Providers = []ProviderConfig{{
		ID: "zai", BaseURL: "https://api.z.ai/api/anthropic", APIKey: "k",
		Models: []ModelSpec{{
			ID:              "glm-5.3-flash",
			ReasoningLevels: []string{"low", "high", "max"},
			ReasoningMode:   ModelReasoningModeLevels,
			ReasoningSource: "catalog",
		}},
	}}
	raw, err := cfg.MarshalJSON()
	if err != nil {
		t.Fatalf("序列化: %v", err)
	}
	var back AppConfig
	if err := back.UnmarshalJSON(raw); err != nil {
		t.Fatalf("反序列化: %v", err)
	}
	m, ok := back.FindProvider("zai")
	if !ok || len(m.Models) == 0 {
		t.Fatalf("读回的供应商不完整: %+v", back.Providers)
	}
	spec := m.Models[0]
	if spec.ReasoningMode != ModelReasoningModeLevels {
		t.Errorf("reasoningMode 丢失: %q", spec.ReasoningMode)
	}
	if spec.ReasoningSource != "catalog" {
		t.Errorf("reasoningSource 丢失: %q", spec.ReasoningSource)
	}
}
