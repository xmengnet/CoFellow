package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/worktree"
)

// 会话开头的「已创建 worktree」卡片：默认展开显示创建日志，可折叠/再展开。
func TestWorktreeCreationCardExpandsAndCollapses(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	log := "[info] Starting worktree creation\n" +
		"Preparing worktree (detached HEAD 986670e)\n" +
		"HEAD is now at 986670e feat(web): 测试提交\n" +
		"Worktree created at /tmp/worktrees/abc1/CoFellow\n"
	app.CurrentSession = &session.Session{
		ID:           "sess-wt",
		Title:        "worktree 任务",
		ProjectRoot:  "/repo/CoFellow",
		WorktreeRoot: "/tmp/worktrees/abc1/CoFellow",
		WorktreeLog:  log,
	}
	app.Messages = []*ChatMessageItem{{
		ID:   1,
		Role: types.RoleUser,
		Text: "看看图片",
	}}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("已创建 worktree") {
		t.Fatal("worktree card header should show at the start of the conversation")
	}
	if !tt.HasText("Worktree created at /tmp/worktrees/abc1/CoFellow") {
		t.Fatal("worktree card should show the creation log by default")
	}

	if err := tt.Click("Collapse worktree creation"); err != nil {
		t.Fatalf("collapse: %v", err)
	}
	tt.Frame()
	if tt.HasText("Worktree created at /tmp/worktrees/abc1/CoFellow") {
		t.Fatal("collapsed card should hide the creation log")
	}
	if !tt.HasText("已创建 worktree") {
		t.Fatal("collapsed card should keep its header")
	}

	if err := tt.Click("Expand worktree creation"); err != nil {
		t.Fatalf("expand: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Worktree created at /tmp/worktrees/abc1/CoFellow") {
		t.Fatal("expanded card should show the creation log again")
	}
}

// 没有 worktree 的普通会话不渲染创建卡。
func TestWorktreeCardHiddenForPlainSession(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess-plain", Title: "普通任务"}
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleUser, Text: "你好"}}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if tt.HasText("已创建 worktree") {
		t.Fatal("plain sessions must not show a worktree creation card")
	}
}

// 侧栏任务行的 worktree 图标：悬停后弹出项目 / 路径 / 最近活动 / 分支面板。
func TestSidebarWorktreeBadgeShowsInfoOnHover(t *testing.T) {
	app, store := newSidebarTestApp(t)

	// 手工搭一个 worktree 的 .git 指针，让分支行不依赖 git 可执行文件。
	gitDir := filepath.Join(t.TempDir(), "gitdir")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/feat/worktree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wtRoot := filepath.Join(t.TempDir(), "worktrees", "abc1", "CoFellow")
	if err := os.MkdirAll(wtRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtRoot, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sess, err := store.CreateSession(wtRoot, "worktree 任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.ProjectRoot = filepath.Join(t.TempDir(), "CoFellow")
	sess.WorktreeRoot = wtRoot
	sess.WorktreeLog = "[info] Starting worktree creation\n"
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("worktree 任务") {
		t.Fatal("sidebar should list the session")
	}

	r, ok := tt.Find("worktree 信息")
	if !ok {
		t.Fatal("sidebar row should show the worktree badge")
	}
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Advance(700 * time.Millisecond)
	tt.Frame()

	for _, want := range []string{"CoFellow · abc1", "最近活动", "feat/worktree"} {
		if !tt.HasText(want) {
			t.Errorf("hover panel should show %q, texts: %v", want, tt.Texts())
		}
	}
}

// 创建日志的格式化：首尾两行由应用补上，中间保留 git 原始输出。
func TestWorktreeCreationLogFormat(t *testing.T) {
	log := worktreeCreationLog(&worktree.CreateResult{
		Path:   "/tmp/wt/repo",
		Head:   "986670e",
		Output: "Preparing worktree (detached HEAD 986670e)\nHEAD is now at 986670e test\n",
	})
	lines := strings.Split(strings.TrimRight(log, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("creation log lines = %v, want 4", lines)
	}
	if lines[0] != "[info] Starting worktree creation" {
		t.Errorf("first line = %q", lines[0])
	}
	if lines[3] != "Worktree created at /tmp/wt/repo" {
		t.Errorf("last line = %q", lines[3])
	}
	if worktreeCreationLog(nil) != "" {
		t.Error("nil result should produce an empty log")
	}
}
