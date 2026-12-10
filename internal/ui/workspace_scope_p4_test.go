package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/internal/session"
)

// TestUIScopeFollowsCurrentSession: P4 起 UI 的作用域展示（插件启停、自动化
// 默认工作区）跟随「当前显示的会话」，而不是最近一次重绑的全局目录。
func TestUIScopeFollowsCurrentSession(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	// 模拟上一次 UI 重绑停在别的项目。
	app.boundProjectPath = "/old/project"
	app.boundWorkspacePath = "/old/workspace"
	app.CurrentSession = &session.Session{
		WorkspacePath: "/new/worktree",
		ProjectRoot:   "/new/project",
	}

	if got, want := app.activePluginScopeKey(), plugin.NormalizeWorkspaceKey("/new/project"); got != want {
		t.Errorf("activePluginScopeKey = %q, want the current session's project %q", got, want)
	}
	if got := app.automationWorkspace(); got != "/new/worktree" {
		t.Errorf("automationWorkspace = %q, want the current session's workspace", got)
	}
}

// TestUIScopeFollowsDraftTarget: 草稿态没有当前会话时，插件作用域跟随
// 草稿已选的工作区/项目，而不是默认目录。
func TestUIScopeFollowsDraftTarget(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = nil
	app.DraftProjectID = ""
	app.DraftWorkspacePath = "/draft/workspace"
	if got, want := app.activePluginScopeKey(), plugin.NormalizeWorkspaceKey("/draft/workspace"); got != want {
		t.Errorf("activePluginScopeKey = %q, want the draft workspace %q", got, want)
	}
}
