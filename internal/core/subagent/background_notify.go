package subagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// 本文件实现「后台子代理完成后把结果送回父会话」的通知队列。
//
// 与 background bash 的 task-notification 同一模型：父轮运行中由 TurnLoop
// 在下一个模型步前取走；父会话空闲时由 Service 起一个合成轮次把通知送给模型。
// 队列只在内存中：后台子代理不跨进程存活，重启后没有可恢复的完成通知。

// maxNotificationReportRunes 限制单条通知里的结果正文长度。
// 完整报告仍可通过 TaskOutput 读取；通知本身只负责让模型知道「跑完了、结果大概是什么」。
const maxNotificationReportRunes = 12000

// maxPendingNotificationsPerSession 限制单会话积压的通知条数。
// 正常一轮只会有几个子代理；上限只防「父会话长期不消费 + 大量派发」时内存无限增长。
const maxPendingNotificationsPerSession = 16

// SetAlwaysBackground 控制 Agent 工具是否总在后台运行。
func (m *Manager) SetAlwaysBackground(enabled bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.alwaysBackground = enabled
	m.mu.Unlock()
}

// AlwaysBackground 返回当前是否强制后台运行。
func (m *Manager) AlwaysBackground() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.alwaysBackground
}

// SetBackgroundWake 注册「有新通知」回调（Runtime 用它唤醒父会话）。
func (m *Manager) SetBackgroundWake(fn func(sessionID string)) {
	if m == nil {
		return
	}
	m.notifyMu.Lock()
	m.backgroundWake = fn
	m.notifyMu.Unlock()
}

// pendingNotification 是队列里的一条通知。
//
// valid 在出队时重新校验：停滞提醒可能在入队后、父会话消费前就已失效
// （子代理恰好完成或被停止）。不在出队时校验，模型会收到「它卡住了」的
// 过时消息，随后又收到完成通知，上下文自相矛盾。
type pendingNotification struct {
	text  string
	valid func() bool
}

// enqueueBackgroundNotification 把一条完成通知挂到父会话队列，并唤醒父会话。
func (m *Manager) enqueueBackgroundNotification(sessionID, note string) {
	m.enqueueValidatedNotification(sessionID, note, nil)
}

// enqueueValidatedNotification 入队一条通知；valid 为 nil 表示无条件有效。
func (m *Manager) enqueueValidatedNotification(sessionID, note string, valid func() bool) {
	if m == nil || sessionID == "" || strings.TrimSpace(note) == "" {
		return
	}
	m.notifyMu.Lock()
	queue := append(m.notifications[sessionID], pendingNotification{text: note, valid: valid})
	if len(queue) > maxPendingNotificationsPerSession {
		// 丢最旧的：新完成结果比旧结果更可能仍然相关。
		queue = queue[len(queue)-maxPendingNotificationsPerSession:]
	}
	m.notifications[sessionID] = queue
	wake := m.backgroundWake
	m.notifyMu.Unlock()

	if wake != nil {
		wake(sessionID)
	}
}

// DrainSubagentNotifications 取走并清空指定会话的完成通知。
// 供 TurnLoop（父轮运行中）与 Service（空闲唤醒）共同使用，先到先得。
func (m *Manager) DrainSubagentNotifications(sessionID string) []string {
	if m == nil || sessionID == "" {
		return nil
	}
	m.notifyMu.Lock()
	defer m.notifyMu.Unlock()
	queued := m.notifications[sessionID]
	if len(queued) == 0 {
		return nil
	}
	delete(m.notifications, sessionID)

	notes := make([]string, 0, len(queued))
	for _, item := range queued {
		// 重新校验失效提醒（见 pendingNotification.valid）。
		if item.valid != nil && !item.valid() {
			continue
		}
		notes = append(notes, item.text)
	}
	if len(notes) == 0 {
		return nil
	}
	return notes
}

// DrainBackgroundNotifications 实现 loop.BackgroundTaskNotifier。
// workspace 参数是后台命令通知的过滤维度；子代理通知只按会话路由，忽略它。
func (m *Manager) DrainBackgroundNotifications(sessionID, _ string) []string {
	return m.DrainSubagentNotifications(sessionID)
}

// HasPendingBackgroundNotifications 实现 loop.BackgroundTaskNotifier 的唤醒查询侧。
// 与 HasPendingSubagentNotifications 同义：Service 空闲唤醒统一走这个名字。
func (m *Manager) HasPendingBackgroundNotifications(sessionID string) bool {
	return m.HasPendingSubagentNotifications(sessionID)
}

// HasPendingSubagentNotifications 报告指定会话是否还有未投递的完成通知。
func (m *Manager) HasPendingSubagentNotifications(sessionID string) bool {
	if m == nil || sessionID == "" {
		return false
	}
	m.notifyMu.Lock()
	defer m.notifyMu.Unlock()
	return len(m.notifications[sessionID]) > 0
}

// isCanceledSubagentRun 判断子代理是否因停止/退出而结束。
//
// 不能只依赖 errors.Is(err, context.Canceled)：运行循环可能把取消包装成
// 自己的 ErrInterrupted 文本。误判代价是「用户刚点了停止，又弹出一个新回合」，
// 因此宁可把可疑的取消都归为不通知。
func isCanceledSubagentRun(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "interrupt") || strings.Contains(msg, "cancel")
}

// formatSubagentNotification 生成模型可见的短通知。
//
// 形状对齐原版 local_agent 通知：`<summary>` 是 `Agent "<描述>" <结局>`，
// 失败原因跟在 "failed: " 后面，因此**不发 `<error>`**（原版如此，
// 失败原因只有一份，模型不会读到两段互相竞争的叙述）；`<usage>` 只在
// completed 时带，killed/failed 的用量对父模型的决策没有价值。
func formatSubagentNotification(agentID string, status SubagentStatus, description, report, errText, initiator string, usage SubagentUsage) string {
	description = strings.TrimSpace(description)
	if description == "" {
		description = "subagent task"
	}

	var sb strings.Builder
	sb.WriteString("<task-notification>\n")
	sb.WriteString("<task-id>" + agentID + "</task-id>\n")
	sb.WriteString("<status>" + string(status) + "</status>\n")
	sb.WriteString("<summary>Agent \"" + escapeNotificationText(description) + "\" " +
		subagentOutcome(status, initiator, errText) + "</summary>\n")
	if status == StatusCompleted {
		if report = strings.TrimSpace(report); report != "" {
			sb.WriteString("<result>" + truncateNotificationText(report) + "</result>\n")
		}
		// 用量随完成通知一起回投：父模型不需要额外 TaskOutput 就能评估这次委派的成本。
		if block := formatAgentUsage(usage); block != "" {
			sb.WriteString(block)
			sb.WriteString("\n")
		}
	}
	sb.WriteString("</task-notification>")
	return sb.String()
}

// subagentOutcome 生成 summary 里的结局短语，措辞与原版
// formatLocalAgentOutcome 一致：被用户停 / 被 CoFellow（模型 TaskStop）停 /
// 系统停，三者对父模型的意义不同，不能混成一句。
func subagentOutcome(status SubagentStatus, initiator, errText string) string {
	switch status {
	case StatusCompleted:
		return "finished"
	case StatusKilled:
		switch initiator {
		case StopInitiatorModel:
			// TaskStop 是模型自己停的，说清楚「是你自己停的」，别让父模型以为外部打断了它。
			return "was stopped by CoFellow"
		case StopInitiatorUser:
			return "was stopped by user"
		default:
			return "was stopped"
		}
	default:
		reason := strings.TrimSpace(errText)
		if reason == "" {
			reason = "Unknown error"
		}
		return "failed: " + escapeNotificationText(reason)
	}
}

// truncateNotificationText 按 rune 截断，避免把超长报告整段塞进下一次请求。
func truncateNotificationText(text string) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= maxNotificationReportRunes {
		return text
	}
	runes := []rune(text)
	return string(runes[:maxNotificationReportRunes]) +
		fmt.Sprintf("\n…[truncated; use TaskOutput to read the full report]")
}

// escapeNotificationText 只去掉会破坏 XML 风格包裹的尖括号与控制字符；
// 通知是模型可见文本，不承担 HTML 转义职责。
func escapeNotificationText(text string) string {
	replacer := strings.NewReplacer("<", "‹", ">", "›", "\n", " ", "\r", " ")
	return replacer.Replace(text)
}
