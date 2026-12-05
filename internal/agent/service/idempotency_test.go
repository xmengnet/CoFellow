package service

// idempotency_test.go：跨重启去重与未起跑记录的撤销。

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	sessionstore "liyp.cc/cofellow/internal/session"
)

// fakeIdemStore 记录调用序列，用于验证 forget 的路由。
type fakeIdemStore struct {
	mu      sync.Mutex
	rows    map[string]sessionstore.IdempotencyRecord
	deleted []string
}

func newFakeIdemStore() *fakeIdemStore {
	return &fakeIdemStore{rows: make(map[string]sessionstore.IdempotencyRecord)}
}

func (f *fakeIdemStore) LookupIdempotent(sessionID, key string) (sessionstore.IdempotencyRecord, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rec, ok := f.rows[sessionID+"\x00"+key]
	return rec, ok, nil
}

func (f *fakeIdemStore) SaveIdempotent(rec sessionstore.IdempotencyRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := rec.SessionID + "\x00" + rec.Key
	if _, ok := f.rows[k]; !ok {
		f.rows[k] = rec
	}
	return nil
}

func (f *fakeIdemStore) SetIdempotentTurn(sessionID, key, turnID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := sessionID + "\x00" + key
	rec := f.rows[k]
	rec.TurnID = turnID
	f.rows[k] = rec
	return nil
}

func (f *fakeIdemStore) DeleteIdempotent(sessionID, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.rows, sessionID+"\x00"+key)
	f.deleted = append(f.deleted, key)
	return nil
}

func (f *fakeIdemStore) record(sessionID, key string) (sessionstore.IdempotencyRecord, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rec, ok := f.rows[sessionID+"\x00"+key]
	return rec, ok
}

// TestIdempotencySurvivesRestart 是本文件的核心用例：同一 SQLite 库、新的
// Service 实例（模拟进程重启）收到同 key 重投时，不再起跑第二轮。
func TestIdempotencySurvivesRestart(t *testing.T) {
	store, err := sessionstore.NewSqliteSessionStore(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	sess, err := store.CreateSession(t.TempDir(), "idem")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	runner1 := &stubRunner{}
	svc1 := New(Deps{
		Runners: func(string, string) agentsession.TurnRunner { return runner1 },
		Store:   store,
	})
	in := newSub(sess.ID, "hello")
	in.IdempotencyKey = "tg-msg-1"
	done, err := svc1.Execute(context.Background(), in)
	if err != nil {
		t.Fatalf("first turn: %v", err)
	}
	if done.Duplicate {
		t.Fatal("first submission should not be a duplicate")
	}
	if runner1.startCount() != 1 {
		t.Fatalf("runner started %d times, want 1", runner1.startCount())
	}

	// 轮次收尾后记录仍在，并已补上 TurnID。
	rec, ok, err := store.LookupIdempotent(sess.ID, "tg-msg-1")
	if err != nil {
		t.Fatalf("lookup persisted record: %v", err)
	}
	if !ok {
		t.Fatal("idempotency record missing after completed turn")
	}
	if rec.TurnID == "" {
		t.Fatal("turn id was not persisted")
	}

	// 「重启」：新 Service、新 Runner，共用同一个库。
	runner2 := &stubRunner{}
	svc2 := New(Deps{
		Runners: func(string, string) agentsession.TurnRunner { return runner2 },
		Store:   store,
	})
	res, err := svc2.Submit(context.Background(), in)
	if err != nil {
		t.Fatalf("redelivery: %v", err)
	}
	if !res.Duplicate {
		t.Fatalf("redelivery should be a duplicate, got %+v", res)
	}
	if res.Queued {
		t.Fatal("duplicate submission must not report queued")
	}
	if res.TurnID != rec.TurnID {
		t.Fatalf("duplicate turn id = %q, want %q", res.TurnID, rec.TurnID)
	}
	if runner2.startCount() != 0 {
		t.Fatalf("runner2 started %d times, want 0 (deduped)", runner2.startCount())
	}

	// Execute 路径同样立即返回 Duplicate，不挂在永远不会执行的提交上。
	done2, err := svc2.Execute(context.Background(), in)
	if err != nil {
		t.Fatalf("execute redelivery: %v", err)
	}
	if !done2.Duplicate {
		t.Fatal("execute redelivery should be duplicate")
	}
}

// TestIdempotencyCancelledQueuedSubmissionRollsBack 验证未起跑的记录会被撤销：
// 排队中的提交被取消后，平台重投应该能重新执行，而不是被一条空记录吞掉。
func TestIdempotencyCancelledQueuedSubmissionRollsBack(t *testing.T) {
	gate := make(chan struct{})
	runner := &stubRunner{gate: gate}
	idem := newFakeIdemStore()
	svc := New(Deps{
		Runners:   func(string, string) agentsession.TurnRunner { return runner },
		IdemStore: idem,
	})

	doneA := make(chan TurnDone, 1)
	go func() {
		first := newSub("sess_a", "long")
		first.IdempotencyKey = "tg-msg-1"
		done, _ := svc.Execute(context.Background(), first)
		doneA <- done
	}()
	waitStart(t, runner, 1)

	queued := newSub("sess_a", "queued")
	queued.IdempotencyKey = "tg-msg-2"
	queued.ClientRef = "ref-2"
	res, err := svc.Submit(context.Background(), queued)
	if err != nil {
		t.Fatalf("submit queued: %v", err)
	}
	if !res.Queued {
		t.Fatalf("second submission should be queued, got %+v", res)
	}
	if rec, ok := idem.record("sess_a", "tg-msg-2"); !ok || rec.TurnID != "" {
		t.Fatalf("queued submission should be persisted without turn id, got %+v ok=%v", rec, ok)
	}

	if !svc.CancelQueued("ref-2") {
		t.Fatal("CancelQueued should remove the queued submission")
	}
	if _, ok := idem.record("sess_a", "tg-msg-2"); ok {
		t.Fatal("cancelled queued submission should be rolled back from the idempotency store")
	}

	close(gate)
	select {
	case <-doneA:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for the running turn")
	}

	// 正在跑的那条完成后保留记录（turnID 已写入），供重启后去重。
	rec, ok := idem.record("sess_a", "tg-msg-1")
	if !ok || rec.TurnID == "" {
		t.Fatalf("completed submission should keep its idempotency record, got %+v ok=%v", rec, ok)
	}
	idem.mu.Lock()
	deleted := append([]string(nil), idem.deleted...)
	idem.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != "tg-msg-2" {
		t.Fatalf("unexpected idempotency deletions: %v", deleted)
	}
	if runner.startCount() != 1 {
		t.Fatalf("runner started %d times, want 1", runner.startCount())
	}
}
