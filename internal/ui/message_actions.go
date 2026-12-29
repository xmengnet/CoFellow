package ui

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/ui/components"
	"liyp.cc/cofellow/internal/worktree"
	"liyp.cc/cofellow/locales"
)

// 本文件承载「消息内联编辑、按会话草稿、重新生成与分支」的 UI 状态流转。
//
// 关键背景（用户 2026-11-18 报障）：
//   - 持久化的会话是 user → assistant(toolCalls) → tool → assistant(text) 的模型消息序列；
//     旧实现把它逐条平铺成 UI 行，导致一个用户回合出现多份 TurnHeader/操作栏，tool 结果还被当成正文。
//   - ChatApp.Input 是单字段，所有会话共用，切换会话会串草稿。
//
// 因此这里把「轮次」作为 UI 聚合单位，并用 SourceIndex 把 UI 行映射回 CurrentSession.Messages，
// 供编辑截断、重试回退与分支复制使用。

// draftKeyNewTask 是尚未落盘的新任务草稿态使用的草稿键。
const draftKeyNewTask = "__new_task__"

// hydrateMessagesLocked 把持久化的 ModelMessage 序列还原成按轮次聚合的 UI 消息。
// 调用方需持有 app.mu。
func (app *ChatApp) hydrateMessagesLocked(history []types.ModelMessage) {
	app.nextMsgID = 0
	items := hydrateMessages(history, hydrateOptions{
		nextMsgID: func() int {
			app.nextMsgID++
			return app.nextMsgID
		},
		turnFileChanges: func(turnStart int) []*TurnFileChange {
			return buildTurnFileChanges(app, history, turnStart)
		},
	})
	app.Messages = items
	// 撤销态按快照索引重算：持久化会话里没有这个字段，每次加载都应反映
	// 「现在还能不能撤销」，而不是历史某一刻的结论。
	app.refreshUndoStates(items)
}

// hydrateOptions 是 hydrateMessages 的宿主钩子。
//
// 为什么要外置这两件事：
//   - nextMsgID 属于宿主状态（主会话用一个自增计数，子智能体详情页需要
//     独立的 ID 空间，避免两处消息 ID 相撞）；
//   - turnFileChanges 需要 ChatApp 才能统计本轮改动的文件，而子智能体详情页
//     不需要这一栏（子会话没有对应的 FileChanges 语义）。
//
// 除了这两个钩子，其余聚合规则（轮次边界、中断标记、parts 顺序）完全一致——
// 这正是复用主对话渲染的前提。
type hydrateOptions struct {
	nextMsgID       func() int
	turnFileChanges func(turnStart int) []*TurnFileChange
}

// hydrateMessages 是 hydrateMessagesLocked 的纯实现：不依赖 ChatApp 状态。
//
// 同一份规则同时服务「主对话」「辅助侧栏对话」「子智能体详情」三处，
// 否则同一个历史会在三个视图里呈现出不同的轮次切分。
func hydrateMessages(history []types.ModelMessage, opts hydrateOptions) []*ChatMessageItem {
	nextID := opts.nextMsgID
	if nextID == nil {
		var seq int
		nextID = func() int { seq++; return seq }
	}

	messages := make([]*ChatMessageItem, 0, len(history))

	var current *ChatMessageItem
	// turnStart 是当前正在聚合的 assistant 轮的 user 下标；
	// 历史文件摘要按它切本轮，避免把上一轮的改动挂到当前回复。
	turnStart := -1
	currentTurnStart := -1
	// pending 记录本轮尚未拿到结果的工具调用；结束时非空说明这一轮没有完整落盘，
	// 不展示「已完成」操作栏，也避免分支复制到悬空的 tool call。
	pending := make(map[string]struct{})
	// turnStartedAt / turnEndedAt 是本轮可见内容的时间两端。messages 表不落盘
	// DurationMs，没有时按两端推导：否则每轮回读都退化成「已工作 不到 1 秒」。
	// 起点优先用用户消息（子会话的 steer 时间就是这一段的开始），缺失时
	// 退到第一条 assistant。
	var turnStartedAt, turnEndedAt time.Time

	flush := func() {
		if current == nil {
			return
		}
		// Text/Reasoning/Tools 由 parts 派生，是唯一同步点（message_parts.go）。
		rebuildDerived(current)
		if opts.turnFileChanges != nil {
			current.FileChanges = opts.turnFileChanges(currentTurnStart)
		}
		if current.TurnDurationMs == 0 && !turnStartedAt.IsZero() && turnEndedAt.After(turnStartedAt) {
			current.TurnDurationMs = turnEndedAt.Sub(turnStartedAt)
		}
		current.Done = len(pending) == 0
		messages = append(messages, current)
		current = nil
		currentTurnStart = -1
		pending = make(map[string]struct{})
		turnStartedAt, turnEndedAt = time.Time{}, time.Time{}
	}

	for i, m := range history {
		switch m.Role {
		case types.RoleSystem:
			// system prompt 只给模型看，不能当成助手正文渲染。
			flush()
		case types.RoleUser:
			if m.WakeTurn {
				// 后台任务/子代理完成后的空闲唤醒轮：作为独立的一等轮次，
				// 它是独立的一等轮次，有独立 turnHeader、独立 startedAt 与
				// 自己的「已工作 Y」折叠段——绝不并进上一轮，也不沿用上一轮工时起点。
				flush()
				turnStart = i
				turnStartedAt = m.CreatedAt
				messages = append(messages, &ChatMessageItem{
					ID:        nextID(),
					Role:      types.RoleSystem,
					Notice:    locales.ServiceAdaptersSubagentDone(),
					Done:      true,
					CreatedAt: m.CreatedAt,
				})
				continue
			}
			if m.Synthetic {
				// 工具截图回灌、动态上下文公告与轮内通知只给模型看，不渲染成用户气泡，
				// 也绝不切开当前轮次。
				continue
			}
			flush()
			plainText := strings.TrimSpace(m.Content.PlainText())
			if plainText == agentsession.InterruptNotice {
				// 中断标记是持久化给底层大模型的上下文提示，不应作为独立用户气泡渲染给用户。
				// 若上一条是助手消息，将其标记为已停止。Failed 与 Stopped 必须成对置位：
				// resolveAssistantFold 用 Stopped 区分「用户按了停止」和「执行真的失败」，
				// 只置 Failed 会让重开会话后的中断轮显示成「本轮失败」。
				if len(messages) > 0 {
					last := messages[len(messages)-1]
					if last.Role == types.RoleAssistant {
						last.Failed = true
						last.Stopped = true
					}
				}
				continue
			}
			// DisplayText 是 /技能、插件命令提交时记下的命令原文；为空说明是普通
			// 提问，直接用 Content 的正文。切回会话后气泡仍显示 `/name args`，
			// 而不是被展开的整份技能正文。
			text := m.DisplayText
			if strings.TrimSpace(text) == "" {
				text = m.Content.PlainText()
			}
			// 用户消息就是本轮的时间线起点（子会话里等于 prompt / steer 时刻）。
			turnStartedAt, turnEndedAt = m.CreatedAt, time.Time{}
			messages = append(messages, &ChatMessageItem{
				ID:          nextID(),
				Role:        types.RoleUser,
				Text:        text,
				Origin:      m.Origin,
				Attachments: attachmentsFromContent(m.Content),
				Done:        true,
				SourceIndex: i,
				SourceID:    m.ID,
				CreatedAt:   m.CreatedAt,
			})
			turnStart = i
		case types.RoleAssistant:
			if current == nil {
				current = &ChatMessageItem{
					ID:          nextID(),
					Role:        types.RoleAssistant,
					Done:        true,
					SourceIndex: -1,
				}
				currentTurnStart = turnStart
			}
			// 按真实顺序还原 parts：服务端已执行的调用（服务端联网）排在正文
			// 之前，客户端工具调用排在正文之后。
			//
			// 这个不对称来自协议本身：DeepSeek 的流是 call_started/call_completed
			// 先到、delta.content 后到，模型是先检索再作答；而客户端工具调用是
			// 模型输出正文（或空正文）之后才发起的。早期实现统一「先正文再工具」，
			// 切回会话时服务端搜索卡就全堆到了回答后面。
			for _, tc := range m.ToolCalls {
				if tc.ProviderExecuted == nil || !*tc.ProviderExecuted {
					continue
				}
				appendTextlessToolPart(current, tc)
			}
			if text := strings.TrimSpace(m.Content.Text); text != "" {
				appendText(current, text)
				// 引用角标挂在刚追加的这段正文上：区间相对这条 assistant
				// 消息的正文，不能跨段使用（多步之间文本各不相同）。
				if len(m.Citations) > 0 {
					attachCitationsToTailText(current, m.Citations)
				}
			}
			for _, tc := range m.ToolCalls {
				if tc.ProviderExecuted != nil && *tc.ProviderExecuted {
					continue
				}
				appendTextlessToolPart(current, tc)
				pending[tc.ID] = struct{}{}
			}
			// assistant 的 Artifacts 是模型直出的图片（不是工具产物）：
			// 挂到该轮消息上，切回会话后仍渲染在正文之后。
			if len(m.Artifacts) > 0 {
				current.GeneratedImages = appendGeneratedImages(current.GeneratedImages, m.Artifacts)
			}
			current.SourceIndex = i
			current.SourceID = m.ID
			if !m.CreatedAt.IsZero() {
				current.CreatedAt = m.CreatedAt
				if turnStartedAt.IsZero() {
					turnStartedAt = m.CreatedAt
				}
				current.TurnStartedAt = turnStartedAt
				turnEndedAt = m.CreatedAt
			}
			if m.DurationMs > 0 {
				current.TurnDurationMs = time.Duration(m.DurationMs) * time.Millisecond
			}
		case types.RoleTool:
			if current == nil {
				continue
			}
			if tool := findToolItem(current, m.ToolCallID); tool != nil {
				tool.Output = m.Content.Text
				tool.State = types.ToolStateCompleted
				if len(m.Artifacts) > 0 {
					tool.Artifacts = append([]types.ToolArtifact(nil), m.Artifacts...)
				}
			} else {
				// 旧数据可能把 tool 结果与调用拆到不同轮；补一张卡，避免输出丢失。
				current.Parts = append(current.Parts, MessagePart{
					Kind: PartTool,
					Tool: &ToolDisplayItem{
						ToolCallID: m.ToolCallID,
						ToolName:   "tool",
						Output:     m.Content.Text,
						Artifacts:  append([]types.ToolArtifact(nil), m.Artifacts...),
						State:      types.ToolStateCompleted,
					},
				})
			}
			if !m.CreatedAt.IsZero() {
				if turnStartedAt.IsZero() {
					turnStartedAt = m.CreatedAt
				}
				turnEndedAt = m.CreatedAt
			}
			delete(pending, m.ToolCallID)
			current.SourceIndex = i
		}
	}
	flush()
	return messages
}

// appendTextlessToolPart 把一条历史 ToolCall 追加成 tool part。
// 历史里拿不到运行态，统一标记为 completed；失败信息在 OnToolEnd 路径才有。
func appendTextlessToolPart(m *ChatMessageItem, tc types.ModelToolCall) {
	m.Parts = append(m.Parts, MessagePart{
		Kind: PartTool,
		Tool: &ToolDisplayItem{
			ToolCallID: tc.ID,
			ToolName:   tc.Name,
			Input:      string(tc.Input),
			State:      types.ToolStateCompleted,
		},
	})
}

// lastUserMessageIndex 返回最后一条真实用户消息的下标；没有时返回 -1。
func lastUserMessageIndex(history []types.ModelMessage) int {
	for i := len(history) - 1; i >= 0; i-- {
		// 动态上下文公告是 synthetic user，不是用户提问；SourceIndex 必须
		// 指向真实提问，否则编辑/重试/分支会定位到公告消息。
		if history[i].Role == types.RoleUser && !history[i].Synthetic {
			return i
		}
	}
	return -1
}

// assistantTurnText 合并 after 之后所有 assistant 文本。
// 与 hydrateMessagesLocked 的聚合规则一致：步骤之间的旁白保留，用空行分隔。
func assistantTurnText(history []types.ModelMessage, after int) string {
	var parts []string
	for i := after + 1; i < len(history); i++ {
		if history[i].Role != types.RoleAssistant {
			continue
		}
		if text := strings.TrimSpace(history[i].Content.Text); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// lastAssistantTurnText 返回 after 之后最后一条 assistant 消息的单段文本（最终答复）。
// 与 assistantTurnText 不同，它不拼接中间步骤的旁白，用于校准最后一个 text part，
// 防止中间过程的旁白被重复写入折叠区外部。
func lastAssistantTurnText(history []types.ModelMessage, after int) string {
	for i := len(history) - 1; i > after; i-- {
		if history[i].Role == types.RoleAssistant {
			return strings.TrimSpace(history[i].Content.Text)
		}
	}
	return ""
}

// isProviderExecutedCall 判断一次调用是否已由 Provider 端执行完。
//
// 判据只有这一个：整条链路（历史重建、轮末定稿、实时事件）都按它决定
// 片段的先后，任何一处用了别的口径，同一个历史就会呈现出两种顺序。
func isProviderExecutedCall(call types.ModelToolCall) bool {
	return call.ProviderExecuted != nil && *call.ProviderExecuted
}

// syncTurnPartsFromHistory 在 assistMsg.Parts 为空（无流式事件）时，从历史还原有序 Parts。
//
// 片段顺序与 hydrateMessages 同源：服务端已执行的调用（服务端联网）在正文
// 之前，客户端工具调用在正文之后。DeepSeek 的流是 call_started →
// delta.content，模型先检索再作答；客户端工具则是正文之后才发起。
func syncTurnPartsFromHistory(assistMsg *ChatMessageItem, history []types.ModelMessage, after int) {
	if assistMsg == nil || len(history) == 0 {
		return
	}
	for i := after + 1; i < len(history); i++ {
		m := history[i]
		switch m.Role {
		case types.RoleAssistant:
			for _, tc := range m.ToolCalls {
				if !isProviderExecutedCall(tc) {
					continue
				}
				appendTextlessToolPart(assistMsg, tc)
			}
			if text := strings.TrimSpace(m.Content.Text); text != "" {
				appendText(assistMsg, text)
			}
			for _, tc := range m.ToolCalls {
				if isProviderExecutedCall(tc) {
					continue
				}
				appendTextlessToolPart(assistMsg, tc)
			}
		case types.RoleTool:
			if tool := findToolItem(assistMsg, m.ToolCallID); tool != nil {
				tool.Output = m.Content.Text
				tool.State = types.ToolStateCompleted
				if len(m.Artifacts) > 0 {
					tool.Artifacts = append([]types.ToolArtifact(nil), m.Artifacts...)
				}
			} else {
				assistMsg.Parts = append(assistMsg.Parts, MessagePart{
					Kind: PartTool,
					Tool: &ToolDisplayItem{
						ToolCallID: m.ToolCallID,
						ToolName:   "tool",
						Output:     m.Content.Text,
						Artifacts:  append([]types.ToolArtifact(nil), m.Artifacts...),
						State:      types.ToolStateCompleted,
					},
				})
			}
		}
	}
	rebuildDerived(assistMsg)
}

// syncGeneratedImagesFromHistory 从本轮历史里收集模型直出的图片。
//
// 与 syncTurnPartsFromHistory 分开：Parts 非空（有流式事件）时后者不会执行，
// 而图片只在轮末随 assistant 消息落盘，必须独立同步，否则实时轮看不到图片。
// 用整轮扫描而不是只看最后一条：多步任务可能中途某一步先出图再继续调工具。
func syncGeneratedImagesFromHistory(assistMsg *ChatMessageItem, history []types.ModelMessage, after int) {
	if assistMsg == nil {
		return
	}
	var images []types.ToolArtifact
	for i := after + 1; i < len(history); i++ {
		m := history[i]
		if m.Role != types.RoleAssistant || len(m.Artifacts) == 0 {
			continue
		}
		images = appendGeneratedImages(images, m.Artifacts)
	}
	// 整份替换而不是追加：收尾可能执行多次，追加会重复出图。
	assistMsg.GeneratedImages = images
}

// appendGeneratedImages 追加模型直出图片并按路径去重。
// 只收图片产物：assistant 侧通道目前只承载生成图片，别的类型不应出现在正文下。
func appendGeneratedImages(dst []types.ToolArtifact, artifacts []types.ToolArtifact) []types.ToolArtifact {
	seen := make(map[string]struct{}, len(dst))
	for _, a := range dst {
		seen[a.Path] = struct{}{}
	}
	for _, a := range artifacts {
		if a.Kind != "image" || strings.TrimSpace(a.Path) == "" {
			continue
		}
		if _, ok := seen[a.Path]; ok {
			continue
		}
		seen[a.Path] = struct{}{}
		dst = append(dst, a)
	}
	return dst
}

// currentDraftKeyLocked 返回 Composer 草稿槽的键；调用方需持有 app.mu。
func (app *ChatApp) currentDraftKeyLocked() string {
	if app.CurrentSession != nil && app.CurrentSession.ID != "" {
		return app.CurrentSession.ID
	}
	return draftKeyNewTask
}

// stashInputLocked 把当前 Composer 内容存进当前会话的草稿槽。
// 调用方需持有 app.mu。
func (app *ChatApp) stashInputLocked() {
	if app.InputDrafts == nil {
		app.InputDrafts = make(map[string]string)
	}
	key := app.currentDraftKeyLocked()
	if strings.TrimSpace(app.Input) == "" {
		delete(app.InputDrafts, key)
		return
	}
	app.InputDrafts[key] = app.Input
}

// restoreInputLocked 从当前会话的草稿槽恢复 Composer 内容。
// 调用方需持有 app.mu。
func (app *ChatApp) restoreInputLocked() {
	if app.InputDrafts == nil {
		app.InputDrafts = make(map[string]string)
	}
	app.Input = app.InputDrafts[app.currentDraftKeyLocked()]
}

// resetTurnMachineLocked 把上一轮可能遗留的 Error/Completing 状态复位到 Idle。
//
// 只要引擎仍有任何会话在跑（isEngineBusyLocked），绝对不得调用 ResetMachine，
// 否则会强行把后台正在执行轮次的状态机篡改为 PhaseIdle，导致其下一步状态转移失败而整轮崩溃。
// 此外，TurnLoop 入口（ExecuteTurnWithContent）自身已具备自愈复位机制。
func (app *ChatApp) resetTurnMachineLocked() {
	if app.isEngineBusyLocked() || app.Runner == nil {
		return
	}
	app.Runner.ResetMachine()
}

// stashConversationScrollLocked 把当前会话的阅读进度记进内存快照。
// 调用方需持有 app.mu，且在 CurrentSession 仍指向被离开的会话时调用。
func (app *ChatApp) stashConversationScrollLocked() {
	if app.CurrentSession == nil || app.CurrentSession.ID == "" {
		return
	}
	if app.conversationScroll == nil {
		app.conversationScroll = make(map[string]conversationScrollPos)
	}
	first, _ := app.ListState.Visible()
	app.conversationScroll[app.CurrentSession.ID] = conversationScrollPos{
		row: first,
		// 只认实际位置，不认 FollowEnd：吸底意图可能来自上一帧的「在底部」，
		// 而用户已经用 ScrollTo 把列表挪到中间（FollowEnd 尚未被帧首复位）。
		atEnd: app.ListState.AtEnd(),
	}
}

// restoreConversationScrollLocked 切回会话时恢复上次的阅读进度。
//
// 没有记录（首次进入）或离开时贴底：保持既有行为跳到底部。
// 离开时在中间：滚回原来的首行，而不是把用户甩到最新消息。
func (app *ChatApp) restoreConversationScrollLocked(sessionID string) {
	pos, ok := app.conversationScroll[sessionID]
	if ok && !pos.atEnd {
		app.ListState.FollowEnd = false
		app.ListState.HoldPlace()
		app.ListState.ScrollTo(pos.row, ui.Start)
		// 切回前的列表在底部，下一帧的吸底判断会基于旧状态把 FollowEnd
		// 重新打开；显式让这一帧的吸底让位给恢复的 ScrollTo。
		app.scrollRestorePending = true
		return
	}
	app.ListState.FollowEnd = false
	app.ListState.ScrollToEnd()
}

// activateSessionLocked 切换活动会话：暂存/恢复草稿、hydrate、重绑工作区并复位状态机。
// stashCurrent=false 用于删除当前会话后切换，被删会话的输入应直接丢弃。
// 调用方需持有 app.mu。
func (app *ChatApp) activateSessionLocked(sess *session.Session, stashCurrent bool) {
	if sess == nil {
		return
	}
	if stashCurrent {
		app.stashInputLocked()
		app.stashAttachmentsLocked()
		app.stashConversationScrollLocked()
	}
	// 右侧面板的展开态/Tab 属于会话级 UI 状态：先暂存当前会话，
	// 再恢复目标会话；首次进入的会话得到收起空面板。
	app.switchSidePaneOwnerLocked(sess.ID)
	// 计划模式是会话级状态：切到别的会话必须先退出，否则横幅会跟着跑。
	app.resetPlanStateLocked()
	// 语音录音/转写是全局设备与全局状态：切走会话时收尾，
	// 否则麦克风会在后台一直开着（用户看不到任何录音指示）。
	app.abortVoiceLocked()
	app.CurrentSession = sess
	app.Draft = false
	app.DraftProjectID = ""
	app.DraftProjectName = ""
	app.DraftWorkspacePath = ""
	app.draftPromptRecorded = false
	app.ActiveTab = 0
	app.ShowBackToBottom = false
	// worktree 创建卡是会话级 UI 状态：切到新任务从「展开」开始看。
	app.WorktreeCardCollapsed = false
	// 导航轨的悬停/活动格属于「刚离开的那个会话」，新会话必须从零开始。
	app.turnNavigator.reset()
	// 子代理卡归属是按消息 ID 记的派生状态：切会话后旧 ID 会撞上新消息，
	// 必须清空。后台子代理实例本身属于 Runtime，不受影响。
	app.SubagentOwners = nil
	app.hydrateMessagesLocked(sess.Messages)
	// 压缩提示不是 transcript 的一部分：先按持久化边界补一条「已压缩」，
	// 再补显示此前错过的实时提示。
	app.renderPersistedCompactionNoticeLocked(sess)
	// 冷加载后从持久化子会话元数据回填子智能体终态/摘要：否则切回报表过
	// 后台子代理的会话，Agent 卡只停在「launched in background → Success」。
	app.refreshSubagentDirectoryLocked()
	// 压缩提示不是 transcript 的一部分：切回会话时补显示此前错过的提示。
	app.drainPendingCompactionNotices(sess.ID)
	// 「正在压缩」行属于上一个会话的 app.Messages；切走后指针失效，
	// 清空避免终态事件更新到不可见的旧对象。
	app.compactingNotices = make(map[string]*ChatMessageItem)
	app.rebuildArtifactsLocked(sess.Messages)
	// 该会话若仍在执行一轮，它的活跃 assistant 消息（正在接收增量）不在
	// sess.Messages 里（历史只在轮次结束时写回）。hydrate 会重建整个列表，
	// 若不把它接回去，用户切走再回来会看到「正在跑的内容没了」，
	// 而后续增量会继续写进一个已经不在列表里的对象——表现为有输出但看不见。
	//
	// 但这份「历史里还没有本轮」的假设被中途检查点打破了：checkpointLoop
	// 每 10 秒把本轮稳定前缀写进同一个 store，hydrate 会读到本轮的一部分。
	// 直接 append 活跃消息就会把同一轮画两遍——前半段来自检查点、后半段是
	// 活跃消息自己，现场表现是同一段旁白与同一批工具卡连着出现两次。
	// 所以先摘掉 hydrate 结果里属于本轮的半成品，再挂回活跃消息。
	live := app.activeAssist[sess.ID]
	if live == nil && app.isSessionRunningLocked(sess.ID) {
		// 自愈：外部提交（伙伴派活 / 自动化 / 远端）在后台起跑后，若活跃占位登记
		// 缺失（UI 状态丢失、跨进程驱动等），打开会话时没有接收增量的对象，
		// 后续所有 text/tool 增量会在 activeAssistFor()==nil 处被静默丢弃，用户
		// 只能等收尾定稿才看到结果。这里补建占位并登记，复用既有去重机制。
		started := time.Now()
		if seat := app.Seats.Get(sess.ID); seat != nil && !seat.StartedAt().IsZero() {
			started = seat.StartedAt()
		}
		// 若 hydrate 末尾已经是本轮检查点的半成品（消息时间不早于本轮起跑），
		// 直接接管它当活跃消息：否则「历史半截 + 新建空占位」会把同一轮画两遍。
		if n := len(app.Messages); n > 0 {
			if last := app.Messages[n-1]; last != nil && last.Role == types.RoleAssistant &&
				!last.CreatedAt.IsZero() && !last.CreatedAt.Before(started) {
				app.Messages = app.Messages[:n-1]
				last.Done = false
				last.TurnDurationMs = 0
				if last.TurnStartedAt.IsZero() {
					last.TurnStartedAt = started
				}
				live = last
			}
		}
		if live == nil {
			live = &ChatMessageItem{
				Role:          types.RoleAssistant,
				Done:          false,
				SourceIndex:   -1,
				TurnStartedAt: started,
			}
		}
		app.setActiveAssistLocked(sess.ID, live)
	}
	if live != nil {
		app.Messages = stripHydratedRunningTail(app.Messages, live)
	}
	// 先完成历史轮次用量/时间回填，再追加仍在流式中的活跃消息，避免旧用量误挂到 live 消息。
	app.Messages = applyTurnUsagesToMessages(app.Messages, sess.TurnUsages, app.CurrentContextWindow, app)
	if live != nil {
		// hydrate 会把 nextMsgID 归零重排：后台起跑时分配的活跃消息 ID 若不重排，
		// 必然与某条历史消息撞上（行身份是 messageRowKey{sessionID, msgID}），
		// 轻则行状态错乱、重则触发 mygo「two elements under one parent have the key」。
		app.nextMsgID++
		live.ID = app.nextMsgID
		app.Messages = append(app.Messages, live)
	}
	// 切换会话时的上下文占用必须与模型实际看到的一致：有压缩边界就读投影
	// （summary + 保留段），不能拿完整 transcript 估算——否则压缩刚做完，
	// 面板仍显示旧历史的巨大占用，用户会以为「没做什么就快满了」。
	app.LastPromptTokens = estimateContextTokens(session.ProjectActiveContext(sess))
	if len(sess.TurnUsages) > 0 {
		lastUsage := sess.TurnUsages[len(sess.TurnUsages)-1]
		metrics := types.ComputeTurnMetrics(lastUsage, app.CurrentContextWindow)
		app.LastMetrics = &metrics
		app.LastTotalInputTokens = lastUsage.InputTokens
		app.LastCachedTokens = lastUsage.CachedTokens
	} else {
		app.LastMetrics = nil
		app.LastTotalInputTokens = 0
		app.LastCachedTokens = 0
	}
	// 切会话显示的是落盘的整轮结算：单步缓存口径作废，命中率回到整轮平均。
	app.clearStepUsageLocked()
	app.LastBreakdown = breakdownForSession(sess)
	app.restoreInputLocked()
	app.restoreAttachmentsLocked()
	app.rebindWorkspaceLocked(sess.WorkspacePath)
	app.resetTurnMachineLocked()
	// 切回某会话时恢复它的活跃 assistant 消息：该会话的轮次可能仍在后台跑，
	// 增量要继续写进它自己的那条消息，而不是新会话的。
	app.syncActiveAssistForCurrentLocked()
	// 审批卡同理：只展示「眼前这个会话」的待审批。切走时上一个会话的卡要收起，
	// 切回来时它若仍在等回答要重新出现——否则那一轮会在后台无声挂住。
	app.refreshPendingPermissionLocked()
	// 切换会话必须重算运行态：新会话可能有自己的轮次在跑（后台执行），
	// 也可能什么都没跑。旧实现留着全局 IsStreaming=true，会让新会话的
	// 编辑/重试/分支全部被误禁用。
	app.syncStreamingFlagsLocked()
	// 恢复该会话专属的模型与执行档位偏好（对齐原版各会话配置独立语义）
	callbacks := app.applySessionExecutionLocked(sess)
	for _, cb := range callbacks {
		if cb != nil {
			cb()
		}
	}
	app.ListState.FollowEnd = false
	app.restoreConversationScrollLocked(sess.ID)
}

type hydratedTurn struct {
	user          *ChatMessageItem
	assist        *ChatMessageItem
	nextUserStart time.Time
}

// stripHydratedRunningTail 从 hydrate 结果里摘掉「与活跃消息重复的那截半成品」。
//
// 中途检查点每 10 秒把本轮稳定前缀写进 store（见 agent/session/checkpoint.go），
// 因此切回运行中的会话时 hydrate 会读到本轮的一部分：本轮的用户消息、已完成的
// 若干步正文与工具卡。活跃消息随后会被挂回列表，两者叠加就是同一轮画两遍。
//
// 判据只看内容覆盖，不看时间与下标：从尾部往前，凡是能被活跃消息覆盖的助手
// 片段都属于本轮。用户气泡要保留（提问与轮中插话都是用户亲手输入的内容），
// 但要越过它继续往前扫——插话把本轮切成多段助手消息，只截断到最近一条用户
// 消息前面会漏掉插话之前那截半成品。撞到「本轮起点气泡之前的往轮内容」或
// 覆盖不了的片段就停，宁可保留一份历史，也不要误删真正的往轮回答。
func stripHydratedRunningTail(items []*ChatMessageItem, live *ChatMessageItem) []*ChatMessageItem {
	if live == nil || len(items) == 0 {
		return items
	}
	// drop 只标助手片段：用户气泡与提示行原样保留。
	drop := make(map[int]struct{})
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it == nil {
			break
		}
		if it.Role == types.RoleUser {
			// 轮中插话（晚于本轮起跑）要保留气泡并继续往前找它之前那截半成品；
			// 本轮起点气泡与往轮用户消息都是扫描的终点。
			if isSteerBubble(it, live) {
				continue
			}
			break
		}
		if it.Role != types.RoleAssistant {
			// 提示行等非历史半成品，保守停止。
			break
		}
		// 活跃消息本身若已在列表里（重复调用、外部已挂回），它不是「半成品」：
		// 用它的正文匹配自身必然命中，删掉就会让正在跑的内容整条消失。
		if it == live || !runningTailCoveredByLive(it, live) {
			break
		}
		drop[i] = struct{}{}
	}
	if len(drop) == 0 {
		return items
	}
	stripped := make([]*ChatMessageItem, 0, len(items)-len(drop))
	for i, it := range items {
		if _, ok := drop[i]; ok {
			continue
		}
		stripped = append(stripped, it)
	}
	return stripped
}

// isSteerBubble 判断一条用户气泡是不是「本轮起跑之后的轮中插话」。
//
// 起点气泡与活跃消息共用 onSubmissionStarted 里的同一个 now，二者只差微秒；
// 插话气泡至少晚一次模型往返。时间缺失时按「不是插话」处理（保守：会在它这里停）。
func isSteerBubble(it, live *ChatMessageItem) bool {
	return !live.TurnStartedAt.IsZero() &&
		!it.CreatedAt.IsZero() &&
		it.CreatedAt.After(live.TurnStartedAt.Add(steerBubbleTolerance))
}

// steerBubbleTolerance 是「起点气泡」与「轮中插话气泡」的判定余量。
// 2 秒足以吃掉调度抖动而不会把插话认成起点。
const steerBubbleTolerance = 2 * time.Second

// runningTailCoveredByLive 判断 hydrate 出来的助手片段是否已被活跃消息覆盖。
//
// 判据基于「检查点只写已完成前缀」这一事实：
//   - 时间：片段不得早于本轮起跑（早于即上一轮，立刻停）；
//   - 每一段正文都能在活跃消息的正文里原样找到；
//   - 每一个工具调用 ID 都出现在活跃消息里。
//
// 三条都成立说明这段内容就是活跃消息的前半截，留着必然重复。
// 任何一条不成立（不是同一轮，或断流恢复已撕掉活跃消息的尾巴）都保守保留——
// 宁可留下一份历史，也不能让用户切回会话时丢掉真正的上一轮回答。
func runningTailCoveredByLive(tail, live *ChatMessageItem) bool {
	if tail == nil || live == nil {
		return false
	}
	// 时间判据优先：上一轮的 CreatedAt 一定早于本轮起跑。
	// 正文判据单独用有误伤风险（模型复述同一句话完全可能），时间不会骗人。
	if !live.TurnStartedAt.IsZero() && !tail.CreatedAt.IsZero() &&
		tail.CreatedAt.Before(live.TurnStartedAt.Add(-steerBubbleTolerance)) {
		return false
	}
	liveToolIDs := make(map[string]struct{}, len(live.Parts))
	for _, p := range live.Parts {
		if p.Kind == PartTool && p.Tool != nil {
			liveToolIDs[p.Tool.ToolCallID] = struct{}{}
		}
	}
	covered := false
	for _, p := range tail.Parts {
		switch p.Kind {
		case PartText:
			if strings.TrimSpace(p.Text) == "" {
				continue
			}
			if !strings.Contains(live.Text, p.Text) {
				return false
			}
			covered = true
		case PartTool:
			if p.Tool == nil {
				continue
			}
			if _, ok := liveToolIDs[p.Tool.ToolCallID]; !ok {
				return false
			}
			covered = true
		}
	}
	return covered
}

// applyTurnUsagesToMessages 将逐轮用量记录匹配回填到已聚合的历史轮次消息上。
// 优先基于真实非同值时间戳按时间窗匹配，可跳过 Edit/Retry 截断遗留的旧记录并让 Steer 末段命中整轮用量；
// 若历史消息或用量缺乏有效时间戳（旧库或夹具），回退为尾部 1 对 1 对齐。
//
// app 可以为 nil（测试/无 UI 场景）：只有「失败轮找不到 assistant 消息」的
// 兜底逻辑需要它来分配消息 ID。
// 返回可能追加了失败占位消息的新列表。
func applyTurnUsagesToMessages(msgs []*ChatMessageItem, usages []types.TurnUsageRecord, contextWindow int, app *ChatApp) []*ChatMessageItem {
	if len(usages) == 0 {
		return msgs
	}
	if len(msgs) == 0 {
		// 一轮都没跑成功（例如首个模型请求就失败）：仍然要显示失败卡片，
		// 否则重开会话只剩一个空会话，用户以为消息丢了。
		return appendFailedTurnsForOrphanUsages(msgs, usages, app)
	}

	var turns []hydratedTurn
	var lastUser *ChatMessageItem
	for _, m := range msgs {
		if m == nil {
			continue
		}
		switch m.Role {
		case types.RoleSystem:
			// 合成唤醒轮的状态提示行是新一轮的分隔边界：它之前属于上一轮，
			// 之后的 assistant 没有真实用户气泡，不能把上一轮的用户提问
			// 继承为这一轮的 user（否则工时起点和 usage 时间窗口都会错）。
			if len(turns) > 0 && turns[len(turns)-1].nextUserStart.IsZero() && !m.CreatedAt.IsZero() {
				turns[len(turns)-1].nextUserStart = m.CreatedAt
			}
			lastUser = nil
		case types.RoleUser:
			if len(turns) > 0 && turns[len(turns)-1].nextUserStart.IsZero() && !m.CreatedAt.IsZero() {
				turns[len(turns)-1].nextUserStart = m.CreatedAt
			}
			lastUser = m
		case types.RoleAssistant:
			turns = append(turns, hydratedTurn{
				user:   lastUser,
				assist: m,
			})
			lastUser = nil
		}
	}
	if len(turns) == 0 {
		return appendFailedTurnsForOrphanUsages(msgs, usages, app)
	}

	var firstTime time.Time
	hasNonZero := false
	allEqual := true
	for _, t := range turns {
		for _, item := range []*ChatMessageItem{t.user, t.assist} {
			if item == nil || item.CreatedAt.IsZero() {
				continue
			}
			if !hasNonZero {
				firstTime = item.CreatedAt
				hasNonZero = true
			} else if !item.CreatedAt.Equal(firstTime) {
				allEqual = false
			}
		}
	}
	reliableMsgTimes := hasNonZero && (len(turns) <= 1 || !allEqual)

	hasUsageTimes := false
	for _, u := range usages {
		if !u.CompletedAt.IsZero() || !u.StartedAt.IsZero() {
			hasUsageTimes = true
			break
		}
	}

	bind := func(t hydratedTurn, u types.TurnUsageRecord) {
		if t.assist == nil {
			return
		}
		if t.assist.Metrics == nil {
			m := types.ComputeTurnMetrics(u, contextWindow)
			t.assist.Metrics = &m
		}
		// 调用轨迹按步展示；整轮汇总之外把逐步明细挂到消息上，切换会话后仍可回看。
		t.assist.UsageSteps = append([]types.StepUsage(nil), u.Steps...)
		if u.DurationMs > 0 {
			t.assist.TurnDurationMs = time.Duration(u.DurationMs) * time.Millisecond
		}
		if t.assist.CreatedAt.IsZero() && !u.CompletedAt.IsZero() {
			t.assist.CreatedAt = u.CompletedAt
		}
		if t.user != nil && t.user.CreatedAt.IsZero() && !u.StartedAt.IsZero() {
			t.user.CreatedAt = u.StartedAt
		}
		// 还原退出原因：重开会话时历史里只有消息，错误卡的信息全靠这条记录。
		// 不还原的话，失败轮会退化成普通的「已工作 N 秒」，用户看不出为什么停。
		applyTurnExitReason(t.assist, u)
	}

	if !(reliableMsgTimes && hasUsageTimes) {
		matched := min(len(turns), len(usages))
		turnOffset := len(turns) - matched
		usageOffset := len(usages) - matched
		for i := 0; i < matched; i++ {
			bind(turns[turnOffset+i], usages[usageOffset+i])
		}
		return appendFailedTurnsForOrphanUsages(msgs, usages[usageOffset:], app)
	}

	const skewTolerance = 2 * time.Second
	usageIdx := 0
	// bound 记录哪些用量已被绑定到具体轮次。时间匹配会因为「停止轮没有 assistant
	// 消息」把它的用量跳过：这一轮的用户气泡后面没有 assistant，turns 里根本没
	// 它，cancelled 记录的时间又落在相邻两轮之间，匹配循环的 continue 会把它甩掉，
	// 最后既没绑上、也不在 usages[usageIdx:] 的尾部——「已停止」直接蒸发。
	// 因此这里单独记账，循环结束后把未绑定的失败/取消用量按时间插回原位。
	bound := make([]bool, len(usages))
	for ti, t := range turns {
		var start time.Time
		if t.user != nil && !t.user.CreatedAt.IsZero() {
			start = t.user.CreatedAt
		} else if t.assist != nil && !t.assist.TurnStartedAt.IsZero() {
			start = t.assist.TurnStartedAt
		} else if t.assist != nil && !t.assist.CreatedAt.IsZero() {
			start = t.assist.CreatedAt
		}
		end := t.assist.CreatedAt

		bestIdx := -1
		var bestDiff time.Duration
		for j := usageIdx; j < len(usages); j++ {
			uTime := usages[j].CompletedAt
			if uTime.IsZero() {
				uTime = usages[j].StartedAt
			}
			if uTime.IsZero() {
				continue
			}
			if !start.IsZero() && uTime.Before(start.Add(-skewTolerance)) {
				continue
			}
			if !t.nextUserStart.IsZero() && uTime.After(t.nextUserStart.Add(skewTolerance)) {
				break
			}
			if !t.nextUserStart.IsZero() && uTime.After(t.nextUserStart) &&
				ti+1 < len(turns) && turns[ti+1].assist != nil &&
				!turns[ti+1].assist.CreatedAt.IsZero() && !end.IsZero() {
				curDiff := absDuration(uTime.Sub(end))
				nextDiff := absDuration(uTime.Sub(turns[ti+1].assist.CreatedAt))
				if nextDiff < curDiff {
					break
				}
			}
			if end.IsZero() {
				bestIdx = j
				break
			}
			diff := absDuration(uTime.Sub(end))
			if bestIdx < 0 || diff <= bestDiff {
				bestIdx = j
				bestDiff = diff
			}
		}
		if bestIdx >= 0 {
			bind(t, usages[bestIdx])
			bound[bestIdx] = true
			usageIdx = bestIdx + 1
		}
	}
	// 收尾：把没绑上的失败/取消用量插回原位，而不是 append 到列表末尾。
	// 停止轮没有 assistant 消息（模型还没产出就被打断），它的 cancelled 记录
	// 在 turns 里没有对应轮次，时间匹配也跳过它。旧实现要么丢弃它（「已停止」
	// 消失），要么经 appendFailedTurnsForOrphanUsages 一律追加到末尾（「已停止」
	// 跑到正常轮次旁边/上面，用户报的「没进正常会话队列」）。这里按用量完成
	// 时间找它在 msgs 里的正确落点：紧跟该时间点之前的用户气泡之后；实在找不到
	// 落点才退回末尾追加。
	return appendUntrackedFailuresInPlace(msgs, usages, bound, app)
}

// appendFailedTurnsForOrphanUsages 为「没有任何 assistant 消息可绑」的失败轮
// 补一条占位消息并追加到末尾。
//
// 典型场景：模型首个请求就失败（密钥错误、端点 404），历史里只有用户消息。
// 不补的话，重开会话看到的就是一个空气泡，错误卡彻底消失——
// 这正是「退出原因落盘」要解决的问题，只是换了条路径。
// 只补 error / cancelled，成功轮次没有 assistant 消息属于正常（历史未写入）。
func appendFailedTurnsForOrphanUsages(msgs []*ChatMessageItem, usages []types.TurnUsageRecord, app *ChatApp) []*ChatMessageItem {
	for _, u := range usages {
		if u.Status != types.TurnUsageError && u.Status != types.TurnUsageCancelled {
			continue
		}
		msgs = append(msgs, newFailurePlaceholder(u, app))
	}
	return msgs
}

// appendUntrackedFailuresInPlace 把没被时间匹配绑定的失败/取消用量，按完成时间
// 插回到它在对话流里的正确位置（紧跟该时间点之前的那条用户气泡之后），而不是
// 一律追加到末尾。
//
// 为什么需要它：用户手动停止一轮时，模型往往还没产出任何 assistant 消息，
// 落盘历史里这一轮只有「用户气泡 + 中断标记」。hydrate 聚合不出对应的 assistant
// 轮次，cancelled 用量在时间匹配里被 continue 跳过——旧实现让它要么消失、
// 要么落到列表末尾（用户看到的「已停止跑到正常轮次上面、没进正常队列」）。
func appendUntrackedFailuresInPlace(msgs []*ChatMessageItem, usages []types.TurnUsageRecord, bound []bool, app *ChatApp) []*ChatMessageItem {
	type insertion struct {
		after int // 插到 msgs[after] 之后；-1 表示列表最前
		order time.Time
		item  *ChatMessageItem
	}
	var inserts []insertion
	for i, u := range usages {
		if i < len(bound) && bound[i] {
			continue
		}
		if u.Status != types.TurnUsageError && u.Status != types.TurnUsageCancelled {
			continue
		}
		anchor := u.CompletedAt
		if anchor.IsZero() {
			anchor = u.StartedAt
		}
		// 落点：该轮完成时间之前、最后一条用户气泡。停止轮的用户气泡正是它的
		// 起点，占位紧跟在它后面即可与下一轮的用户气泡隔开。
		pos := -1
		if !anchor.IsZero() {
			for j, m := range msgs {
				if m.Role != types.RoleUser {
					continue
				}
				if m.CreatedAt.IsZero() || !m.CreatedAt.After(anchor) {
					pos = j
				}
			}
		}
		if pos < 0 && len(msgs) > 0 {
			// 找不到时间可对应的用户气泡：退回末尾，至少不丢失这张卡。
			pos = len(msgs) - 1
		}
		inserts = append(inserts, insertion{after: pos, order: anchor, item: newFailurePlaceholder(u, app)})
	}
	if len(inserts) == 0 {
		return msgs
	}
	// 同一落点可能有多条，按完成时间排序，保证先后与真实发生顺序一致。
	sort.SliceStable(inserts, func(a, b int) bool {
		if inserts[a].after != inserts[b].after {
			return inserts[a].after < inserts[b].after
		}
		return inserts[a].order.Before(inserts[b].order)
	})
	byAfter := make(map[int][]*ChatMessageItem, len(inserts))
	for _, ins := range inserts {
		if ins.after < 0 {
			continue
		}
		byAfter[ins.after] = append(byAfter[ins.after], ins.item)
	}
	out := make([]*ChatMessageItem, 0, len(msgs)+len(inserts))
	// 落点为 -1 的（连用户气泡都没有）放最前。
	for _, ins := range inserts {
		if ins.after < 0 {
			out = append(out, ins.item)
		}
	}
	for j, m := range msgs {
		out = append(out, m)
		out = append(out, byAfter[j]...)
	}
	return out
}

// newFailurePlaceholder 依据落盘用量记录构造一张失败/停止占位卡。
func newFailurePlaceholder(u types.TurnUsageRecord, app *ChatApp) *ChatMessageItem {
	var id int
	if app != nil {
		app.nextMsgID++
		id = app.nextMsgID
	}
	item := &ChatMessageItem{
		ID:          id,
		Role:        types.RoleAssistant,
		Done:        true,
		SourceIndex: -1,
		CreatedAt:   u.CompletedAt,
	}
	if u.DurationMs > 0 {
		item.TurnDurationMs = time.Duration(u.DurationMs) * time.Millisecond
	}
	applyTurnExitReason(item, u)
	return item
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// applyTurnExitReason 把落盘的退出原因还原成失败卡片。
//
// 只处理 error / cancelled：completed 轮次即使残留旧字段也不该显示错误。
// cancelled 置 Stopped，让折叠区显示「已停止」而不是「本轮失败」。
func applyTurnExitReason(item *ChatMessageItem, u types.TurnUsageRecord) {
	if item == nil {
		return
	}
	switch u.Status {
	case types.TurnUsageCancelled:
		item.Failed = true
		item.Stopped = true
	case types.TurnUsageError:
		item.Failed = true
	default:
		return
	}
	// 标题缺失时给一个兜底：老记录只有 status 没有原因，仍然要让用户
	// 看出这轮不是正常结束。落盘的标题优先——它比兜底文案精确得多。
	if u.ErrorTitle != "" {
		item.ErrorTitle = u.ErrorTitle
	} else if item.ErrorTitle == "" {
		item.ErrorTitle = defaultExitTitle(u.Status)
	}
	if item.ErrorSummary == "" {
		item.ErrorSummary = u.ErrorSummary
	}
	// 取消来源：落盘的 interruptReason 是排查「没打断却被中断」的唯一线索。
	// 只在 cancelled 且没有供应商摘要时展示，避免覆盖真实错误信息。
	if u.Status == types.TurnUsageCancelled && u.InterruptReason != "" && item.ErrorSummary == "" {
		item.ErrorSummary = locales.MessageActionCancelSource(u.InterruptReason)
	}
	if item.ErrorDetail == "" {
		item.ErrorDetail = u.ErrorDetail
	}
	item.ErrorRetryable = u.Retryable
	// 与实时路径一致：限流类默认收起，其余默认展开。
	item.ErrorOpen = true
}

// defaultExitTitle 是无落盘原因时的兜底标题。
func defaultExitTitle(status types.TurnUsageStatus) string {
	if status == types.TurnUsageCancelled {
		return locales.MessageActionStopped()
	}
	return locales.MessageActionTurnFailed()
}

// rebuildArtifactsLocked 从持久化历史消息中提炼并去重生成本会话的全部代码产物与变更文件。
// 调用方需持有 app.mu。
func (app *ChatApp) rebuildArtifactsLocked(history []types.ModelMessage) {
	toolOutputs := make(map[string]string)
	for _, m := range history {
		if m.Role == types.RoleTool && m.ToolCallID != "" {
			toolOutputs[m.ToolCallID] = m.Content.Text
		}
	}

	var artifacts []*components.ArtifactItem
	indexByPath := make(map[string]int)

	for _, m := range history {
		if m.Role != types.RoleAssistant || len(m.ToolCalls) == 0 {
			continue
		}
		for _, tc := range m.ToolCalls {
			if !isFileModificationTool(tc.Name) {
				continue
			}
			output := toolOutputs[tc.ID]
			filePath := parseFilePath(tc.Name, string(tc.Input), output)
			if filePath == "" || filePath == tc.Name {
				continue
			}

			content := extractFileContent(string(tc.Input))
			resolvedPath := filePath
			ws := app.resolveCurrentWorkspaceRoot()
			if !filepath.IsAbs(resolvedPath) && ws != "" {
				resolvedPath = filepath.Join(ws, resolvedPath)
			}
			if content == "" {
				if data, err := os.ReadFile(resolvedPath); err == nil {
					content = string(data)
				} else if data, err := os.ReadFile(filePath); err == nil {
					content = string(data)
				}
			}

			diffText := output
			if !isUnifiedDiff(diffText) && content != "" {
				diffText = buildNewFileDiff(filePath, content)
			}

			item := &components.ArtifactItem{
				ID:       tc.ID,
				Path:     filePath,
				Type:     "diff",
				Title:    filepath.Base(filePath),
				Content:  content,
				DiffText: diffText,
			}

			normKey := filepath.Clean(filePath)
			if idx, exists := indexByPath[normKey]; exists {
				artifacts[idx] = item
			} else {
				indexByPath[normKey] = len(artifacts)
				artifacts = append(artifacts, item)
			}
		}
	}

	app.Artifacts = artifacts
	if len(app.Artifacts) > 0 {
		valid := false
		for _, a := range app.Artifacts {
			if a.ID == app.SelectedArtifactID {
				valid = true
				break
			}
		}
		if !valid {
			app.SelectedArtifactID = app.Artifacts[0].ID
		}
	} else {
		app.SelectedArtifactID = ""
	}
}

// messageIndexLocked 按指针找到 UI 消息下标；调用方需持有 app.mu。
func (app *ChatApp) messageIndexLocked(target *ChatMessageItem) int {
	for i, item := range app.Messages {
		if item == target {
			return i
		}
	}
	return -1
}

// truncateTurnUsagesLocked 丢弃被截断轮次的用量记录（调用方持 app.mu）。
//
// 必须在截断 Messages 之前调用：轮数按前缀里的真实用户提问计算。
// 只截消息不截用量的话，失败的旧轮会在下一次 hydrate 时被当成
// 「孤儿失败轮」重新补一张错误卡（编辑重发后的常见现象）。
func (app *ChatApp) truncateTurnUsagesLocked(index int) {
	if app.CurrentSession == nil || index < 0 || index > len(app.CurrentSession.Messages) {
		return
	}
	keep := session.CountUserTurns(app.CurrentSession.Messages[:index])
	app.CurrentSession.TurnUsages = session.KeepTurnUsages(app.CurrentSession.TurnUsages, keep)
}

// isLastUserMessageLocked 判断 idx 之后不再有用户消息。
func (app *ChatApp) isLastUserMessageLocked(idx int) bool {
	for i := idx + 1; i < len(app.Messages); i++ {
		if app.Messages[i].Role == types.RoleUser {
			return false
		}
	}
	return true
}

// transcriptIndexOf 返回消息在落盘 transcript 里的下标；无法定位时 -1。
//
// 只按 ID 定位（SourceID），不看 SourceIndex 当事实：后者是派生值，会随
// 「请求历史 / 落盘历史」两套视图漂移。渲染/轨迹这类只读场景用它。
//
// 性能：这个函数在渲染期每条用户消息都要调用几次，因此先用 SourceIndex
// 做 O(1) 快速验证（ID 对得上就直接返回），只有索引确实漂移时才线性扫描。
// 直接把「无条件扫描」放进来会让长会话每帧多做上万次比较。
func (app *ChatApp) transcriptIndexOf(m *ChatMessageItem) int {
	if app == nil || m == nil || app.CurrentSession == nil {
		return -1
	}
	history := app.CurrentSession.Messages
	id := strings.TrimSpace(m.SourceID)
	if idx := m.SourceIndex; idx >= 0 && idx < len(history) && history[idx].Role == m.Role {
		if id == "" || history[idx].ID == id {
			return idx
		}
	}
	if id == "" {
		return -1
	}
	for i := range history {
		if history[i].ID == id {
			return i
		}
	}
	return -1
}

// resolveUserMessageIndexLocked 解析用户消息在落盘 transcript 里的下标（调用方持 app.mu）。
//
// 阶梯式定位，从最可靠到最宽松：
//  1. 消息 ID —— transcript 里每条消息都有稳定 ID（落盘前后同一份），
//     这是唯一不随「请求历史 / 落盘历史」两套视图漂移的锚点；
//  2. SourceIndex + 角色 + 正文一致 —— 兼容没有 ID 的旧数据与测试桩；
//  3. 全文唯一命中 —— 兼容历史上算偏了的下标。
//
// 为什么需要这套兜底：SourceIndex 是跨两套历史算出来的派生值（请求历史带
// 系统提示词、压缩摘要、synthetic 公告；transcript 没有），旧实现靠收尾时
// 「整体 +1」对齐，任何一处漏算都会让编辑/重试/删除定位失败或落错位置，
// 而失败又只写进无人渲染的 StatusMessage —— 用户看到的是「点了保存没反应」。
//
// 兜底要求唯一命中：宁可报错让调用方给出可见提示，也不能猜错截断到别处，
// 那会连带删掉用户的对话。
func (app *ChatApp) resolveUserMessageIndexLocked(m *ChatMessageItem) int {
	if m == nil || app.CurrentSession == nil {
		return -1
	}
	history := app.CurrentSession.Messages

	if id := strings.TrimSpace(m.SourceID); id != "" {
		for i := range history {
			if history[i].ID == id && history[i].Role == types.RoleUser {
				return i
			}
		}
	}

	wanted := strings.TrimSpace(m.Text)
	if idx := m.SourceIndex; idx >= 0 && idx < len(history) && history[idx].Role == types.RoleUser &&
		messageBubbleText(history[idx]) == wanted {
		return idx
	}
	if wanted == "" {
		return -1
	}
	found := -1
	for i := range history {
		if history[i].Role != types.RoleUser || history[i].Synthetic {
			continue
		}
		if messageBubbleText(history[i]) != wanted {
			continue
		}
		if found >= 0 {
			// 多条同文提问：无法判断该截哪一条，交回调用方报错。
			return -1
		}
		found = i
	}
	return found
}

// messageBubbleText 返回历史消息会显示在用户气泡上的那段文本。
// 技能/插件命令提交时 DisplayText 记的是用户原文，Content 是展开后的长提示词。
func messageBubbleText(msg types.ModelMessage) string {
	if text := strings.TrimSpace(msg.DisplayText); text != "" {
		return text
	}
	return strings.TrimSpace(msg.Content.PlainText())
}

// pendingMessageEdit 是一条「运行中点了保存并重新生成」的待执行编辑。
//
// 运行中正在跑的那条用户提问还没写进 CurrentSession.Messages（SourceID 未回填），
// 此刻无法定位截断；先停当前轮，收尾落定（历史同步 + SourceID 回填）后再按它重跑。
// 存消息指针与最终文本：收尾时同一条用户气泡对象仍在 app.Messages 里（未换指针）。
type pendingMessageEdit struct {
	msg  *ChatMessageItem
	text string
}

// commitMessageEdit 提交气泡内联编辑：用新文本替换该用户消息，截断其后的回复并重新执行。
// 支持任意历史轮次截断重发：截断该消息之后的所有轮次，并按新内容重新发起一轮执行。
//
// 运行中允许编辑「正在跑的那条提问」（对齐原版 ZCode 的 preemptActiveTurnAndWait）：
// 此时先停当前轮，收尾落定后再截断重发（见 service_adapters.go 的 pendingEdit 重放）。
func (app *ChatApp) commitMessageEdit(m *ChatMessageItem) {
	if m == nil || m.Role != types.RoleUser {
		return
	}
	app.mu.Lock()
	text := strings.TrimSpace(m.EditText)
	if app.isStreamingLocked() {
		// 运行中：登记待执行编辑并停当前轮。收尾闭包会重新加锁、同步历史，
		// 那时这条提问的 SourceID 才就位，再真正截断重发。
		if m.Origin != nil || !app.isLatestUserMessage(m) {
			app.mu.Unlock()
			app.toast(feedback.ToastError, locales.MessageActionCannotEdit(), locales.MessageActionOnlyRunningTurn())
			return
		}
		if text == "" {
			app.mu.Unlock()
			app.toast(feedback.ToastError, locales.MessageActionEmptyMessage(), "")
			return
		}
		if app.pendingEdit == nil {
			app.pendingEdit = make(map[string]*pendingMessageEdit)
		}
		if app.CurrentSession != nil && app.CurrentSession.ID != "" {
			app.pendingEdit[app.CurrentSession.ID] = &pendingMessageEdit{msg: m, text: text}
		}
		app.mu.Unlock()
		// 停当前轮：收尾后由 onSubmissionFinished 重放这条编辑。stays in edit mode
		// 直到重放落定，气泡仍显示用户刚改的内容，避免闪回旧文本。
		app.StopCurrentTurn()
		app.toast(feedback.ToastInfo, locales.MessageActionStoppingTurn(), locales.MessageActionResendAfterStop())
		return
	}
	app.mu.Unlock()
	app.applyMessageEdit(m, text)
}

// applyMessageEdit 真正执行一条用户消息的「截断重发」（调用方**不得**持有 app.mu）。
//
// 非流式保存与「运行中编辑」的收尾重放共用这一实现：两条路径的定位、截断、
// 落盘、重发口径必须完全一致，否则会出现「流式中编辑生效、非流式不生效」
// 或反之的分歧。运行中收尾重放时 m.SourceID 已回填，resolveUserMessageIndexLocked
// 能按 ID 精确定位到刚落盘的那条提问。
func (app *ChatApp) applyMessageEdit(m *ChatMessageItem, text string) {
	if m == nil || m.Role != types.RoleUser {
		return
	}
	app.mu.Lock()
	idx := app.messageIndexLocked(m)
	if idx < 0 {
		app.mu.Unlock()
		app.toast(feedback.ToastError, locales.MessageActionMessageNotFound(), locales.MessageActionMessageReplaced())
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		app.mu.Unlock()
		app.toast(feedback.ToastError, locales.MessageActionEmptyMessage(), "")
		return
	}
	// 文本没改也要真的重新生成。
	//
	// 回归背景（用户反馈「点保存并重新生成不生效」）：旧实现在这里直接
	// `m.Editing = false; return`——点保存后除了退出编辑态什么都没发生，
	// 用户会以为按钮坏了。编辑气泡的语义是「按这里的内容重新跑这一轮」，
	// 内容是否变化不该决定是否执行（原版同样无条件重新提交）。
	//
	// 定位用户必须按落盘 transcript 的下标来：SourceIndex 曾在请求历史空间里
	// 计算（含系统提示词/压缩摘要），刚跑完那一轮用它必然越界或落错，表现为
	// 「改完发不出去，切个会话回来又好了」。坐标换算统一收在
	// resolveUserMessageIndexLocked 里，两种空间都容错。
	sourceIndex := app.resolveUserMessageIndexLocked(m)
	if sourceIndex < 0 {
		app.mu.Unlock()
		// 这里不能静默：旧实现只写 StatusMessage，而它当前没有任何渲染出口。
		app.toast(feedback.ToastError, locales.MessageActionCannotRegenerate(),
			locales.MessageActionRegenerateNoHistory())
		return
	}

	// 全切片表达式让后续 append 重新分配，避免和截断前的底层数组共享。
	attachments := append([]*Attachment(nil), m.Attachments...)
	app.truncateTurnUsagesLocked(sourceIndex)
	app.CurrentSession.Messages = app.CurrentSession.Messages[:sourceIndex:sourceIndex]
	app.Messages = app.Messages[:idx:idx]
	m.Editing = false
	m.EditText = ""
	m.SourceIndex = sourceIndex
	app.resetTurnMachineLocked()
	sessID := app.CurrentSession.ID
	app.mu.Unlock()

	// 截断要同步进内核存储（§10.1 A 表 #2）：service 执行时从存储取历史，
	// 只改内存副本会被旧历史覆盖回去。
	if app.Service != nil {
		if err := app.Service.TruncateAt(sessID, sourceIndex); err != nil {
			// 存储没截成功时不能继续提交：service 会用完整旧历史再跑一轮，
			// 用户看到的是「编辑没生效」。给出可操作提示，不静默。
			app.toast(feedback.ToastError, locales.MessageActionEditFailed(), err.Error())
			return
		}
	}

	// 编辑后的文本按一次新的 Composer 提交处理：如果用户把它改成了 `/技能`，
	// 仍要展开给模型；气泡继续显示改后的原文。
	app.submitPromptWithAttachments(text, text, attachments, false, false)
}

// canDeleteMessageFrom 判断是否可以从 m 处截断删除：
// 必须有已落盘的会话历史；流式中禁止，避免删掉正在执行的那一轮。
func (app *ChatApp) canDeleteMessageFrom(m *ChatMessageItem) bool {
	if app.isStreamingLocked() || app.CurrentSession == nil || m == nil {
		return false
	}
	return app.transcriptIndexOf(m) >= 0
}

// deletingMessageEmptiesSessionLocked 判断从 m 处删除后会话是否不再有任何真实
// 用户轮次（调用方持 app.mu）。是则删除动作应升级为「删除整个会话」。
//
// 用「目标之前没有真实用户轮次」而不是「目标下标 == 0」：会话开头可能先有
// synthetic 公告（唤醒轮通知、动态上下文），它们不渲染成用户气泡，只按位置
// 判断会留下一个点进去什么都没有的空壳会话。
func (app *ChatApp) deletingMessageEmptiesSessionLocked(m *ChatMessageItem) bool {
	if app.CurrentSession == nil || !app.canDeleteWholeSessionLocked() {
		return false
	}
	at := app.resolveUserMessageIndexLocked(m)
	if at < 0 {
		return false
	}
	return session.CountUserTurns(app.CurrentSession.Messages[:at]) == 0
}

// requestDeleteMessage 打开「删除这条及后续」的二次确认框。
func (app *ChatApp) requestDeleteMessage(m *ChatMessageItem) {
	if !app.canDeleteMessageFrom(m) {
		return
	}
	app.mu.Lock()
	// 删掉后会话不再有真实用户轮次时，按「删掉整个会话」处理，确认框也换成
	// 删除任务的措辞，避免用户以为只是清空对话。
	whole := app.deletingMessageEmptiesSessionLocked(m)
	app.deleteMessageTarget = m
	app.deleteMessageWholeSession = whole
	app.DeleteMessageConfirmOpen = true
	app.mu.Unlock()
}

// renderDeleteMessageConfirm 渲染删除消息的确认框。
func (app *ChatApp) renderDeleteMessageConfirm(c *ui.Context) {
	if !app.DeleteMessageConfirmOpen {
		app.deleteMessageTarget = nil
		app.deleteMessageWholeSession = false
		return
	}
	title := locales.MessageActionDeleteTitle()
	description := locales.MessageActionDeleteDescription()
	confirmLabel := locales.MessageActionDelete()
	if app.deleteMessageWholeSession {
		// 与侧栏「删除任务」共用同一套措辞：用户看到的是同一个不可恢复操作。
		title = locales.ShellDeleteTaskTitle()
		description = locales.ShellDeleteTaskDescription()
		confirmLabel = locales.ShellDeletePermanently()
	}
	appConfirm(c, &app.DeleteMessageConfirmOpen, 420, appConfirmProps{
		Title:        title,
		Description:  description,
		ConfirmLabel: confirmLabel,
		Danger:       true,
		OnConfirm: func() {
			target := app.deleteMessageTarget
			app.deleteMessageTarget = nil
			app.deleteMessageWholeSession = false
			app.deleteMessageFrom(target)
		},
	})
}

// deleteMessageFrom 删除 m 及其后的所有消息：同时截断 UI 列表、内存会话与磁盘存储。
//
// 若删掉 m 后会话不再有任何真实用户轮次，截断只会留下一个空壳会话（侧栏仍占
// 一行、点进去什么都没有），与「删掉第一条 = 删掉整个会话」的直觉不符，
// 因此直接删除会话。
func (app *ChatApp) deleteMessageFrom(m *ChatMessageItem) {
	app.mu.Lock()
	if app.isStreamingLocked() {
		app.mu.Unlock()
		app.toast(feedback.ToastInfo, locales.MessageActionResponding(), locales.MessageActionStopBeforeDelete())
		return
	}
	if m == nil || app.CurrentSession == nil {
		app.mu.Unlock()
		return
	}
	idx := app.messageIndexLocked(m)
	// 定位口径与编辑一致（按 ID / SourceIndex / 唯一正文），不再直接信 m.SourceIndex：
	// 同一个派生值在别处的偏移会让删除截掉错误的轮次。
	at := app.resolveUserMessageIndexLocked(m)
	if idx < 0 || at < 0 {
		app.mu.Unlock()
		app.toast(feedback.ToastError, locales.MessageActionDeleteNotFound(), locales.MessageActionDeleteReplaced())
		return
	}
	// 删掉后没有真实用户轮次：整会话删除。没有 SessionStore（极简宿主）时退回
	// 截断，否则 DeleteSession 会静默什么都不做。
	// 附属会话（辅助对话/子智能体）由父会话持有：整条删掉会留下悬空的页签，
	// 退回截断。普通任务会话才允许「删首条 = 删整个任务」。
	if app.SessionStore != nil && session.CountUserTurns(app.CurrentSession.Messages[:at]) == 0 && app.canDeleteWholeSessionLocked() {
		sessID := app.CurrentSession.ID
		app.mu.Unlock()
		app.DeleteSession(sessID)
		app.StatusMessage = locales.ChatDeletedPermanently()
		return
	}
	app.truncateTurnUsagesLocked(at)
	app.CurrentSession.Messages = app.CurrentSession.Messages[:at:at]
	app.Messages = app.Messages[:idx:idx]
	app.resetTurnMachineLocked()
	sessID := app.CurrentSession.ID
	// 没有 Service（极简宿主/测试）时直接落盘，避免只改内存副本。
	if app.Service == nil && app.SessionStore != nil && !app.Draft {
		session.InvalidateCompaction(app.CurrentSession)
		_ = app.SessionStore.SaveSession(app.CurrentSession)
	}
	app.mu.Unlock()

	// 内核执行时从存储取历史：只改内存副本会被旧历史覆盖，必须同步截断磁盘。
	if app.Service != nil {
		_ = app.Service.TruncateAt(sessID, at)
	}
	app.StatusMessage = locales.MessageActionDeleted()
}

// retryLastTurn 重新生成最后一轮：删掉该轮 assistant 回复，保留原用户提问并重新执行。
//
// 若当前会话仍在收尾（用户「发送后立即取消」后点重试，恰好落在停止收尾闭包尚未
// 执行完的窗口里），不能直接丢弃——那样用户看到的就是「点了没反应」。这里改为
// 登记 pendingRetry，本轮收尾时再自动重放一次（见 service_adapters.go）。
func (app *ChatApp) retryLastTurn() {
	app.mu.Lock()
	if app.isStreamingLocked() {
		// 停止的信号已经发出，只差收尾闭包（经 Dispatcher 异步执行）落定。
		// 记下来，等这轮真正收尾后再重放；同时提示用户「稍等」而不是静默。
		if app.pendingRetry == nil {
			app.pendingRetry = make(map[string]bool)
		}
		if app.CurrentSession != nil && app.CurrentSession.ID != "" {
			app.pendingRetry[app.CurrentSession.ID] = true
		}
		app.mu.Unlock()
		app.toast(feedback.ToastInfo, locales.MessageActionStoppingTurn(), locales.MessageActionResendAfterDrain())
		return
	}
	if app.CurrentSession == nil {
		app.mu.Unlock()
		app.toast(feedback.ToastError, locales.MessageActionCannotRetry(), locales.MessageActionNoRetrySession())
		return
	}

	idx := -1
	for i := len(app.Messages) - 1; i >= 0; i-- {
		if app.Messages[i].Role == types.RoleUser {
			idx = i
			break
		}
	}
	if idx < 0 {
		app.mu.Unlock()
		app.toast(feedback.ToastError, locales.MessageActionCannotRetry(), locales.MessageActionNoRetryMessage())
		return
	}
	user := app.Messages[idx]
	// 与编辑/删除同一套定位口径（ID → SourceIndex+正文 → 全文唯一命中）。
	userIndex := app.resolveUserMessageIndexLocked(user)
	if userIndex < 0 || app.CurrentSession.Messages[userIndex].Role != types.RoleUser {
		app.mu.Unlock()
		app.toast(feedback.ToastError, locales.MessageActionCannotRetry(), locales.MessageActionNoRetryHistory())
		return
	}

	// 模型输入沿用历史里的 Content：/技能 与插件命令的正文只存在于那一份里，
	// 用气泡上的 `/name args` 重发会让这一轮失去技能指令。气泡仍显示原文。
	prompt := app.CurrentSession.Messages[userIndex].Content.PlainText()
	if strings.TrimSpace(prompt) == "" {
		prompt = user.Text
	}
	display := user.Text
	attachments := append([]*Attachment(nil), user.Attachments...)
	app.truncateTurnUsagesLocked(userIndex)
	app.CurrentSession.Messages = app.CurrentSession.Messages[:userIndex:userIndex]
	app.Messages = app.Messages[:idx:idx]
	app.resetTurnMachineLocked()
	sessID := app.CurrentSession.ID
	app.mu.Unlock()

	// 截断要同步进内核存储（§10.1 A 表 #2）：service 从存储取历史，内存单方面截断会分叉。
	if app.Service != nil {
		_ = app.Service.TruncateAt(sessID, userIndex)
	}

	// 重试必须恢复原消息的附件，不能只重放文本。
	app.submitContent(contentWithAttachments(prompt, attachments), display, attachments, false)
}

// BranchFromMessage 从指定 assistant 轮次分支到新会话：复制 fork 点及之前的全部历史。
// 最后一条完成的 assistant 上点击等价于复制整个会话。
//
// 允许在别的轮仍在运行时分支（对齐原版 ZCode）：本函数只 fork「已完成的历史前缀」，
// 运行中正在生成的那一轮不在 transcript 里（transcriptIndexOf < 0），拿不到入口；
// 已跑完的历史轮则可在另一轮执行时安全复制——ForkSession 在同一把锁内 load+save，
// 且 through 是内存/存储两套历史里唯一一致的下标（当前轮用户消息只追加在两端之后）。
func (app *ChatApp) BranchFromMessage(m *ChatMessageItem) {
	app.mu.Lock()
	if m == nil || m.Role != types.RoleAssistant || app.CurrentSession == nil || app.SessionStore == nil {
		app.mu.Unlock()
		app.toast(feedback.ToastError, locales.MessageActionCannotBranch(), locales.MessageActionBranchUnsupported())
		return
	}
	// 按 ID 定位（不用 SourceIndex：派生下标会随两套历史漂移）。
	through := app.transcriptIndexOf(m)
	if through < 0 {
		app.mu.Unlock()
		app.toast(feedback.ToastError, locales.MessageActionReplyNotSaved(), locales.MessageActionBranchNotSaved())
		return
	}

	sourceID := app.CurrentSession.ID
	app.mu.Unlock()

	branch, err := app.SessionStore.ForkSession(sourceID, through, "")
	if err != nil {
		app.toast(feedback.ToastError, locales.MessageActionBranchFailed(), err.Error())
		return
	}

	app.mu.Lock()
	app.activateSessionLocked(branch, true)
	app.StatusMessage = locales.MessageActionBranched(branch.Title)
	app.saveSidebarState()
	app.mu.Unlock()
}

// BranchToWorktree 从指定 assistant 轮次分支到新会话，并把子会话放到一个新的受管
// worktree 中（对齐原版 forkAssistant.targetCwd / forkToWorktree）。
//
// 新 worktree 从父任务的执行目录检出（父任务本身可能在另一个 worktree 中），
// 并带入父目录的未提交改动（原版 docs/git/worktree.md §3.6：子任务从父任务当前
// 磁盘状态继续）。项目身份仍是源仓库：记忆/设置/权限不随 worktree 分裂。
func (app *ChatApp) BranchToWorktree(m *ChatMessageItem) {
	app.mu.Lock()
	if m == nil || m.Role != types.RoleAssistant || app.CurrentSession == nil || app.SessionStore == nil {
		app.mu.Unlock()
		app.toast(feedback.ToastError, locales.MessageActionCannotBranch(), locales.MessageActionBranchUnsupported())
		return
	}
	through := app.transcriptIndexOf(m)
	if through < 0 {
		app.mu.Unlock()
		app.toast(feedback.ToastError, locales.MessageActionReplyNotSaved(), locales.MessageActionBranchNotSaved())
		return
	}
	sourceID := app.CurrentSession.ID
	meta := sessionMetaOf(app.CurrentSession)
	app.mu.Unlock()

	// 父任务的执行目录（可能是 worktree）与项目主目录（源仓库）。
	parentCwd := app.workspacePathForSession(meta)
	projectRoot := app.projectPathForSession(meta)
	if !canUseWorktreeFor(projectRoot) {
		app.toast(feedback.ToastError, locales.MessageActionCannotBranch(), locales.WorktreeNeedsProjectDir())
		return
	}

	// git 检出可能几十秒：必须在锁外做，且不能阻塞 UI 线程。
	app.StatusMessage = locales.MessageActionForkToWorktreeCreating()
	created, err := app.CreateForkWorktree(parentCwd, projectRoot)
	if err != nil {
		app.toast(feedback.ToastError, locales.MessageActionBranchFailed(), err.Error())
		return
	}

	branch, err := app.SessionStore.ForkSessionWithPlacement(sourceID, through, "", session.ForkPlacement{
		WorkspacePath: created.Path,
		ProjectRoot:   projectRoot,
		WorktreeRoot:  created.Path,
		WorktreeLog:   worktreeCreationLog(created),
	})
	if err != nil {
		// 分支失败时清掉刚建的 worktree，不留无会话引用的残留目录。
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		_ = worktree.Remove(ctx, parentCwd, created.Path, true)
		cancel()
		app.toast(feedback.ToastError, locales.MessageActionBranchFailed(), err.Error())
		return
	}

	app.mu.Lock()
	app.activateSessionLocked(branch, true)
	app.StatusMessage = locales.MessageActionBranched(branch.Title)
	app.saveSidebarState()
	app.mu.Unlock()
}

// promoteDraftSessionLocked 把一个刚由草稿创建出来的会话设为当前会话。
//
// 之所以不能直接 `CurrentSession = sess`：切换会话需要做的收尾远不止换指针
// （见 activateSessionLocked）。草稿转正曾经只手工设了几个字段，漏掉的部分
// 会以「看起来像 bug」的形式冒出来：
//
//   - hydrateMessagesLocked 不调用 → nextMsgID 不归零，新会话的消息 ID
//     接着上一个会话继续涨（ID 不再从 1 开始，调试时极易误判成「串会话」）；
//   - resetPlanStateLocked 不调用 → 若草稿前一个会话还在计划模式，
//     新会话会凭空显示计划横幅；
//   - refreshPendingPermissionLocked 不调用 → 别的会话的审批卡会浮在
//     这个全新会话上方；
//   - syncStreamingFlagsLocked 不调用 → 别的会话在跑时，新会话的输入框
//     会被误判为「执行中」而拒绝提交；
//   - applySessionExecutionLocked 不调用 → 会话自己的模型/档位不生效。
//
// 与 activateSessionLocked 的差别只有两点：不暂存当前输入（草稿的输入
// 马上就要作为首条消息发出去），以及不重置导航轨（新会话是从草稿切换
// 过来的，导航历史由调用方用 navReplaceDraft 处理）。
//
// 调用方需持有 app.mu。
func (app *ChatApp) promoteDraftSessionLocked(sess *session.Session) {
	if sess == nil {
		return
	}
	app.CurrentSession = sess
	app.Draft = false
	app.DraftProjectID = ""
	app.DraftProjectName = ""
	app.DraftWorkspacePath = ""
	app.draftPromptRecorded = true
	app.ActiveTab = 0
	app.ShowBackToBottom = false
	app.WorktreeCardCollapsed = false
	// 子代理卡归属按消息 ID 记：新会话的消息 ID 会从 1 重新开始，
	// 旧归属表留着必然把卡片挂错消息。
	app.SubagentOwners = nil
	// 草稿期间可能残留上一会话的语音录音（切到草稿时已 abort，
	// 这里再兜一次，保证新会话从干净状态起跑）。
	app.abortVoiceLocked()
	app.resetPlanStateLocked()
	// 注意：这里**不 hydrate**。草稿转正时 sess.Messages 刚由调用方构造好
	// （首条用户消息已写入），而 app.Messages 里已有同一条消息的气泡。
	// hydrate 会把它们重新生成一遍，表现为「发一条消息出现两遍」。
	// 只清单调 ID 计数器，让后续追加的消息从 hydrate 语义下的起点开始数。
	app.nextMsgID = 0
	for _, msg := range app.Messages {
		if msg.ID > app.nextMsgID {
			app.nextMsgID = msg.ID
		}
	}
	app.rebuildArtifactsLocked(sess.Messages)
	app.LastPromptTokens = estimateContextTokens(session.ProjectActiveContext(sess))
	app.LastMetrics = nil
	app.LastTotalInputTokens = 0
	app.LastCachedTokens = 0
	app.clearStepUsageLocked()
	app.LastBreakdown = breakdownForSession(sess)
	app.restoreInputLocked()
	app.restoreAttachmentsLocked()
	app.rebindWorkspaceLocked(sess.WorkspacePath)
	app.resetTurnMachineLocked()
	app.syncActiveAssistForCurrentLocked()
	app.refreshPendingPermissionLocked()
	app.syncStreamingFlagsLocked()
	for _, cb := range app.applySessionExecutionLocked(sess) {
		if cb != nil {
			cb()
		}
	}
	app.ListState.FollowEnd = false
	app.ListState.ScrollToEnd()
}

// canDeleteWholeSessionLocked 判断当前会话能否整会话删除（调用方持 app.mu）。
// 附属会话（辅助对话/子智能体）由父会话持有，删掉会留下悬空页签，因此退回截断；
// 普通任务会话才允许「删首条 = 删整个任务」。
func (app *ChatApp) canDeleteWholeSessionLocked() bool {
	if app.CurrentSession == nil {
		return false
	}
	if app.CurrentSession.IsAuxiliary() {
		return false
	}
	return true
}
