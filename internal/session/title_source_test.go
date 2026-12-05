package session

import (
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// newTitleSourceStores 返回两种 Store 实现，供标题来源/自动命名的契约用例共用。
func newTitleSourceStores(t *testing.T) map[string]Store {
	t.Helper()
	jsonStore, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	sqliteStore, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	t.Cleanup(func() { _ = sqliteStore.Close() })
	return map[string]Store{"json": jsonStore, "sqlite": sqliteStore}
}

// 新会话的标题来源必须标成 first_input：这是模型自动命名唯一允许覆盖的初始状态。
func TestStore_CreateSessionMarksFirstInput(t *testing.T) {
	for name, store := range newTitleSourceStores(t) {
		t.Run(name, func(t *testing.T) {
			sess, err := store.CreateSessionWithProject("/tmp/ws", "检查登录流程", "proj", "")
			if err != nil {
				t.Fatalf("CreateSessionWithProject: %v", err)
			}
			if sess.TitleSource != TitleSourceFirstInput {
				t.Fatalf("TitleSource = %q, want %q", sess.TitleSource, TitleSourceFirstInput)
			}
			loaded, err := store.LoadSession(sess.ID)
			if err != nil {
				t.Fatalf("LoadSession: %v", err)
			}
			if loaded.TitleSource != TitleSourceFirstInput {
				t.Fatalf("persisted TitleSource = %q, want %q", loaded.TitleSource, TitleSourceFirstInput)
			}
		})
	}
}

// UpdateGeneratedTitle 是 CAS：只有标题仍等于 expectedTitle 且来源允许时写回，
// 且不得动 messages / 用量。
func TestStore_UpdateGeneratedTitleCAS(t *testing.T) {
	for name, store := range newTitleSourceStores(t) {
		t.Run(name, func(t *testing.T) {
			sess, err := store.CreateSessionWithProject("/tmp/ws", "检查登录流程", "proj", "")
			if err != nil {
				t.Fatalf("CreateSessionWithProject: %v", err)
			}
			sess.Messages = append(sess.Messages, types.ModelMessage{
				Role:    types.RoleUser,
				Content: types.ModelMessageContent{IsText: true, Text: "帮我看看登录"},
			})
			if err := store.SaveSession(sess); err != nil {
				t.Fatalf("SaveSession: %v", err)
			}

			ok, err := store.UpdateGeneratedTitle(sess.ID, sess.Title, "修复登录验证码流程")
			if err != nil || !ok {
				t.Fatalf("UpdateGeneratedTitle = %v, %v; want true, nil", ok, err)
			}
			loaded, err := store.LoadSession(sess.ID)
			if err != nil {
				t.Fatalf("LoadSession: %v", err)
			}
			if loaded.Title != "修复登录验证码流程" {
				t.Fatalf("Title = %q, want generated title", loaded.Title)
			}
			if loaded.TitleSource != TitleSourceGenerated {
				t.Fatalf("TitleSource = %q, want %q", loaded.TitleSource, TitleSourceGenerated)
			}
			if len(loaded.Messages) != 1 || loaded.Messages[0].Content.Text != "帮我看看登录" {
				t.Fatalf("messages must not be touched by title update: %+v", loaded.Messages)
			}

			// 同一份 expectedTitle 再写一次：标题已变，CAS 必须失败。
			ok, err = store.UpdateGeneratedTitle(sess.ID, "检查登录流程", "另一个标题")
			if err != nil {
				t.Fatalf("second UpdateGeneratedTitle: %v", err)
			}
			if ok {
				t.Fatalf("stale expectedTitle must not overwrite the generated title")
			}

			// expectedTitle 不匹配：不写回。
			ok, err = store.UpdateGeneratedTitle(sess.ID, "别的标题", "第三个标题")
			if err != nil || ok {
				t.Fatalf("mismatched expectedTitle = %v, %v; want false, nil", ok, err)
			}
		})
	}
}

// 用户手动重命名后（custom），自动命名必须彻底放弃。
func TestStore_UpdateGeneratedTitleSkipsCustom(t *testing.T) {
	for name, store := range newTitleSourceStores(t) {
		t.Run(name, func(t *testing.T) {
			sess, err := store.CreateSessionWithProject("/tmp/ws", "检查登录流程", "proj", "")
			if err != nil {
				t.Fatalf("CreateSessionWithProject: %v", err)
			}
			if err := store.RenameSession(sess.ID, "我自己的标题"); err != nil {
				t.Fatalf("RenameSession: %v", err)
			}
			loaded, err := store.LoadSession(sess.ID)
			if err != nil {
				t.Fatalf("LoadSession: %v", err)
			}
			if loaded.TitleSource != TitleSourceCustom {
				t.Fatalf("TitleSource after rename = %q, want %q", loaded.TitleSource, TitleSourceCustom)
			}
			// 即便 expectedTitle 恰好等于重命名后的标题也不能覆盖：
			// custom 是「用户意图」，不是先来后到的 CAS 问题。
			ok, err := store.UpdateGeneratedTitle(sess.ID, "我自己的标题", "模型标题")
			if err != nil || ok {
				t.Fatalf("UpdateGeneratedTitle on custom title = %v, %v; want false, nil", ok, err)
			}
			loaded, err = store.LoadSession(sess.ID)
			if err != nil {
				t.Fatalf("LoadSession: %v", err)
			}
			if loaded.Title != "我自己的标题" {
				t.Fatalf("custom title was overwritten: %q", loaded.Title)
			}
		})
	}
}
