package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// git 是本包测试的唯一依赖：没有 git 时全部跳过（worktree 功能本身也需要 git）。
func requireGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=CoFellow Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=CoFellow Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// initRepo 造一个带一次提交的临时仓库。
func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-qm", "init")
	return dir
}

// TestCreateWorktreeDetachedAndCopiesIncludes 覆盖创建的核心语义：
//   - 得到独立的 detached worktree（主 checkout 分支不受影响）；
//   - .worktreeinclude 里被忽略的文件被复制过去。
func TestCreateWorktreeDetachedAndCopiesIncludes(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)

	// .env 被忽略，且列入 .worktreeinclude → 应被复制。
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".env\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, WorktreeIncludeFile), []byte(".env\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	layout := Layout{Root: filepath.Join(t.TempDir(), "worktrees")}
	target, err := Allocate(context.Background(), layout.ManagedRoot("hash1"), RepoName(repo))
	if err != nil {
		t.Fatalf("Allocate: %v", err)
	}

	result, err := Create(context.Background(), CreateOptions{
		RepoRoot:     repo,
		Target:       target,
		CopyIncluded: true,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if result.CopiedFiles != 1 {
		t.Errorf("CopiedFiles = %d, want 1", result.CopiedFiles)
	}
	if _, err := os.Stat(filepath.Join(result.Path, ".env")); err != nil {
		t.Fatalf(".env should be copied into worktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(result.Path, "README.md")); err != nil {
		t.Fatalf("tracked files should be checked out: %v", err)
	}

	// 主 checkout 必须仍是 main（worktree 用 detached）。
	if branch := runGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD"); branch != "main" {
		t.Fatalf("main checkout branch changed to %q", branch)
	}

	// List 必须能同时看到主 checkout 与新 worktree，且新的是 detached。
	list, err := List(context.Background(), repo)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) < 2 {
		t.Fatalf("expected at least 2 worktrees, got %d", len(list))
	}
	var managed *Worktree
	for i := range list {
		if list[i].Path == result.Path {
			managed = &list[i]
		}
	}
	if managed == nil {
		t.Fatalf("new worktree missing from list: %+v", list)
	}
	if !managed.Detached || managed.Branch != "" {
		t.Errorf("new worktree should be detached: %+v", managed)
	}
}

// TestCreateWorktreeWithoutIncludeCopiesNothing 覆盖「没有清单就不拷贝」：
// 被忽略的 .env 不应出现在新 worktree 里。
func TestCreateWorktreeWithoutIncludeCopiesNothing(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)

	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".env\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	layout := Layout{Root: filepath.Join(t.TempDir(), "worktrees")}
	target, err := Allocate(context.Background(), layout.ManagedRoot("hash1"), RepoName(repo))
	if err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	result, err := Create(context.Background(), CreateOptions{
		RepoRoot:     repo,
		Target:       target,
		CopyIncluded: true,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if result.CopiedFiles != 0 {
		t.Errorf("CopiedFiles = %d, want 0 (no .worktreeinclude)", result.CopiedFiles)
	}
	if _, err := os.Stat(filepath.Join(result.Path, ".env")); err == nil {
		t.Fatal(".env must not be copied without .worktreeinclude")
	}
}

// TestCarryChangesCopiesWorktreeState 覆盖「在新 worktree 中分叉」：
// 父目录的已暂存、未暂存改动与未跟踪文件都要带到新 worktree，父目录不受影响。
func TestCarryChangesCopiesWorktreeState(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)

	layout := Layout{Root: filepath.Join(t.TempDir(), "worktrees")}
	target, err := Allocate(context.Background(), layout.ManagedRoot("hash1"), RepoName(repo))
	if err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	if _, err := Create(context.Background(), CreateOptions{RepoRoot: repo, Target: target}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// 制造三种状态：已暂存、未暂存、未跟踪。
	if err := os.WriteFile(filepath.Join(repo, "staged.txt"), []byte("staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "staged.txt")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\nunstaged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	copied, err := CarryChanges(context.Background(), repo, target, nil)
	if err != nil {
		t.Fatalf("CarryChanges: %v", err)
	}
	if copied < 3 {
		t.Errorf("carried %d files, want >= 3 (staged + modified + untracked)", copied)
	}

	if data, err := os.ReadFile(filepath.Join(target, "staged.txt")); err != nil || string(data) != "staged\n" {
		t.Errorf("staged file not carried: %v %q", err, data)
	}
	if data, err := os.ReadFile(filepath.Join(target, "README.md")); err != nil || !strings.Contains(string(data), "unstaged") {
		t.Errorf("unstaged modification not carried: %v %q", err, data)
	}
	if data, err := os.ReadFile(filepath.Join(target, "untracked.txt")); err != nil || string(data) != "new\n" {
		t.Errorf("untracked file not carried: %v %q", err, data)
	}

	// 父目录完全不受影响：status 仍是这三种状态。
	status := runGit(t, repo, "status", "--porcelain")
	for _, want := range []string{"staged.txt", "README.md", "untracked.txt"} {
		if !strings.Contains(status, want) {
			t.Errorf("parent repo status should still contain %q, got:\n%s", want, status)
		}
	}
}

// TestCreateManagedWithOptionsCarriesChanges 验证 CreateManagedWithOptions 的
// CarryChanges 选项：新 worktree 直接带上父目录的未提交改动（fork 到新 worktree 的路径）。
func TestCreateManagedWithOptionsCarriesChanges(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)

	// 父目录制造未提交改动：一个已跟踪文件被修改，一个未跟踪文件。
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\nchanged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	layout := Layout{Root: filepath.Join(t.TempDir(), "worktrees")}
	result, err := CreateManagedWithOptions(context.Background(), layout, CreateManagedOptions{
		RepoRoot:     repo,
		CarryChanges: true,
	})
	if err != nil {
		t.Fatalf("CreateManagedWithOptions: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(result.Path, "README.md")); err != nil || !strings.Contains(string(data), "changed") {
		t.Errorf("unstaged change not carried: %v %q", err, data)
	}
	if data, err := os.ReadFile(filepath.Join(result.Path, "untracked.txt")); err != nil || string(data) != "new\n" {
		t.Errorf("untracked file not carried: %v %q", err, data)
	}
}

// TestRemoveWorktreeAndPrune 覆盖删除与「目录被手动删除后清理记录」。
func TestRemoveWorktreeAndPrune(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)

	layout := Layout{Root: filepath.Join(t.TempDir(), "worktrees")}
	target, err := Allocate(context.Background(), layout.ManagedRoot("hash1"), RepoName(repo))
	if err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	if _, err := Create(context.Background(), CreateOptions{RepoRoot: repo, Target: target}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := Remove(context.Background(), repo, target, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(target); err == nil {
		t.Fatal("worktree directory should be gone")
	}
	if _, err := os.Stat(filepath.Dir(target)); err == nil {
		t.Fatal("empty bucket directory should be cleaned up")
	}
	if list, _ := List(context.Background(), repo); len(list) != 1 {
		t.Fatalf("expected only the main checkout after removal, got %d", len(list))
	}
}

// TestIsManagedRequiresLayoutAndRepo 覆盖受管判定：
// 受管根之外、以及受管根下层级不足的路径都不算受管 worktree。
func TestIsManaged(t *testing.T) {
	layout := Layout{Root: "/data/worktrees"}
	cases := map[string]bool{
		"/data/worktrees/proj/3f2a/repo":       true,
		"/data/worktrees/proj/9c1b/other-repo": true,
		"/data/worktrees/proj":                 false, // 只有 projectHash，没有 bucket
		"/data/worktrees":                      false, // 受管根本身
		"/elsewhere/proj/3f2a/repo":            false, // 不在受管根下
		"/data/worktrees/../escape/x/y":        false, // 越界
	}
	for path, want := range cases {
		if got := layout.IsManaged(path); got != want {
			t.Errorf("IsManaged(%q) = %v, want %v", path, got, want)
		}
	}
}

// TestIsGitRepoRecognizesWorktreeGitFile 覆盖 worktree 的 .git 文件形态：
// 受管 worktree 的 .git 是文件而不是目录，位置探测必须仍能识别。
func TestIsGitRepoRecognizesWorktreeGitFile(t *testing.T) {
	requireGit(t)
	repo := initRepo(t)

	layout := Layout{Root: filepath.Join(t.TempDir(), "worktrees")}
	target, err := Allocate(context.Background(), layout.ManagedRoot("hash1"), RepoName(repo))
	if err != nil {
		t.Fatalf("Allocate: %v", err)
	}
	if _, err := Create(context.Background(), CreateOptions{RepoRoot: repo, Target: target}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if !IsGitRepo(context.Background(), target) {
		t.Fatal("linked worktree with .git file should still be recognized as a repo")
	}
	top, err := RepoTopLevel(context.Background(), target)
	if err != nil {
		t.Fatalf("RepoTopLevel: %v", err)
	}
	if filepath.Clean(top) != filepath.Clean(target) {
		t.Errorf("RepoTopLevel = %q, want the worktree itself %q", top, target)
	}
}

// TestCreateFailsOnNonRepo 覆盖防御：非 Git 目录必须给出可读错误，不创建任何东西。
func TestCreateFailsOnNonRepo(t *testing.T) {
	requireGit(t)
	plain := t.TempDir()
	target := filepath.Join(t.TempDir(), "wt")
	if _, err := Create(context.Background(), CreateOptions{RepoRoot: plain, Target: target}); err == nil {
		t.Fatal("expected error for non-git directory")
	} else if !strings.Contains(err.Error(), "Git") {
		t.Errorf("error should explain the repo requirement, got %v", err)
	}
	if _, err := os.Stat(target); err == nil {
		t.Fatal("failed create must not leave a target directory")
	}
}
