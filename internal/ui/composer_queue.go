package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// QueuedPrompt 是流式期间用户继续输入产生的待发送消息。
// 真正的排队与自动续发由内核 service 持有（kernel-ui-decoupling-spec.md §10.3）；
// 这里维护展示行与 ClientRef 映射，起跑时按 ClientRef 移除、用户删除时同步取消内核排队。
// 附件在入队前已经展开（@ 提及已读取），避免出队时再次解析或重复读盘。
type QueuedPrompt struct {
	ID          int
	Text        string
	Attachments []*Attachment
	// ClientRef 关联内核提交（service.Submission.ClientRef）。
	ClientRef string
}

// QueueEditState 是排队消息原位编辑的临时状态（只属于当前窗口，不落盘）。
// 目标项仍在 QueuedPrompts 与内核队列里，只是被冻结；提交时原地替换正文。
type QueueEditState struct {
	SessionKey         string
	ItemID             int
	ClientRef          string
	StashedInput       string
	StashedAttachments []*Attachment
}

// queueEditRestore 是编辑失效（目标已起跑/被删除）时延迟恢复的原草稿。
type queueEditRestore struct {
	SessionKey  string
	Input       string
	Attachments []*Attachment
}

// queueDragValue 是队列行拖拽排序的载荷（按展示行 ID 定位，不按文本猜）。
type queueDragValue struct {
	ID        int
	ClientRef string
}

// enqueuePromptLocked 把消息加入指定会话的队列展示。调用方需持有 app.mu。
//
// key 必须是**提交目标会话**而不是调用瞬间的「当前会话」：两者在正常路径上
// 相同，但展示行一旦挂错会话就会出现在用户眼前完全无关的对话里。
// sessionID 为空表示当前会话（兼容无会话路由的调用）。
func (app *ChatApp) enqueuePromptLocked(sessionID, clientRef, prompt string, attachments []*Attachment) {
	if app.QueuedPrompts == nil {
		app.QueuedPrompts = make(map[string][]QueuedPrompt)
	}
	key := sessionID
	if key == "" {
		key = app.currentDraftKeyLocked()
	}
	app.nextQueueID++
	app.QueuedPrompts[key] = append(app.QueuedPrompts[key], QueuedPrompt{
		ID:          app.nextQueueID,
		Text:        prompt,
		Attachments: append([]*Attachment(nil), attachments...),
		ClientRef:   clientRef,
	})
	app.StatusMessage = locales.ComposerQueueAdded()
}

// queuedForCurrentLocked 返回当前会话的队列快照。调用方需持有 app.mu。
func (app *ChatApp) queuedForCurrentLocked() []QueuedPrompt {
	if app.QueuedPrompts == nil {
		return nil
	}
	return app.QueuedPrompts[app.currentDraftKeyLocked()]
}

// queueEditForCurrentLocked 返回当前会话正在编辑的排队项；其他会话的编辑态不干扰本帧。
// 调用方需持有 app.mu。
func (app *ChatApp) queueEditForCurrentLocked() *QueueEditState {
	if app.QueueEdit == nil {
		return nil
	}
	if app.QueueEdit.SessionKey != app.currentDraftKeyLocked() {
		return nil
	}
	return app.QueueEdit
}

// RemoveQueuedPrompt 删除当前会话队列中的指定项（展示行 + 内核排队一起删）。
func (app *ChatApp) RemoveQueuedPrompt(id int) bool {
	app.mu.Lock()
	key := app.currentDraftKeyLocked()
	list := app.QueuedPrompts[key]
	var item QueuedPrompt
	found := false
	for _, q := range list {
		if q.ID == id {
			item, found = q, true
			break
		}
	}
	if !found {
		app.mu.Unlock()
		return false
	}
	if app.QueueEdit != nil && app.QueueEdit.ItemID == item.ID {
		app.mu.Unlock()
		app.toast(feedback.ToastWarning, locales.ComposerQueueCancelEditFirst(), locales.ComposerQueueCannotDeleteEditing())
		return false
	}
	// 冻结项不能删除；先问内核，避免本地删掉一条仍被锁住的项。
	if item.ClientRef != "" && app.Service != nil && app.Service.QueueHeld(item.ClientRef) {
		app.mu.Unlock()
		app.toast(feedback.ToastWarning, locales.ComposerQueueMessageEditing(), locales.ComposerQueueCancelBeforeDelete())
		return false
	}
	app.removeQueuedByIDLocked(key, id)
	app.StatusMessage = locales.ComposerQueueRemoved()
	app.mu.Unlock()

	if item.ClientRef != "" && app.Service != nil {
		_ = app.Service.CancelQueued(item.ClientRef)
	}
	// 暂停横幅依赖「还有排队项」才渲染；删掉最后一条后若仍保留暂停位，
	// 下一次排队会静默停住且界面没有恢复入口，因此这里顺手恢复。
	app.mu.Lock()
	empty := len(app.queuedForCurrentLocked()) == 0
	app.mu.Unlock()
	if empty && app.QueuePaused() {
		app.ResumeQueue()
	}
	app.dispatchUI(func() {})
	return true
}

// removeQueuedByIDLocked 按展示行 ID 移除一条队列项。调用方需持有 app.mu。
func (app *ChatApp) removeQueuedByIDLocked(key string, id int) {
	list := app.QueuedPrompts[key]
	out := list[:0]
	for _, item := range list {
		if item.ID != id {
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		delete(app.QueuedPrompts, key)
		return
	}
	app.QueuedPrompts[key] = out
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

// SendQueuedNow 立即发送一条排队消息：内核把它提到队首并打断当前轮。
func (app *ChatApp) SendQueuedNow(id int) bool {
	app.mu.Lock()
	key := app.currentDraftKeyLocked()
	var item QueuedPrompt
	found := false
	for _, q := range app.QueuedPrompts[key] {
		if q.ID == id {
			item, found = q, true
			break
		}
	}
	if !found {
		app.mu.Unlock()
		return false
	}
	if app.QueueEdit != nil && app.QueueEdit.ItemID == item.ID {
		app.mu.Unlock()
		return false
	}
	app.mu.Unlock()

	if item.ClientRef == "" || app.Service == nil {
		app.mu.Lock()
		app.StatusMessage = locales.ComposerQueueSendNowRequested()
		app.mu.Unlock()
		app.dispatchUI(func() {})
		return true
	}
	if !app.Service.SendQueuedNow(item.ClientRef) {
		app.mu.Lock()
		app.StatusMessage = locales.ComposerQueueStartedOrRemoved()
		app.mu.Unlock()
		app.dispatchUI(func() {})
		return false
	}
	app.mu.Lock()
	app.StatusMessage = locales.ComposerQueueStoppingToSend()
	app.mu.Unlock()
	app.dispatchUI(func() {})
	return true
}

// EditQueuedPrompt 进入排队消息原位编辑：冻结内核队列项，把正文与附件载入
// 底部输入框，并暂存当前草稿。取消或提交后恢复草稿。
func (app *ChatApp) EditQueuedPrompt(id int) bool {
	app.mu.Lock()
	key := app.currentDraftKeyLocked()
	var item QueuedPrompt
	found := false
	for _, q := range app.QueuedPrompts[key] {
		if q.ID == id {
			item, found = q, true
			break
		}
	}
	if !found {
		app.mu.Unlock()
		return false
	}
	if app.QueueEdit != nil {
		same := app.QueueEdit.ItemID == item.ID
		app.mu.Unlock()
		if !same {
			app.toast(feedback.ToastWarning, locales.ComposerQueueAlreadyEditing(), locales.ComposerQueueCancelCurrentEdit())
		}
		return same
	}
	app.mu.Unlock()

	if item.ClientRef != "" && app.Service != nil {
		if !app.Service.HoldQueued(item.ClientRef) {
			app.mu.Lock()
			app.removeQueuedByIDLocked(key, id)
			app.StatusMessage = locales.ComposerQueueCannotEditStarted()
			app.mu.Unlock()
			app.dispatchUI(func() {})
			return false
		}
	}

	app.mu.Lock()
	app.QueueEdit = &QueueEditState{
		SessionKey:         key,
		ItemID:             item.ID,
		ClientRef:          item.ClientRef,
		StashedInput:       app.Input,
		StashedAttachments: append([]*Attachment(nil), app.PendingAttachments...),
	}
	app.Input = item.Text
	app.PendingAttachments = append([]*Attachment(nil), item.Attachments...)
	app.pendingCaret = len([]rune(item.Text))
	app.pendingCaretSet = true
	app.StatusMessage = locales.ComposerQueueEditing()
	app.mu.Unlock()
	app.dispatchUI(func() {})
	return true
}

// CancelQueueEdit 退出原位编辑：恢复进入编辑前的草稿，并解除内核冻结。
func (app *ChatApp) CancelQueueEdit() {
	app.mu.Lock()
	edit := app.QueueEdit
	if edit == nil {
		app.mu.Unlock()
		return
	}
	app.QueueEdit = nil
	if app.currentDraftKeyLocked() == edit.SessionKey {
		app.Input = edit.StashedInput
		app.PendingAttachments = append([]*Attachment(nil), edit.StashedAttachments...)
		app.pendingCaret = len([]rune(app.Input))
		app.pendingCaretSet = true
	}
	app.StatusMessage = locales.ComposerQueueEditCancelled()
	app.mu.Unlock()

	if edit.ClientRef != "" && app.Service != nil {
		if !app.Service.ReleaseQueued(edit.ClientRef) {
			app.mu.Lock()
			app.StatusMessage = locales.ComposerQueueOriginalStarted()
			app.mu.Unlock()
		}
	}
	app.dispatchUI(func() {})
}

// trySubmitQueueEdit 在发送路径拦截「正在编辑排队消息」。
// 返回 true 表示这次提交已按原位替换处理；false 表示继续走普通发送。
//
// 目标已失效（被提升/删除）时，清掉编辑态并返回 false，让当前正文作为
// 新消息发送——与原版 composer-edit-mode 的 invalid 语义一致。
func (app *ChatApp) trySubmitQueueEdit(content types.ModelMessageContent, displayText string, attachments []*Attachment) bool {
	app.mu.Lock()
	edit := app.queueEditForCurrentLocked()
	if edit == nil {
		app.mu.Unlock()
		return false
	}
	stash := &queueEditRestore{
		SessionKey:  edit.SessionKey,
		Input:       edit.StashedInput,
		Attachments: append([]*Attachment(nil), edit.StashedAttachments...),
	}
	// 附件先写进展示上下文：EditQueued 会同步解除冻结并可能立即起跑，
	// OnStarted 必须在同一个锁序里看到新的附件列表。
	if pt := app.pendingByRef[edit.ClientRef]; pt != nil {
		pt.attachments = append([]*Attachment(nil), attachments...)
	}
	app.mu.Unlock()

	ok := true
	if edit.ClientRef != "" && app.Service != nil {
		ok = app.Service.EditQueued(edit.ClientRef, content, displayText)
	}
	if !ok {
		app.mu.Lock()
		app.QueueEdit = nil
		app.pendingQueueEditRestore = stash
		app.mu.Unlock()
		return false
	}

	app.mu.Lock()
	app.QueueEdit = nil
	if list := app.QueuedPrompts[edit.SessionKey]; len(list) > 0 {
		for i := range list {
			if list[i].ID == edit.ItemID {
				list[i].Text = displayText
				list[i].Attachments = append([]*Attachment(nil), attachments...)
			}
		}
	}
	// 发送语义：清空当前会话草稿，然后恢复进入编辑前的草稿。
	if app.InputDrafts != nil {
		delete(app.InputDrafts, edit.SessionKey)
		delete(app.InputDrafts, draftKeyNewTask)
	}
	if app.AttachmentDrafts != nil {
		delete(app.AttachmentDrafts, edit.SessionKey)
		delete(app.AttachmentDrafts, draftKeyNewTask)
	}
	app.Input = ""
	app.PendingAttachments = nil
	if app.currentDraftKeyLocked() == edit.SessionKey {
		app.Input = edit.StashedInput
		app.PendingAttachments = append([]*Attachment(nil), edit.StashedAttachments...)
		app.pendingCaret = len([]rune(app.Input))
		app.pendingCaretSet = true
	}
	app.StatusMessage = locales.ComposerQueueUpdated()
	app.mu.Unlock()

	app.saveSidebarState()
	app.dispatchUI(func() {})
	return true
}

// restorePendingQueueEdit 在编辑目标失效、正文按新消息发送后恢复原草稿。
func (app *ChatApp) restorePendingQueueEdit() {
	app.mu.Lock()
	stash := app.pendingQueueEditRestore
	app.pendingQueueEditRestore = nil
	if stash != nil && app.currentDraftKeyLocked() == stash.SessionKey {
		app.Input = stash.Input
		app.PendingAttachments = append([]*Attachment(nil), stash.Attachments...)
		app.pendingCaret = len([]rune(app.Input))
		app.pendingCaretSet = true
	}
	app.mu.Unlock()
}

// reconcileQueueEdit 在渲染前校正编辑态：目标已起跑/被删除时退出编辑，
// 保留当前输入作为普通新消息草稿，并尽力解除内核冻结。
func (app *ChatApp) reconcileQueueEdit() {
	app.mu.Lock()
	edit := app.queueEditForCurrentLocked()
	if edit == nil {
		app.mu.Unlock()
		return
	}
	found := false
	for _, q := range app.QueuedPrompts[edit.SessionKey] {
		if q.ID == edit.ItemID {
			found = true
			break
		}
	}
	if found {
		app.mu.Unlock()
		return
	}
	app.QueueEdit = nil
	app.StatusMessage = locales.ComposerQueueOriginalGone()
	ref := edit.ClientRef
	app.mu.Unlock()

	if ref != "" && app.Service != nil {
		_ = app.Service.ReleaseQueued(ref)
	}
	app.dispatchUI(func() {})
}

// MoveQueuedPrompt 把拖拽行移动到目标行前面（dragID 在 overID 之后时为之后）。
// 先改本地顺序让拖拽即时生效，再让内核确认；内核拒绝时恢复原顺序。
func (app *ChatApp) MoveQueuedPrompt(dragID, overID int) bool {
	if dragID == overID {
		return false
	}
	app.mu.Lock()
	key := app.currentDraftKeyLocked()
	list := app.QueuedPrompts[key]
	from, over := -1, -1
	for i, q := range list {
		if q.ID == dragID {
			from = i
		}
		if q.ID == overID {
			over = i
		}
	}
	if from < 0 || over < 0 || from == over {
		app.mu.Unlock()
		return false
	}
	if app.QueueEdit != nil && app.QueueEdit.ItemID == dragID {
		app.mu.Unlock()
		return false
	}
	original := append([]QueuedPrompt(nil), list...)
	item := list[from]
	rest := append(append([]QueuedPrompt(nil), list[:from]...), list[from+1:]...)
	overAfter := -1
	for i, q := range rest {
		if q.ID == overID {
			overAfter = i
			break
		}
	}
	insertAt := overAfter
	if from < over {
		insertAt = overAfter + 1
	}
	if insertAt < 0 {
		insertAt = len(rest)
	}
	if insertAt > len(rest) {
		insertAt = len(rest)
	}
	rest = append(rest, QueuedPrompt{})
	copy(rest[insertAt+1:], rest[insertAt:])
	rest[insertAt] = item
	app.QueuedPrompts[key] = rest
	beforeRef := ""
	if insertAt+1 < len(rest) {
		beforeRef = rest[insertAt+1].ClientRef
	}
	app.mu.Unlock()

	if item.ClientRef != "" && app.Service != nil {
		if !app.Service.MoveQueued(item.ClientRef, beforeRef) {
			app.mu.Lock()
			if app.currentDraftKeyLocked() == key {
				app.QueuedPrompts[key] = original
			}
			app.StatusMessage = locales.ComposerQueueCannotReorder()
			app.mu.Unlock()
			app.dispatchUI(func() {})
			return false
		}
	}
	app.dispatchUI(func() {})
	return true
}

// queueAttachmentNames 把队列项的附件文件名拼成一行（用于面板第二行）。
func queueAttachmentNames(items []*Attachment) string {
	names := make([]string, 0, len(items))
	for _, a := range items {
		if a != nil && strings.TrimSpace(a.Name) != "" {
			names = append(names, a.Name)
		}
	}
	return strings.Join(names, ", ")
}

// composerPlaceholder 返回输入框占位提示：运行中或已有排队项时改文案，
// 明确「回车是继续排队」而不是新开一轮（对齐原版 chat.placeholder.followUpQueue）。
func (app *ChatApp) composerPlaceholder() string {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.isStreamingLocked() || len(app.queuedForCurrentLocked()) > 0 {
		return locales.ComposerQueueContinueHint()
	}
	return locales.ComposerQueuePlaceholder()
}

// QueuePaused 报告当前会话的队列是否被 Stop 暂停（用于渲染「继续」横幅）。
func (app *ChatApp) QueuePaused() bool {
	app.mu.Lock()
	sessionID := ""
	if app.CurrentSession != nil {
		sessionID = app.CurrentSession.ID
	}
	app.mu.Unlock()
	if app.Service == nil || sessionID == "" {
		return false
	}
	return app.Service.QueuePaused(sessionID)
}

// ResumeQueue 恢复被 Stop 暂停的队列并立即续发队首。
func (app *ChatApp) ResumeQueue() bool {
	app.mu.Lock()
	sessionID := ""
	if app.CurrentSession != nil {
		sessionID = app.CurrentSession.ID
	}
	app.mu.Unlock()
	if app.Service == nil || sessionID == "" {
		return false
	}
	if !app.Service.ResumeQueue(sessionID) {
		return false
	}
	app.mu.Lock()
	app.StatusMessage = locales.ComposerQueueResumed()
	app.mu.Unlock()
	app.dispatchUI(func() {})
	return true
}

// renderQueuePanel 渲染输入卡上方的待发送队列面板。
//
// 视觉对齐原版 ConversationQueuePanel：独立表面、圆角只保留上沿，并用负下边距
// 让输入卡压住底边；每行是「拖拽手柄 + 单行文本 + 附件名 + 立即/编辑/删除」。
// 队列为空时不占位，输入卡保持原来的贴底位置。
func (app *ChatApp) renderQueuePanel(c *ui.Context) {
	tk := themeutil.Of(c)
	// 编辑目标可能已被提升执行：先校正状态，再按校正后的队列渲染。
	app.reconcileQueueEdit()

	app.mu.Lock()
	items := append([]QueuedPrompt(nil), app.queuedForCurrentLocked()...)
	edit := app.queueEditForCurrentLocked()
	app.mu.Unlock()
	if len(items) == 0 {
		return
	}

	panel := ui.Column(c).FillWidth().Padding(4, 4, 28, 4).
		Radius(composerRadius, composerRadius, 0, 0).
		Background(tk.BgElevated).Border(1, tk.BorderSecondary).
		Margin(0, 0, -24, 0)
	panel.Children(func() {
		if app.QueuePaused() {
			app.renderQueuePausedBanner(c, tk)
		}
		for _, item := range items {
			app.renderQueueRow(c, tk, item, edit)
		}
	})
}

// renderQueuePausedBanner 渲染 Stop 之后的队列暂停横幅（原版 paused banner）。
func (app *ChatApp) renderQueuePausedBanner(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).FillWidth().MinHeight(32).Padding(4, 8).Radius(tk.BorderRadius).
		Background(tk.FillSecondary).AlignItems(ui.Center).Gap(6).Children(func() {
		display.Text(c, locales.ComposerQueuePaused(), display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary,
		})
		ui.Spacer(c)
		resume := ui.ButtonBase(c).Height(22).Padding(0, 8).Radius(tk.BorderRadiusSM).
			Cursor(ui.CursorPointer).Label("resume-queued-queue")
		if resume.Hovered() {
			resume.Background(tk.FillTertiary)
		}
		resume.Children(func() {
			display.Text(c, locales.ComposerQueueResume(), display.TextProps{FontSize: FontCaption, Strong: true})
		})
		if resume.Clicked() {
			app.ResumeQueue()
		}
	})
}

// renderQueueRow 渲染一条排队消息。
func (app *ChatApp) renderQueueRow(c *ui.Context, tk *theme.Tokens, item QueuedPrompt, edit *QueueEditState) {
	editing := edit != nil && edit.ItemID == item.ID
	row := ui.ButtonBase(c).FillWidth().Padding(4, 6).Radius(tk.BorderRadiusLG).
		AlignItems(ui.Center).Cursor(ui.CursorDefault).Label("queued:" + item.Text)
	if row.Hovered() {
		row.Background(tk.FillTertiary)
	}
	if !editing {
		// 拖到另一行即重排：Drop 在松手帧返回载荷，DragOver 给悬停行高亮。
		if v, ok := ui.Drop[queueDragValue](row); ok {
			app.MoveQueuedPrompt(v.ID, item.ID)
		}
		if v, ok := ui.DragOver[queueDragValue](row); ok && v.ID != item.ID {
			row.Background(tk.FillQuaternary)
		}
	}
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if editing {
				ui.Box(c).Size(20, 24).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					display.Icon(c, lucide.GripVertical(), display.IconProps{Size: display.IconSmall}).
						TextColor(tk.TextQuaternary)
				})
			} else {
				grip := ui.ButtonBase(c).Size(20, 24).AlignItems(ui.Center).Justify(ui.Center).
					Cursor(ui.CursorGrab).Label("drag-queued:" + item.Text).
					Drag(queueDragValue{ID: item.ID, ClientRef: item.ClientRef})
				grip.Children(func() {
					display.Icon(c, lucide.GripVertical(), display.IconProps{Size: display.IconSmall}).
						TextColor(tk.TextTertiary)
				})
			}

			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
				display.Text(c, item.Text, display.TextProps{FontSize: FontSmall, Rows: 1})
				if names := queueAttachmentNames(item.Attachments); names != "" {
					display.Text(c, names, display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
					})
				}
			})

			if editing {
				display.Text(c, locales.ComposerQueueEditingBelow(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
				return
			}

			// 立即：提到队首并打断当前轮（与原版 sendQueuedNow 同语义）。
			sendNow := ui.ButtonBase(c).Height(24).Padding(0, 8).Radius(composerControlRadius).
				Background(tk.FillSecondary).AlignItems(ui.Center).Gap(4).
				Cursor(ui.CursorPointer).Label("send-now-queued:" + item.Text)
			if sendNow.Hovered() {
				sendNow.Background(tk.FillTertiary)
			}
			sendNow.Children(func() {
				display.Icon(c, lucide.ArrowUpFromLine(), display.IconProps{Size: 12}).
					TextColor(tk.TextSecondary)
				display.Text(c, locales.ComposerQueueSendNow(), display.TextProps{FontSize: FontCaption})
			})
			if sendNow.Clicked() {
				app.SendQueuedNow(item.ID)
			}

			editBtn := iconButton(c, lucide.Pencil(), iconButtonProps{
				Label: "edit-queued:" + item.Text,
				Tip:   locales.ComposerQueueEditTip(),
				Size:  iconBtnMiddle,
			})
			if editBtn.Clicked() {
				app.EditQueuedPrompt(item.ID)
			}

			removeBtn := iconButton(c, lucide.Trash2(), iconButtonProps{
				Label:  "remove-queued:" + item.Text,
				Tip:    locales.ComposerQueueRemoveTip(),
				Size:   iconBtnMiddle,
				Danger: true,
			})
			if removeBtn.Clicked() {
				app.RemoveQueuedPrompt(item.ID)
			}
		})
	})
}

// renderQueueEditBar 渲染输入卡顶部的排队消息编辑状态条（取消入口）。
func (app *ChatApp) renderQueueEditBar(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	editing := app.queueEditForCurrentLocked() != nil
	app.mu.Unlock()
	if !editing {
		return
	}

	ui.Row(c).FillWidth().Height(28).Padding(0, 8).Radius(tk.BorderRadius).
		Background(tk.FillTertiary).AlignItems(ui.Center).Gap(6).Children(func() {
		display.Icon(c, lucide.Pencil(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, locales.ComposerQueueEditing(), display.TextProps{FontSize: FontCaption})
		ui.Spacer(c)
		cancel := ui.ButtonBase(c).Height(22).Padding(0, 8).Radius(tk.BorderRadiusSM).
			Cursor(ui.CursorPointer).Label("cancel-queued-edit")
		if cancel.Hovered() {
			cancel.Background(tk.FillSecondary)
		}
		cancel.Children(func() {
			display.Text(c, locales.ComposerQueueCancel(), display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
		})
		if cancel.Clicked() {
			app.CancelQueueEdit()
		}
	})
}
