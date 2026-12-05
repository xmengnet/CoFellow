package service

// queue_remote_test.go：远端队列操作的 ClientRef 与暂停/恢复语义。

import (
	"context"
	"path/filepath"
	"testing"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	sessionstore "liyp.cc/cofellow/internal/session"
)

func newQueueTestService(t *testing.T) (*Service, *sessionstore.SessionStore, *sessionstore.Session, chan struct{}) {
	t.Helper()
	store, err := sessionstore.NewSessionStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	sess, err := store.CreateSession("/workspace/project", "queue")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	gate := make(chan struct{})
	runner := &stubRunner{gate: gate}
	svc := New(Deps{
		Store: store,
		Runners: func(string, string) agentsession.TurnRunner {
			return runner
		},
	})
	return svc, store, sess, gate
}

func TestRemoteQueueItemsGetStableClientRef(t *testing.T) {
	svc, _, sess, gate := newQueueTestService(t)
	ctx := context.Background()

	if _, err := svc.Submit(ctx, Submission{
		SessionID: sess.ID,
		Content:   types.NewTextContent("first"),
		Channel:   "web",
	}); err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if _, err := svc.Submit(ctx, Submission{
		SessionID:   sess.ID,
		Content:     types.NewTextContent("queued"),
		DisplayText: "queued",
		Channel:     "web",
	}); err != nil {
		t.Fatalf("queued submit: %v", err)
	}

	queued := svc.Queued(sess.ID)
	if len(queued) != 1 {
		t.Fatalf("queued = %+v, want 1 item", queued)
	}
	if queued[0].ClientRef == "" {
		t.Fatal("queued item must have a stable ClientRef for remote operations")
	}
	if queued[0].DisplayText != "queued" {
		t.Fatalf("displayText = %q", queued[0].DisplayText)
	}

	if !svc.StopTurn(sess.ID, true) {
		t.Fatal("StopTurn should stop the running turn")
	}
	if !svc.QueuePaused(sess.ID) {
		t.Fatal("queue should be paused after remote StopTurn")
	}
	if !svc.CancelQueued(queued[0].ClientRef) {
		t.Fatal("CancelQueued by ClientRef failed")
	}
	if got := svc.Queued(sess.ID); len(got) != 0 {
		t.Fatalf("queue not empty after cancel: %+v", got)
	}
	close(gate)
	// 等轮次收尾落盘结束再返回：否则 t.TempDir 的 RemoveAll 会与后台
	// SaveSession 并发，偶发 "directory not empty"。seat 回到 idle 是
	// FinishTurnWith 完成「写回→落盘→用量」之后的事实。
	waitSeatIdle(t, svc, sess.ID)
}

func TestRemoteQueueResumeAfterStop(t *testing.T) {
	svc, _, sess, gate := newQueueTestService(t)
	ctx := context.Background()

	if _, err := svc.Submit(ctx, Submission{
		SessionID: sess.ID,
		Content:   types.NewTextContent("first"),
		Channel:   "web",
	}); err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if _, err := svc.Submit(ctx, Submission{
		SessionID:   sess.ID,
		Content:     types.NewTextContent("queued"),
		DisplayText: "queued",
		Channel:     "web",
	}); err != nil {
		t.Fatalf("queued submit: %v", err)
	}
	if !svc.StopTurn(sess.ID, true) {
		t.Fatal("stop")
	}
	if !svc.QueuePaused(sess.ID) {
		t.Fatal("queue should pause")
	}
	if !svc.ResumeQueue(sess.ID) {
		t.Fatal("resume")
	}
	if svc.QueuePaused(sess.ID) {
		t.Fatal("queue still paused after resume")
	}
	close(gate)
	// ResumeQueue 可能已续发队首；同样要等它收尾落盘结束再返回。
	waitSeatIdle(t, svc, sess.ID)
}
