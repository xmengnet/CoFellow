package plan

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPlan_LifecycleFlow(t *testing.T) {
	ctrl := NewController()

	if ctrl.IsInPlanMode() {
		t.Errorf("initially should not be in plan mode")
	}

	// 1. 进入计划模式
	if err := ctrl.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode failed: %v", err)
	}
	if !ctrl.IsInPlanMode() || ctrl.GetStatus() != StatusInPlanMode {
		t.Errorf("expected InPlanMode, got %v", ctrl.GetStatus())
	}

	// 2. 空计划退出应失败
	if err := ctrl.ExitPlanMode("", nil); err == nil {
		t.Errorf("expected error when exiting with empty plan, got nil")
	}

	// 3. 正常退出计划模式，进入待审
	planText := "## Step 1: Add types\n## Step 2: Implement logic"
	if err := ctrl.ExitPlanMode(planText, []AllowedPrompt{{Tool: "Bash", Prompt: "go test"}}); err != nil {
		t.Fatalf("ExitPlanMode failed: %v", err)
	}

	if ctrl.GetStatus() != StatusPendingReview {
		t.Errorf("expected StatusPendingReview, got %v", ctrl.GetStatus())
	}

	content, prompts, status := ctrl.GetPlan()
	if content != planText || len(prompts) != 1 || status != StatusPendingReview {
		t.Errorf("unexpected plan state: %s, %d, %v", content, len(prompts), status)
	}

	// 4. 用户审批通过
	if err := ctrl.ApprovePlan(); err != nil {
		t.Fatalf("ApprovePlan failed: %v", err)
	}
	if ctrl.GetStatus() != StatusApproved {
		t.Errorf("expected StatusApproved, got %v", ctrl.GetStatus())
	}
}

func TestPlan_RejectFlow(t *testing.T) {
	ctrl := NewController()
	_ = ctrl.EnterPlanMode()
	_ = ctrl.ExitPlanMode("Some Plan", nil)

	if err := ctrl.RejectPlan("Architecture is too complex"); err != nil {
		t.Fatalf("RejectPlan failed: %v", err)
	}
	if ctrl.GetStatus() != StatusRejected {
		t.Errorf("expected StatusRejected, got %v", ctrl.GetStatus())
	}
}

func TestPlan_AskQuestions(t *testing.T) {
	qs := []Question{
		{
			Header:   "Auth Type",
			Question: "Which auth method should we use?",
			Options: []QuestionOption{
				{Label: "OAuth2 (Recommended)", Description: "Standard OAuth2 flow"},
				{Label: "API Key", Description: "Simple token"},
			},
		},
	}

	// 1. 阻塞语义：AskQuestions 必须等到 SubmitAnswers 才返回，且拿到的是用户真实选择，
	//    而不是旧实现里的「默认第一个选项」。
	ctrl := NewController()
	done := make(chan map[string]string, 1)
	go func() {
		answers, err := ctrl.AskQuestions(context.Background(), qs)
		if err != nil {
			t.Errorf("AskQuestions failed: %v", err)
			done <- nil
			return
		}
		done <- answers
	}()

	// 问题挂起后 UI 才能渲染卡片：等待 pending 状态出现。
	waitForPendingQuestions(t, ctrl, 1)

	if got := ctrl.GetAnswers(); got[qs[0].Question] != "" {
		t.Fatalf("AskQuestions must not fabricate an answer, got %q", got[qs[0].Question])
	}
	ctrl.SubmitAnswers(map[string]string{qs[0].Question: "API Key"})

	select {
	case answers := <-done:
		if answers == nil {
			t.Fatal("AskQuestions returned no answers")
		}
		if answers[qs[0].Question] != "API Key" {
			t.Errorf("expected user answer 'API Key', got %s", answers[qs[0].Question])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AskQuestions did not unblock after SubmitAnswers")
	}

	// 2. ctx 取消必须解除阻塞，不能把执行协程永久挂死。
	ctrl2 := NewController()
	cancelCtx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := ctrl2.AskQuestions(cancelCtx, qs)
		errCh <- err
	}()
	waitForPendingQuestions(t, ctrl2, 1)
	cancel()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected context cancellation error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AskQuestions ignored context cancellation")
	}

	// 3. 自定义回调解析（CLI/自动化路径）仍然同步返回。
	ctrl3 := NewController()
	ctrl3.SetAnswerResolver(func(q Question) string { return "API Key" })
	answers3, err := ctrl3.AskQuestions(context.Background(), qs)
	if err != nil {
		t.Fatalf("AskQuestions with resolver failed: %v", err)
	}
	if answers3[qs[0].Question] != "API Key" {
		t.Errorf("expected custom answer 'API Key', got %s", answers3[qs[0].Question])
	}
}

// TestPlan_AskQuestionsSerializesConcurrentRequests 验证同一 Controller 上并发到达的
// 多个 AskQuestions 调用必须串行排队：后发请求不得覆盖先发请求的 pendingQuestions/answerCh。
func TestPlan_AskQuestionsSerializesConcurrentRequests(t *testing.T) {
	ctrl := NewController()
	q1 := []Question{{Question: "Q1?", Options: []QuestionOption{{Label: "A1"}}}}
	q2 := []Question{{Question: "Q2?", Options: []QuestionOption{{Label: "A2"}}}}

	res1Ch := make(chan map[string]string, 1)
	res2Ch := make(chan map[string]string, 1)

	go func() {
		ans, err := ctrl.AskQuestions(context.Background(), q1)
		if err == nil {
			res1Ch <- ans
		}
	}()
	waitForPendingQuestions(t, ctrl, 1)
	reqID1 := ctrl.CurrentAskRequestID()

	// 第二个请求并发到达，应排队等待而不是覆盖 Q1。
	go func() {
		ans, err := ctrl.AskQuestions(context.Background(), q2)
		if err == nil {
			res2Ch <- ans
		}
	}()
	time.Sleep(30 * time.Millisecond)

	pending := ctrl.GetPendingQuestions()
	if len(pending) != 1 || pending[0].Question != "Q1?" || ctrl.CurrentAskRequestID() != reqID1 {
		t.Fatalf("concurrent request overwrote active question: pending=%+v reqID=%q", pending, ctrl.CurrentAskRequestID())
	}

	if !ctrl.SubmitAnswersByID(reqID1, map[string]string{"Q1?": "A1"}) {
		t.Fatal("submit Q1 failed")
	}
	select {
	case ans := <-res1Ch:
		if ans["Q1?"] != "A1" {
			t.Fatalf("Q1 answer = %+v", ans)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Q1 did not resolve")
	}

	// Q1 结束后，Q2 应自动挂起并持有新 RequestID。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		p := ctrl.GetPendingQuestions()
		if len(p) == 1 && p[0].Question == "Q2?" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	p2 := ctrl.GetPendingQuestions()
	if len(p2) != 1 || p2[0].Question != "Q2?" {
		t.Fatalf("Q2 did not become active after Q1 finished: %+v", p2)
	}
	reqID2 := ctrl.CurrentAskRequestID()
	if reqID2 == "" || reqID2 == reqID1 {
		t.Fatalf("Q2 requestID invalid: %q (reqID1=%q)", reqID2, reqID1)
	}
	if !ctrl.SubmitAnswersByID(reqID2, map[string]string{"Q2?": "A2"}) {
		t.Fatal("submit Q2 failed")
	}
	select {
	case ans := <-res2Ch:
		if ans["Q2?"] != "A2" {
			t.Fatalf("Q2 answer = %+v", ans)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Q2 did not resolve")
	}
}

// waitForPendingQuestions 轮询等待待答问题挂起，避免用固定 sleep 造成偶发失败。
func waitForPendingQuestions(t *testing.T, ctrl *Controller, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(ctrl.GetPendingQuestions()) == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("pending questions = %d, want %d", len(ctrl.GetPendingQuestions()), want)
}

func TestPlan_ToolsExecution(t *testing.T) {
	ctrl := NewController()
	enterTool := NewEnterPlanModeTool(ctrl)
	exitTool := NewExitPlanModeTool(ctrl)
	askTool := NewAskUserQuestionTool(ctrl)

	// 1. Enter
	outEnter, err := enterTool.Execute(context.Background(), nil)
	if err != nil {
		t.Fatalf("enter tool failed: %v", err)
	}
	if !strings.Contains(outEnter, "Entered plan mode") {
		t.Errorf("unexpected enter output: %s", outEnter)
	}

	// 2. Ask question while in plan mode
	askInput, _ := json.Marshal(AskQuestionsInput{
		Questions: []Question{
			{
				Header:   "Cache",
				Question: "Use Redis or Memory?",
				Options: []QuestionOption{
					{Label: "Memory (Recommended)"},
					{Label: "Redis"},
				},
			},
		},
	})
	// 提问工具现在会真正阻塞到用户作答；这里模拟用户在卡片上点选「Memory (Recommended)」。
	go func() {
		waitForPendingQuestions(t, ctrl, 1)
		ctrl.SubmitAnswers(map[string]string{"Use Redis or Memory?": "Memory (Recommended)"})
	}()
	askCtx, cancelAsk := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelAsk()
	outAsk, err := askTool.Execute(askCtx, askInput)
	if err != nil {
		t.Fatalf("ask tool failed: %v", err)
	}
	if !strings.Contains(outAsk, "Memory (Recommended)") {
		t.Errorf("expected submitted answer in output: %s", outAsk)
	}

	// 3. Exit：真实 UI 会阻塞等待审批；这里用 resolver 模拟用户点「Approve」。
	ctrl.SetApprovalResolver(func(plan string, allowed []AllowedPrompt) Approval {
		return Approval{Approved: true, Grants: allowed}
	})
	exitInput, _ := json.Marshal(ExitPlanInput{
		Plan: "# Execution Plan",
	})
	outExit, err := exitTool.Execute(context.Background(), exitInput)
	if err != nil {
		t.Fatalf("exit tool failed: %v", err)
	}
	if !strings.Contains(outExit, "<plan>\n# Execution Plan\n</plan>") {
		t.Errorf("expected plan output tag: %s", outExit)
	}
}
