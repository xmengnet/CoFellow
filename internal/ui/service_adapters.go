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

	agentservice "zcode-go/internal/agent/service"
	agentsession "zcode-go/internal/agent/session"
	"zcode-go/internal/config"
	"zcode-go/internal/core/plan"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
)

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
	app.mu.Lock()
	pt := app.pendingByRef[sub.ClientRef]
	if pt == nil {
		pt = &pendingTurnUI{}
		app.pendingByRef[sub.ClientRef] = pt
	}
	// 排队展示行在起跑时移除；立即起跑的提交没有展示行。
	app.removeQueuedDisplayLocked(sub.ClientRef)

	app.nextMsgID++
	userMsg := &ChatMessageItem{
		ID:          app.nextMsgID,
		Role:        types.RoleUser,
		Text:        sub.DisplayText,
		Attachments: pt.attachments,
		Done:        true,
		SourceIndex: -1,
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
		TurnStartedAt: time.Now(),
	}
	app.Messages = append(app.Messages, userMsg, assistMsg)
	app.ListState.FollowEnd = true
	app.ListState.ScrollToEnd()
	app.ShowBackToBottom = false
	app.setActiveAssistLocked(sessionID, assistMsg)
	app.StatusMessage = "Thinking..."
	pt.userMsg = userMsg
	pt.assistMsg = assistMsg
	pt.uiTurnMessages = app.Messages
	// 运行态归属：seat 是唯一事实，这里只同步派生展示（IsStreaming）。
	if app.CurrentSession != nil && app.CurrentSession.ID == sessionID {
		app.RunningSessionID = sessionID
	}
	app.syncStreamingFlagsLocked()
	app.mu.Unlock()
	app.dispatchUI(func() {})
}

// onSubmissionFinished 收尾定稿（原 submitContent 的 defer + 错误尾 + 成功尾）。
func (app *ChatApp) onSubmissionFinished(sessionID string, sub agentservice.Submission, done agentservice.TurnDone) {
	app.mu.Lock()
	pt := app.pendingByRef[sub.ClientRef]
	delete(app.pendingByRef, sub.ClientRef)
	app.mu.Unlock()
	if pt == nil || pt.assistMsg == nil {
		// 展示上下文已丢失（会话被删、重复收尾）：收尾是内核的事，这里无害空操作。
		return
	}
	userMsg, assistMsg := pt.userMsg, pt.assistMsg
	newHistory := done.Outcome.History

	app.Dispatcher(func() {
		app.mu.Lock()
		defer app.mu.Unlock()

		// 展示运行态收尾（seat 状态由 service 的 FinishTurnWith 收）。
		if app.RunningSessionID == sessionID {
			app.RunningSessionID = ""
		}
		app.syncStreamingFlagsLocked()
		app.setActiveAssistLocked(sessionID, nil)
		assistMsg.Done = true
		finishStreamingReasoning(assistMsg)
		if !assistMsg.TurnStartedAt.IsZero() {
			// 冻结本轮工时：折叠标题用固定值，历史消息不会随时间增长。
			assistMsg.TurnDurationMs = time.Since(assistMsg.TurnStartedAt)
		}
		// 内核层统一计算呈现指标（工时、TPS、缓存命中率、工具分布与窗口水位）
		metrics := types.ComputeTurnMetrics(done.Outcome.Detail, app.CurrentContextWindow)
		assistMsg.Metrics = &metrics
		app.StatusMessage = "Ready"
		// 本轮结束后用量快照可能已变化：置为未加载，下次进入使用统计页重扫。
		app.SettingsDraft.UsageStats.Loaded = false

		// SourceIndex 对齐：系统提示词本轮首次插入时，旧 item 的索引整体 +1。
		// ExecuteTurn 在首轮会把 system prompt 插到 history[0]，
		// 不修正会让编辑/分支定位到错误消息。
		hadSystem := len(done.HistoryBefore) > 0 && done.HistoryBefore[0].Role == types.RoleSystem
		hasSystem := len(newHistory) > 0 && newHistory[0].Role == types.RoleSystem
		if !hadSystem && hasSystem {
			for _, item := range pt.uiTurnMessages {
				if item.SourceIndex >= 0 {
					item.SourceIndex++
				}
			}
		}
		turnStart := lastUserMessageIndex(newHistory)
		if userMsg != nil && turnStart >= 0 {
			userMsg.SourceIndex = turnStart
		}
		if len(newHistory) > 0 {
			assistMsg.SourceIndex = len(newHistory) - 1
		}

		if done.Err != nil {
			// 失败以错误卡片区分标题/详情/是否可重试（分类来自内核 ClassifyTurnError）。
			info := classifyTurnError(done.Err)
			assistMsg.Failed = true
			assistMsg.ErrorTitle = info.Title
			assistMsg.ErrorDetail = info.Detail
			assistMsg.ErrorRetryable = info.Retryable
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
		if app.CurrentSession != nil && app.CurrentSession.ID == sessionID && len(syncHistory) > 0 {
			app.CurrentSession.Messages = syncHistory
		}

		// 用量快照（错误轮也要记：中断的半轮同样消耗 token）。
		if tokens := done.Outcome.LastPromptTokens; tokens > 0 {
			app.LastPromptTokens = tokens
		} else {
			// 供应商不返回 usage 时用估算值兜底，避免上下文环永远显示 0。
			app.LastPromptTokens = estimateContextTokens(newHistory)
		}
		app.LastMetrics = &metrics
		app.LastTotalInputTokens = done.Outcome.Detail.InputTokens
		app.LastCachedTokens = done.Outcome.Detail.CachedTokens
		app.LastBreakdown = done.Outcome.Breakdown
		if app.LastBreakdown.Sum() == 0 {
			app.LastBreakdown = estimatedBreakdown(newHistory)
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
					// 同步追加到 Parts，确保基于 Parts 渲染的界面能正确显示该工具卡
					assistMsg.Parts = append(assistMsg.Parts, MessagePart{Kind: PartTool, Tool: tItem})
				}
			}
		}
		rebuildDerived(assistMsg)
		// 从完整会话历史提炼并去重产物，确保新建与修改的文件在「文件与变更」和侧栏审查中实时展示
		app.rebuildArtifactsLocked(newHistory)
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
		if curProv != sess.ProviderID || curMod != sess.ModelID {
			cfg, err := config.LoadConfig()
			if err == nil && cfg != nil {
				cfg.Selection = config.Selection{
					ProviderID:     sess.ProviderID,
					ModelID:        sess.ModelID,
					ReasoningLevel: sess.ReasoningLevel,
				}
				if resolved, ok := cfg.ResolveSelection(); ok {
					cfg.Model = resolved
					client := app.ModelClientFactory(cfg.Model)
					runner.SetModel(client)
					runner.SetModelInfo(sess.ProviderID, sess.ModelID)
				}
			}
		}
	}
	if sess.PermissionMode != "" && app.OnSessionPermissionModeChanged != nil {
		app.OnSessionPermissionModeChanged(sess.ID, sess.PermissionMode)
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
