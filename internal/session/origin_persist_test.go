package session

import (
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 来源必须随消息落盘：否则切会话/重启后，伙伴派来的消息又变回「用户自己说的」。
// 规格见 docs/kernel/cross-session-message-origin-spec.md §3.1。
func TestSqliteSessionStore_OriginRoundTrip(t *testing.T) {
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	sess, err := store.CreateSession(t.TempDir(), "origin")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = append(sess.Messages,
		// 带来源：伙伴派活。
		types.ModelMessage{
			Role:    types.RoleUser,
			Content: types.NewTextContent("把登录接口修一下"),
			Origin: &types.MessageOrigin{
				Kind:         types.OriginKindBuddyDispatch,
				SessionID:    "sess_buddy",
				SessionTitle: "小满",
				BuddyID:      "buddy_1",
				BuddyName:    "小满",
			},
		},
		// 带来源：委派任务回报。
		types.ModelMessage{
			Role:    types.RoleUser,
			Content: types.NewTextContent("修好了"),
			Origin: &types.MessageOrigin{
				Kind:         types.OriginKindBuddyReport,
				SessionID:    "sess_task",
				SessionTitle: "修复登录接口",
			},
		},
		// 无来源：本机用户亲手输入，JSON 里不应出现 origin 键。
		types.ModelMessage{
			Role:    types.RoleUser,
			Content: types.NewTextContent("我自己说的"),
		},
	)
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.Messages) != 3 {
		t.Fatalf("loaded %d messages, want 3", len(loaded.Messages))
	}

	dispatch := loaded.Messages[0].Origin
	if dispatch == nil {
		t.Fatal("派活消息的来源丢了")
	}
	if dispatch.Kind != types.OriginKindBuddyDispatch ||
		dispatch.SessionID != "sess_buddy" ||
		dispatch.SessionTitle != "小满" ||
		dispatch.BuddyID != "buddy_1" ||
		dispatch.BuddyName != "小满" {
		t.Fatalf("派活来源字段不符: %+v", dispatch)
	}

	report := loaded.Messages[1].Origin
	if report == nil {
		t.Fatal("回报消息的来源丢了")
	}
	if report.Kind != types.OriginKindBuddyReport || report.SessionID != "sess_task" {
		t.Fatalf("回报来源字段不符: %+v", report)
	}
	if report.BuddyID != "" || report.BuddyName != "" {
		t.Fatalf("回报不应带伙伴身份: %+v", report)
	}

	if loaded.Messages[2].Origin != nil {
		t.Fatalf("用户亲手输入的消息不该有来源: %+v", loaded.Messages[2].Origin)
	}
}

// 旧库没有 origin_json 列：迁移补空值后照常读得出，所有消息按用户输入处理。
func TestSqliteSessionStore_OriginMigrationFromOldSchema(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "sessions.db")

	store, err := NewSqliteSessionStore(dbPath)
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	sess, err := store.CreateSession(dir, "legacy")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = append(sess.Messages, types.ModelMessage{
		Role:    types.RoleUser,
		Content: types.NewTextContent("旧消息"),
	})
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	// 模拟旧库：把列值抹成空串（旧库迁移后的默认状态）。
	if _, err := store.db.Exec("UPDATE messages SET origin_json = '' WHERE session_id = ?", sess.ID); err != nil {
		t.Fatalf("清空 origin_json: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.Messages) != 1 {
		t.Fatalf("loaded %d messages, want 1", len(loaded.Messages))
	}
	if loaded.Messages[0].Origin != nil {
		t.Fatalf("空 origin_json 应按无来源处理: %+v", loaded.Messages[0].Origin)
	}
}

// 坏 JSON 不能让整条会话读不出来：按无来源处理。
func TestSqliteSessionStore_OriginCorruptJSONIsTolerated(t *testing.T) {
	dir := t.TempDir()
	store, err := NewSqliteSessionStore(filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	sess, err := store.CreateSession(dir, "corrupt")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.Messages = append(sess.Messages, types.ModelMessage{
		Role:    types.RoleUser,
		Content: types.NewTextContent("坏来源"),
	})
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if _, err := store.db.Exec("UPDATE messages SET origin_json = '{not json' WHERE session_id = ?", sess.ID); err != nil {
		t.Fatalf("写入坏 JSON: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession 不应因坏来源失败: %v", err)
	}
	if len(loaded.Messages) != 1 || loaded.Messages[0].Origin != nil {
		t.Fatalf("坏来源应按无来源处理: %+v", loaded.Messages)
	}
	// 正文必须完好——这正是「宽容读」要守住的底线。
	if got := loaded.Messages[0].Content.PlainText(); got != "坏来源" {
		t.Fatalf("正文被破坏: %q", got)
	}
}
