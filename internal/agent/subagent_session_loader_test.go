package agent

import (
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// TestSubagentSessionLoader_LoadsByAgentID 验证冷恢复能在全量会话里按
// SubagentID 找到子会话，并带出续跑需要的全部事实。
func TestSubagentSessionLoader_LoadsByAgentID(t *testing.T) {
	store, err := session.NewSessionStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	sess, err := store.CreateSession(t.TempDir(), "旧任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sess.TaskType = session.SubagentTaskType
	sess.SubagentID = "agent_cold"
	sess.SubagentType = "explore"
	sess.ParentSessionID = "sess_parent"
	sess.ParentToolCallID = "call_old"
	sess.SubagentStatus = "killed"
	sess.WorkspacePath = filepath.Join(t.TempDir(), "exec")
	sess.ProjectRoot = filepath.Join(t.TempDir(), "repo")
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("旧任务原文")},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	loader := newSubagentSessionLoader(store)
	cold, ok, err := loader.LoadSubagentInstance("agent_cold")
	if err != nil || !ok {
		t.Fatalf("load failed: ok=%v err=%v", ok, err)
	}
	if cold.SessionID != sess.ID || cold.SubagentType != "explore" || cold.Description != "旧任务" {
		t.Fatalf("identity mismatch: %+v", cold)
	}
	if cold.ParentSessionID != "sess_parent" || cold.ParentCallID != "call_old" || cold.Status != "killed" {
		t.Fatalf("lineage/status mismatch: %+v", cold)
	}
	if cold.WorkspacePath != sess.WorkspacePath || cold.ProjectRoot != sess.ProjectRoot {
		t.Fatalf("workspace/project not restored: %+v", cold)
	}
	if len(cold.History) != 1 || cold.History[0].Content.PlainText() != "旧任务原文" {
		t.Fatalf("history mismatch: %+v", cold.History)
	}

	if _, ok, err := loader.LoadSubagentInstance("agent_nope"); err != nil || ok {
		t.Fatalf("unknown agent should miss cleanly: ok=%v err=%v", ok, err)
	}
}
