package agent

import (
	"testing"

	"zcode-go/internal/automation"
)

// 结果回投的三级回退（kernel-ui-decoupling-spec.md §4.1.1）：
//  1. 任务执行会话；
//  2. 创建它的会话（OriginSessionID）；
//  3. 该 workspace 最近活跃会话；
//  4. 新建。

// OriginSessionID 存在时优先回投，并被记为执行会话（下次复用）。
func TestAutomationBindsToOriginSession(t *testing.T) {
	rt := newTestRuntime(t)

	origin, err := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "用户对话", "", "")
	if err != nil {
		t.Fatalf("create origin session: %v", err)
	}
	auto := &automation.Automation{
		ID:              "auto_1",
		Title:           "daily",
		OriginSessionID: origin.ID,
	}

	sess, err := rt.sessionForAutomation(auto)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.ID != origin.ID {
		t.Fatalf("should bind to origin session %q, got %q", origin.ID, sess.ID)
	}
	if auto.SessionID != origin.ID {
		t.Fatalf("binding should be recorded for reuse, got %q", auto.SessionID)
	}
}

// 执行会话已存在时优先复用它（多次触发历史连续）。
func TestAutomationReusesExecutionSession(t *testing.T) {
	rt := newTestRuntime(t)

	exec, _ := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "执行会话", "", "")
	origin, _ := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "原始对话", "", "")

	auto := &automation.Automation{
		ID:              "auto_2",
		SessionID:       exec.ID,
		OriginSessionID: origin.ID,
	}
	sess, err := rt.sessionForAutomation(auto)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.ID != exec.ID {
		t.Fatalf("existing execution session should win, got %q want %q", sess.ID, exec.ID)
	}
}

// 原会话已删除时回退到该 workspace 最近活跃会话。
func TestAutomationFallsBackToRecentSession(t *testing.T) {
	rt := newTestRuntime(t)

	recent, err := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "最近会话", "", "")
	if err != nil {
		t.Fatalf("create recent session: %v", err)
	}
	auto := &automation.Automation{
		ID:              "auto_3",
		OriginSessionID: "sess_deleted_forever",
	}

	sess, err := rt.sessionForAutomation(auto)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.ID != recent.ID {
		t.Fatalf("should fall back to most recent session %q, got %q", recent.ID, sess.ID)
	}
}

// 归档会话不参与回退。
func TestAutomationSkipsArchivedSessions(t *testing.T) {
	rt := newTestRuntime(t)

	archived, _ := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "归档会话", "", "")
	if err := rt.SessStore.SetSessionArchived(archived.ID, true); err != nil {
		t.Fatalf("archive failed: %v", err)
	}

	auto := &automation.Automation{ID: "auto_4", Title: "unbound"}
	sess, err := rt.sessionForAutomation(auto)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.ID == archived.ID {
		t.Fatal("archived session must not receive automation results")
	}
	if sess.ID == "" {
		t.Fatal("should create a session when nothing usable remains")
	}
	if auto.SessionID != sess.ID {
		t.Fatalf("new session should be recorded, got %q", auto.SessionID)
	}
}
