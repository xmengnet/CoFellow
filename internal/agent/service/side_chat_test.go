package service

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	sessionstore "liyp.cc/cofellow/internal/session"
)

// historyCapturingRunner 记录本轮实际拿到的 history（用于断言边界提醒的插入位置）。
type historyCapturingRunner struct {
	stubRunner
	lastHistory []types.ModelMessage
}

func (r *historyCapturingRunner) ExecuteTurnWithContent(ctx context.Context, content types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	r.lastHistory = append([]types.ModelMessage(nil), history...)
	return r.stubRunner.ExecuteTurnWithContent(ctx, content, history)
}

// TestApplySideChatBoundaryInsertsReminder 覆盖边界提醒的核心契约：
// 提醒必须紧贴在继承历史之后、新问题之前，且不进 transcript。
func TestApplySideChatBoundaryInsertsReminder(t *testing.T) {
	sess := &sessionstore.Session{
		ID:                "sess_child",
		TaskType:          sessionstore.SideChatTaskType,
		ForkBoundaryCount: 2,
	}
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("父问")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("父答")},
		{Role: types.RoleUser, Content: types.NewTextContent("辅助对话新问题")},
	}

	out := sessionstore.ApplySideChatBoundary(sess, history)
	if len(out) != 4 {
		t.Fatalf("expected 4 messages (2 inherited + reminder + new), got %d", len(out))
	}
	if out[0].Content.PlainText() != "父问" || out[1].Content.PlainText() != "父答" {
		t.Fatalf("inherited history mutated: %+v", out[:2])
	}
	if !strings.Contains(out[2].Content.PlainText(), "<system-reminder>") {
		t.Fatalf("reminder not inserted at boundary: %q", out[2].Content.PlainText())
	}
	if out[2].Role != types.RoleUser {
		t.Errorf("reminder should ride on a user message (system messages cannot appear mid-history), got %q", out[2].Role)
	}
	if out[3].Content.PlainText() != "辅助对话新问题" {
		t.Fatalf("new question displaced: %q", out[3].Content.PlainText())
	}

	// 入参不能被改写：transcript 必须保持纯用户内容。
	if len(history) != 3 {
		t.Fatalf("input history mutated: %d", len(history))
	}
}

// TestApplySideChatBoundaryLeavesNormalSessionAlone 覆盖普通会话：
// 没有 TaskType 或没有继承历史时，历史必须原样返回（不插任何提醒）。
func TestApplySideChatBoundaryLeavesNormalSessionAlone(t *testing.T) {
	normal := &sessionstore.Session{ID: "sess_normal"}
	history := []types.ModelMessage{{Role: types.RoleUser, Content: types.NewTextContent("普通问题")}}

	if out := sessionstore.ApplySideChatBoundary(normal, history); len(out) != len(history) {
		t.Fatalf("normal session history changed: %d -> %d", len(history), len(out))
	}

	sideNoFork := &sessionstore.Session{ID: "sess_side_empty", TaskType: sessionstore.SideChatTaskType}
	if out := sessionstore.ApplySideChatBoundary(sideNoFork, history); len(out) != len(history) {
		t.Fatal("side chat without inherited history must not insert a reminder")
	}
}

// TestCreateSideChatSessionInheritsParent 覆盖服务层入口：
// 子会话继承父会话环境、标记 TaskType、带 ForkBoundaryCount。
func TestCreateSideChatSessionInheritsParent(t *testing.T) {
	store, err := sessionstore.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	parent, err := store.CreateSessionWithProject("/repo", "父任务", "proj-1", "group-1")
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	parent.ProviderID = "magpie"
	parent.ModelID = "auto/x"
	parent.ReasoningLevel = "high"
	parent.PermissionMode = "build"
	parent.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("父问")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("父答")},
	}
	if err := store.SaveSession(parent); err != nil {
		t.Fatalf("save parent: %v", err)
	}

	var gotModelSession, gotModeSession string
	svc := New(Deps{
		Store: store,
		SetModelFor: func(sessionID, providerID, modelID, reasoning string) {
			gotModelSession = sessionID
		},
		SetModeFor: func(sessionID, mode string) { gotModeSession = sessionID },
	})

	child, err := svc.CreateSideChatSession(t.Context(), parent.ID)
	if err != nil {
		t.Fatalf("CreateSideChatSession: %v", err)
	}
	if child.TaskType != sessionstore.SideChatTaskType {
		t.Errorf("TaskType = %q", child.TaskType)
	}
	if child.ForkBoundaryCount != 2 {
		t.Errorf("ForkBoundaryCount = %d, want 2", child.ForkBoundaryCount)
	}
	if child.WorkspacePath != parent.WorkspacePath || child.ProjectID != parent.ProjectID || child.GroupID != parent.GroupID {
		t.Errorf("child must inherit workspace/project/group: %+v", child)
	}
	if gotModelSession != child.ID {
		t.Errorf("model selection not applied to child (got %q)", gotModelSession)
	}
	if gotModeSession != child.ID {
		t.Errorf("permission mode not applied to child (got %q)", gotModeSession)
	}
}

// TestCreateSideChatSessionRejectsBadParent 覆盖入参防御：空 ID 与不存在的父会话都报错。
func TestCreateSideChatSessionRejectsBadParent(t *testing.T) {
	store, err := sessionstore.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	svc := New(Deps{Store: store})

	if _, err := svc.CreateSideChatSession(t.Context(), "  "); err == nil {
		t.Fatal("expected error for empty parent id")
	}
	if _, err := svc.CreateSideChatSession(t.Context(), "sess_missing"); err == nil {
		t.Fatal("expected error for unknown parent id")
	}
}
