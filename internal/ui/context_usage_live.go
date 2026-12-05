package ui

import (
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
)

// 本文件是「上下文容量面板的实时刷新」：把容量快照的更新时机从「整轮收尾」
// 提前到「每次模型调用结束」（model.step 事件）与「压缩完成」（context.compacted）。
//
// 为什么：改造前 LastPromptTokens / LastBreakdown / 缓存命中只在
// onSubmissionFinished 赋值，一轮跑几分钟圆环全程不动，压缩回落也要等收尾。
// 原版 ZCode 在 product-projection.ts 的 ModelComplete 里直接写
// contextWindowState.usedTokens（:5884），压缩 success + tokensAfter 时立即
// 写回（:6033）——本文件对齐这两个时机。
//
// 口径约定：
//   - used（圆环水位）= 该步 ContextTokens（单步请求的输入就是当前上下文占用）；
//   - LastPromptTokens 同步成该步值（字段语义本就是「最后一步的输入」）；
//   - 缓存命中率运行中按单步（LastStep*），收尾恢复整轮（LastTotalInputTokens）；
//   - Breakdown 随 step 下发（StepUsage.Breakdown），压缩后作废等下一轮重估。
//
// 线程模型：与 AppendModelStepFor 相同——事件在执行协程上到达，
// 经 dispatchUI 切回 UI 线程，调用方需持有 app.mu。

// applyModelStepUsageLocked 把一次模型调用的用量写进容量快照。
// 只对当前显示会话生效：后台会话/侧聊轮次的水位不能污染主会话圆环。
// 调用方需持有 app.mu。
func (app *ChatApp) applyModelStepUsageLocked(sessionID string, step types.StepUsage) {
	if app.CurrentSession == nil || app.CurrentSession.ID != sessionID {
		return
	}
	// ContextTokens 是该步真实发送的输入（= InputTokens）；为 0 时（畸形事件）
	// 不覆盖现有水位，避免一次坏数据把圆环清零。
	if step.ContextTokens > 0 {
		app.LastPromptTokens = step.ContextTokens
	}
	// 单步缓存口径：cachedRatio 在运行中优先读这两个字段。
	app.LastStepInputTokens = step.InputTokens
	app.LastStepCachedTokens = step.CachedTokens
	// 分类占用随 step 下发（与该步同一次请求算出）；没有时保留旧值——
	// 分类是慢变量，缺一帧占比条不至于失真。
	if step.Breakdown != nil && !step.Breakdown.IsZero() {
		app.LastBreakdown = *step.Breakdown
	}
}

// applyCompactionUsageLocked 在压缩完成后立即回落水位。
// PostTokens<=0 的通知（如 rapid-refill 熔断的 blocked 提示）不动水位：
// 那类事件表示「压缩被拒绝」，上下文没有变小。
// 调用方需持有 app.mu。
func (app *ChatApp) applyCompactionUsageLocked(sessionID string, p types.ContextCompactedPayload) {
	if app.CurrentSession == nil || app.CurrentSession.ID != sessionID {
		return
	}
	if p.PostTokens <= 0 {
		return
	}
	app.LastPromptTokens = p.PostTokens
	// 分类占用按压缩前的上下文算的，压缩后立即作废；下一轮 model.step
	// 会带来新投影的拆解（与 /compact 命令路径的语义一致）。
	app.LastBreakdown = loop.ContextBreakdown{}
	// 压缩后的水位与压缩前不可比，单步缓存口径一并作废，避免用旧分母算命中率。
	app.LastStepInputTokens = 0
	app.LastStepCachedTokens = 0
}

// clearStepUsageLocked 在整轮收尾时清掉单步缓存口径，让命中率回到整轮平均。
// 调用方需持有 app.mu。
func (app *ChatApp) clearStepUsageLocked() {
	app.LastStepInputTokens = 0
	app.LastStepCachedTokens = 0
}
