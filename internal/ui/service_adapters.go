package ui

// service_adapters.go：内核 service → UI 展示的适配层
// （kernel-ui-decoupling-spec.md §10.3 K2.5）。
//
// submitContent 切到 service.Submit 后，UI 不再持有轮次编排：
// 准入排队、协程调度、落盘收尾都在内核。本文件只做「展示定稿」：
//   - OnStarted：渲染用户消息与回复占位（立即起跑在 Submit 内同步触发，
//     排队续发在续跑协程触发，两种都经 dispatchUI 重绘）；
//   - OnFinished：冻结工时、错误卡/成功定稿（SourceIndex 对齐、工具卡合并）；
//   - PrepareRunner：会话级模型/权限档位热同步（执行前）。
//
// 线程模型：三个回调都可能来自 service 的执行协程，状态写入一律持 app.mu，
// 渲染经 dispatchUI 切回 UI 线程（与 applyPermissionAsked 同一模式）。

import (
	"fmt"
	"time"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/locales"
)

// lastRealUserMessageIndex 返回历史里最后一条真实用户提问的下标，没有则 -1。
//
// 「真实」= user 角色且不是合成消息：动态上下文公告（日期 / 项目指令 /
// 技能清单 / 记忆增量）同样是 user 角色，把它当成本轮提问会让编辑/重试
// 定位到公告上。
func lastRealUserMessageIndex(history []types.ModelMessage) int {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == types.RoleUser && !history[i].Synthetic {
			return i
		}
	}
	return -1
}

// lastSyntheticUserMessageIndex 找与内容匹配的最后一条 synthetic user 消息。
//
// 合成唤醒轮次没有用户气泡；本轮助手回复的提取范围必须从通知消息开始，
// 否则会把上一轮的真实提问当成起点，文件变更/正文都会被重复计算。
func lastSyntheticUserMessageIndex(history []types.ModelMessage, content types.ModelMessageContent) int {
	wanted := content.PlainText()
	for i := len(history) - 1; i >= 0; i-- {
		msg := history[i]
		if msg.Role != types.RoleUser || !msg.Synthetic {
			continue
		}
		if wanted == "" || msg.Content.PlainText() == wanted {
			return i
		}
	}
	return lastUserMessageIndex(history)
}

// pendingTurnUI 是一条提交的展示上下文（按 ClientRef 关联）。
// 只存渲染需要的事实；历史真相在内核 service。
type pendingTurnUI struct {
	attachments    []*Attachment
	userMsg        *ChatMessageItem
	assistMsg      *ChatMessageItem
	uiTurnMessages []*ChatMessageItem
}

// nextClientRef 生成 UI 侧提交引用（进程内自增）。
func (app *ChatApp) nextClientRef() string {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.clientRefSeq++
	return fmt.Sprintf("uiref_%d", app.clientRefSeq)
}

// onSubmissionStarted 渲染用户消息与回复占位（原 submitContent 的展示段）。
func (app *ChatApp) onSubmissionStarted(sessionID string, sub agentservice.Submission) {
	// 辅助对话的提交走独立展示渠道：主对话的 Messages/RunningSessionID 不能被动到。
	app.mu.Lock()
	_, isSideChat := app.pendingSideChatByRef[sub.ClientRef]
	app.mu.Unlock()
	if !isSideChat && app.isSideChatSessionID(sessionID) {
		// 非 SubmitSideChatTurn 发起的辅助对话轮次（如子代理完成唤醒合成轮、跨端提交）：
		// 绝不能落入主对话的 pendingByRef / activeAssist / app.Messages 分支。
		app.ensureSideChatTurnPlaceholder(sessionID)
		app.dispatchUI(func() {})
		return
	}
	if isSideChat {
		// 用户消息与占位已在 SubmitSideChatTurn 里即时追加，这里只需回读一次，
		// 让「排队中等候起跑」的提交在起跑时切换到运行态。
		app.dispatchUI(func() {})
		return
	}

	app.mu.Lock()
	// background 表示这条轮次不属于用户眼前正在展示的会话。
	//
	// 判据只能是「目标会话是不是当前显示会话」，不能绑在 sub.Origin 上：
	// 用户自己在 A 里排队、切到 B 后 A 的队首自动起跑时，Origin 为 nil。
	// 旧判据把它当前台轮次，把 A 的用户气泡与助手占位 append 进 B 的
	// app.Messages；A 的正文随后又经 activeAssist[A] 写进同一个对象——
	// 用户看到的就是「切到的新会话里出现了别处的排队消息和回答」。
	// 手机/Web 提交到后台会话、自动化与闲时任务（Channel 有值但 Origin 为 nil）
	// 走的也是这条路径，是「不只是排队会串」的另外几处来源。
	//
	// 后台轮次只登记展示状态（pendingByRef + activeAssist），不触达当前视图：
	// 追加行、Thinking 文案、滚动、胶囊、运行态投影一律不做。
	//
	// 守卫只拦「画行」，不拦「登记」：pendingByRef 是收尾时找回展示上下文的
	// 唯一凭据（onSubmissionFinished 按 ClientRef 查），提前 return 会让后台
	// 会话的收尾静默丢弃——那才是「任务输出串到伙伴会话」的真正成因。
	background := sessionID != "" && (app.CurrentSession == nil || app.CurrentSession.ID != sessionID)

	pt := app.pendingByRef[sub.ClientRef]
	if pt == nil {
		pt = &pendingTurnUI{}
		app.pendingByRef[sub.ClientRef] = pt
	}
	// 排队展示行在起跑时移除；立即起跑的提交没有展示行。
	app.removeQueuedDisplayLocked(sub.ClientRef)

	now := time.Now()
	var userMsg *ChatMessageItem
	if background {
		// 不画行，但助手占位必须登记：后台会话的流式增量与收尾都靠它。
		app.nextMsgID++
		assistMsg := &ChatMessageItem{
			ID:            app.nextMsgID,
			Role:          types.RoleAssistant,
			Text:          "",
			Done:          false,
			SourceIndex:   -1,
			TurnStartedAt: now,
		}
		// 这里已持有 app.mu（setActiveAssistLocked 会再次加锁，直接写 map）。
		//
		// 只登记到「会话 → 活跃助手消息」表；**不能**碰 activeAssistMsg。
		// 后者是「当前显示会话」的快捷访问（chat.go:792 的约定），后台轮次抢走它
		// 会让渲染层把任务的输出画进用户眼前那个会话。
		//
		// 不画行同样适用于合成唤醒轮次：它的「子智能体任务完成」提示只该出现在
		// 目标会话里；但如果用户在该轮运行期间切进去，activateSessionLocked 会靠
		// 这里的登记把活跃消息接回列表，所以登记不能省。
		if app.activeAssist == nil {
			app.activeAssist = make(map[string]*ChatMessageItem)
		}
		if sessionID != "" {
			app.activeAssist[sessionID] = assistMsg
		}
		pt.assistMsg = assistMsg
		// 后台会话的展示状态到此为止：不追行、不滚屏、不改 Thinking 文案。
		app.mu.Unlock()
		return
	}
	if !sub.Synthetic {
		app.nextMsgID++
		userMsg = &ChatMessageItem{
			ID:          app.nextMsgID,
			Role:        types.RoleUser,
			Text:        sub.DisplayText,
			Origin:      sub.Origin,
			Attachments: pt.attachments,
			Done:        true,
			SourceIndex: -1,
			CreatedAt:   now,
		}
		app.Messages = append(app.Messages, userMsg)
	} else {
		// 合成轮次没有用户气泡；用一条不可持久化的分隔提示告诉用户
		// 「Agent 收到后台结果后会继续工作」，否则界面看起来像凭空开始回答。
		app.nextMsgID++
		app.Messages = append(app.Messages, &ChatMessageItem{
			ID:     app.nextMsgID,
			Role:   types.RoleSystem,
			Notice: locales.ServiceAdaptersSubagentDone(),
			Done:   true,
		})
	}
	app.nextMsgID++
	assistMsg := &ChatMessageItem{
		ID:        app.nextMsgID,
		Role:      types.RoleAssistant,
		Text:      "",
		Done:      false,
		Reasoning: "",
		// 原版推理始终默认收起（docs/ui-reference/03-conversation.md §5），
		// 流式期间也不自动展开；展开只由用户点击决定。
		ReasoningOpen: false,
		SourceIndex:   -1,
		// 折叠标题「已工作 N 秒」的起点。OnFinished 冻结成 TurnDurationMs。
		TurnStartedAt: now,
	}
	app.Messages = append(app.Messages, assistMsg)
	app.ListState.FollowEnd = true
	app.ListState.ScrollToEnd()
	app.ShowBackToBottom = false
	app.setActiveAssistLocked(sessionID, assistMsg)
	// 新的一轮开始：收起上一轮的状态胶囊详情，避免旧详情跨轮残留。
	app.closeStatusCapsules()
	app.StatusMessage = "Thinking..."
	pt.userMsg = userMsg
	pt.assistMsg = assistMsg
	pt.uiTurnMessages = app.Messages
	// 运行态归属：seat 是唯一事实，这里只同步派生展示（IsStreaming）。
	if app.CurrentSession != nil && app.CurrentSession.ID == sessionID {
		app.RunningSessionID = sessionID
	}
	app.syncStreamingFlagsLocked()
	// 侧栏把运行中的任务置顶，轮次一开始就要让派生模型重算顺序
	// （见 sidebar_model.go 的 sidebarRunningRev）。
	app.bumpSidebarRunningRev()
	app.mu.Unlock()
	app.dispatchUI(func() {})
}

// onSubmissionFinished 收尾定稿（原 submitContent 的 defer + 错误尾 + 成功尾）。
func (app *ChatApp) onSubmissionFinished(sessionID string, sub agentservice.Submission, done agentservice.TurnDone) {
	app.mu.Lock()
	sideTurn, isSideChat := app.pendingSideChatByRef[sub.ClientRef]
	if isSideChat {
		delete(app.pendingSideChatByRef, sub.ClientRef)
	}
	app.mu.Unlock()
	if isSideChat {
		app.finishSideChatTurn(sideTurn, done)
		return
	}
	if app.isSideChatSessionID(sessionID) {
		// 未登记 pendingSideChatByRef 的辅助对话轮次（合成唤醒轮等）：只收尾侧栏展示，不碰主对话。
		if tab := app.SideChatTabForSession(sessionID); tab != nil {
			if d := sideChatTabData(tab); d != nil && d.Streaming {
				assist := app.activeSideChatAssist(d)
				app.finishSideChatTurn(&pendingSideChatTurn{tabs: tab, data: d, assistMsg: assist}, done)
			}
		}
		return
	}
	app.mu.Lock()
	pt := app.pendingByRef[sub.ClientRef]
	delete(app.pendingByRef, sub.ClientRef)
	app.mu.Unlock()
	if pt == nil || pt.assistMsg == nil {
		// 展示上下文已丢失（会话被删、重复收尾、或打开时自愈出来的占位没有 pending 登记）：
		// 会话若已空闲，把孤儿活跃消息收尾（Done + 工时），否则它会一直停在未完成态，
		// 每次打开会话都被重新挂回列表。
		app.mu.Lock()
		orphan := app.activeAssist[sessionID]
		finalized := orphan != nil && !orphan.Done && !app.isSessionRunningLocked(sessionID)
		if finalized {
			orphan.Done = true
			finishStreamingReasoning(orphan)
			if !orphan.TurnStartedAt.IsZero() {
				orphan.TurnDurationMs = time.Since(orphan.TurnStartedAt)
			}
			rebuildDerived(orphan)
			app.setActiveAssistLocked(sessionID, nil)
		}
		app.mu.Unlock()
		if finalized {
			app.dispatchUI(func() {})
		}
		return
	}
	userMsg, assistMsg := pt.userMsg, pt.assistMsg
	newHistory := done.Outcome.History

	app.Dispatcher(func() {
		app.mu.Lock()
		defer app.mu.Unlock()

		// onScreen 表示这一轮就发生在用户正看着的会话里。
		//
		// 只有 onScreen 的轮次才能改「当前视图」的全局投影（状态文案、窗口水位、
		// 指标、ContextWindow）。后台会话（伙伴派活到别的任务、自动化）收尾时
		// 若照样写这些字段，用户眼前这一轮的水位与状态会被别人的数据覆盖——
		// 表现就是「明明在等回复，状态却跳成 Ready、数字变成另一场的」。
		onScreen := app.CurrentSession != nil && app.CurrentSession.ID == sessionID

		// 展示运行态收尾（seat 状态由 service 的 FinishTurnWith 收）。
		//
		// 收尾闭包是**异步**投递的（win.Update 只入队不等待），而 service 在
		// OnFinished 返回后立刻同步起跑队首：闭包真正执行时，同一会话可能已经
		// 有新一轮在跑。此时无条件清 RunningSessionID / activeAssist 会把新一轮
		// 刚登记的流式目标抹掉，后续 text.delta 全部落空——界面停在「正在思考
		// 并执行任务…」，切走再切回才靠 hydrate 从 transcript 补出正文。
		// 因此只清「仍属于本轮」的状态：运行态看 seat，流式目标看指针归属。
		if app.RunningSessionID == sessionID && !app.isSessionRunningLocked(sessionID) {
			app.RunningSessionID = ""
		}
		app.syncStreamingFlagsLocked()
		// 收尾把任务从「运行中置顶」层挪回按完成时间排的层，派生模型要重算。
		app.bumpSidebarRunningRev()
		if app.activeAssist[sessionID] == assistMsg {
			app.setActiveAssistLocked(sessionID, nil)
		}
		// 本轮收尾后，子代理可能已经结算（含后台子代理完成的合成唤醒轮）：
		// 重算目录，把终态/摘要回填到 Agent 卡、并让活跃胶囊保留刚结束的子代理。
		if onScreen {
			app.refreshSubagentDirectoryLocked()
		}
		assistMsg.Done = true
		finishStreamingReasoning(assistMsg)
		// 冻结本轮工时：优先取内核结算的
		// Detail.DurationMs（与落库 turn_usages.durationMs 同源），保证实时收尾
		// 与切走再切回 hydrate 后显示的秒数一致；缺失时才回退墙钟差值。
		if done.Outcome.Detail.DurationMs > 0 {
			assistMsg.TurnDurationMs = time.Duration(done.Outcome.Detail.DurationMs) * time.Millisecond
		} else if !assistMsg.TurnStartedAt.IsZero() {
			assistMsg.TurnDurationMs = time.Since(assistMsg.TurnStartedAt)
		}
		// 内核层统一计算呈现指标（工时、TPS、缓存命中率、工具分布与窗口水位）
		metrics := types.ComputeTurnMetrics(done.Outcome.Detail, app.CurrentContextWindow)
		assistMsg.Metrics = &metrics
		// 调用轨迹需要逐步明细；运行中的实时段由 Parts 生成，结束后切到这份结算数据。
		assistMsg.UsageSteps = append([]types.StepUsage(nil), done.Outcome.Detail.Steps...)
		if onScreen && !app.isSessionRunningLocked(sessionID) {
			app.StatusMessage = "Ready"
		}
		// 本轮结束后用量快照可能已变化：置为未加载，下次进入使用统计页重扫。
		// 这是全局缓存，与哪个会话跑完无关。
		app.SettingsDraft.UsageStats.invalidate()

		// transcript 是本轮结束后的**落盘历史**，也是 SourceIndex 唯一的下标空间。
		//
		// newHistory（Outcome.History）是**本轮请求历史**：开头有系统提示词，
		// 压缩后还多一条摘要，以及只给模型看的 synthetic 公告。两者长度不同，
		// 把请求历史的下标写进 SourceIndex，编辑/重试/删除/分支就会定位失败。
		transcript := done.HistoryAfter
		if len(transcript) == 0 {
			transcript = newHistory
		}

		// turnStart 只用于从请求历史里提取本轮正文（最后一条 user 之后）。
		// 它是「请求历史下标」，绝不能写进 SourceIndex。
		turnStart := lastUserMessageIndex(newHistory)
		if sub.Synthetic {
			// 合成轮次的起点是那条 synthetic user 通知，而不是上一个真实提问；
			// 用内容匹配，避免把本轮助手回复算进上一轮的文件变更与正文提取。
			turnStart = lastSyntheticUserMessageIndex(newHistory, sub.Content)
		}
		// 本轮用户消息在 transcript 里的位置。
		//
		// 首选内核给的 TurnStartMessageID：ID 在追加提问那一刻定下，落盘前后不变，
		// 是唯一不随「请求历史 / 落盘历史」两套视图漂移的锚点。
		// 未提供时（旧内核/测试桩）退回 HistoryBefore 的最后一条真实提问——
		// 它是「本轮开始前的 transcript」，下标天然落在 transcript 空间。
		//
		// 历史教训：旧实现直接写请求历史的下标，刚跑完那一轮恒偏大 1
		//（有压缩摘要时更多），于是点编辑保存会撞上「这条消息没有可编辑的
		// 会话历史」而静默失败；切一次会话 hydrate 按 transcript 重算又
		// 「自己好了」——即用户报的「偶尔改完发不出去，切会话回来就正常」。
		userIndex := -1
		if id := done.TurnStartMessageID; id != "" {
			for i := range transcript {
				if transcript[i].ID == id {
					userIndex = i
					break
				}
			}
		}
		if userIndex < 0 {
			userIndex = lastRealUserMessageIndex(done.HistoryBefore)
		}
		if userIndex < 0 {
			userIndex = lastRealUserMessageIndex(transcript)
		}
		if userMsg != nil && userIndex >= 0 && userIndex < len(transcript) {
			userMsg.SourceIndex = userIndex
			userMsg.SourceID = transcript[userIndex].ID
			if userMsg.CreatedAt.IsZero() && !transcript[userIndex].CreatedAt.IsZero() {
				userMsg.CreatedAt = transcript[userIndex].CreatedAt
			}
		}
		// 助手消息取 transcript 里最后一条 assistant 的下标，而不是末条：
		// 中断轮会在末尾追加一条 InterruptNotice（user 角色），直接取末条会让
		// 分支/轨迹从这个「中断陈述」开始，多带一条不属于本轮回复的消息。
		for i := len(transcript) - 1; i >= 0; i-- {
			if transcript[i].Role == types.RoleAssistant {
				assistMsg.SourceIndex = i
				assistMsg.SourceID = transcript[i].ID
				break
			}
		}
		var assistCreatedAt time.Time
		for i := len(newHistory) - 1; i > turnStart; i-- {
			if newHistory[i].Role == types.RoleAssistant && !newHistory[i].CreatedAt.IsZero() {
				assistCreatedAt = newHistory[i].CreatedAt
				break
			}
		}
		if assistCreatedAt.IsZero() && !done.Outcome.Detail.CompletedAt.IsZero() {
			assistCreatedAt = done.Outcome.Detail.CompletedAt
		}
		if assistCreatedAt.IsZero() {
			assistCreatedAt = time.Now()
		}
		assistMsg.CreatedAt = assistCreatedAt
		// 模型直出图片只随 assistant 历史消息落盘，实时轮在这里补进消息。
		// 放在失败分支之前：中断/报错前已经生成的图片也要显示。
		syncGeneratedImagesFromHistory(assistMsg, newHistory, turnStart)

		if done.Err != nil {
			// 失败以错误卡片区分标题/详情/是否可重试（分类来自内核 ClassifyTurnError）。
			info := classifyTurnError(done.Err)
			assistMsg.Failed = true
			// 用户主动停止与执行失败要分开：折叠区标题分别是「已停止」/「本轮失败」。
			// 判定复用内核的 IsInterruptError，避免这里再抄一份文本匹配。
			assistMsg.Stopped = agentsession.IsInterruptError(done.Err)
			assistMsg.ErrorTitle = info.Title
			assistMsg.ErrorSummary = info.Summary
			assistMsg.ErrorDetail = info.Detail
			assistMsg.ErrorHTTPStatus = info.HTTPStatus
			assistMsg.ErrorRetryable = info.Retryable
			// 限流通常只是暂时状态，默认收起详情避免反复撑高消息区；
			// 其余 4xx/5xx（尤其参数 400）默认展开，用户需要立刻看到供应商原因。
			assistMsg.ErrorOpen = info.HTTPStatus != 429
			// 无论用户中断还是执行异常中断，把已收到的输出留在界面上，避免白屏丢失已生成的文字
			finalText := lastAssistantTurnText(newHistory, turnStart)
			if len(assistMsg.Parts) > 0 {
				if idx := lastTextPartIndex(assistMsg); idx >= 0 {
					if finalText != "" {
						assistMsg.Parts[idx].Text = finalText
					}
				} else if finalText != "" {
					assistMsg.Parts = append(assistMsg.Parts, MessagePart{Kind: PartText, Text: finalText})
				}
				rebuildDerived(assistMsg)
			} else {
				syncTurnPartsFromHistory(assistMsg, newHistory, turnStart)
				if len(assistMsg.Parts) == 0 {
					if text := assistantTurnText(newHistory, turnStart); text != "" {
						assistMsg.Text = text
					}
				}
			}
		}

		// 执行期间用户可能切走又切回本会话，切回时从磁盘 LoadSession 出来的是未包含
		// 本轮助手回复的旧快照。这里必须把最新完整历史同步给当前显示的会话，
		// 防止用户下一次输入时把残缺历史写盘覆盖掉本轮输出。
		// 同步会话视图用 HistoryAfter（含中断标记）——store 的 LoadSession 返回缓存
		// 活指针，覆盖成缺标记的历史会让中断标记从会话里「消失」（K2.5 实测缺陷）。
		syncHistory := done.HistoryAfter
		if len(syncHistory) == 0 {
			syncHistory = newHistory
		}
		if app.CurrentSession != nil && app.CurrentSession.ID == sessionID {
			if len(syncHistory) > 0 {
				app.CurrentSession.Messages = syncHistory
			}
			if detail := done.Outcome.Detail; detail.TurnID != "" {
				exists := false
				for _, existing := range app.CurrentSession.TurnUsages {
					if existing.TurnID == detail.TurnID {
						exists = true
						break
					}
				}
				if !exists {
					app.CurrentSession.TurnUsages = append(app.CurrentSession.TurnUsages, detail)
				}
			}
		}

		// 用量快照（错误轮也要记：中断的半轮同样消耗 token）。
		//
		// 这些字段是「眼前这一轮」的投影：后台会话（伙伴派活到别的任务、自动化）
		// 写完会覆盖用户正看着的那一轮，表现就是状态跳成 Ready、水位与指标变成
		// 另一场的数据。所以只在 onScreen 时写。
		if onScreen {
			if tokens := done.Outcome.LastPromptTokens; tokens > 0 {
				app.LastPromptTokens = tokens
			} else {
				// 供应商不返回 usage 时用「模型实际看到的投影」估算兜底；
				// 不能用完整 transcript，否则压缩后的会话又会被算回超窗。
				contextHistory := newHistory
				if len(app.CurrentSession.ActiveContext) > 0 {
					contextHistory = app.CurrentSession.ActiveContext
				}
				app.LastPromptTokens = estimateContextTokens(contextHistory)
			}
			app.LastMetrics = &metrics
			// 单步缓存口径只在轮次运行中生效：收尾后命中率回到整轮平均
			// （LastMetrics / LastTotalInputTokens+LastCachedTokens）。
			app.clearStepUsageLocked()
			app.LastTotalInputTokens = done.Outcome.Detail.InputTokens
			app.LastCachedTokens = done.Outcome.Detail.CachedTokens
			app.LastBreakdown = done.Outcome.Breakdown
			if app.LastBreakdown.Sum() == 0 {
				contextHistory := newHistory
				if len(app.CurrentSession.ActiveContext) > 0 {
					contextHistory = app.CurrentSession.ActiveContext
				}
				app.LastBreakdown = estimatedBreakdown(contextHistory)
			}
		}

		// 文件摘要按本轮真实工具调用重建；错误轮也要保留失败前已经完成的改文件操作，
		// 否则用户看不到「这一轮到底动了什么」。只取最后一条 user 之后的消息。
		assistMsg.FileChanges = buildTurnFileChanges(app, newHistory, turnStart)
		assistMsg.UndoState = app.computeTurnUndoStateFor(sessionID, assistMsg.FileChanges)

		// 待重放：用户在收尾落定前点过重试（见 retryLastTurn）。这里在成功/失败
		// 两条收尾路径分叉之前统一处理——取消轮走 done.Err != nil 分支，若放到其后
		// 就会被 return 跳过。此刻本轮已收尾、seat 已回 idle，可安全重放一次。
		// retryLastTurn 需要再取 app.mu，不能在持锁闭包里直接调用（同步 dispatcher
		// 下会自锁）：手动放锁 → 投递到下一轮 UI 帧 → 重新加锁，保持 defer Unlock 平衡。

		// 运行中编辑（见 commitMessageEdit）：用户在本轮跑着时点了保存并重新生成。
		// 此刻本轮已收尾、历史已同步（app.CurrentSession.Messages 更新、气泡 SourceID
		// 回填），可安全截断重发。放在 retry 之前：编辑是更强的意图（替换本轮提问）。
		// 重放走 applyMessageEdit 内部重新加锁，所以这里同样手动放锁 + 投递下一帧。
		if app.pendingEdit != nil {
			if ed := app.pendingEdit[sessionID]; ed != nil {
				delete(app.pendingEdit, sessionID)
				// 同会话可能同时残留一条 retry 意图（极少数手速下的双点），编辑优先，
				// 清掉 retry 避免重放两次。
				if app.pendingRetry != nil {
					delete(app.pendingRetry, sessionID)
				}
				if app.CurrentSession != nil && app.CurrentSession.ID == sessionID {
					app.mu.Unlock()
					app.dispatchUI(func() { app.applyMessageEdit(ed.msg, ed.text) })
					app.mu.Lock()
				}
			}
		}

		if app.pendingRetry != nil && app.pendingRetry[sessionID] {
			delete(app.pendingRetry, sessionID)
			if app.CurrentSession != nil && app.CurrentSession.ID == sessionID {
				app.mu.Unlock()
				app.dispatchUI(func() { app.retryLastTurn() })
				app.mu.Lock()
			}
		}

		if done.Err != nil {
			return
		}

		// —— 成功定稿：最终助手回复与工具卡合并 ——
		// 只取本轮（最后一条 user 之后）的 assistant 文本与工具调用。
		// 遍历整个 newHistory 会把前几轮的工具卡和产物重复挂到当前回复。
		finalText := lastAssistantTurnText(newHistory, turnStart)
		if len(assistMsg.Parts) > 0 {
			// 同步至 Parts（有序真相源）：仅校准最后一个 text part（最终答复），
			// 绝不能使用 assistantTurnText 拼接全轮旁白，否则中间步骤旁白会重复跑出折叠区。
			if idx := lastTextPartIndex(assistMsg); idx >= 0 {
				if finalText != "" {
					assistMsg.Parts[idx].Text = finalText
				}
			} else if finalText != "" {
				assistMsg.Parts = append(assistMsg.Parts, MessagePart{Kind: PartText, Text: finalText})
			}
			rebuildDerived(assistMsg)
		} else {
			syncTurnPartsFromHistory(assistMsg, newHistory, turnStart)
			if len(assistMsg.Parts) == 0 {
				if text := assistantTurnText(newHistory, turnStart); text != "" {
					assistMsg.Text = text
				}
			}
		}

		for i, m := range newHistory {
			if i <= turnStart || m.Role != types.RoleAssistant || len(m.ToolCalls) == 0 {
				continue
			}
			for _, tc := range m.ToolCalls {
				tItem := &ToolDisplayItem{
					ToolCallID: tc.ID,
					ToolName:   tc.Name,
					Input:      string(tc.Input),
					State:      types.ToolStateCompleted,
				}
				// 查找对应的结果（只看本轮，避免命中历史同名调用）
				for _, tr := range newHistory[turnStart+1:] {
					if tr.Role == types.RoleTool && tr.ToolCallID == tc.ID {
						tItem.Output = tr.Content.Text
						break
					}
				}
				// 实时工具事件（tool_events.go）可能已经建过同一张卡，
				// 这里按 ToolCallID 就地合并，避免整轮结束后重复出卡。
				if existing := findToolItem(assistMsg, tc.ID); existing != nil {
					existing.ToolName = tItem.ToolName
					existing.Input = tItem.Input
					existing.Output = tItem.Output
					// 历史回填拿不到失败标记，不能把实时事件已标记的 Failed 覆盖成 Success。
					if existing.State != types.ToolStateError {
						existing.State = tItem.State
					}
				} else {
					assistMsg.Tools = append(assistMsg.Tools, tItem)
					// 补建的卡按与服务端调用相同的规则插位，而不是一律追加到末尾：
					// 无脑 append 会让漏收事件的服务端调用落到回答之后，而切走会话
					// 再回来（hydrateMessages）又是正确顺序——用户看到的就是
					// 「轮次结束时卡片在下面，切个会话就正常了」。
					insertToolPartByKind(assistMsg, MessagePart{Kind: PartTool, Tool: tItem}, tc)
				}
			}
		}
		rebuildDerived(assistMsg)
		// 从完整会话历史提炼并去重产物，确保新建与修改的文件在「文件与变更」和侧栏审查中实时展示。
		//
		// 只在 onScreen 时重建：Artifacts 是当前显示会话的投影。后台会话（排队续发、
		// 伙伴派活、自动化）收尾时若用它的历史重建，用户眼前的文件面板会被换成
		// 另一个会话的产物。切回该会话时 activateSessionLocked 会按它自己的历史重建，
		// 不依赖这里。
		if onScreen {
			app.rebuildArtifactsLocked(newHistory)
		}
	})
}

// planControllerFor 解析会话的计划控制器（service.RespondQuestions/RespondPlanApproval 用）。
// 优先按会话取 plan.Registry 的控制器；无会话归属时回退全局 PlanCtrl。
func (app *ChatApp) planControllerFor(sessionID string) *plan.Controller {
	if sessionID != "" && app.PlanReg != nil {
		if ctrl := app.PlanReg.Get(sessionID); ctrl != nil {
			return ctrl
		}
	}
	return app.PlanCtrl
}

// prepareRunner 执行前的会话级模型/权限档位热同步
// （原 submitContent 协程里的「确保本轮执行的 Runner 模型与档位一致」）。
func (app *ChatApp) prepareRunner(sess *session.Session, runner agentsession.TurnRunner) {
	if sess == nil || runner == nil {
		return
	}
	if sess.ProviderID != "" && sess.ModelID != "" && app.ModelClientFactory != nil {
		curProv, curMod := runner.ModelIdentity()
		cfg, err := config.LoadConfig()
		// runnerRebasedToGlobal 只在「外部工具刚把全局模型切到会话 Runner 上」时为真。
		// 不能用「Runner 指纹等于全局指纹」判断：新建会话的 Runner 天生就是全局
		// 模型建出来的，那样会把会话自己记录的模型静默丢掉（UI 显示 A、请求发 B）。
		if err == nil && cfg != nil && !runnerRebasedToGlobal(runner) {
			// 先解析一次，判断该会话记录的模型是否仍然有效。
			// 模型已被删除/停用时不能把旧 Runner 晾着：它可能带着已失效的 Key
			// 或旧参数继续发请求。此时回落到全局默认（Run 的配置），并同步会话记录。
			cfg.Selection = config.Selection{
				ProviderID:     sess.ProviderID,
				ModelID:        sess.ModelID,
				ReasoningLevel: sess.ReasoningLevel,
			}
			resolved, ok := cfg.ResolveSelection()
			if !ok {
				// 会话记录的模型已被删除/停用：回落到盘上的全局默认，
				// 不能退回界面投影字段（切换到该会话时它可能还停在别的会话）。
				defaultCfg, loadErr := config.LoadConfig()
				if loadErr != nil || defaultCfg == nil {
					return
				}
				cfg.Selection = config.Selection{
					ProviderID:     defaultCfg.Selection.ProviderID,
					ModelID:        defaultCfg.Selection.ModelID,
					ReasoningLevel: defaultCfg.Selection.ReasoningLevel,
				}
				resolved, ok = cfg.ResolveSelection()
				if ok {
					sess.ProviderID = resolved.ProviderID
					sess.ModelID = resolved.ModelName
					sess.ReasoningLevel = resolved.ReasoningLevel
					if app.SessionStore != nil && sess.ID != "" {
						_ = app.SessionStore.SaveSession(sess)
					}
				}
			}
			if ok {
				// 用解析后的配置喂客户端：思考档位会被收敛到模型声明列表内，
				// 同时避免旧会话记录里的失效档位被原样发送。
				cfg.Model = resolved
				want := config.ModelFingerprint(cfg.Model)
				reasoningLevel := resolved.ReasoningLevel
				if curProv != sess.ProviderID || curMod != sess.ModelID || modelFingerprintOf(runner) != want {
					client := app.ModelClientFactory(cfg.Model)
					runner.SetModel(client)
					SetModelFingerprint(runner, cfg.Model)
					runner.SetModelInfo(sess.ProviderID, sess.ModelID)
				}
				// 走到这里说明本轮用的是会话自己的模型（或已确认一致的全局型），
				// 不再是「外部热切换」状态；必须清掉标记，否则下一次外部改写后
				// 的首次执行会被一直跳过。
				SetModelFollowsGlobal(runner, false)
				SetModelReasoningLevel(runner, reasoningLevel)
				// 预算必须跟着这一轮真正要用的模型走：只换客户端不换预算时，
				// 界面上是 1M 窗口的模型，压缩阈值却还停在全局回落的 64000，
				// 聊几轮就凭空触发「上下文已自动压缩」。
				agentsession.SetBudgetForModel(runner, cfg, cfg.Model)
			}
		}
	}
	if sess.PermissionMode != "" && app.OnSessionPermissionModeChanged != nil {
		app.OnSessionPermissionModeChanged(sess.ID, sess.PermissionMode)
	}
}

// runnerRebasedToGlobal 报告 runner 的当前客户端是外部工具热切换全局模型的结果。
//
// 场景：Magpie 等外部工具热切换全局模型后，Runtime.ApplyConfig 会把
// 「跟随全局」的会话 runner 换成了新客户端；此时 prepareRunner 若再按
// 会话里记录的旧模型重建，就会把刚生效的切换切回去。
//
// 判定不能只看「指纹是否等于全局」：Runtime 新建会话 runner 时本来就用全局
// 模型与全局指纹（NewSessionRunner），按指纹判断会把**每个新会话第一次执行**
// 都误判成外部热切换，从而丢掉会话自己记录的模型——表现就是界面显示模型 A、
// 请求却发给全局模型 B。因此只认 Runtime 在真正切换时打的显式标记。
func runnerRebasedToGlobal(runner agentsession.TurnRunner) bool {
	if r, ok := runner.(interface{ ModelFollowsGlobal() bool }); ok {
		return r.ModelFollowsGlobal()
	}
	return false
}

// SetModelFollowsGlobal 标记 Runner 的当前客户端是否由外部全局切换写入（可选能力）。
func SetModelFollowsGlobal(runner agentsession.TurnRunner, follows bool) {
	if r, ok := runner.(interface{ SetModelFollowsGlobal(bool) }); ok {
		r.SetModelFollowsGlobal(follows)
	}
}

// modelFingerprintOf 读取 Runner 的模型配置指纹；未实现该可选能力的桩返回空串，
// 此时按「需要重建」处理，保证热更新不会漏掉。
func modelFingerprintOf(runner agentsession.TurnRunner) string {
	if r, ok := runner.(interface{ ModelFingerprint() string }); ok {
		return r.ModelFingerprint()
	}
	return ""
}

// SetModelFingerprint 记录 Runner 当前客户端对应的完整模型配置指纹（可选能力）。
func SetModelFingerprint(runner agentsession.TurnRunner, cfg config.ModelConfig) {
	if r, ok := runner.(interface{ SetModelFingerprint(string) }); ok {
		r.SetModelFingerprint(config.ModelFingerprint(cfg))
	}
}

// SetModelReasoningLevel 记录当前客户端使用的思考档位，供热切换判定与诊断。
func SetModelReasoningLevel(runner agentsession.TurnRunner, level string) {
	if r, ok := runner.(interface{ SetModelReasoningLevel(string) }); ok {
		r.SetModelReasoningLevel(level)
	}
}

// removeQueuedDisplayLocked 按 ClientRef 移除排队展示行。调用方需持有 app.mu。
func (app *ChatApp) removeQueuedDisplayLocked(clientRef string) {
	if clientRef == "" || app.QueuedPrompts == nil {
		return
	}
	for key, list := range app.QueuedPrompts {
		out := list[:0]
		for _, item := range list {
			if item.ClientRef != clientRef {
				out = append(out, item)
			}
		}
		if len(out) == 0 {
			delete(app.QueuedPrompts, key)
		} else {
			app.QueuedPrompts[key] = out
		}
	}
}
