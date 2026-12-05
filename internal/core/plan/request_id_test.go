package plan

// request_id_test.go：交互请求的 RequestID 路由与事件发射
// （kernel-ui-decoupling-spec.md §10.2 验收：question.asked / plan.approval.asked）。

import (
	"context"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// captureSink 收集事件供断言。
type captureSink struct {
	mu  sync.Mutex
	evs []types.TurnEvent
}

func (c *captureSink) Emit(ev types.TurnEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.evs = append(c.evs, ev)
}

func (c *captureSink) events() []types.TurnEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]types.TurnEvent(nil), c.evs...)
}

func sinkCtx(s *captureSink) context.Context {
	return types.WithTurnSink(context.Background(), &types.SeqSink{OnEvent: s.Emit})
}

// 提问产生 question.asked 事件；SubmitAnswersByID 按 ID 答复，旧 ID 拒绝。
func TestAskQuestionsEmitsEventAndRoutesByID(t *testing.T) {
	c := NewController()
	s := &captureSink{}
	questions := []Question{{
		Header:   "测试",
		Question: "选哪个？",
		Options:  []QuestionOption{{Label: "A"}, {Label: "B"}},
	}}

	resCh := make(chan map[string]string, 1)
	go func() {
		res, _ := c.AskQuestions(sinkCtx(s), questions)
		resCh <- res
	}()

	// 等待提问登记。
	var reqID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if p := c.GetPendingQuestions(); len(p) == 1 {
			reqID = c.CurrentAskRequestID()
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if reqID == "" {
		t.Fatal("question was never registered")
	}

	evs := s.events()
	if len(evs) != 1 || evs[0].Kind != types.EventQuestionAsked {
		t.Fatalf("expected 1 question.asked event, got %+v", evs)
	}
	var p types.QuestionAskedPayload
	if err := evs[0].DecodePayload(&p); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if p.RequestID != reqID || len(p.Questions) != 1 || p.Questions[0].Question != "选哪个？" {
		t.Fatalf("payload mismatch: %+v", p)
	}

	// 旧/伪造 ID 拒绝。
	if c.SubmitAnswersByID("req_nonexistent", map[string]string{"选哪个？": "A"}) {
		t.Fatal("unknown request id must be rejected")
	}
	// 按 ID 答复。
	if !c.SubmitAnswersByID(reqID, map[string]string{"选哪个？": "A"}) {
		t.Fatal("the real request should be answerable")
	}
	// 答复后没有等待中的提问，同 ID 再答必须拒绝（过期动作）。
	if c.SubmitAnswersByID(reqID, map[string]string{"选哪个？": "B"}) {
		t.Fatal("stale respond must be rejected")
	}

	select {
	case res := <-resCh:
		if res["选哪个？"] != "A" {
			t.Fatalf("answer mismatch: %+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AskQuestions never resolved")
	}
}

// 方案审批产生 plan.approval.asked 事件；ApprovePlanByID/RejectPlanByID 按 ID 路由。
func TestPlanApprovalRoutesByRequestID(t *testing.T) {
	c := NewController()
	s := &captureSink{}
	if err := c.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode: %v", err)
	}
	if err := c.ExitPlanMode("# 方案", []AllowedPrompt{{Tool: "bash", Prompt: "go test"}}); err != nil {
		t.Fatalf("ExitPlanMode: %v", err)
	}
	reqID := c.CurrentApprovalRequestID()
	if reqID == "" {
		t.Fatal("ExitPlanMode must mint an approval request id")
	}

	resCh := make(chan Approval, 1)
	go func() {
		a, _ := c.AwaitApproval(sinkCtx(s))
		resCh <- a
	}()

	// 等事件发出。
	deadline := time.Now().Add(2 * time.Second)
	var evs []types.TurnEvent
	for time.Now().Before(deadline) {
		evs = s.events()
		if len(evs) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(evs) != 1 || evs[0].Kind != types.EventPlanApprovalAsked {
		t.Fatalf("expected 1 plan.approval.asked event, got %+v", evs)
	}
	var p types.PlanApprovalAskedPayload
	if err := evs[0].DecodePayload(&p); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if p.RequestID != reqID || p.Plan != "# 方案" || len(p.AllowedPrompts) != 1 {
		t.Fatalf("payload mismatch: %+v", p)
	}

	// 伪造 ID 拒绝；真 ID 批准；重复批准拒绝。
	if c.ApprovePlanByID("req_nonexistent") {
		t.Fatal("unknown request id must be rejected")
	}
	if !c.ApprovePlanByID(reqID) {
		t.Fatal("the real request should be approvable")
	}
	if c.ApprovePlanByID(reqID) {
		t.Fatal("double approval must be rejected")
	}
	select {
	case a := <-resCh:
		if !a.Approved {
			t.Fatalf("approval mismatch: %+v", a)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AwaitApproval never resolved")
	}
}

// RejectPlanByID 驳回后工具侧拿到 Approved=false。
func TestRejectPlanByID(t *testing.T) {
	c := NewController()
	if err := c.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode: %v", err)
	}
	if err := c.ExitPlanMode("# 方案", nil); err != nil {
		t.Fatalf("ExitPlanMode: %v", err)
	}
	reqID := c.CurrentApprovalRequestID()

	resCh := make(chan Approval, 1)
	go func() {
		a, _ := c.AwaitApproval(context.Background())
		resCh <- a
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c.GetStatus() == StatusPendingReview {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if !c.RejectPlanByID(reqID, "方向不对") {
		t.Fatal("reject should succeed")
	}
	if c.RejectPlanByID(reqID, "再来一次") {
		t.Fatal("double reject must be rejected")
	}
	select {
	case a := <-resCh:
		if a.Approved || a.Reason != "方向不对" {
			t.Fatalf("approval mismatch: %+v", a)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AwaitApproval never resolved")
	}
}
