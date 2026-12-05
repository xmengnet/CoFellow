package model

import (
	"encoding/json"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// 本文件回归 toggle / budget 形态的下发正确性。
//
// 核心约束（docs/config/model-catalog-spec.md §6.4）：
// toggle 形态的 "enabled" 绝不能出现在 reasoning_effort 里。
// 严格校验的上游（OpenAI 官方、部分国产中转）会因此直接 400。

// TestToggleNeverSendsReasoningEffort 验证 toggle 形态不发 strength 字段。
func TestToggleNeverSendsReasoningEffort(t *testing.T) {
	for _, level := range []string{config.ReasoningNone, config.ReasoningEnabled} {
		cfg := Config{
			Protocol:        config.ProtocolOpenAI,
			Model:           "glm-5.3-flash",
			ReasoningMode:   config.ModelReasoningModeToggle,
			ReasoningLevel:  level,
			ReasoningLevels: []string{config.ReasoningNone, config.ReasoningEnabled},
		}
		body := map[string]any{}
		applyReasoningMap(body, cfg)

		if v, ok := body["reasoning_effort"]; ok {
			t.Errorf("level=%s: 不应下发 reasoning_effort，got %v", level, v)
		}
		if r, ok := body["reasoning"]; ok {
			t.Errorf("level=%s: 不应下发 reasoning 对象，got %v", level, r)
		}
	}
}

// TestToggleSendsThinkingObject 验证 toggle 形态下发 thinking.{type}。
func TestToggleSendsThinkingObject(t *testing.T) {
	cases := []struct {
		level     string
		wantType  string
		enableVal any // enable_thinking 的期望值；nil 表示不检查
	}{
		{config.ReasoningNone, "disabled", nil},
		{config.ReasoningEnabled, "enabled", true},
	}
	for _, c := range cases {
		cfg := Config{
			Protocol:        config.ProtocolOpenAI,
			Model:           "glm-5.3-flash",
			ReasoningMode:   config.ModelReasoningModeToggle,
			ReasoningLevel:  c.level,
			ReasoningLevels: []string{config.ReasoningNone, config.ReasoningEnabled},
		}
		body := map[string]any{}
		if !applyReasoningMap(body, cfg) {
			t.Fatalf("level=%s: 应下发字段", c.level)
		}
		thinking, ok := body["thinking"].(map[string]any)
		if !ok {
			t.Fatalf("level=%s: 缺少 thinking 字段，body=%v", c.level, body)
		}
		if thinking["type"] != c.wantType {
			t.Errorf("level=%s: thinking.type = %v, want %v", c.level, thinking["type"], c.wantType)
		}
		if c.level == config.ReasoningEnabled {
			if v, ok := body["enable_thinking"]; !ok || v != true {
				t.Errorf("开启时 enable_thinking 应为 true，got %v (present=%v)", v, ok)
			}
		}
	}
}

// TestQwenToggleUsesEnableThinking 验证 Qwen 族走布尔开关而不是 thinking 对象。
//
// Qwen 系中转只认 enable_thinking；给它们塞 thinking:{type:...} 会被忽略，
// 表现为「切了开关但模型仍然思考」。
func TestQwenToggleUsesEnableThinking(t *testing.T) {
	for _, model := range []string{"qwen3.5-plus", "auto/qwen3-max", "qwen-plus"} {
		for _, level := range []string{config.ReasoningNone, config.ReasoningEnabled} {
			cfg := Config{
				Protocol:        config.ProtocolOpenAI,
				Model:           model,
				ReasoningMode:   config.ModelReasoningModeToggle,
				ReasoningLevel:  level,
				ReasoningLevels: []string{config.ReasoningNone, config.ReasoningEnabled},
			}
			body := map[string]any{}
			if !applyReasoningMap(body, cfg) {
				t.Fatalf("%s level=%s: 应下发字段", model, level)
			}
			want := level == config.ReasoningEnabled
			if v, ok := body["enable_thinking"]; !ok || v != want {
				t.Errorf("%s level=%s: enable_thinking = %v (present=%v), want %v", model, level, v, ok, want)
			}
			if _, ok := body["thinking"]; ok {
				t.Errorf("%s level=%s: Qwen 不应同时下发 thinking 对象", model, level)
			}
		}
	}
}

// TestModeDrivesDefaultMap 验证形态推断优先于协议默认。
//
// 若形态不参与映射选择，toggle 模型会走协议默认（reasoning_effort），
// 于是 "enabled" 被当成强度值发出去——这就是改造前 toggle 模型 400 的根因。
func TestModeDrivesDefaultMap(t *testing.T) {
	cases := []struct {
		mode     string
		protocol string
		model    string
		wantMap  ReasoningMap
	}{
		{config.ModelReasoningModeToggle, config.ProtocolOpenAI, "glm-5.3-flash", ReasoningMapThinkingToggle},
		{config.ModelReasoningModeToggle, config.ProtocolOpenAI, "qwen3-max", ReasoningMapEnableThinking},
		// budget 形态只在 Anthropic 协议下有意义；其他协议退回「不下发」。
		{config.ModelReasoningModeBudget, config.ProtocolAnthropic, "claude-sonnet-4-5", ReasoningMapThinkingBudget},
		{config.ModelReasoningModeBudget, config.ProtocolOpenAI, "claude-sonnet-4-5", ReasoningMapNone},
		{config.ModelReasoningModeAlways, config.ProtocolOpenAI, "kimi-k2.7-code", ReasoningMapNone},
		// levels 形态沿用协议默认：Chat Completions 用 reasoning_effort。
		{config.ModelReasoningModeLevels, config.ProtocolOpenAI, "gpt-6-luna", ReasoningMapEffort},
	}
	for _, c := range cases {
		cfg := Config{
			Protocol:      c.protocol,
			Model:         c.model,
			ReasoningMode: c.mode,
		}
		if got := resolvedReasoningMap(cfg); got != c.wantMap {
			t.Errorf("mode=%s protocol=%s model=%s: map = %q, want %q",
				c.mode, c.protocol, c.model, got, c.wantMap)
		}
	}
}

// TestExplicitMapWinsOverMode 验证用户显式选择的映射不被形态推断覆盖。
//
// 用户手选「不下发」是为了排查 400，若被形态推断改回 thinking.toggle，
// 这个排查开关就完全失效了。
func TestExplicitMapWinsOverMode(t *testing.T) {
	cfg := Config{
		Protocol:      config.ProtocolOpenAI,
		Model:         "glm-5.3-flash",
		ReasoningMode: config.ModelReasoningModeToggle,
		ReasoningMap:  string(ReasoningMapNone),
	}
	if got := resolvedReasoningMap(cfg); got != ReasoningMapNone {
		t.Fatalf("显式 none 被覆盖: %q", got)
	}
	body := map[string]any{}
	if applyReasoningMap(body, cfg) {
		t.Fatalf("显式不下发时不应写字段，body=%v", body)
	}
}

// TestAlwaysModeSendsNothing 验证始终思考的模型不加任何字段。
func TestAlwaysModeSendsNothing(t *testing.T) {
	cfg := Config{
		Protocol:        config.ProtocolOpenAI,
		Model:           "kimi-k2.7-code",
		ReasoningMode:   config.ModelReasoningModeAlways,
		ReasoningLevel:  config.ReasoningEnabled,
		ReasoningLevels: []string{config.ReasoningEnabled},
	}
	body := map[string]any{}
	if applyReasoningMap(body, cfg) {
		t.Fatalf("always 形态不应下发字段，body=%v", body)
	}
}

// TestLevelsModeStillSendsEffort 验证可调档形态行为不变。
//
// 改造不能碰既有正确路径：声明了 low/high/max 的模型仍必须原值透传。
func TestLevelsModeStillSendsEffort(t *testing.T) {
	for _, level := range []string{"low", "high", "max"} {
		cfg := Config{
			Protocol:        config.ProtocolOpenAI,
			Model:           "glm-5.3-flash",
			ReasoningMode:   config.ModelReasoningModeLevels,
			ReasoningLevel:  level,
			ReasoningLevels: []string{"low", "high", "max"},
		}
		body := map[string]any{}
		if !applyReasoningMap(body, cfg) {
			t.Fatalf("level=%s: 应下发 reasoning_effort", level)
		}
		if body["reasoning_effort"] != level {
			t.Errorf("level=%s: reasoning_effort = %v", level, body["reasoning_effort"])
		}
	}
}

// TestBudgetModeEmitsBudgetTokens 验证预算形态换算成 budget_tokens。
func TestBudgetModeEmitsBudgetTokens(t *testing.T) {
	cfg := Config{
		Protocol:        config.ProtocolAnthropic,
		Model:           "claude-sonnet-4-5",
		MaxTokens:       8192,
		ReasoningMode:   config.ModelReasoningModeBudget,
		ReasoningLevel:  config.ReasoningHigh,
		ReasoningLevels: []string{"none", "low", "medium", "high"},
	}
	body := map[string]any{}
	if !applyReasoningMap(body, cfg) {
		t.Fatalf("budget 形态应下发 thinking.budget_tokens")
	}
	thinking, ok := body["thinking"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 thinking 字段: %v", body)
	}
	budget, ok := thinking["budget_tokens"].(int)
	if !ok || budget <= 0 {
		t.Fatalf("budget_tokens 异常: %v", thinking["budget_tokens"])
	}
	if budget < 1024 {
		t.Errorf("budget_tokens 必须 ≥1024，got %d", budget)
	}
	if budget >= cfg.MaxTokens {
		t.Errorf("budget_tokens 必须 < max_tokens，got %d >= %d", budget, cfg.MaxTokens)
	}
}

// TestBudgetModeNoneDisablesThinking 验证预算形态的「关闭」档。
func TestBudgetModeNoneDisablesThinking(t *testing.T) {
	cfg := Config{
		Protocol:        config.ProtocolAnthropic,
		Model:           "claude-sonnet-4-5",
		MaxTokens:       8192,
		ReasoningMode:   config.ModelReasoningModeBudget,
		ReasoningLevel:  config.ReasoningNone,
		ReasoningLevels: []string{"none", "low", "medium", "high"},
	}
	body := map[string]any{}
	if applyReasoningMap(body, cfg) {
		t.Fatalf("关闭档不应下发任何思考字段，body=%v", body)
	}
}

// TestReasoningMapPreviewMatchesToggle 验证设置页预览与实际下发一致。
//
// 预览是用户判断「这个映射会发什么」的唯一依据，
// 预览与实现不同源就会出现「下拉写着 A、请求发的是 B」。
func TestReasoningMapPreviewMatchesToggle(t *testing.T) {
	preview := ReasoningMapPreview(ReasoningMapThinkingToggle)
	var parsed map[string]any
	if err := json.Unmarshal([]byte(preview), &parsed); err != nil {
		t.Fatalf("预览不是合法 JSON: %q", preview)
	}
	if _, ok := parsed["thinking"]; !ok {
		t.Fatalf("thinking.toggle 预览缺少 thinking 字段: %s", preview)
	}
	if strings.Contains(preview, "reasoning_effort") {
		t.Fatalf("thinking.toggle 预览不应含 reasoning_effort: %s", preview)
	}
}

// TestOHighLevelNotConfusedWithEnabled 验证强度档与开关值不会互相污染。
func TestHighLevelNotConfusedWithEnabled(t *testing.T) {
	// high 走 effort，enabled 走开关：同一个模型不可能两者并存，
	// 但判定逻辑必须各自正确，否则归一化一旦写错就会静默互串。
	if config.IsToggleLevel("high") {
		t.Fatalf("high 不应被当成开关值")
	}
	if !config.IsToggleLevel(config.ReasoningEnabled) {
		t.Fatalf("enabled 应被当成开关值")
	}
}
