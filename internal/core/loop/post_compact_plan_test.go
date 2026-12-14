package loop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件锁定「压缩后回注已批准方案」的契约。
//
// 对齐原版 runtime/helpers/plan-file-continuity.ts：
//   - 只读已批准文件 plan-<session>.md，不读 .pending.md；
//   - 正文逐字带文件路径、方案内容与继续提示；
//   - 引用同时写进 CompactBoundary，供冷恢复重建投影。

func writeProjectPlan(t *testing.T, project, name, content string) string {
	t.Helper()
	dir := filepath.Join(project, ".cofellow", "plans")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir plan dir: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write plan: %v", err)
	}
	return path
}

func TestPostCompactPlanReference_InjectsApprovedPlan(t *testing.T) {
	project := t.TempDir()
	sessionID := "sess_plan"
	path := writeProjectPlan(t, project, "plan-sess_plan.md", "1. Keep the approved plan\n2. Verify after compact")

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	ctx := tools.ContextWithSession(t.Context(), sessionID)
	opts := TurnLoopOptions{PlanFileReference: true, ProjectRoot: project}
	boundary := &types.CompactBoundary{ID: "cmp_1", Summary: "summary"}

	got := l.postCompactPlanReference(ctx, opts, []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("summary"), CompactSummary: true},
		{Role: types.RoleUser, Content: types.NewTextContent("preserved user turn")},
	}, boundary)

	if len(got) != 3 {
		t.Fatalf("expected summary + plan reference + preserved tail, got %d messages", len(got))
	}
	// 必须插在摘要之后、保留段之前：追加到末尾会在每轮重建投影时
	// 变成「最后一条消息」，语义从上下文变成追赶指令。
	note := got[1]
	if !note.Synthetic {
		t.Fatal("plan reference must be synthetic so hydrate does not render it as a user bubble")
	}
	if note.Role != types.RoleUser {
		t.Fatalf("plan reference should be a user-role reminder, got %s", note.Role)
	}
	body := note.Content.Text
	for _, want := range []string{
		"A plan file exists from plan mode at: " + path,
		"Plan contents:",
		"1. Keep the approved plan",
		"2. Verify after compact",
		"If this plan is relevant to the current work and not already complete, continue working on it.",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("plan reference missing %q:\n%s", want, body)
		}
	}
	if boundary.PlanFileReference != body {
		t.Fatalf("boundary must persist the same reference for cold restore")
	}
	if got[2].Content.Text != "preserved user turn" {
		t.Fatalf("plan reference must keep the preserved tail after it: %+v", got[2])
	}
}

func TestPostCompactPlanReference_IgnoresPendingSnapshot(t *testing.T) {
	project := t.TempDir()
	sessionID := "sess_plan"
	writeProjectPlan(t, project, "plan-sess_plan.pending.md", "rejected draft")

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	ctx := tools.ContextWithSession(t.Context(), sessionID)
	opts := TurnLoopOptions{PlanFileReference: true, ProjectRoot: project}
	boundary := &types.CompactBoundary{ID: "cmp_1", Summary: "summary"}
	history := []types.ModelMessage{{Role: types.RoleSystem, Content: types.NewTextContent("summary")}}

	got := l.postCompactPlanReference(ctx, opts, history, boundary)

	if len(got) != len(history) {
		t.Fatalf("pending plan must not be injected, got %d messages", len(got))
	}
	if boundary.PlanFileReference != "" {
		t.Fatalf("pending plan must not persist a reference: %q", boundary.PlanFileReference)
	}
}

func TestPostCompactPlanReference_UsesFallbackDirWithoutProject(t *testing.T) {
	fallback := t.TempDir()
	sessionID := "sess_cli"
	if err := os.WriteFile(filepath.Join(fallback, "plan-sess_cli.md"), []byte("fallback plan"), 0o600); err != nil {
		t.Fatalf("write fallback plan: %v", err)
	}

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	ctx := tools.ContextWithSession(t.Context(), sessionID)
	opts := TurnLoopOptions{PlanFileReference: true, PlanFallbackDir: fallback}

	got := l.postCompactPlanReference(ctx, opts, nil, &types.CompactBoundary{})
	if len(got) != 1 || !strings.Contains(got[0].Content.Text, "fallback plan") {
		t.Fatalf("fallback plan reference missing: %+v", got)
	}
}

func TestPostCompactPlanReference_DisabledForSubagent(t *testing.T) {
	project := t.TempDir()
	writeProjectPlan(t, project, "plan-sess_plan.md", "approved")

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	ctx := tools.ContextWithSession(t.Context(), "sess_plan")
	// 子代理不开启 PlanFileReference：它与父会话共享 SessionFromContext。
	opts := TurnLoopOptions{ProjectRoot: project}
	boundary := &types.CompactBoundary{}

	got := l.postCompactPlanReference(ctx, opts, nil, boundary)
	if len(got) != 0 {
		t.Fatalf("disabled plan reference must inject nothing, got %d", len(got))
	}
	if boundary.PlanFileReference != "" {
		t.Fatalf("disabled plan reference must not persist: %q", boundary.PlanFileReference)
	}
}

func TestPostCompactPlanReference_DedupesSameReference(t *testing.T) {
	project := t.TempDir()
	writeProjectPlan(t, project, "plan-sess_plan.md", "approved")

	l := NewTurnLoop(tools.NewRegistry(), nil, TurnLoopOptions{})
	ctx := tools.ContextWithSession(t.Context(), "sess_plan")
	opts := TurnLoopOptions{PlanFileReference: true, ProjectRoot: project}
	boundary := &types.CompactBoundary{}

	first := l.postCompactPlanReference(ctx, opts, nil, boundary)
	second := l.postCompactPlanReference(ctx, opts, first, boundary)
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("plan reference must not duplicate: first=%d second=%d", len(first), len(second))
	}
}
