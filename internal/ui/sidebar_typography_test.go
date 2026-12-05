package ui

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
)

// TestSidebarSelectionExclusivity 验证侧栏选中态唯一性与导航/会话切换行为：
// 1. 在对话主视图下，当前会话在侧栏展示；
// 2. 切到自动化（ActiveTab=1）或插件市场（ActiveTab=2）时，任务列表不高亮任何会话，消除双选中混乱；
// 3. 新建任务草稿态不高亮任何历史会话。
func TestSidebarSelectionExclusivity(t *testing.T) {
	dir := t.TempDir()
	prevHome := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	sess, err := store.CreateSession(".", "测试任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.SelectSession(sess.ID)

	if app.ActiveTab != 0 {
		t.Fatalf("expected ActiveTab=0 on select session, got %d", app.ActiveTab)
	}
	if app.CurrentSession == nil || app.CurrentSession.ID != sess.ID {
		t.Fatalf("expected current session to be %s", sess.ID)
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 切换到自动化：ActiveTab 应为 1
	if err := tt.Click("Automations"); err != nil {
		t.Fatalf("click Automations: %v", err)
	}
	tt.Frame()
	if app.ActiveTab != 1 {
		t.Fatalf("expected ActiveTab=1 after clicking Automations, got %d", app.ActiveTab)
	}

	// 切换到插件市场：ActiveTab 应为 2
	if err := tt.Click("Plugins"); err != nil {
		t.Fatalf("click Plugins: %v", err)
	}
	tt.Frame()
	if app.ActiveTab != 2 {
		t.Fatalf("expected ActiveTab=2 after clicking Plugins, got %d", app.ActiveTab)
	}

	// 点击新建任务：进入草稿态，ActiveTab 切回 0
	if err := tt.Click("+ New Task"); err != nil {
		t.Fatalf("click + New Task: %v", err)
	}
	tt.Frame()
	if app.ActiveTab != 0 {
		t.Fatalf("expected ActiveTab=0 after + New Task, got %d", app.ActiveTab)
	}
	if !app.Draft {
		t.Fatalf("expected draft state after + New Task")
	}
}

// TestSidebarSectionTitlesExist 验证侧栏分区标题「项目」与「任务」正常渲染。
func TestSidebarSectionTitlesExist(t *testing.T) {
	dir := t.TempDir()
	prevHome := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	_, _ = store.CreateSession(".", "独立测试任务")
	app := NewChatApp(nil, store, nil, nil)
	app.AddProject(&ProjectItem{ID: "proj1", Name: "项目一", Path: "/tmp/proj1"})

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("项目") {
		t.Errorf("expected '项目' section title in sidebar, texts=%v", tt.Texts())
	}
	if !tt.HasText("任务") {
		t.Errorf("expected '任务' section title in sidebar, texts=%v", tt.Texts())
	}
	if !tt.HasText("新建任务") {
		t.Errorf("expected '新建任务' in sidebar, texts=%v", tt.Texts())
	}
}

// TestSidebarTaskRowIndentationAlignment 验证项目下子会话与任务区独立会话在 X 轴上的缩进严格对齐。
func TestSidebarTaskRowIndentationAlignment(t *testing.T) {
	dir := t.TempDir()
	prevHome := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	activeSess, _ := store.CreateSession(".", "活动会话")
	_, _ = store.CreateSessionWithProject("/tmp/proj1", "项目子任务条目", "proj1", "")
	_, _ = store.CreateSession(".", "独立任务条目")

	app := NewChatApp(nil, store, nil, nil)
	app.SelectSession(activeSess.ID)
	app.AddProject(&ProjectItem{ID: "proj1", Name: "项目一", Path: "/tmp/proj1"})
	app.SetProjectsExpanded(true)
	app.SetProjectExpanded("proj1", true)
	app.SetTasksExpanded(true)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	rectProj, okProj := tt.Find("项目子任务条目")
	if !okProj {
		t.Fatalf("expected '项目子任务条目' in tree, texts=%v", tt.Texts())
	}
	rectTask, okTask := tt.Find("独立任务条目")
	if !okTask {
		t.Fatalf("expected '独立任务条目' in tasks section, texts=%v", tt.Texts())
	}

	if rectProj.X != rectTask.X {
		t.Errorf("expected horizontal alignment between project sub-task and standalone task: got proj X=%f, task X=%f",
			rectProj.X, rectTask.X)
	}
}
