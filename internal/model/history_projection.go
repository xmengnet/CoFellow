package model

import (
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// ReasoningReplayMode 是历史 reasoning 的回放范围。
//
// 为什么要按范围而不是「回放/不回放」二分：DeepSeek V4 / MiMo 的
// tool-call 续轮确实需要 reasoning_content，但只需要**当前轮**的
// tool-call 消息。把历史所有轮次的 reasoning 都回放，会让模型在长会话里
// 反复读到自己以前的推理，既浪费上下文，也容易把模型带回旧的思路。
type ReasoningReplayMode string

const (
	// ReasoningReplayAuto 由模型/provider 能力自动判定（默认）。
	ReasoningReplayAuto ReasoningReplayMode = ""
	// ReasoningReplayNone 不回放任何历史 reasoning。
	ReasoningReplayNone ReasoningReplayMode = "none"
	// ReasoningReplayCurrentTurn 只回放当前用户轮次内、带 tool call 的 assistant 推理。
	ReasoningReplayCurrentTurn ReasoningReplayMode = "current-turn"
	// ReasoningReplayToolRound 只回放最后一个 tool-call assistant 的推理。
	// 更省上下文，但要求 provider 只校验最新一轮 tool result。
	ReasoningReplayToolRound ReasoningReplayMode = "tool-round"
	// ReasoningReplayAll 保留旧行为：回放所有 assistant 的推理。
	ReasoningReplayAll ReasoningReplayMode = "all"
)

// maxReplayedReasoningChars 是单次请求回放 reasoning 的总字符预算。
// 用户按 rune 计；64K 字符约等于一次很长的思考，超过它通常说明历史里
// 积累了多轮失败/复读内容，继续回放只会放大风险。
const maxReplayedReasoningChars = 64_000

// historyCapabilities 是请求投影的能力声明。
// 它由 model.Config 推导，不依赖任何具体网关的文案或错误码。
type historyCapabilities struct {
	reasoningReplay        ReasoningReplayMode
	dropIncomplete         bool
	dropReasoningOnlyBlank bool
	dropCrossModel         bool
	maxReasoningChars      int
}

// historyCapabilitiesFor 把配置收敛成投影能力。
//
// 默认策略对所有 provider 都是安全的：
//   - 失败轮（Incomplete）永不回放；
//   - 空正文、无 tool call 的纯 reasoning 消息永不回放；
//   - 换模型后旧模型的 reasoning 不回放；
//   - 只有 DeepSeek V4 / MiMo 这类明确需要 tool-call reasoning 的模型，
//     才回放当前轮的 reasoning。
func historyCapabilitiesFor(cfg Config) historyCapabilities {
	replay := parseReasoningReplayMode(cfg.ReasoningReplay)
	if replay == ReasoningReplayAuto {
		if shouldReplayReasoning(cfg) {
			replay = ReasoningReplayCurrentTurn
		} else {
			replay = ReasoningReplayNone
		}
	}
	return historyCapabilities{
		reasoningReplay:        replay,
		dropIncomplete:         true,
		dropReasoningOnlyBlank: true,
		dropCrossModel:         true,
		maxReasoningChars:      maxReplayedReasoningChars,
	}
}

func parseReasoningReplayMode(raw string) ReasoningReplayMode {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(ReasoningReplayNone), "off", "never":
		return ReasoningReplayNone
	case string(ReasoningReplayCurrentTurn), "current_turn", "turn":
		return ReasoningReplayCurrentTurn
	case string(ReasoningReplayToolRound), "tool_round", "round":
		return ReasoningReplayToolRound
	case string(ReasoningReplayAll), "always":
		return ReasoningReplayAll
	default:
		return ReasoningReplayAuto
	}
}

// projectHistoryMessages 在请求序列化前做一次纯投影。
//
// 它不修改入参：返回的切片里 assistant 是副本，调用方仍可以用原始
// transcript 做 UI/持久化。所有协议（Chat Completions / Responses /
// Anthropic）共用这一份规则，避免各 adapter 自己长一套判断。
func projectHistoryMessages(messages []types.ModelMessage, cfg Config) []types.ModelMessage {
	if len(messages) == 0 {
		return messages
	}
	caps := historyCapabilitiesFor(cfg)
	turnStart := lastRealUserIndex(messages)
	if turnStart < 0 {
		// 辅助调用（摘要、记忆提炼）可能没有 user 消息；按「全是当前轮」
		// 处理，保持 buildRequestBody 的直接调用语义不变。
		turnStart = 0
	}
	lastToolRound := lastToolCallAssistantIndex(messages)
	// 有结果的 tool call 集合：有调用没结果的 assistant 是失败轮残留，
	// 回放它会让模型看到一个永远等不到结果的 tool call（违反工具闭合不变量）。
	toolResultIDs := make(map[string]bool)
	for _, m := range messages {
		if m.Role == types.RoleTool && m.ToolCallID != "" {
			toolResultIDs[m.ToolCallID] = true
		}
	}

	out := make([]types.ModelMessage, 0, len(messages))
	droppedToolCalls := make(map[string]bool)
	for i, m := range messages {
		if m.Role == types.RoleTool {
			if droppedToolCalls[m.ToolCallID] {
				continue
			}
			out = append(out, m)
			continue
		}
		if m.Role != types.RoleAssistant {
			out = append(out, m)
			continue
		}

		// 失败轮的半轮输出只用于 UI 回看，不能再进入模型上下文。
		// 同时丢掉它的 tool result，避免留下无主的工具结果。
		if caps.dropIncomplete && m.Incomplete {
			for _, tc := range m.ToolCalls {
				droppedToolCalls[tc.ID] = true
			}
			continue
		}

		// 失败轮可能留下「只有 tool call、没有 tool result」的 assistant。
		// 正常轮次里工具结果会在下一次模型请求前回灌；这里没结果就是残留，
		// 直接丢弃（连同可能存在的半截结果），避免产生孤儿调用。
		if len(m.ToolCalls) > 0 {
			dangling := false
			for _, tc := range m.ToolCalls {
				if !toolResultIDs[tc.ID] {
					dangling = true
					break
				}
			}
			if dangling {
				for _, tc := range m.ToolCalls {
					droppedToolCalls[tc.ID] = true
				}
				continue
			}
		}

		// 空正文、无 tool call 的 assistant 对模型没有信息量；纯 reasoning
		// 尤其容易把模型带回旧思路，统一丢。
		if caps.dropReasoningOnlyBlank &&
			len(m.ToolCalls) == 0 &&
			strings.TrimSpace(m.Content.PlainText()) == "" {
			continue
		}

		m = projectAssistantReasoning(m, caps, cfg, i, turnStart, lastToolRound)
		out = append(out, m)
	}
	applyReasoningBudget(out, caps.maxReasoningChars)
	return out
}

func projectAssistantReasoning(
	m types.ModelMessage,
	caps historyCapabilities,
	cfg Config,
	index, turnStart, lastToolRound int,
) types.ModelMessage {
	keep := true
	if caps.dropCrossModel && reasoningFromOtherModel(m, cfg) {
		keep = false
	}
	switch caps.reasoningReplay {
	case ReasoningReplayNone:
		keep = false
	case ReasoningReplayCurrentTurn:
		if index < turnStart || len(m.ToolCalls) == 0 {
			keep = false
		}
	case ReasoningReplayToolRound:
		if index != lastToolRound || len(m.ToolCalls) == 0 {
			keep = false
		}
	case ReasoningReplayAll:
		// 保留旧行为。
	default:
		keep = false
	}
	if !keep {
		m.Reasoning = ""
		m.ReasoningOmitted = true
	}
	return m
}

// lastRealUserIndex 返回最后一条「真实用户输入」的下标。
// Synthetic user 消息（系统公告、视觉回灌）属于当前轮，不能作为轮次边界。
func lastRealUserIndex(messages []types.ModelMessage) int {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == types.RoleUser && !messages[i].Synthetic {
			return i
		}
	}
	return -1
}

func lastToolCallAssistantIndex(messages []types.ModelMessage) int {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == types.RoleAssistant && len(messages[i].ToolCalls) > 0 {
			return i
		}
	}
	return -1
}

// reasoningFromOtherModel 判断这条 assistant 是否由另一个模型生成。
// 旧数据没有 provider/model 字段，按「同模型」处理，避免误删历史。
func reasoningFromOtherModel(m types.ModelMessage, cfg Config) bool {
	if m.ProviderID != "" && cfg.ProviderID != "" &&
		!strings.EqualFold(strings.TrimSpace(m.ProviderID), strings.TrimSpace(cfg.ProviderID)) {
		return true
	}
	if m.ModelID != "" && cfg.Model != "" &&
		!strings.EqualFold(strings.TrimSpace(m.ModelID), strings.TrimSpace(cfg.Model)) {
		return true
	}
	return false
}

// applyReasoningBudget 从新到旧保留 reasoning，超出预算的旧消息直接清空。
// 不能只截断最后一条：reasoning 是给 tool-call 续轮用的，半截推理比没有更糟。
func applyReasoningBudget(messages []types.ModelMessage, maxChars int) {
	if maxChars <= 0 {
		return
	}
	total := 0
	for i := len(messages) - 1; i >= 0; i-- {
		m := &messages[i]
		if m.Role != types.RoleAssistant || m.Reasoning == "" {
			continue
		}
		n := len([]rune(m.Reasoning))
		if total+n > maxChars {
			m.Reasoning = ""
			m.ReasoningOmitted = true
			continue
		}
		total += n
	}
}

// ProjectRequest 实现 loop.RequestProjector：返回本次请求真正发送的历史序列。
//
// 上下文容量拆解要用它——拆解必须反映「实际发出去的内容」。三个协议客户端
// 共用同一份投影规则，所以三者都直接委托 projectHistoryMessages。
func (c *Client) ProjectRequest(messages []types.ModelMessage) []types.ModelMessage {
	return projectHistoryMessages(messages, c.cfg)
}

// ProjectRequest 见 Client.ProjectRequest（Responses 协议同规则）。
func (c *responsesClient) ProjectRequest(messages []types.ModelMessage) []types.ModelMessage {
	return projectHistoryMessages(messages, c.cfg)
}

// ProjectRequest 见 Client.ProjectRequest（Anthropic 协议同规则）。
func (c *AnthropicClient) ProjectRequest(messages []types.ModelMessage) []types.ModelMessage {
	return projectHistoryMessages(messages, c.cfg)
}
