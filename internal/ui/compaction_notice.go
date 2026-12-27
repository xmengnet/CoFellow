package ui

import (
	"liyp.cc/cofellow/internal/core/types"
	sessionstore "liyp.cc/cofellow/internal/session"
)

// AppendCompactionNoticeFor 在对话流里插入一条「上下文已压缩」分隔提示。
//
// 为什么必须显示：压缩后模型看到的上下文变短，但 UI 仍保留完整历史。
// 如果不提示，用户会疑惑「为什么它不记得刚才的内容」，甚至以为数据丢了。
//
// 多会话并行：只写入事件所属会话；用户切到别的会话时不能串台。
// 会话不在当前显示时先缓存，切回时由 hydrate 之后补上（见 pendingCompactionNotices）。
func (app *ChatApp) AppendCompactionNoticeFor(sessionID string, p types.ContextCompactedPayload) {
	text := compactionNoticeText(CompactionNoticeInfo{
		Trigger:    p.Trigger,
		PreTokens:  p.PreTokens,
		PostTokens: p.PostTokens,
	})

	app.dispatchUI(func() {
		app.mu.Lock()
		defer app.mu.Unlock()

		// 事件属于其它会话（包括「新任务」草稿态）：先存起来，等切回时由
		// drainPendingCompactionNotices 补显示。
		//
		// 草稿态 CurrentSession 为 nil，不能当作「就是当前会话」：
		// 后台会话压缩时用户正停在新任务页，提示会插进一片空白的新对话。
		if sessionID != "" && (app.CurrentSession == nil || app.CurrentSession.ID != sessionID) {
			if app.pendingCompactionNotices == nil {
				app.pendingCompactionNotices = make(map[string][]string)
			}
			// 去重：context.compacting 的终态已经缓存过同一句提示。
			for _, existing := range app.pendingCompactionNotices[sessionID] {
				if existing == text {
					return
				}
			}
			app.pendingCompactionNotices[sessionID] = append(app.pendingCompactionNotices[sessionID], text)
			return
		}
		// 去重：context.compacting completed 已经原地更新过同一条提示，
		// 兼容事件 context.compacted 不能再插一条重复行。
		for _, m := range app.Messages {
			if m != nil && m.Notice == text && m.NoticeStatus == string(types.ContextCompactingCompleted) {
				return
			}
		}
		app.appendCompactionNoticeLocked(text)
	})
}

// AppendCompactingNoticeFor 处理压缩生命周期事件（context.compacting）。
//
// started 立即插入一条「正在压缩上下文…」分隔行（带 spinner），
// completed/failed/skipped 按 operationId 原地替换，避免同一操作堆出多行。
// 会话不在当前显示时只缓存终态，切回时由 drainPendingCompactionNotices 补显示。
func (app *ChatApp) AppendCompactingNoticeFor(sessionID string, p types.ContextCompactingPayload) {
	app.dispatchUI(func() {
		app.mu.Lock()
		defer app.mu.Unlock()

		if sessionID != "" && (app.CurrentSession == nil || app.CurrentSession.ID != sessionID) {
			// started 不缓存：切回时压缩可能已完成，补一条「正在压缩」会误导。
			if p.Status != types.ContextCompactingStarted && p.Status != types.ContextCompactingRetrying {
				if app.pendingCompactionNotices == nil {
					app.pendingCompactionNotices = make(map[string][]string)
				}
				app.pendingCompactionNotices[sessionID] = append(app.pendingCompactionNotices[sessionID], compactingNoticeText(p))
			}
			return
		}

		switch p.Status {
		case types.ContextCompactingStarted, types.ContextCompactingRetrying:
			app.nextMsgID++
			item := &ChatMessageItem{
				ID:           app.nextMsgID,
				Role:         types.RoleSystem,
				Notice:       compactingNoticeText(p),
				NoticeStatus: string(p.Status),
				Done:         false,
			}
			if app.compactingNotices == nil {
				app.compactingNotices = make(map[string]*ChatMessageItem)
			}
			app.compactingNotices[p.OperationID] = item
			if idx := app.indexOfActiveAssistLocked(); idx >= 0 {
				app.insertMessageAtLocked(idx, item)
			} else {
				app.Messages = append(app.Messages, item)
			}
			app.ListState.FollowEnd = true
			app.ListState.ScrollToEnd()
		default:
			item := app.compactingNotices[p.OperationID]
			if item == nil {
				// 没有 started（例如切回会话后只收到终态）：直接追加终态行。
				app.nextMsgID++
				item = &ChatMessageItem{ID: app.nextMsgID, Role: types.RoleSystem}
				app.Messages = append(app.Messages, item)
			}
			item.Notice = compactingNoticeText(p)
			item.NoticeStatus = string(p.Status)
			item.Done = true
			delete(app.compactingNotices, p.OperationID)
		}
	})
}

// renderPersistedCompactionNoticeLocked 在冷加载/切回会话时，从持久化的
// CompactBoundary 补一条「已压缩」分隔行。
//
// 压缩提示以前只在事件到达时插入，重载后消失；边界本身已落盘，
// 按 CoverToID 定位插到保留段之前即可。调用方需持有 app.mu。
func (app *ChatApp) renderPersistedCompactionNoticeLocked(sess *sessionstore.Session) {
	if sess == nil || sess.CompactBoundary == nil || sess.CompactBoundary.Summary == "" {
		return
	}
	b := sess.CompactBoundary
	text := compactionNoticeText(CompactionNoticeInfo{
		Trigger:    b.Trigger,
		PreTokens:  b.PreTokens,
		PostTokens: b.PostTokens,
	})
	// 插到被覆盖区间最后一条消息之后（保留段之前）。
	// 找不到锚点就不插：边界可能已被截断/分支失效，追加到末尾会把
	// 「这里压缩过」标到错误的位置，也会干扰编辑/重试对最后一条消息的定位。
	insertAt := -1
	if b.CoverToID != "" {
		for i, m := range app.Messages {
			if m != nil && m.SourceID == b.CoverToID {
				insertAt = i + 1
				break
			}
		}
	}
	if insertAt < 0 {
		return
	}
	// 去重：同一文本的提示已经在对话流里（例如刚收到事件又切回会话）。
	// 不能只看 insertAt 前一条：实时提示可能插在活跃 assistant 之前，
	// 与边界锚点之间还隔着别的消息。
	for _, m := range app.Messages {
		if m != nil && m.Notice == text {
			return
		}
	}
	app.nextMsgID++
	item := &ChatMessageItem{
		ID:           app.nextMsgID,
		Role:         types.RoleSystem,
		Notice:       text,
		NoticeStatus: string(types.ContextCompactingCompleted),
		Done:         true,
	}
	app.insertMessageAtLocked(insertAt, item)
}

func (app *ChatApp) appendCompactionNoticeLocked(text string) {
	app.nextMsgID++
	item := &ChatMessageItem{
		ID:     app.nextMsgID,
		Role:   types.RoleSystem,
		Notice: text,
		Done:   true,
	}
	// 压缩提示是「这里少了一段」的标记，必须紧跟它实际发生的位置。
	//
	// 自动压缩发生在**本轮流式进行中**：此刻 app.Messages 末尾是本轮的 assistant
	// 占位，直接 append 会把提示压到这条正在生成的回答**下面**，用户看到的是
	// 「回答先出来、压缩提示后出来」，与真实发生顺序相反（用户报的「压缩顺序不对」）。
	//
	// 因此插到当前活跃 assistant 消息之前——压缩是在为这一轮的后续请求腾上下文，
	// 提示应当出现在这一轮回答之上。找不到活跃消息（空闲时的手动 /compact）才
	// 退回末尾追加。
	if idx := app.indexOfActiveAssistLocked(); idx >= 0 {
		app.insertMessageAtLocked(idx, item)
	} else {
		app.Messages = append(app.Messages, item)
	}
	// 压缩提示要落到视口内，不能被视口外。
	app.ListState.FollowEnd = true
	app.ListState.ScrollToEnd()
}

// indexOfActiveAssistLocked 返回当前会话活跃 assistant 消息在 app.Messages 里的下标；
// 没有活跃消息时返回 -1。调用方需持有 app.mu。
func (app *ChatApp) indexOfActiveAssistLocked() int {
	if app.CurrentSession == nil {
		return -1
	}
	live := app.activeAssistFor(app.CurrentSession.ID)
	if live == nil {
		return -1
	}
	for i, m := range app.Messages {
		if m == live {
			return i
		}
	}
	return -1
}

// insertMessageAtLocked 把 msg 插到 app.Messages[idx] 之前。idx 越界时追加到末尾。
// 调用方需持有 app.mu。
func (app *ChatApp) insertMessageAtLocked(idx int, msg *ChatMessageItem) {
	if msg == nil {
		return
	}
	if idx < 0 || idx > len(app.Messages) {
		app.Messages = append(app.Messages, msg)
		return
	}
	app.Messages = append(app.Messages, nil)
	copy(app.Messages[idx+1:], app.Messages[idx:])
	app.Messages[idx] = msg
}

// drainPendingCompactionNotices 在切回某会话后补显示它错过的压缩提示。
// 调用方需持有 app.mu（与 activateSessionLocked 同一把锁）。
func (app *ChatApp) drainPendingCompactionNotices(sessionID string) {
	if app.pendingCompactionNotices == nil {
		return
	}
	texts := app.pendingCompactionNotices[sessionID]
	if len(texts) == 0 {
		return
	}
	delete(app.pendingCompactionNotices, sessionID)
	for _, text := range texts {
		app.appendCompactionNoticeLocked(text)
	}
}
