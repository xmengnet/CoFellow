package model

import (
	"strings"

	"zcode-go/internal/config"
)

// 本文件把「思考强度」档位翻译成各协议真正能发送的请求参数。
//
// 背景（2026-11-19）：`config.ModelConfig.ReasoningLevel` 与模型目录里的
// `ReasoningLevels` 早就在配置与 UI 里存在（Composer 的思考胶囊、设置页选择器），
// 但 `NewProvider` 只把 BaseURL/APIKey/Model/Temperature/MaxTokens 传进 `Config`，
// 请求体里没有任何思考字段——胶囊上的「高/中/低」是纯装饰，切了不影响实际推理深度。
//
// 两种协议的表达方式不同：
//   - OpenAI 兼容：`reasoning_effort`（low / medium / high）。并非所有兼容端点都认，
//     因此只在模型目录声明了 ReasoningLevels 时才发送，避免给不支持的端点塞未知字段；
//   - Anthropic 原生：`thinking: {type: "enabled", budget_tokens: N}`，
//     N 必须 ≥1024 且 ≤ max_tokens，因此按 max_tokens 比例换算。
//
// 归一化：档位值可能是 low/medium/high，也可能来自用户自定义供应商的自由文本。
// 未知值一律按「不发送」处理——宁可退回模型默认，也不要发一个供应商无法解析的字段。

// reasoningEffortLevels 是 OpenAI `reasoning_effort` 接受的取值。
var reasoningEffortLevels = map[string]string{
	config.ReasoningLow:    "low",
	config.ReasoningMedium: "medium",
	config.ReasoningHigh:   "high",
}

// normalizeReasoningLevel 把配置里的档位收敛成小写标准值；未知/空值返回空串。
func normalizeReasoningLevel(level string) string {
	normalized := strings.ToLower(strings.TrimSpace(level))
	if _, ok := reasoningEffortLevels[normalized]; !ok {
		return ""
	}
	return normalized
}

// openAIReasoningEffort 返回要写入 `reasoning_effort` 的值；不支持时返回空串。
// 以「模型目录是否声明了 ReasoningLevels」为能力开关：没声明的模型不发该字段。
func openAIReasoningEffort(cfg Config) string {
	if len(cfg.ReasoningLevels) == 0 {
		return ""
	}
	level := normalizeReasoningLevel(cfg.ReasoningLevel)
	if level == "" {
		return ""
	}
	return reasoningEffortLevels[level]
}

// anthropicThinkingBudget 把档位换算成 thinking 的 token 预算；不启用时返回 0。
//
// 约束（Anthropic 文档）：budget_tokens 必须 ≥1024，且 < max_tokens。
// 因此：
//   - max_tokens 不足 2048 时无法安全启用，直接返回 0（说明模型不适合开长思考）；
//   - 预算按 max_tokens 的三分之一（low）/二分之一（medium）/三分之二（high）取整，
//     并夹在 [1024, max_tokens-1024] 之间，保证思考后仍有输出空间。
func anthropicThinkingBudget(cfg Config) int {
	if len(cfg.ReasoningLevels) == 0 {
		return 0
	}
	level := normalizeReasoningLevel(cfg.ReasoningLevel)
	if level == "" {
		return 0
	}

	maxTokens := cfg.MaxTokens
	if maxTokens < 2048 {
		return 0
	}

	var ratio int
	switch level {
	case config.ReasoningLow:
		ratio = 1
	case config.ReasoningMedium:
		ratio = 2
	default:
		ratio = 3
	}
	budget := maxTokens * ratio / 6 // 1/6、2/6、3/6

	const minBudget = 1024
	upper := maxTokens - minBudget
	if budget < minBudget {
		budget = minBudget
	}
	if budget > upper {
		budget = upper
	}
	return budget
}
