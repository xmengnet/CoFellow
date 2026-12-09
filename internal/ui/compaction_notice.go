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
