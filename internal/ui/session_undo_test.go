package ui

import (
	"testing"
)

func TestChatApp_SessionPinAndArchiveUndoRedoViaToast(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Dispatcher = func(fn func()) { fn() }

	s1, err := app.SessionStore.CreateSession("/tmp/undo-a", "A")
	if err != nil {
		t.Fatal(err)
	}

	// 1. 置顶 → 弹「已置顶会话」Toast 带「撤销」动作
	app.TogglePinSession(s1.ID)
	app.toastsMu.Lock()
	if len(app.toasts) == 0 {
		app.toastsMu.Unlock()
		t.Fatal("expected toast after pin")
	}
	lastToast := app.toasts[len(app.toasts)-1]
	app.toasts = nil
	app.toastsMu.Unlock()
	if lastToast.action != "撤销" || lastToast.onAction == nil {
		t.Fatalf("expected undo action on toast, got %+v", lastToast)
	}
	if metas, _ := app.SessionStore.ListSessions(); len(metas) == 0 || !metas[0].Pinned {
		t.Fatal("session should be pinned")
	}

	// 2. 点击 Toast「撤销」→ 取消置顶并弹「重做」Toast
	lastToast.onAction()
	if metas, _ := app.SessionStore.ListSessions(); len(metas) == 0 || metas[0].Pinned {
		t.Fatal("session should be unpinned after undo")
	}
	app.toastsMu.Lock()
	undoToast := app.toasts[len(app.toasts)-1]
	app.toasts = nil
	app.toastsMu.Unlock()
	if undoToast.action != "重做" || undoToast.onAction == nil {
		t.Fatalf("expected redo action on toast, got %+v", undoToast)
	}

	// 3. 点击「重做」→ 再次置顶
	undoToast.onAction()
	if metas, _ := app.SessionStore.ListSessions(); len(metas) == 0 || !metas[0].Pinned {
		t.Fatal("session should be re-pinned after redo")
	}

	// 4. 归档 → 撤销恢复归档
	app.ArchiveSession(s1.ID)
	pinned, archived, _, _ := app.sessionOrgStore().GetSessionOrganizationState(s1.ID)
	if !archived || !pinned {
		t.Fatalf("expected archived=true pinned=true, got %v %v", pinned, archived)
	}
	app.UndoSessionOrgAction(0)
	_, archived, _, _ = app.sessionOrgStore().GetSessionOrganizationState(s1.ID)
	if archived {
		t.Fatal("expected unarchived after undo archive")
	}
}
