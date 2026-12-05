package permission

// broker_test.go：RequestBroker 的行为契约（kernel-ui-decoupling-spec.md §10.2 验收）。
//
// 这些用例原本长在 UI 的 permission_route_test.go 里（按 requestID 路由 / 过期拒绝 /
// 取消只回收自己），请求表下沉到内核后语义归这里守；UI 侧保留端到端驱动。

import (
	"context"
	"encoding/json"
	"errors"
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

// askReq 构造一条最小审批请求。
func askReq(sessionID, tool string) Request {
	return Request{
		ToolName:  tool,
		Input:     json.RawMessage(`{"command": "echo hi"}`),
		SessionID: sessionID,
	}
}

func brokerWithSink() (*RequestBroker, *captureSink) {
	b := NewRequestBroker()
	b.SetRiskClassifier(func(string, json.RawMessage) Risk { return RiskNormal })
	s := &captureSink{}
	return b, s
}

// 同步 ctx：带 sink 的背景 ctx。
func sinkCtx(s *captureSink) context.Context {
	return types.WithTurnSink(context.Background(), &types.SeqSink{OnEvent: s.Emit})
}

// Ask 发出后产生 permission.asked 事件，Respond 按 ID 解回决策。
func TestAskEmitsEventAndRespondResolves(t *testing.T) {
	b, s := brokerWithSink()
	done := make(chan Decision, 1)
	errCh := make(chan error, 1)

	go func() {
		d, err := b.AskPermission(sinkCtx(s), askReq("sess_a", "bash"))
		done <- d
		errCh <- err
	}()

	// 等登记与 asked 事件：登记发生在发事件之前，只等 Pending 会读到 0 条事件。
	deadline := time.Now().Add(2 * time.Second)
	var snap AskedSnapshot
	for time.Now().Before(deadline) {
		if p := b.Pending(); len(p) == 1 && len(s.events()) == 1 {
			snap = p[0]
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if snap.RequestID == "" {
		t.Fatal("request or its asked event never became visible")
	}
	if snap.SessionID != "sess_a" || snap.ToolName != "bash" || snap.Risk != RiskNormal {
		t.Fatalf("snapshot mismatch: %+v", snap)
	}

	// AskPermission 先登记再发事件：观察到 Pending 时 asked 事件可能还没
	// 落到 sink（两者在同一 goroutine 内相邻，但观察者是另一个 goroutine）。
	// 这里等事件出现再断言，避免把正常的登记→发送窗口当成失败。
	deadline = time.Now().Add(2 * time.Second)
	var evs []types.TurnEvent
	for time.Now().Before(deadline) {
		if evs = s.events(); len(evs) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(evs) != 1 {
		t.Fatalf("expected 1 event, got %d", len(evs))
	}
	ev := evs[0]
	if ev.Kind != types.EventPermissionAsked {
		t.Fatalf("event kind = %q, want %q", ev.Kind, types.EventPermissionAsked)
	}
	var p types.PermissionAskedPayload
	if err := ev.DecodePayload(&p); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if p.RequestID != snap.RequestID || p.SessionID != "sess_a" || p.ToolName != "bash" || p.Risk != "normal" {
		t.Fatalf("payload mismatch: %+v", p)
	}

	if !b.RespondPermission(snap.RequestID, Decision{Kind: Allow, Scope: ScopeOnce}) {
		t.Fatal("respond should succeed")
	}
	select {
	case d := <-done:
		if d.Kind != Allow || d.Scope != ScopeOnce {
			t.Fatalf("decision mismatch: %+v", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AskPermission never resolved")
	}
	if err := <-errCh; err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(b.Pending()) != 0 {
		t.Fatal("pending should be empty after respond")
	}
}

// 过期/未知 ID 拒绝；重复答复第二次拒绝。
func TestStaleAndDoubleRespondRejected(t *testing.T) {
	b, s := brokerWithSink()
	done := make(chan Decision, 1)
	go func() {
		d, _ := b.AskPermission(sinkCtx(s), askReq("sess_a", "bash"))
		done <- d
	}()

	deadline := time.Now().Add(2 * time.Second)
	var id string
	for time.Now().Before(deadline) {
		if p := b.Pending(); len(p) == 1 {
			id = p[0].RequestID
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if id == "" {
		t.Fatal("request was never registered")
	}

	if b.RespondPermission("req_nonexistent", Decision{Kind: Allow}) {
		t.Fatal("unknown request id must be rejected")
	}
	// 未知 ID 不能把表清空：真请求仍可答复。
	if !b.RespondPermission(id, Decision{Kind: Deny}) {
		t.Fatal("the real request should still be answerable")
	}
	// 重复答复：第二次必须拒绝（绝不把第二个决策投给已结束的等待者）。
	if b.RespondPermission(id, Decision{Kind: Allow}) {
		t.Fatal("double respond must be rejected")
	}
	select {
	case d := <-done:
		if d.Kind != Deny {
			t.Fatalf("decision = %q, want deny", d.Kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AskPermission never resolved")
	}
}

// 多条并发各自按 ID 答复，Pending 保持 FIFO 顺序。
func TestConcurrentAsksRouteByID(t *testing.T) {
	b, s := brokerWithSink()
	resA := make(chan Decision, 1)
	resB := make(chan Decision, 1)
	go func() {
		d, _ := b.AskPermission(sinkCtx(s), askReq("sess_a", "bash"))
		resA <- d
	}()
	go func() {
		d, _ := b.AskPermission(sinkCtx(s), askReq("sess_b", "write"))
		resB <- d
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(b.Pending()) == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	pending := b.Pending()
	if len(pending) != 2 {
		t.Fatalf("expected 2 pending, got %d", len(pending))
	}
	bySession := map[string]string{}
	for _, p := range pending {
		bySession[p.SessionID] = p.RequestID
	}

	// 先答 B 再答 A：顺序颠倒也各归各位。
	if !b.RespondPermission(bySession["sess_b"], Decision{Kind: Allow}) {
		t.Fatal("B should be answerable")
	}
	if !b.RespondPermission(bySession["sess_a"], Decision{Kind: Deny}) {
		t.Fatal("A should be answerable")
	}
	select {
	case d := <-resB:
		if d.Kind != Allow {
			t.Fatalf("B decision = %q, want allow", d.Kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("B never answered")
	}
	select {
	case d := <-resA:
		if d.Kind != Deny {
			t.Fatalf("A decision = %q, want deny", d.Kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("A never answered")
	}
}

// ctx 取消只回收自己的请求，触发 onSettled，不影响其它会话。
func TestCtxCancelCleansUpOwnEntry(t *testing.T) {
	b, s := brokerWithSink()
	settled := make(chan string, 2)
	b.SetOnSettled(func(id string) { settled <- id })

	ctxA, cancelA := context.WithCancel(context.Background())
	go func() {
		_, _ = b.AskPermission(types.WithTurnSink(ctxA, &types.SeqSink{OnEvent: s.Emit}), askReq("sess_a", "bash"))
	}()
	go func() { _, _ = b.AskPermission(sinkCtx(s), askReq("sess_b", "write")) }()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(b.Pending()) == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancelA()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(b.Pending()) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	pending := b.Pending()
	if len(pending) != 1 || pending[0].SessionID != "sess_b" {
		t.Fatalf("cancelling A must leave exactly B's request: %+v", pending)
	}
	// A 的结束回调必须触发（UI 据此回收展示态）。
	select {
	case <-settled:
	case <-time.After(2 * time.Second):
		t.Fatal("onSettled was not called for the cancelled request")
	}
}

// ctx 取消后 AskPermission 返回 ctx.Err()，不悬挂。
func TestAskReturnsCtxErrOnCancel(t *testing.T) {
	b, s := brokerWithSink()
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := b.AskPermission(types.WithTurnSink(ctx, &types.SeqSink{OnEvent: s.Emit}), askReq("sess_a", "bash"))
		errCh <- err
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(b.Pending()) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("AskPermission did not return after cancel")
	}
}

// 无 sink 时（直调/测试场景）不发事件也不 panic，OnAsked 仍收到快照。
func TestOnAskedWorksWithoutSink(t *testing.T) {
	b := NewRequestBroker()
	askedCh := make(chan AskedSnapshot, 1)
	b.SetOnAsked(func(s AskedSnapshot) { askedCh <- s })

	go func() { _, _ = b.AskPermission(context.Background(), askReq("sess_a", "bash")) }()
	select {
	case snap := <-askedCh:
		if snap.ToolName != "bash" {
			t.Fatalf("snapshot mismatch: %+v", snap)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("onAsked was not called")
	}
}

// settledOutcomes 返回收集到的 permission.settled 事件（与 asked 分开断言）。
func settledEvents(s *captureSink) []types.TurnEvent {
	var out []types.TurnEvent
	for _, ev := range s.events() {
		if ev.Kind == types.EventPermissionSettled {
			out = append(out, ev)
		}
	}
	return out
}

// 答复后必须发出 permission.settled（answered），且 seq 晚于 asked。
func TestAskPermission_SettledOnAnswer(t *testing.T) {
	b, s := brokerWithSink()
	done := make(chan struct{})
	go func() {
		_, _ = b.AskPermission(sinkCtx(s), askReq("sess_a", "bash"))
		close(done)
	}()

	var id string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if p := b.Pending(); len(p) == 1 {
			id = p[0].RequestID
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if id == "" {
		t.Fatal("request was never registered")
	}
	if !b.RespondPermission(id, Decision{Kind: Allow}) {
		t.Fatal("respond should succeed")
	}
	<-done

	set := settledEvents(s)
	if len(set) != 1 {
		t.Fatalf("expected 1 permission.settled, got %d (%+v)", len(set), s.events())
	}
	var p types.InteractionSettledPayload
	if err := set[0].DecodePayload(&p); err != nil {
		t.Fatalf("decode settled payload: %v", err)
	}
	if p.RequestID != id || p.Outcome != types.SettleOutcomeAnswered || p.SessionID != "sess_a" {
		t.Fatalf("settled payload mismatch: %+v", p)
	}
	evs := s.events()
	if len(evs) != 2 || evs[0].Kind != types.EventPermissionAsked {
		t.Fatalf("expected asked then settled, got %+v", evs)
	}
	if evs[0].Seq >= evs[1].Seq {
		t.Fatalf("settled seq must follow asked: asked=%d settled=%d", evs[0].Seq, evs[1].Seq)
	}
}

// 拒绝答复记为 declined；ctx 取消（停止轮次）记为 cancelled。
func TestAskPermission_SettledOutcomeDenyAndCancel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		deny   bool
		cancel bool
		want   string
	}{
		{name: "deny", deny: true, want: types.SettleOutcomeDeclined},
		{name: "cancel", cancel: true, want: types.SettleOutcomeCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, s := brokerWithSink()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() {
				_, _ = b.AskPermission(types.WithTurnSink(ctx, &types.SeqSink{OnEvent: s.Emit}), askReq("sess_a", "bash"))
				close(done)
			}()

			var id string
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if p := b.Pending(); len(p) == 1 {
					id = p[0].RequestID
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if id == "" {
				t.Fatal("request was never registered")
			}
			if tc.cancel {
				cancel()
			} else if !b.RespondPermission(id, Decision{Kind: Deny}) {
				t.Fatal("respond should succeed")
			}
			<-done

			set := settledEvents(s)
			if len(set) != 1 {
				t.Fatalf("expected 1 permission.settled, got %d", len(set))
			}
			var p types.InteractionSettledPayload
			if err := set[0].DecodePayload(&p); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if p.RequestID != id || p.Outcome != tc.want {
				t.Fatalf("settled = %+v, want outcome %q", p, tc.want)
			}
		})
	}
}

// 未被答复也不能凭空发 settled：请求仍在等待时事件表里只有 asked。
func TestAskPermission_NoSettledWhilePending(t *testing.T) {
	b, s := brokerWithSink()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		_, _ = b.AskPermission(types.WithTurnSink(ctx, &types.SeqSink{OnEvent: s.Emit}), askReq("sess_a", "bash"))
		close(done)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(b.Pending()) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := settledEvents(s); len(got) != 0 {
		t.Fatalf("pending request must not emit settled: %+v", got)
	}
	cancel()
	<-done
}
