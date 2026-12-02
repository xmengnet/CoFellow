package subagent

import (
	"zcode-go/internal/core/types"
)

// 本文件定义「一次子智能体执行如何落盘成可回看的子会话」的窄接口。
//
// 为什么需要：
//   子智能体的完整 transcript 原本只存在 SubagentInstance.History（进程内存），
//   进程退出即丢，且实例表最多保留 50 个。用户点开历史轮次里的子智能体时
//   只能看到一张摘要卡，看不到它到底读了哪些文件、跑了哪些命令。
//
// 为什么是接口而不是直接依赖 session 包：
//   内核层不知道「会话」这个概念（CLAUDE.md / AGENTS.md 的分层规则：
//   内核不依赖 ui / webapi，也不该依赖具体存储实现）。记录器由 Runtime 注入，
//   为 nil 时静默退化为「不落盘」——CLI 与无头测试的行为完全不变。
//
// 为什么全部方法都返回值错误而不是 panic：
//   落盘是旁路能力。磁盘满、库被锁住都不能让正在跑的子智能体失败，
//   调用方捕获错误后只记日志并停用记录器。

// SubagentSessionInfo 是一次子智能体执行的会话身份。
//
// AgentID 是旧的实例 ID（agent_xxx，工具卡与 TaskOutput 用）；
// SessionID 由记录器在 Start 时分配并返回，之后所有 Append/Finish 都以它为准。
type SubagentSessionInfo struct {
	AgentID          string
	SubagentType     SubagentType
	Title            string // 人类可读的任务描述（工具卡的 description）
	Prompt           string // 派生它的 prompt，作为子会话的第一条 user 消息
	ParentSessionID  string
	ParentToolCallID string
	WorkspacePath    string
}

// SessionRecorder 把子智能体的执行过程落盘成一条子会话。
//
// 生命周期：Start 一次 → Append 多次（增量）→ Finish 一次（终态）。
// 所有方法都可能在子智能体的执行协程里被调用，实现必须并发安全。
type SessionRecorder interface {
	// Start 创建子会话并返回它的 ID。返回错误时调用方放弃落盘（不阻断执行）。
	Start(info SubagentSessionInfo) (sessionID string, err error)
	// Append 用给定消息覆盖子会话的 transcript。
	//
	// 语义是「覆盖」而不是「追加」：调用方传入的是 inst.History 的稳定前缀快照，
	// 覆盖写能天然去重，不需要记录已写入到第几条。
	Append(sessionID string, messages []types.ModelMessage) error
	// Finish 写入终态：全量 transcript + 状态 + 报告/错误。
	Finish(sessionID string, status SubagentStatus, messages []types.ModelMessage, report, errText string) error
}
