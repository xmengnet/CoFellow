package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestFileChangeCapsule_RowClickOpensDiff 回归：文件变更胶囊里的文件行曾经
// 只画不响应点击（注释写着「点击打开 Review」但没接事件，用户以为不能点）。
// 对齐原版后：行可点击，点击收起胶囊并在侧栏打开该文件的差异页。
func TestFileChangeCapsule_RowClickOpensDiff(t *testing.T) {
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
	file := filepath.Join(dir, "tracked.txt")
	if err := os.WriteFile(file, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "tracked.txt")
	runGit("commit", "-q", "-m", "init")
	if err := os.WriteFile(file, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 草稿态：currentProject 直接取 DraftWorkspacePath，不需要会话/项目表。
	app := &ChatApp{Draft: true, DraftWorkspacePath: dir, StatusFilesOpen: true}
	tt := ui.NewTester(func(c *ui.Context) {
		app.renderComposerStatusRow(c)
	}, 900, 600)
	tt.Frame()
	if !tt.HasText("1 个文件变更") {
		t.Fatalf("expected file change capsule to render")
	}
	if !tt.HasText("tracked.txt") {
		t.Fatalf("expected change file row in capsule panel")
	}

	if err := tt.Click("tracked.txt"); err != nil {
		t.Fatalf("click change file row: %v", err)
	}
	tt.Frame()
	if app.StatusFilesOpen {
		t.Fatalf("clicking a file row must close the capsule panel")
	}
	if !app.SidePaneOpen {
		t.Fatalf("clicking a file row must open the side pane")
	}
	if app.ActiveSidePaneTabID != "diff:tracked.txt" {
		t.Fatalf("expected diff tab for tracked.txt, got %s", app.ActiveSidePaneTabID)
	}
}

// TestOpenWorkspaceFileDiff_NoDiffDoesNotOpenTab 取不到差异时（文件已被还原、
// 非 Git 目录等）只提示，不打开空白差异页。
func TestOpenWorkspaceFileDiff_NoDiffDoesNotOpenTab(t *testing.T) {
	app := &ChatApp{}
	app.openWorkspaceFileDiff(t.TempDir(), "missing.txt")
	if app.SidePaneOpen || len(app.SidePaneTabs) != 0 {
		t.Fatalf("expected no side pane tab, got open=%v tabs=%d", app.SidePaneOpen, len(app.SidePaneTabs))
	}
	if len(app.toasts) != 1 {
		t.Fatalf("expected one toast for unreadable diff, got %d", len(app.toasts))
	}
}

// TestBackgroundElapsedLabel 覆盖活跃任务行的紧凑时长文案。
// 回归点：文案不允许出现空格（「1 分 25 秒」会在 300px 面板的窄列里
// 折成两行），且整分钟/整小时不补零。
func TestBackgroundElapsedLabel(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{500 * time.Millisecond, "<1秒"},
		{10 * time.Second, "10秒"},
		{60 * time.Second, "1分"},
		{85 * time.Second, "1分25秒"},
		{3600 * time.Second, "1时"},
		{3725 * time.Second, "1时2分"},
	}
	for _, tt := range cases {
		got := backgroundElapsedLabel(tt.d)
		if got != tt.want {
			t.Errorf("backgroundElapsedLabel(%v) = %q, want %q", tt.d, got, tt.want)
		}
		if strings.Contains(got, " ") {
			t.Errorf("backgroundElapsedLabel(%v) = %q, must not contain spaces", tt.d, got)
		}
	}
}
