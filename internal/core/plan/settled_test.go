package plan

// settled_test.go：三类交互请求的收口事件（修复跨端「已答复的卡片不消失」）。

import (
	"context"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

func settledOf(s *captureSink, kind types.EventKind) []types.TurnEvent {
	var out []types.TurnEvent
	for _, ev := range s.events() {
		if ev.Kind == kind {
			out = append(out, ev)
		}
	}
	return out
}

func decodeSettled(t *testing.T, ev types.TurnEvent) types.InteractionSettledPayload {
	t.Helper()
	var p types.InteractionSettledPayload
	if err := ev.DecodePayload(&p); err != nil {
		t.Fatalf("decode settled payload: %v", err)
	}
	return p
}

func testQuestion() []Question {
	return []Question{{
		Header:   "范围",
		Question: "先做哪一部分？",
		Options:  []QuestionOption{{Label: "后端"}, {Label: "前端"}},
	}}
}

// 作答后发出 question.settled（answered），seq 晚于 asked。
func TestAskQuestions_SettledOnAnswer(t *testing.T) {
	c := NewController()
	c.SetSessionIDProvider(func() string { return "sess_q" })
	s := &captureSink{}
	resCh := make(chan map[string]string, 1)
	go func() {
		res, _ := c.AskQuestions(sinkCtx(s), testQuestion())
		resCh <- res
	}()

	var reqID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(c.GetPendingQuestions()) == 1 {
			reqID = c.CurrentAskRequestID()
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if reqID == "" {
		t.Fatal("question was never registered")
	}
	if !c.SubmitAnswersByID(reqID, map[string]string{"先做哪一部分？": "后端"}) {
		t.Fatal("SubmitAnswersByID rejected a live request")
	}
	select {
	case <-resCh:
	case <-time.After(2 * time.Second):
		t.Fatal("AskQuestions never resolved")
	}

	settled := settledOf(s, types.EventQuestionSettled)
	if len(settled) != 1 {
		t.Fatalf("expected 1 question.settled, got %d (%+v)", len(settled), s.events())
	}
	p := decodeSettled(t, settled[0])
	if p.RequestID != reqID || p.SessionID != "sess_q" || p.Outcome != types.SettleOutcomeAnswered {
		t.Fatalf("settled payload mismatch: %+v", p)
	}
	evs := s.events()
	if len(evs) != 2 || evs[0].Kind != types.EventQuestionAsked || evs[0].Seq >= evs[1].Seq {
		t.Fatalf("expected asked then settled with increasing seq, got %+v", evs)
	}
}

// 用户点「忽略」→ declined；超时自动继续 → auto。
func TestAskQuestions_SettledOutcomeDeclineAndAuto(t *testing.T) {
	t.Run("decline", func(t *testing.T) {
		c := NewController()
		s := &captureSink{}
		resCh := make(chan AskOutcome, 1)
		go func() {
			out, _ := c.AskQuestionsOutcome(sinkCtx(s), testQuestion())
			resCh <- out
		}()
		var reqID string
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if len(c.GetPendingQuestions()) == 1 {
				reqID = c.CurrentAskRequestID()
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if !c.DeclineAnswersByID(reqID) {
			t.Fatal("DeclineAnswersByID rejected a live request")
		}
		out := <-resCh
		if !out.Declined {
			t.Fatalf("outcome = %+v, want Declined", out)
		}
		settled := settledOf(s, types.EventQuestionSettled)
		if len(settled) != 1 {
			t.Fatalf("expected 1 question.settled, got %d", len(settled))
		}
		if p := decodeSettled(t, settled[0]); p.Outcome != types.SettleOutcomeDeclined {
			t.Fatalf("outcome = %q, want declined", p.Outcome)
		}
	})

	t.Run("auto", func(t *testing.T) {
		c := NewController()
		c.SetAskAutoContinue(true)
		c.askAutoDelay = 15 * time.Millisecond
		s := &captureSink{}
		out, err := c.AskQuestionsOutcome(sinkCtx(s), testQuestion())
		if err != nil {
			t.Fatalf("AskQuestionsOutcome: %v", err)
		}
		if !out.AutoResolved {
			t.Fatalf("outcome = %+v, want AutoResolved", out)
		}
		settled := settledOf(s, types.EventQuestionSettled)
		if len(settled) != 1 {
			t.Fatalf("expected 1 question.settled, got %d", len(settled))
		}
		if p := decodeSettled(t, settled[0]); p.Outcome != types.SettleOutcomeAuto {
			t.Fatalf("outcome = %q, want auto", p.Outcome)
		}
	})
}

// ctx 取消（停止轮次）与离开计划模式都必须发出 cancelled。
func TestAskQuestions_SettledOutcomeCancel(t *testing.T) {
	t.Run("ctx", func(t *testing.T) {
		c := NewController()
		s := &captureSink{}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			_, _ = c.AskQuestionsOutcome(types.WithTurnSink(ctx, &types.SeqSink{OnEvent: s.Emit}), testQuestion())
			close(done)
		}()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if len(c.GetPendingQuestions()) == 1 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
		<-done
		settled := settledOf(s, types.EventQuestionSettled)
		if len(settled) != 1 {
			t.Fatalf("expected 1 question.settled, got %d (%+v)", len(settled), s.events())
		}
		if p := decodeSettled(t, settled[0]); p.Outcome != types.SettleOutcomeCancelled {
			t.Fatalf("outcome = %q, want cancelled", p.Outcome)
		}
	})

	t.Run("leave_plan_mode", func(t *testing.T) {
		c := NewController()
		s := &captureSink{}
		done := make(chan struct{})
		go func() {
			_, _ = c.AskQuestions(sinkCtx(s), testQuestion())
			close(done)
		}()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if len(c.GetPendingQuestions()) == 1 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		c.LeavePlanMode()
		<-done
		settled := settledOf(s, types.EventQuestionSettled)
		if len(settled) != 1 {
			t.Fatalf("expected 1 question.settled, got %d", len(settled))
		}
		if p := decodeSettled(t, settled[0]); p.Outcome != types.SettleOutcomeCancelled {
			t.Fatalf("outcome = %q, want cancelled", p.Outcome)
		}
	})
}

// 方案审批：批准 answered / 驳回 declined / ctx 取消 cancelled。
func TestAwaitApproval_SettledOutcomes(t *testing.T) {
	cases := []struct {
		name    string
		respond func(t *testing.T, c *Controller, reqID string)
		cancel  bool
		want    string
	}{
		{
			name: "approve",
			respond: func(t *testing.T, c *Controller, reqID string) {
				if !c.ApprovePlanByID(reqID) {
					t.Fatal("ApprovePlanByID rejected a live request")
				}
			},
			want: types.SettleOutcomeAnswered,
		},
		{
			name: "reject",
			respond: func(t *testing.T, c *Controller, reqID string) {
				if !c.RejectPlanByID(reqID, "方向不对") {
					t.Fatal("RejectPlanByID rejected a live request")
				}
			},
			want: types.SettleOutcomeDeclined,
		},
		{name: "cancel", cancel: true, want: types.SettleOutcomeCancelled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := NewController()
			c.SetSessionIDProvider(func() string { return "sess_p" })
			s := &captureSink{}
			if err := c.EnterPlanMode(); err != nil {
				t.Fatalf("EnterPlanMode: %v", err)
			}
			if err := c.ExitPlanMode("# 方案", nil); err != nil {
				t.Fatalf("ExitPlanMode: %v", err)
			}
			reqID := c.CurrentApprovalRequestID()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() {
				_, _ = c.AwaitApproval(types.WithTurnSink(ctx, &types.SeqSink{OnEvent: s.Emit}))
				close(done)
			}()

			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if len(s.events()) >= 1 {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if tc.cancel {
				cancel()
			} else {
				tc.respond(t, c, reqID)
			}
			<-done

			settled := settledOf(s, types.EventPlanApprovalSettled)
			if len(settled) != 1 {
				t.Fatalf("expected 1 plan.approval.settled, got %d (%+v)", len(settled), s.events())
			}
			p := decodeSettled(t, settled[0])
			if p.RequestID != reqID || p.SessionID != "sess_p" || p.Outcome != tc.want {
				t.Fatalf("settled payload = %+v, want outcome %q", p, tc.want)
			}
			evs := s.events()
			if len(evs) != 2 || evs[0].Kind != types.EventPlanApprovalAsked || evs[0].Seq >= evs[1].Seq {
				t.Fatalf("expected asked then settled with increasing seq, got %+v", evs)
			}
		})
	}
}

// sink 为 nil（无宿主）时不发事件也不 panic。
func TestSettledEvents_NoSinkIsSilent(t *testing.T) {
	c := NewController()
	c.SetAskAutoContinue(true)
	c.askAutoDelay = 10 * time.Millisecond
	if _, err := c.AskQuestionsOutcome(context.Background(), testQuestion()); err != nil {
		t.Fatalf("AskQuestionsOutcome without sink: %v", err)
	}
}
