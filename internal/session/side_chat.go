package session

// 辅助侧栏对话（selection side chat）的安全边界分叉。
//
// 与普通 ForkSession 的区别：
//   - 普通 fork 由用户在某条 assistant 消息上触发，边界天然落在完整轮次结尾；
//   - 辅助对话可能在任何时刻触发（包括父会话正在流式生成），因此必须自己
//     回退到「最近的稳定边界」——即最后一条消息前缀里没有未闭合工具调用。
//
// 不变式（AGENTS.md 铁律 2）：发给模型的历史里绝不能有「只发出、没结果」的
// tool call，否则模型侧会直接拒绝请求。

import (
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// SideChatTaskType 是辅助侧栏对话的 TaskType 取值。
const SideChatTaskType = "selection_side_chat"

// SubagentTaskType 是子智能体子会话的 TaskType 取值。
//
// 与 SideChatTaskType 的区别：
//   - 辅助对话是用户主动开的并行提问，继承父会话历史；
//   - 子会话是 Agent 工具派生的一次执行记录，不继承父历史（子智能体有自己的
//     system prompt 与隔离上下文），只读回看，且随父会话删除。
//
// 两者都「不属于主任务列表」，因此 ListSessions 用同一个 IsAuxiliary 统一排除。
const SubagentTaskType = "subagent"

// SideChatBoundaryReminder 是插在继承历史与新问题之间的模型可见边界说明。
//
// 为什么用 user 角色的 <system-reminder> 而不是 system 消息：
//   - system 只允许出现在历史开头，插在中间会被部分供应商拒绝；
//   - 原版 ZCode 的 selection_side_chat 提醒也是以 user <system-reminder> 形式
//     紧贴新问题之前注入，模型对这种形态最熟悉。
//
// 文本不落盘：只在本轮装配给模型的历史里插入，transcript 保持纯用户内容。
const SideChatBoundaryReminder = "<system-reminder>\n" +
	"以下内容是主对话的已有历史，仅作为背景参考。\n" +
	"你正在辅助对话中：只回答用户接下来的新问题，不要继续主任务、不要假设自己需要完成主任务的工作项。\n" +
	"如需修改工作区，等用户明确要求后再动手。\n" +
	"</system-reminder>"

// IsSideChat 报告该会话是否是辅助侧栏对话（应出现在右侧面板而非主任务列表）。
func (sess *Session) IsSideChat() bool {
	return sess != nil && sess.TaskType == SideChatTaskType
}

// IsSubagent 报告该会话是否是子智能体的执行记录子会话。
func (sess *Session) IsSubagent() bool {
	return sess != nil && sess.TaskType == SubagentTaskType
}

// IsAuxiliary 报告该会话是否属于「附属会话」：辅助对话或子智能体会话。
//
// 主任务列表、项目统计、未读角标、用量统计、归档列表与会话搜索都必须排除它们。
// 判定集中在这里，是因为之前只有 side chat 一个变体时，各处写的都是 IsSideChat；
// 加了子会话后如果继续逐处判断，漏一处就会有子会话跑到任务列表里。
func (sess *Session) IsAuxiliary() bool {
	return sess != nil && (sess.IsSideChat() || sess.IsSubagent())
}

// ProjectPath 返回会话所属项目的真实目录。
//
// worktree 会话的 WorkspacePath 是 worktree 内的执行目录，项目身份必须回溯到
// ProjectRoot（源仓库）：记忆库、权限与项目设置都按它推导，否则每个 worktree
// 都会生出一份独立的空白记忆。
func (sess *Session) ProjectPath() string {
	if sess == nil {
		return ""
	}
	if root := strings.TrimSpace(sess.ProjectRoot); root != "" {
		return root
	}
	return sess.WorkspacePath
}

// ProjectPath 返回元数据对应的项目目录（语义同 Session.ProjectPath）。
func (m SessionMeta) ProjectPath() string {
	if root := strings.TrimSpace(m.ProjectRoot); root != "" {
		return root
	}
	return m.WorkspacePath
}

// IsSideChat 报告该会话元数据是否代表辅助侧栏对话。
func (m SessionMeta) IsSideChat() bool {
	return m.TaskType == SideChatTaskType
}

// IsSubagent 报告该会话元数据是否代表子智能体执行记录。
func (m SessionMeta) IsSubagent() bool {
	return m.TaskType == SubagentTaskType
}

// IsAuxiliary 报告该元数据是否代表附属会话（辅助对话或子智能体）。
// 语义与 Session.IsAuxiliary 一致：ListSessions 的过滤只认这一个判定。
func (m SessionMeta) IsAuxiliary() bool {
	return m.IsSideChat() || m.IsSubagent()
}

// ApplyWorktreePlacement 把一个会话标记为「运行在受管 worktree 中」。
//
// 语义（worktree 只是 cwd）：WorkspacePath 已是 worktree 内的执行目录；
// 这里补上项目主目录 ProjectRoot（源仓库）与 WorktreeRoot（worktree 根）。
// 记忆库与项目设置按 ProjectRoot 推导，工具与终端按 WorkspacePath 工作。
func (sess *Session) ApplyWorktreePlacement(projectRoot, worktreeRoot string) {
	if sess == nil {
		return
	}
	if root := strings.TrimSpace(projectRoot); root != "" {
		sess.ProjectRoot = root
	} else if sess.ProjectRoot == "" {
		// 缺项目主目录时退回执行目录，保证 ProjectPath 恒有值。
		sess.ProjectRoot = sess.WorkspacePath
	}
	sess.WorktreeRoot = strings.TrimSpace(worktreeRoot)
}

// ApplyWorktreePlacement 是元数据版本（只读场景：渲染标识时用）。
func (m *SessionMeta) ApplyWorktreePlacement(projectRoot, worktreeRoot string) {
	if m == nil {
		return
	}
	if root := strings.TrimSpace(projectRoot); root != "" {
		m.ProjectRoot = root
	} else if m.ProjectRoot == "" {
		m.ProjectRoot = m.WorkspacePath
	}
	m.WorktreeRoot = strings.TrimSpace(worktreeRoot)
}

// 返回新切片（不改入参），边界位置由 ForkBoundaryCount 决定：
// 继承历史 = history[:boundary]，提醒紧贴其后，然后是辅助对话自己的新消息。
// 不是辅助对话、没有继承历史或边界越界时原样返回。
func ApplySideChatBoundary(sess *Session, history []types.ModelMessage) []types.ModelMessage {
	if !sess.IsSideChat() || sess.ForkBoundaryCount <= 0 {
		return history
	}
	boundary := sess.ForkBoundaryCount
	if boundary > len(history) {
		boundary = len(history)
	}
	out := make([]types.ModelMessage, 0, len(history)+1)
	out = append(out, history[:boundary]...)
	out = append(out, types.ModelMessage{
		Role:    types.RoleUser,
		Content: types.NewTextContent(SideChatBoundaryReminder),
	})
	out = append(out, history[boundary:]...)
	return out
}

// StableForkBoundary 返回可安全复制的前缀长度（消息条数，不含）。
//
// 规则：从尾部向前收缩，直到整段前缀里每个 tool call 都已有结果。
// 至少保留 1 条（否则返回 0，调用方据此判定「无法分叉」）。
//
// 为什么不只用 forkPrefixComplete 一次性判断：父会话正在生成时，末尾可能是
// 「用户输入 + assistant 半轮 + 未闭合 tool call」，逐步回退才能保住尽可能多的
// 已提交上下文（原版 selection-side-chat 取「本轮已提交的真实用户输入」也是同理）。
func StableForkBoundary(messages []types.ModelMessage) int {
	n := len(messages)
	if n == 0 {
		return 0
	}
	for end := n; end > 0; end-- {
		if forkPrefixComplete(messages[:end]) {
			return end
		}
	}
	return 0
}
