package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// TestNumstatPath 覆盖 --numstat 路径字段的还原：
// 重命名简写要取目标路径（行点击要能回传给 git diff），
// 普通路径（含空格/中文）原样保留。
func TestNumstatPath(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"pkg/mermaid/ast.go", "pkg/mermaid/ast.go"},
		{"with space/a.go", "with space/a.go"},
		{"内部/界面.go", "内部/界面.go"},
		{"old.txt => new.txt", "new.txt"},
		{"dir/{old.txt => new.txt}", "dir/new.txt"},
		{"{old => new}/file.go", "new/file.go"},
	}
	for _, tt := range cases {
		if got := numstatPath(tt.raw); got != tt.want {
			t.Errorf("numstatPath(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}

// TestWorkspaceFileDiff 覆盖文件变更胶囊行点击取 diff：
// 修改文件给出相对 HEAD 的统一 diff；删除文件给出删除 diff；
// 未跟踪文件退回全新增 diff；非 Git 目录返回空串。
func TestWorkspaceFileDiff(t *testing.T) {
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

	tracked := filepath.Join(dir, "tracked.txt")
	if err := os.WriteFile(tracked, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(dir, "gone.txt")
	if err := os.WriteFile(gone, []byte("bye\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "tracked.txt", "gone.txt")
	runGit("commit", "-q", "-m", "init")

	// 1. 修改：diff 必须带新行内容。
	if err := os.WriteFile(tracked, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diff := workspaceFileDiff(dir, "tracked.txt")
	if !strings.Contains(diff, "@@") || !strings.Contains(diff, "+two") {
		t.Fatalf("modified file diff missing hunk/content:\n%s", diff)
	}

	// 2. 删除：仍是同一路径，diff 表现为删除行。
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	diff = workspaceFileDiff(dir, "gone.txt")
	if !strings.Contains(diff, "-bye") {
		t.Fatalf("deleted file diff missing removed line:\n%s", diff)
	}

	// 3. 未跟踪文件：git diff 为空，退回按磁盘内容生成全新增 diff。
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diff = workspaceFileDiff(dir, "new.txt")
	if !strings.HasPrefix(diff, "--- /dev/null") || !strings.Contains(diff, "+hello") {
		t.Fatalf("untracked file diff must be a new-file diff, got:\n%s", diff)
	}

	// 4. 非 Git 目录：没有 diff 可开，返回空串（调用方只提示不跳转）。
	if diff := workspaceFileDiff(t.TempDir(), "tracked.txt"); diff != "" {
		t.Fatalf("non-git dir must yield empty diff, got %q", diff)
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
