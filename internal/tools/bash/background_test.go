package bash

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/tools"
)

func waitBackgroundDone(t *testing.T, task *BackgroundTask) {
	t.Helper()
	select {
	case <-task.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("background task %s did not finish in time", task.ID)
	}
}

func TestBackgroundManager_StartWritesOutputAndNotifies(t *testing.T) {
	m := NewBackgroundManager(t.TempDir())
	defer m.Close()

	ctx := tools.ContextWithSession(context.Background(), "sess_bg")
	task, err := m.Start(ctx, "printf 'hello world'", "say hello", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitBackgroundDone(t, task)

	output, err := os.ReadFile(task.OutputPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if got := string(output); got != "hello world" {
		t.Fatalf("output = %q, want hello world", got)
	}

	if notes := m.DrainBackgroundNotifications("other_session", ""); len(notes) != 0 {
		t.Fatalf("other session got %d notifications, want 0", len(notes))
	}
	notes := m.DrainBackgroundNotifications("sess_bg", "")
	if len(notes) != 1 {
		t.Fatalf("got %d notifications, want 1: %v", len(notes), notes)
	}
	for _, want := range []string{"<task-notification>", task.ID, "<status>completed</status>", task.OutputPath, "exit code 0"} {
		if !strings.Contains(notes[0], want) {
			t.Fatalf("notification missing %q:\n%s", want, notes[0])
		}
	}
	if again := m.DrainBackgroundNotifications("sess_bg", ""); len(again) != 0 {
		t.Fatalf("notification was delivered twice: %v", again)
	}
}

// TestBackgroundManager_NotificationCarriesToolUseID 对齐原版通知格式：
// 从调度器上下文拿到的工具调用 ID 以可选 <tool-use-id> 附带，便于前端把通知挂回工具卡。
func TestBackgroundManager_NotificationCarriesToolUseID(t *testing.T) {
	m := NewBackgroundManager(t.TempDir())
	defer m.Close()

	ctx := tools.ContextWithSession(context.Background(), "sess_bg")
	ctx = tools.ContextWithCallID(ctx, "call_bg_1")
	task, err := m.Start(ctx, "printf hi", "", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitBackgroundDone(t, task)

	notes := m.DrainBackgroundNotifications("sess_bg", "")
	if len(notes) != 1 {
		t.Fatalf("got %d notifications, want 1", len(notes))
	}
	if !strings.Contains(notes[0], "<tool-use-id>call_bg_1</tool-use-id>") {
		t.Fatalf("notification missing tool-use-id:\n%s", notes[0])
	}

	// 没有调用 ID（例如用户直接从 UI 启动）时不输出空标签。
	plain, err := m.Start(tools.ContextWithSession(context.Background(), "sess_bg"), "printf hi", "", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitBackgroundDone(t, plain)
	for _, note := range m.DrainBackgroundNotifications("sess_bg", "") {
		if strings.Contains(note, "<tool-use-id>") {
			t.Fatalf("notification without call id must omit tool-use-id:\n%s", note)
		}
	}
}

// TestBackgroundManager_SnapshotByIDAndReadOutput 覆盖供 TaskOutput 与手机端使用的按 ID 查询。
func TestBackgroundManager_SnapshotByIDAndReadOutput(t *testing.T) {
	m := NewBackgroundManager(t.TempDir())
	defer m.Close()

	task, err := m.Start(tools.ContextWithSession(context.Background(), "sess_bg"), "printf 'tail-text'", "", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitBackgroundDone(t, task)

	snap, ok := m.SnapshotByID(task.ID)
	if !ok || snap.ID != task.ID || snap.Running {
		t.Fatalf("SnapshotByID = %+v, %v", snap, ok)
	}
	if _, ok := m.SnapshotByID("missing"); ok {
		t.Fatal("SnapshotByID(missing) should be false")
	}

	text, truncated, err := m.ReadOutput(task.ID, 1024)
	if err != nil || truncated || text != "tail-text" {
		t.Fatalf("ReadOutput = %q, %v, %v", text, truncated, err)
	}
	if _, _, err := m.ReadOutput("missing", 1024); err == nil {
		t.Fatal("ReadOutput(missing) should fail")
	}
}

func TestBackgroundManager_FailedCommandIsReported(t *testing.T) {
	m := NewBackgroundManager(t.TempDir())
	defer m.Close()

	ctx := tools.ContextWithSession(context.Background(), "sess_bg")
	task, err := m.Start(ctx, "exit 3", "", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitBackgroundDone(t, task)

	notes := m.DrainBackgroundNotifications("sess_bg", "")
	if len(notes) != 1 {
		t.Fatalf("got %d notifications, want 1", len(notes))
	}
	if !strings.Contains(notes[0], "<status>failed</status>") || !strings.Contains(notes[0], "exit code 3") {
		t.Fatalf("unexpected failure notification:\n%s", notes[0])
	}
}

func TestBackgroundManager_StopCancelsProcess(t *testing.T) {
	m := NewBackgroundManager(t.TempDir())
	defer m.Close()

	ctx := tools.ContextWithSession(context.Background(), "sess_bg")
	task, err := m.Start(ctx, "sleep 30", "long sleep", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := m.Stop(task.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	waitBackgroundDone(t, task)

	notes := m.DrainBackgroundNotifications("sess_bg", "")
	if len(notes) != 1 {
		t.Fatalf("stopped task must post exactly one notification, got %v", notes)
	}
	// 与原版一致：停止是一种终态，状态用 killed，摘要用 "was stopped"。
	if !strings.Contains(notes[0], "<status>killed</status>") {
		t.Fatalf("stop notification status must be killed:\n%s", notes[0])
	}
	if !strings.Contains(notes[0], "was stopped") {
		t.Fatalf("stop notification summary must say the command was stopped:\n%s", notes[0])
	}
}

// 用户点停止后必须唤醒父会话，否则界面上「对话没有回复」。
func TestBackgroundManager_StopWakesParentSession(t *testing.T) {
	m := NewBackgroundManager(t.TempDir())
	defer m.Close()

	woke := make(chan string, 4)
	m.SetWake(func(sessionID string) { woke <- sessionID })

	ctx := tools.ContextWithSession(context.Background(), "sess_bg")
	task, err := m.Start(ctx, "sleep 30", "long sleep", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := m.Stop(task.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	select {
	case sid := <-woke:
		if sid != "sess_bg" {
			t.Fatalf("woke session = %q, want sess_bg", sid)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stopped background task did not wake the parent session")
	}
}

// 应用退出（Close）时停止运行中的任务必须保持静默：不能再唤醒父会话起新轮次。
func TestBackgroundManager_CloseStaysSilent(t *testing.T) {
	m := NewBackgroundManager(t.TempDir())

	woke := make(chan string, 4)
	m.SetWake(func(sessionID string) { woke <- sessionID })

	ctx := tools.ContextWithSession(context.Background(), "sess_bg")
	task, err := m.Start(ctx, "sleep 30", "", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	m.Close()
	waitBackgroundDone(t, task)

	select {
	case sid := <-woke:
		t.Fatalf("Close must not wake session, woke %q", sid)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestBackgroundManager_CloseStopsRunningTasks(t *testing.T) {
	m := NewBackgroundManager(t.TempDir())
	ctx := tools.ContextWithSession(context.Background(), "sess_bg")
	task, err := m.Start(ctx, "sleep 30", "", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	m.Close()
	select {
	case <-task.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not terminate the background task")
	}
	if _, err := m.Start(ctx, "printf x", "", t.TempDir()); err == nil {
		t.Fatal("Start after Close should fail")
	}
}

func TestBashTool_RunInBackgroundReturnsImmediately(t *testing.T) {
	m := NewBackgroundManager(t.TempDir())
	defer m.Close()
	tool := &BashTool{WorkDir: t.TempDir(), Background: m}

	start := time.Now()
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"command":"sleep 0.2; printf done","run_in_background":true}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("background execute blocked for %v", elapsed)
	}
	if !strings.Contains(out, "running in background") || !strings.Contains(out, "use Read") {
		t.Fatalf("startup message missing background hint:\n%s", out)
	}
}

func TestBashTool_BackgroundRequiresManager(t *testing.T) {
	tool := &BashTool{WorkDir: t.TempDir()}
	_, err := tool.Execute(context.Background(), json.RawMessage(`{"command":"printf x","run_in_background":true}`))
	if err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("want background-unavailable error, got %v", err)
	}
}

// TestBackgroundManager_Snapshot 验证 UI 状态胶囊拿到的任务快照：
// 运行中 / 已结束、时长边界与会话过滤。
func TestBackgroundManager_Snapshot(t *testing.T) {
	m := NewBackgroundManager(t.TempDir())
	defer m.Close()

	ctx := tools.ContextWithSession(context.Background(), "sess_snap")
	done, err := m.Start(ctx, "printf done", "quick task", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitBackgroundDone(t, done)

	running, err := m.Start(ctx, "sleep 30", "long task", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = m.Stop(running.ID) }()

	all := m.Snapshot("sess_snap")
	if len(all) != 2 {
		t.Fatalf("Snapshot returned %d tasks, want 2", len(all))
	}
	for _, snap := range all {
		switch snap.ID {
		case done.ID:
			if snap.Running {
				t.Errorf("finished task reported as running")
			}
			if snap.FinishedAt.IsZero() {
				t.Errorf("finished task missing FinishedAt")
			}
			if snap.Description != "quick task" {
				t.Errorf("description = %q, want quick task", snap.Description)
			}
		case running.ID:
			if !snap.Running {
				t.Errorf("running task reported as finished")
			}
			if snap.Command != "sleep 30" {
				t.Errorf("command = %q, want sleep 30", snap.Command)
			}
		}
	}
	if other := m.Snapshot("other_session"); len(other) != 0 {
		t.Errorf("other session sees %d tasks, want 0", len(other))
	}
}
