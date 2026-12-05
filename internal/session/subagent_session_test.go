package session

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// createSubagentSession 建一个子智能体子会话，模拟 Runtime 里的记录器行为：
// 先建普通会话，再补 TaskType 与三个反查字段并落盘。
func createSubagentSession(t *testing.T, store Store, parentID, agentID, subType, toolCallID string) *Session {
	t.Helper()
	sess, err := store.CreateSession(t.TempDir(), "子智能体: "+agentID)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.TaskType = SubagentTaskType
	sess.ParentSessionID = parentID
	sess.SubagentID = agentID
	sess.SubagentType = subType
	sess.ParentToolCallID = toolCallID
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("调研一下")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("报告正文")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	return sess
}

// TestSession_IsSubagent_And_Auxiliary 锁定两个判定的语义：
// 子会话既不能出现在主任务列表，也必须能与辅助对话区分。
func TestSession_IsSubagent_And_Auxiliary(t *testing.T) {
	sub := &Session{TaskType: SubagentTaskType}
	if !sub.IsSubagent() {
		t.Error("subagent session must report IsSubagent")
	}
	if sub.IsSideChat() {
		t.Error("subagent session must not report IsSideChat")
	}
	if !sub.IsAuxiliary() {
		t.Error("subagent session must be auxiliary (excluded from main list)")
	}

	meta := SessionMeta{TaskType: SubagentTaskType}
	if !meta.IsSubagent() || !meta.IsAuxiliary() {
		t.Error("SessionMeta must mirror Session semantics")
	}

	plain := &Session{}
	if plain.IsSubagent() || plain.IsAuxiliary() {
		t.Error("plain session must not be auxiliary")
	}

	side := &Session{TaskType: SideChatTaskType}
	if side.IsSubagent() {
		t.Error("side chat must not report IsSubagent")
	}
	if !side.IsAuxiliary() {
		t.Error("side chat is still auxiliary")
	}
}

// TestListSessions_ExcludesSubagentSessions 验证子会话不会漏进主任务列表。
func TestListSessions_ExcludesSubagentSessions(t *testing.T) {
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	parent, err := store.CreateSession(t.TempDir(), "父任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	child := createSubagentSession(t, store, parent.ID, "agent_1", "explore", "call_1")

	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	for _, m := range metas {
		if m.ID == child.ID {
			t.Fatalf("subagent session leaked into main task list: %+v", m)
		}
	}

	all, err := store.ListSessionsIncludingSideChats()
	if err != nil {
		t.Fatalf("ListSessionsIncludingSideChats: %v", err)
	}
	var found *SessionMeta
	for i := range all {
		if all[i].ID == child.ID {
			found = &all[i]
		}
	}
	if found == nil {
		t.Fatal("subagent session missing from the full session list")
	}
	if found.SubagentID != "agent_1" || found.SubagentType != "explore" || found.ParentToolCallID != "call_1" {
		t.Fatalf("subagent identity lost in meta: %+v", found)
	}
}

// TestListSubagentSessions_FiltersByParent 验证按父会话精确筛选，
// 并且空父 ID 不做全表扫描（返回空切片）。
func TestListSubagentSessions_FiltersByParent(t *testing.T) {
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	parentA, err := store.CreateSession(t.TempDir(), "父任务 A")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	parentB, err := store.CreateSession(t.TempDir(), "父任务 B")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	a1 := createSubagentSession(t, store, parentA.ID, "agent_a1", "explore", "call_a1")
	a2 := createSubagentSession(t, store, parentA.ID, "agent_a2", "code-search", "call_a2")
	b1 := createSubagentSession(t, store, parentB.ID, "agent_b1", "explore", "call_b1")

	got, err := store.ListSubagentSessions(parentA.ID)
	if err != nil {
		t.Fatalf("ListSubagentSessions: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d subagent sessions, want 2: %+v", len(got), got)
	}
	ids := map[string]bool{got[0].ID: true, got[1].ID: true}
	if !ids[a1.ID] || !ids[a2.ID] {
		t.Fatalf("wrong subagent sessions returned: %+v", got)
	}
	// 正序：先创建的先出现，与父轮里 Agent 工具调用的先后一致。
	if got[0].ID != a1.ID {
		t.Errorf("expect ascending creation order, got %q first", got[0].ID)
	}
	if b1.ID == "" {
		t.Fatal("parent B subagent should exist")
	}

	empty, err := store.ListSubagentSessions("")
	if err != nil {
		t.Fatalf("ListSubagentSessions(empty): %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("empty parent id must return nothing, got %d", len(empty))
	}
}

// TestDeleteSession_CascadesSubagentSessions 验证删除父会话时子会话一并清理：
// 否则重启后索引里会积累既无入口也无意义的孤儿记录。
func TestDeleteSession_CascadesSubagentSessions(t *testing.T) {
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	parent, err := store.CreateSession(t.TempDir(), "父任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	childA := createSubagentSession(t, store, parent.ID, "agent_1", "explore", "call_1")
	childB := createSubagentSession(t, store, parent.ID, "agent_2", "explore", "call_2")

	// 无关会话不能被误删。
	other, err := store.CreateSession(t.TempDir(), "别的任务")
	if err != nil {
		t.Fatalf("CreateSession(other): %v", err)
	}

	if err := store.DeleteSession(parent.ID); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}

	for _, id := range []string{parent.ID, childA.ID, childB.ID} {
		if _, err := store.LoadSession(id); err == nil {
			t.Errorf("session %q should be deleted", id)
		}
	}
	if _, err := store.LoadSession(other.ID); err != nil {
		t.Errorf("unrelated session must survive: %v", err)
	}
}
