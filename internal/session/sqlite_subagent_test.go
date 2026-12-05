package session

import (
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// openTestSqliteStore 建一个临时 SQLite 会话库。
func openTestSqliteStore(t *testing.T) *SqliteSessionStore {
	t.Helper()
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// createSqliteSubagentSession 在 SQLite 实现上建一条子智能体子会话。
func createSqliteSubagentSession(t *testing.T, store Store, parentID, agentID, subType, toolCallID string) *Session {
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

// TestSqliteSessionStore_SubagentSessionsRoundTrip 验证三个 subagent 字段
// 能完整往返（建表列 / upsert / load / 列表 Scan 四处的列顺序必须一致）。
func TestSqliteSessionStore_SubagentSessionsRoundTrip(t *testing.T) {
	store := openTestSqliteStore(t)
	parent, err := store.CreateSession(t.TempDir(), "父任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	child := createSqliteSubagentSession(t, store, parent.ID, "agent_x", "explore", "call_x")

	loaded, err := store.LoadSession(child.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.TaskType != SubagentTaskType || loaded.SubagentID != "agent_x" ||
		loaded.SubagentType != "explore" || loaded.ParentToolCallID != "call_x" ||
		loaded.ParentSessionID != parent.ID {
		t.Fatalf("subagent identity lost on load: %+v", loaded)
	}
	if len(loaded.Messages) != 2 {
		t.Fatalf("messages not persisted: %d", len(loaded.Messages))
	}
}

// TestSqliteSessionStore_SubagentStatusRoundTrip 验证子会话终态能落盘并出现在列表里：
// 进程重启后列表不能把 failed/killed 的历史子代理都显示成 completed。
func TestSqliteSessionStore_SubagentStatusRoundTrip(t *testing.T) {
	store := openTestSqliteStore(t)
	parent, err := store.CreateSession(t.TempDir(), "父任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	child := createSqliteSubagentSession(t, store, parent.ID, "agent_k", "general-purpose", "call_k")
	child.SubagentStatus = "killed"
	if err := store.SaveSession(child); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	loaded, err := store.LoadSession(child.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.SubagentStatus != "killed" {
		t.Fatalf("SubagentStatus = %q, want killed", loaded.SubagentStatus)
	}

	metas, err := store.ListSubagentSessions(parent.ID)
	if err != nil {
		t.Fatalf("ListSubagentSessions: %v", err)
	}
	if len(metas) != 1 || metas[0].SubagentStatus != "killed" {
		t.Fatalf("meta status not scanned: %+v", metas)
	}
}

// TestSqliteSessionStore_ListSubagentSessions 覆盖按父会话筛选与主列表排除。
func TestSqliteSessionStore_ListSubagentSessions(t *testing.T) {
	store := openTestSqliteStore(t)
	parentA, err := store.CreateSession(t.TempDir(), "父 A")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	parentB, err := store.CreateSession(t.TempDir(), "父 B")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	a1 := createSqliteSubagentSession(t, store, parentA.ID, "agent_a1", "explore", "call_a1")
	a2 := createSqliteSubagentSession(t, store, parentA.ID, "agent_a2", "code-search", "call_a2")
	createSqliteSubagentSession(t, store, parentB.ID, "agent_b1", "explore", "call_b1")

	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	for _, m := range metas {
		if m.IsAuxiliary() {
			t.Fatalf("auxiliary session leaked into main list: %+v", m)
		}
	}

	got, err := store.ListSubagentSessions(parentA.ID)
	if err != nil {
		t.Fatalf("ListSubagentSessions: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d subagent sessions, want 2", len(got))
	}
	if got[0].ID != a1.ID || got[1].ID != a2.ID {
		t.Fatalf("wrong order/content: %+v", got)
	}
	if got[0].SubagentID != "agent_a1" || got[1].SubagentType != "code-search" {
		t.Fatalf("identity fields not scanned: %+v", got)
	}

	empty, err := store.ListSubagentSessions("")
	if err != nil {
		t.Fatalf("ListSubagentSessions(empty): %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("empty parent id must return nothing, got %d", len(empty))
	}
}

// TestSqliteSessionStore_DeleteSessionCascadesSubagents 验证 SQL 级联删除：
// 父会话消失时它的子会话记录也一并删除，且不影响无关会话。
func TestSqliteSessionStore_DeleteSessionCascadesSubagents(t *testing.T) {
	store := openTestSqliteStore(t)
	parent, err := store.CreateSession(t.TempDir(), "父任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	child := createSqliteSubagentSession(t, store, parent.ID, "agent_1", "explore", "call_1")
	other := createSqliteSubagentSession(t, store, "sess_other", "agent_2", "explore", "call_2")

	if err := store.DeleteSession(parent.ID); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := store.LoadSession(child.ID); err == nil {
		t.Error("child subagent session should be deleted with its parent")
	}
	if _, err := store.LoadSession(other.ID); err != nil {
		t.Errorf("subagent of another parent must survive: %v", err)
	}
}
