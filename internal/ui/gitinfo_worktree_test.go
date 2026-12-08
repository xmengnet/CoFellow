package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// worktree 的分支引用在共用仓库（commondir）里，refsGitDir 必须跟随它。
// 直接读 worktree 的 gitdir 会永远得到空列表——这是「worktree 里分支菜单
// 显示未检测到本地分支」的真因。
func TestWorkspaceBranches_Worktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	repo := t.TempDir()
	runGitFixture(t, repo, "init", "-q", "-b", "main")
	runGitFixture(t, repo, "commit", "--allow-empty", "-q", "-m", "init")
	runGitFixture(t, repo, "branch", "feature/demo")

	worktree := filepath.Join(t.TempDir(), "wt")
	runGitFixture(t, repo, "worktree", "add", "-q", worktree, "feature/demo")

	// 前置确认：worktree 自己的 gitdir 里确实没有 refs，只有 commondir。
	data, err := os.ReadFile(filepath.Join(worktree, ".git"))
	if err != nil {
		t.Fatalf("read .git: %v", err)
	}
	gitdir := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(data)), "gitdir: "))

	refs, err := refsGitDir(worktree)
	if err != nil {
		t.Fatalf("refsGitDir: %v", err)
	}
	if refs == gitdir {
		t.Fatalf("refsGitDir should follow commondir, got the worktree gitdir %q", refs)
	}

	branches := workspaceBranches(worktree)
	if len(branches) == 0 {
		t.Fatal("worktree should list the shared branches, got none")
	}
	found := map[string]bool{}
	for _, b := range branches {
		found[b] = true
	}
	if !found["main"] || !found["feature/demo"] {
		t.Errorf("branches = %v, want main and feature/demo", branches)
	}

	// 当前 worktree 检出的分支要排在最前，供分支菜单标记当前项。
	if branches[0] != "feature/demo" {
		t.Errorf("current branch should come first, got %v", branches)
	}
}

// runGitFixture 在 dir 里跑一条 git 命令，失败直接终止测试。
func runGitFixture(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"LC_ALL=C", "LANG=C",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
