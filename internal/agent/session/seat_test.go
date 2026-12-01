package session

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"zcode-go/internal/core/types"
)

// 本文件锁定 SessionSeat 的状态机（docs/kernel/p1-session-seat-steps.md S2）。
//
// 这些不变量在 S3 接管 UI 编排后会被直接依赖，因此现在就要钉死：
//  1. 一个 seat 同时只有一个 running 轮次；
//  2. busy 时 Queue 入队、StartNow 明确拒绝（而不是静默排队或静默打断）；
//  3. FinishTurn 拒绝迟到的收尾（旧轮次不能清掉新轮次）；
//  4. 会话级授权不跨 seat；
//  5. Close 后拒绝新提交并清空授权。

func newSubmission(sessionID string) Submission {
	return Submission{
		SessionID:   sessionID,
		Content:     types.NewTextContent("hi"),
		DisplayText: "hi",
		Origin:      "desktop",
		Delivery:    DeliveryQueue,
	}
}

func TestSeatStateMachine(t *testing.T) {
	seat := NewSeat("sess_a")

	if seat.State() != SeatIdle {
		t.Fatalf("new seat state = %q, want idle", seat.State())
	}
	if seat.TurnID() != "" {
		t.Fatalf("new seat should have no turn id, got %q", seat.TurnID())
	}

	turnID, err := seat.Submit(newSubmission("sess_a"))
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	if turnID == "" {
		t.Fatal("Submit should return a turn id")
	}
	if seat.State() != SeatRunning {
		t.Fatalf("state after submit = %q, want running", seat.State())
	}
	if seat.TurnID() != turnID {
		t.Fatalf("TurnID = %q, want %q", seat.TurnID(), turnID)
	}

	if !seat.FinishTurn(turnID) {
		t.Fatal("FinishTurn with the current turn id should succeed")
	}
	if seat.State() != SeatIdle {
		t.Fatalf("state after finish = %q, want idle", seat.State())
	}
}

// busy 时 Queue 入队且不产生 turnID（该提交尚未开始）。
func TestSeatQueuesWhileRunning(t *testing.T) {
	seat := NewSeat("sess_a")
	first, _ := seat.Submit(newSubmission("sess_a"))

	queuedID, err := seat.Submit(newSubmission("sess_a"))
	if err != nil {
		t.Fatalf("queueing should not fail: %v", err)
	}
	if queuedID != "" {
		t.Fatalf("queued submission must not get a turn id, got %q", queuedID)
	}
	if seat.QueueLen() != 1 {
		t.Fatalf("QueueLen = %d, want 1", seat.QueueLen())
	}

	// 取出队首：直接进入 running，且不会与仍然在跑的轮次混淆。
	seat.FinishTurn(first)
	in, nextID, ok := seat.NextQueued()
	if !ok {
		t.Fatal("NextQueued should return the queued submission")
	}
	if in.DisplayText != "hi" || nextID == "" {
		t.Fatalf("unexpected dequeued submission: %+v id=%q", in, nextID)
	}
	if seat.State() != SeatRunning {
		t.Fatalf("seat should be running after NextQueued, got %q", seat.State())
	}
	if seat.QueueLen() != 0 {
		t.Fatalf("QueueLen = %d, want 0 after dequeue", seat.QueueLen())
	}
}

// running 时 NextQueued 不能再取——否则两个 goroutine 会同时起跑。
func TestSeatNextQueuedRequiresIdle(t *testing.T) {
	seat := NewSeat("sess_a")
	seat.Submit(newSubmission("sess_a"))
	// 手动塞一条队列（绕过 Submit 的 busy 分支），验证 NextQueued 自身的前置判定。
	seat.mu.Lock()
	seat.queue = append(seat.queue, newSubmission("sess_a"))
	seat.mu.Unlock()

	if _, _, ok := seat.NextQueued(); ok {
		t.Fatal("NextQueued must not hand out work while a turn is running")
	}
}

// StartNow 在 S2 明确拒绝：打断语义涉及半轮保留与 cancelled 终态，
// 不能静默排队让调用方误以为已生效。
func TestSeatRejectsStartNowWhileRunning(t *testing.T) {
	seat := NewSeat("sess_a")
	seat.Submit(newSubmission("sess_a"))

	in := newSubmission("sess_a")
	in.Delivery = DeliveryStartNow
	if _, err := seat.Submit(in); err == nil {
		t.Fatal("StartNow while running must be rejected in S2, not silently queued")
	}
	if seat.QueueLen() != 0 {
		t.Fatalf("rejected submission must not be queued: %d", seat.QueueLen())
	}
}

// 空闲时 StartNow 与 Queue 等价（没有轮次可打断）。
func TestSeatAcceptsStartNowWhenIdle(t *testing.T) {
	seat := NewSeat("sess_a")
	in := newSubmission("sess_a")
	in.Delivery = DeliveryStartNow
	turnID, err := seat.Submit(in)
	if err != nil {
		t.Fatalf("StartNow while idle should start a turn: %v", err)
	}
	if turnID == "" || seat.State() != SeatRunning {
		t.Fatalf("unexpected state: turnID=%q state=%q", turnID, seat.State())
	}
}

// 校验：会话 ID 必填且必须与 seat 一致；未知 Delivery 被拒绝。
func TestSeatValidatesSubmission(t *testing.T) {
	seat := NewSeat("sess_a")

	noID := newSubmission("")
	if _, err := seat.Submit(noID); err == nil {
		t.Fatal("submission without session id must be rejected")
	}

	wrongID := newSubmission("sess_b")
	if _, err := seat.Submit(wrongID); err == nil {
		t.Fatal("submission for another session must be rejected by this seat")
	}

	bad := newSubmission("sess_a")
	bad.Delivery = Delivery("teleport")
	if _, err := seat.Submit(bad); err == nil {
		t.Fatal("unknown delivery policy must be rejected")
	}
}

// 迟到的收尾不能清掉新一轮：用户可能已经在同一 seat 上重新提交。
func TestSeatRejectsStaleFinish(t *testing.T) {
	seat := NewSeat("sess_a")
	first, _ := seat.Submit(newSubmission("sess_a"))
	seat.FinishTurn(first)

	second, _ := seat.Submit(newSubmission("sess_a"))
	if second == first {
		t.Fatal("each turn should get a distinct id")
	}

	if seat.FinishTurn(first) {
		t.Fatal("stale FinishTurn must be rejected")
	}
	if seat.State() != SeatRunning {
		t.Fatalf("stale finish cleared the current turn: state = %q", seat.State())
	}
	if !seat.FinishTurn(second) {
		t.Fatal("current turn should still be finishable")
	}
}

// Interrupt 只发取消信号，不改状态：收尾由执行侧的 FinishTurn 完成。
func TestSeatInterruptOnlyCancels(t *testing.T) {
	seat := NewSeat("sess_a")

	if seat.Interrupt() {
		t.Fatal("idle seat has nothing to interrupt")
	}

	seat.Submit(newSubmission("sess_a"))
	if seat.Interrupt() {
		t.Fatal("running seat without a registered cancel func should report false")
	}

	var cancelled int32
	seat.SetCancel(func() { atomic.AddInt32(&cancelled, 1) })
	if !seat.Interrupt() {
		t.Fatal("Interrupt should succeed once a cancel func is registered")
	}
	if atomic.LoadInt32(&cancelled) != 1 {
		t.Fatalf("cancel func called %d times, want 1", cancelled)
	}
	if seat.State() != SeatRunning {
		t.Fatalf("Interrupt must not change state (teardown owns it), got %q", seat.State())
	}
}

// 会话级授权不跨 seat：这是「本会话本次运行」语义的核心。
func TestSeatGrantsAreIsolated(t *testing.T) {
	a := NewSeat("sess_a")
	b := NewSeat("sess_b")

	a.AllowTool("bash")
	if !a.ToolAllowed("bash") {
		t.Fatal("grant should be visible on the same seat")
	}
	if b.ToolAllowed("bash") {
		t.Fatal("grant leaked to another seat")
	}
	if a.GrantCount() != 1 || b.GrantCount() != 0 {
		t.Fatalf("unexpected grant counts: a=%d b=%d", a.GrantCount(), b.GrantCount())
	}
}

// Close 后拒绝新提交，并清空授权与队列。
func TestSeatCloseClearsGrantsAndQueue(t *testing.T) {
	seat := NewSeat("sess_a")
	seat.Submit(newSubmission("sess_a"))
	seat.Submit(newSubmission("sess_a")) // 入队
	seat.AllowTool("write")

	seat.Close()

	if !seat.Closed() {
		t.Fatal("seat should report closed")
	}
	if seat.GrantCount() != 0 {
		t.Fatalf("grants must be cleared on close, got %d", seat.GrantCount())
	}
	if seat.QueueLen() != 0 {
		t.Fatalf("queue must be cleared on close, got %d", seat.QueueLen())
	}
	if _, err := seat.Submit(newSubmission("sess_a")); err != ErrSeatClosed {
		t.Fatalf("Submit after close should return ErrSeatClosed, got %v", err)
	}
	if _, _, ok := seat.NextQueued(); ok {
		t.Fatal("closed seat must not hand out queued work")
	}
}

// Registry 的引擎上限：默认 1，与 ChatApp 的单 TurnLoop 一致。
func TestRegistryRunningLimit(t *testing.T) {
	r := NewRegistry(0) // <=0 取默认 1

	a, err := r.Seat("sess_a")
	if err != nil {
		t.Fatalf("Seat failed: %v", err)
	}
	b, _ := r.Seat("sess_b")
	if a == b {
		t.Fatal("different sessions must get different seats")
	}

	if !r.CanStartAnother() {
		t.Fatal("idle registry should accept a turn")
	}
	a.Submit(newSubmission("sess_a"))
	if r.RunningCount() != 1 {
		t.Fatalf("RunningCount = %d, want 1", r.RunningCount())
	}
	if r.CanStartAnother() {
		t.Fatal("engine limit 1 should be reached")
	}

	// 另一会话的 seat 仍可取用，只是不能起跑（S5 才会放开）。
	if b == nil || b.State() != SeatIdle {
		t.Fatalf("other seat should stay idle: %+v", b)
	}
}

// 并发 Submit 只能有一个真正起跑，其余全部排队。
func TestRegistryConcurrentSubmitOnlyOneStarts(t *testing.T) {
	seat := NewSeat("sess_a")

	const n = 32
	var started int32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			turnID, err := seat.Submit(newSubmission("sess_a"))
			if err != nil {
				t.Errorf("Submit failed: %v", err)
				return
			}
			if turnID != "" {
				atomic.AddInt32(&started, 1)
			}
		}()
	}
	wg.Wait()

	if got := atomic.LoadInt32(&started); got != 1 {
		t.Fatalf("%d submissions started, want exactly 1", got)
	}
	if seat.QueueLen() != n-1 {
		t.Fatalf("QueueLen = %d, want %d", seat.QueueLen(), n-1)
	}
}

// Close 会回收授权；重新取到的 seat 是全新的（不继承旧授权）。
func TestRegistryCloseResetsSeatState(t *testing.T) {
	r := NewRegistry(1)
	seat, _ := r.Seat("sess_a")
	seat.AllowTool("bash")

	r.Close("sess_a")
	if r.Get("sess_a") != nil {
		t.Fatal("closed seat should be removed from the registry")
	}

	fresh, _ := r.Seat("sess_a")
	if fresh.ToolAllowed("bash") {
		t.Fatal("re-created seat must not inherit grants from the closed one")
	}
}

// CloseAll 之后不再创建新 seat，并回收全部授权。
func TestRegistryCloseAllStopsNewSeats(t *testing.T) {
	r := NewRegistry(1)
	seat, _ := r.Seat("sess_a")
	seat.AllowTool("bash")

	r.CloseAll()

	if _, err := r.Seat("sess_b"); err != ErrSeatClosed {
		t.Fatalf("Seat after CloseAll should return ErrSeatClosed, got %v", err)
	}
	if !seat.Closed() || seat.GrantCount() != 0 {
		t.Fatalf("existing seat should be closed and cleared: closed=%v grants=%d", seat.Closed(), seat.GrantCount())
	}
}

// 取消函数只在 running 时可登记（没有轮次就没有可取消的东西）。
func TestSeatSetCancelIgnoredWhenIdle(t *testing.T) {
	seat := NewSeat("sess_a")
	var called bool
	seat.SetCancel(context.CancelFunc(func() { called = true }))
	if seat.Interrupt() {
		t.Fatal("idle seat should not interrupt")
	}
	if called {
		t.Fatal("cancel func registered on idle seat must not be retained")
	}
}

// 队列操作：快照、提升、原位重排都只影响排队项，并且按 Ref 而不是内容定位。
func TestSeatQueuedPromoteAndMove(t *testing.T) {
	seat := NewSeat("sess_a")
	seat.Submit(newSubmission("sess_a"))

	for _, ref := range []string{"a", "b", "c"} {
		in := newSubmission("sess_a")
		in.Ref = ref
		in.DisplayText = ref
		if _, err := seat.Submit(in); err != nil {
			t.Fatalf("queue %s: %v", ref, err)
		}
	}
	assertOrder := func(want ...string) {
		t.Helper()
		queued := seat.Queued()
		if len(queued) != len(want) {
			t.Fatalf("queue len = %d, want %d", len(queued), len(want))
		}
		for i, ref := range want {
			if queued[i].Ref != ref {
				t.Fatalf("queue[%d] = %q, want %q", i, queued[i].Ref, ref)
			}
		}
	}
	assertOrder("a", "b", "c")

	if !seat.PromoteQueued("c") {
		t.Fatal("promote c failed")
	}
	assertOrder("c", "a", "b")

	if !seat.MoveQueued("c", "a") {
		t.Fatal("move c before a failed")
	}
	assertOrder("c", "a", "b")

	if !seat.MoveQueued("c", "") {
		t.Fatal("move c to tail failed")
	}
	assertOrder("a", "b", "c")

	if seat.MoveQueued("missing", "a") {
		t.Fatal("moving a missing item must fail")
	}
	if seat.MoveQueued("a", "missing") {
		t.Fatal("moving before a missing anchor must fail")
	}
	if seat.MoveQueued("a", "a") {
		t.Fatal("moving an item before itself must fail")
	}
}

// 冻结队首时自动续发必须停在它前面；解冻后 NextQueued 才能取到它。
func TestSeatHoldQueuedBlocksNextQueued(t *testing.T) {
	seat := NewSeat("sess_a")
	first, _ := seat.Submit(newSubmission("sess_a"))

	queued := newSubmission("sess_a")
	queued.Ref = "q1"
	if _, err := seat.Submit(queued); err != nil {
		t.Fatal(err)
	}
	if !seat.HoldQueued("q1") || !seat.QueueHeld("q1") {
		t.Fatal("hold q1 failed")
	}
	seat.FinishTurn(first)
	if _, _, ok := seat.NextQueued(); ok {
		t.Fatal("NextQueued must stop before a held head")
	}
	if !seat.ReleaseQueued("q1") || seat.QueueHeld("q1") {
		t.Fatal("release q1 failed")
	}
	in, _, ok := seat.NextQueued()
	if !ok || in.Ref != "q1" {
		t.Fatalf("NextQueued after release = %+v ok=%v", in, ok)
	}
}

// 冻结项不能被删除、重排或立即提升（原版 guard.queueItemEditLocked）。
func TestSeatHeldQueuedRejectsMutations(t *testing.T) {
	seat := NewSeat("sess_a")
	seat.Submit(newSubmission("sess_a"))
	for _, ref := range []string{"a", "b"} {
		in := newSubmission("sess_a")
		in.Ref = ref
		seat.Submit(in)
	}
	if !seat.HoldQueued("a") {
		t.Fatal("hold a failed")
	}
	if seat.RemoveQueued("a") {
		t.Fatal("held item must not be removed")
	}
	if seat.PromoteQueued("a") {
		t.Fatal("held item must not be promoted")
	}
	if seat.MoveQueued("a", "") {
		t.Fatal("held item must not be moved")
	}
	if !seat.UpdateQueued("a", types.NewTextContent("edited"), "edited") {
		t.Fatal("held item should accept in-place update")
	}
	if got := seat.Queued()[0]; got.DisplayText != "edited" {
		t.Fatalf("updated display text = %q", got.DisplayText)
	}
}

// Stop 之后队列暂停：NextQueued 不再消费，Resume 后恢复。
func TestSeatPauseBlocksNextQueued(t *testing.T) {
	seat := NewSeat("sess_a")
	first, _ := seat.Submit(newSubmission("sess_a"))
	in := newSubmission("sess_a")
	in.Ref = "q1"
	seat.Submit(in)
	seat.Pause()
	seat.FinishTurn(first)
	if _, _, ok := seat.NextQueued(); ok {
		t.Fatal("paused queue must not hand out work")
	}
	if !seat.Paused() {
		t.Fatal("seat should report paused")
	}
	seat.Resume()
	if _, _, ok := seat.NextQueued(); !ok {
		t.Fatal("resumed queue should hand out the head")
	}
}

// TestSeatStartedAt 锁定轮次起跑时刻的生命周期。
//
// 手机/Web 的「工作中 N 秒」用它当绝对起点；若这里出错（例如队列项
// 按取出时刻而不是提交时刻记），手机进入会话看到的读数和桌面就对不上。
func TestSeatStartedAt(t *testing.T) {
	seat := NewSeat("sess_a")
	if !seat.StartedAt().IsZero() {
		t.Fatal("idle seat must not report a started-at time")
	}

	in := newSubmission("sess_a")
	submitted := time.Now().Add(-90 * time.Second)
	in.SubmittedAt = submitted
	turnID, err := seat.Submit(in)
	if err != nil {
		t.Fatalf("Submit failed: %v", err)
	}
	if got := seat.StartedAt(); !got.Equal(submitted) {
		t.Fatalf("StartedAt = %v, want the submission time %v", got, submitted)
	}

	// 收尾后清零：空闲时快照不该再报一个「起跑中」的时间点。
	if !seat.FinishTurn(turnID) {
		t.Fatal("FinishTurn with the current turn id should succeed")
	}
	if !seat.StartedAt().IsZero() {
		t.Fatal("StartedAt must be cleared once the turn finishes")
	}
}

// TestSeatStartedAtQueuedSubmission 验证续发按队列项自己的提交时刻起算。
//
// 排队 30 秒后才开跑的消息，工时应该从它自己提交那刻算：用户看到的是
// 「我那条消息什么时候发的」，而不是「队列什么时候轮到它」。
func TestSeatStartedAtQueuedSubmission(t *testing.T) {
	seat := NewSeat("sess_a")
	first, _ := seat.Submit(newSubmission("sess_a"))

	queued := newSubmission("sess_a")
	queuedAt := time.Now().Add(-30 * time.Second)
	queued.SubmittedAt = queuedAt
	if _, err := seat.Submit(queued); err != nil {
		t.Fatalf("queueing should not fail: %v", err)
	}

	seat.FinishTurn(first)
	if _, _, ok := seat.NextQueued(); !ok {
		t.Fatal("NextQueued should return the queued submission")
	}
	if got := seat.StartedAt(); !got.Equal(queuedAt) {
		t.Fatalf("StartedAt = %v, want the queued submission time %v", got, queuedAt)
	}
}
