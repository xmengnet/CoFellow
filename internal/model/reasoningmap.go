package model

import (
	"encoding/json"
	"strings"

	"liyp.cc/cofellow/internal/config"
)

// 本文件把「推理档位下发形态」做成可选的固定预设。
//
// 背景：思考档位在不同协议/供应商下要落成完全不同的字段——
//   - Chat Completions：`reasoning_effort: "high"`
//   - Responses：`reasoning: {"effort": "high"}`
//   - Anthropic 旧模型：`thinking: {"type":"enabled","budget_tokens": N}`
//   - Anthropic 自适应型号：`thinking: {"type":"adaptive"}, output_config: {"effort":"high"}`
//   - 部分国产兼容端点：`enable_thinking: true` 或 `thinking: {"type":"enabled"}`
//
// 原版 ZCode 用 CEL 表达式（`packages/model-option-map`）描述这件事，用户可以写
// 任意 JS 风格表达式生成 JSON merge patch。CoFellow 不引入表达式引擎，改为枚举
// 已知方言：覆盖了原版 builtin 规则库里出现过的全部形态，用户按模型选一个即可。
//
// 空值表示「按协议取默认」，保证老配置（没有 reasoningMap 字段）行为完全不变。

// ReasoningMap 是档位的下发形态。
type ReasoningMap string

const (
	// ReasoningMapDefault 按协议取默认形态，见 DefaultReasoningMap。
	ReasoningMapDefault ReasoningMap = ""
	// ReasoningMapEffort 发送 Chat Completions 的 `reasoning_effort` 顶层字段。
	ReasoningMapEffort ReasoningMap = "reasoning_effort"
	// ReasoningMapResponsesEffort 发送 Responses 的 `reasoning.effort`。
	ReasoningMapResponsesEffort ReasoningMap = "reasoning.effort"
	// ReasoningMapThinkingBudget 发送 Anthropic 的 `thinking.budget_tokens`（按档位换算）。
	ReasoningMapThinkingBudget ReasoningMap = "thinking.budget"
	// ReasoningMapThinkingAdaptive 发送 `thinking.adaptive` + `output_config.effort`。
	ReasoningMapThinkingAdaptive ReasoningMap = "thinking.adaptive"
	// ReasoningMapThinkingToggle 只切换 `thinking.type` 的 enabled/disabled，不带强度。
	ReasoningMapThinkingToggle ReasoningMap = "thinking.toggle"
	// ReasoningMapEnableThinking 发送 `enable_thinking` 布尔开关（Qwen 系中转常见）。
	ReasoningMapEnableThinking ReasoningMap = "enable_thinking"
	// ReasoningMapNone 明确声明「档位只在本地记录，不下发任何字段」。
	//
	// 这是原版兜底规则 `values:["disabled","enabled"] + map:"{}"` 的等价形态：
	// 对话页有开关、请求体干净。用户遇到 400 又查不出原因时，选它能立刻验证
	// 「是否是思考字段导致」。
	ReasoningMapNone ReasoningMap = "none"
)

// ReasoningMapOption 是设置页下拉的一项。
type ReasoningMapOption struct {
	Value ReasoningMap
	Label string
	// Hint 说明该预设会往请求体里写什么，直接展示给用户。
	Hint string
}

// ReasoningMapOptions 是模型弹窗「推理参数映射」下拉的候选，顺序即界面顺序。
var ReasoningMapOptions = []ReasoningMapOption{
	{ReasoningMapDefault, "跟随协议默认", "按接口协议自动选择（推荐）"},
	{ReasoningMapEffort, "reasoning_effort", `{"reasoning_effort": "high"}`},
	{ReasoningMapResponsesEffort, "reasoning.effort", `{"reasoning": {"effort": "high"}}`},
	{ReasoningMapThinkingBudget, "thinking.budget", `{"thinking": {"type":"enabled","budget_tokens": N}}`},
	{ReasoningMapThinkingAdaptive, "thinking.adaptive", `{"thinking":{"type":"adaptive"},"output_config":{"effort":"high"}}`},
	{ReasoningMapThinkingToggle, "thinking.toggle", `{"thinking": {"type": "enabled"}}`},
	{ReasoningMapEnableThinking, "enable_thinking", `{"enable_thinking": true}`},
	{ReasoningMapNone, "不下发", `档位仅在本地记录，请求体不加字段`},
}

// ParseReasoningMap 把磁盘/界面上的字符串收敛成已知预设；未知值按默认处理。
func ParseReasoningMap(raw string) ReasoningMap {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case string(ReasoningMapEffort), "effort", "reasoning-effort":
		return ReasoningMapEffort
	case string(ReasoningMapResponsesEffort), "reasoning_effort_nested":
		return ReasoningMapResponsesEffort
	case string(ReasoningMapThinkingBudget), "thinking_budget", "budget":
		return ReasoningMapThinkingBudget
	case string(ReasoningMapThinkingAdaptive), "adaptive":
		return ReasoningMapThinkingAdaptive
	case string(ReasoningMapThinkingToggle), "toggle":
		return ReasoningMapThinkingToggle
	case string(ReasoningMapEnableThinking):
		return ReasoningMapEnableThinking
	case string(ReasoningMapNone), "off", "disabled":
		return ReasoningMapNone
	}
	return ReasoningMapDefault
}

// DefaultReasoningMap 返回某协议在未显式指定映射时使用的形态。
//
// 与 CoFellow 改造前的行为逐项对齐：
//   - Chat Completions 一直只发 reasoning_effort；
//   - Anthropic 旧模型一直只发 thinking.budget；
//   - Responses 是新增协议，按官方文档用 reasoning.effort。
//
// Anthropic 的 adaptive 型号不在这里区分：它既依赖模型名又依赖档位，
// 由 anthropicThinkingSpec 处理，本函数只回答「默认是哪一类」。
//
// ReasoningMode 为 toggle/budget 时结果会不同，见 modeDefaultReasoningMap。
func DefaultReasoningMap(protocol string) ReasoningMap {
	switch config.NormalizeProtocol(protocol) {
	case config.ProtocolResponses:
		return ReasoningMapResponsesEffort
	case config.ProtocolAnthropic:
		return ReasoningMapThinkingBudget
	}
	return ReasoningMapEffort
}

// modeDefaultReasoningMap 按能力形态给出默认映射。
//
// 只在用户没显式选过映射时生效（resolvedReasoningMap 里判断）。
// 为什么形态能决定字段：toggle 形态的档位是 none/enabled，这两个值不是强度，
// 发 reasoning_effort 必然被严格上游拒绝；budget 形态同理，它要的是 token 数。
//
// 返回空表示「沿用协议默认」。
func modeDefaultReasoningMap(cfg Config) ReasoningMap {
	mode := cfg.ReasoningMode
	switch mode {
	case config.ModelReasoningModeAlways:
		// 始终思考、不可调：什么都不发，让模型按自身默认走。
		return ReasoningMapNone
	case config.ModelReasoningModeToggle:
		// Qwen 系只认 enable_thinking 布尔字段，塞 thinking 对象会被忽略或报错。
		// 按模型名判断而不是按协议：同一中转可以同时挂 Qwen 与 GLM。
		if qwenFamily(cfg.Model) {
			return ReasoningMapEnableThinking
		}
		// Anthropic 原生与 GLM/DeepSeek/Kimi 兼容端点都认 thinking.{type}。
		return ReasoningMapThinkingToggle
	case config.ModelReasoningModeBudget:
		if config.NormalizeProtocol(cfg.Protocol) == config.ProtocolAnthropic {
			return ReasoningMapThinkingBudget
		}
		// 非 Anthropic 协议说不清预算该怎么发，退回「不下发」比乱发安全。
		return ReasoningMapNone
	}
	return ReasoningMapDefault
}

// qwenFamily 判断模型是否属于 Qwen 家族（决定是否用 enable_thinking）。
//
// 只看模型名，与 reasoning.go 的 anthropicAdaptiveModel 同一思路：
// 同一个中转可以同时挂多家模型，按地址分流会把同型号在两家上判成不同协议。
func qwenFamily(modelID string) bool {
	id := strings.ToLower(strings.TrimSpace(modelID))
	if id == "" {
		return false
	}
	// 剥路由前缀：auto/qwen3-max → qwen3-max。
	if i := strings.LastIndex(id, "/"); i >= 0 {
		id = id[i+1:]
	}
	return strings.HasPrefix(id, "qwen")
}

// resolvedReasoningMap 返回本次请求实际要用的映射。
//
// 优先级：用户显式选择 > 能力形态推断 > 协议默认。
// 形态推断排在协议默认之前，因为 toggle/budget 形态用协议默认会发出
// reasoning_effort: "enabled" 这种无效字段（严格上游直接 400）。
func resolvedReasoningMap(cfg Config) ReasoningMap {
	if m := ParseReasoningMap(cfg.ReasoningMap); m != ReasoningMapDefault {
		return m
	}
	if m := modeDefaultReasoningMap(cfg); m != ReasoningMapDefault {
		return m
	}
	return DefaultReasoningMap(cfg.Protocol)
}

// reasoningEffortValue 返回档位在「原值透传」类映射里要写的值；不启用时返回空串。
//
// 「原值透传」以模型目录声明的档位列表为准：没声明就不发，声明了就必须原样发
// （max/xhigh/ultra 不能被折叠），档位不在列表里也不发——这套判定与改造前
// openAIReasoningEffort 完全一致，只是抽出来给多种映射共用。
//
// 唯一的例外是 toggle 形态的 "enabled"：它不是强度值，绝不能透传成
// reasoning_effort。这里返回空串，让调用方走开关字段分支。
func reasoningEffortValue(cfg Config) string {
	if len(cfg.ReasoningLevels) == 0 {
		return ""
	}
	level := normalizeReasoningLevel(cfg.ReasoningLevel)
	if level == "" || !reasoningLevelDeclared(level, cfg.ReasoningLevels) {
		return ""
	}
	if config.IsToggleLevel(level) {
		// "enabled" 是开关值，不是强度。上游不认 reasoning_effort:"enabled"。
		return ""
	}
	return level
}

// reasoningEnabled 判断该档位是否表示「关闭思考」。
func reasoningEnabled(cfg Config) bool {
	level := normalizeReasoningLevel(cfg.ReasoningLevel)
	if level == "" || !reasoningLevelDeclared(level, cfg.ReasoningLevels) {
		// 没声明档位时按「模型自身的默认」处理：不加任何开关字段。
		return false
	}
	return level != config.ReasoningNone
}

// applyReasoningMap 把档位按预设写进请求体。
//
// body 是已经构造好的请求 map，函数原地修改；调用方负责序列化。
// 返回 false 表示该预设不需要（或无法）下发字段，此时 body 保持原样。
//
// 为什么用 map 而不是给每个协议定义带 omitempty 的强类型结构：
// 同一个协议要发三种不同字段（reasoning_effort / thinking / output_config），
// 强类型要么全塞进一个结构体（永远有一半字段是 nil），要么复制三份结构。
// 写进 map 再序列化对 SSE 客户端没有性能问题，也不再需要为新增方言改结构体。
func applyReasoningMap(body map[string]any, cfg Config) bool {
	switch resolvedReasoningMap(cfg) {
	case ReasoningMapNone:
		return false

	case ReasoningMapEffort:
		effort := reasoningEffortValue(cfg)
		if effort == "" {
			return false
		}
		body["reasoning_effort"] = effort
		return true

	case ReasoningMapResponsesEffort:
		effort := reasoningEffortValue(cfg)
		if effort == "" {
			return false
		}
		body["reasoning"] = map[string]any{"effort": effort}
		return true

	case ReasoningMapThinkingBudget:
		budget := anthropicThinkingBudget(cfg)
		if budget <= 0 {
			return false
		}
		body["thinking"] = map[string]any{"type": "enabled", "budget_tokens": budget}
		return true

	case ReasoningMapThinkingAdaptive:
		// 自适应档位不一定用 effort 表达（有的型号只有 enabled/disabled 两档），
		// 这里只在档位确实是强度值时补 output_config。
		body["thinking"] = map[string]any{"type": "adaptive"}
		if effort := reasoningEffortValue(cfg); effort != "" && effort != config.ReasoningNone {
			body["output_config"] = map[string]any{"effort": effort}
		}
		return true

	case ReasoningMapThinkingToggle:
		// 模型没声明档位时不能写任何 thinking 字段：not-supporting 与
		// 「支持但关掉」是两件事，给不认该字段的端点塞 thinking 会 400。
		if len(cfg.ReasoningLevels) == 0 {
			return false
		}
		level := normalizeReasoningLevel(cfg.ReasoningLevel)
		if level == "" || !reasoningLevelDeclared(level, cfg.ReasoningLevels) {
			return false
		}
		if level == config.ReasoningNone {
			body["thinking"] = map[string]any{"type": "disabled"}
			return true
		}
		body["thinking"] = map[string]any{"type": "enabled"}
		// 有些兼容端点同时要求 enable_thinking 布尔字段（Qwen 中转常见），
		// 与原版 ZCode 对 openai-chat-completions 的兜底一致：
		// thinking.type 与 enable_thinking 一起发，两者都认端点会一致处理。
		body["enable_thinking"] = true
		return true

	case ReasoningMapEnableThinking:
		// Qwen 系只认布尔开关，不发强度值。
		// 判定「是否开启」不能复用 reasoningEffortValue：它在 toggle 形态下
		// 必然返回空（那正是「不发 effort」的语义），这里需要的是开关状态。
		if !reasoningToggleStateKnown(cfg) {
			return false
		}
		body["enable_thinking"] = reasoningEnabled(cfg)
		return true
	}
	return false
}

// reasoningToggleStateKnown 判断本次请求是否明确知道「开关该取什么值」。
//
// 与 reasoningEnabled 的区别：后者在档位无法确定时保守返回 false（不发开关），
// 这里要回答「有没有结论」。没结论时调用方应完全不加字段。
func reasoningToggleStateKnown(cfg Config) bool {
	if len(cfg.ReasoningLevels) == 0 {
		return false
	}
	level := normalizeReasoningLevel(cfg.ReasoningLevel)
	return level != "" && reasoningLevelDeclared(level, cfg.ReasoningLevels)
}

// ReasoningMapPreview 返回预设会生成的示例 JSON，用于设置页展示。
//
// 与 applyReasoningMap 共用同一份逻辑：先构造一个空 body，再用一个典型的
// 档位与 max_tokens 调一次，序列化后展示。预览因此永远与实际下发一致，
// 不会出现「下拉写着 A、请求发的是 B」。
func ReasoningMapPreview(m ReasoningMap) string {
	levels := []string{config.ReasoningLow, config.ReasoningMedium, config.ReasoningHigh}
	cfg := Config{
		Protocol:        config.ProtocolOpenAI,
		ReasoningLevel:  config.ReasoningHigh,
		ReasoningLevels: levels,
		ReasoningMap:    string(m),
	}
	if m == ReasoningMapDefault {
		cfg.Protocol = config.ProtocolOpenAI
	}
	body := map[string]any{}
	if !applyReasoningMap(body, cfg) {
		return "（不下发任何字段）"
	}
	return formatReasoningPreview(body)
}

// formatReasoningPreview 把预览 body 压成一行 JSON。
//
// 用 json.Marshal 而不是手写字符串：预览必须与真实请求体同源，
// 手写会在字段改名后悄悄失真（这是设置页最容易腐烂的一类文案）。
func formatReasoningPreview(body map[string]any) string {
	raw, err := json.Marshal(body)
	if err != nil {
		return ""
	}
	return string(raw)
}
