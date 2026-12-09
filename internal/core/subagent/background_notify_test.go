package subagent

import (
	"context"
	"encoding/json"
	"fmt"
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

// 用户在界面上点停止：必须回投一条 killed 通知，否则父会话永远等不到结果。
// 原版语义——"对话没有回复" 的真因就是这里被静默吞掉。
func TestUserStoppedSubagentNotifiesParent(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), blockingModel{})
	woke := make(chan string, 4)
	mgr.SetBackgroundWake(func(sessionID string) { woke <- sessionID })

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:      "long compile",
		Prompt:           "compile",
		ParentSessionID:  "sess_parent",
		RunInBackground:  true,
		NotifyOnComplete: true,
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	waitForRunning(t, inst)

	if !mgr.Cancel(inst.ID) {
		t.Fatal("Cancel returned false for a running instance")
	}
	select {
	case <-inst.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("stopped subagent did not finish")
	}

	// 唤醒必须在通知入队时就发出：空闲的父会话靠它起合成轮次。
	select {
	case sid := <-woke:
		if sid != "sess_parent" {
			t.Fatalf("woke session = %q, want sess_parent", sid)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stopping a subagent did not wake the parent session")
	}

	notes := mgr.DrainSubagentNotifications("sess_parent")
	if len(notes) != 1 {
		t.Fatalf("notifications = %d, want 1", len(notes))
	}
	note := notes[0]
	for _, want := range []string{
		"<status>killed</status>",
		`Agent "long compile" was stopped by user</summary>`,
	} {
		if !strings.Contains(note, want) {
			t.Fatalf("notification missing %q:\n%s", want, note)
		}
	}
	// 停止不是失败：不能给父模型发 <error>，也不能谎报 completed。
	if strings.Contains(note, "<error>") {
		t.Fatalf("killed notification must not carry <error>:\n%s", note)
	}
}

// 模型用 TaskStop 停止：同样是 killed 通知，但要写明是 CoFellow 停的，
// 父模型才不会误以为是外部打断。
func TestModelStoppedSubagentNotifiesParent(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), blockingModel{})

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:      "stuck scan",
		Prompt:           "scan",
		ParentSessionID:  "sess_parent",
		RunInBackground:  true,
		NotifyOnComplete: true,
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	waitForRunning(t, inst)

	if _, err := NewTaskStopTool(mgr, nil).Execute(context.Background(),
		json.RawMessage(fmt.Sprintf(`{"agent_id":%q}`, inst.ID))); err != nil {
		t.Fatalf("TaskStop: %v", err)
	}
	select {
	case <-inst.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("stopped subagent did not finish")
	}

	notes := mgr.DrainSubagentNotifications("sess_parent")
	if len(notes) != 1 {
		t.Fatalf("notifications = %d, want 1", len(notes))
	}
	if !strings.Contains(notes[0], "was stopped by CoFellow</summary>") {
		t.Fatalf("model-initiated stop wording wrong:\n%s", notes[0])
	}
}

// waitForRunning 等实例真正进入 running：后台派发是先返回再起协程。
func waitForRunning(t *testing.T, inst *SubagentInstance) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for inst.GetStatus() != StatusRunning {
		if time.Now().After(deadline) {
			t.Fatalf("instance never reached running (status %q)", inst.GetStatus())
		}
		time.Sleep(5 * time.Millisecond)
	}
}
