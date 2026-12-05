package agent

import "liyp.cc/cofellow/internal/core/loop"

// compositeBackgroundNotifier 把多个通知源合并成一个 TurnLoop 可消费的接口。
//
// 父轮每步只能向 TurnLoop 暴露一个 BackgroundTaskNotifier；后台命令与后台子代理
// 各有一个来源，这里按固定顺序拼接，保证同一轮里两类通知都能在下一步模型请求前出现。
type compositeBackgroundNotifier []loop.BackgroundTaskNotifier

// DrainBackgroundNotifications 依次取走各来源的通知。
func (c compositeBackgroundNotifier) DrainBackgroundNotifications(sessionID, workspace string) []string {
	var out []string
	for _, n := range c {
		if n == nil {
			continue
		}
		out = append(out, n.DrainBackgroundNotifications(sessionID, workspace)...)
	}
	return out
}

// HasPendingBackgroundNotifications 报告任一来源是否还有未投递的通知。
func (c compositeBackgroundNotifier) HasPendingBackgroundNotifications(sessionID string) bool {
	for _, n := range c {
		if n != nil && n.HasPendingBackgroundNotifications(sessionID) {
			return true
		}
	}
	return false
}
