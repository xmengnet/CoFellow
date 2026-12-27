package session

import (
	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/types"
)

// 本文件是「完整 transcript」与「模型可见上下文」之间唯一的分界线
// （docs/kernel/context-compaction-spec.md §3.3 方案 B）。
//
// 不变量：
//  1. transcript（Session.Messages）只增不删，压缩不得改写它；
//  2. 模型只能看到 ProjectActiveContext 的结果；
//  3. 没有任何压缩时，投影必须与旧行为逐条一致（否则等于静默改历史）。

// OriginWireNotePrefix 是写给模型的来源说明前缀：固定开头让模型一眼把
// 「宿主补的来源」和用户正文分开（口径同 Cindy 的 `[消息来源]`）。
const OriginWireNotePrefix = "[消息来源] "

// WithOriginWireNotes 返回一份「模型可见」的历史副本：给带来源的 user 消息
// 前置一句事实说明，其余消息原样复制。
//
// 为什么单独一个函数、而不改 ProjectActiveContext：
//   - transcript（落盘）必须保留干净正文——用户气泡要显示原文；
//   - 压缩摘要读的是「模型真正看到的东西」，所以压缩路径仍用纯投影，
//     由调用方决定要不要带说明（见 origin spec §4.2）；
//   - UI 只需要估算 token，不应看到这段宿主文案。
//
// 返回切片总是新分配，调用方可自由追加而不污染会话记录。
func WithOriginWireNotes(messages []types.ModelMessage) []types.ModelMessage {
	if len(messages) == 0 {
		return messages
	}
	out := make([]types.ModelMessage, len(messages))
	copy(out, messages)
	for i := range out {
		note := out[i].Origin.WireNote()
		if note == "" || out[i].Role != types.RoleUser {
			continue
		}
		// Content 是模型真正读到的那份；DisplayText 保持原样（UI 仍显示原文）。
		out[i].Content = types.NewTextContent(OriginWireNotePrefix + note + "\n" + out[i].Content.PlainText())
	}
	return out
}

// ProjectActiveContext 返回模型本轮应当看到的历史。
//
// 优先级：
//   - ActiveContext 非空：直接使用（调用方已在压缩时重建好）；
//   - 否则使用完整 transcript（未压缩 / 旧会话）。
//
// 返回切片总是新分配，调用方可自由追加而不污染会话记录。
func ProjectActiveContext(sess *Session) []types.ModelMessage {
	if sess == nil {
		return nil
	}
	if len(sess.ActiveContext) > 0 {
		return append([]types.ModelMessage(nil), sess.ActiveContext...)
	}
	if len(sess.Messages) == 0 {
		return nil
	}
	return append([]types.ModelMessage(nil), sess.Messages...)
}

// RebuildActiveContext 依据 boundary 与 transcript 重建模型可见投影。
//
// 投影 = system 前缀 + 摘要 + 保留段。前缀必须留下：TurnLoop 只用
// history[0] 是否为 system 判断「要不要装配系统提示词」，投影以摘要开头
// 会让基础提示词与记忆索引永久消失且无法自愈（见 types.ContextPrefix）。
//
// summary 以 RoleSystem 呈现：Go 的 Anthropic 适配只接受顶层 system，
// 若用 RoleUser 会挤在 user 段里，且会被 UI 当成真实用户消息。
// 这里用 system 保证「只给模型看」的语义在两种协议下一致。
func RebuildActiveContext(sess *Session) {
	if sess == nil {
		return
	}
	b := sess.CompactBoundary
	if b == nil || b.Summary == "" {
		// 没有有效边界时投影等同 transcript；保留 nil 以兼容旧会话。
		sess.ActiveContext = nil
		return
	}

	prefix := types.ContextPrefix(sess.Messages)
	tail := preservedTail(sess.Messages, b.PreservedFromID)
	projected := make([]types.ModelMessage, 0, len(prefix)+len(tail)+2)
	projected = append(projected, prefix...)
	// 摘要正文与实时压缩路径共用同一个 builder：冷恢复后的投影必须与
	// 压缩当时模型看到的字节一致，否则 prompt cache 失效，保留段提醒也会丢。
	summaryText := corecontext.BuildCompactSummaryMessage(b.Summary, corecontext.CompactSummaryOptions{
		PreservedMessagesKept: b.PreservedFromID != "",
		SuppressFollowup:      b.Trigger != "manual",
	})
	projected = append(projected, types.NewCompactSummaryMessageRaw(summaryText))
	// 已批准方案引用随边界持久化；冷恢复重建投影时必须一起恢复，
	// 否则重启后模型只剩摘要、长任务丢失方案锚点。
	// 位置固定在摘要之后、保留段之前（原版位置），不能放到末尾：
	// 每轮重建时它都会变成「最后一条消息」，语义会从上下文变成追赶指令。
	if b.PlanFileReference != "" {
		projected = append(projected, types.NewCompactPlanReferenceMessage(b.PlanFileReference))
	}
	if len(tail) > 0 {
		projected = append(projected, tail...)
	}
	sess.ActiveContext = projected
}

// InvalidateCompaction 在 transcript 被截断或分支后调用，丢弃已失效的压缩。
//
// 触发场景：用户在「压缩前」的消息上编辑/重试，或从压缩前分支出去。
// 若不失效，模型会带着「摘要说做过、实际已不存在」的上下文继续执行。
func InvalidateCompaction(sess *Session) {
	if sess == nil {
		return
	}
	sess.CompactBoundary = nil
	sess.ActiveContext = nil
}

// NormalizeCompaction 在加载会话后做一次自愈：
// 边界指向的区间越界（旧数据/手工编辑）时按「不压缩」处理，避免投影出错误历史。
func NormalizeCompaction(sess *Session) {
	if sess == nil || sess.CompactBoundary == nil {
		sessActiveContextClear(sess)
		return
	}
	b := sess.CompactBoundary
	fromIdx, toIdx, ok := messageRange(sess.Messages, b.CoverFromID, b.CoverToID)
	if !ok || fromIdx > toIdx {
		InvalidateCompaction(sess)
		return
	}
	// 保留段必须位于被覆盖区间之后；否则说明边界被破坏，保守失效。
	if b.PreservedFromID != "" {
		idx := indexOfMessageID(sess.Messages, b.PreservedFromID)
		if idx < 0 || idx <= toIdx {
			InvalidateCompaction(sess)
			return
		}
	}
	RebuildActiveContext(sess)
}

// preservedTail 按稳定 ID 找到保留段；ID 为空表示没有保留段。
func preservedTail(messages []types.ModelMessage, fromID string) []types.ModelMessage {
	if fromID == "" {
		return nil
	}
	idx := indexOfMessageID(messages, fromID)
	if idx < 0 {
		return nil
	}
	return messages[idx:]
}

// messageRange 返回两端 ID 在 transcript 中的下标（闭区间）。
func messageRange(messages []types.ModelMessage, fromID, toID string) (int, int, bool) {
	if fromID == "" || toID == "" {
		return 0, 0, false
	}
	from := indexOfMessageID(messages, fromID)
	to := indexOfMessageID(messages, toID)
	if from < 0 || to < 0 {
		return 0, 0, false
	}
	return from, to, true
}

func indexOfMessageID(messages []types.ModelMessage, id string) int {
	if id == "" {
		return -1
	}
	for i := range messages {
		if messages[i].ID == id {
			return i
		}
	}
	return -1
}

func sessActiveContextClear(sess *Session) {
	if sess != nil {
		sess.ActiveContext = nil
	}
}
