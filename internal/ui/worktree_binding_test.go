package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/session"
)

// configAppHomeForLayoutTest 返回当前 AppHome（withTempHome 已把它钉到临时目录）。
func configAppHomeForLayoutTest() string {
	return config.AppHome()
}

// TestWorkspacePathForSessionUsesWorktreeCwd 覆盖 worktree 会话的执行目录：
// 工具/终端/Git 面板必须落在 worktree 内的 cwd，不能被项目路径覆盖，
// 否则工具会去改主 checkout（原版 §3.7 的核心约束）。
func TestWorkspacePathForSessionUsesWorktreeCwd(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	projectPath := "/repo"
	app.Projects = []*ProjectItem{{ID: "p1", Name: "repo", Path: projectPath}}

	wtPath := "/data/worktrees/hash/3f2a/repo"
	meta := session.SessionMeta{
		ID:            "sess_wt",
		WorkspacePath: wtPath,
		ProjectID:     "p1",
		ProjectRoot:   projectPath,
		WorktreeRoot:  wtPath,
	}

	if got := app.workspacePathForSession(meta); got != wtPath {
		t.Fatalf("workspacePathForSession = %q, want worktree cwd %q", got, wtPath)
	}
	// 项目主目录仍是源仓库（记忆与项目设置按它推导）。
	if got := app.projectPathForSession(meta); got != projectPath {
		t.Fatalf("projectPathForSession = %q, want project root %q", got, projectPath)
	}
}

// TestWorkspacePathForSessionNormalTaskMatchesProjectRoot 覆盖普通任务：
// 执行目录与项目目录相同，行为与改造前一致。
func TestWorkspacePathForSessionNormalTaskMatchesProjectRoot(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Projects = []*ProjectItem{{ID: "p1", Name: "repo", Path: "/repo"}}

	meta := session.SessionMeta{ID: "sess_plain", WorkspacePath: "/repo", ProjectID: "p1"}
	if got := app.workspacePathForSession(meta); got != "/repo" {
		t.Fatalf("workspacePathForSession = %q, want /repo", got)
	}
	if got := app.projectPathForSession(meta); got != "/repo" {
		t.Fatalf("projectPathForSession = %q, want /repo", got)
	}
}

// TestMemoryHashUsesProjectRootNotWorktree 覆盖 Phase 3 最关键的一条：
// worktree 会话的记忆库必须与源仓库共用同一个哈希，不能每个 worktree 一份空白记忆。
func TestMemoryHashUsesProjectRootNotWorktree(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	projectPath := "/repo"
	wtPath := "/data/worktrees/hash/3f2a/repo"
	app.Projects = []*ProjectItem{{ID: "p1", Name: "repo", Path: projectPath}}

	meta := session.SessionMeta{
		ID:            "sess_wt",
		WorkspacePath: wtPath,
		ProjectID:     "p1",
		ProjectRoot:   projectPath,
		WorktreeRoot:  wtPath,
	}

	// resolveCurrentProjectRoot 走 projectPathForSession，因此哈希必须等于源仓库的哈希。
	app.CurrentSession = &session.Session{
		ID:            meta.ID,
		WorkspacePath: meta.WorkspacePath,
		ProjectID:     meta.ProjectID,
		ProjectRoot:   meta.ProjectRoot,
		WorktreeRoot:  meta.WorktreeRoot,
	}
	gotHash := store.ComputeProjectHash(app.resolveCurrentProjectRoot())
	wantHash := store.ComputeProjectHash(projectPath)
	if gotHash != wantHash {
		t.Fatalf("memory hash = %q, want project-root hash %q (worktree must share project memory)",
			gotHash, wantHash)
	}
	// 对照：按 worktree 路径算会得到不同的哈希（这正是旧行为的缺陷）。
	if store.ComputeProjectHash(wtPath) == wantHash {
		t.Skip("worktree and project hash collide in this fixture; assertion is vacuous")
	}
}

// TestApplyWorktreeToSessionRecordsPlacement 覆盖写回逻辑：
// 会话的 WorkspacePath 变 worktree，ProjectRoot/WorktreeRoot 成对写入。
func TestApplyWorktreeToSessionRecordsPlacement(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	sess := &session.Session{ID: "sess_x", WorkspacePath: "/repo", ProjectID: "p1"}

	app.ApplyWorktreeToSession(sess, "/repo", "/data/worktrees/hash/3f2a/repo", "creation log\n")

	if sess.WorkspacePath != "/data/worktrees/hash/3f2a/repo" {
		t.Fatalf("WorkspacePath = %q, want worktree cwd", sess.WorkspacePath)
	}
	if sess.ProjectRoot != "/repo" {
		t.Fatalf("ProjectRoot = %q, want /repo", sess.ProjectRoot)
	}
	if sess.WorktreeRoot != "/data/worktrees/hash/3f2a/repo" {
		t.Fatalf("WorktreeRoot = %q, want worktree path", sess.WorktreeRoot)
	}
	// ProjectPath 必须回到源仓库（供记忆/设置使用）。
	if got := sess.ProjectPath(); got != "/repo" {
		t.Fatalf("ProjectPath() = %q, want /repo", got)
	}
}

// TestProjectWorktreeLayoutIsScopedPerProject 覆盖布局：
// 不同项目的 worktree 目录彼此隔离（按项目哈希分目录）。
func TestProjectWorktreeLayoutIsScopedPerProject(t *testing.T) {
	withTempHome(t)

	a := projectWorktreeLayout("/repo-a")
	b := projectWorktreeLayout("/repo-b")
	if a.Root == b.Root {
		t.Fatalf("different projects must not share a worktree root: %q", a.Root)
	}
	// 必须是绝对路径（不污染源仓库同级目录）。
	if !filepath.IsAbs(a.Root) {
		t.Fatalf("worktree root must be absolute, got %q", a.Root)
	}
	// 必须落在应用数据目录下（而不是用户家目录根或仓库旁边）。
	if !strings.HasPrefix(a.Root, configAppHomeForLayoutTest()) {
		t.Fatalf("worktree root %q should live under the app home %q", a.Root, configAppHomeForLayoutTest())
	}
}
