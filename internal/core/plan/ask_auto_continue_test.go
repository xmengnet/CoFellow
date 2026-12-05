package plan

import (
	"context"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/tools"
)

func testQuestions() []Question {
	return []Question{{
		Header:   "范围",
		Question: "先做哪一部分？",
		Options: []QuestionOption{
			{Label: "后端", Description: "先实现内核"},
			{Label: "前端", Description: "先实现界面"},
		},
	}}
}

// 计时器到点后应以空答案收口，并标记 AutoResolved。
func TestAskAutoContinueResolvesWithEmptyAnswers(t *testing.T) {
	ctrl := NewController()
	ctrl.SetAskAutoContinue(true)
	ctrl.askAutoDelay = 15 * time.Millisecond

	start := time.Now()
	outcome, err := ctrl.AskQuestionsOutcome(context.Background(), testQuestions())
	if err != nil {
		t.Fatalf("AskQuestionsOutcome: %v", err)
	}
	if !outcome.AutoResolved {
		t.Fatal("expected AutoResolved=true")
	}
	if len(outcome.Answers) != 0 {
		t.Fatalf("answers = %v, want empty", outcome.Answers)
	}
	if elapsed := time.Since(start); elapsed < 10*time.Millisecond {
		t.Fatalf("resolved too early: %v", elapsed)
	}
}

// 关闭开关后提问应一直阻塞，直到 ctx 取消，不会被计时器收口。
func TestAskAutoContinueDisabledWaitsForContext(t *testing.T) {
	ctrl := NewController()
	ctrl.SetAskAutoContinue(false)
	ctrl.askAutoDelay = 10 * time.Millisecond

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	_, err := ctrl.AskQuestionsOutcome(ctx, testQuestions())
	if err == nil {
		t.Fatal("expected context deadline, got nil error")
	}
}

// 用户作答后必须取消计时器，不能过一会儿又自动收口一次。
func TestAskAutoContinueStopsOnUserAnswer(t *testing.T) {
	ctrl := NewController()
	ctrl.SetAskAutoContinue(true)
	ctrl.askAutoDelay = 60 * time.Millisecond

	type result struct {
		outcome AskOutcome
		err     error
	}
	done := make(chan result, 1)
	go func() {
		outcome, err := ctrl.AskQuestionsOutcome(context.Background(), testQuestions())
		done <- result{outcome: outcome, err: err}
	}()

	deadline := time.Now().Add(500 * time.Millisecond)
	for len(ctrl.GetPendingQuestions()) == 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if !ctrl.SubmitAnswersByID(ctrl.CurrentAskRequestID(), map[string]string{"先做哪一部分？": "后端"}) {
		t.Fatal("SubmitAnswersByID rejected a live request")
	}
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("AskQuestionsOutcome: %v", got.err)
		}
		if got.outcome.AutoResolved {
			t.Fatal("user answer must not be marked AutoResolved")
		}
		if got.outcome.Answers["先做哪一部分？"] != "后端" {
			t.Fatalf("answers = %v", got.outcome.Answers)
		}
	case <-time.After(time.Second):
		t.Fatal("AskQuestionsOutcome did not return after user answer")
	}

	// 再等过原截止时间：若计时器没被取消，会在这里重复收口（数据竞争/多余通知）。
	time.Sleep(80 * time.Millisecond)
	if qs := ctrl.GetPendingQuestions(); len(qs) != 0 {
		t.Fatalf("pending questions should be empty, got %v", qs)
	}
}

// 关闭开关时：当前提问转为永久等待，重新开启也不能复活计时。
func TestAskAutoContinueDisableSnoozesPendingQuestion(t *testing.T) {
	ctrl := NewController()
	ctrl.SetAskAutoContinue(true)
	ctrl.askAutoDelay = 40 * time.Millisecond

	done := make(chan AskOutcome, 1)
	go func() {
		outcome, _ := ctrl.AskQuestionsOutcome(context.Background(), testQuestions())
		done <- outcome
	}()

	deadline := time.Now().Add(500 * time.Millisecond)
	for len(ctrl.GetPendingQuestions()) == 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	ctrl.SetAskAutoContinue(false)
	if _, ok := ctrl.PendingAskAutoResolveAt(); ok {
		t.Fatal("deadline should be cleared after disabling")
	}

	// 重新开启：旧提问仍然没有计时资格。
	ctrl.SetAskAutoContinue(true)
	select {
	case outcome := <-done:
		t.Fatalf("snoozed question resolved unexpectedly: %+v", outcome)
	case <-time.After(100 * time.Millisecond):
	}

	if !ctrl.SubmitAnswersByID(ctrl.CurrentAskRequestID(), map[string]string{"先做哪一部分？": "前端"}) {
		t.Fatal("SubmitAnswersByID rejected the snoozed question")
	}
	select {
	case outcome := <-done:
		if outcome.AutoResolved {
			t.Fatal("snoozed question must not be AutoResolved")
		}
		if outcome.Answers["先做哪一部分？"] != "前端" {
			t.Fatalf("answers = %v", outcome.Answers)
		}
	case <-time.After(time.Second):
		t.Fatal("question did not unblock after answer")
	}
}

// LeavePlanMode 投递空答案解除阻塞，但不能被当成「超时自动继续」。
func TestLeavePlanModeDoesNotMarkAutoResolved(t *testing.T) {
	ctrl := NewController()
	ctrl.SetAskAutoContinue(true)
	ctrl.askAutoDelay = time.Minute

	done := make(chan AskOutcome, 1)
	go func() {
		outcome, _ := ctrl.AskQuestionsOutcome(context.Background(), testQuestions())
		done <- outcome
	}()
	deadline := time.Now().Add(500 * time.Millisecond)
	for len(ctrl.GetPendingQuestions()) == 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	ctrl.LeavePlanMode()

	select {
	case outcome := <-done:
		if outcome.AutoResolved {
			t.Fatal("LeavePlanMode must not be marked AutoResolved")
		}
	case <-time.After(time.Second):
		t.Fatal("LeavePlanMode did not unblock AskQuestions")
	}
	if _, ok := ctrl.PendingAskAutoResolveAt(); ok {
		t.Fatal("deadline should be cleared")
	}
}

// AskUserQuestion 工具在自动收口时给模型明确文案，而不是「User responses collected」。
func TestAskUserQuestionToolReportsAutoResolution(t *testing.T) {
	reg := NewRegistry(nil)
	ctrl := reg.For("sess-auto")
	ctrl.SetAskAutoContinue(true)
	ctrl.askAutoDelay = 10 * time.Millisecond

	tool := NewAskUserQuestionToolWithRegistry(reg)
	ctx := tools.ContextWithSession(context.Background(), "sess-auto")
	out, err := tool.Execute(ctx, []byte(`{"questions":[{"header":"范围","question":"先做哪一部分？","options":[{"label":"后端","description":"先实现内核"}]}]}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "No answer was provided within the 5-minute window") {
		t.Fatalf("tool result = %q, want auto-resolution notice", out)
	}
	if strings.Contains(out, "User responses collected") {
		t.Fatalf("tool result must not pretend the user answered: %q", out)
	}
}

// 用户点「忽略」时按空答案收口，但必须标记 Declined 而不是 AutoResolved：
// 两者在模型侧是相反的事实（「没来得及」vs「不想答」）。
func TestAskQuestionsDeclineMarksOutcome(t *testing.T) {
	ctrl := NewController()
	type result struct {
		outcome AskOutcome
		err     error
	}
	done := make(chan result, 1)
	go func() {
		out, err := ctrl.AskQuestionsOutcome(context.Background(), testQuestions())
		done <- result{out, err}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && ctrl.CurrentAskRequestID() == "" {
		time.Sleep(5 * time.Millisecond)
	}
	reqID := ctrl.CurrentAskRequestID()
	if reqID == "" {
		t.Fatal("question was never registered")
	}
	if !ctrl.DeclineAnswersByID(reqID) {
		t.Fatal("DeclineAnswersByID rejected a live request")
	}

	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("AskQuestionsOutcome: %v", r.err)
		}
		if !r.outcome.Declined {
			t.Fatal("expected Declined=true")
		}
		if r.outcome.AutoResolved {
			t.Fatal("decline must not be reported as the timeout auto-resolution")
		}
		if len(r.outcome.Answers) != 0 {
			t.Fatalf("declined answers = %v, want empty", r.outcome.Answers)
		}
	case <-time.After(time.Second):
		t.Fatal("DeclineAnswersByID did not unblock AskQuestions")
	}

	// 过期 ID 必须拒绝：不能把「忽略」投给后面新的一批提问。
	if ctrl.DeclineAnswersByID(reqID) {
		t.Fatal("DeclineAnswersByID accepted a stale request ID")
	}
}

// 下一批提问不得继承上一批的 Declined 标记。
func TestAskQuestionsDeclineDoesNotLeakIntoNextBatch(t *testing.T) {
	ctrl := NewController()
	outcomeCh := make(chan AskOutcome, 2)
	for i := 0; i < 2; i++ {
		go func() {
			out, _ := ctrl.AskQuestionsOutcome(context.Background(), testQuestions())
			outcomeCh <- out
		}()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && len(ctrl.GetPendingQuestions()) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		reqID := ctrl.CurrentAskRequestID()
		if i == 0 {
			if !ctrl.DeclineAnswersByID(reqID) {
				t.Fatal("decline of the first batch was rejected")
			}
			first := <-outcomeCh
			if !first.Declined {
				t.Fatal("first batch should be declined")
			}
			continue
		}
		if !ctrl.SubmitAnswersByID(reqID, map[string]string{"先做哪一部分？": "后端"}) {
			t.Fatal("answering the second batch was rejected")
		}
		second := <-outcomeCh
		if second.Declined {
			t.Fatal("second batch inherited Declined from the previous one")
		}
		if second.Answers["先做哪一部分？"] != "后端" {
			t.Fatalf("second batch answers = %v", second.Answers)
		}
	}
}

// AskUserQuestion 工具在用户忽略时给模型明确文案，而不是「User responses collected」。
func TestAskUserQuestionToolReportsDecline(t *testing.T) {
	reg := NewRegistry(nil)
	ctrl := reg.For("sess-decline")
	tool := NewAskUserQuestionToolWithRegistry(reg)
	ctx := tools.ContextWithSession(context.Background(), "sess-decline")

	done := make(chan string, 1)
	go func() {
		out, err := tool.Execute(ctx, []byte(`{"questions":[{"header":"范围","question":"先做哪一部分？","options":[{"label":"后端","description":"先实现内核"}]}]}`))
		if err != nil {
			done <- "error: " + err.Error()
			return
		}
		done <- out
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(ctrl.GetPendingQuestions()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if !ctrl.DeclineAnswersByID(ctrl.CurrentAskRequestID()) {
		t.Fatal("decline was rejected")
	}

	select {
	case out := <-done:
		if !strings.Contains(out, "dismissed the question without answering") {
			t.Fatalf("tool result = %q, want decline notice", out)
		}
		if strings.Contains(out, "User responses collected") {
			t.Fatalf("tool result must not pretend the user answered: %q", out)
		}
	case <-time.After(time.Second):
		t.Fatal("tool did not return after decline")
	}
}
