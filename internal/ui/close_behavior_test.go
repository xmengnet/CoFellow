package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// TestHandleCloseRequest_UnsetAsksOnce 未设置时首次关闭必须询问，不能替用户决定。
func TestHandleCloseRequest_UnsetAsksOnce(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.CloseBehavior = config.BehaviorConfig{} // 未设置

	hide, ask, quit := app.HandleCloseRequest()
	if hide || quit {
		t.Fatalf("unset behavior must neither hide nor quit, got hide=%v quit=%v", hide, quit)
	}
	if !ask {
		t.Fatal("unset behavior must ask the user")
	}
	if !app.CloseConfirmPending() {
		t.Fatal("the close prompt should be open")
	}
}

// TestHandleCloseRequest_MinimizeHidesWithoutAsking 已选「最小化」时静默隐藏，
// 任务继续在后台跑。
func TestHandleCloseRequest_MinimizeHidesWithoutAsking(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CloseBehavior = config.BehaviorConfig{CloseAction: config.CloseActionMinimize}

	hide, ask, quit := app.HandleCloseRequest()
	if !hide || ask || quit {
		t.Fatalf("minimize should hide silently, got hide=%v ask=%v quit=%v", hide, ask, quit)
	}
	if app.CloseConfirmPending() {
		t.Fatal("no prompt should be shown when the behavior is set")
	}
}

// TestHandleCloseRequest_QuitQuitsWithoutAsking 已选「退出」时静默退出。
func TestHandleCloseRequest_QuitQuitsWithoutAsking(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CloseBehavior = config.BehaviorConfig{CloseAction: config.CloseActionQuit}

	hide, ask, quit := app.HandleCloseRequest()
	if hide || ask || !quit {
		t.Fatalf("quit should quit silently, got hide=%v ask=%v quit=%v", hide, ask, quit)
	}
}

// TestSetCloseBehavior_PersistsAndApplies 设置页选择必须写盘并立即生效。
func TestSetCloseBehavior_PersistsAndApplies(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	app.SetCloseBehavior(config.CloseActionMinimize)
	if app.CloseBehavior.CloseAction != config.CloseActionMinimize {
		t.Fatalf("UI fact not updated: %q", app.CloseBehavior.CloseAction)
	}
	if app.SettingsDraft.CloseAction != config.CloseActionMinimize {
		t.Fatalf("settings draft not updated: %q", app.SettingsDraft.CloseAction)
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Behavior.CloseAction != config.CloseActionMinimize {
		t.Fatalf("behavior not persisted: %q", cfg.Behavior.CloseAction)
	}

	// 再切到退出，确保覆盖写也正确。
	app.SetCloseBehavior(config.CloseActionQuit)
	cfg, err = config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Behavior.CloseAction != config.CloseActionQuit {
		t.Fatalf("behavior not updated: %q", cfg.Behavior.CloseAction)
	}
}

// TestCloseChoiceCallback_RecordsAndCloses 询问弹窗里的选择必须经回调交给宿主，
// 且弹窗关闭（不会重复执行）。
func TestCloseChoiceCallback_RecordsAndCloses(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.mu.Lock()
	app.closeConfirm.Open = true
	app.mu.Unlock()

	var choices []string
	app.OnCloseChoiceResolved = func(action string) { choices = append(choices, action) }

	app.setCloseChoiceFromConfirm(config.CloseActionQuit)

	if len(choices) != 1 || choices[0] != config.CloseActionQuit {
		t.Fatalf("host should be called once with quit, got %v", choices)
	}
	if app.CloseConfirmPending() {
		t.Fatal("prompt should be closed after the choice")
	}

	// 再选一次只产生一次回调（弹窗已关闭，不会有第二个弹窗）。
	app.setCloseChoiceFromConfirm(config.CloseActionMinimize)
	if len(choices) != 2 || choices[1] != config.CloseActionMinimize {
		t.Fatalf("second choice should be delivered once, got %v", choices)
	}
}

// TestCloseChoiceQuitPersists 选「退出」必须落盘：下次关闭直接退出不再询问。
func TestCloseChoiceQuitPersists(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	app.setCloseChoiceFromConfirm(config.CloseActionQuit)

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Behavior.CloseAction != config.CloseActionQuit {
		t.Fatalf("choice not persisted: %q", cfg.Behavior.CloseAction)
	}

	hide, ask, quit := app.HandleCloseRequest()
	if hide || ask || !quit {
		t.Fatalf("after choosing quit, close should quit silently: hide=%v ask=%v quit=%v", hide, ask, quit)
	}
}

// TestNormalizeCloseAction 未知值收敛为未设置（下次关闭重新询问）。
func TestNormalizeCloseAction(t *testing.T) {
	for _, in := range []string{"explode", "", "Minimize", "QUIT"} {
		if got := normalizeCloseAction(in); got != config.CloseActionUnset {
			t.Fatalf("normalize(%q) = %q, want unset", in, got)
		}
	}
	for _, in := range []string{config.CloseActionMinimize, config.CloseActionQuit} {
		if got := normalizeCloseAction(in); got != in {
			t.Fatalf("normalize(%q) = %q, want %q", in, got, in)
		}
	}
}

// TestRecentTasksForTray 托盘菜单的最近任务：按侧栏顺序、跳过归档、带运行态与未读。
func TestRecentTasksForTray(t *testing.T) {
	store := newUITestSessionStore(t)
	app := NewChatApp(nil, store, nil, nil)

	first, err := store.CreateSession(t.TempDir(), "项目A · 修复登录")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	second, err := store.CreateSession(t.TempDir(), "写周报")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	archived, err := store.CreateSession(t.TempDir(), "已归档任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.SetSessionArchived(archived.ID, true); err != nil {
		t.Fatalf("SetSessionArchived: %v", err)
	}
	if err := store.SetSessionUnread(second.ID, true); err != nil {
		t.Fatalf("SetSessionUnread: %v", err)
	}
	// 让 first 更新更晚，确保它排在前面（ListSessions 按 UpdatedAt 倒序）。
	if err := store.SetSessionUnread(first.ID, true); err != nil {
		t.Fatalf("SetSessionUnread: %v", err)
	}
	if err := store.SetSessionUnread(first.ID, false); err != nil {
		t.Fatalf("SetSessionUnread: %v", err)
	}

	tasks := app.RecentTasksForTray(2)
	if len(tasks) != 2 {
		t.Fatalf("expected 2 tasks (limit), got %d", len(tasks))
	}
	for _, task := range tasks {
		if task.ID == archived.ID {
			t.Fatal("archived sessions must not appear in the tray menu")
		}
		if task.Title == "" {
			t.Fatal("task title must not be empty")
		}
	}

	// 未读标记必须传出去（托盘用 ● 显示）。
	foundUnread := false
	for _, task := range tasks {
		if task.ID == second.ID && task.Unread {
			foundUnread = true
		}
	}
	if !foundUnread {
		t.Fatalf("unread flag lost for %q: %+v", second.ID, tasks)
	}
}

// TestRecentTasksForTray_LimitAndEmpty 边界：limit<=0 或没有存储时返回空。
func TestRecentTasksForTray_LimitAndEmpty(t *testing.T) {
	if tasks := NewChatApp(nil, nil, nil, nil).RecentTasksForTray(3); len(tasks) != 0 {
		t.Fatalf("no store should yield no tasks, got %d", len(tasks))
	}
	store := newUITestSessionStore(t)
	app := NewChatApp(nil, store, nil, nil)
	if _, err := store.CreateSession(t.TempDir(), "任务"); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if tasks := app.RecentTasksForTray(0); len(tasks) != 0 {
		t.Fatalf("limit 0 should yield no tasks, got %d", len(tasks))
	}
}
