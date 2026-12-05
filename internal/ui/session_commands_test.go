package ui

// session_commands_test.go：/clear 与 /compact 命令入口。

import (
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

func TestSlashCandidatesIncludeClearAndCompact(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	names := map[string]bool{}
	for _, c := range app.slashCandidatesFor("", false) {
		names[c.Name] = true
	}
	for _, want := range []string{"clear", "compact"} {
		if !names[want] {
			t.Fatalf("missing /%s in slash candidates: %+v", want, names)
		}
	}
}

func TestClearCurrentSessionWipesContextButKeepsSession(t *testing.T) {
	useTempAppHome(t)
	store, err := session.NewSessionStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	sess, err := store.CreateSession("/workspace/project", "旧会话")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a")},
	}
	types.EnsureMessageIDs(sess.Messages, sess.ID)
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("save session: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.CurrentSession = sess
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleUser, Text: "q"}}

	app.SubmitPrompt("/clear")

	app.mu.Lock()
	if len(app.Messages) != 0 {
		t.Fatalf("UI messages not cleared: %d", len(app.Messages))
	}
	if len(app.CurrentSession.Messages) != 0 {
		t.Fatalf("session messages not cleared: %d", len(app.CurrentSession.Messages))
	}
	app.mu.Unlock()

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(loaded.Messages) != 0 {
		t.Fatalf("persisted messages not cleared: %d", len(loaded.Messages))
	}
	// /clear 不新建会话：ID / 标题 / 工作区不变。
	if loaded.ID != sess.ID || loaded.Title != sess.Title || loaded.WorkspacePath != sess.WorkspacePath {
		t.Fatalf("session identity changed: %+v", loaded)
	}
}
