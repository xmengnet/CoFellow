package agent

import (
	"fmt"
	"strings"

	"zcode-go/internal/core/subagent"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
)

// subagentSessionRecorder 把子智能体的执行过程落盘成一条只读子会话。
//
// 为什么用真实会话而不是独立的存储格式：
//   - 原版的子智能体详情就是「子会话 + 只读 SessionPane」；
//   - 会话存储已经提供了快照、增量事件、断线重订与跨端接口
//     （/api/sessions/{id} 与 /api/sessions/{id}/events），
//     另造一套协议意味着手机 / Web / 桌面各写一遍合并逻辑。
//
// 归属约定：
//   - TaskType = session.SubagentTaskType，父会话列表自动排除它；
//   - ParentSessionID 指向派生它的会话（级联删除、按父会话筛选都靠它）；
//   - SubagentID / ParentToolCallID 让工具卡能反查回自己的子会话。
type subagentSessionRecorder struct {
	store session.Store
}

// compile-time 断言：接口契约变化时在编译期暴露，而不是运行期静默降级。
var _ subagent.SessionRecorder = (*subagentSessionRecorder)(nil)

// newSubagentSessionRecorder 创建记录器；store 为 nil 时返回 nil（不落盘）。
func newSubagentSessionRecorder(store session.Store) subagent.SessionRecorder {
	if store == nil {
		return nil
	}
	return &subagentSessionRecorder{store: store}
}

// Start 建一条子会话，并把初始 prompt 作为第一条 user 消息写进去。
//
// 为什么先落 prompt：子智能体刚开始跑时 transcript 里只有 system 消息，
// 详情页会是一片空白。有了 user 气泡，用户点进去立刻知道「它在做什么」。
func (r *subagentSessionRecorder) Start(info subagent.SubagentSessionInfo) (string, error) {
	if r == nil || r.store == nil {
		return "", fmt.Errorf("subagent recorder: session store not configured")
	}

	title := strings.TrimSpace(info.Title)
	if title == "" {
		title = "子智能体 " + string(info.SubagentType)
	}
	workspace := info.WorkspacePath

	sess, err := r.store.CreateSession(workspace, title)
	if err != nil {
		return "", fmt.Errorf("create subagent session: %w", err)
	}

	sess.TaskType = session.SubagentTaskType
	sess.ParentSessionID = info.ParentSessionID
	sess.SubagentID = info.AgentID
	sess.SubagentType = string(info.SubagentType)
	sess.ParentToolCallID = info.ParentToolCallID
	// 子会话的标题是任务描述，不允许被「首轮标题模型命名」覆盖。
	sess.TitleSource = session.TitleSourceCustom
	sess.Messages = nil
	if prompt := strings.TrimSpace(info.Prompt); prompt != "" {
		sess.Messages = []types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent(prompt)},
		}
	}
	if err := r.store.SaveSession(sess); err != nil {
		// 建了却写不进去会留下一条空壳会话，先删掉再报错。
		_ = r.store.DeleteSession(sess.ID)
		return "", fmt.Errorf("save subagent session: %w", err)
	}
	return sess.ID, nil
}

// Append 用给定消息覆盖子会话的 transcript。
//
// 覆盖而非追加：调用方给的是 inst.History 的稳定前缀快照，整份写入天然去重，
// 不需要额外记录「已写到第几条」——那份额外状态在进程重启后会失真。
func (r *subagentSessionRecorder) Append(sessionID string, messages []types.ModelMessage) error {
	if r == nil || r.store == nil {
		return fmt.Errorf("subagent recorder: session store not configured")
	}
	sess, err := r.store.LoadSession(sessionID)
	if err != nil {
		return fmt.Errorf("load subagent session %q: %w", sessionID, err)
	}
	// 防串写：只有子会话才允许被记录器改写，避免 sessionID 传错时
	// 把真实任务的 transcript 覆盖成子智能体的内容。
	if !sess.IsSubagent() {
		return fmt.Errorf("session %q is not a subagent session", sessionID)
	}
	sess.Messages = messages
	return r.store.SaveSession(sess)
}

// Finish 写入终态：全量 transcript + 报告 / 错误。
//
// 报告写在会话的 Title 里不合适（标题已用于任务描述），这里把它追加成
// 最后一条 assistant 消息即可——它本来就是子智能体的最终回复，
// 只是 Finish 时 history 可能缺最后一段（例如循环提前退出）。
func (r *subagentSessionRecorder) Finish(sessionID string, status subagent.SubagentStatus,
	messages []types.ModelMessage, report, errText string) error {
	if r == nil || r.store == nil {
		return fmt.Errorf("subagent recorder: session store not configured")
	}
	sess, err := r.store.LoadSession(sessionID)
	if err != nil {
		return fmt.Errorf("load subagent session %q: %w", sessionID, err)
	}
	if !sess.IsSubagent() {
		return fmt.Errorf("session %q is not a subagent session", sessionID)
	}

	sess.Messages = messages
	// 终态随子会话落盘：进程重启后列表仍能显示 failed/killed，
	// 而不是把所有历史子代理都当成 completed。
	sess.SubagentStatus = string(status)
	// 失败/被停止时把原因追加成一条可见的说明：否则用户点进去只看到
	// 「对话戛然而止」，不知道是超时、被停止还是真的跑完了。
	if (status == subagent.StatusFailed || status == subagent.StatusKilled) && strings.TrimSpace(errText) != "" {
		label := "子智能体执行失败："
		if status == subagent.StatusKilled {
			label = "子智能体已被停止："
		}
		sess.Messages = append(sess.Messages, types.ModelMessage{
			Role:    types.RoleAssistant,
			Content: types.NewTextContent(label + strings.TrimSpace(errText)),
		})
	}
	return r.store.SaveSession(sess)
}
