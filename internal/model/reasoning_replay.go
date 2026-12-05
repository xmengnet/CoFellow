package model

import (
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// 历史 reasoning 的回放策略必须按供应商协议区分：
//   - OpenAI 官方：历史 assistant 没有标准化 reasoning_content，不能回放；
//   - DeepSeek V4 / MiMo（OpenAI-compatible）：原版要求 tool-call 续轮回传
//     reasoning_content（MiMo 在 thinking + tool call 时依赖该字段存在）。
//     注意范围：请求投影（history_projection.go）只保留当前轮 tool-call 的推理，
//     失败轮/跨轮/跨模型内容在进入本文件前已经被剥掉；
//   - Anthropic extended thinking：历史 thinking 需要签名块，Go 侧尚未保存签名，
//     不能把无签名思考当普通文本回放。
//
// 这里只决定“是否写入 openai 请求的 assistant.reasoning_content”。
func shouldReplayReasoning(cfg Config) bool {
	model := strings.ToLower(strings.TrimSpace(cfg.Model))
	provider := strings.ToLower(strings.TrimSpace(cfg.ProviderID))
	if strings.Contains(model, "deepseek") {
		// 原版只对 deepseek-v4 系列回放；v3/R1 等旧模型按普通 OpenAI 兼容行为处理。
		return strings.Contains(model, "deepseek-v4")
	}
	return strings.Contains(model, "mimo") || strings.Contains(provider, "mimo")
}

// replayReasoning 返回要放进 assistant 消息的 reasoning_content。
// 无正文但有 tool call 时允许发送空字符串：DeepSeek/MiMo 的 tool-call 续轮
// 依赖该字段存在，以保持后端要求的消息形态。
func replayReasoning(cfg Config, m types.ModelMessage) (string, bool) {
	if m.Role != types.RoleAssistant {
		return "", false
	}
	// 回放范围由请求投影统一声明：显式 none/current-turn/all 都能生效，
	// 自动模式才回落到 shouldReplayReasoning 的模型能力判断。
	if historyCapabilitiesFor(cfg).reasoningReplay == ReasoningReplayNone {
		return "", false
	}
	// 投影主动剥掉的 reasoning 不能再补一个空字符串：空字段和
	// 「模型本来就没思考」在部分 provider 上是不同语义。
	if m.ReasoningOmitted {
		return "", false
	}
	if strings.TrimSpace(m.Reasoning) != "" {
		return m.Reasoning, true
	}
	if len(m.ToolCalls) > 0 {
		return "", true
	}
	return "", false
}
