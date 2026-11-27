package session

import (
	"path/filepath"
	"testing"
	"time"
)

// newTestSqliteStore 创建隔离的 SQLite 会话库，并预先建出 automations 表骨架
// （真实数据库里由 automation.Store 负责建表，会话库只做同库联动更新）。
func newTestSqliteStore(t *testing.T) *SqliteSessionStore {
	t.Helper()
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.db.Exec(`
		CREATE TABLE IF NOT EXISTS automations (
			id TEXT PRIMARY KEY,
			title TEXT NOT NULL DEFAULT '',
			prompt TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			status TEXT NOT NULL DEFAULT 'active',
			session_id TEXT NOT NULL DEFAULT '',
			origin_session_id TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMP,
			created_at_ms INTEGER NOT NULL DEFAULT 0,
			updated_at_ms INTEGER NOT NULL DEFAULT 0
		)`); err != nil {
		t.Fatalf("create automations table: %v", err)
	}
	return store
}

// 归档联动（automation-parity-spec §4.5）：
// 归档会话与暂停绑定任务必须原子提交，且只暂停 active && enabled 的任务。
func TestArchivePausesBoundAutomations(t *testing.T) {
	store := newTestSqliteStore(t)

	sess, err := store.CreateSessionWithProject("/tmp/ws-archive", "用户对话", "", "")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// 直接在同一库里造三条任务：active / 已暂停 / 已完成。
	now := time.Now()
	seed := func(id, title, status string, enabled int, originSession string) {
		_, err := store.db.Exec(`
			INSERT INTO automations (id, title, prompt, enabled, status, origin_session_id, session_id, created_at_ms, updated_at_ms)
			VALUES (?, ?, 'p', ?, ?, ?, '', ?, ?)`,
			id, title, enabled, status, originSession, now.UnixMilli(), now.UnixMilli())
		if err != nil {
			t.Fatalf("seed automation %s: %v", id, err)
		}
	}
	seed("auto_active", "active task", "active", 1, sess.ID)
	seed("auto_paused", "paused task", "paused", 0, sess.ID)
	seed("auto_done", "completed task", "completed", 0, sess.ID)
	seed("auto_other", "unrelated task", "active", 1, "sess_other")

	if err := store.SetSessionArchived(sess.ID, true); err != nil {
		t.Fatalf("archive: %v", err)
	}

	readState := func(id string) (status string, enabled int) {
		t.Helper()
		if err := store.db.QueryRow(`SELECT status, enabled FROM automations WHERE id = ?`, id).Scan(&status, &enabled); err != nil {
			t.Fatalf("read %s: %v", id, err)
		}
		return
	}

	if status, enabled := readState("auto_active"); status != "paused" || enabled != 0 {
		t.Fatalf("bound active automation should be paused, got status=%s enabled=%d", status, enabled)
	}
	if status, enabled := readState("auto_paused"); status != "paused" || enabled != 0 {
		t.Fatalf("already paused automation must stay paused, got %s/%d", status, enabled)
	}
	if status, enabled := readState("auto_done"); status != "completed" || enabled != 0 {
		t.Fatalf("terminal automation must not be rewritten, got %s/%d", status, enabled)
	}
	if status, enabled := readState("auto_other"); status != "active" || enabled != 1 {
		t.Fatalf("unrelated automation must be untouched, got %s/%d", status, enabled)
	}

	// 取消归档不自动恢复任务（用户需显式开启）。
	if err := store.SetSessionArchived(sess.ID, false); err != nil {
		t.Fatalf("unarchive: %v", err)
	}
	if status, enabled := readState("auto_active"); status != "paused" || enabled != 0 {
		t.Fatalf("unarchive must not auto-resume automations, got %s/%d", status, enabled)
	}
}

// 重复归档是幂等的：不能因为再次归档就覆盖用户归档后手动开启的选择。
func TestArchiveIsIdempotent(t *testing.T) {
	store := newTestSqliteStore(t)

	sess, err := store.CreateSessionWithProject("/tmp/ws-archive2", "对话", "", "")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	now := time.Now()
	if _, err := store.db.Exec(`
		INSERT INTO automations (id, title, prompt, enabled, status, origin_session_id, created_at_ms, updated_at_ms)
		VALUES ('auto_reopen', 't', 'p', 1, 'active', ?, ?, ?)`,
		sess.ID, now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatalf("seed: %v", err)
	}

	if err := store.SetSessionArchived(sess.ID, true); err != nil {
		t.Fatalf("first archive: %v", err)
	}
	// 用户在归档后手动重新开启任务。
	if _, err := store.db.Exec(`UPDATE automations SET enabled = 1, status = 'active' WHERE id = 'auto_reopen'`); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	// 再次归档（会话本来就已经是归档态）：不应再次暂停用户手动开启的任务。
	if err := store.SetSessionArchived(sess.ID, true); err != nil {
		t.Fatalf("second archive: %v", err)
	}
	var status string
	var enabled int
	if err := store.db.QueryRow(`SELECT status, enabled FROM automations WHERE id = 'auto_reopen'`).Scan(&status, &enabled); err != nil {
		t.Fatalf("read: %v", err)
	}
	if status != "active" || enabled != 1 {
		t.Fatalf("repeat archive re-paused a user-resumed automation: %s/%d", status, enabled)
	}
}
