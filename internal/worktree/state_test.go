package worktree

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// ReadState 要能从 linked worktree 的 .git 文件里读到 detached 提交，
// 分支切换后读到分支名。
func TestReadStateDetachedThenBranch(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)
	layout := Layout{Root: filepath.Join(t.TempDir(), "worktrees")}
	target, err := Allocate(context.Background(), layout.ManagedRoot("h"), RepoName(repo))
	if err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	if _, err := Create(context.Background(), CreateOptions{RepoRoot: repo, Target: target}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	state := ReadState(target)
	if !state.Detached || state.Head == "" {
		t.Fatalf("new managed worktree should be detached with a head, got %+v", state)
	}
	if len(state.Head) != 7 {
		t.Fatalf("head should be shortened to 7 chars, got %q", state.Head)
	}

	runGit(t, target, "checkout", "-q", "-b", "feat/state")
	state = ReadState(target)
	if state.Branch != "feat/state" || state.Detached {
		t.Fatalf("branch checkout should read as feat/state, got %+v", state)
	}
}

// 主 checkout（.git 是目录）同样可读；非 git 目录返回零值。
func TestReadStateMainCheckoutAndNonRepo(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)
	if state := ReadState(repo); state.Branch != "main" {
		t.Fatalf("main checkout branch = %q, want main", state.Branch)
	}
	if state := ReadState(t.TempDir()); state != (State{}) {
		t.Fatalf("non-repo should read zero state, got %+v", state)
	}
}

// 手工搭一个 .git 文件（不依赖 git 可执行文件）也能解析。
func TestReadStateFromGitFile(t *testing.T) {
	base := t.TempDir()
	gitDir := filepath.Join(base, "main", ".git", "worktrees", "feat")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/feat/manual\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(base, "wt")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if state := ReadState(wt); state.Branch != "feat/manual" {
		t.Fatalf("branch = %q, want feat/manual", state.Branch)
	}
}
