package ui

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/session"
)

// newArchiveManagementApp 构造带临时数据目录与会话库的归档管理测试环境。
func newArchiveManagementApp(t *testing.T, projects ...*ProjectItem) (*ChatApp, *session.SessionStore) {
	t.Helper()
	home := useTempAppHome(t)
	store, err := session.NewSessionStore(filepath.Join(home, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.Projects = projects
	app.OpenSettings(SettingsSectionArchives)
	return app, store
}

// archiveSession 创建会话并按需归档，返回会话 ID。
func archiveSession(t *testing.T, store *session.SessionStore, title, projectID string, archived bool) string {
	t.Helper()
	sess, err := store.CreateSessionWithProject("/tmp/"+title, title, projectID, "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	if archived {
		if err := store.SetSessionArchived(sess.ID, true); err != nil {
			t.Fatalf("SetSessionArchived: %v", err)
		}
	}
	return sess.ID
}

// TestArchiveManagementRendersGroups 归档页按项目分组，折叠时只显示组标题与计数，
// 搜索命中时强制展开。
func TestArchiveManagementRendersGroups(t *testing.T) {
	app, store := newArchiveManagementApp(t,
		&ProjectItem{ID: "arch", Name: "归档项目A", Path: "/tmp/arch"},
	)
	archiveSession(t, store, "任务一", "arch", true)
	archiveSession(t, store, "任务二", "arch", true)
	archiveSession(t, store, "未归类任务", "", true)
	archiveSession(t, store, "未归档任务", "arch", false)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, want := range []string{
		"已归档的会话", "3 个", "全部删除 (3)",
		"搜索已归档会话", "归档项目A", "未归类", "2 个会话", "1 个会话",
	} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("archive management missing %q", want)
		}
	}
	// 默认折叠：会话行不构造。
	if _, ok := tt.Find("任务一"); ok {
		t.Error("archived session rows must stay hidden while the group is collapsed")
	}

	app.SettingsDraft.ArchiveManager.Expanded = map[string]bool{"arch": true}
	tt.Frame()
	for _, want := range []string{"任务一", "任务二"} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("expanded group missing session %q", want)
		}
	}
	if _, ok := tt.Find("未归档任务"); ok {
		t.Error("non-archived session must not appear on the archive page")
	}

	app.SettingsDraft.ArchiveManager.Query = "未归类任务"
	tt.Frame()
	if _, ok := tt.Find("未归类任务"); !ok {
		t.Error("search should force the matching group open")
	}
	if _, ok := tt.Find("任务一"); ok {
		t.Error("search must filter out non-matching archived sessions")
	}
}

// TestArchiveManagementRestoreAndDelete 恢复只清归档标记；永久删除需确认并移除文件。
func TestArchiveManagementRestoreAndDelete(t *testing.T) {
	app, store := newArchiveManagementApp(t,
		&ProjectItem{ID: "arch", Name: "归档项目A", Path: "/tmp/arch"},
	)
	restoredID := archiveSession(t, store, "待恢复任务", "arch", true)
	deletedID := archiveSession(t, store, "待删除任务", "", true)
	// 只展开 arch 组，保证页面上只有一个「恢复」按钮，点击目标不歧义。
	app.SettingsDraft.ArchiveManager.Expanded = map[string]bool{"arch": true}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if err := tt.Click("恢复"); err != nil {
		t.Fatalf("restore archived session: %v", err)
	}
	tt.Frame()
	restored, err := store.LoadSession(restoredID)
	if err != nil {
		t.Fatalf("LoadSession after restore: %v", err)
	}
	if restored.Archived {
		t.Fatal("restored session still marked archived")
	}
	if app.StatusMessage != "已恢复归档会话" {
		t.Errorf("status message = %q", app.StatusMessage)
	}

	app.SettingsDraft.ArchiveManager.Expanded[archiveUnclassifiedKey] = true
	tt.Frame()
	if err := tt.Click("删除会话 待删除任务"); err != nil {
		t.Fatalf("request archive deletion: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("删除 1 个归档会话？"); !ok {
		t.Fatal("delete confirmation dialog did not open")
	}
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("confirm archive deletion: %v", err)
	}
	tt.Frame()

	if _, err := store.LoadSession(deletedID); err == nil {
		t.Fatal("deleted archived session file still exists")
	}
	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	for _, m := range metas {
		if m.ID == deletedID {
			t.Fatal("deleted archived session still listed")
		}
	}
	if app.StatusMessage != "已删除 1 个归档会话" {
		t.Errorf("status message = %q", app.StatusMessage)
	}
}

// TestArchiveManagementDeleteAll 全部删除清空归档列表，未归档会话与当前会话不受影响。
func TestArchiveManagementDeleteAll(t *testing.T) {
	app, store := newArchiveManagementApp(t,
		&ProjectItem{ID: "arch", Name: "归档项目A", Path: "/tmp/arch"},
	)
	first := archiveSession(t, store, "旧任务一", "arch", true)
	second := archiveSession(t, store, "旧任务二", "", true)
	active := archiveSession(t, store, "当前任务", "arch", false)
	if sess, err := store.LoadSession(active); err == nil {
		app.CurrentSession = sess
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if err := tt.Click("全部删除 (2)"); err != nil {
		t.Fatalf("request delete all: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("删除 2 个归档会话？"); !ok {
		t.Fatal("delete-all confirmation dialog did not open")
	}
	if err := tt.Click("删除"); err != nil {
		t.Fatalf("confirm delete all: %v", err)
	}
	tt.Frame()

	for _, id := range []string{first, second} {
		if _, err := store.LoadSession(id); err == nil {
			t.Fatalf("archived session %s survived delete-all", id)
		}
	}
	if _, err := store.LoadSession(active); err != nil {
		t.Fatalf("active session must survive delete-all: %v", err)
	}
	if app.CurrentSession == nil || app.CurrentSession.ID != active {
		t.Fatalf("current session changed by delete-all: %+v", app.CurrentSession)
	}
	if _, ok := tt.Find("暂无归档会话"); !ok {
		t.Error("archive page should show the empty state after delete-all")
	}
}

// TestDeleteArchivedSessionsFallsBackToActiveSession 删除当前打开的归档会话后，
// 应切换到未归档会话，而不是激活另一个归档会话。
func TestDeleteArchivedSessionsFallsBackToActiveSession(t *testing.T) {
	app, store := newArchiveManagementApp(t)
	currentID := archiveSession(t, store, "当前归档任务", "", true)
	activeID := archiveSession(t, store, "可用任务", "", false)
	otherArchived := archiveSession(t, store, "另一个归档任务", "", true)
	current, err := store.LoadSession(currentID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	app.CurrentSession = current

	app.deleteArchivedSessions([]string{currentID})

	if app.CurrentSession == nil || app.CurrentSession.ID != activeID {
		t.Fatalf("expected fallback to active session %s, got %+v", activeID, app.CurrentSession)
	}
	if _, err := store.LoadSession(otherArchived); err != nil {
		t.Fatalf("untouched archived session must remain: %v", err)
	}
}
