package bash

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"zcode-go/internal/tools"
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
	if len(notes) != 1 || !strings.Contains(notes[0], "<status>cancelled</status>") {
		t.Fatalf("unexpected cancel notification: %v", notes)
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
