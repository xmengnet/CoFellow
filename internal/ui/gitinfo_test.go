package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestWorkspaceDiffStats_UntrackedOnlyStillCountsFiles 回归：工作区只有
// 未跟踪文件时（numstat 为 0），文件数仍应大于 0——文件变更胶囊据此显示。
// 用户反馈的「Git 胶囊消失」正是这个口径：只看 +/- 行数会误判为无改动。
func TestWorkspaceDiffStats_UntrackedOnlyStillCountsFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-q")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "tracked.txt")
	runGit("commit", "-q", "-m", "init")

	// 只放一个未跟踪文件：numstat 看不到它，porcelain 能看到。
	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	add, del, files := workspaceDiffStats(dir)
	if add != 0 || del != 0 {
		t.Errorf("untracked file must not contribute line counts, got +%d -%d", add, del)
	}
	if files != 1 {
		t.Fatalf("files = %d, want 1 (untracked file must count)", files)
	}
}

// TestWorkspaceDiffStats_CachesPerWorkspace 验证 1 秒缓存：
// 同一目录连续调用不再各起两条 git 进程（胶囊行每帧读取，不能每帧跑 git）。
func TestWorkspaceDiffStats_CachesPerWorkspace(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	cmd := exec.Command("git", "-C", dir, "init", "-q")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, _, files := workspaceDiffStats(dir)
	if files != 1 {
		t.Fatalf("first call files = %d, want 1", files)
	}
	// 新增文件后立即再查：1 秒内应命中缓存，仍返回旧值。
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("y\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, files = workspaceDiffStats(dir)
	if files != 1 {
		t.Fatalf("cached call files = %d, want 1 (TTL not expired)", files)
	}
}
