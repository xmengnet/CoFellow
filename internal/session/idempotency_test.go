package session

// idempotency_test.go：submission_idempotency 表的行为契约。

import (
	"path/filepath"
	"testing"
	"time"
)

func newIdempotencyTestStore(t *testing.T) *SqliteSessionStore {
	t.Helper()
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestSqliteSessionStore_IdempotencyRoundTrip(t *testing.T) {
	store := newIdempotencyTestStore(t)
	created := time.Now().Add(-time.Hour).Truncate(time.Millisecond)

	if err := store.SaveIdempotent(IdempotencyRecord{
		SessionID:    "sess_1",
		Key:          "tg-msg-1",
		SubmissionID: "sub_1",
		CreatedAt:    created,
	}); err != nil {
		t.Fatalf("save: %v", err)
	}

	rec, ok, err := store.LookupIdempotent("sess_1", "tg-msg-1")
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if !ok {
		t.Fatal("lookup missed saved record")
	}
	if rec.SubmissionID != "sub_1" || rec.TurnID != "" {
		t.Fatalf("unexpected record: %+v", rec)
	}
	if !rec.CreatedAt.Equal(created) {
		t.Fatalf("created_at roundtrip = %v, want %v", rec.CreatedAt, created)
	}

	// 同 key 重复写入不覆盖首次的 SubmissionID（并发重投以先到者为准）。
	if err := store.SaveIdempotent(IdempotencyRecord{
		SessionID:    "sess_1",
		Key:          "tg-msg-1",
		SubmissionID: "sub_2",
		CreatedAt:    time.Now(),
	}); err != nil {
		t.Fatalf("save duplicate: %v", err)
	}
	rec, _, _ = store.LookupIdempotent("sess_1", "tg-msg-1")
	if rec.SubmissionID != "sub_1" {
		t.Fatalf("duplicate save overwrote submission id: %q", rec.SubmissionID)
	}

	// 起跑后补写 TurnID。
	if err := store.SetIdempotentTurn("sess_1", "tg-msg-1", "turn_9"); err != nil {
		t.Fatalf("set turn: %v", err)
	}
	rec, _, _ = store.LookupIdempotent("sess_1", "tg-msg-1")
	if rec.TurnID != "turn_9" {
		t.Fatalf("turn id = %q, want turn_9", rec.TurnID)
	}

	// 撤销未起跑记录（排队取消）。
	if err := store.DeleteIdempotent("sess_1", "tg-msg-1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok, _ := store.LookupIdempotent("sess_1", "tg-msg-1"); ok {
		t.Fatal("record still visible after delete")
	}
}

func TestSqliteSessionStore_IdempotencyExpiry(t *testing.T) {
	store := newIdempotencyTestStore(t)

	// 直接插入一条过期行（绕开 Save 的顺带清理，模拟旧进程遗留）。
	old := time.Now().Add(-IdempotencyTTL - time.Hour).UnixMilli()
	if _, err := store.DB().Exec(
		`INSERT INTO submission_idempotency (session_id, key, submission_id, turn_id, created_at)
		 VALUES (?, ?, ?, '', ?)`,
		"sess_1", "tg-old", "sub_old", old,
	); err != nil {
		t.Fatalf("seed expired row: %v", err)
	}
	if _, ok, err := store.LookupIdempotent("sess_1", "tg-old"); err != nil {
		t.Fatalf("lookup expired: %v", err)
	} else if ok {
		t.Fatal("expired record should not be returned")
	}

	// 写入新记录时顺带清掉过期行，表不会无限增长。
	if err := store.SaveIdempotent(IdempotencyRecord{
		SessionID:    "sess_1",
		Key:          "tg-new",
		SubmissionID: "sub_new",
	}); err != nil {
		t.Fatalf("save new: %v", err)
	}
	var count int
	if err := store.DB().QueryRow(
		`SELECT COUNT(*) FROM submission_idempotency WHERE key = ?`, "tg-old",
	).Scan(&count); err != nil {
		t.Fatalf("count expired: %v", err)
	}
	if count != 0 {
		t.Fatalf("expired row not pruned, count=%d", count)
	}
}
