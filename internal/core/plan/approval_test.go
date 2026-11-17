package plan

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
