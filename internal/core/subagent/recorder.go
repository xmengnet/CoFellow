package subagent

import (
	"liyp.cc/cofellow/internal/core/types"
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
	// ProjectRoot 是项目主目录（worktree 会话下不是执行目录）。
	// 冷恢复续跑要用它继续按项目解析插件/MCP 工具。
	ProjectRoot string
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

// OutputFileProvider 是 SessionRecorder 的可选能力：给出子会话的可读文本路径。
//
// 后台派发时 Agent 工具把该路径交给父模型：它可以直接用 Read 读完整 transcript，
// 不必反复 TaskOutput 轮询。记录器不实现该接口时，工具文案退化为纯 TaskOutput 指引。
type OutputFileProvider interface {
	// SubagentOutputFile 返回输出文件绝对路径；第二个返回值表示文件当前是否存在。
	SubagentOutputFile(sessionID string) (string, bool)
}

// SessionLoader 在实例表里找不到 agentID 时，从持久化子会话冷恢复。
//
// 为什么需要：实例表纯内存，进程重启后 SendMessage 只能报 "not found"，
// 用户对历史子智能体的追问被迫从头再来。子会话本身已经是完整的
// transcript（见 SessionRecorder），把它读回来就能续跑同一段对话。
// 与 SessionRecorder 一样由 Runtime 注入；为 nil 时保持原有 not found 行为。
type SessionLoader interface {
	// LoadSubagentInstance 按 agent_xxx 查找历史子会话。
	// 未找到时返回 ok=false 且 err=nil；只有存储错误才返回 err。
	LoadSubagentInstance(agentID string) (ColdSubagent, bool, error)
}

// ColdSubagent 是一次冷恢复所需的最小事实集。
type ColdSubagent struct {
	SessionID       string
	AgentID         string
	SubagentType    SubagentType
	Description     string
	ParentSessionID string
	ParentCallID    string
	// Status 是落盘时的终态。空值表示早期记录或运行中被强杀：
	// 按 completed 处理（与列表接口的口径一致），续跑成功后会覆盖为真实终态。
	Status SubagentStatus
	// WorkspacePath / ProjectRoot 是派生时那一轮的执行目录与项目根。
	// 冷恢复续跑必须沿用它们：为空会让 childOptions 回落到 Manager 的全局
	// 工作区，用户切到别的项目后追问就会读写错目录。
	WorkspacePath string
	ProjectRoot   string
	History       []types.ModelMessage
}
