package ui

// session_undo.go：会话列表组织操作（置顶/取消置顶、归档）的撤销与重做。
//
// 行为规则：
//   - 内存撤销栈上限 5 条（重启清空），Toast 带「撤销」按钮；撤销成功后弹
//     「已撤销会话操作」带「重做」按钮；连续撤销/重做可在 Toast 间接力；
//   - 全局快捷键 Ctrl/Cmd+Z（撤销）、Ctrl/Cmd+Shift+Z 或 Ctrl+Y（重做），
//     文本输入框聚焦或设置/重命名弹窗打开时不拦截（留给文本输入原生撤销）；
//   - 每次执行都经 store 事务内列值 CAS 校验，若会话期间被其他入口改过（值已变），
//     剔除死链条目并提示「会话已变更，无法撤销此操作」。

import (
	"errors"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"

	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/locales"
)

func (app *ChatApp) sessionUndoStack() *session.SessionUndoHistory {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.sessionUndo == nil {
		app.sessionUndo = session.NewSessionUndoHistory()
	}
	return app.sessionUndo
}

func (app *ChatApp) sessionOrgStore() session.SessionOrgStore {
	if app.SessionStore == nil {
		return nil
	}
	st, ok := app.SessionStore.(session.SessionOrgStore)
	if !ok {
		return nil
	}
	return st
}

// applySessionOrgWithUndo 写入一次组织操作并压入撤销栈（不落栈条件：值未发生变化）。
func (app *ChatApp) applySessionOrgWithUndo(id string, action session.SessionOrgAction, target bool) (bool, error) {
	st := app.sessionOrgStore()
	if st == nil || id == "" {
		return false, nil
	}
	// 从 store 读取当前布尔值作为 before。
	before, err := sessionOrgCurrentValue(st, id, action)
	if err != nil {
		return false, err
	}
	if before == target {
		return false, nil
	}
	_, changed, err := st.ApplySessionOrganizationAction(id, action, target, nil)
	if err != nil {
		return false, err
	}
	if !changed {
		return false, nil
	}

	_, _, curRev, _ := st.GetSessionOrganizationState(id)
	beforeRev, afterRev := curRev-1, curRev
	app.sessionUndoStack().Record(session.SessionUndoEntry{
		SessionID: id, Action: action, Before: before, After: target,
		BeforeRev: beforeRev, AfterRev: afterRev,
	})

	app.invalidateSessionMetaCache()
	app.refreshUnreadBadge()

	var title string
	switch {
	case action == session.SessionOrgPin && target:
		title = locales.SessionPinnedToast()
	case action == session.SessionOrgPin && !target:
		title = locales.SessionUnpinnedToast()
	default:
		title = locales.ChatArchived()
	}
	app.toastWithAction(feedback.ToastInfo, title, "", locales.SessionOrgUndo(), func() {
		app.UndoSessionOrgAction(0)
	})
	return true, nil
}

func sessionOrgCurrentValue(st session.SessionOrgStore, id string, action session.SessionOrgAction) (bool, error) {
	pinned, archived, _, err := st.GetSessionOrganizationState(id)
	if err != nil {
		return false, err
	}
	if action == session.SessionOrgPin {
		return pinned, nil
	}
	return archived, nil
}

// UndoSessionOrgAction 撤销最近一次组织操作。expectedSeq 为 0 表示来自快捷键。
func (app *ChatApp) UndoSessionOrgAction(expectedSeq uint64) {
	st := app.sessionOrgStore()
	if st == nil {
		return
	}
	_, seq, err := app.sessionUndoStack().Undo(st, expectedSeq)
	if err != nil {
		if errors.Is(err, session.ErrStaleSessionOrgRevision) {
			app.toast(feedback.ToastWarning, locales.SessionOrgStale(), "")
		}
		return
	}
	app.refreshAfterSessionOrgUndoRedo()
	app.toastWithAction(feedback.ToastInfo, locales.SessionOrgUndone(), "", locales.SessionOrgRedo(), func() {
		app.RedoSessionOrgAction(seq)
	})
}

// RedoSessionOrgAction 重做下一个可重做的组织操作。
func (app *ChatApp) RedoSessionOrgAction(expectedSeq uint64) {
	st := app.sessionOrgStore()
	if st == nil {
		return
	}
	_, seq, err := app.sessionUndoStack().Redo(st, expectedSeq)
	if err != nil {
		if errors.Is(err, session.ErrStaleSessionOrgRevision) {
			app.toast(feedback.ToastWarning, locales.SessionOrgStale(), "")
		}
		return
	}
	app.refreshAfterSessionOrgUndoRedo()
	app.toastWithAction(feedback.ToastInfo, locales.SessionOrgRedone(), "", locales.SessionOrgUndo(), func() {
		app.UndoSessionOrgAction(seq)
	})
}

func (app *ChatApp) refreshAfterSessionOrgUndoRedo() {
	app.invalidateSessionMetaCache()
	app.refreshUnreadBadge()
	app.dispatchUI(func() {})
}

// handleSessionOrgUndoShortcut 处理 Ctrl/Cmd+Z 与 Ctrl/Cmd+Shift+Z / Ctrl+Y。
// 当焦点在输入控件或重命名/设置弹窗打开时不拦截，返回 false。
func (app *ChatApp) handleSessionOrgUndoShortcut(c *ui.Context) bool {
	if app.SettingsOpen || app.RenameModalOpen || app.CreateProjectModalOpen || app.EditProjectModalOpen {
		return false
	}
	if app.composerFocusedHandle.Focused(c) {
		return false
	}
	redo := c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyZ) || c.Shortcut(ui.Ctrl, ui.KeyY)
	undo := c.Shortcut(ui.Ctrl, ui.KeyZ)
	if !redo && !undo {
		return false
	}
	if !app.sessionUndoStack().CanUndo() && !app.sessionUndoStack().CanRedo() {
		return false
	}
	if redo {
		if app.sessionUndoStack().CanRedo() {
			app.RedoSessionOrgAction(0)
			return true
		}
		return false
	}
	if app.sessionUndoStack().CanUndo() {
		app.UndoSessionOrgAction(0)
		return true
	}
	return false
}
