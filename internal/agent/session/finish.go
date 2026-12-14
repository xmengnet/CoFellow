package session

import (
	"context"
	"errors"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件承载「一轮结束后如何落盘」（docs/kernel/p1-session-seat-steps.md S4）。
//
// 搬迁来源：internal/ui/chat.go 的 submitContent defer 段。搬过来的理由不是
// 「代码更整齐」，而是这些是**编排语义**：落盘顺序、用量归属、中断闭合
// 都属于「一次轮次」的定义，CLI / 手机 / Bot 全都要一致。
//
// 三条不变量（原实现注释已写明，搬迁时不能丢）：
//  1. 先 SaveSession 再 RecordTurnUsage —— RecordTurnUsage 是「读盘 → 追加 → 写盘」，
//     反过来会把它刚写入的 TurnUsages 用旧内存副本覆盖掉；
//  2. 中断（用户停止）同样落盘，并追加 interruptNotice，让模型下一轮知道上轮被叫停；
//  3. 上下文分类随会话落盘，否则切走再切回只能退化成字符估算。

// InterruptNotice 是本轮被用户停止后追加到历史的中断标记。
//
// 用 user 角色而不是 assistant：它是「用户叫停」这件事的陈述，
// 模型下一轮看到它就知道上条回复没有说完，不必继续被截断的思路。
const InterruptNotice = types.InterruptNotice

// SessionRepo 是 seat 落盘所需的最小存储接口。
//
// 只声明用到的两个方法：seat 不需要 List/Delete/搜索，
// 把整个 SessionStore 拉进来会让 seat 的测试必须造一个真存储。
type SessionRepo interface {
	SaveSession(sess *SessionRecord) error
	RecordTurnUsage(sessionID string, rec types.TurnUsageRecord) error
}

// SessionRecord 是 seat 视角下的会话：足够落盘，不暴露存储实现。
//
// 直接复用 internal/session.Session 会形成 agent/session → internal/session
// 的依赖，而那个包还要被 UI 与自动化共用。这里只保留 seat 真正读写的字段，
// 由 adapter 在构造 seat 时填充。
type SessionRecord struct {
	ID            string
	Usage         *types.TokenUsage
	LastBreakdown *types.ContextBreakdown
	// Messages 是会话历史；seat 写回后由 adapter 负责持久化。
	Messages []types.ModelMessage
	// ActiveContext 是模型可见投影（压缩后的 summary + 保留段）。
	ActiveContext []types.ModelMessage
	// CompactBoundary 是最近一次有效压缩断点。
	CompactBoundary *types.CompactBoundary
}

// TurnOutcome 是一轮的执行结果，供 seat 决定落盘内容。
type TurnOutcome struct {
	SessionID string
	TurnID    string
	// History 是本轮执行后的完整历史（来自 TurnRunner 的返回值）。
	// 注意：这是「模型本轮实际看到的上下文」，可能已被 EnforceBudget 裁剪；
	// 不能拿它覆盖 transcript。
	History []types.ModelMessage
	// Added 是本轮新产生的消息（不含传入的历史）。seat 用它往 transcript 追加，
	// 保证压缩只影响投影、不删除原始对话（方案 B，见 context-compaction-spec.md）。
	// 老实现/桩未提供时为空，此时回退到「整体替换」的旧语义。
	Added []types.ModelMessage
	// CompactBoundary 是本轮产生的压缩边界（没有压缩时为 nil）。
	// 它只影响投影，不影响 transcript。
	CompactBoundary *types.CompactBoundary
	// Err 是本轮的错误；nil 表示成功。
	Err error
	// Detail 是本轮用量明细，由 runner 提供。
	Detail types.TurnUsageRecord
	// Breakdown 是本轮输入的分类占用。
	Breakdown types.ContextBreakdown
	// LastPromptTokens 是本轮最后一步的输入 token 数（上下文占用估算），
	// 供 UI 的上下文环显示；供应商不返回 usage 时由调用方兜底估算。
	LastPromptTokens int
}

// Interrupted 报告本轮是否被用户主动停止（而不是模型/工具失败）。
//
// 与 loop.ErrInterrupted 的判定保持一致，但不 import loop：
// seat 要能独立于执行引擎被测试。
func (o TurnOutcome) Interrupted() bool {
	return o.Err != nil && (errors.Is(o.Err, context.Canceled) || isInterruptErr(o.Err))
}

// IsInterruptError 报告错误是否代表「用户主动停止」而不是执行失败。
//
// 导出给 agent 层的自动化执行路径复用：定时任务被超时/停止时同样应记
// cancelled 而不是 error，两处判定必须一致，否则统计里会出现一半 cancelled
// 一半 error 的同一类中断。
func IsInterruptError(err error) bool {
	return err != nil && (errors.Is(err, context.Canceled) || isInterruptErr(err))
}

// isInterruptErr 通过错误消息判定是否为中断。
// loop.ErrInterrupted 的定义是 "turn interrupted by user"，这里不依赖该包，
// 因此用文本匹配——它只在「是否落盘半轮」这一处使用，误判代价是
// 多保留半轮输出（可接受）；漏判才会丢用户内容。
func isInterruptErr(err error) bool {
	if err == nil {
		return false
	}
	return contains(err.Error(), "turn interrupted by user")
}

func contains(haystack, needle string) bool {
	if len(needle) == 0 || len(haystack) < len(needle) {
		return false
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

// UsageStatus 把执行结果映射为统计状态。
func (o TurnOutcome) UsageStatus() types.TurnUsageStatus {
	switch {
	case o.Err == nil:
		return types.TurnUsageCompleted
	case errors.Is(o.Err, context.Canceled):
		return types.TurnUsageCancelled
	case isInterruptErr(o.Err):
		return types.TurnUsageCancelled
	default:
		return types.TurnUsageError
	}
}

// ApplyToSession 把本轮结果写回会话记录（纯内存，不落盘）。
//
// 只要本轮产生了历史消息（无论成功、用户中断还是异常中止），都写回会话记录并落盘，
// 避免会话异常中止后用户的问题和已输出的半轮内容丢失。
// 返回是否写回了历史。
func (o TurnOutcome) ApplyToSession(rec *SessionRecord) bool {
	if rec == nil {
		return false
	}
	wroteHistory := false
	switch {
	case len(o.Added) > 0:
		// 方案 B：transcript 只追加，绝不因压缩而丢历史。
		rec.Messages = append(append([]types.ModelMessage(nil), rec.Messages...), o.Added...)
		wroteHistory = true
	case len(o.History) > 0:
		// 兼容旧 runner / 测试桩：没有增量信息时保持原语义。
		rec.Messages = o.History
		wroteHistory = true
	}
	if wroteHistory {
		if o.Interrupted() {
			rec.Messages = append(rec.Messages, types.ModelMessage{
				Role:      types.RoleUser,
				Content:   types.NewTextContent(InterruptNotice),
				CreatedAt: time.Now(),
			})
		}
	}
	if !o.Breakdown.IsZero() {
		b := o.Breakdown
		rec.LastBreakdown = &b
	}
	return wroteHistory
}

// UpdateActiveContext 在 transcript 更新后重建模型可见投影。
//
// 这是方案 B 的收尾语义：压缩断点只在投影里生效，
// transcript 保持完整；没有断点时投影为空（模型直接读 transcript）。
func (o TurnOutcome) UpdateActiveContext(rec *SessionRecord) {
	if rec == nil {
		return
	}
	// 本轮产生了新压缩时以它为准；否则沿用会话里已有的边界。
	if o.CompactBoundary != nil && o.CompactBoundary.Summary != "" {
		rec.CompactBoundary = o.CompactBoundary
	}
	if rec.CompactBoundary == nil || rec.CompactBoundary.Summary == "" {
		rec.ActiveContext = nil
		return
	}
	b := rec.CompactBoundary
	// 按稳定 ID 取保留段：本轮追加消息不会让边界漂移；
	// ID 找不到（例如用户截断掉保留段起点）时保守失效。
	tail, ok := preservedFromID(rec.Messages, b.PreservedFromID)
	if !ok {
		rec.CompactBoundary = nil
		rec.ActiveContext = nil
		return
	}
	prefix := types.ContextPrefix(rec.Messages)
	projected := make([]types.ModelMessage, 0, len(tail)+len(prefix)+2)
	projected = append(projected, prefix...)
	projected = append(projected, types.NewCompactSummaryMessage(b.Summary))
	// 与 internal/session.RebuildActiveContext 保持同一投影形态：
	// 已批准方案引用随边界持久化，重启/切回会话时必须一起恢复；
	// 位置固定在摘要之后、保留段之前，避免每轮重建后变成最后一条消息。
	if b.PlanFileReference != "" {
		projected = append(projected, types.NewCompactPlanReferenceMessage(b.PlanFileReference))
	}
	if len(tail) > 0 {
		projected = append(projected, tail...)
	}
	rec.ActiveContext = projected
}

// preservedFromID 返回保留段；fromID 为空表示没有保留段（合法）。
func preservedFromID(messages []types.ModelMessage, fromID string) ([]types.ModelMessage, bool) {
	if fromID == "" {
		return nil, true
	}
	for i := range messages {
		if messages[i].ID == fromID {
			return messages[i:], true
		}
	}
	return nil, false
}

// FinishTurnWith 执行一轮的收尾：写回会话 → 落盘 → 记录用量。
//
// repo 为 nil 时退化为纯内存（无头测试/无持久化环境），与改造前的
// `else if usage := ...` 分支语义一致：只在内存累加用量。
//
// 顺序不可交换：见文件头的不变量 1。
func (s *Seat) FinishTurnWith(out TurnOutcome, rec *SessionRecord, repo SessionRepo) {
	if rec == nil {
		s.FinishTurn(out.TurnID)
		return
	}

	out.ApplyToSession(rec)
	out.UpdateActiveContext(rec)

	if repo == nil {
		// 无存储时按旧行为在内存累加，保持上下文展示语义。
		if usage := out.Detail.Totals(); !usage.IsZero() {
			if rec.Usage == nil {
				rec.Usage = &types.TokenUsage{}
			}
			rec.Usage.Add(usage)
		}
		s.FinishTurn(out.TurnID)
		return
	}

	// 先保存本轮消息，再追加用量明细。
	_ = repo.SaveSession(rec)
	_ = repo.RecordTurnUsage(rec.ID, out.Detail)

	s.FinishTurn(out.TurnID)
}
