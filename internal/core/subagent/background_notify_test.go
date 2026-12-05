package subagent

import (
	"context"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// instantModel 立即返回一段最终报告，用于验证后台完成通知。
type instantModel struct{ text string }

func (m instantModel) Chat(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	return &loop.ModelStepResponse{Text: m.text}, nil
}

func TestAgentToolAlwaysBackgroundHidesFlag(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), instantModel{text: "done"})

	props := func() map[string]interface{} {
		meta := NewAgentTool(mgr).Metadata()
		schema, _ := meta.Parameters.(map[string]interface{})
		raw, _ := schema["properties"].(map[string]interface{})
		return raw
	}

	if _, ok := props()["run_in_background"]; !ok {
		t.Fatal("default mode must expose run_in_background")
	}

	mgr.SetAlwaysBackground(true)
	if _, ok := props()["run_in_background"]; ok {
		t.Fatal("always-background mode must hide run_in_background from the model schema")
	}
	if desc := NewAgentTool(mgr).Metadata().Description; !strings.Contains(desc, "总在后台") {
		t.Fatalf("description should mention background execution, got %q", desc)
	}
}

func TestAgentToolAlwaysBackgroundLaunchesAsyncAndNotifies(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), instantModel{text: "child result"})
	mgr.SetAlwaysBackground(true)

	woke := make(chan string, 1)
	mgr.SetBackgroundWake(func(sessionID string) { woke <- sessionID })

	tool := NewAgentTool(mgr)
	ctx := tools.ContextWithSession(context.Background(), "sess_parent")
	out, err := tool.Execute(ctx, []byte(`{"description":"scan","prompt":"do work"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "launched in background") {
		t.Fatalf("Agent result = %q, want async launch", out)
	}

	select {
	case sid := <-woke:
		if sid != "sess_parent" {
			t.Fatalf("wake session = %q, want sess_parent", sid)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("background completion did not wake the parent session")
	}

	notes := mgr.DrainSubagentNotifications("sess_parent")
	if len(notes) != 1 {
		t.Fatalf("notifications = %d, want 1", len(notes))
	}
	note := notes[0]
	for _, want := range []string{"<task-notification>", "completed", "scan", "child result"} {
		if !strings.Contains(note, want) {
			t.Fatalf("notification missing %q:\n%s", want, note)
		}
	}
	if mgr.HasPendingSubagentNotifications("sess_parent") {
		t.Fatal("drain must clear the queue")
	}
}

func TestBackgroundNotificationSkippedWhenNotifyDisabled(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), instantModel{text: "done"})

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:      "no notify",
		Prompt:           "do work",
		ParentSessionID:  "sess_parent",
		RunInBackground:  true,
		NotifyOnComplete: false,
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	select {
	case <-inst.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("background subagent did not finish")
	}
	if mgr.HasPendingSubagentNotifications("sess_parent") {
		t.Fatal("NotifyOnComplete=false must not enqueue a notification")
	}
}

// 用户停止/应用退出取消子代理时，不能再排一条完成通知去唤醒新回合。
func TestBackgroundNotificationSkippedWhenCanceled(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), blockingModel{})

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:      "cancelled",
		Prompt:           "wait",
		ParentSessionID:  "sess_parent",
		RunInBackground:  true,
		NotifyOnComplete: true,
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	mgr.CancelAll()
	select {
	case <-inst.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled subagent did not finish")
	}
	if mgr.HasPendingSubagentNotifications("sess_parent") {
		t.Fatal("cancelled subagent must not enqueue a completion notification")
	}
}
