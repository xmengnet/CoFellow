package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lobehub/lobe-mygo/pkg/feedback"
)

// 本文件覆盖「切换分支受阻 → 引导提交 → 自动继续切换」这条链路的纯逻辑部分。
// 真实的 git 输出样本都来自实测（git 2.x + LC_ALL=C），
// 因为失败分类完全依赖 stderr 文案，手写样本容易和真实输出漂移。

// tracked 与 untracked 两类覆盖冲突是最常见的入口，必须能解析出路径。
func TestParseGitBranchIssue_OverwriteCases(t *testing.T) {
	tracked := `error: Your local changes to the following files would be overwritten by checkout:
	DEV_PLAN.md
	internal/mpv/manager.go
Please commit your changes or stash them before you switch branches.
Aborting
`
	issue := parseGitBranchIssue(tracked)
	if issue.Code != issueTrackedOverwritten {
		t.Fatalf("code = %q, want %q", issue.Code, issueTrackedOverwritten)
	}
	if len(issue.Paths) != 2 {
		t.Fatalf("paths = %v, want 2 entries", issue.Paths)
	}
	if issue.Paths[0] != "DEV_PLAN.md" || issue.Paths[1] != "internal/mpv/manager.go" {
		t.Errorf("unexpected paths %v", issue.Paths)
	}
	if !isBranchCommitAssistIssue(issue.Code) {
		t.Error("tracked overwrite should offer commit assist")
	}

	untracked := `error: The following untracked working tree files would be overwritten by checkout:
	u.txt
Please move or remove them before you switch branches.
Aborting
`
	issue = parseGitBranchIssue(untracked)
	if issue.Code != issueUntrackedOverwritten {
		t.Fatalf("code = %q, want %q", issue.Code, issueUntrackedOverwritten)
	}
	if len(issue.Paths) != 1 || issue.Paths[0] != "u.txt" {
		t.Errorf("paths = %v, want [u.txt]", issue.Paths)
	}
	if !isBranchCommitAssistIssue(issue.Code) {
		t.Error("untracked overwrite should offer commit assist")
	}
}

// git switch 的文案与 checkout 不同（"would be overwritten by switch"），
// 两条都要认。
func TestParseGitBranchIssue_SwitchVariant(t *testing.T) {
	out := `error: Your local changes to the following files would be overwritten by switch:
	ui/app.go
`
	issue := parseGitBranchIssue(out)
	if issue.Code != issueTrackedOverwritten {
		t.Fatalf("code = %q, want %q", issue.Code, issueTrackedOverwritten)
	}
	if len(issue.Paths) != 1 || issue.Paths[0] != "ui/app.go" {
		t.Errorf("paths = %v", issue.Paths)
	}
}

// 其余失败一律不进入提交引导，转 toast 报错。
func TestParseGitBranchIssue_NonAssistCases(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want gitBranchIssueCode
	}{
		{
			name: "missing branch",
			out:  "error: pathspec 'nosuchbranch' did not match any file(s) known to git\n",
			want: issueTargetNotFound,
		},
		{
			name: "invalid reference",
			out:  "fatal: invalid reference: nope\n",
			want: issueTargetNotFound,
		},
		{
			name: "already exists",
			out:  "fatal: a branch named 'x' already exists\n",
			want: issueBranchAlreadyExists,
		},
		{
			name: "checked out in another worktree",
			out:  "fatal: 'other' is already used by worktree at '/tmp/wt'\n",
			want: issueBranchInWorktree,
		},
		{
			name: "unresolved conflicts",
			out:  "error: you need to resolve your current index first\n",
			want: issueConflictsPresent,
		},
		{
			name: "rebase in progress",
			out:  "error: cannot switch branch while rebasing\n",
			want: issueOperationInProgress,
		},
		{
			name: "unrecognized output",
			out:  "fatal: something entirely new\n",
			want: issueUnknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			issue := parseGitBranchIssue(tc.out)
			if issue.Code != tc.want {
				t.Fatalf("code = %q, want %q (detail %q)", issue.Code, tc.want, issue.Detail)
			}
			if isBranchCommitAssistIssue(issue.Code) {
				t.Errorf("%q must not offer commit assist", issue.Code)
			}
			if issue.Detail == "" {
				t.Error("detail should carry the raw git output")
			}
		})
	}
}

// 中文环境下 git 输出中文；由于 runGitInWorkspace 固定了 C locale，
// 线上不会走到这条分支。这里锁住「不 panic、落到 unknown」的兜底行为。
func TestParseGitBranchIssue_NonEnglishFallsBackToUnknown(t *testing.T) {
	out := `错误：您对下列文件的本地修改将被检出操作覆盖：
	ui/app.go
请在切换分支前提交或储藏您的修改。
正在中止
`
	issue := parseGitBranchIssue(out)
	if issue.Code != issueUnknown {
		t.Fatalf("code = %q, want %q", issue.Code, issueUnknown)
	}
	if len(issue.Paths) != 0 {
		t.Errorf("paths = %v, want none", issue.Paths)
	}
}

// 标题行之后的缩进块才是文件清单；遇到不缩进的行必须停止收集，
// 否则会把结尾提示语也当成路径。
func TestExtractIssuePaths_StopsAtUnindentedLine(t *testing.T) {
	paths := extractIssuePaths(strings.Join([]string{
		"error: Your local changes to the following files would be overwritten by checkout:",
		"\ta.txt",
		"\tb/c.txt",
		"Please commit your changes or stash them before you switch branches.",
		"\tshould-not-appear.txt",
	}, "\n"), "would be overwritten by checkout")

	if len(paths) != 2 {
		t.Fatalf("paths = %v, want exactly the two indented entries", paths)
	}
}

// 默认提交信息与原版 buildGitBranchAutoCommitMessage 一致。
func TestBuildBranchAutoCommitMessage(t *testing.T) {
	if got := buildBranchAutoCommitMessage("master"); got != "chore: checkpoint before switching to master" {
		t.Errorf("got %q", got)
	}
	if got := buildBranchAutoCommitMessage("  "); got != "chore: checkpoint before switching branches" {
		t.Errorf("empty branch got %q", got)
	}
}

// runGitInWorkspace 必须固定 C locale：否则中文系统上拿不到可解析的英文报错。
// 探针用临时仓库里切一个不存在的分支，那条报错在中文 locale 下会变成中文。
func TestRunGitInWorkspace_ForcesEnglishOutput(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	runGitFixture(t, repo, "init", "-q", "-b", "main")
	runGitFixture(t, repo, "commit", "--allow-empty", "-q", "-m", "init")

	out, err := runGitInWorkspace(repo, "checkout", "no-such-branch-xyz")
	if err == nil {
		t.Fatal("expected failure for a missing branch")
	}
	if strings.ContainsAny(out, "错误") || strings.Contains(out, "致命") {
		t.Fatalf("output is not english, locale was not forced: %q", out)
	}
	if !strings.Contains(strings.ToLower(out), "did not match") {
		t.Fatalf("unexpected git output: %q", out)
	}
}

// gitOut 与 runGitFixture 相同，但允许非零退出码并把输出返回给调用方。
func gitOut(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// makeBranchConflictRepo 造一个「切到 target 会被本地改动挡住」的真实仓库：
// 两个分支都改过同一批文件，当前分支上还有未提交的修改。
func makeBranchConflictRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGitFixture(t, repo, "init", "-q", "-b", "main")
	runGitFixture(t, repo, "config", "user.email", "t@t")
	runGitFixture(t, repo, "config", "user.name", "t")

	writeBranchFixture(t, filepath.Join(repo, "a.txt"), "base\n")
	writeBranchFixture(t, filepath.Join(repo, "b.txt"), "base\n")
	runGitFixture(t, repo, "add", ".")
	runGitFixture(t, repo, "commit", "-q", "-m", "init")

	// target 分支改掉这两个文件，使其内容与当前分支不同。
	runGitFixture(t, repo, "checkout", "-q", "-b", "target")
	writeBranchFixture(t, filepath.Join(repo, "a.txt"), "target-a\n")
	writeBranchFixture(t, filepath.Join(repo, "b.txt"), "target-b\n")
	runGitFixture(t, repo, "commit", "-qam", "target work")

	// 回到 main 也改一次，保证两侧内容不同。
	runGitFixture(t, repo, "checkout", "-q", "main")
	writeBranchFixture(t, filepath.Join(repo, "a.txt"), "main-a\n")
	writeBranchFixture(t, filepath.Join(repo, "b.txt"), "main-b\n")
	runGitFixture(t, repo, "commit", "-qam", "main work")

	// 留下未提交的本地改动 → checkout target 会被拒绝。
	writeBranchFixture(t, filepath.Join(repo, "a.txt"), "local-a\n")
	writeBranchFixture(t, filepath.Join(repo, "b.txt"), "local-b\n")
	return repo
}

func writeBranchFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// 受阻时 SwitchBranch 必须打开「提交更改以切换分支」对话框，
// 并按 git 报错填充受影响文件（这正是过去「点了没反应」的位置）。
func TestSwitchBranch_BlockedOpensAssist(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	app, _, _ := newIsolatedChatApp(t)
	repo := makeBranchConflictRepo(t)

	app.BranchTargetPath = repo
	queue := installUIConfinedDispatcher(app)
	app.SwitchBranch("target")

	// SwitchBranch 在后台协程里跑 git，等它把结果派发回来（测试用同步派发器）。
	waitForBranchCondition(t, app, queue, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.BranchAssistOpen
	})

	app.mu.Lock()
	issue := app.BranchAssistIssue
	files := append([]workspaceFileChange(nil), app.BranchAssistFiles...)
	target := app.BranchAssistTarget
	commitOpen := app.BranchCommitOpen
	app.mu.Unlock()

	if commitOpen {
		t.Error("commit dialog must not open before the blocked dialog is confirmed")
	}
	if issue.Code != issueTrackedOverwritten {
		t.Fatalf("issue code = %q, want %q", issue.Code, issueTrackedOverwritten)
	}
	if target != "target" {
		t.Errorf("target = %q, want target", target)
	}
	if len(files) != 2 {
		t.Fatalf("affected files = %v, want a.txt and b.txt", files)
	}
	for _, f := range files {
		if f.Path != "a.txt" && f.Path != "b.txt" {
			t.Errorf("unexpected affected file %q", f.Path)
		}
		if f.Add == 0 && f.Del == 0 {
			t.Errorf("file %q should carry line stats from the diff", f.Path)
		}
	}
	if app.BranchMenuOpen {
		t.Error("branch menu must close once the attempt starts")
	}
}

// 非引导类失败（分支不存在）不开对话框，走 toast 提示。
func TestSwitchBranch_NonAssistFailureToasts(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	app, _, _ := newIsolatedChatApp(t)
	repo := t.TempDir()
	runGitFixture(t, repo, "init", "-q", "-b", "main")
	runGitFixture(t, repo, "commit", "--allow-empty", "-q", "-m", "init")

	app.BranchTargetPath = repo
	queue := installUIConfinedDispatcher(app)
	app.SwitchBranch("no-such-branch")

	waitForBranchCondition(t, app, queue, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return len(app.toasts) > 0
	})

	app.mu.Lock()
	assistOpen := app.BranchAssistOpen
	toasts := append([]uiToast(nil), app.toasts...)
	app.mu.Unlock()

	if assistOpen {
		t.Error("a missing branch must not open the commit assist dialog")
	}
	if len(toasts) == 0 {
		t.Fatal("expected a toast describing the failure")
	}
	if toasts[0].kind != feedback.ToastError {
		t.Errorf("toast kind = %v, want error", toasts[0].kind)
	}
}

// 提交并切换：暂存 → 提交 → 自动切到目标分支，且本地改动已入库。
func TestCommitAndSwitchBranch_CommitsThenSwitches(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	app, _, _ := newIsolatedChatApp(t)
	repo := makeBranchConflictRepo(t)

	app.BranchTargetPath = repo
	queue := installUIConfinedDispatcher(app)
	app.SwitchBranch("target")
	waitForBranchCondition(t, app, queue, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.BranchAssistOpen
	})

	// 走「提交并切换分支...」→ 提交对话框 → 提交。
	app.openBranchCommit()

	app.mu.Lock()
	if !app.BranchCommitOpen || app.BranchAssistOpen {
		app.mu.Unlock()
		t.Fatal("commit dialog should be open and the blocked dialog closed")
	}
	app.BranchCommitMessage = "test: checkpoint"
	app.mu.Unlock()

	app.commitAndSwitchBranch()

	waitForBranchCondition(t, app, queue, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.BranchCommitOpen && !app.BranchBusy
	})

	// 分支真的切过去了。
	head, err := gitOut(t, repo, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		t.Fatalf("rev-parse: %v\n%s", err, head)
	}
	if strings.TrimSpace(head) != "target" {
		t.Fatalf("current branch = %q, want target", strings.TrimSpace(head))
	}

	// 本地改动被提交到了 main 上（提交后 main 的 tip 应包含 test: checkpoint）。
	logOut, err := gitOut(t, repo, "log", "--oneline", "main", "-3")
	if err != nil {
		t.Fatalf("log: %v\n%s", err, logOut)
	}
	if !strings.Contains(logOut, "test: checkpoint") {
		t.Errorf("commit was not created on main:\n%s", logOut)
	}

	// 工作区应干净：改动已经提交而不是被丢弃。
	status, _ := gitOut(t, repo, "status", "--porcelain")
	if strings.TrimSpace(status) != "" {
		t.Errorf("worktree should be clean after commit, got:\n%s", status)
	}

	app.mu.Lock()
	commitErr := app.BranchCommitError
	app.mu.Unlock()
	if commitErr != "" {
		t.Errorf("unexpected commit error: %s", commitErr)
	}
}

// 提交信息留空时使用自动生成的文案（对齐原版 buildGitBranchAutoCommitMessage）。
func TestCommitAndSwitchBranch_AutoCommitMessage(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	app, _, _ := newIsolatedChatApp(t)
	repo := makeBranchConflictRepo(t)

	app.BranchTargetPath = repo
	queue := installUIConfinedDispatcher(app)
	app.SwitchBranch("target")
	waitForBranchCondition(t, app, queue, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return app.BranchAssistOpen
	})

	app.openBranchCommit()
	app.mu.Lock()
	app.BranchCommitMessage = "" // 留空
	app.mu.Unlock()

	app.commitAndSwitchBranch()

	waitForBranchCondition(t, app, queue, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		return !app.BranchCommitOpen && !app.BranchBusy
	})

	logOut, err := gitOut(t, repo, "log", "--oneline", "main", "-1")
	if err != nil {
		t.Fatalf("log: %v\n%s", err, logOut)
	}
	if !strings.Contains(logOut, "chore: checkpoint before switching to target") {
		t.Errorf("auto commit message missing, got:\n%s", logOut)
	}
}

// waitForBranchCondition 等后台协程把结果派发回主线程。
//
// 必须把 app.Dispatcher 换成「把回调投递到测试协程」的版本，而不是用
// NewChatApp 的同步兜底：兜底派发器会让 dispatchUI 直接在后台协程上执行回调，
// 于是 toast()/BranchAssist* 这些「只在 UI 线程写」的字段会被后台协程写入，
// 与测试协程的读取构成真实数据竞争（-race 实测）。投递式派发与生产一致：
// 所有状态写入都发生在测试协程上。
func installUIConfinedDispatcher(app *ChatApp) <-chan func() {
	queue := make(chan func(), 64)
	app.Dispatcher = func(fn func()) { queue <- fn }
	return queue
}

// waitForBranchCondition 排空派发队列直到 cond 成立（超时则失败）。
// 所有被派发的回调都在调用方（测试）协程上执行，与生产 UI 线程语义一致。
func waitForBranchCondition(t *testing.T, app *ChatApp, queue <-chan func(), cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if cond() {
			return
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatal("timed out waiting for branch operation to settle")
		}
		select {
		case fn := <-queue:
			fn()
		case <-time.After(remaining):
			t.Fatal("timed out waiting for branch operation to settle")
		}
	}
}
