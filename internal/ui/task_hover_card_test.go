package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// writeGitHead 在 dir 下造一个最小 Git 仓库（只写 .git/HEAD），
// 让悬停卡片的分支行不依赖 git 可执行文件。
func writeGitHead(t *testing.T, dir, head string) {
	t.Helper()
	gitDir := filepath.Join(dir, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte(head), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 普通会话行悬停后，在右侧显示工作区名、路径、最近活动与当前分支。
func TestSidebarTaskRowHoverCardShowsWorkspaceInfo(t *testing.T) {
	app, store := newSidebarTestApp(t)

	repo := filepath.Join(t.TempDir(), "CoFellowDemo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	writeGitHead(t, repo, "ref: refs/heads/feat/hover\n")

	sess, err := store.CreateSession(repo, "悬停任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("悬停任务") {
		t.Fatal("sidebar should list the session")
	}

	r, ok := tt.Find("悬停任务")
	if !ok {
		t.Fatal("session row not found")
	}
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Advance(700 * time.Millisecond)
	tt.Frame()

	// 卡片字段对齐原版：标题（工作区目录名）、路径、最近活动、分支。
	for _, want := range []string{"CoFellowDemo", repo, "最近活动", "feat/hover"} {
		if !tt.HasText(want) {
			t.Errorf("hover card should show %q, texts: %v", want, tt.Texts())
		}
	}
}

// 游离 HEAD 显示「游离 HEAD」，而不是裸提交号。
func TestSidebarTaskRowHoverCardDetachedHead(t *testing.T) {
	app, store := newSidebarTestApp(t)

	repo := filepath.Join(t.TempDir(), "DetachedRepo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	writeGitHead(t, repo, "0123456789abcdef0123456789abcdef01234567\n")

	sess, err := store.CreateSession(repo, "游离任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	r, ok := tt.Find("游离任务")
	if !ok {
		t.Fatal("session row not found")
	}
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Advance(700 * time.Millisecond)
	tt.Frame()

	if !tt.HasText("游离 HEAD") {
		t.Errorf("detached HEAD should read 游离 HEAD, texts: %v", tt.Texts())
	}
}
