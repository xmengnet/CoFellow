package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/bash"
)

// waitForFileContent 轮询输出文件直到出现期望内容；后台命令是子进程写盘，
// 启动返回后文件可能仍为空。
func waitForFileContent(t *testing.T, path, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("output file %s never contained %q", path, want)
}

// TestActivityCapsuleOpensBashOutputPanel 验证「活跃中」胶囊里的任务行
// 可以打开实时输出面板，且面板里能停止运行中的任务。
func TestActivityCapsuleOpensBashOutputPanel(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_bg"}
	app.Messages = []*ChatMessageItem{{ID: 1, Role: "assistant"}}

	mgr := bash.NewBackgroundManager(t.TempDir())
	defer mgr.Close()
	ctx := tools.ContextWithSession(context.Background(), "sess_bg")
	// 命令先输出一行、等待测试触发文件再输出第二行：用来验证面板会读到
	// 面板打开之后才产生的新输出，而不是只显示打开那一刻的快照。
	trigger := filepath.Join(t.TempDir(), "go")
	command := fmt.Sprintf(
		"printf 'hello-log\\n'; while [ ! -f %s ]; do sleep 0.02; done; printf 'live-line\\n'; sleep 30",
		trigger,
	)
	task, err := mgr.Start(ctx, command, "长任务", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = mgr.Stop(task.ID) }()
	app.BackgroundTasks = mgr
	waitForFileContent(t, task.OutputPath, "hello-log")

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if err := tt.Click("活跃中"); err != nil {
		t.Fatalf("click activity capsule: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if err := tt.Click("查看后台任务输出"); err != nil {
		t.Fatalf("click background task row: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if !app.SidePaneOpen {
		t.Fatal("clicking the task row should open the side pane")
	}
	var panel *SidePaneTab
	for _, tab := range app.SidePaneTabs {
		if tab.Kind == SidePaneTabBashOutput {
			panel = tab
			break
		}
	}
	if panel == nil {
		t.Fatalf("no bash output tab opened: %+v", app.SidePaneTabs)
	}
	if _, ok := tt.Find("hello-log"); !ok {
		t.Error("output panel should show the task's output")
	}
	if _, ok := tt.Find("运行中"); !ok {
		t.Error("output panel should show the running status")
	}

	// 面板保持打开时命令继续输出：下一次重绘应读到新内容。
	if err := os.WriteFile(trigger, nil, 0o600); err != nil {
		t.Fatalf("trigger second output: %v", err)
	}
	waitForFileContent(t, task.OutputPath, "live-line")
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("live-line"); !ok {
		t.Error("output panel should pick up output produced while it is open")
	}

	// 导出快照便于人工核对排版（项目不做 golden image 对比）。
	if img := tt.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_bash_output.png")
		savePNG(t, p, img)
		t.Logf("✨ bash output snapshot: %s", p)
	}

	// 面板里的停止入口：停掉后管理器里的任务应进入终态。
	if err := tt.Click("停止后台任务"); err != nil {
		t.Fatalf("click stop in output panel: %v", err)
	}
	stopped := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snaps := mgr.Snapshot("")
		if len(snaps) == 1 && !snaps[0].Running {
			stopped = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !stopped {
		t.Fatal("task should be stopped from the output panel")
	}

	// 终态也要回到面板：再次重绘时状态应变为「已停止」。
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("已停止"); !ok {
		t.Error("output panel should show the stopped state")
	}
}

// TestShortPath 覆盖路径省略：短路径原样返回，长路径保留首尾。
func TestShortPath(t *testing.T) {
	if got := shortPath("/tmp/a.log", 40); got != "/tmp/a.log" {
		t.Fatalf("short path changed: %q", got)
	}
	long := "/tmp/TestSomething/sess_1/fg_1234567890_abcdef.log"
	got := shortPath(long, 30)
	if n := len([]rune(got)); n > 30 {
		t.Fatalf("shortPath returned %d runes, want <= 30: %q", n, got)
	}
	if !strings.HasPrefix(got, "/tmp/") || !strings.HasSuffix(got, ".log") {
		t.Fatalf("shortPath should keep both ends: %q", got)
	}
	if !strings.Contains(got, "…") {
		t.Fatalf("shortPath should mark the omission: %q", got)
	}
	if got := shortPath("anything", 1); got != "anything" {
		t.Fatalf("max <= 1 should not truncate: %q", got)
	}
}
