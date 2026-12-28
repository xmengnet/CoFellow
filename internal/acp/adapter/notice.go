package adapter

import (
	"fmt"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/types"
)

// notice 是 ACP 的「临时提示」：不进会话历史，只让用户知道「刚才发生了什么」。
//
// 为什么需要：CoFellow 内部有不少用户能感知但不该进正文的事件——上下文压缩、
// 断流重试、模型重试。桌面端有 toast/时间线，ACP 客户端没有对应语义，
// 不发 notice 就完全静默，用户只会觉得「卡了一下」。
//
// 门控：客户端必须声明 session.notices，否则不发（规范要求）。

// supportsNotices 判断客户端是否声明了 notice 能力。
func (a *Agent) supportsNotices() bool {
	return a.supports(func(c acp.ClientCapabilities) bool {
		return c.Session != nil && c.Session.Notices != nil
	})
}

// sendNotice 发一条提示。客户端不支持时静默丢弃。
func (a *Agent) sendNotice(st *sessionState, severity, title, description string) {
	if !a.supportsNotices() {
		return
	}
	a.sendUpdate(st, acp.NewNotice(severity, title, description))
}

// supportsCompaction 判断客户端是否声明了压缩时间线能力。
func (a *Agent) supportsCompaction() bool {
	return a.supports(func(c acp.ClientCapabilities) bool {
		return c.Session != nil && c.Session.Compaction != nil
	})
}

// sendCompaction 发一条压缩生命周期更新。客户端不支持时静默丢弃。
func (a *Agent) sendCompaction(st *sessionState, id, status string) {
	if !a.supportsCompaction() || id == "" {
		return
	}
	a.sendUpdate(st, acp.NewCompactionUpdate(id, status))
}

// compactionStatus 把内核的压缩状态映射成 ACP 的压缩状态。
//
// skipped 返回空串（不发）：它表示「这次不需要压缩」，不是一次压缩事件。
func compactionStatus(s types.ContextCompactingStatus) string {
	switch s {
	case types.ContextCompactingStarted, types.ContextCompactingRetrying:
		return acp.CompactionInProgress
	case types.ContextCompactingCompleted:
		return acp.CompactionCompleted
	case types.ContextCompactingFailed:
		return acp.CompactionFailed
	case types.ContextCompactingInterrupted:
		return acp.CompactionCancelled
	}
	return ""
}

// noticeForCompacting 把压缩生命周期翻译成提示。
//
// 只发用户需要知道的三个节点：开始、完成、失败。retrying/skipped/interrupted
// 要么是内部细节，要么紧接着会有终态，发了只会刷屏。
func (a *Agent) noticeForCompacting(st *sessionState, p types.ContextCompactingPayload) {
	// 有压缩时间线能力的客户端走 compaction_update（结构化、可原地更新）；
	// 没有的退化成 notice（一次性提示）。
	if a.supportsCompaction() {
		if status := compactionStatus(p.Status); status != "" {
			a.sendCompaction(st, p.OperationID, status)
		}
		return
	}

	switch p.Status {
	case types.ContextCompactingStarted:
		a.sendNotice(st, acp.NoticeInfo, "正在压缩上下文", "较早的对话会被总结成摘要，腾出上下文容量。")
	case types.ContextCompactingCompleted:
		desc := ""
		if p.PreTokens > 0 && p.PostTokens > 0 {
			desc = fmt.Sprintf("%d → %d tokens", p.PreTokens, p.PostTokens)
		}
		a.sendNotice(st, acp.NoticeInfo, "上下文已压缩", desc)
	case types.ContextCompactingFailed:
		a.sendNotice(st, acp.NoticeWarning, "上下文压缩失败", "本轮继续使用未压缩的上下文。")
	}
}

// noticeForStreamDiscarded 提示「半截输出被丢弃、正在重开流」。
//
// 不提示的话用户会看到正文突然从头开始，像是模型抽风。
func (a *Agent) noticeForStreamDiscarded(st *sessionState, p types.StreamDiscardedPayload) {
	desc := ""
	if p.MaxAttempts > 0 {
		desc = fmt.Sprintf("第 %d/%d 次恢复", p.Attempt, p.MaxAttempts)
	}
	a.sendNotice(st, acp.NoticeWarning, "输出中断，正在重试", desc)
}

// noticeForRetrying 提示模型请求进入退避重试。
func (a *Agent) noticeForRetrying(st *sessionState, p types.RetryingPayload) {
	desc := ""
	if p.MaxAttempts > 0 {
		desc = fmt.Sprintf("第 %d/%d 次", p.Attempt, p.MaxAttempts)
	}
	if p.Reason != "" {
		if desc != "" {
			desc += "，"
		}
		desc += p.Reason
	}
	a.sendNotice(st, acp.NoticeInfo, "模型请求重试中", desc)
}
