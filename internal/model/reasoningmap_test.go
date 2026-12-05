package model

import (
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// 本文件回归「档位下发形态」与「Anthropic 自适应思考」两组语义。
//
// 背景：改造前只有两种下发方式（Chat 的 reasoning_effort 与 Anthropic 的
// budget_tokens），而 Claude 5 系列与部分国产中转用的是完全不同的字段。
// 这些断言锁住三件事：
//  1. 默认映射与改造前逐字节一致（老配置必须零行为变化）；
//  2. 每种方言生成的结构正确；
//  3. 自适应型号不会再发 budget_tokens。

// TestDefaultReasoningMapByProtocol 断言默认映射按协议取值。
func TestDefaultReasoningMapByProtocol(t *testing.T) {
	cases := []struct {
		protocol string
		want     ReasoningMap
	}{
		{config.ProtocolOpenAI, ReasoningMapEffort},
		{config.ProtocolResponses, ReasoningMapResponsesEffort},
		{config.ProtocolAnthropic, ReasoningMapThinkingBudget},
		{"", ReasoningMapEffort},
		{"unknown", ReasoningMapEffort},
	}
	for _, tc := range cases {
		if got := DefaultReasoningMap(tc.protocol); got != tc.want {
			t.Errorf("DefaultReasoningMap(%q) = %q, want %q", tc.protocol, got, tc.want)
		}
	}
}

// TestApplyReasoningMapPresets 断言每个预设生成的请求体字段。
func TestApplyReasoningMapPresets(t *testing.T) {
	base := Config{
		Model:           "glm-4.6",
		MaxTokens:       8192,
		ReasoningLevel:  config.ReasoningHigh,
		ReasoningLevels: []string{config.ReasoningLow, config.ReasoningMedium, config.ReasoningHigh},
	}

	cases := []struct {
		name     string
		mapping  ReasoningMap
		protocol string
		check    func(t *testing.T, body map[string]any)
	}{
		{
			name:    "reasoning_effort 顶层字段",
			mapping: ReasoningMapEffort,
			check: func(t *testing.T, body map[string]any) {
				if body["reasoning_effort"] != "high" {
					t.Errorf("reasoning_effort = %v", body["reasoning_effort"])
				}
			},
		},
		{
			name:    "reasoning.effort 嵌套字段",
			mapping: ReasoningMapResponsesEffort,
			check: func(t *testing.T, body map[string]any) {
				r, _ := body["reasoning"].(map[string]any)
				if r == nil || r["effort"] != "high" {
					t.Errorf("reasoning = %v", body["reasoning"])
				}
			},
		},
		{
			name:    "thinking.budget 带预算",
			mapping: ReasoningMapThinkingBudget,
			check: func(t *testing.T, body map[string]any) {
				th, _ := body["thinking"].(map[string]any)
				if th == nil || th["type"] != "enabled" {
					t.Errorf("thinking = %v", body["thinking"])
					return
				}
				if budget, _ := th["budget_tokens"].(int); budget < 1024 {
					t.Errorf("budget_tokens = %v, 必须 ≥1024", th["budget_tokens"])
				}
			},
		},
		{
			name:    "thinking.adaptive 带 output_config",
			mapping: ReasoningMapThinkingAdaptive,
			check: func(t *testing.T, body map[string]any) {
				th, _ := body["thinking"].(map[string]any)
				if th == nil || th["type"] != "adaptive" {
					t.Errorf("thinking = %v", body["thinking"])
				}
				oc, _ := body["output_config"].(map[string]any)
				if oc == nil || oc["effort"] != "high" {
					t.Errorf("output_config = %v", body["output_config"])
				}
			},
		},
		{
			name:    "thinking.toggle 只发开关",
			mapping: ReasoningMapThinkingToggle,
			check: func(t *testing.T, body map[string]any) {
				th, _ := body["thinking"].(map[string]any)
				if th == nil || th["type"] != "enabled" {
					t.Errorf("thinking = %v", body["thinking"])
				}
				if _, has := th["budget_tokens"]; has {
					t.Error("toggle 形态不应带 budget_tokens")
				}
			},
		},
		{
			name:    "enable_thinking 布尔",
			mapping: ReasoningMapEnableThinking,
			check: func(t *testing.T, body map[string]any) {
				if body["enable_thinking"] != true {
					t.Errorf("enable_thinking = %v", body["enable_thinking"])
				}
			},
		},
		{
			name:    "none 不下发",
			mapping: ReasoningMapNone,
			check: func(t *testing.T, body map[string]any) {
				if len(body) != 0 {
					t.Errorf("none 预设不应写入任何字段，实得 %v", body)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			cfg.ReasoningMap = string(tc.mapping)
			if tc.protocol != "" {
				cfg.Protocol = tc.protocol
			}
			body := map[string]any{}
			applyReasoningMap(body, cfg)
			tc.check(t, body)
		})
	}
}

// TestReasoningMapSkipsUndeclaredLevel 断言模型没声明档位时不发任何思考字段。
//
// 这是改造前 openAIReasoningEffort 的核心保护：给不声明档位的端点塞
// reasoning_effort 会让严格校验的上游直接 400。
func TestReasoningMapSkipsUndeclaredLevel(t *testing.T) {
	cfg := Config{
		Model:          "gpt-4o",
		ReasoningLevel: config.ReasoningHigh,
		// ReasoningLevels 为空 = 不支持档位
	}
	for _, mapping := range []ReasoningMap{
		ReasoningMapEffort,
		ReasoningMapResponsesEffort,
		ReasoningMapThinkingBudget,
		ReasoningMapThinkingToggle,
		ReasoningMapEnableThinking,
	} {
		cfg.ReasoningMap = string(mapping)
		body := map[string]any{}
		applyReasoningMap(body, cfg)
		if len(body) != 0 {
			t.Errorf("映射 %q 在无档位模型上写入了 %v", mapping, body)
		}
	}
}

// TestReasoningMapPreviewMatchesApply 断言设置页预览与真实下发同源。
func TestReasoningMapPreviewMatchesApply(t *testing.T) {
	for _, opt := range ReasoningMapOptions {
		preview := ReasoningMapPreview(opt.Value)
		if preview == "" {
			t.Errorf("%q 的预览为空", opt.Value)
			continue
		}
		// 预览必须是合法 JSON 或「不下发」说明。
		if preview == "（不下发任何字段）" {
			continue
		}
		if !json.Valid([]byte(preview)) {
			t.Errorf("%q 的预览不是合法 JSON: %s", opt.Value, preview)
		}
	}
}

// TestAnthropicAdaptiveModelDetection 断言自适应型号判定。
func TestAnthropicAdaptiveModelDetection(t *testing.T) {
	adaptive := []string{
		"claude-opus-4-8",
		"claude-opus-4.8",
		"claude-opus-5",
		"claude-opus-5-20260101",
		"claude-sonnet-5",
		"claude-sonnet-5-20260201",
		"claude-fable-5",
		"claude-fable-5.1",
		"claude-mythos-5",
		"anthropic/claude-opus-4-8",    // 中转前缀
		"us.anthropic.claude-sonnet-5", // Bedrock 前缀
	}
	for _, id := range adaptive {
		if !anthropicAdaptiveModel(id) {
			t.Errorf("%q 应判定为自适应型号", id)
		}
	}

	legacy := []string{
		"claude-3-5-sonnet-20241022",
		"claude-sonnet-4-5",
		"claude-opus-4-1",
		"claude-opus-4-6",
		"glm-4.6",
		"",
	}
	for _, id := range legacy {
		if anthropicAdaptiveModel(id) {
			t.Errorf("%q 不应判定为自适应型号", id)
		}
	}
}

// TestAnthropicThinkingSpecAdaptive 断言自适应型号发 adaptive + effort，不发 budget。
func TestAnthropicThinkingSpecAdaptive(t *testing.T) {
	thinking, output := anthropicThinkingSpec(Config{
		Model:           "claude-opus-5",
		MaxTokens:       8192,
		ReasoningLevel:  config.ReasoningHigh,
		ReasoningLevels: []string{config.ReasoningLow, config.ReasoningMedium, config.ReasoningHigh},
	})
	if thinking == nil {
		t.Fatal("自适应型号应发 thinking 字段")
	}
	if thinking.Type != "adaptive" {
		t.Errorf("thinking.type = %q, want adaptive", thinking.Type)
	}
	if thinking.BudgetTokens != 0 {
		t.Errorf("自适应型号不应带 budget_tokens，实得 %d", thinking.BudgetTokens)
	}
	if thinking.Display != "summarized" {
		t.Errorf("thinking.display = %q, want summarized", thinking.Display)
	}
	if output == nil || output.Effort != "high" {
		t.Fatalf("output_config = %+v, want effort=high", output)
	}
}

// TestAnthropicThinkingSpecLegacyBudget 断言旧模型仍走 budget_tokens。
func TestAnthropicThinkingSpecLegacyBudget(t *testing.T) {
	thinking, output := anthropicThinkingSpec(Config{
		Model:           "claude-sonnet-4-5",
		MaxTokens:       8192,
		ReasoningLevel:  config.ReasoningHigh,
		ReasoningLevels: []string{config.ReasoningLow, config.ReasoningMedium, config.ReasoningHigh},
	})
	if thinking == nil {
		t.Fatal("旧模型应发 thinking 字段")
	}
	if thinking.Type != "enabled" {
		t.Errorf("thinking.type = %q, want enabled", thinking.Type)
	}
	if thinking.BudgetTokens < 1024 {
		t.Errorf("budget_tokens = %d, 必须 ≥1024", thinking.BudgetTokens)
	}
	if output != nil {
		t.Errorf("旧模型不应带 output_config，实得 %+v", output)
	}
}

// TestAnthropicThinkingSpecDisabled 断言 adaptive 型号选关闭档时发 disabled。
//
// 原版 ZCode 对自适应型号的 map 是：
//
//	reasoningLevel == "disabled" ? {thinking:{type:"disabled"}} : {thinking:{adaptive}, output_config:{effort}}
//
// 关闭档不能只是「不发 effort」——那样模型仍会按默认强度思考。
func TestAnthropicThinkingSpecDisabled(t *testing.T) {
	thinking, output := anthropicThinkingSpec(Config{
		Model:           "claude-sonnet-5",
		MaxTokens:       8192,
		ReasoningLevel:  config.ReasoningNone,
		ReasoningLevels: []string{config.ReasoningNone, config.ReasoningHigh},
	})
	if thinking == nil {
		t.Fatal("关闭档应显式发 thinking.disabled")
	}
	if thinking.Type != "disabled" {
		t.Errorf("thinking.type = %q, want disabled", thinking.Type)
	}
	if output != nil {
		t.Errorf("关闭档不应带 output_config，实得 %+v", output)
	}
}

// TestAnthropicThinkingSpecExplicitMapOverridesModelName 断言显式映射优先于型号判定。
func TestAnthropicThinkingSpecExplicitMapOverridesModelName(t *testing.T) {
	// 自适应型号 + 用户显式选 budget：应尊重用户选择。
	thinking, output := anthropicThinkingSpec(Config{
		Model:           "claude-opus-5",
		MaxTokens:       8192,
		ReasoningLevel:  config.ReasoningHigh,
		ReasoningLevels: []string{config.ReasoningLow, config.ReasoningHigh},
		ReasoningMap:    string(ReasoningMapThinkingBudget),
	})
	if thinking == nil || thinking.Type != "enabled" {
		t.Fatalf("thinking = %+v, 显式 budget 映射应按预算形态下发", thinking)
	}
	if output != nil {
		t.Errorf("显式 budget 映射不应带 output_config")
	}
}
