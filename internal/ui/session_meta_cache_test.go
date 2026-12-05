package ui

import (
	"errors"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/session"
)

// countingSessionStore 只实现 ListSessions，其余方法由嵌入的接口兜底。
// 测试只走缓存路径，不会调用到未实现的方法。
type countingSessionStore struct {
	session.Store

	mu    sync.Mutex
	calls int
	list  []session.SessionMeta
	err   error
}

func (s *countingSessionStore) ListSessions() ([]session.SessionMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return s.list, nil
}

func (s *countingSessionStore) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *countingSessionStore) setError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// TestChatApp_SessionMetasCached_ReusesWithinTTL 确认 View 连续多帧只查一次库。
func TestChatApp_SessionMetasCached_ReusesWithinTTL(t *testing.T) {
	store := &countingSessionStore{list: []session.SessionMeta{{ID: "sess_a", Title: "A"}}}
	app := &ChatApp{SessionStore: store}

	first := app.sessionMetasCached()
	second := app.sessionMetasCached()

	if got := store.callCount(); got != 1 {
		t.Fatalf("ListSessions calls = %d, want 1", got)
	}
	if len(first) != 1 || first[0].ID != "sess_a" {
		t.Fatalf("first = %+v", first)
	}
	if len(second) != 1 || second[0].ID != "sess_a" {
		t.Fatalf("second = %+v", second)
	}
}

// TestChatApp_SessionMetasCached_EmptyListIsCached 确认没有会话时也不会每帧查库。
func TestChatApp_SessionMetasCached_EmptyListIsCached(t *testing.T) {
	store := &countingSessionStore{}
	app := &ChatApp{SessionStore: store}

	first := app.sessionMetasCached()
	second := app.sessionMetasCached()

	if got := store.callCount(); got != 1 {
		t.Fatalf("ListSessions calls = %d, want 1", got)
	}
	if len(first) != 0 || len(second) != 0 {
		t.Fatalf("empty list = %+v / %+v", first, second)
	}
}

// TestChatApp_SessionMetasCached_InvalidateForcesReload 确认写路径能立即让缓存失效。
func TestChatApp_SessionMetasCached_InvalidateForcesReload(t *testing.T) {
	store := &countingSessionStore{list: []session.SessionMeta{{ID: "sess_a"}}}
	app := &ChatApp{SessionStore: store}

	app.sessionMetasCached()
	app.invalidateSessionMetaCache()
	app.sessionMetasCached()

	if got := store.callCount(); got != 2 {
		t.Fatalf("ListSessions calls = %d, want 2", got)
	}
}

// TestChatApp_SessionMetasCached_ExpiresTTL 确认 TTL 到期后重新查库。
func TestChatApp_SessionMetasCached_ExpiresTTL(t *testing.T) {
	store := &countingSessionStore{list: []session.SessionMeta{{ID: "sess_a"}}}
	app := &ChatApp{SessionStore: store}

	app.sessionMetasCached()
	app.sessionMetaMu.Lock()
	app.sessionMetaAt = time.Now().Add(-sessionMetaCacheTTL - time.Second)
	app.sessionMetaMu.Unlock()
	app.sessionMetasCached()

	if got := store.callCount(); got != 2 {
		t.Fatalf("ListSessions calls = %d, want 2", got)
	}
}

// TestChatApp_SessionMetasCached_KeepsStaleOnError 确认查询失败时侧栏不会整列消失。
func TestChatApp_SessionMetasCached_KeepsStaleOnError(t *testing.T) {
	store := &countingSessionStore{list: []session.SessionMeta{{ID: "sess_a"}}}
	app := &ChatApp{SessionStore: store}

	app.sessionMetasCached()
	store.setError(errors.New("db closed"))
	app.invalidateSessionMetaCache()
	got := app.sessionMetasCached()

	if len(got) != 1 || got[0].ID != "sess_a" {
		t.Fatalf("stale cache = %+v, want sess_a", got)
	}
}
