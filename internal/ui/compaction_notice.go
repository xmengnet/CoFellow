package ui

import "liyp.cc/cofellow/internal/core/types"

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
			app.pendingCompactionNotices[sessionID] = append(app.pendingCompactionNotices[sessionID], text)
			return
		}
		app.appendCompactionNoticeLocked(text)
	})
}

func (app *ChatApp) appendCompactionNoticeLocked(text string) {
	app.nextMsgID++
	app.Messages = append(app.Messages, &ChatMessageItem{
		ID:     app.nextMsgID,
		Role:   types.RoleSystem,
		Notice: text,
		Done:   true,
	})
	// 压缩提示是「这里少了一段」的标记，必须让用户看到，不能落在视口外。
	app.ListState.FollowEnd = true
	app.ListState.ScrollToEnd()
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
