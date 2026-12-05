package agent

import (
	"testing"

	"liyp.cc/cofellow/internal/automation"
)

// 结果回投的归属规则（automation-parity-spec §4.5）：
//  1. 任务当前执行会话且未归档；
//  2. 创建它的会话（OriginSessionID）且未归档 → 首次绑定后固化；
//  3. 新建明确命名的执行会话。
//
// 「投到该 workspace 最近活跃会话」这条隐式回退已删除：它会把后台输出写进
// 用户正在看的其它任务里，既无法解释来源也污染日常对话。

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

	sess, err := rt.sessionForAutomation(auto, rt.workspacePath)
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
	sess, err := rt.sessionForAutomation(auto, rt.workspacePath)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.ID != exec.ID {
		t.Fatalf("existing execution session should win, got %q want %q", sess.ID, exec.ID)
	}
}

// 原会话与执行会话都不可用时新建专属会话，绝不改投「最近活跃会话」。
func TestAutomationCreatesOwnSessionWhenNothingUsable(t *testing.T) {
	rt := newTestRuntime(t)

	// 这个会话是「用户正在看的其它任务」，后台结果不能写进去。
	recent, err := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "最近会话", "", "")
	if err != nil {
		t.Fatalf("create recent session: %v", err)
	}
	auto := &automation.Automation{
		ID:              "auto_3",
		Title:           "每日巡检",
		OriginSessionID: "sess_deleted_forever",
	}

	sess, err := rt.sessionForAutomation(auto, rt.workspacePath)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.ID == recent.ID {
		t.Fatal("must not silently write automation output into an unrelated recent session")
	}
	if sess.ID == "" {
		t.Fatal("should create a dedicated session when nothing usable remains")
	}
	if auto.SessionID != sess.ID {
		t.Fatalf("new session should be recorded, got %q", auto.SessionID)
	}
	if sess.WorkspacePath != rt.workspacePath {
		t.Fatalf("automation session workspace = %q, want %q", sess.WorkspacePath, rt.workspacePath)
	}
}

// 归档会话不参与回退：归档的 origin 也不能被复用。
func TestAutomationSkipsArchivedSessions(t *testing.T) {
	rt := newTestRuntime(t)

	archived, _ := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "归档会话", "", "")
	if err := rt.SessStore.SetSessionArchived(archived.ID, true); err != nil {
		t.Fatalf("archive failed: %v", err)
	}

	auto := &automation.Automation{ID: "auto_4", Title: "unbound", OriginSessionID: archived.ID}
	sess, err := rt.sessionForAutomation(auto, rt.workspacePath)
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

// 任务工作区与 Runtime 当前目录不同时，执行会话落在任务自己的工作区。
func TestAutomationSessionUsesTaskWorkspace(t *testing.T) {
	rt := newTestRuntime(t)

	otherWs := t.TempDir()
	auto := &automation.Automation{ID: "auto_5", Title: "cross project"}
	sess, err := rt.sessionForAutomation(auto, otherWs)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.WorkspacePath != otherWs {
		t.Fatalf("session workspace = %q, want task workspace %q", sess.WorkspacePath, otherWs)
	}
}

// 绑定项目的任务：执行会话必须建在项目根目录，且会话带 ProjectID。
func TestAutomationSessionUsesBoundProject(t *testing.T) {
	rt := newTestRuntime(t)

	projectPath := t.TempDir()
	auto := &automation.Automation{
		ID:            "auto_proj",
		Title:         "项目任务",
		ProjectID:     "proj_demo",
		WorkspacePath: projectPath,
	}
	sess, err := rt.sessionForAutomation(auto, automation.NormalizeWorkspacePath(projectPath))
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.WorkspacePath != automation.NormalizeWorkspacePath(projectPath) {
		t.Fatalf("session workspace = %q, want project root %q", sess.WorkspacePath, projectPath)
	}
	if sess.ProjectID != "proj_demo" {
		t.Fatalf("session project = %q, want proj_demo", sess.ProjectID)
	}
}

// 任务工作区与 Runtime 当前目录不同时，执行会话落在任务自己的工作区（跨项目执行）。
func TestAutomationCrossProjectWorkspace(t *testing.T) {
	rt := newTestRuntime(t)
	runtimeWs := rt.workspacePath

	otherWs := t.TempDir()
	auto := &automation.Automation{ID: "auto_cross", Title: "跨项目"}
	sess, err := rt.sessionForAutomation(auto, otherWs)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.WorkspacePath != otherWs {
		t.Fatalf("session workspace = %q, want %q", sess.WorkspacePath, otherWs)
	}
	if sess.WorkspacePath == runtimeWs {
		t.Fatal("automation must not run in the runtime's default workspace")
	}
}

// 已绑定的执行会话属于旧工作区时（任务换项目后 SessionID 被清空），
// 下一次执行必须在新工作区重建，而不是继续写旧会话。
func TestAutomationRebuildsSessionAfterWorkspaceChange(t *testing.T) {
	rt := newTestRuntime(t)

	oldWs := t.TempDir()
	oldSess, err := rt.SessStore.CreateSessionWithProject(oldWs, "旧工作区会话", "", "")
	if err != nil {
		t.Fatalf("create old session: %v", err)
	}

	newWs := t.TempDir()
	auto := &automation.Automation{
		ID:            "auto_rebind",
		Title:         "换项目",
		WorkspacePath: newWs,
		SessionID:     oldSess.ID,
	}
	sess, err := rt.sessionForAutomation(auto, automation.NormalizeWorkspacePath(newWs))
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.ID == oldSess.ID {
		t.Fatal("a session bound to the old workspace must not be reused after rebinding")
	}
	if sess.WorkspacePath != automation.NormalizeWorkspacePath(newWs) {
		t.Fatalf("rebuilt session workspace = %q, want %q", sess.WorkspacePath, newWs)
	}
}

// project scope 不允许复用创建会话：即使工作区相同，也要新建专属执行会话。
func TestAutomationProjectScopeCreatesDedicatedSession(t *testing.T) {
	rt := newTestRuntime(t)

	origin, err := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "小满", "proj_buddy", "")
	if err != nil {
		t.Fatalf("create origin session: %v", err)
	}
	auto := &automation.Automation{
		ID:              "auto_proj_scope",
		Title:           "项目任务",
		ExecutionScope:  automation.ExecutionScopeProject,
		OriginSessionID: origin.ID,
		ProjectID:       "proj_buddy",
	}
	sess, err := rt.sessionForAutomation(auto, rt.workspacePath)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.ID == origin.ID {
		t.Fatal("project scope must not execute in the origin conversation")
	}
	if auto.SessionID != sess.ID {
		t.Fatalf("binding = %q, want %q", auto.SessionID, sess.ID)
	}
	if sess.ProjectID != "proj_buddy" {
		t.Fatalf("session project = %q, want proj_buddy", sess.ProjectID)
	}
}

// project scope 的后续运行复用已经创建的专属会话，不每次新建。
func TestAutomationProjectScopeReusesDedicatedSession(t *testing.T) {
	rt := newTestRuntime(t)

	origin, _ := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "小满", "proj_buddy", "")
	exec, _ := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "自动化 · 项目任务", "proj_buddy", "")
	auto := &automation.Automation{
		ID:              "auto_proj_reuse",
		Title:           "项目任务",
		ExecutionScope:  automation.ExecutionScopeProject,
		OriginSessionID: origin.ID,
		SessionID:       exec.ID,
		ProjectID:       "proj_buddy",
	}
	sess, err := rt.sessionForAutomation(auto, rt.workspacePath)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.ID != exec.ID {
		t.Fatalf("should reuse dedicated session %q, got %q", exec.ID, sess.ID)
	}
}

// 旧数据把 SessionID 写成 OriginSessionID：project scope 必须忽略它并重建。
func TestAutomationProjectScopeRebuildsLegacyOriginBinding(t *testing.T) {
	rt := newTestRuntime(t)

	origin, _ := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "小满", "proj_buddy", "")
	auto := &automation.Automation{
		ID:              "auto_proj_legacy",
		Title:           "项目任务",
		ExecutionScope:  automation.ExecutionScopeProject,
		OriginSessionID: origin.ID,
		SessionID:       origin.ID,
		ProjectID:       "proj_buddy",
	}
	sess, err := rt.sessionForAutomation(auto, rt.workspacePath)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.ID == origin.ID {
		t.Fatal("legacy origin binding must be rebuilt into a dedicated session")
	}
}

// assistant scope 是助手自己的提醒，继续复用主会话。
func TestAutomationAssistantScopeReusesOrigin(t *testing.T) {
	rt := newTestRuntime(t)

	origin, _ := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "小满", "proj_buddy", "")
	auto := &automation.Automation{
		ID:              "auto_assistant",
		Title:           "喝水提醒",
		ExecutionScope:  automation.ExecutionScopeAssistant,
		OriginSessionID: origin.ID,
		ProjectID:       "proj_buddy",
	}
	sess, err := rt.sessionForAutomation(auto, rt.workspacePath)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.ID != origin.ID {
		t.Fatalf("assistant scope should reuse origin %q, got %q", origin.ID, sess.ID)
	}
}

// assistant scope 的主会话已归档时明确失败，不能偷偷改投别的会话。
func TestAutomationAssistantScopeRejectsArchivedOrigin(t *testing.T) {
	rt := newTestRuntime(t)

	origin, _ := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "小满", "proj_buddy", "")
	if err := rt.SessStore.SetSessionArchived(origin.ID, true); err != nil {
		t.Fatalf("archive failed: %v", err)
	}
	auto := &automation.Automation{
		ID:              "auto_assistant_archived",
		Title:           "喝水提醒",
		ExecutionScope:  automation.ExecutionScopeAssistant,
		OriginSessionID: origin.ID,
	}
	if _, err := rt.sessionForAutomation(auto, rt.workspacePath); err == nil {
		t.Fatal("archived assistant origin must fail loudly")
	}
}

// 旧数据：助手对话里创建、没有项目归属的 session-scope 任务不能继续执行。
func TestAutomationLegacyAssistantBindingFailsLoudly(t *testing.T) {
	rt := newTestRuntime(t)

	origin, err := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "小满", "proj_buddy", "")
	if err != nil {
		t.Fatalf("create origin session: %v", err)
	}
	rt.SetAssistantSessionResolver(func(sessionID string) bool { return sessionID == origin.ID })

	auto := &automation.Automation{
		ID:              "auto_legacy_assistant",
		Title:           "旧任务",
		OriginSessionID: origin.ID,
		SessionID:       origin.ID,
	}
	if _, err := rt.sessionForAutomation(auto, rt.workspacePath); err == nil {
		t.Fatal("legacy assistant binding without a project must fail loudly")
	}
}

// 同样的旧数据，一旦补上项目归属，就必须重建到专属会话。
func TestAutomationLegacyAssistantBindingWithProjectRebuilds(t *testing.T) {
	rt := newTestRuntime(t)

	origin, _ := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "小满", "proj_buddy", "")
	rt.SetAssistantSessionResolver(func(sessionID string) bool { return sessionID == origin.ID })

	auto := &automation.Automation{
		ID:              "auto_legacy_project",
		Title:           "旧任务",
		ExecutionScope:  automation.ExecutionScopeProject,
		OriginSessionID: origin.ID,
		SessionID:       origin.ID,
		ProjectID:       "proj_work",
	}
	sess, err := rt.sessionForAutomation(auto, rt.workspacePath)
	if err != nil {
		t.Fatalf("sessionForAutomation failed: %v", err)
	}
	if sess.ID == origin.ID {
		t.Fatal("project-scoped legacy task must move to a dedicated session")
	}
}
