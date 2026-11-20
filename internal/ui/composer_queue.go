package ui

// QueuedPrompt 是流式期间用户继续输入产生的待发送消息。
// 附件在入队前已经展开（@ 提及已读取），避免出队时再次解析或重复读盘。
type QueuedPrompt struct {
	ID          int
	Text        string
	Attachments []*Attachment
}

// enqueuePromptLocked 把消息加入当前会话的发送队列。调用方需持有 app.mu。
func (app *ChatApp) enqueuePromptLocked(prompt string, attachments []*Attachment) {
	if app.QueuedPrompts == nil {
		app.QueuedPrompts = make(map[string][]QueuedPrompt)
	}
	key := app.currentDraftKeyLocked()
	app.nextQueueID++
	app.QueuedPrompts[key] = append(app.QueuedPrompts[key], QueuedPrompt{
		ID:          app.nextQueueID,
		Text:        prompt,
		Attachments: append([]*Attachment(nil), attachments...),
	})
	app.StatusMessage = "已加入队列，将在本轮结束后发送"
}

// queuedForCurrentLocked 返回当前会话的队列快照。调用方需持有 app.mu。
func (app *ChatApp) queuedForCurrentLocked() []QueuedPrompt {
	if app.QueuedPrompts == nil {
		return nil
	}
	return app.QueuedPrompts[app.currentDraftKeyLocked()]
}

// RemoveQueuedPrompt 删除当前会话队列中的指定项。
func (app *ChatApp) RemoveQueuedPrompt(id int) {
	app.mu.Lock()
	defer app.mu.Unlock()
	key := app.currentDraftKeyLocked()
	list := app.QueuedPrompts[key]
	out := list[:0]
	for _, item := range list {
		if item.ID != id {
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		delete(app.QueuedPrompts, key)
	} else {
		app.QueuedPrompts[key] = out
	}
}

// takeQueuedIfCurrent 在会话 key 仍匹配时取出队首。
// 用户切到别的会话时保留队列，等回到该会话再续发。
//
// 判定按**该会话**是否在跑：每会话一个 TurnRunner，不同会话互不影响。
func (app *ChatApp) takeQueuedIfCurrent(key string) (QueuedPrompt, bool) {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.isSessionRunningLocked(key) || app.currentDraftKeyLocked() != key {
		return QueuedPrompt{}, false
	}
	return app.popQueuedLocked(key)
}

// takeQueuedForCurrent 取出当前会话队首（不要求等于某个历史 key）。
// 本轮结束时若用户已切走，用它续发新会话自己排队的消息。
func (app *ChatApp) takeQueuedForCurrent() (QueuedPrompt, bool) {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.isStreamingLocked() {
		return QueuedPrompt{}, false
	}
	return app.popQueuedLocked(app.currentDraftKeyLocked())
}

// popQueuedLocked 弹出指定会话队首。调用方需持有 app.mu。
func (app *ChatApp) popQueuedLocked(key string) (QueuedPrompt, bool) {
	list := app.QueuedPrompts[key]
	if len(list) == 0 {
		delete(app.QueuedPrompts, key)
		return QueuedPrompt{}, false
	}
	item := list[0]
	if len(list) == 1 {
		delete(app.QueuedPrompts, key)
	} else {
		app.QueuedPrompts[key] = list[1:]
	}
	return item, true
}

// drainQueueForCurrent 在切回某会话时自动续发队首；由 UI 事件（非持锁路径）调用。
func (app *ChatApp) drainQueueForCurrent() {
	app.mu.Lock()
	key := app.currentDraftKeyLocked()
	app.mu.Unlock()
	if item, ok := app.takeQueuedIfCurrent(key); ok {
		app.submitQueuedPrompt(item)
	}
}

// submitQueuedPrompt 复用与 Composer 相同的提交入口，但不清空底部草稿。
func (app *ChatApp) submitQueuedPrompt(item QueuedPrompt) {
	app.submitContent(contentWithAttachments(item.Text, item.Attachments), item.Text, item.Attachments, false)
}
