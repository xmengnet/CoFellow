package session

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestSessionUndoHistory_PinAndArchiveUndoRedoWithCAS(t *testing.T) {
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	s1, _ := store.CreateSession("/tmp/a", "A")
	s2, _ := store.CreateSession("/tmp/b", "B")
	hist := NewSessionUndoHistory()

	// 1. 置顶 s1
	rev1, changed, err := store.ApplySessionOrganizationAction(s1.ID, SessionOrgPin, true, nil)
	if err != nil || !changed {
		t.Fatalf("pin failed: rev=%d changed=%v err=%v", rev1, changed, err)
	}
	e1, seq1 := hist.Record(SessionUndoEntry{SessionID: s1.ID, Action: SessionOrgPin, Before: false, After: true, BeforeRev: rev1 - 1, AfterRev: rev1})

	// 2. 归档 s2
	rev2, _, _ := store.ApplySessionOrganizationAction(s2.ID, SessionOrgArchive, true, nil)
	hist.Record(SessionUndoEntry{SessionID: s2.ID, Action: SessionOrgArchive, Before: false, After: true, BeforeRev: rev2 - 1, AfterRev: rev2})

	// 3. 撤销最近一次（归档 s2）
	undone, _, err := hist.Undo(store, 0)
	if err != nil || undone.SessionID != s2.ID || undone.Action != SessionOrgArchive {
		t.Fatalf("undo last archive failed: %+v err=%v", undone, err)
	}
	_, archived, _, _ := store.GetSessionOrganizationState(s2.ID)
	if archived {
		t.Fatal("s2 should be unarchived after undo")
	}

	// 4. 用旧 seq 撤销必须被拒绝（防 Toast 按钮误撤销）
	if _, _, err := hist.Undo(store, seq1); !errors.Is(err, ErrSessionUndoOutdated) {
		t.Fatalf("expected ErrSessionUndoOutdated for stale seq, got %v", err)
	}

	// 5. 撤销更早的置顶 s1
	undone, _, err = hist.Undo(store, 0)
	if err != nil || undone.ID != e1.ID {
		t.Fatalf("undo pin failed: %+v err=%v", undone, err)
	}
	pinned, _, _, _ := store.GetSessionOrganizationState(s1.ID)
	if pinned {
		t.Fatal("s1 should be unpinned after undo")
	}

	// 6. 连续重做两次恢复
	if _, _, err := hist.Redo(store, 0); err != nil {
		t.Fatalf("redo 1 failed: %v", err)
	}
	if _, _, err := hist.Redo(store, 0); err != nil {
		t.Fatalf("redo 2 failed: %v", err)
	}
	if pinned, _, _, _ := store.GetSessionOrganizationState(s1.ID); !pinned {
		t.Fatal("s1 should be re-pinned after redo")
	}
	if _, archived, _, _ := store.GetSessionOrganizationState(s2.ID); !archived {
		t.Fatal("s2 should be re-archived after redo")
	}
}

func TestSessionUndoHistory_CASConflictRemovesDeadEntry(t *testing.T) {
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	s1, _ := store.CreateSession("/tmp/a", "A")
	hist := NewSessionUndoHistory()

	rev1, _, _ := store.ApplySessionOrganizationAction(s1.ID, SessionOrgPin, true, nil)
	hist.Record(SessionUndoEntry{SessionID: s1.ID, Action: SessionOrgPin, Before: false, After: true, BeforeRev: rev1 - 1, AfterRev: rev1})

	// 外部直接调用 TogglePinSession 修改了状态（organization_revision 递增）
	if _, err := store.TogglePinSession(s1.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := hist.Undo(store, 0); !errors.Is(err, ErrStaleSessionOrgRevision) {
		t.Fatalf("expected ErrStaleSessionOrgRevision on CAS conflict, got %v", err)
	}
	if hist.CanUndo() {
		t.Fatal("stale entry must be removed from undo stack after CAS conflict")
	}
}
