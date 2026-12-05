package service

// queue_test.go：排队项的用户操作（立即发送/重排/冻结/原位编辑/删除）。
//
// 这些行为必须由内核裁决：UI 只发 ClientRef，不维护第二套顺序；
// 冻结项不能被自动续发越过，否则用户提交编辑时目标已经被执行。

import (
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// queueSub 构造一条带 ClientRef 的排队提交。
func queueSub(sessionID, ref, text string) Submission {
	return Submission{
		SessionID:   sessionID,
		Content:     types.NewTextContent(text),
		DisplayText: text,
		ClientRef:   ref,
	}
}

func queueOrder(got []QueuedSubmission) []string {
	out := make([]string, 0, len(got))
	for _, q := range got {
		out = append(out, q.DisplayText)
	}
	return out
}

func assertQueueOrder(t *testing.T, svc *Service, sessionID string, want ...string) {
	t.Helper()
	got := queueOrder(svc.Queued(sessionID))
	if len(got) != len(want) {
		t.Fatalf("queue = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("queue = %v, want %v", got, want)
		}
	}
}

// 重排与立即发送：立即发送会把目标提到队首并打断当前轮，当前轮收尾后先跑目标。
func TestQueueMoveAndSendNow(t *testing.T) {
	runner := &stubRunner{gate: make(chan struct{})}
	svc := newTestService(runner)
	started := make(chan string, 8)
	svc.deps.OnStarted = func(_ string, in Submission) { started <- in.DisplayText }

	r1, err := svc.Submit(t.Context(), queueSub("sess_q", "c_first", "first"))
	if err != nil || r1.Queued {
		t.Fatalf("first submit: %+v / %v", r1, err)
	}
	if _, err := svc.Submit(t.Context(), queueSub("sess_q", "c_a", "a")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Submit(t.Context(), queueSub("sess_q", "c_b", "b")); err != nil {
		t.Fatal(err)
	}
	assertQueueOrder(t, svc, "sess_q", "a", "b")

	if !svc.MoveQueued("c_b", "c_a") {
		t.Fatal("move b before a failed")
	}
	assertQueueOrder(t, svc, "sess_q", "b", "a")

	if !svc.SendQueuedNow("c_b") {
		t.Fatal("send b now failed")
	}
	// 打断后第一轮经 ctx 取消返回；放行 gate 让后续轮次能跑完。
	close(runner.gate)

	for _, want := range []string{"first", "b", "a"} {
		select {
		case got := <-started:
			if got != want {
				t.Fatalf("started %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timeout waiting for %q to start", want)
		}
	}
	waitStart(t, runner, 3)
	assertQueueOrder(t, svc, "sess_q")
}

// 冻结项：自动续发停在它前面；原位编辑替换正文后解除冻结并继续。
func TestQueueHoldEditThenDrain(t *testing.T) {
	runner := &stubRunner{gate: make(chan struct{})}
	svc := newTestService(runner)
	started := make(chan string, 8)
	svc.deps.OnStarted = func(_ string, in Submission) { started <- in.DisplayText }

	if _, err := svc.Submit(t.Context(), queueSub("sess_e", "c_first", "first")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Submit(t.Context(), queueSub("sess_e", "c_edit", "original")); err != nil {
		t.Fatal(err)
	}
	if !svc.HoldQueued("c_edit") || !svc.QueueHeld("c_edit") {
		t.Fatal("hold failed")
	}
	// 冻结期间删除/立即发送都必须被拒绝。
	if svc.CancelQueued("c_edit") {
		t.Fatal("held item must not be cancelled")
	}
	if svc.SendQueuedNow("c_edit") {
		t.Fatal("held item must not be sent now")
	}

	close(runner.gate) // 放行第一轮
	select {
	case got := <-started:
		if got != "first" {
			t.Fatalf("started %q, want first", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for first")
	}
	// 第一轮结束后队列停在冻结项前，不能起跑 original。
	select {
	case got := <-started:
		t.Fatalf("held item started before edit: %q", got)
	case <-time.After(150 * time.Millisecond):
	}

	if !svc.EditQueued("c_edit", types.NewTextContent("edited"), "edited") {
		t.Fatal("edit held item failed")
	}
	select {
	case got := <-started:
		if got != "edited" {
			t.Fatalf("started %q, want edited", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout waiting for edited item")
	}
	waitStart(t, runner, 2)
	if svc.QueueHeld("c_edit") {
		t.Fatal("edit should release the hold")
	}
}

// 解除冻结后，空闲会话要立即续发队首。
func TestQueueReleaseResumesDrain(t *testing.T) {
	runner := &stubRunner{}
	svc := newTestService(runner)
	started := make(chan string, 4)
	svc.deps.OnStarted = func(_ string, in Submission) { started <- in.DisplayText }

	if _, err := svc.Submit(t.Context(), queueSub("sess_r", "c_first", "first")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Submit(t.Context(), queueSub("sess_r", "c_q", "queued")); err != nil {
		t.Fatal(err)
	}
	if !svc.HoldQueued("c_q") {
		t.Fatal("hold failed")
	}
	select {
	case got := <-started:
		if got != "first" {
			t.Fatalf("started %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first did not start")
	}
	// 第一轮很快结束；冻结项挡住续发。
	time.Sleep(100 * time.Millisecond)
	if runner.startCount() != 1 {
		t.Fatalf("runner started %d turns while held, want 1", runner.startCount())
	}
	if !svc.ReleaseQueued("c_q") {
		t.Fatal("release failed")
	}
	select {
	case got := <-started:
		if got != "queued" {
			t.Fatalf("started %q, want queued", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("released item did not resume")
	}
}

// Stop 有排队项时暂停自动续发；ResumeQueue 恢复并立即续发队首。
func TestQueueStopPausesAndResumes(t *testing.T) {
	runner := &stubRunner{gate: make(chan struct{})}
	svc := newTestService(runner)
	started := make(chan string, 4)
	svc.deps.OnStarted = func(_ string, in Submission) { started <- in.DisplayText }

	if _, err := svc.Submit(t.Context(), queueSub("sess_p", "c_first", "first")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Submit(t.Context(), queueSub("sess_p", "c_q", "queued")); err != nil {
		t.Fatal(err)
	}
	if !svc.StopTurn("sess_p", true) {
		t.Fatal("StopTurn failed")
	}
	if !svc.QueuePaused("sess_p") {
		t.Fatal("queue should be paused after stop with queued items")
	}
	close(runner.gate)
	select {
	case got := <-started:
		if got != "first" {
			t.Fatalf("started %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first did not start")
	}
	select {
	case got := <-started:
		t.Fatalf("paused queue started %q", got)
	case <-time.After(150 * time.Millisecond):
	}
	if !svc.ResumeQueue("sess_p") {
		t.Fatal("ResumeQueue failed")
	}
	select {
	case got := <-started:
		if got != "queued" {
			t.Fatalf("started %q, want queued", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("resumed queue did not start")
	}
	if svc.QueuePaused("sess_p") {
		t.Fatal("queue should be resumed")
	}
}

// 没有排队项时 Stop 不应留下暂停位：否则后续新排队会被一次早已过去的 Stop 静默卡住。
func TestStopWithoutQueueDoesNotPause(t *testing.T) {
	runner := &stubRunner{gate: make(chan struct{})}
	svc := newTestService(runner)
	if _, err := svc.Submit(t.Context(), queueSub("sess_np", "c_first", "first")); err != nil {
		t.Fatal(err)
	}
	if !svc.StopTurn("sess_np", true) {
		t.Fatal("StopTurn failed")
	}
	if svc.QueuePaused("sess_np") {
		t.Fatal("empty queue should not be paused by stop")
	}
	close(runner.gate)
	waitStart(t, runner, 1)
}
