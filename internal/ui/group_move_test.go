package ui

import (
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/session"
)

// 回归：任务右键「移动到分组」必须使用真实分组（Session.GroupID），
// 并且点击后落盘；「⋯」必须与右键共用项目菜单。
// 规范：docs/ui/sidebar-task-groups-spec.md。

func newGroupMenuTestApp(t *testing.T) (*ChatApp, session.Store, *session.Session) {
	t.Helper()
	useTempAppHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	target, err := store.CreateSession(".", "任务乙")
	if err != nil {
		t.Fatalf("create target session: %v", err)
	}
	if _, err := store.CreateSessionWithProject(".", "任务甲", "", "甲组"); err != nil {
		t.Fatalf("create grouped session: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.SetSidebarView(SidebarViewProjects)
	app.SetTasksExpanded(true)
	return app, store, target
}

func TestSidebarGroupOptions(t *testing.T) {
	metas := []session.SessionMeta{
		{ID: "a", GroupID: "beta"},
		{ID: "b", GroupID: "alpha"},
		{ID: "c", GroupID: " alpha "}, // 去重前先 TrimSpace
		{ID: "d", GroupID: ""},
		{ID: "e", GroupID: "gamma", Archived: true}, // 归档会话上的组名也保留
	}
	got := SidebarGroupOptions(metas)
	want := []string{"alpha", "beta", "gamma"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SidebarGroupOptions = %v, want %v", got, want)
	}
	if len(SidebarGroupOptions(nil)) != 0 {
		t.Fatal("no sessions should yield no group options")
	}
}

func TestTaskContextMenuMovesToRealGroup(t *testing.T) {
	app, store, target := newGroupMenuTestApp(t)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if err := tt.RightClick("任务乙"); err != nil {
		t.Fatalf("right click task: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("移动到分组") {
		t.Fatalf("move-to-group entry missing; texts: %v", tt.Texts())
	}

	rect, ok := tt.Find("移动到分组")
	if !ok {
		t.Fatal("move-to-group entry not found")
	}
	tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tt.Advance(150 * time.Millisecond)
	tt.Frame()

	// 硬编码分组是这次修复前的假数据，必须彻底消失。
	if tt.HasText("核心工具") || tt.HasText("杂项研究") || tt.HasText("临时任务") {
		t.Fatalf("hardcoded groups still rendered; texts: %v", tt.Texts())
	}
	if !tt.HasText("甲组") {
		t.Fatalf("real group missing from submenu; texts: %v", tt.Texts())
	}

	if err := tt.Click("甲组"); err != nil {
		t.Fatalf("click group: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	sess, err := store.LoadSession(target.ID)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	if sess.GroupID != "甲组" {
		t.Fatalf("GroupID = %q, want 甲组", sess.GroupID)
	}

	// 再次打开子菜单：已有分组时出现「移出分组」，移出后回到未分组。
	if err := tt.RightClick("任务乙"); err != nil {
		t.Fatalf("right click task again: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	rect, ok = tt.Find("移动到分组")
	if !ok {
		t.Fatal("move-to-group entry not found on second open")
	}
	tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("移出分组") {
		t.Fatalf("remove-from-group entry missing; texts: %v", tt.Texts())
	}
	if err := tt.Click("移出分组"); err != nil {
		t.Fatalf("click remove from group: %v", err)
	}
	tt.Frame()
	sess, err = store.LoadSession(target.ID)
	if err != nil {
		t.Fatalf("load session after remove: %v", err)
	}
	if sess.GroupID != "" {
		t.Fatalf("GroupID after remove = %q, want empty", sess.GroupID)
	}

	// 分组的可见位置是「按分组」视图（先切回有组的状态，验证可见性）。
	if !app.MoveSessionToGroup(target.ID, "甲组") {
		t.Fatal("move back to group failed")
	}
	app.SetSidebarView(SidebarViewGrouped)
	tt.Frame()
	if !tt.HasText("甲组") || !tt.HasText("任务乙") {
		t.Fatalf("grouped view missing moved task; texts: %v", tt.Texts())
	}
}

func TestMoveSessionToProject(t *testing.T) {
	app, store, target := newGroupMenuTestApp(t)
	proj := &ProjectItem{ID: "proj-move-test", Name: "迁移目标项目", Path: t.TempDir()}
	app.AddProject(proj)

	// 1. 移动到有效项目
	ok := app.MoveSessionToProject(target.ID, proj.ID)
	if !ok {
		t.Fatal("MoveSessionToProject failed")
	}
	sess, err := store.LoadSession(target.ID)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	if sess.ProjectID != proj.ID {
		t.Fatalf("ProjectID = %q, want %q", sess.ProjectID, proj.ID)
	}

	// 2. 移出项目（变成独立任务）
	ok = app.MoveSessionToProject(target.ID, "")
	if !ok {
		t.Fatal("MoveSessionToProject out failed")
	}
	sess, err = store.LoadSession(target.ID)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	if sess.ProjectID != "" {
		t.Fatalf("ProjectID = %q, want empty", sess.ProjectID)
	}

	// 3. 移动到不存在的项目失败
	ok = app.MoveSessionToProject(target.ID, "non-existent-proj")
	if ok {
		t.Fatal("MoveSessionToProject to non-existent project should return false")
	}
}

func TestTaskContextMenuCreateGroupMovesTask(t *testing.T) {
	app, store, target := newGroupMenuTestApp(t)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if err := tt.RightClick("任务乙"); err != nil {
		t.Fatalf("right click task: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	rect, ok := tt.Find("移动到分组")
	if !ok {
		t.Fatal("move-to-group entry not found")
	}
	tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tt.Advance(150 * time.Millisecond)
	tt.Frame()

	if err := tt.Click("新建分组…"); err != nil {
		t.Fatalf("click new group: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !app.CreateGroupModalOpen {
		t.Fatalf("new group modal did not open; texts: %v", tt.Texts())
	}

	tt.Type("工作")
	tt.Frame()
	if err := tt.Click("创建"); err != nil {
		t.Fatalf("click create: %v", err)
	}
	tt.Frame()

	sess, err := store.LoadSession(target.ID)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	if sess.GroupID != "工作" {
		t.Fatalf("GroupID = %q, want 工作", sess.GroupID)
	}
	if app.CreateGroupModalOpen {
		t.Fatal("modal should close after successful move")
	}
}

func TestProjectMoreButtonOpensSharedContextMenu(t *testing.T) {
	useTempAppHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.SetSidebarView(SidebarViewProjects)
	proj := &ProjectItem{ID: "proj-more-test", Name: "菜单测试项目", Path: t.TempDir()}
	app.AddProject(proj)
	app.SetProjectsExpanded(true)
	app.SetProjectExpanded(proj.ID, true)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	rect, ok := tt.Find("菜单测试项目")
	if !ok {
		t.Fatalf("project row not found; texts: %v", tt.Texts())
	}
	// 「⋯」只在项目行 hover 时渲染，先把指针移到行上。
	tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tt.Frame()
	if !tt.HasText("更多") {
		t.Fatalf("hover more button missing; texts: %v", tt.Texts())
	}

	if err := tt.Click("更多"); err != nil {
		t.Fatalf("click more: %v", err)
	}
	tt.Frame()
	if !tt.HasText("移除项目") || !tt.HasText("管理项目...") {
		t.Fatalf("project menu did not open from more button; texts: %v", tt.Texts())
	}
	if !app.IsProjectExpanded(proj.ID) {
		t.Fatal("clicking the more button must not collapse the project")
	}
}

// 回归：项目行的其它悬停图标（查看文件 / 新建任务）不得弹出右键菜单。
//
// 曾经的实现里「点了某个悬停图标」和「翻转菜单 open」共用一个 bool，
// 于是点「查看文件」「+」也会把项目上下文菜单打开，看起来像右键。
// 规范：docs/ui/sidebar-task-groups-spec.md（悬停「⋯」与右键菜单等价，其它图标不弹菜单）。
func TestProjectHoverActionsDoNotOpenContextMenu(t *testing.T) {
	useTempAppHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.SetSidebarView(SidebarViewProjects)
	proj := &ProjectItem{ID: "proj-hover-only-test", Name: "悬停图标测试项目", Path: t.TempDir()}
	app.AddProject(proj)
	app.SetProjectsExpanded(true)
	app.SetProjectExpanded(proj.ID, true)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	rect, ok := tt.Find("悬停图标测试项目")
	if !ok {
		t.Fatalf("project row not found; texts: %v", tt.Texts())
	}
	// 悬停图标只在项目行 hover 时渲染。
	tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tt.Frame()

	// 前置条件：菜单此刻必须关着。这样下面 tt.Click("查看文件") 命中的
	// 一定是悬停图标本身（菜单项此时尚未渲染），不会点到同名菜单项。
	if tt.HasText("移除项目") {
		t.Fatalf("project menu must be closed before the hover-icon click; texts: %v", tt.Texts())
	}
	if err := tt.Click("查看文件"); err != nil {
		t.Fatalf("click view files icon: %v", err)
	}
	tt.Frame()

	// 正向断言：动作确实生效，证明点击命中的是悬停图标而不是别处。
	// 否则「点击落空」也能让下面「菜单没开」通过，测试就空转了。
	// 「查看文件」现在打开侧栏 Review（OpenChangesTab），不再切换主视图 Tab。
	if !app.SidePaneOpen {
		t.Fatalf("clicking 查看文件 should open the side pane review")
	}
	if tt.HasText("移除项目") || tt.HasText("管理项目...") {
		t.Fatalf("clicking 查看文件 must not open the project context menu; texts: %v", tt.Texts())
	}
	if !app.IsProjectExpanded(proj.ID) {
		t.Fatal("clicking 查看文件 must not collapse the project")
	}
}

func TestProjectRightClickStillOpensSharedContextMenu(t *testing.T) {
	useTempAppHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.SetSidebarView(SidebarViewProjects)
	proj := &ProjectItem{ID: "proj-right-click-test", Name: "右键测试项目", Path: t.TempDir()}
	app.AddProject(proj)
	app.SetProjectsExpanded(true)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if err := tt.RightClick("右键测试项目"); err != nil {
		t.Fatalf("right click project: %v", err)
	}
	tt.Frame()
	if !tt.HasText("移除项目") {
		t.Fatalf("right click did not open project menu; texts: %v", tt.Texts())
	}
}
