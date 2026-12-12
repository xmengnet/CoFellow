package agent

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// TestSubagentSessionRecorder_MessageIDsDoNotCollideWithParent 是「子代理详情
// 永远停在运行中、没有输出」的回归：messages.id 是全局主键，子代理的 childLoop
// 继承父轮 turnID，消息 ID 与父会话已落盘的消息重名；若直接沿用，Append/Finish
// 会因 UNIQUE constraint failed 全部失败，子会话只剩 Start 写的 prompt。
func TestSubagentSessionRecorder_MessageIDsDoNotCollideWithParent(t *testing.T) {
	store, err := session.NewSqliteSessionStore(t.TempDir() + "/db.sqlite")
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	parent, err := store.CreateSession(t.TempDir(), "父会话")
	if err != nil {
		t.Fatalf("CreateSession(parent): %v", err)
	}
	// 父会话先落一条 turnID 派生的消息，占住全局 messages.id。
	parent.Messages = []types.ModelMessage{
		{ID: "turn_1_user", Role: types.RoleUser, Content: types.NewTextContent("父任务")},
	}
	if err := store.SaveSession(parent); err != nil {
		t.Fatalf("SaveSession(parent): %v", err)
	}

	rec := newSubagentSessionRecorder(store)
	if rec == nil {
		t.Fatal("recorder is nil")
	}
	childID, err := rec.Start(subagent.SubagentSessionInfo{
		AgentID:          "agent_x",
		SubagentType:     subagent.TypeExplore,
		Title:            "子任务",
		Prompt:           "调研",
		ParentSessionID:  parent.ID,
		ParentToolCallID: "call_1",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// 子会话沿用父轮 turnID 产生同名消息 ID（turn_1_user 与父会话完全一致）。
	msgs := []types.ModelMessage{
		{ID: "turn_1_sys", Role: types.RoleSystem, Content: types.NewTextContent("sys")},
		{ID: "turn_1_user", Role: types.RoleUser, Content: types.NewTextContent("调研")},
		{ID: "turn_1_a0", Role: types.RoleAssistant, Content: types.NewTextContent("完成")},
	}
	if err := rec.Append(childID, msgs); err != nil {
		t.Fatalf("Append must not collide with parent message IDs: %v", err)
	}
	// 幂等：同一份前缀重复覆盖保存也应成功。
	if err := rec.Append(childID, msgs); err != nil {
		t.Fatalf("Append must be idempotent: %v", err)
	}

	loaded, err := store.LoadSession(childID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.Messages) != 3 {
		t.Fatalf("child messages = %d, want 3", len(loaded.Messages))
	}
	prefix := childID + "_m"
	for i, m := range loaded.Messages {
		if !strings.HasPrefix(m.ID, prefix) {
			t.Fatalf("message %d id = %q, want prefix %q", i, m.ID, prefix)
		}
	}

	// 终态全量写同样不能撞主键。
	if err := rec.Finish(childID, subagent.StatusCompleted, msgs, "报告", ""); err != nil {
		t.Fatalf("Finish must not collide with parent message IDs: %v", err)
	}
}
