package plan

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/tools"
)

func waitForStatus(t *testing.T, ctrl *Controller, want PlanStatus) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ctrl.GetStatus() == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("status = %s, want %s", ctrl.GetStatus(), want)
}

type exitResult struct {
	output string
	err    error
}

// TestExitPlanMode_BlocksUntilApproved 验证工具真正阻塞到用户批准，而不是立即返回「待审」。
func TestExitPlanMode_BlocksUntilApproved(t *testing.T) {
	ctrl := NewController()
	_ = ctrl.EnterPlanMode()
	tool := NewExitPlanModeTool(ctrl)

	input, _ := json.Marshal(ExitPlanInput{
		Plan:           "# Plan",
		AllowedPrompts: []AllowedPrompt{{Tool: "bash", Prompt: "go test ./..."}},
	})
	done := make(chan exitResult, 1)
	go func() {
		out, err := tool.Execute(context.Background(), input)
		done <- exitResult{output: out, err: err}
	}()

	waitForStatus(t, ctrl, StatusPendingReview)
	select {
	case r := <-done:
		t.Fatalf("ExitPlanMode returned before approval: %+v", r)
	case <-time.After(50 * time.Millisecond):
	}

	if err := ctrl.ApprovePlan(); err != nil {
		t.Fatalf("ApprovePlan failed: %v", err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("ExitPlanMode failed: %v", r.err)
		}
		if !strings.Contains(r.output, "Plan approved by user") {
			t.Fatalf("expected approval output, got %q", r.output)
		}
		if !strings.Contains(r.output, "go test ./...") {
			t.Fatalf("expected grants in output, got %q", r.output)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ExitPlanMode did not unblock after approval")
	}
	if ctrl.GetStatus() != StatusApproved {
		t.Fatalf("status = %s, want approved", ctrl.GetStatus())
	}
}

// TestExitPlanMode_RejectReturnsToPlanning 验证驳回后状态回到 InPlanMode，模型可修改后重提。
func TestExitPlanMode_RejectReturnsToPlanning(t *testing.T) {
	ctrl := NewController()
	_ = ctrl.EnterPlanMode()
	tool := NewExitPlanModeTool(ctrl)

	input, _ := json.Marshal(ExitPlanInput{Plan: "# Plan"})
	done := make(chan exitResult, 1)
	go func() {
		out, err := tool.Execute(context.Background(), input)
		done <- exitResult{output: out, err: err}
	}()

	waitForStatus(t, ctrl, StatusPendingReview)
	if err := ctrl.RejectPlan("架构太复杂"); err != nil {
		t.Fatalf("RejectPlan failed: %v", err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("rejection must not be a tool error: %v", r.err)
		}
		if !strings.Contains(r.output, "Plan rejected by user: 架构太复杂") {
			t.Fatalf("unexpected rejection output: %q", r.output)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ExitPlanMode did not unblock after rejection")
	}
	if ctrl.GetStatus() != StatusInPlanMode {
		t.Fatalf("status = %s, want in_plan_mode", ctrl.GetStatus())
	}
}

// TestAwaitApproval_ContextCancel 验证取消能解除阻塞并回到方案制定态。
func TestAwaitApproval_ContextCancel(t *testing.T) {
	ctrl := NewController()
	_ = ctrl.EnterPlanMode()
	_ = ctrl.ExitPlanMode("# Plan", nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ctrl.AwaitApproval(ctx); err == nil {
		t.Fatal("expected context cancellation error")
	}
	if ctrl.GetStatus() != StatusInPlanMode {
		t.Fatalf("status = %s, want in_plan_mode after cancel", ctrl.GetStatus())
	}
	// 回到方案制定态后可以再次提交（不会被「无人等待的待审」卡住）。
	if err := ctrl.ExitPlanMode("# Plan v2", nil); err != nil {
		t.Fatalf("re-submit after cancel failed: %v", err)
	}
}

// TestApprovalResolverAndGrants 验证 CLI/自动化路径同步返回并触发授权回调。
func TestApprovalResolverAndGrants(t *testing.T) {
	ctrl := NewController()
	var granted []AllowedPrompt
	ctrl.SetGrantHandler(func(grants []AllowedPrompt) { granted = grants })
	ctrl.SetApprovalResolver(func(plan string, allowed []AllowedPrompt) Approval {
		return Approval{Approved: true, Grants: allowed}
	})

	_ = ctrl.EnterPlanMode()
	_ = ctrl.ExitPlanMode("# Plan", []AllowedPrompt{{Tool: "bash", Prompt: "go test"}})
	approval, err := ctrl.AwaitApproval(context.Background())
	if err != nil {
		t.Fatalf("AwaitApproval failed: %v", err)
	}
	if !approval.Approved {
		t.Fatal("expected approved")
	}
	if ctrl.GetStatus() != StatusApproved {
		t.Fatalf("status = %s, want approved", ctrl.GetStatus())
	}
	if len(granted) != 1 || granted[0].Tool != "bash" {
		t.Fatalf("grant handler not called correctly: %+v", granted)
	}
}

// TestSavePlanSnapshot 验证方案落盘与文件名清洗。
func TestSavePlanSnapshot(t *testing.T) {
	dir := t.TempDir()
	ctrl := NewController()
	ctrl.SetPlanDirectory(dir)
	ctrl.SetSessionIDProvider(func() string { return "sess_123/../evil" })

	_ = ctrl.EnterPlanMode()
	_ = ctrl.ExitPlanMode("# Plan\n\nDetails", nil)
	path, err := ctrl.SavePlanSnapshot()
	if err != nil {
		t.Fatalf("SavePlanSnapshot failed: %v", err)
	}
	if filepath.Dir(path) != dir {
		t.Fatalf("plan file escaped target dir: %s", path)
	}
	if strings.Contains(filepath.Base(path), "..") || strings.Contains(filepath.Base(path), "/") {
		t.Fatalf("plan filename not sanitized: %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("plan file missing: %v", err)
	}
	if string(data) != "# Plan\n\nDetails" {
		t.Fatalf("plan content mismatch: %q", string(data))
	}
}

// TestExitPlanMode_SavesPlanIntoProjectPlansDir 验证有项目身份时方案落到
// <project>/.cofellow/plans，而不是全局兜底目录；目录自带 .gitignore。
func TestExitPlanMode_SavesPlanIntoProjectPlansDir(t *testing.T) {
	project := t.TempDir()
	fallback := t.TempDir()

	ctrl := NewController()
	ctrl.SetPlanDirectory(fallback)
	ctrl.SetSessionIDProvider(func() string { return "sess_project" })
	ctrl.SetApprovalResolver(func(plan string, allowed []AllowedPrompt) Approval {
		return Approval{Approved: true, Grants: allowed}
	})
	if err := ctrl.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode failed: %v", err)
	}
	tool := NewExitPlanModeTool(ctrl)

	input, _ := json.Marshal(ExitPlanInput{Plan: "# Plan\n\nproject scoped"})
	ctx := tools.ContextWithProjectRoot(context.Background(), project)
	out, err := tool.Execute(ctx, input)
	if err != nil {
		t.Fatalf("ExitPlanMode failed: %v", err)
	}

	wantPath := filepath.Join(project, ".cofellow", "plans", "plan-sess_project.md")
	if !strings.Contains(out, wantPath) {
		t.Fatalf("output missing project plan path %q: %s", wantPath, out)
	}
	data, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("project plan file missing: %v", err)
	}
	if string(data) != "# Plan\n\nproject scoped" {
		t.Fatalf("plan content mismatch: %q", string(data))
	}

	ignorePath := filepath.Join(filepath.Dir(wantPath), ".gitignore")
	ignore, err := os.ReadFile(ignorePath)
	if err != nil {
		t.Fatalf("plan dir .gitignore missing: %v", err)
	}
	if !strings.Contains(string(ignore), "*") {
		t.Fatalf(".gitignore should ignore generated plans, got %q", string(ignore))
	}

	if _, err := os.Stat(filepath.Join(fallback, "plan-sess_project.md")); !os.IsNotExist(err) {
		t.Fatalf("project plan should not fall back to global dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(wantPath), "plan-sess_project.pending.md")); !os.IsNotExist(err) {
		t.Fatalf("approved plan should remove pending snapshot: %v", err)
	}
}

// TestExitPlanMode_FallsBackToConfiguredPlanDirWithoutProject 验证 CLI / 无项目
// 身份时仍写 Runtime 配置的全局兜底目录，保持原行为。
func TestExitPlanMode_FallsBackToConfiguredPlanDirWithoutProject(t *testing.T) {
	fallback := t.TempDir()

	ctrl := NewController()
	ctrl.SetPlanDirectory(fallback)
	ctrl.SetSessionIDProvider(func() string { return "sess_fallback" })
	ctrl.SetApprovalResolver(func(plan string, allowed []AllowedPrompt) Approval {
		return Approval{Approved: true, Grants: allowed}
	})
	if err := ctrl.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode failed: %v", err)
	}
	tool := NewExitPlanModeTool(ctrl)

	input, _ := json.Marshal(ExitPlanInput{Plan: "# Plan\n\nfallback"})
	out, err := tool.Execute(context.Background(), input)
	if err != nil {
		t.Fatalf("ExitPlanMode failed: %v", err)
	}

	wantPath := filepath.Join(fallback, "plan-sess_fallback.md")
	if !strings.Contains(out, wantPath) {
		t.Fatalf("output missing fallback plan path %q: %s", wantPath, out)
	}
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("fallback plan file missing: %v", err)
	}
}

// TestExitPlanMode_RejectKeepsOnlyPendingSnapshot 验证被驳回的方案只留待审
// 快照、不产生已批准文件，避免压缩回注把驳回方案当成已批准方案。
func TestExitPlanMode_RejectKeepsOnlyPendingSnapshot(t *testing.T) {
	project := t.TempDir()

	ctrl := NewController()
	ctrl.SetPlanDirectory(t.TempDir())
	ctrl.SetSessionIDProvider(func() string { return "sess_reject" })
	if err := ctrl.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode failed: %v", err)
	}
	tool := NewExitPlanModeTool(ctrl)

	input, _ := json.Marshal(ExitPlanInput{Plan: "# Plan\n\nrejected"})
	done := make(chan exitResult, 1)
	go func() {
		out, err := tool.Execute(tools.ContextWithProjectRoot(context.Background(), project), input)
		done <- exitResult{output: out, err: err}
	}()

	waitForStatus(t, ctrl, StatusPendingReview)
	if err := ctrl.RejectPlan("方案需要重做"); err != nil {
		t.Fatalf("RejectPlan failed: %v", err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("rejection must not be a tool error: %v", r.err)
		}
		if !strings.Contains(r.output, "Plan rejected by user") {
			t.Fatalf("unexpected rejection output: %q", r.output)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ExitPlanMode did not unblock after rejection")
	}

	dir := filepath.Join(project, ".cofellow", "plans")
	if _, err := os.Stat(filepath.Join(dir, "plan-sess_reject.pending.md")); err != nil {
		t.Fatalf("rejected plan should keep pending snapshot: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "plan-sess_reject.md")); !os.IsNotExist(err) {
		t.Fatalf("rejected plan must not create approved snapshot: %v", err)
	}
}

// TestProjectPlanDir_EmptyProjectRoot 验证空项目根不会被拼成当前目录。
func TestProjectPlanDir_EmptyProjectRoot(t *testing.T) {
	if dir := ProjectPlanDir("  "); dir != "" {
		t.Fatalf("empty project root should return empty dir, got %q", dir)
	}
}

// 显式忽略是独立语义：Approved=false + Declined=true，没有 reason。
func TestDeclinePlan_SetsDeclinedApproval(t *testing.T) {
	ctrl := NewController()
	if err := ctrl.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode: %v", err)
	}
	if err := ctrl.ExitPlanMode("# Plan", nil); err != nil {
		t.Fatalf("ExitPlanMode: %v", err)
	}
	if err := ctrl.DeclinePlan(); err != nil {
		t.Fatalf("DeclinePlan: %v", err)
	}
	approval, err := ctrl.AwaitApproval(context.Background())
	if err != nil {
		t.Fatalf("AwaitApproval: %v", err)
	}
	if approval.Approved || !approval.Declined || approval.Reason != "" {
		t.Fatalf("decline approval = %+v, want approved=false declined=true reason empty", approval)
	}
}

// 计划审批被显式忽略时，工具返回 stop-turn 信号，让本轮在结果闭合后结束。
func TestExitPlanMode_DeclineReturnsStopTurn(t *testing.T) {
	ctrl := NewController()
	ctrl.SetSessionIDProvider(func() string { return "sess_decline" })
	if err := ctrl.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode: %v", err)
	}
	tool := NewExitPlanModeTool(ctrl)

	done := make(chan exitResult, 1)
	input, _ := json.Marshal(ExitPlanInput{Plan: "# Plan"})
	go func() {
		out, err := tool.Execute(context.Background(), input)
		done <- exitResult{output: out, err: err}
	}()

	waitForStatus(t, ctrl, StatusPendingReview)
	if err := ctrl.DeclinePlan(); err != nil {
		t.Fatalf("DeclinePlan: %v", err)
	}
	select {
	case r := <-done:
		if !errors.Is(r.err, tools.ErrStopTurn) {
			t.Fatalf("decline err = %v, want ErrStopTurn", r.err)
		}
		if !strings.Contains(r.output, "not approved") {
			t.Fatalf("decline output = %q", r.output)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ExitPlanMode did not unblock after decline")
	}
}
