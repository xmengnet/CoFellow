package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
)

// useTempAppHome 把应用根目录重定向到临时目录，并在用例结束时还原。
// 用 config.SetCustomAppHome 而不是 COFELLOW_HOME：AppHome 有进程级缓存，
// 只设环境变量在包内其他用例先读过根目录时不会生效。
func useTempAppHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(dir)
	// 收尾顺序必须显式写在一个 Cleanup 里（t.Cleanup 后进先出）：
	//   1. 等后台写盘落完 → 2. 还原 AppHome → 3. t.TempDir 自行删目录。
	// 不等待时写盘会落在目录被删之后，表现为
	// "TempDir RemoveAll cleanup: directory not empty"。
	t.Cleanup(func() {
		WaitBackgroundWrites()
		config.SetCustomAppHome(prev)
	})
	return dir
}

// 侧栏折叠偏好必须在重启后恢复（docs/ui-reference/02-sidebar.md §7「视图切换…存偏好」）。
func TestSidebarStatePersistsAcrossRestart(t *testing.T) {
	tmpDir := useTempAppHome(t)

	sessStore, err := session.NewSessionStore(filepath.Join(tmpDir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	// 冷启动时没有任何会话：应进入草稿态，且不落盘空任务。
	app := NewChatApp(nil, sessStore, nil, nil)
	if !app.Draft {
		t.Fatal("expected draft state on a fresh profile")
	}
	if list, _ := sessStore.ListSessions(); len(list) != 0 {
		t.Fatalf("expected no sessions on startup, got %d", len(list))
	}

	// 改折叠状态：项目分区收起，xiaobawang 展开，ZCode 收起。
	app.SetProjectsExpanded(false)
	app.SetProjectExpanded("xiaobawang", true)
	app.SetProjectExpanded("ZCode", false)
	if _, err := os.Stat(filepath.Join(tmpDir, "ui-state.json")); err != nil {
		t.Fatalf("expected ui-state.json to be written: %v", err)
	}

	// 重新构造一个 App 模拟重启：状态应恢复。
	restarted := NewChatApp(nil, sessStore, nil, nil)
	if restarted.ProjectsExpanded {
		t.Error("projects section expanded state not restored")
	}
	if !restarted.IsProjectExpanded("xiaobawang") {
		t.Errorf("xiaobawang should stay expanded, got %v", restarted.ExpandedProjects)
	}
	if restarted.IsProjectExpanded("ZCode") {
		t.Errorf("ZCode should stay collapsed, got %v", restarted.ExpandedProjects)
	}

	// 模拟手动移除/移走 ui-state.json，验证纯 SQLite 依然能恢复状态与草稿
	uiStateFile := filepath.Join(tmpDir, "ui-state.json")
	if err := os.Remove(uiStateFile); err != nil {
		t.Fatalf("remove ui-state.json: %v", err)
	}
	// 写入一个测试草稿并仅落盘至 SQLite
	restarted.InputDrafts["sess_123"] = "未发送的草稿内容"
	restarted.SaveDrafts()
	_ = os.Remove(uiStateFile) // 再次删除以确保仅有 SQLite

	thirdApp := NewChatApp(nil, sessStore, nil, nil)
	if thirdApp.InputDrafts["sess_123"] != "未发送的草稿内容" {
		t.Errorf("expected draft to survive from SQLite without JSON file, got %q", thirdApp.InputDrafts["sess_123"])
	}
	if thirdApp.ProjectsExpanded {
		t.Error("projects section expanded state not restored from SQLite")
	}
}

// 首启标记必须是单调事实：已在本进程完成的引导，不能被另一个启动更早、
// 仍持有 onboardingDone=false 快照的实例（或旧构建）在保存侧栏时写回 false。
func TestOnboardingDoneSurvivesStaleSidebarSave(t *testing.T) {
	useTempAppHome(t)

	stale := NewChatApp(nil, nil, nil, nil)
	stale.EnableOnboarding()
	done := NewChatApp(nil, nil, nil, nil)
	done.EnableOnboarding()
	done.completeOnboarding()

	if stale.onboardingDone {
		t.Fatal("stale app unexpectedly started with onboardingDone=true")
	}
	// 模拟旧进程退出时的整份侧栏快照落盘。
	stale.SaveDrafts()

	restarted := NewChatApp(nil, nil, nil, nil)
	restarted.EnableOnboarding()
	if !restarted.onboardingDone {
		t.Fatal("onboardingDone was reset by a stale sidebar snapshot")
	}

	db, err := openProjectsDBLocked()
	if err != nil {
		t.Fatalf("openProjectsDBLocked: %v", err)
	}
	defer db.Close()
	var doneValue int
	if err := db.QueryRow("SELECT onboarding_done FROM ui_settings WHERE id = 1").Scan(&doneValue); err != nil {
		t.Fatalf("read onboarding_done: %v", err)
	}
	if doneValue != 1 {
		t.Fatalf("onboarding_done = %d, want 1", doneValue)
	}

	data, err := os.ReadFile(sidebarStatePath())
	if err != nil {
		t.Fatalf("read ui-state.json: %v", err)
	}
	var legacy sidebarState
	if err := json.Unmarshal(data, &legacy); err != nil {
		t.Fatalf("decode ui-state.json: %v", err)
	}
	if !legacy.OnboardingDone {
		t.Fatal("ui-state.json onboardingDone was reset by a stale snapshot")
	}
}

// SQLite 行被旧版本写成 false 时，兼容 JSON 的 true 仍应让引导保持已完成。
func TestOnboardingDoneFallsBackToLegacyTrue(t *testing.T) {
	useTempAppHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.EnableOnboarding()
	app.completeOnboarding()

	db, err := openProjectsDBLocked()
	if err != nil {
		t.Fatalf("openProjectsDBLocked: %v", err)
	}
	if _, err := db.Exec("UPDATE ui_settings SET onboarding_done = 0 WHERE id = 1"); err != nil {
		_ = db.Close()
		t.Fatalf("reset onboarding_done: %v", err)
	}
	_ = db.Close()

	restarted := NewChatApp(nil, nil, nil, nil)
	restarted.EnableOnboarding()
	if !restarted.onboardingDone {
		t.Fatal("legacy ui-state.json onboardingDone=true should survive a stale SQLite row")
	}
}

// 「折叠全部项目」按钮必须可切换：有展开项时全收起，全收起后再点全展开。
func TestToggleAllProjectsSwitchesBothWays(t *testing.T) {
	useTempAppHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	// 项目来自用户清单而非出厂种子，这里显式建两个项目。
	app.AddProject(&ProjectItem{ID: "ZCode", Name: "ZCode", Path: "/home/dev/VSCode/ZCode"})
	app.AddProject(&ProjectItem{ID: "mygo", Name: "mygo", Path: "/home/dev/VSCode/mygo"})
	app.SetProjectExpanded("ZCode", true)

	app.ToggleAllProjects()
	if app.AnyProjectExpanded() {
		t.Errorf("expected every project collapsed, got %v", app.ExpandedProjects)
	}

	app.ToggleAllProjects()
	if !app.AnyProjectExpanded() {
		t.Errorf("expected every project expanded, got %v", app.ExpandedProjects)
	}
	for _, p := range app.Projects {
		if !app.IsProjectExpanded(p.ID) {
			t.Errorf("project %q should be expanded", p.ID)
		}
	}
}

// 新建任务必须先进入草稿态，首条 Prompt 提交时才创建会话，避免空任务堆积。
func TestDraftCreatesSessionOnlyOnSubmit(t *testing.T) {
	tmpDir := useTempAppHome(t)

	sessStore, err := session.NewSessionStore(filepath.Join(tmpDir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	app := NewChatApp(nil, sessStore, nil, nil)
	app.NewTaskWithProject("ZCode", "ZCode", "/home/dev/VSCode/ZCode")

	if !app.Draft {
		t.Fatal("expected draft state after NewTaskWithProject")
	}
	if app.CurrentSession != nil {
		t.Fatalf("draft must not hold a session, got %+v", app.CurrentSession)
	}
	if list, _ := sessStore.ListSessions(); len(list) != 0 {
		t.Fatalf("draft must not persist a session, got %d", len(list))
	}

	app.SubmitPrompt("检查当前分支的未提交改动")

	if app.Draft {
		t.Fatal("draft should be committed after the first prompt")
	}
	list, err := sessStore.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected exactly 1 session after commit, got %d", len(list))
	}
	if list[0].ProjectID != "ZCode" {
		t.Errorf("expected session owned by ZCode, got %q", list[0].ProjectID)
	}
	if list[0].Title != "ZCode · 检查当前分支的未提交改动" {
		t.Errorf("unexpected auto title: %q", list[0].Title)
	}

	saved, err := sessStore.LoadSession(list[0].ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(saved.Messages) != 1 || saved.Messages[0].Content.Text != "检查当前分支的未提交改动" {
		t.Errorf("expected first prompt recorded once, got %+v", saved.Messages)
	}
}

// 项目区与会话区互斥：项目内会话只出现在项目下，独立任务只在任务区。
func TestProjectAndTaskPartitionsAreExclusive(t *testing.T) {
	tmpDir := useTempAppHome(t)

	sessStore, err := session.NewSessionStore(filepath.Join(tmpDir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	owned, err := sessStore.CreateSessionWithProject("/home/dev/VSCode/ZCode", "项目任务", "ZCode", "对话")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	standalone, err := sessStore.CreateSession(".", "独立任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	app := NewChatApp(nil, sessStore, nil, nil)
	// 项目清单没有出厂种子，测试要显式登记项目（对齐真实用户新建项目的路径）。
	app.AddProject(&ProjectItem{ID: "ZCode", Name: "ZCode", Path: "/home/dev/VSCode/ZCode"})
	metas, _ := sessStore.ListSessions()

	var projectSide, taskSide []string
	for _, m := range metas {
		if m.ProjectID == "" {
			taskSide = append(taskSide, m.ID)
		} else {
			projectSide = append(projectSide, m.ID)
		}
	}
	if len(projectSide) != 1 || projectSide[0] != owned.ID {
		t.Errorf("project partition wrong: %v", projectSide)
	}
	if len(taskSide) != 1 || taskSide[0] != standalone.ID {
		t.Errorf("task partition wrong: %v", taskSide)
	}
	if app.GetProject("ZCode") == nil {
		t.Fatal("ZCode project should exist")
	}
}

// 独立任务的工作目录必须是应用专属数据目录下的 workspace，绝不能是启动目录 "."。
func TestNewStandaloneTaskWorkspaceDir(t *testing.T) {
	useTempAppHome(t)
	expectedDir := config.DefaultWorkspaceDir()

	sessStore, err := session.NewSessionStore(filepath.Join(config.AppHome(), "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	app := NewChatApp(nil, sessStore, nil, nil)
	app.NewTask()

	if !app.Draft {
		t.Fatal("expected draft state after NewTask")
	}
	if app.DraftWorkspacePath != expectedDir {
		t.Fatalf("expected DraftWorkspacePath %q, got %q", expectedDir, app.DraftWorkspacePath)
	}

	app.SubmitPrompt("测试独立任务工作区")
	if app.CurrentSession == nil {
		t.Fatal("expected current session to be created")
	}
	if filepath.Dir(app.CurrentSession.WorkspacePath) != expectedDir {
		t.Fatalf("expected session WorkspacePath to be a subdirectory in %q, got %q", expectedDir, app.CurrentSession.WorkspacePath)
	}
	if _, err := os.Stat(app.CurrentSession.WorkspacePath); os.IsNotExist(err) {
		t.Fatalf("expected workspace directory %q to be created", app.CurrentSession.WorkspacePath)
	}
}

// 侧栏任务分区头部的「+ 新建任务」按钮点击后进入草稿态并展开任务列表。
func TestTasksSectionNewTaskButton(t *testing.T) {
	useTempAppHome(t)
	sessStore, err := session.NewSessionStore(filepath.Join(config.AppHome(), "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	app := NewChatApp(nil, sessStore, nil, nil)
	app.SetTasksExpanded(false)

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()

	// 「+」只在悬停「任务」标题时出现。
	if rect, ok := tt.Find("任务"); ok {
		tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
		tt.Frame()
		tt.Frame()
	}

	btn, ok := tt.AccessByRole(ui.RoleButton, "新建任务")
	if !ok {
		t.Fatal("missing '新建任务' button in tasks section")
	}
	tt.ClickAt(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
	tt.Frame()

	if !app.Draft {
		t.Fatal("expected draft state after clicking '新建任务'")
	}
	if !app.TasksExpanded {
		t.Fatal("expected tasks section to be expanded after clicking '新建任务'")
	}
	if app.DraftWorkspacePath != config.DefaultWorkspaceDir() {
		t.Fatalf("expected DraftWorkspacePath %q, got %q", config.DefaultWorkspaceDir(), app.DraftWorkspacePath)
	}
}
