package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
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
var _ subagent.OutputFileProvider = (*subagentSessionRecorder)(nil)

// subagentOutputDirName 是子代理可读 transcript 的输出目录（相对会话库根目录）。
const subagentOutputDirName = "subagent-output"

// SubagentOutputFile 返回子会话的可读文本路径。
//
// 与子会话 JSON/SQLite 记录分开：父模型拿到的是普通 Markdown 文件，
// 可以直接用 Read 工具读，不必理解会话存储格式。
func (r *subagentSessionRecorder) SubagentOutputFile(sessionID string) (string, bool) {
	if r == nil || r.store == nil || sessionID == "" {
		return "", false
	}
	path := filepath.Join(r.store.BaseDir(), subagentOutputDirName, sessionID+".md")
	if _, err := os.Stat(path); err != nil {
		return "", false
	}
	return path, true
}

// writeOutputFile 把当前 transcript 渲染成 Markdown 覆盖写入输出文件。
//
// 这是旁路能力：磁盘错误不能打断子代理执行或影响会话落盘，因此错误直接忽略；
// 文件不存在时 SubagentOutputFile 会如实返回 false，工具文案随之退化。
func (r *subagentSessionRecorder) writeOutputFile(sessionID string, messages []types.ModelMessage) {
	if r == nil || r.store == nil || sessionID == "" {
		return
	}
	dir := filepath.Join(r.store.BaseDir(), subagentOutputDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "# Subagent %s\n\n", sessionID)
	for _, msg := range messages {
		// synthetic 是宿主注入给模型看的上下文（步数/重复调用提醒、公告等），
		// 不是用户真实输入；可读 transcript 不该把它渲染成用户发言。
		if msg.Synthetic {
			continue
		}
		if text := strings.TrimSpace(msg.Content.PlainText()); text != "" {
			fmt.Fprintf(&sb, "## %s\n\n%s\n\n", msg.Role, text)
		}
		for _, call := range msg.ToolCalls {
			input := strings.TrimSpace(string(call.Input))
			fmt.Fprintf(&sb, "### tool call: %s\n\n```json\n%s\n```\n\n", call.Name, input)
		}
	}
	_ = os.WriteFile(filepath.Join(dir, sessionID+".md"), []byte(sb.String()), 0o644)
}

// withoutSyntheticMessages 过滤宿主注入的模型可见消息。
//
// 它们只在请求里有效：子会话详情按 synthetic 跳过渲染，但终态 Finish 若把
// 全量 history 原样落盘，冷恢复续跑时模型会再次看到旧的步数/重复调用提醒。
// 过滤只影响落盘与可读输出，内存里的 inst.History 不受影响。
func withoutSyntheticMessages(messages []types.ModelMessage) []types.ModelMessage {
	out := make([]types.ModelMessage, 0, len(messages))
	for _, msg := range messages {
		if msg.Synthetic {
			continue
		}
		out = append(out, msg)
	}
	return out
}

// stableSubagentMessageIDs 为子会话的每条消息重新分配「全局唯一且稳定」的 ID。
//
// 为什么必须重分配：messages.id 是全局主键，而子代理的 childLoop 继承父轮的
// turnID，其消息 ID（turnID+"_user" / "_a0" …）与父会话已落盘的消息完全相同。
// 直接沿用会触发 UNIQUE constraint failed: messages.id，Append/Finish 双双失败，
// 子会话只剩 Start 写进去的那条 prompt——详情页因此永远停在「运行中」且没有输出。
//
// 用 <sessionID>_m<i> 只在序号维度稳定：同一份前缀重复保存得到相同 ID（幂等），
// 且带子会话 ID 前缀天然跨会话唯一。消息 ID 只用于压缩边界/分支定位，重映射
// 不影响 UI hydrate 与模型请求（请求按内容比较，不按 ID）。
func stableSubagentMessageIDs(sessionID string, messages []types.ModelMessage) []types.ModelMessage {
	out := make([]types.ModelMessage, len(messages))
	copy(out, messages)
	for i := range out {
		out[i].ID = fmt.Sprintf("%s_m%d", sessionID, i)
	}
	return out
}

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
	sess.ProjectRoot = info.ProjectRoot
	// 子会话的标题是任务描述，不允许被「首轮标题模型命名」覆盖。
	sess.TitleSource = session.TitleSourceCustom
	sess.Messages = nil
	if prompt := strings.TrimSpace(info.Prompt); prompt != "" {
		sess.Messages = []types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent(prompt)},
		}
	}
	sess.Messages = stableSubagentMessageIDs(sess.ID, sess.Messages)
	if err := r.store.SaveSession(sess); err != nil {
		// 建了却写不进去会留下一条空壳会话，先删掉再报错。
		_ = r.store.DeleteSession(sess.ID)
		return "", fmt.Errorf("save subagent session: %w", err)
	}
	r.writeOutputFile(sess.ID, sess.Messages)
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
	sess.Messages = stableSubagentMessageIDs(sessionID, messages)
	if err := r.store.SaveSession(sess); err != nil {
		return err
	}
	r.writeOutputFile(sessionID, messages)
	return nil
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

	// 只落真实对话：synthetic 提醒/公告不属于 transcript，且冷恢复续跑时
	// 不应把上一轮的「步数提醒」当成新的上下文再喂回模型。
	sess.Messages = withoutSyntheticMessages(messages)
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
	sess.Messages = stableSubagentMessageIDs(sessionID, sess.Messages)
	if err := r.store.SaveSession(sess); err != nil {
		return err
	}
	r.writeOutputFile(sessionID, sess.Messages)
	return nil
}
