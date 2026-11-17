package plan

import (
	"context"
	"testing"
	"time"
)

// TestLeavePlanModeClearsState 验证退出计划模式会清空方案与审批状态：
// 切到其它执行档位后，会话顶部不应再挂计划横幅。
func TestLeavePlanModeClearsState(t *testing.T) {
	ctrl := NewController()
	if err := ctrl.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode: %v", err)
	}
	if err := ctrl.ExitPlanMode("## Step 1", nil); err != nil {
		t.Fatalf("ExitPlanMode: %v", err)
	}
	if ctrl.GetStatus() != StatusPendingReview {
		t.Fatalf("status = %s, want pending_review", ctrl.GetStatus())
	}

	ctrl.LeavePlanMode()

	if ctrl.GetStatus() != StatusNone {
		t.Errorf("status = %s, want none", ctrl.GetStatus())
	}
	if content, _, _ := ctrl.GetPlan(); content != "" {
		t.Errorf("plan content = %q, want cleared", content)
	}
	if ctrl.IsInPlanMode() {
		t.Error("IsInPlanMode should be false after LeavePlanMode")
	}
}

// TestLeavePlanModeUnblocksPendingQuestion 等待中的提问必须被唤醒，
// 否则切走计划模式后执行协程会一直挂到轮次结束。
func TestLeavePlanModeUnblocksPendingQuestion(t *testing.T) {
	ctrl := NewController()
	qs := []Question{{
		Header:   "Scope",
		Question: "Which scope?",
		Options:  []QuestionOption{{Label: "A"}, {Label: "B"}},
	}}

	done := make(chan map[string]string, 1)
	go func() {
		answers, err := ctrl.AskQuestions(context.Background(), qs)
		if err != nil {
			t.Errorf("AskQuestions returned error: %v", err)
			done <- nil
			return
		}
		done <- answers
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(ctrl.GetPendingQuestions()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if len(ctrl.GetPendingQuestions()) != 1 {
		t.Fatal("question was not published")
	}

	ctrl.LeavePlanMode()

	select {
	case answers := <-done:
		if answers == nil {
			t.Fatal("AskQuestions did not unblock")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("LeavePlanMode did not unblock the pending question")
	}
}
