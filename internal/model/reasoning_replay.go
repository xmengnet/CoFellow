package model

import (
	"strings"

	"zcode-go/internal/core/types"
)

// 历史 reasoning 的回放策略必须按供应商协议区分：
//   - OpenAI 官方：历史 assistant 没有标准化 reasoning_content，不能回放；
//   - DeepSeek V4 / MiMo（OpenAI-compatible）：原版要求多轮 tool-call 历史回传
//     reasoning_content（MiMo 在 thinking + tool call 时依赖该字段存在）；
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
	if m.Role != types.RoleAssistant || !shouldReplayReasoning(cfg) {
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
