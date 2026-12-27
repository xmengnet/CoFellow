package ui

import (
	"context"
	"strings"
	"time"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/locales"

	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// 本文件承担辅助侧栏对话（/side、/btw）的 UI 侧编排：
//   - 创建：从当前主会话按「最近稳定边界」分叉出 child 会话（边界计算在内核）；
//   - 展示：每个 child 一个 Side Pane tab，只显示边界之后的新轮次；
//   - 发送：走同一个 Service，因此主辅真正并行；
//   - 恢复：页签身份落盘，重启后按 child 历史重建（只展示边界之后的新轮次）；
//   - 清理：关闭 tab 时释放 runtime 与授权，但不删除 child 会话记录。
//
// 会话事实（child 历史、TaskType、ForkBoundaryCount）全部由内核持有；
// 这里只维护「哪个 tab 展示哪个 child」的界面状态。

// rememberSideChatKindLocked 写入会话的辅助对话身份缓存；调用方需持有 app.mu。
func (app *ChatApp) rememberSideChatKindLocked(sessionID string, isSideChat bool) {
	if sessionID == "" {
		return
	}
	if app.sideChatKindCache == nil {
		app.sideChatKindCache = make(map[string]bool)
	}
	app.sideChatKindCache[sessionID] = isSideChat
}

// forgetSideChatKindCacheLocked 清理某会话的缓存；调用方需持有 app.mu。
func (app *ChatApp) forgetSideChatKindCacheLocked(sessionID string) {
	delete(app.sideChatKindCache, sessionID)
}

// isSideChatSessionID 判断 sessionID 是否是辅助对话（selection_side_chat）会话。
// TaskType 创建后不可变，首次查询缓存后所有流式事件均为 O(1) map 读取，不反复深拷贝历史。
func (app *ChatApp) isSideChatSessionID(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	app.mu.Lock()
	cached, ok := app.sideChatKindCache[sessionID]
	// 已打开为侧栏 tab 的直接认定为辅助对话（测试手工构造 tab 时也能立即生效）。
	if !ok {
		for _, t := range app.SidePaneTabs {
			if d := sideChatTabData(t); d != nil && d.SessionID == sessionID {
				cached, ok = true, true
				break
			}
		}
	}
	app.mu.Unlock()
	if ok {
		return cached
	}

	app.mu.Lock()
	if app.SessionStore == nil {
		app.mu.Unlock()
		return false
	}
	sess, err := app.SessionStore.LoadSession(sessionID)
	app.mu.Unlock()
	if err != nil || sess == nil {
		return false
	}
	isSide := sess.IsSideChat()
	app.mu.Lock()
	app.rememberSideChatKindLocked(sessionID, isSide)
	app.mu.Unlock()
	return isSide
}

// openSideChatTabForExistingChild 在右侧打开/激活一个已存在的辅助对话页签（带边界后的历史）。
func (app *ChatApp) openSideChatTabForExistingChild(child *session.Session) {
	if child == nil || child.ID == "" {
		return
	}
	if tab := app.SideChatTabForSession(child.ID); tab != nil {
		app.OpenSidePaneTab(tab)
		return
	}
	boundary := child.ForkBoundaryCount
	if boundary < 0 || boundary > len(child.Messages) {
		boundary = len(child.Messages)
	}
	msgs := hydrateMessages(child.Messages[boundary:], hydrateOptions{})
	attachSideChatQuotesToHydrated(child.Messages[boundary:], msgs)
	for _, m := range msgs {
		if m != nil && !m.Done {
			m.Done = true
			m.Failed = true
			m.Stopped = true
		}
	}
	app.mu.Lock()
	ordinal := app.nextSideChatOrdinalLocked()
	app.rememberSideChatKindLocked(child.ID, true)
	persisted := app.rememberSideChatTabLocked(child, ordinal)
	app.rememberSideChatKindLocked(child.ID, true)
	app.mu.Unlock()

	tab := &SidePaneTab{
		ID:       SidePaneTabSideChatID(child.ID),
		Kind:     SidePaneTabSideChat,
		Title:    locales.SideChatTitle(ordinal),
		Subtitle: locales.SideChatSubtitle(),
		Closable: true,
		Data: &SideChatTabData{
			SessionID:           child.ID,
			ParentSessionID:     child.ParentSessionID,
			Ordinal:             ordinal,
			SideModelProviderID: child.ProviderID,
			SideModelID:         child.ModelID,
			SideReasoningLevel:  child.ReasoningLevel,
			SidePermissionMode:  child.PermissionMode,
			SideModelMetaLoaded: true,
			Messages:            msgs,
			nextMsgID:           len(msgs),
		},
	}
	app.OpenSidePaneTab(tab)
	if persisted {
		app.saveSidebarStateAsync()
	}
}

// OpenSideChatTab 为当前主会话新建一个辅助对话 tab。
// 返回新 tab；失败时只写 StatusMessage（不打断主对话）。
func (app *ChatApp) OpenSideChatTab() *SidePaneTab {
	if app.Service == nil {
		app.mu.Lock()
		app.StatusMessage = locales.SideChatUnsupported()
		app.mu.Unlock()
		return nil
	}

	app.mu.Lock()
	parent := app.CurrentSession
	if parent == nil || parent.ID == "" || parent.IsSideChat() {
		app.StatusMessage = locales.SideChatNeedsMainTask()
		app.mu.Unlock()
		return nil
	}
	parentID := parent.ID
	app.mu.Unlock()

	child, err := app.Service.CreateSideChatSession(context.Background(), parentID)
	if err != nil {
		app.mu.Lock()
		app.StatusMessage = locales.SideChatCreateFailed(err.Error())
		app.mu.Unlock()
		return nil
	}
	return app.registerSideChatTab(child)
}

// registerSideChatTab 把 child 会话登记成 Side Pane tab。
func (app *ChatApp) registerSideChatTab(child *session.Session) *SidePaneTab {
	if child == nil {
		return nil
	}
	app.mu.Lock()
	ordinal := app.nextSideChatOrdinalLocked()
	app.rememberSideChatKindLocked(child.ID, true)
	persisted := app.rememberSideChatTabLocked(child, ordinal)
	app.mu.Unlock()

	tab := &SidePaneTab{
		ID:       SidePaneTabSideChatID(child.ID),
		Kind:     SidePaneTabSideChat,
		Title:    locales.SideChatTitle(ordinal),
		Subtitle: locales.SideChatSubtitle(),
		Closable: true,
		Data: &SideChatTabData{
			SessionID:           child.ID,
			ParentSessionID:     child.ParentSessionID,
			Ordinal:             ordinal,
			SideModelProviderID: child.ProviderID,
			SideModelID:         child.ModelID,
			SideReasoningLevel:  child.ReasoningLevel,
			SidePermissionMode:  child.PermissionMode,
			SideModelMetaLoaded: true,
		},
	}
	app.OpenSidePaneTab(tab)
	app.mu.Lock()
	app.StatusMessage = locales.SideChatOpened()
	app.mu.Unlock()
	// 新页签立刻进入跨启动基线：用户刚开就退出软件时也不能丢。
	if persisted {
		app.saveSidebarStateAsync()
	}
	return tab
}

// nextSideChatOrdinalLocked 返回新辅助 tab 的展示编号（最小可用正整数）。
// 调用方需持有 app.mu。编号只影响标题，tab 身份始终是 childSessionId。
func (app *ChatApp) nextSideChatOrdinalLocked() int {
	used := make(map[int]bool, len(app.SidePaneTabs))
	for _, t := range app.SidePaneTabs {
		if t == nil || t.Kind != SidePaneTabSideChat {
			continue
		}
		if data, _ := t.Data.(*SideChatTabData); data != nil && data.Ordinal > 0 {
			used[data.Ordinal] = true
		}
	}
	for i := 1; ; i++ {
		if !used[i] {
			return i
		}
	}
}

// sideChatTabData 取辅助对话 tab 的数据载荷。
func sideChatTabData(tab *SidePaneTab) *SideChatTabData {
	if tab == nil || tab.Kind != SidePaneTabSideChat {
		return nil
	}
	data, _ := tab.Data.(*SideChatTabData)
	return data
}

// sideChatTabDataBySession 返回展示指定 child 会话的 tab 数据（找不到返回 nil）。
func (app *ChatApp) sideChatTabDataBySession(childSessionID string) *SideChatTabData {
	return sideChatTabData(app.SideChatTabForSession(childSessionID))
}

// SideChatTabForSession 返回展示指定 child 会话的 tab（事件路由用）。
// 返回 nil 表示该会话不是当前窗口里的辅助对话（普通会话或已关闭的 tab）。
func (app *ChatApp) SideChatTabForSession(childSessionID string) *SidePaneTab {
	if childSessionID == "" {
		return nil
	}
	id := SidePaneTabSideChatID(childSessionID)
	app.mu.Lock()
	defer app.mu.Unlock()
	for _, t := range app.SidePaneTabs {
		if t != nil && t.ID == id {
			return t
		}
	}
	return nil
}

// SubmitSideChatPrompt 在指定辅助对话 tab 里发送一条消息。
//
// 与主对话共用 Service.Submit：内核按会话排队/起跑，所以主辅可以真正并行。
// 展示上只把本轮用户消息与流式回复追加到该 tab 的 Messages。
func (app *ChatApp) SubmitSideChatPrompt(tab *SidePaneTab, prompt string) {
	app.SubmitSideChatTurn(tab, prompt)
}

// SubmitSideChatTurn 发送一条辅助对话消息（支持携带输入卡上方的引用胶囊）。
func (app *ChatApp) SubmitSideChatTurn(tab *SidePaneTab, prompt string) {
	prompt = strings.TrimSpace(prompt)
	data := sideChatTabData(tab)
	if data == nil || app.Service == nil {
		return
	}
	if prompt == "" && len(dataQuotes(data)) == 0 && len(data.Attachments) == 0 {
		return
	}

	quotes := append([]SideChatQuote(nil), data.Quotes...)
	attachments := append([]*Attachment(nil), data.Attachments...)
	contentText, displayText := composeSideChatSubmission(quotes, prompt)

	// tab 内 ID 自增，与主会话的 nextMsgID 相互独立。
	data.nextMsgID++
	userMsg := &ChatMessageItem{
		ID:             data.nextMsgID,
		Role:           types.RoleUser,
		Text:           displayText,
		SideChatQuotes: quotes,
		Attachments:    attachments,
		Done:           true,
		CreatedAt:      time.Now(),
	}
	data.nextMsgID++
	assistMsg := &ChatMessageItem{
		ID:            data.nextMsgID,
		Role:          types.RoleAssistant,
		Done:          false,
		TurnStartedAt: time.Now(),
	}
	data.Messages = append(data.Messages, userMsg, assistMsg)
	data.Input = ""
	data.Quotes = nil
	data.Attachments = nil
	data.Streaming = true
	data.Error = ""

	// ClientRef 关联展示上下文；事件回调据此把增量路由到正确 tab。
	clientRef := app.nextClientRef()
	app.mu.Lock()
	if app.pendingSideChatByRef == nil {
		app.pendingSideChatByRef = make(map[string]*pendingSideChatTurn)
	}
	app.pendingSideChatByRef[clientRef] = &pendingSideChatTurn{
		tabs:      tab,
		data:      data,
		assistMsg: assistMsg,
	}
	app.mu.Unlock()

	_, err := app.Service.Submit(context.Background(), agentservice.Submission{
		SessionID:   data.SessionID,
		Content:     contentWithAttachments(contentText, attachments),
		DisplayText: displayText,
		Channel:     "desktop-side-chat",
		Delivery:    agentsession.DeliveryQueue,
		ClientRef:   clientRef,
	})
	if err != nil {
		data.Streaming = false
		data.Error = err.Error()
		app.mu.Lock()
		delete(app.pendingSideChatByRef, clientRef)
		app.mu.Unlock()
	}
	if app.Dispatcher != nil {
		app.Dispatcher(func() {})
	}
}

// ensureSideChatTurnPlaceholder 为非 SubmitSideChatTurn 发起但属于辅助对话的轮次
// （如子代理完成唤醒合成轮）在当前打开的侧栏页签里准备接收增量的占位 assistant。
// 页签未打开时什么都不做（正文已在内核落盘，重开时从 transcript 重建）。
func (app *ChatApp) ensureSideChatTurnPlaceholder(sessionID string) {
	tab := app.SideChatTabForSession(sessionID)
	data := sideChatTabData(tab)
	if data == nil || app.activeSideChatAssist(data) != nil {
		return
	}
	app.dispatchUI(func() {
		if data == nil || app.activeSideChatAssist(data) != nil {
			return
		}
		data.nextMsgID++
		assist := &ChatMessageItem{
			ID: data.nextMsgID, Role: types.RoleAssistant, Done: false, TurnStartedAt: time.Now(),
		}
		data.Messages = append(data.Messages, assist)
		data.Streaming = true
	})
}

// pendingSideChatTurn 是一条辅助对话提交的展示上下文。
type pendingSideChatTurn struct {
	tabs      *SidePaneTab
	data      *SideChatTabData
	assistMsg *ChatMessageItem
}

// CloseSideChatSession 关闭一个辅助对话：中断在跑轮次并回收授权与 runner。
//
// 不删除 child 会话记录（对齐原版：关闭 tab 只释放 runtime）。记录仍留在库里，
// 只是移出跨启动页签基线、不再自动恢复；父会话被物理删除时由 store 级联清理。
func (app *ChatApp) CloseSideChatSession(childSessionID string) {
	if childSessionID == "" {
		return
	}
	if app.Service != nil {
		app.Service.DropSession(childSessionID)
	}
	app.mu.Lock()
	removed := app.forgetSideChatTabLocked(childSessionID)
	revoke := app.RevokeSessionGrants
	release := app.ReleaseRunner
	app.mu.Unlock()

	if revoke != nil {
		revoke(childSessionID)
	}
	if release != nil {
		release(childSessionID)
	}
	if removed {
		app.saveSidebarStateAsync()
	}
}

// rememberSideChatTabLocked 把辅助对话页签写入跨启动基线。
// 返回 true 表示基线有变化（调用方需要在锁外落盘）。
func (app *ChatApp) rememberSideChatTabLocked(child *session.Session, ordinal int) bool {
	if child == nil || child.ID == "" || child.ParentSessionID == "" {
		return false
	}
	rec := persistedSideChatTab{
		ParentSessionID: child.ParentSessionID,
		ChildSessionID:  child.ID,
		Ordinal:         ordinal,
	}
	for i := range app.persistedSideChats {
		if app.persistedSideChats[i].ChildSessionID == child.ID {
			if app.persistedSideChats[i] == rec {
				return false
			}
			app.persistedSideChats[i] = rec
			return true
		}
	}
	app.persistedSideChats = append(app.persistedSideChats, rec)
	return true
}

// forgetSideChatTabLocked 从跨启动基线移除一个页签（关闭 tab 时）。
func (app *ChatApp) forgetSideChatTabLocked(childSessionID string) bool {
	if childSessionID == "" {
		return false
	}
	kept := app.persistedSideChats[:0]
	removed := false
	for _, rec := range app.persistedSideChats {
		if rec.ChildSessionID == childSessionID {
			removed = true
			continue
		}
		kept = append(kept, rec)
	}
	app.persistedSideChats = kept
	return removed
}

// forgetSideChatTabsForParentLocked 移除某个父会话名下的全部基线记录
// （父会话被物理删除时调用；store 已级联删掉 child 记录）。
func (app *ChatApp) forgetSideChatTabsForParentLocked(parentSessionID string) {
	if parentSessionID == "" {
		return
	}
	kept := app.persistedSideChats[:0]
	for _, rec := range app.persistedSideChats {
		if rec.ParentSessionID == parentSessionID {
			continue
		}
		kept = append(kept, rec)
	}
	app.persistedSideChats = kept
}

// restoreSideChatTabsLocked 为指定父会话重建跨启动的辅助对话页签。
//
// 消息以 child 会话历史为准，只取 ForkBoundaryCount 之后的新轮次
// （继承的父历史在侧栏里本来就不展示）。记录对应的 child 已不存在时
// 顺手从基线移除，避免每次切换会话都重复加载失败。
func (app *ChatApp) restoreSideChatTabsLocked(parentID string) []*SidePaneTab {
	if app.SessionStore == nil || parentID == "" || parentID == draftKeyNewTask {
		return nil
	}
	var tabs []*SidePaneTab
	kept := make([]persistedSideChatTab, 0, len(app.persistedSideChats))
	changed := false
	for _, rec := range app.persistedSideChats {
		if rec.ParentSessionID != parentID {
			kept = append(kept, rec)
			continue
		}
		child, err := app.SessionStore.LoadSession(rec.ChildSessionID)
		if err != nil || child == nil || !child.IsSideChat() {
			changed = true
			continue
		}
		boundary := child.ForkBoundaryCount
		if boundary < 0 || boundary > len(child.Messages) {
			changed = true
			continue
		}
		msgs := hydrateMessages(child.Messages[boundary:], hydrateOptions{})
		attachSideChatQuotesToHydrated(child.Messages[boundary:], msgs)
		// 重启后没有 runner 会继续推进这些历史轮次：把 hydrate 判定为
		// 「仍在跑」（尾部工具调用未闭合，通常是进程退出时的半轮）的轮次
		// 收口为已停止，避免侧栏永远显示「工作中」且无法结束。
		for _, m := range msgs {
			if m != nil && !m.Done {
				m.Done = true
				m.Failed = true
				m.Stopped = true
			}
		}
		ordinal := rec.Ordinal
		if ordinal <= 0 {
			ordinal = len(tabs) + 1
		}
		tabs = append(tabs, &SidePaneTab{
			ID:       SidePaneTabSideChatID(child.ID),
			Kind:     SidePaneTabSideChat,
			Title:    locales.SideChatTitle(ordinal),
			Subtitle: locales.SideChatSubtitle(),
			Closable: true,
			Data: &SideChatTabData{
				SessionID:           child.ID,
				ParentSessionID:     parentID,
				Ordinal:             ordinal,
				SideModelProviderID: child.ProviderID,
				SideModelID:         child.ModelID,
				SideReasoningLevel:  child.ReasoningLevel,
				SidePermissionMode:  child.PermissionMode,
				SideModelMetaLoaded: true,
				Messages:            msgs,
				// hydrateMessages 的默认 ID 分配是 1..len(msgs)，新消息必须接着它。
				nextMsgID: len(msgs),
			},
		})
		kept = append(kept, rec)
	}
	if changed {
		app.persistedSideChats = kept
	}
	return tabs
}

// sideChatSurfaceEntry 返回空面板启动页的「辅助对话」入口。
// 没有可继承的父会话时返回 false，入口不展示。
func (app *ChatApp) sideChatSurfaceEntry() (surfaceEntry, bool) {
	app.mu.Lock()
	parent := app.CurrentSession
	app.mu.Unlock()
	if parent == nil || parent.ID == "" || parent.IsSideChat() {
		return surfaceEntry{}, false
	}
	return surfaceEntry{
		Title: locales.SideChatMenuTitle(),
		Desc:  locales.SideChatMenuDesc(),
		Icon:  lucide.MessagesSquare(),
		Key:   "S",
		Open:  func() { app.OpenSideChatTab() },
	}, true
}

// applySideChatEvent 把内核事件路由到指定辅助对话 tab。
//
// 与主对话同一套事件语义，只是目标消息在 tab 自己的 Messages 里：
// 思考增量、工具卡、断流丢弃、引用角标与压缩提示都必须处理，否则侧栏会
// 一直停在「思考中」——模型先思考后回答时，reasoning.delta 才是第一段输出。
func (app *ChatApp) applySideChatEvent(tab *SidePaneTab, ev types.TurnEvent) {
	app.dispatchUI(func() {
		data := sideChatTabData(tab)
		if data == nil {
			return
		}
		assist := app.activeSideChatAssist(data)
		if assist == nil {
			return
		}
		switch ev.Kind {
		case types.EventText:
			var p types.DeltaPayload
			if err := ev.DecodePayload(&p); err == nil && p.Text != "" {
				appendTextDelta(assist, p.Text)
			}
		case types.EventReasoning:
			var p types.DeltaPayload
			if err := ev.DecodePayload(&p); err == nil && p.Text != "" {
				appendReasoningDelta(assist, p.Text)
			}
		case types.EventToolStart:
			var p types.ToolStartPayload
			if err := ev.DecodePayload(&p); err == nil {
				upsertToolStart(assist, p.CallID, p.Name, p.Input)
				rebuildDerived(assist)
			}
		case types.EventProviderToolStart:
			var p types.ProviderToolPayload
			if err := ev.DecodePayload(&p); err == nil && p.ID != "" {
				upsertProviderToolPart(assist, p.ID, p.Name, p.Input, p.Output, p.Done)
			}
		case types.EventToolEnd:
			var p types.ToolEndPayload
			if err := ev.DecodePayload(&p); err == nil {
				if p.Name != "" || p.Output != "" || p.Err != "" {
					upsertToolEnd(assist, p.CallID, p.Name, p.Output, p.Err != "")
				}
				setToolArtifacts(assist, p.CallID, p.Artifacts)
				rebuildDerived(assist)
			}
		case types.EventStreamDiscarded:
			// 断流恢复：新流会从头吐，先撕掉已画出的半截输出。
			var p types.StreamDiscardedPayload
			if err := ev.DecodePayload(&p); err == nil {
				discardTurnTail(assist, p.DiscardedTextChars, p.DiscardedReasoningChars)
			}
		case types.EventCitations:
			var p types.CitationsPayload
			if err := ev.DecodePayload(&p); err == nil && len(p.Citations) > 0 {
				attachCitationsToTailText(assist, p.Citations)
			}
		case types.EventMemoryRecalled:
			var p types.MemoryRecalledPayload
			if err := ev.DecodePayload(&p); err == nil && len(p.Items) > 0 {
				appendMemoryRecall(assist, p.Items)
			}
		case types.EventContextCompacted:
			var p types.ContextCompactedPayload
			if err := ev.DecodePayload(&p); err == nil {
				text := compactionNoticeText(CompactionNoticeInfo{
					Trigger:    p.Trigger,
					PreTokens:  p.PreTokens,
					PostTokens: p.PostTokens,
				})
				app.insertSideChatCompactionNoticeLocked(data, assist, text)
			}
		}
	})
}

// insertSideChatCompactionNoticeLocked 把压缩提示插到活跃 assistant 之前。
//
// 与主对话同一口径：压缩是为本轮后续请求腾上下文，提示应出现在这一轮
// 回答之上，而不是被压到正在生成的内容下面。调用方在 UI 线程内。
func (app *ChatApp) insertSideChatCompactionNoticeLocked(data *SideChatTabData, assist *ChatMessageItem, text string) {
	if data == nil || text == "" {
		return
	}
	data.nextMsgID++
	notice := &ChatMessageItem{
		ID:     data.nextMsgID,
		Role:   types.RoleSystem,
		Notice: text,
		Done:   true,
	}
	at := len(data.Messages)
	for i, m := range data.Messages {
		if m == assist {
			at = i
			break
		}
	}
	data.Messages = append(data.Messages, nil)
	copy(data.Messages[at+1:], data.Messages[at:])
	data.Messages[at] = notice
}

// activeSideChatAssist 返回该 tab 最后一条仍在接收增量的 assistant 消息。
// 调用方需在 UI 线程且已确认 data 非空。
func (app *ChatApp) activeSideChatAssist(data *SideChatTabData) *ChatMessageItem {
	for i := len(data.Messages) - 1; i >= 0; i-- {
		m := data.Messages[i]
		if m == nil {
			continue
		}
		if m.Role == types.RoleAssistant && !m.Done {
			return m
		}
		if m.Role == types.RoleAssistant {
			// 最后一条 assistant 已完成：说明这一轮已经收尾，不再接受增量。
			return nil
		}
	}
	return nil
}

// finishSideChatTurn 收尾一条辅助对话轮次：定稿消息、记录错误、清运行态。
func (app *ChatApp) finishSideChatTurn(turn *pendingSideChatTurn, done agentservice.TurnDone) {
	if turn == nil || turn.data == nil {
		return
	}
	apply := func() {
		data := turn.data
		data.Streaming = false
		if turn.assistMsg != nil {
			turn.assistMsg.Done = true
			// 思考片段的流式生命周期必须显式结束：思考卡按片段自身的
			// Streaming 决定「正在思考」扫光与耗时文案。
			finishStreamingReasoning(turn.assistMsg)
			if !turn.assistMsg.TurnStartedAt.IsZero() {
				turn.assistMsg.TurnDurationMs = time.Since(turn.assistMsg.TurnStartedAt)
			}
			// 内核已把完整轮次写进 child 会话历史：正文以历史为准。
			// 定位本轮起点用 TurnStartMessageID（中断轮末尾的 InterruptNotice
			// 也是 user 角色，按「最后一条 user」会定位到中断标记上）。
			history := done.HistoryAfter
			turnStart := sideChatTurnStartIndex(done)
			final := ""
			if turnStart >= 0 {
				final = lastAssistantTurnText(history, turnStart)
			} else {
				final = sideChatTurnText(history)
			}
			// 非流式供应商或事件漏收时 Parts 为空：用历史一次性重建（含工具卡）。
			// 已有 Parts 时只校准最后一段正文，绝不直接写 Text——Text 是
			// Parts 的派生缓存，下一帧 rebuildDerived 会把直写覆盖回去。
			if len(turn.assistMsg.Parts) == 0 && turnStart >= 0 {
				syncTurnPartsFromHistory(turn.assistMsg, history, turnStart)
			}
			if len(turn.assistMsg.Parts) == 0 {
				if final != "" {
					turn.assistMsg.Text = final
				}
			} else if idx := lastTextPartIndex(turn.assistMsg); idx >= 0 && final != "" {
				turn.assistMsg.Parts[idx].Text = final
				rebuildDerived(turn.assistMsg)
			}
			// 与主对话同一口径：模型直出图片挂在消息上，历史里取回后内联渲染。
			// 只取本轮（最后一条 user 之后），否则会把父会话的历史图片挂到这条回复上。
			syncGeneratedImagesFromHistory(turn.assistMsg, history, turnStart)
			if done.Err != nil {
				turn.assistMsg.Failed = true
				turn.assistMsg.Stopped = agentsession.IsInterruptError(done.Err)
			}
		}
		if done.Err != nil {
			data.Error = done.Err.Error()
		}
	}
	if app.Dispatcher != nil {
		app.Dispatcher(apply)
	} else {
		apply()
	}
}

// sideChatTurnStartIndex 返回本轮用户提问在 done.HistoryAfter 里的下标；
// 定位不到时返回 -1。
//
// 优先用内核给的 TurnStartMessageID：中断轮会在末尾追加一条 user 角色的
// InterruptNotice，按「最后一条真实 user」会把本轮起点算到中断标记上，
// 结果是正文/图片提取范围为空。
func sideChatTurnStartIndex(done agentservice.TurnDone) int {
	history := done.HistoryAfter
	if id := done.TurnStartMessageID; id != "" {
		for i := range history {
			if history[i].ID == id {
				return i
			}
		}
	}
	if idx := lastRealUserMessageIndex(history); idx >= 0 {
		return idx
	}
	return -1
}

// sideChatTurnText 从会话历史尾部取最后一段 assistant 正文。
func sideChatTurnText(history []types.ModelMessage) string {
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.Role != types.RoleAssistant {
			continue
		}
		if text := m.Content.PlainText(); text != "" {
			return text
		}
	}
	return ""
}
