package subagent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归 P1 运行时补全：
//   - 已结束子代理的异步恢复（立即 ack + task-notification）；
//   - 结构化 usage 聚合与 <usage> hand-back；
//   - 停滞提醒的节奏、审批等待抑制与出队重新校验。

// waitForNotifications 轮询取走指定会话的通知，直到有内容或超时。
func waitForNotifications(t *testing.T, mgr *Manager, sessionID string) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if notes := mgr.DrainSubagentNotifications(sessionID); len(notes) > 0 {
			return notes
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for notifications on %q", sessionID)
	return nil
}

// TestSendMessage_CompletedResumesInBackground 验证已结束实例的续跑不再阻塞：
// 立即返回 ack，结果通过通知队列回到父会话。
func TestSendMessage_CompletedResumesInBackground(t *testing.T) {
	calls := 0
	model := &mockModelClient{chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
		calls++
		text := "首轮答复"
		if calls > 1 {
			text = "后台续跑答复"
		}
		return &loop.ModelStepResponse{Text: text}, nil
	}}
	mgr := NewManager(tools.NewRegistry(), model)

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:     "后台续跑",
		Prompt:          "开始",
		SubagentType:    TypeGeneralPurpose,
		ParentSessionID: "sess_parent",
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if inst.GetStatus() != StatusCompleted {
		t.Fatalf("setup status = %q", inst.GetStatus())
	}

	start := time.Now()
	ack, err := mgr.SendMessage(context.Background(), inst.ID, "继续")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("SendMessage blocked for %v; want immediate ack", elapsed)
	}
	if !strings.Contains(ack, "resuming in the background") {
		t.Fatalf("ack = %q", ack)
	}

	notes := waitForNotifications(t, mgr, "sess_parent")
	joined := strings.Join(notes, "\n")
	if !strings.Contains(joined, "后台续跑答复") || !strings.Contains(joined, "<task-notification>") {
		t.Fatalf("notification = %q", joined)
	}
}

// TestRunInstance_AggregatesUsage 验证 token / 工具 / 耗时被累加到实例，
// 并出现在 TaskOutput 与同步 hand-back 的 <usage> 块里。
func TestRunInstance_AggregatesUsage(t *testing.T) {
	model := &mockModelClient{chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
		return &loop.ModelStepResponse{
			Text:  "完成",
			Usage: &types.TokenUsage{PromptTokens: 120, CompletionTokens: 30, TotalTokens: 150},
		}, nil
	}}
	mgr := NewManager(tools.NewRegistry(), model)

	out, err := NewAgentTool(mgr).Execute(context.Background(), mustJSON(t, SpawnOptions{
		Description:  "统计",
		Prompt:       "跑一下",
		SubagentType: TypeGeneralPurpose,
	}))
	if err != nil {
		t.Fatalf("agent tool: %v", err)
	}
	if !strings.Contains(out, "<usage>") || !strings.Contains(out, "subagent_tokens: 150") {
		t.Fatalf("hand-back missing usage: %s", out)
	}

	inst := mgr.List()[0]
	usage := inst.usageSnapshot()
	if usage.InputTokens != 120 || usage.OutputTokens != 30 || usage.TotalTokens != 150 {
		t.Fatalf("usage not aggregated: %+v", usage)
	}

	snap, err := NewTaskOutputTool(mgr, nil).Execute(context.Background(),
		mustJSON(t, map[string]string{"agent_id": inst.ID}))
	if err != nil {
		t.Fatalf("TaskOutput: %v", err)
	}
	if !strings.Contains(snap, "Usage: 150 tokens") || !strings.Contains(snap, "Last activity:") {
		t.Fatalf("TaskOutput missing usage/activity: %s", snap)
	}
}

// TestWatchStall_RemindsAfterIdle 验证首次空闲即投递停滞提醒，且出队时仍有效。
func TestWatchStall_RemindsAfterIdle(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), &mockModelClient{})
	inst := newWatchedTestInstance()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go mgr.watchStallWith(ctx, inst, 20*time.Millisecond, 5*time.Millisecond, 80*time.Millisecond)

	notes := waitForNotifications(t, mgr, inst.ParentSessionID)
	joined := strings.Join(notes, "\n")
	if !strings.Contains(joined, "<background-agent-stall>") || !strings.Contains(joined, inst.ID) {
		t.Fatalf("stall notification = %q", joined)
	}

	inst.mu.Lock()
	inst.Status = StatusCompleted
	inst.mu.Unlock()
	close(inst.doneChan)
}

// TestWatchStall_SuppressedWhileWaitingPermission 验证等审批期间不提醒，
// 避免用户还没看到弹窗就被催「子代理卡住了」。
func TestWatchStall_SuppressedWhileWaitingPermission(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), &mockModelClient{})
	inst := newWatchedTestInstance()
	inst.setPermissionWaiting(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go mgr.watchStallWith(ctx, inst, 20*time.Millisecond, 5*time.Millisecond, 80*time.Millisecond)
	time.Sleep(120 * time.Millisecond)

	if notes := mgr.DrainSubagentNotifications(inst.ParentSessionID); len(notes) != 0 {
		t.Fatalf("stall reminder sent while waiting for permission: %q", notes)
	}
	close(inst.doneChan)
}

// TestDrainNotifications_RevalidatesOnDequeue 验证入队后实例已结束的提醒
// 不会在出队时送给模型。
func TestDrainNotifications_RevalidatesOnDequeue(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), &mockModelClient{})
	stale := false
	mgr.enqueueValidatedNotification("sess_p", "stale reminder", func() bool { return !stale })
	mgr.enqueueValidatedNotification("sess_p", "fresh note", nil)

	stale = true
	notes := mgr.DrainSubagentNotifications("sess_p")
	if len(notes) != 1 || notes[0] != "fresh note" {
		t.Fatalf("drain = %q, want only the valid note", notes)
	}
}

func newWatchedTestInstance() *SubagentInstance {
	now := time.Now()
	return &SubagentInstance{
		ID:              "agent_stall",
		Type:            TypeGeneralPurpose,
		Description:     "卡住的任务",
		Status:          StatusRunning,
		ParentSessionID: "sess_parent",
		CreatedAt:       now,
		lastProgressAt:  now,
		doneChan:        make(chan struct{}),
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}
