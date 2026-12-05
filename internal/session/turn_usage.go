package session

// turn_usage.go：逐轮用量与消息截断的一致性。
//
// 背景（2026-11-30 用户反馈）：编辑上一轮并重新生成后，旧的「本轮失败」
// 卡片仍然留在对话里。根因是 TruncateAt 只删消息、没删 turn_usages；
// hydrate 把残留的 error/cancelled 记录当成「没有 assistant 可绑的孤儿轮」
// 补回一张失败卡。这里提供两个纯函数，让消息截断与用量截断用同一套计数规则。

import (
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// CountUserTurns 按 UI 的轮次聚合规则统计消息里有多少轮用户提问。
//
// 轮次只由「真实的用户输入」开始：
//   - synthetic 是宿主注入的上下文公告，不渲染也不产生轮次；
//   - 中断标记是同一轮内的收尾提示，不是新的提问。
func CountUserTurns(messages []types.ModelMessage) int {
	turns := 0
	for _, m := range messages {
		if m.Role != types.RoleUser || m.Synthetic {
			continue
		}
		if strings.TrimSpace(m.Content.PlainText()) == types.InterruptNotice {
			continue
		}
		turns++
	}
	return turns
}

// KeepTurnUsages 保留前 keep 条用量记录（返回新切片，不修改入参）。
//
// keep 超过现有条数时原样返回；用于兼容「历史被别处截断过、用量比消息多」
// 的旧数据。
func KeepTurnUsages(usages []types.TurnUsageRecord, keep int) []types.TurnUsageRecord {
	if keep <= 0 {
		return nil
	}
	if keep >= len(usages) {
		return usages
	}
	return usages[:keep:keep]
}
