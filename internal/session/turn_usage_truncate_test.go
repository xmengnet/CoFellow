package session

import (
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// TestCountUserTurnsSkipsSyntheticAndInterrupt 锁定轮次计数口径：
// synthetic 公告与中断标记都不算新一轮。
func TestCountUserTurnsSkipsSyntheticAndInterrupt(t *testing.T) {
	msgs := []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("system")},
		{Role: types.RoleUser, Content: types.NewTextContent("第一问")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("答")},
		{Role: types.RoleUser, Content: types.NewTextContent(types.InterruptNotice)},
		{Role: types.RoleUser, Content: types.NewTextContent("<system-reminder>announce</system-reminder>"), Synthetic: true},
		{Role: types.RoleUser, Content: types.NewTextContent("第二问")},
	}
	if got := CountUserTurns(msgs); got != 2 {
		t.Fatalf("CountUserTurns = %d, want 2", got)
	}
	if got := CountUserTurns(msgs[:3]); got != 1 {
		t.Fatalf("CountUserTurns(prefix) = %d, want 1", got)
	}
}

func TestSqliteSessionStore_TruncateTurnUsages(t *testing.T) {
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	sess, err := store.CreateSession(".", "truncate")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	for _, turn := range []string{"t1", "t2", "t3"} {
		if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{TurnID: turn}); err != nil {
			t.Fatalf("record %s: %v", turn, err)
		}
	}
	if err := store.TruncateTurnUsages(sess.ID, 1); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(loaded.TurnUsages) != 1 || loaded.TurnUsages[0].TurnID != "t1" {
		t.Fatalf("turn usages after truncate = %+v", loaded.TurnUsages)
	}
	// 截断后继续追加：turn_index 从剩下的 MAX+1 继续，不冲突。
	if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{TurnID: "t4"}); err != nil {
		t.Fatalf("record after truncate: %v", err)
	}
	loaded, _ = store.LoadSession(sess.ID)
	if len(loaded.TurnUsages) != 2 || loaded.TurnUsages[1].TurnID != "t4" {
		t.Fatalf("turn usages after append = %+v", loaded.TurnUsages)
	}
}

func TestSessionStore_TruncateTurnUsages(t *testing.T) {
	store, err := NewSessionStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	sess, err := store.CreateSession(".", "truncate")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	for _, turn := range []string{"t1", "t2"} {
		if err := store.RecordTurnUsage(sess.ID, types.TurnUsageRecord{TurnID: turn}); err != nil {
			t.Fatalf("record %s: %v", turn, err)
		}
	}
	if err := store.TruncateTurnUsages(sess.ID, 0); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(loaded.TurnUsages) != 0 {
		t.Fatalf("turn usages after truncate = %+v", loaded.TurnUsages)
	}
}
