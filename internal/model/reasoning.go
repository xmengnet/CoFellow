package model

import (
	"strings"

	"liyp.cc/cofellow/internal/config"
)

// 本文件把「思考强度」档位翻译成各协议真正能发送的请求参数。
//
// 背景（2026-11-19）：`config.ModelConfig.ReasoningLevel` 与模型目录里的
// `ReasoningLevels` 早就在配置与 UI 里存在（Composer 的思考胶囊、设置页选择器），
// 但 `NewProvider` 只把 BaseURL/APIKey/Model/Temperature/MaxTokens 传进 `Config`，
// 请求体里没有任何思考字段——胶囊上的「高/中/低」是纯装饰，切了不影响实际推理深度。
//
// 两种协议的表达方式不同：
//   - OpenAI 兼容：`reasoning_effort`。并非所有兼容端点都认，
//     因此只在模型目录声明了 ReasoningLevels 时才发送，避免给不支持的端点塞未知字段。
//     数值按模型目录原样透传：远端已经声明了 max/xhigh/ultra/none 等档位，
//     再收敛成 low/medium/high 会让四档模型退回两档，或把 max 静默变成不发字段。
//   - Anthropic 原生：`thinking: {type: "enabled", budget_tokens: N}`，
//     N 必须 ≥1024 且 ≤ max_tokens，因此按 max_tokens 比例换算。
//
// 归一化：先把大小写/常见别名收敛；只有当该值不在模型声明的档位列表里时才不下发。

// normalizeReasoningLevel 把配置里的档位收敛成小写标准值；空值返回空串。
// 不再用“白名单只有三档”过滤：模型目录声明了 max/xhigh/ultra 等值时，
// 它们必须能进入请求体。
//
// "enabled" 是 toggle 形态的开关值，必须原样保留（不能折叠成 high）：
// 折叠之后 toggle 形态就无法区分「开启」与「高强度」，两者下发字段完全不同。
func normalizeReasoningLevel(level string) string {
	v := strings.ToLower(strings.TrimSpace(level))
	switch v {
	case "off", "disabled", "false":
		return config.ReasoningNone
	case "on", "true":
		return config.ReasoningEnabled
	case "min":
		return config.ReasoningMin
	case "mid", "default":
		return config.ReasoningMedium
	case "extra-high", "extra_high":
		return config.ReasoningXHigh
	}
	return v
}

// openAIReasoningEffort 返回要写入 `reasoning_effort` 的值；不支持时返回空串。
//
// 保留这个薄封装是因为测试与诊断代码按名字找它；真正的判定在 reasoningmap.go 的
// reasoningEffortValue（能力开关 + 档位是否在声明列表内 + 原值透传）。
func openAIReasoningEffort(cfg Config) string {
	return reasoningEffortValue(cfg)
}

func reasoningLevelDeclared(level string, levels []string) bool {
	for _, candidate := range levels {
		if normalizeReasoningLevel(candidate) == level {
			return true
		}
	}
	return false
}

// anthropicThinkingBudget 把档位换算成 thinking 的 token 预算；不启用时返回 0。
//
// 约束（Anthropic 文档）：budget_tokens 必须 ≥1024，且 < max_tokens。
// 因此：
//   - max_tokens 不足 2048 时无法安全启用，直接返回 0（说明模型不适合开长思考）；
//   - 预算按档位在模型声明列表中的相对位置分档（1..N），N 档时最高档取
//     max_tokens 的一半，保证 low/medium/high/xhigh/max 这类组合逐级递增；
//     并夹在 [1024, max_tokens-1024] 之间，保证思考后仍有输出空间。
func anthropicThinkingBudget(cfg Config) int {
	if len(cfg.ReasoningLevels) == 0 {
		return 0
	}
	level := normalizeReasoningLevel(cfg.ReasoningLevel)
	if level == "" || level == config.ReasoningNone || !reasoningLevelDeclared(level, cfg.ReasoningLevels) {
		return 0
	}

	maxTokens := cfg.MaxTokens
	if maxTokens < 2048 {
		return 0
	}

	// 只统计真正启用的档位（排除 none/off）：关闭档不产生预算。
	thinking := make([]string, 0, len(cfg.ReasoningLevels))
	for _, raw := range config.MergeReasoningLevels(cfg.ReasoningLevels) {
		if normalizeReasoningLevel(raw) != config.ReasoningNone {
			thinking = append(thinking, normalizeReasoningLevel(raw))
		}
	}
	index := -1
	for i, candidate := range thinking {
		if candidate == level {
			index = i
			break
		}
	}
	if index < 0 || len(thinking) == 0 {
		return 0
	}

	// 第 1 档 1/2N，最高档 1/2；三档时正好回到原来的 1/6、2/6、3/6。
	num := index + 1
	den := 2 * len(thinking)
	budget := maxTokens * num / den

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

// anthropicAdaptiveModel 判断该模型是否用「自适应思考」（adaptive + output_config.effort）。
//
// 依据原版 ZCode 的 builtin 规则库（config/provider/zcode-builtin.json 的 modelApiRules，
// apiTypeMatch = anthropic-messages）：
//
//	.*claude-(?:opus-(?:4[.-]8|5)|(?:fable|mythos)-5(?:[.-]1)?).*  → adaptive + effort
//	.*claude-(?:fable|opus|sonnet)-5.*                             → adaptive + effort
//
// 这些型号不再接受固定的 budget_tokens：思考深度由模型自己决定，强度靠 effort 表达。
// 对它们继续发 `thinking:{type:"enabled",budget_tokens:N}` 等于强度设置完全没生效。
//
// 判定只看模型 ID（不看 URL）：同一条中转可以同时挂旧模型与自适应模型，
// 按地址分流会把同一个型号在两家中转上判成不同协议。
func anthropicAdaptiveModel(modelID string) bool {
	id := strings.ToLower(strings.TrimSpace(modelID))
	if id == "" {
		return false
	}
	// 去掉常见的中转前缀（如 "anthropic/claude-opus-4-8"、"us.anthropic.claude-..."），
	// 但保留型号主体用于匹配。
	if i := strings.LastIndex(id, "claude-"); i >= 0 {
		id = id[i:]
	}
	// claude-opus-4-8 / claude-opus-4.8 / claude-opus-5 / claude-opus-5-*
	if strings.HasPrefix(id, "claude-opus-4-8") || strings.HasPrefix(id, "claude-opus-4.8") ||
		strings.HasPrefix(id, "claude-opus-5") {
		return true
	}
	// claude-sonnet-5 / claude-sonnet-5-*
	if strings.HasPrefix(id, "claude-sonnet-5") {
		return true
	}
	// claude-fable-5 / claude-mythos-5（含 5.1 / 5-1 变体）
	if strings.HasPrefix(id, "claude-fable-5") || strings.HasPrefix(id, "claude-mythos-5") {
		return true
	}
	return false
}
