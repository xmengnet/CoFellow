package ui

import (
	"liyp.cc/cofellow/internal/core/types"
)

// 本文件是「内核事件 → UI 渲染」的 adapter（kernel-ui-decoupling-spec.md §3 的 O4）。
//
// 职责边界：只做「事件 → 渲染动作」的翻译，不含任何编排语义。
// 轮次准入、队列、取消、落盘、用量仍由 submitContent 与 TurnRunner 负责。
//
// 多会话并行后，**每个渲染动作都必须按 ev.SessionID 路由**：
// 一个会话的正文/工具卡只能写进它自己的那条 assistant 消息。
// 若统一写到「当前显示会话」，A 会话跑着时用户切到 B，A 的增量就会画到 B 上。
//
// 线程模型：事件由 Agent 执行协程发出（SeqSink 在其上串行化），
// 每个渲染动作自身经 dispatchUI 切回 UI 线程。

// applyChildSessionTurnEvent 把子会话（子智能体 child loop）的事件画进已打开
// 的子代理侧栏 tab。
//
// 为什么不复用 applyTurnEvent：那条路径进来会先把事件交给系统通知器，子会话的
// turn.finished 会被当成普通任务完成去弹通知（子代理数量多，会刷屏）；没有 tab
// 时还会落到主对话渲染分支。这里只做一件事：找到该子会话的 tab 就写进去，
// 找不到就丢弃——重新打开面板会从落盘的 transcript 重建。
func (app *ChatApp) applyChildSessionTurnEvent(ev types.TurnEvent) {
	if tab := app.SubagentTabForSession(ev.SessionID); tab != nil {
		app.applySubagentSessionEvent(tab, ev)
	}
}

// applyTurnEvent 把一个内核事件分派给对应的渲染动作。
//
// 未处理的事件类型直接忽略而不是报错：契约先于实现
// （permission.asked / question.asked 要等 S6 才会真正发出），
// adapter 必须能容忍未知类型。
//
// 刻意不在 turn.finished 里改 IsStreaming/RunningSessionID：
// submitContent 的 defer 才是「轮次结束」的唯一写者，它还要冻结工时、
// 清 activeAssist、续发队首。adapter 抢先清除会让排队消息在上一轮收尾前就开跑。
func (app *ChatApp) applyTurnEvent(ev types.TurnEvent) {
	sessionID := ev.SessionID
	// 辅助对话是伴生并行问答：按「会话身份」路由而不是「右侧栏当前有没有 tab」。
	// 切到其它主会话或关掉页签后，辅助对话事件仍在后台跑——若靠 tab 是否存在来分流，
	// 这些事件会穿透到下面的主对话分支（混进正文、队列或压缩提示缓存）。
	if app.isSideChatSessionID(sessionID) {
		// 防御性清理可能残留的主对话运行态映射，确保后续非辅助事件也不串写。
		app.mu.Lock()
		if app.activeAssist != nil {
			delete(app.activeAssist, sessionID)
		}
		app.mu.Unlock()
		if tab := app.SideChatTabForSession(sessionID); tab != nil {
			app.applySideChatEvent(tab, ev)
		}
		// 没有打开的页签时直接丢弃实时增量：内核已落盘，切回来从 transcript 重建。
		return
	}

	// 通知策略层先消费：它是旁路能力，判定出错绝不能影响下面的渲染分派。
	// 内部只做判定与去重（平台调用由宿主 Sender 完成），不阻塞执行协程。
	if app.shouldForwardTurnEventToNotifier(ev) {
		app.forwardTurnEventToNotifier(ev)
	}

	// 伙伴委派任务进度：旁路 fold（见 buddy_task_progress.go）。必须挂在各类
	// 展示过滤之前——任务也是普通会话，它的事件要同时喂给进度快照与已开页签。
	app.observeBuddyTaskEvent(ev)
	// 已打开的伙伴任务页签：实时续写。不 return：任务会话可能同时是当前主会话，
	// 还要继续走下面的常规渲染分支。
	if tab := app.BuddyTaskTabForSession(ev.SessionID); tab != nil {
		app.applyBuddyTaskSessionEvent(tab, ev)
	}

	// 子智能体的执行有自己的子会话：增量只进它的侧栏 tab，
	// 绝不能落进主对话（否则用户会在主回答里看到子智能体的碎碎念）。
	if tab := app.SubagentTabForSession(sessionID); tab != nil {
		app.applySubagentSessionEvent(tab, ev)
		return
	}
	// 辅助对话有独立展示渠道：增量写进它自己的 tab，不进主会话消息列表。
	if tab := app.SideChatTabForSession(sessionID); tab != nil {
		app.applySideChatEvent(tab, ev)
		return
	}
	switch ev.Kind {
	case types.EventText:
		var p types.DeltaPayload
		if err := ev.DecodePayload(&p); err == nil && p.Text != "" {
			app.AppendTextStreamFor(sessionID, p.Text)
		}
	case types.EventReasoning:
		var p types.DeltaPayload
		if err := ev.DecodePayload(&p); err == nil && p.Text != "" {
			app.AppendReasoningStreamFor(sessionID, p.Text)
		}
	case types.EventToolStart:
		var p types.ToolStartPayload
		if err := ev.DecodePayload(&p); err == nil {
			app.AppendToolStartFor(sessionID, p.CallID, p.Name, p.Input)
		}
	case types.EventProviderToolStart:
		// 服务端内置工具（联网搜索/开页/出图）由上游执行，开始与结算各发一次；
		// 名字与输入在 call_started 与 call_completed 之间各带一半，两次都要合并。
		//
		// 为什么必须在这里建卡而不是等 tool.end 兜底：DeepSeek 实测
		// call_started/call_completed 全部早于 delta.content，模型先检索再作答。
		// 等到 tool.end 才建，UpsertToolEnd 会把卡追加到末尾——那时正文已经写进
		// parts，用户看到的就是「先回答、后检索」；切走会话再回来走历史重建
		// （insertToolPartByKind 把服务端调用插在正文之前）又恢复正常。
		var p types.ProviderToolPayload
		if err := ev.DecodePayload(&p); err == nil && p.ID != "" {
			app.AppendProviderToolFor(sessionID, p.ID, p.Name, p.Input, p.Output, p.Done)
		}
	case types.EventToolEnd:
		var p types.ToolEndPayload
		if err := ev.DecodePayload(&p); err == nil {
			app.AppendToolEndWithArtifactsFor(sessionID, p.CallID, p.Name, p.Output, p.Artifacts, p.Err != "")
		}
	case types.EventRetrying:
		// 原版对这两级分别显示「正在重试模型流...」与「正在恢复中断的模型流...」
		// （i18n/locales/zh-CN.ts:281/283）。不显示的话，429 退避最长 60s，
		// 用户看到的就是「思考中」卡住不动。
		var p types.RetryingPayload
		if err := ev.DecodePayload(&p); err == nil {
			app.SetRetryingFor(sessionID, p)
		}
	case types.EventStreamDiscarded:
		// 断流恢复：新流会从头吐，先撕掉已画出的半截输出。
		var p types.StreamDiscardedPayload
		if err := ev.DecodePayload(&p); err == nil {
			app.DiscardTurnTailFor(sessionID, p.DiscardedTextChars, p.DiscardedReasoningChars)
		}
	case types.EventContextCompacting:
		var p types.ContextCompactingPayload
		if err := ev.DecodePayload(&p); err == nil && p.OperationID != "" {
			app.AppendCompactingNoticeFor(sessionID, p)
		}
	case types.EventContextCompacted:
		var p types.ContextCompactedPayload
		if err := ev.DecodePayload(&p); err == nil {
			app.AppendCompactionNoticeFor(sessionID, p)
			// 压缩成功后水位立即回落（对齐原版 :6033）：不能等整轮收尾，
			// 否则压缩后到收尾前的几分钟里圆环仍显示压缩前的巨大占用。
			app.dispatchUI(func() {
				app.mu.Lock()
				defer app.mu.Unlock()
				app.applyCompactionUsageLocked(sessionID, p)
			})
		}
	case types.EventMemoryRecalled:
		var p types.MemoryRecalledPayload
		if err := ev.DecodePayload(&p); err == nil && len(p.Items) > 0 {
			app.AppendMemoryRecallFor(sessionID, p.Items)
		}
	case types.EventCitations:
		var p types.CitationsPayload
		if err := ev.DecodePayload(&p); err == nil && len(p.Citations) > 0 {
			app.AppendCitationsFor(sessionID, p.Citations)
		}
	case types.EventModelStep:
		// 逐次模型调用结算：调用轨迹在整轮结束前就能显示真实耗时与用量。
		var p types.StepUsage
		if err := ev.DecodePayload(&p); err == nil {
			app.AppendModelStepFor(sessionID, p)
			// 容量快照同步刷新（对齐原版 ModelComplete 直接写 usedTokens）：
			// 圆环与分类占比随每次模型调用实时变化，不再等整轮收尾。
			app.dispatchUI(func() {
				app.mu.Lock()
				defer app.mu.Unlock()
				app.applyModelStepUsageLocked(sessionID, p)
			})
		}
	case types.EventTurnStarted:
		// 轮次生命周期目前不需要额外渲染：状态文案与运行态由 submitContent 维护。
		// 保留分支是为了让「收到但暂不处理」与「根本不认识」在代码里可区分。
	case types.EventTurnFinished:
		// 轮次结束会改会话的 message_count/updated_at/未读态，侧栏元数据缓存
		// 必须立刻失效，否则要等 TTL 到期才显示最新排序与角标。
		app.invalidateSessionMetaCache()
	}
}

// shouldForwardTurnEventToNotifier 判断内核事件是否该交给系统通知与未读标记。
// 辅助对话不弹系统通知、不标未读（避免用户点通知把 child 会话当主任务打开进正文）。
func (app *ChatApp) shouldForwardTurnEventToNotifier(ev types.TurnEvent) bool {
	return !app.isSideChatSessionID(ev.SessionID)
}
