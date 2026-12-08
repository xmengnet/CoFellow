package service

// service_test.go：Agent 服务层的行为契约（kernel-ui-decoupling-spec.md §10.3 验收）。
//
// 这些语义原本散落在 ui/chat.go（准入/队列/收尾）、cmd/cli/main.go 与
// agent/automation_runner.go 三处；现在由 service 唯一实现，任何前端不再各写一套。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/types"
	sessionstore "liyp.cc/cofellow/internal/session"
)

// stubRunner 是最小可用的 TurnRunner 桩：记录调用次数，可选闸门控制时序。
type stubRunner struct {
	mu      sync.Mutex
	started int
	added   []types.ModelMessage
	gate    chan struct{} // 非 nil 时阻塞到关闭或 ctx 取消
	// lastContent 是最近一次执行收到的模型输入，供重试等路径断言。
	lastContent types.ModelMessageContent
}

func (r *stubRunner) ExecuteTurnWithContent(ctx context.Context, content types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	r.mu.Lock()
	r.started++
	r.lastContent = content
	gate := r.gate
	// 真实 TurnLoop 现在优先采用 seat 注入的轮次身份；桩照做，
	// 这样「提交返回的 TurnID == 事件里的 TurnID」才能被验证。
	turnID := types.TurnIDFromContext(ctx)
	if turnID == "" {
		turnID = fmt.Sprintf("turn_%d", r.started)
	}
	r.mu.Unlock()

	// 模拟真实 TurnLoop 的生命周期事件（loop.ExecuteTurnWithContent 会发），
	// 订阅链路的验收依赖它们。
	types.EmitTurnEventFor(ctx, turnID, types.EventTurnStarted, types.TurnStartedPayload{})
	var turnErr error
	defer func() {
		status := types.TurnUsageCompleted
		if turnErr != nil {
			status = types.TurnUsageError
			if errors.Is(turnErr, context.Canceled) {
				status = types.TurnUsageCancelled
			}
		}
		types.EmitTurnEventFor(ctx, turnID, types.EventTurnFinished, types.TurnFinishedPayload{
			Status: string(status),
		})
	}()

	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			turnErr = ctx.Err()
			return history, turnErr
		}
	}
	history = append(history, types.ModelMessage{
		Role:    types.RoleAssistant,
		Content: types.NewTextContent("ok"),
	})
	r.mu.Lock()
	r.added = append(r.added, history[len(history)-1])
	r.mu.Unlock()
	return history, nil
}

func (r *stubRunner) TurnAddedMessages() []types.ModelMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]types.ModelMessage(nil), r.added...)
}

func (r *stubRunner) TurnCompactBoundary() *types.CompactBoundary { return nil }

// CompactNow 让 /compact 的服务层测试无需真实模型摘要器。
func (r *stubRunner) CompactNow(_ context.Context, _ []types.ModelMessage, _ string) ([]types.ModelMessage, *types.CompactBoundary, error) {
	// 与真实 TurnLoop 的契约一致：摘要必须带 CompactSummary 标记，
	// 否则服务层会拒绝这次压缩（避免压缩后系统提示词永久停止注入）。
	return []types.ModelMessage{
		types.NewCompactSummaryMessage("manual summary"),
	}, &types.CompactBoundary{
		ID: "cmp_test", Summary: "manual summary",
		PreTokens: 100, PostTokens: 10, Trigger: "manual",
	}, nil
}

func (r *stubRunner) lastContentText() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastContent.PlainText()
}

func (r *stubRunner) startCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.started
}

func (r *stubRunner) LastTurnDetail(status types.TurnUsageStatus) types.TurnUsageRecord {
	return types.TurnUsageRecord{Status: status}
}
func (r *stubRunner) LastTurnUsage() types.TokenUsage { return types.TokenUsage{} }
func (r *stubRunner) LastPromptTokens() int           { return 0 }
func (r *stubRunner) LastContextBreakdown() types.ContextBreakdown {
	return types.ContextBreakdown{}
}
func (r *stubRunner) Steer(types.ModelMessageContent) error                { return nil }
func (r *stubRunner) SetModel(loop.ModelClient)                            {}
func (r *stubRunner) SetModelInfo(string, string)                          {}
func (r *stubRunner) UpdateOptions(func(*loop.TurnLoopOptions))            {}
func (r *stubRunner) SetMemory(loop.MemoryRetriever, loop.MemoryExtractor) {}
func (r *stubRunner) HasMemory() bool                                      { return false }
func (r *stubRunner) ModelIdentity() (string, string)                      { return "", "" }
func (r *stubRunner) ResetMachine()                                        {}

var _ agentsession.TurnRunner = (*stubRunner)(nil)

// newTestService 构造带桩 runner 的服务。
func newTestService(runner *stubRunner) *Service {
	return New(Deps{
		Runners: func(sessionID, workspacePath string) agentsession.TurnRunner { return runner },
	})
}

// TestExecuteCompactedTurnKeepsTranscript 是方案 B 的端到端回归：
// runner 模拟“模型只看到 summary + 尾段”，但落盘的 transcript 必须仍含全部原始消息。
func TestExecuteCompactedTurnKeepsTranscript(t *testing.T) {
	dir := t.TempDir()
	store, err := sessionstore.NewSessionStore(dir)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	sess := &sessionstore.Session{
		ID: "sess_compact",
		Messages: []types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent("old-q")},
			{Role: types.RoleAssistant, Content: types.NewTextContent("old-a")},
			{Role: types.RoleUser, Content: types.NewTextContent("recent-q")},
		},
	}
	types.EnsureMessageIDs(sess.Messages, sess.ID)
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("seed: %v", err)
	}

	runner := &compactRunner{boundary: &types.CompactBoundary{
		Summary:         "summary of old work",
		CoverFromID:     sess.Messages[0].ID,
		CoverToID:       sess.Messages[1].ID,
		PreservedFromID: sess.Messages[2].ID,
	}}
	svc := New(Deps{
		Store:   store,
		Runners: func(string, string) agentsession.TurnRunner { return runner },
	})
	if _, err := svc.Execute(context.Background(), newSub(sess.ID, "new-q")); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	// 3 条原始 + 提交阶段追加的 new-q + 本轮 assistant。
	if len(loaded.Messages) != 5 {
		t.Fatalf("transcript must keep all originals, got %d", len(loaded.Messages))
	}
	// summary + 保留段（recent-q）+ 本轮新增（new-q, new-a）
	if len(loaded.ActiveContext) != 4 {
		t.Fatalf("projection should be summary + preserved tail + new msgs, got %d", len(loaded.ActiveContext))
	}
	if loaded.ActiveContext[0].Role != types.RoleSystem {
		t.Fatalf("projection must start with summary system message")
	}
	if loaded.ActiveContext[1].Content.Text != "recent-q" ||
		loaded.ActiveContext[3].Content.Text != "new-a" {
		t.Fatalf("projection tail mismatch: %+v", loaded.ActiveContext)
	}
}

// compactRunner 模拟一次触发预算裁剪的轮次：模型只看到投影，新增 assistant + tool 落盘。
type compactRunner struct {
	boundary *types.CompactBoundary
	added    []types.ModelMessage
}

func (r *compactRunner) ExecuteTurnWithContent(_ context.Context, content types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	// 真实 TurnLoop 不会把「提交阶段已写入的用户消息」再记一次增量；
	// 这里只模拟本轮新产生的 assistant 回复。
	r.added = []types.ModelMessage{
		{Role: types.RoleAssistant, Content: types.NewTextContent("new-a")},
	}
	return append(history, r.added...), nil
}

func (r *compactRunner) TurnAddedMessages() []types.ModelMessage { return r.added }
func (r *compactRunner) TurnCompactBoundary() *types.CompactBoundary {
	return r.boundary
}
func (r *compactRunner) Steer(types.ModelMessageContent) error                { return nil }
func (r *compactRunner) SetModel(loop.ModelClient)                            {}
func (r *compactRunner) SetModelInfo(string, string)                          {}
func (r *compactRunner) UpdateOptions(func(*loop.TurnLoopOptions))            {}
func (r *compactRunner) SetMemory(loop.MemoryRetriever, loop.MemoryExtractor) {}
func (r *compactRunner) HasMemory() bool                                      { return false }
func (r *compactRunner) ModelIdentity() (string, string)                      { return "", "" }
func (r *compactRunner) ResetMachine()                                        {}
func (r *compactRunner) LastTurnDetail(status types.TurnUsageStatus) types.TurnUsageRecord {
	return types.TurnUsageRecord{Status: status}
}
func (r *compactRunner) LastTurnUsage() types.TokenUsage { return types.TokenUsage{} }
func (r *compactRunner) LastPromptTokens() int           { return 0 }
func (r *compactRunner) LastContextBreakdown() types.ContextBreakdown {
	return types.ContextBreakdown{}
}

var _ agentsession.TurnRunner = (*compactRunner)(nil)

// newSub 构造一条最小提交。
func newSub(sessionID, text string) Submission {
	return Submission{
		SessionID:   sessionID,
		Content:     types.NewTextContent(text),
		DisplayText: text,
	}
}

// waitStart 等 runner 起跑次数达到 want（轮询，最多 3 秒）。
func waitStart(t *testing.T, runner *stubRunner, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if runner.startCount() >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("runner started %d times, want >= %d", runner.startCount(), want)
}

// Execute 跑一轮：事件带序、终态 completed。
func TestExecuteRunsTurnAndEmitsEvents(t *testing.T) {
	runner := &stubRunner{}
	svc := newTestService(runner)
	sub := svc.Subscribe("sess_a", 0)
	defer sub.Close()

	done, err := svc.Execute(context.Background(), newSub("sess_a", "hello"))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if done.Err != nil {
		t.Fatalf("turn error: %v", done.Err)
	}
	if runner.startCount() != 1 {
		t.Fatalf("runner started %d times, want 1", runner.startCount())
	}

	// 事件流：turn.started → … → turn.finished（completed）。
	var kinds []types.EventKind
	timeout := time.After(2 * time.Second)
	for {
		select {
		case ev, ok := <-sub.C():
			if !ok {
				t.Fatal("subscription closed early")
			}
			kinds = append(kinds, ev.Kind)
			if ev.Kind == types.EventTurnFinished {
				var p types.TurnFinishedPayload
				if err := ev.DecodePayload(&p); err != nil {
					t.Fatalf("decode: %v", err)
				}
				if p.Status != string(types.TurnUsageCompleted) {
					t.Fatalf("finished status = %q", p.Status)
				}
				goto done
			}
		case <-timeout:
			t.Fatalf("events timeout, got %v", kinds)
		}
	}
done:
	if len(kinds) < 2 || kinds[0] != types.EventTurnStarted || kinds[len(kinds)-1] != types.EventTurnFinished {
		t.Fatalf("event order wrong: %v", kinds)
	}
}

// busy 时 Queue 排队，本轮结束后自动续发。
func TestQueuedSubmissionAutoContinues(t *testing.T) {
	runner := &stubRunner{gate: make(chan struct{})}
	svc := newTestService(runner)
	started := make(chan string, 4)
	svc.deps.OnStarted = func(sessionID string, in Submission) { started <- in.DisplayText }

	r1, err := svc.Submit(context.Background(), newSub("sess_a", "first"))
	if err != nil {
		t.Fatalf("submit1: %v", err)
	}
	if r1.Queued {
		t.Fatal("first submission should start immediately")
	}

	r2, err := svc.Submit(context.Background(), newSub("sess_a", "second"))
	if err != nil {
		t.Fatalf("submit2: %v", err)
	}
	if !r2.Queued {
		t.Fatal("second submission should be queued while busy")
	}

	close(runner.gate) // 放行第一轮 → 收尾后续发第二轮

	for _, want := range []string{"first", "second"} {
		select {
		case got := <-started:
			if got != want {
				t.Fatalf("started %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %q", want)
		}
	}
	waitStart(t, runner, 2)
}

// 同一 IdempotencyKey 重投只产生一轮。
func TestIdempotentResubmission(t *testing.T) {
	runner := &stubRunner{}
	svc := newTestService(runner)

	in := newSub("sess_a", "hello")
	in.IdempotencyKey = "tg-msg-1"
	r1, err := svc.Submit(context.Background(), in)
	if err != nil {
		t.Fatalf("submit1: %v", err)
	}
	r2, err := svc.Submit(context.Background(), in)
	if err != nil {
		t.Fatalf("submit2: %v", err)
	}
	if r1.SubmissionID != r2.SubmissionID {
		t.Fatalf("idempotent resubmit got different ids: %q vs %q", r1.SubmissionID, r2.SubmissionID)
	}
	waitStart(t, runner, 1)
	if runner.startCount() != 1 {
		t.Fatalf("runner started %d times, want 1 (idempotent)", runner.startCount())
	}
}

// StartNow 打断当前轮（cancelled 终态）并续跑新提交。
func TestStartNowInterruptsCurrent(t *testing.T) {
	runner := &stubRunner{gate: make(chan struct{})} // 永不放行，只能被取消
	svc := newTestService(runner)

	doneCh := make(chan TurnDone, 1)
	rec, _, err := svc.admit(context.Background(), newSub("sess_a", "long"))
	if err != nil {
		t.Fatalf("admit: %v", err)
	}
	go func() { doneCh <- <-rec.done }()
	waitStart(t, runner, 1)

	second := newSub("sess_a", "now")
	second.Delivery = agentsession.DeliveryStartNow
	r2, err := svc.Submit(context.Background(), second)
	if err != nil {
		t.Fatalf("submit startNow: %v", err)
	}
	_ = r2 // StartNow 允许短暂排队（等收尾），最终必然起跑

	select {
	case done := <-doneCh:
		if !errors.Is(done.Err, context.Canceled) {
			t.Fatalf("first turn err = %v, want context.Canceled", done.Err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first turn never finished after StartNow")
	}
	waitStart(t, runner, 2)
}

// SubscribeTurn 只重放指定轮次：不把更早的完整轮次重新发给客户端。
func TestSubscribeTurnReplaysOnlyScopedTurn(t *testing.T) {
	runner := &stubRunner{}
	svc := newTestService(runner)
	if _, err := svc.Execute(context.Background(), newSub("sess_a", "one")); err != nil {
		t.Fatalf("first turn: %v", err)
	}
	if _, err := svc.Execute(context.Background(), newSub("sess_a", "two")); err != nil {
		t.Fatalf("second turn: %v", err)
	}
	// 轮次身份现在由 seat 生成，不能硬编码 turn_2：从快照取最近一轮的 id。
	snap, err := svc.Snapshot("sess_a")
	if err != nil || snap.LastTurnID == "" {
		t.Fatalf("snapshot last turn: %+v / %v", snap, err)
	}

	sub := svc.SubscribeTurn("sess_a", snap.LastTurnID, 0)
	defer sub.Close()
	var kinds []types.EventKind
	for len(kinds) < 2 {
		select {
		case ev, ok := <-sub.C():
			if !ok {
				t.Fatal("closed early")
			}
			kinds = append(kinds, ev.Kind)
		case <-time.After(2 * time.Second):
			t.Fatalf("timeout; kinds=%v", kinds)
		}
	}
	if kinds[0] != types.EventTurnStarted || kinds[1] != types.EventTurnFinished {
		t.Fatalf("scoped replay kinds = %v, want [turn.started turn.finished]", kinds)
	}
	// 旧轮的事件不能被带回来。
	select {
	case ev := <-sub.C():
		t.Fatalf("unexpected replay event from another turn: %v", ev.Kind)
	case <-time.After(100 * time.Millisecond):
	}
}

// SubscribeTurn 的 fromSeq 只在指定轮内过滤。
func TestSubscribeTurnFromSeqFiltersWithinTurn(t *testing.T) {
	runner := &stubRunner{}
	svc := newTestService(runner)
	if _, err := svc.Execute(context.Background(), newSub("sess_a", "one")); err != nil {
		t.Fatalf("first turn: %v", err)
	}
	if _, err := svc.Execute(context.Background(), newSub("sess_a", "two")); err != nil {
		t.Fatalf("second turn: %v", err)
	}
	snap, err := svc.Snapshot("sess_a")
	if err != nil || snap.LastTurnID == "" {
		t.Fatalf("snapshot last turn: %+v / %v", snap, err)
	}

	sub := svc.SubscribeTurn("sess_a", snap.LastTurnID, 1)
	defer sub.Close()
	select {
	case ev := <-sub.C():
		if ev.Kind != types.EventTurnFinished || ev.Seq != 2 {
			t.Fatalf("replayed %v seq=%d, want turn.finished seq=2", ev.Kind, ev.Seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for turn-scoped replay")
	}
}

// Subscribe 收到实时事件流（turn.started → turn.finished）。
func TestSubscribeDeliversLiveEvents(t *testing.T) {
	runner := &stubRunner{}
	svc := newTestService(runner)
	sub := svc.Subscribe("sess_a", 0)
	defer sub.Close()

	if _, err := svc.Execute(context.Background(), newSub("sess_a", "hello")); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	sawStart, sawFinish := false, false
	timeout := time.After(2 * time.Second)
	for !sawFinish {
		select {
		case ev, ok := <-sub.C():
			if !ok {
				t.Fatal("closed early")
			}
			switch ev.Kind {
			case types.EventTurnStarted:
				sawStart = true
			case types.EventTurnFinished:
				sawFinish = true
			}
		case <-timeout:
			t.Fatalf("timeout; sawStart=%v", sawStart)
		}
	}
	if !sawStart {
		t.Fatal("missing turn.started")
	}
}

// Retry 对不存在的会话报错（截断语义的存储路径在 K3 的 CLI e2e 里覆盖）。
func TestRetryErrorsOnMissingSession(t *testing.T) {
	runner := &stubRunner{}
	svc := newTestService(runner)
	if _, err := svc.Retry(context.Background(), "sess_missing"); err == nil {
		t.Fatal("retry on missing session should fail")
	}
}

// TestRetrySkipsSyntheticContextAnnouncements 重试只重放真实提问。
//
// 动态上下文公告是 synthetic user，而且排在提问之后；按「最后一条 user」
// 找重试点会把日期/指令公告当成用户输入重发。
func TestRetrySkipsSyntheticContextAnnouncements(t *testing.T) {
	store, err := sessionstore.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	sess := &sessionstore.Session{
		ID: "sess_retry",
		Messages: []types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent("real question")},
			{Role: types.RoleUser, Content: types.NewTextContent("[System Note: The current date is 2026-11-30.]"), Synthetic: true},
			{Role: types.RoleAssistant, Content: types.NewTextContent("answer")},
		},
	}
	types.EnsureMessageIDs(sess.Messages, sess.ID)
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("seed: %v", err)
	}

	runner := &stubRunner{}
	svc := New(Deps{
		Store:   store,
		Runners: func(string, string) agentsession.TurnRunner { return runner },
	})
	if _, err := svc.Retry(context.Background(), sess.ID); err != nil {
		t.Fatalf("Retry: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := runner.lastContentText(); got != "" {
			if got != "real question" {
				t.Fatalf("retry replayed %q, want the real user prompt", got)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("runner never executed the retried turn")
}

// RespondPermission 按 requestID 路由到内核请求表；过期 ID 报错。
func TestRespondPermissionRoutesToBroker(t *testing.T) {
	runner := &stubRunner{}
	broker := permission.NewRequestBroker()
	svc := New(Deps{
		Runners: func(string, string) agentsession.TurnRunner { return runner },
		Broker:  broker,
	})

	resCh := make(chan permission.Decision, 1)
	go func() {
		d, _ := broker.AskPermission(context.Background(), permission.Request{ToolName: "bash"})
		resCh <- d
	}()

	var reqID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if p := broker.Pending(); len(p) == 1 {
			reqID = p[0].RequestID
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if reqID == "" {
		t.Fatal("request never registered")
	}
	if err := svc.RespondPermission("req_stale", permission.Decision{Kind: permission.Allow}); err == nil {
		t.Fatal("stale id must error")
	}
	if err := svc.RespondPermission(reqID, permission.Decision{Kind: permission.Allow}); err != nil {
		t.Fatalf("respond: %v", err)
	}
	select {
	case d := <-resCh:
		if d.Kind != permission.Allow {
			t.Fatalf("decision = %q", d.Kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ask never resolved")
	}
}

func TestServiceSteer(t *testing.T) {
	gate := make(chan struct{})
	runner := &stubRunner{gate: gate}
	svc := newTestService(runner)

	// 1. 空闲时 Steer 应该返回错误
	err := svc.Steer("sess_idle", types.NewTextContent("hello while idle"))
	if err == nil {
		t.Fatal("expected error steering idle session")
	}

	// 2. 起跑并执行 Steer
	_, err = svc.Submit(context.Background(), newSub("sess_run", "initial"))
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	waitStart(t, runner, 1)

	// 注入 steer
	if err := svc.Steer("sess_run", types.NewTextContent("steer prompt")); err != nil {
		t.Fatalf("steer failed while running: %v", err)
	}

	close(gate)
}

// TestSubmitResultTurnIDMatchesEvent 钉住「轮次身份同源」：
// SubmitResult.TurnID、turn.started 与 turn.finished 必须是同一个 id，
// 且由 seat 生成（`<sessionID>:turn_<ns>`）。此前 TurnLoop 另生成一个
// `turn_<ns>`，事件与提交回执永远对不上号。
func TestSubmitResultTurnIDMatchesEvent(t *testing.T) {
	runner := &stubRunner{}
	svc := New(Deps{
		Runners: func(string, string) agentsession.TurnRunner { return runner },
	})
	const sessionID = "sess_turnid"
	sub := svc.Subscribe(sessionID, 0)
	defer sub.Close()

	res, err := svc.Submit(context.Background(), Submission{
		SessionID: sessionID,
		Content:   types.NewTextContent("hello"),
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if res.TurnID == "" {
		t.Fatal("submit result should carry a turn id")
	}
	if !strings.HasPrefix(res.TurnID, sessionID+":turn_") {
		t.Fatalf("turn id should be generated by seat, got %q", res.TurnID)
	}

	var started, finished string
	deadline := time.After(3 * time.Second)
	for started == "" || finished == "" {
		select {
		case ev := <-sub.C():
			switch ev.Kind {
			case types.EventTurnStarted:
				started = ev.TurnID
			case types.EventTurnFinished:
				finished = ev.TurnID
			}
		case <-deadline:
			t.Fatalf("timed out waiting for events (started=%q finished=%q)", started, finished)
		}
	}
	if started != res.TurnID || finished != res.TurnID {
		t.Fatalf("turn id mismatch: submit=%q started=%q finished=%q", res.TurnID, started, finished)
	}
}

// TestSnapshotCarriesTurnStartedAt 锁定快照里的轮次起跑时刻。
//
// 手机端「工作中 N 秒」必须读这个绝对起点，否则「进会话才开始数」——
// 桌面已经跑了两分钟，手机点进去却显示 3 秒。
func TestSnapshotCarriesTurnStartedAt(t *testing.T) {
	runner := &stubRunner{gate: make(chan struct{})}
	svc := newTestService(runner)

	if _, err := svc.Submit(context.Background(), newSub("sess_a", "hi")); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	waitStart(t, runner, 1)

	snap, err := svc.Snapshot("sess_a")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !snap.Running || snap.TurnStartedAt.IsZero() {
		t.Fatalf("running snapshot must carry a turn start time, got running=%v at=%v",
			snap.Running, snap.TurnStartedAt)
	}

	close(runner.gate)
	// 等收尾：running 与起跑时刻必须一起清掉，否则空闲页会显示一直在跑。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		snap, err = svc.Snapshot("sess_a")
		if err == nil && !snap.Running {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if snap.Running {
		t.Fatal("snapshot must report idle after the turn finishes")
	}
	if !snap.TurnStartedAt.IsZero() {
		t.Fatalf("idle snapshot must not carry a start time, got %v", snap.TurnStartedAt)
	}
}
