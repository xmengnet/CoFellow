package subagent

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归 P1-2：进程重启后实例表为空，SendMessage 必须能从持久化
// 子会话冷恢复（历史 + 身份 + 同一条子会话），再走正常的续跑路径。

// fakeColdLoader 用固定结果模拟「从存储里读回一条子会话」。
type fakeColdLoader struct {
	cold ColdSubagent
	ok   bool
	err  error
}

func (l fakeColdLoader) LoadSubagentInstance(string) (ColdSubagent, bool, error) {
	return l.cold, l.ok, l.err
}

// TestSendMessage_ColdRestoresFromSession 验证冷恢复后：
// 旧 transcript 进入模型请求、续跑在后台完成并通过通知送回、事件仍写回原子会话。
//
// 有父会话时续跑是后台化的（立即 ack），因此结果从通知队列读取，
// 而不是 SendMessage 的返回值。
func TestSendMessage_ColdRestoresFromSession(t *testing.T) {
	base := tools.NewRegistry()

	var seen []types.ModelMessage
	model := &mockModelClient{chatFunc: func(_ context.Context, msgs []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
		seen = append([]types.ModelMessage(nil), msgs...)
		return &loop.ModelStepResponse{Text: "续跑答复"}, nil
	}}

	mgr := NewManager(base, model)
	mgr.SetSessionLoader(fakeColdLoader{ok: true, cold: ColdSubagent{
		SessionID:       "sess_cold",
		AgentID:         "agent_cold",
		SubagentType:    TypeGeneralPurpose,
		Description:     "旧任务",
		ParentSessionID: "sess_parent",
		ParentCallID:    "call_old",
		Status:          StatusCompleted,
		History: []types.ModelMessage{
			{Role: types.RoleSystem, Content: types.NewTextContent("旧系统提示")},
			{Role: types.RoleUser, Content: types.NewTextContent("旧任务原文")},
			{Role: types.RoleAssistant, Content: types.NewTextContent("旧结论")},
		},
	}})

	ack, err := mgr.SendMessage(context.Background(), "agent_cold", "接着做")
	if err != nil {
		t.Fatalf("cold SendMessage failed: %v", err)
	}
	if !strings.Contains(ack, "resuming in the background") {
		t.Fatalf("ack = %q, want background resumption notice", ack)
	}

	// 有父会话时结果通过 task-notification 回来，必须等到它真正完成。
	notes := waitForNotifications(t, mgr, "sess_parent")
	if !strings.Contains(strings.Join(notes, "\n"), "续跑答复") {
		t.Fatalf("notification missing reply: %q", notes)
	}

	// 旧 transcript 必须真的进了模型请求，否则续跑等于从零开始。
	joined := modelHistoryText(seen)
	if !strings.Contains(joined, "旧结论") {
		t.Fatalf("restored history not sent to the model: %q", joined)
	}
	if !strings.Contains(joined, "接着做") {
		t.Fatalf("new message missing from the model request: %q", joined)
	}

	inst, ok := mgr.Get("agent_cold")
	if !ok {
		t.Fatal("restored instance was not registered")
	}
	if inst.Type != TypeGeneralPurpose || inst.ParentSessionID != "sess_parent" || inst.ParentCallID != "call_old" {
		t.Fatalf("identity not restored: %+v", inst)
	}
	if got := mgr.subagentSessionID("agent_cold"); got != "sess_cold" {
		t.Fatalf("continued run must reuse the original session, got %q", got)
	}
	if inst.GetStatus() != StatusCompleted {
		t.Fatalf("status = %q, want completed", inst.GetStatus())
	}
}

// TestSendMessage_ColdRestoreMissKeepsNotFound 验证加载器未命中时行为不变。
func TestSendMessage_ColdRestoreMissKeepsNotFound(t *testing.T) {
	mgr := NewManager(tools.NewRegistry(), &countingModel{})
	mgr.SetSessionLoader(fakeColdLoader{ok: false})

	_, err := mgr.SendMessage(context.Background(), "agent_missing", "hi")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("want not found, got %v", err)
	}
}

// modelHistoryText 拼接一次请求里的全部文本，便于断言。
func modelHistoryText(msgs []types.ModelMessage) string {
	var sb strings.Builder
	for _, msg := range msgs {
		sb.WriteString(msg.Content.PlainText())
		sb.WriteByte('\n')
	}
	return sb.String()
}
