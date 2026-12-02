package types

// StablePrefix 返回可安全落盘 / 复制的前缀长度（不含未闭合的工具调用）。
//
// 为什么放在 types 而不是某个存储或编排包：
//   - 会话中途检查点（internal/agent/session/checkpoint.go）与子智能体
//     子会话落盘（internal/core/subagent）都需要它；
//   - 判定只依赖协议结构 ModelMessage / ModelToolCall，不需要知道存储格式。
//
// 规则（AGENTS.md 铁律 2）：整段前缀里每个 tool call 都必须已有 tool 结果，
// 否则下一轮请求会被模型侧直接拒绝。返回 0 表示整段都不稳定（调用方跳过本次写入）。
//
// Provider 端已执行的调用（ProviderExecuted=true）永远不会补 tool 消息，
// 把它们算作「未闭合」会让前缀永远停在这一条之前，因此跳过。
func StablePrefix(messages []ModelMessage) int {
	pending := make(map[string]struct{})
	last := 0
	for i, m := range messages {
		switch m.Role {
		case RoleAssistant:
			for _, call := range m.ToolCalls {
				if call.ProviderExecuted != nil && *call.ProviderExecuted {
					continue
				}
				pending[call.ID] = struct{}{}
			}
		case RoleTool:
			delete(pending, m.ToolCallID)
		}
		if len(pending) == 0 {
			last = i + 1
		}
	}
	return last
}
