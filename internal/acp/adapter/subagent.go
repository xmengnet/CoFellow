package adapter

import (
	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/types"
)

// supportsSubagents 判断客户端是否声明了 subagents 能力。
func (a *Agent) supportsSubagents() bool {
	return a.supports(func(c acp.ClientCapabilities) bool {
		return c.Subagents != nil
	})
}

// handleSubagentEvent 把子代理进度映射成 subagent_update。
//
// 只发两个节点：开始（running）与结束（idle + stopReason）。
// 中间的工具/正文事件不发——ACP 里子代理的正文要靠 session_message，
// 那是另一套语义；对用户来说「子代理在跑 / 跑完了」才是关键信息，
// 细节由派生它的 Agent 工具卡承载。
func (a *Agent) handleSubagentEvent(st *sessionState, p types.SubagentEventPayload) {
	if !a.supportsSubagents() {
		return
	}
	// 子代理会话 ID 优先用子会话（客户端据此把多次更新归到同一个子代理）；
	// 未落盘时退回 agentID（对客户端同样是不透明标识）。
	id := p.ChildSessionID
	if id == "" {
		id = p.AgentID
	}
	if id == "" {
		return
	}

	switch p.Kind {
	case "started":
		// 宣告必须先于任何带子会话 ID 的通知（规范硬要求）。
		a.sendUpdate(st, acp.NewSubagentUpdate(id, p.Description, p.Description, acp.SubagentRunning, ""))
		// 宣告之后才开始转发子会话事件（含父→子消息）。
		a.startChildProjection(st, p)
	case "finished":
		a.sendUpdate(st, acp.NewSubagentUpdate(id, p.Description, p.Description, acp.SubagentIdle, subagentStopReason(p.Status)))
		// 不在这里停投影：子会话的 turn.finished 可能还没到，
		// 立刻 cancel 会截断最后一段输出。投影器自己在 turn.finished 时退出。
	}
}

// subagentStopReason 把子代理终态翻译成 ACP 的 stopReason。
func subagentStopReason(status string) string {
	switch status {
	case "failed":
		return "error"
	case "killed":
		return string(acp.StopCancelled)
	}
	return string(acp.StopEndTurn)
}
