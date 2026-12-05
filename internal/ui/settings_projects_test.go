package ui

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
)

// newProjectManagementApp 构造带临时数据目录与会话库的项目管理测试环境。
func newProjectManagementApp(t *testing.T, projects ...*ProjectItem) (*ChatApp, *session.SessionStore) {
	t.Helper()
	home := useTempAppHome(t)
	store, err := session.NewSessionStore(filepath.Join(home, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.Projects = projects
	app.OpenSettings(SettingsSectionProjects)
	return app, store
}

// TestProjectManagementRendersControls 项目页必须渲染真实的管理控件，
// 而不是旧的只读工作区路径列表。
func TestProjectManagementRendersControls(t *testing.T) {
	app, _ := newProjectManagementApp(t,
		&ProjectItem{ID: "zcode", Name: "ZCode", Path: "/tmp/zcode"},
		&ProjectItem{ID: "aur", Name: "Aur", Path: "/tmp/aur"},
	)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, want := range []string{
		"项目", "搜索项目或文件夹", "共 2 个项目",
		"全选可见项目", "选择项目 ZCode", "选择项目 Aur",
	} {
		if _, ok := tt.Find(want); !ok {
			t.Errorf("project management missing control/text %q", want)
		}
	}
	if _, ok := tt.Find("已选 1 个"); ok {
		t.Error("selection bar must stay hidden before any project is checked")
	}
}

// TestProjectManagementSelectionAndRemoval 勾选 → 选择栏 → 确认移除：
// 项目从清单消失、会话退回未归类，但会话与磁盘文件都保留。
func TestProjectManagementSelectionAndRemoval(t *testing.T) {
	app, store := newProjectManagementApp(t,
		&ProjectItem{ID: "zcode", Name: "ZCode", Path: "/tmp/zcode"},
		&ProjectItem{ID: "aur", Name: "Aur", Path: "/tmp/aur"},
		&ProjectItem{ID: "keep", Name: "Keep", Path: "/tmp/keep"},
	)
	sess, err := store.CreateSessionWithProject("/tmp/aur", "Aur 任务", "aur", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if err := tt.Click("选择项目 Aur"); err != nil {
		t.Fatalf("click project checkbox: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"已选 1 个", "共 3 个", "移除 1 个项目"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("selection bar missing %q", want)
		}
	}

	if err := tt.Click("移除 1 个项目"); err != nil {
		t.Fatalf("open removal dialog: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("移除 1 个项目？"); !ok {
		t.Fatal("removal confirmation dialog did not open")
	}

	if err := tt.Click("移除"); err != nil {
		t.Fatalf("confirm removal: %v", err)
	}
	tt.Frame()

	if app.GetProject("aur") != nil {
		t.Fatal("removed project still present in the in-memory list")
	}
	if len(app.Projects) != 2 {
		t.Fatalf("expected 2 remaining projects, got %d", len(app.Projects))
	}
	if _, ok := tt.Find("选择项目 Aur"); ok {
		t.Error("removed project still rendered in the list")
	}

	// 会话事实保留，只改归属；文件仍能读取。
	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(metas) != 1 || metas[0].ProjectID != "" {
		t.Fatalf("expected session detached from removed project, got %+v", metas)
	}
	if loaded, err := store.LoadSession(sess.ID); err != nil || loaded == nil {
		t.Fatalf("session file must survive project removal: %v", err)
	}

	// 清单原子写盘：重新读盘也不再包含被移除项目。
	persisted := LoadProjects()
	for _, p := range persisted {
		if p.ID == "aur" {
			t.Fatal("removed project was written back to projects.json")
		}
	}
	if app.StatusMessage != "已移除 1 个项目" {
		t.Errorf("status message = %q, want 已移除 1 个项目", app.StatusMessage)
	}
}

// TestRemoveProjectsClearsCurrentBindings 移除当前草稿/打开会话所属项目时，
// 内存归属必须同步清空，避免下一条消息把旧 ProjectID 写回会话。
func TestRemoveProjectsClearsCurrentBindings(t *testing.T) {
	app, _ := newProjectManagementApp(t,
		&ProjectItem{ID: "zcode", Name: "ZCode", Path: "/tmp/zcode"},
		&ProjectItem{ID: "aur", Name: "Aur", Path: "/tmp/aur"},
	)
	app.mu.Lock()
	app.Draft = true
	app.DraftProjectID = "aur"
	app.DraftProjectName = "Aur"
	app.DraftWorkspacePath = "/tmp/aur"
	app.CurrentSession = &session.Session{ID: "sess_current", ProjectID: "aur"}
	app.mu.Unlock()

	app.RemoveProjects([]string{"aur"})

	if app.DraftProjectID != "" || app.DraftProjectName != "" || app.DraftWorkspacePath != config.DefaultWorkspaceDir() {
		t.Errorf("draft still bound to removed project: %q / %q / %q",
			app.DraftProjectID, app.DraftProjectName, app.DraftWorkspacePath)
	}
	if app.CurrentSession.ProjectID != "" {
		t.Errorf("current session still bound to removed project: %q", app.CurrentSession.ProjectID)
	}
}

// TestProjectManagementSearchAndStats 搜索按名称/路径过滤；会话统计忽略归档与未归类会话。
func TestProjectManagementSearchAndStats(t *testing.T) {
	projects := []*ProjectItem{
		{ID: "zcode", Name: "ZCode", Path: "/home/dev/VSCode/ZCode"},
		{ID: "aur", Name: "Aur", Path: "/home/dev/Aur"},
		{ID: "mygo", Name: "mygo", Path: "/home/dev/VSCode/mygo"},
	}

	if got := filterProjects(projects, "aur"); len(got) != 1 || got[0].ID != "aur" {
		t.Fatalf("name filter = %+v, want only aur", got)
	}
	if got := filterProjects(projects, "/home/dev/VSCode"); len(got) != 2 {
		t.Fatalf("path filter returned %d projects, want 2", len(got))
	}
	if got := filterProjects(projects, "  "); len(got) != len(projects) {
		t.Fatalf("blank query must not filter, got %d projects", len(got))
	}

	now := time.Now()
	stats := projectStatsByID([]session.SessionMeta{
		{ProjectID: "zcode", UpdatedAt: now.Add(-2 * time.Hour)},
		{ProjectID: "zcode", UpdatedAt: now.Add(-10 * time.Minute)},
		{ProjectID: "zcode", Archived: true, UpdatedAt: now},
		{ProjectID: "aur", UpdatedAt: now},
		{ProjectID: "", UpdatedAt: now},
	})
	if stats["zcode"].count != 2 {
		t.Errorf("zcode session count = %d, want 2 (archived excluded)", stats["zcode"].count)
	}
	if !stats["zcode"].lastActive.Equal(now.Add(-10 * time.Minute)) {
		t.Errorf("zcode last active = %v, want %v", stats["zcode"].lastActive, now.Add(-10*time.Minute))
	}
	if stats["aur"].count != 1 {
		t.Errorf("aur session count = %d, want 1", stats["aur"].count)
	}
	if _, ok := stats[""]; ok {
		t.Error("unassigned sessions must not produce project stats")
	}
}
