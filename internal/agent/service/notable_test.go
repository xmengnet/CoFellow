package service

import (
	"encoding/json"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// emitNotable 直接往 hub 发一条事件（模拟执行协程）。
func emitNotable(h *eventHub, kind types.EventKind, sessionID string, payload any) {
	ev := types.TurnEvent{Kind: kind, SessionID: sessionID}
	if payload != nil {
		raw, _ := json.Marshal(payload)
		ev.Payload = raw
	}
	h.emit(ev)
}

// TestSubscribeNotable_ReceivesCrossSessionTerminal 跨会话订阅必须收到**其它**
// 会话的终态事件：前端只订阅当前会话，全局通知/未读靠这条流。
func TestSubscribeNotable_ReceivesCrossSessionTerminal(t *testing.T) {
	h := newEventHub()
	sub := h.subscribeNotable()
	defer h.unsubscribeNotable(sub)

	emitNotable(h, types.EventTurnFinished, "sess_a", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})

	select {
	case ev := <-sub.ch:
		if ev.SessionID != "sess_a" || ev.Kind != types.EventTurnFinished {
			t.Fatalf("unexpected event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("notable stream did not receive the terminal event")
	}
}

// TestSubscribeNotable_SkipsHighFrequencyEvents 正文增量与工具事件不进关注流：
// 它们高频且没有跨会话意义，全局广播既浪费带宽也会挤掉真正的关注事件。
func TestSubscribeNotable_SkipsHighFrequencyEvents(t *testing.T) {
	h := newEventHub()
	sub := h.subscribeNotable()
	defer h.unsubscribeNotable(sub)

	for _, kind := range []types.EventKind{
		types.EventText, types.EventReasoning, types.EventToolStart,
		types.EventToolEnd, types.EventTurnStarted, types.EventSubagent,
	} {
		emitNotable(h, kind, "sess_a", types.DeltaPayload{Text: "x"})
	}

	select {
	case ev := <-sub.ch:
		t.Fatalf("high-frequency event leaked into the notable stream: %+v", ev)
	case <-time.After(50 * time.Millisecond):
		// 预期：一条都没有
	}
}

// TestSubscribeNotable_ReceivesAllAskKinds 三类交互请求都要进关注流：
// 它们会让轮次停住等待，跨会话也必须可见。
func TestSubscribeNotable_ReceivesAllAskKinds(t *testing.T) {
	h := newEventHub()
	sub := h.subscribeNotable()
	defer h.unsubscribeNotable(sub)

	emitNotable(h, types.EventPermissionAsked, "sess_a", types.PermissionAskedPayload{
		RequestID: "req_1", SessionID: "sess_a", ToolName: "bash",
	})
	emitNotable(h, types.EventQuestionAsked, "sess_b", types.QuestionAskedPayload{
		RequestID: "req_2", SessionID: "sess_b",
	})
	emitNotable(h, types.EventPlanApprovalAsked, "sess_c", types.PlanApprovalAskedPayload{
		RequestID: "req_3", SessionID: "sess_c",
	})

	var got []string
	deadline := time.After(2 * time.Second)
	for len(got) < 3 {
		select {
		case ev := <-sub.ch:
			got = append(got, string(ev.Kind)+"@"+ev.SessionID)
		case <-deadline:
			t.Fatalf("only received %v", got)
		}
	}
	want := map[string]bool{
		"permission.asked@sess_a":    true,
		"question.asked@sess_b":      true,
		"plan.approval.asked@sess_c": true,
	}
	for _, g := range got {
		if !want[g] {
			t.Fatalf("unexpected event %q (got %v)", g, got)
		}
	}
}

// TestSubscribeNotable_ReceivesSettledEvents 交互结算事件进关注流：
// 手机端只订阅跨会话关注流，PC 上答复审批后需要 settled 来精确撤销等待通知。
// 它不触发新通知（前端决策对 settled 静默），只用于撤销。
func TestSubscribeNotable_ReceivesSettledEvents(t *testing.T) {
	h := newEventHub()
	sub := h.subscribeNotable()
	defer h.unsubscribeNotable(sub)

	for _, kind := range []types.EventKind{
		types.EventPermissionSettled, types.EventQuestionSettled,
		types.EventPlanApprovalSettled,
	} {
		emitNotable(h, kind, "sess_a", types.InteractionSettledPayload{
			RequestID: "req_1", SessionID: "sess_a", Outcome: types.SettleOutcomeAnswered,
		})
	}

	var got []types.EventKind
	deadline := time.After(2 * time.Second)
	for len(got) < 3 {
		select {
		case ev := <-sub.ch:
			got = append(got, ev.Kind)
		case <-deadline:
			t.Fatalf("only received %v", got)
		}
	}
	want := map[types.EventKind]bool{
		types.EventPermissionSettled:   true,
		types.EventQuestionSettled:     true,
		types.EventPlanApprovalSettled: true,
	}
	for _, k := range got {
		if !want[k] {
			t.Fatalf("unexpected event %q (got %v)", k, got)
		}
	}
}

// TestSubscribeNotable_CloseStopsDelivery Close 之后不再投递，且不 panic。
func TestSubscribeNotable_CloseStopsDelivery(t *testing.T) {
	h := newEventHub()
	sub := h.subscribeNotable()
	h.unsubscribeNotable(sub)

	// 关掉之后 emit 不能 panic（watchers 里已删除）。
	emitNotable(h, types.EventTurnFinished, "sess_a", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	// 通道已关闭，读出来是零值且 ok=false。
	if _, ok := <-sub.ch; ok {
		t.Fatal("closed subscription should not deliver anything")
	}
	// 重复关闭幂等。
	h.unsubscribeNotable(sub)
}

// TestSubscribeNotable_MultipleWatchers 多条关注流各自独立收到同一事件。
func TestSubscribeNotable_MultipleWatchers(t *testing.T) {
	h := newEventHub()
	a := h.subscribeNotable()
	b := h.subscribeNotable()
	defer h.unsubscribeNotable(a)
	defer h.unsubscribeNotable(b)

	emitNotable(h, types.EventTurnFinished, "sess_a", types.TurnFinishedPayload{
		Status: string(types.TurnUsageCompleted),
	})
	for name, sub := range map[string]*subscription{"a": a, "b": b} {
		select {
		case ev := <-sub.ch:
			if ev.SessionID != "sess_a" {
				t.Fatalf("%s got %+v", name, ev)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s did not receive the event", name)
		}
	}
}
