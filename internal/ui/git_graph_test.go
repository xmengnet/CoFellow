package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// gitGraphTestRepo 在一个临时目录里建一个真实仓库，返回仓库路径。
//
// 图谱数据必须来自真实 git log（纯文件解析拿不到提交图），
// 所以这里用 git 命令造一个小仓库；机器上没装 git 的用例跳过。
func gitGraphTestRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=tester", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=tester", "GIT_COMMITTER_EMAIL=t@example.com",
			"GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	run("init", "-b", "main")
	write("a.txt", "a")
	run("add", ".")
	run("commit", "-m", "first")

	// 造一个分支再合回来，保证图谱至少有两条泳道。
	run("checkout", "-b", "feature")
	write("b.txt", "b")
	run("add", ".")
	run("commit", "-m", "feature work")
	run("checkout", "main")
	write("c.txt", "c")
	run("add", ".")
	run("commit", "-m", "main work")
	run("merge", "--no-ff", "feature", "-m", "merge feature")

	return dir
}

// waitGitGraphLoaded 等到后台加载派发回 UI 线程并合并完成。
func waitGitGraphLoaded(t *testing.T, disp *testUIDispatcher, app *ChatApp, state *gitGraphState) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		disp.Drain()
		app.mu.Lock()
		loading, loaded := state.Loading, state.Loaded
		app.mu.Unlock()
		if loaded && !loading {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for git graph load")
}

// openGitGraph 打开图谱并把加载跑完，返回渲染好的 Tester。
func openGitGraph(t *testing.T, dark bool) (*ChatApp, *gitGraphState, *ui.Tester) {
	t.Helper()
	repo := gitGraphTestRepo(t)

	app := NewChatApp(nil, nil, nil, nil)
	disp := &testUIDispatcher{}
	app.Dispatcher = disp.Post
	app.OpenGitGraphForPath(repo)

	app.mu.Lock()
	state := app.gitGraph
	open := app.GitGraphOpen
	app.mu.Unlock()
	if state == nil || !open {
		t.Fatal("git graph dialog should be open with state")
	}
	waitGitGraphLoaded(t, disp, app, state)

	tt := ui.NewTesterWith(disp.View(app.View), 1280, 860, ui.TesterOptions{Dark: dark})
	tt.Frame()
	tt.Frame()
	return app, state, tt
}

func TestGitGraph_LoadsCommitsAndLayout(t *testing.T) {
	app, state, _ := openGitGraph(t, true)

	app.mu.Lock()
	n := len(state.Commits)
	graph := state.Graph
	selected := state.SelectedHash
	errMsg := state.Error
	app.mu.Unlock()

	if n == 0 {
		t.Fatal("no commits loaded from the test repo")
	}
	// 有 merge 的仓库至少要两条泳道。
	if graph.LaneCount < 2 {
		t.Errorf("LaneCount = %d, want >= 2", graph.LaneCount)
	}
	if len(graph.Lines) == 0 {
		t.Error("layout produced no lines")
	}
	if selected == "" {
		t.Error("first commit should be selected by default")
	}
	if errMsg != "" {
		t.Errorf("unexpected error: %s", errMsg)
	}
	// 每个提交都要有布局行，否则右侧列表与左侧泳道会对不齐。
	if len(graph.Rows) != n {
		t.Errorf("rows = %d, commits = %d", len(graph.Rows), n)
	}
}

func TestGitGraph_NotARepoShowsEmpty(t *testing.T) {
	dir := t.TempDir() // 没有 .git
	app := NewChatApp(nil, nil, nil, nil)
	disp := &testUIDispatcher{}
	app.Dispatcher = disp.Post

	app.OpenGitGraphForPath(dir)

	app.mu.Lock()
	state := app.gitGraph
	app.mu.Unlock()
	if state == nil {
		t.Fatal("state should exist even for a non-repo")
	}
	waitGitGraphLoaded(t, disp, app, state)

	app.mu.Lock()
	defer app.mu.Unlock()
	if state.Error != "" {
		t.Errorf("non-repo should show empty state, got error: %s", state.Error)
	}
	if len(state.Commits) != 0 {
		t.Errorf("non-repo should have no commits, got %d", len(state.Commits))
	}
}

func TestGitGraph_CloseInvalidatesStaleResponses(t *testing.T) {
	dir := t.TempDir()
	app := NewChatApp(nil, nil, nil, nil)
	disp := &testUIDispatcher{}
	app.Dispatcher = disp.Post

	app.OpenGitGraphForPath(dir)
	app.mu.Lock()
	state := app.gitGraph
	genBefore := state.generation
	app.mu.Unlock()

	app.closeGitGraph()

	app.mu.Lock()
	defer app.mu.Unlock()
	if app.GitGraphOpen {
		t.Error("dialog should be closed")
	}
	if state.generation == genBefore {
		t.Error("closing should advance the generation to void in-flight results")
	}
}

func TestGitGraph_ReopenStartsFresh(t *testing.T) {
	repo := gitGraphTestRepo(t)
	app := NewChatApp(nil, nil, nil, nil)
	disp := &testUIDispatcher{}
	app.Dispatcher = disp.Post

	app.OpenGitGraphForPath(repo)
	app.mu.Lock()
	first := app.gitGraph
	app.mu.Unlock()
	waitGitGraphLoaded(t, disp, app, first)

	app.closeGitGraph()
	app.OpenGitGraphForPath(repo)
	app.mu.Lock()
	second := app.gitGraph
	app.mu.Unlock()

	if second == first {
		t.Error("reopening should start a fresh state, not reuse the old one")
	}
}

func TestMaybeLoadMoreGitGraph_RespectsThreshold(t *testing.T) {
	app := &ChatApp{}

	// 没有可滚动空间时不触发（MaxY 为 0）。
	state := &gitGraphState{HasMore: true}
	app.maybeLoadMoreGitGraph(state, true)
	app.mu.Lock()
	loading := state.Loading
	app.mu.Unlock()
	if loading {
		t.Error("should not load when there is nothing to scroll")
	}

	// 滚到底部附近应当触发。
	state.Scroll = ui.ScrollState{Y: 350, MaxY: 400}
	app.maybeLoadMoreGitGraph(state, true)
	app.mu.Lock()
	loading = state.Loading
	app.mu.Unlock()
	if !loading {
		t.Error("should load more near the bottom")
	}

	// hasMore=false 时不应触发。
	state2 := &gitGraphState{HasMore: false, Scroll: ui.ScrollState{Y: 350, MaxY: 400}}
	app.maybeLoadMoreGitGraph(state2, false)
	app.mu.Lock()
	loading = state2.Loading
	app.mu.Unlock()
	if loading {
		t.Error("should not load more when there are no more commits")
	}
}

func TestLaneColor_CyclesSafely(t *testing.T) {
	tk := theme.Light()
	for _, lane := range []int{0, 1, 2, 3, 4, 99, -1} {
		if c := laneColor(tk, lane); c.A == 0 {
			t.Errorf("laneColor(%d) returned a transparent color", lane)
		}
	}
}

func TestRelatedTo(t *testing.T) {
	if !relatedTo([]string{"a", "b"}, "b") {
		t.Error("relatedTo should find b")
	}
	if relatedTo([]string{"a"}, "b") {
		t.Error("relatedTo should not find b")
	}
	if relatedTo(nil, "a") {
		t.Error("nil related should match nothing")
	}
}

func TestFormatCommitTime_Zero(t *testing.T) {
	if got := formatCommitTime(time.Time{}); got != "" {
		t.Errorf("zero time = %q, want empty", got)
	}
}

func TestGitGraphDialogSize_ClampsToWindow(t *testing.T) {
	// 小窗口不能小于下限；大窗口不能超过原版 max-w-5xl 的量级。
	for _, size := range [][2]float32{{800, 600}, {1920, 1080}, {2560, 1440}} {
		w, h := gitGraphDialogSize(size[0], size[1])
		if w < 720 || w > 1040 {
			t.Errorf("window %v: width = %v, want 720..1040", size, w)
		}
		if h < 420 || h > 720 {
			t.Errorf("window %v: height = %v, want 420..720", size, h)
		}
	}
}
