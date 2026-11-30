package ui

// QueuedPrompt 是流式期间用户继续输入产生的待发送消息（**纯展示**）。
// 真正的排队与自动续发由内核 service 持有（kernel-ui-decoupling-spec.md §10.3）；
// 这里只维护队列展示行，起跑时按 ClientRef 移除、用户删除时同步取消内核排队。
// 附件在入队前已经展开（@ 提及已读取），避免出队时再次解析或重复读盘。
type QueuedPrompt struct {
	ID          int
	Text        string
	Attachments []*Attachment
	// ClientRef 关联内核提交（service.Submission.ClientRef）。
	ClientRef string
}

// enqueuePromptLocked 把消息加入当前会话的队列展示。调用方需持有 app.mu。
func (app *ChatApp) enqueuePromptLocked(clientRef, prompt string, attachments []*Attachment) {
	if app.QueuedPrompts == nil {
		app.QueuedPrompts = make(map[string][]QueuedPrompt)
	}
	key := app.currentDraftKeyLocked()
	app.nextQueueID++
	app.QueuedPrompts[key] = append(app.QueuedPrompts[key], QueuedPrompt{
		ID:          app.nextQueueID,
		Text:        prompt,
		Attachments: append([]*Attachment(nil), attachments...),
		ClientRef:   clientRef,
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

// RemoveQueuedPrompt 删除当前会话队列中的指定项（展示行 + 内核排队一起删）。
func (app *ChatApp) RemoveQueuedPrompt(id int) {
	app.mu.Lock()
	key := app.currentDraftKeyLocked()
	list := app.QueuedPrompts[key]
	var removedRef string
	out := list[:0]
	for _, item := range list {
		if item.ID != id {
			out = append(out, item)
		} else {
			removedRef = item.ClientRef
		}
	}
	if len(out) == 0 {
		delete(app.QueuedPrompts, key)
	} else {
		app.QueuedPrompts[key] = out
	}
	app.mu.Unlock()
	if removedRef != "" && app.Service != nil {
		app.Service.CancelQueued(removedRef)
	}
}

// takeQueuedForCurrent 取出当前会话队列展示行的队首。
// 续发语义已由内核 service 负责；本方法只操作展示行（测试与展示用）。
func (app *ChatApp) takeQueuedForCurrent() (QueuedPrompt, bool) {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.popQueuedLocked(app.currentDraftKeyLocked())
}

// popQueuedLocked 弹出指定会话队首展示行。调用方需持有 app.mu。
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
