package session

// routes_test.go：session_routes 表的行为契约。
//
// 这张表的关键风险不是读写本身，而是**并发首建**：两个 adapter goroutine
// 同时发现「这个群还没绑定」，各自新建了一个会话。测试必须覆盖那条路径。

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func newRoutesTestStore(t *testing.T) *SqliteSessionStore {
	t.Helper()
	store, err := NewSqliteSessionStore(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// newRouteSession 建一个真实会话行：session_routes 有外键，
// 指向不存在的会话会被 foreign_keys(ON) 拒绝。
func newRouteSession(t *testing.T, store *SqliteSessionStore) string {
	t.Helper()
	sess, err := store.CreateSessionWithProject(t.TempDir(), "bot 会话", "", "")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	return sess.ID
}

func TestSqliteSessionStore_RouteRoundTrip(t *testing.T) {
	store := newRoutesTestStore(t)
	sessionID := newRouteSession(t, store)
	key := "telegram:123:group:-100"
	created := time.Now().Add(-time.Hour).Truncate(time.Millisecond)

	effective, err := store.SaveRoute(RouteRecord{
		RouteKey:  key,
		SessionID: sessionID,
		CreatedAt: created,
	})
	if err != nil {
		t.Fatalf("save route: %v", err)
	}
	if effective.SessionID != sessionID {
		t.Fatalf("save returned %q, want %q", effective.SessionID, sessionID)
	}

	rec, ok, err := store.LookupRoute(key)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if !ok {
		t.Fatal("lookup missed saved route")
	}
	if rec.SessionID != sessionID {
		t.Fatalf("session id = %q, want %q", rec.SessionID, sessionID)
	}
	if !rec.CreatedAt.Equal(created) {
		t.Fatalf("created_at roundtrip = %v, want %v", rec.CreatedAt, created)
	}
	// LastSeenAt 没给值时回落成 CreatedAt（而不是零值，零值会让
	// 「最近活跃」排序把它排到最末）。
	if !rec.LastSeenAt.Equal(created) {
		t.Fatalf("last_seen_at = %v, want fallback to created_at %v", rec.LastSeenAt, created)
	}

	// 重复保存不覆盖首次绑定：路由一旦确定就不该因为并发/重启改写。
	otherSession := newRouteSession(t, store)
	if _, err := store.SaveRoute(RouteRecord{RouteKey: key, SessionID: otherSession}); err != nil {
		t.Fatalf("save duplicate: %v", err)
	}
	rec, _, _ = store.LookupRoute(key)
	if rec.SessionID != sessionID {
		t.Fatalf("duplicate save overwrote session id: %q", rec.SessionID)
	}
}

func TestSqliteSessionStore_RouteConcurrentFirstCreate(t *testing.T) {
	store := newRoutesTestStore(t)
	key := "telegram:1:private:42"

	// 预建若干个会话，模拟「每个 goroutine 各自新建了一个会话」。
	const n = 8
	sessions := make([]string, n)
	for i := 0; i < n; i++ {
		sessions[i] = newRouteSession(t, store)
	}

	var wg sync.WaitGroup
	results := make([]string, n)
	errs := make([]error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start // 尽量同时开跑，最大化竞争窗口
			eff, err := store.SaveRoute(RouteRecord{RouteKey: key, SessionID: sessions[i]})
			if err != nil {
				errs[i] = err
				return
			}
			results[i] = eff.SessionID
		}(i)
	}
	close(start)
	wg.Wait()

	// 全部成功，且返回的是同一个赢家——输的一方必须知道赢家是谁，
	// 否则它会把消息提交进自己那个「没绑上的会话」。
	winner := ""
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d: %v", i, errs[i])
		}
		if winner == "" {
			winner = results[i]
			continue
		}
		if results[i] != winner {
			t.Fatalf("并发首建返回了不同会话：%q vs %q（输方会写进一个没绑定的会话）", winner, results[i])
		}
	}

	// 库里只剩一条，且就是那个赢家。
	routes, err := store.ListRoutes()
	if err != nil {
		t.Fatalf("list routes: %v", err)
	}
	if len(routes) != 1 {
		t.Fatalf("route rows = %d, want 1", len(routes))
	}
	if routes[0].SessionID != winner {
		t.Fatalf("库里的赢家 %q 与返回的 %q 不一致", routes[0].SessionID, winner)
	}
}

func TestSqliteSessionStore_RouteTouch(t *testing.T) {
	store := newRoutesTestStore(t)
	sessionID := newRouteSession(t, store)
	key := "telegram:1:group:-5"

	created := time.Now().Add(-2 * time.Hour).Truncate(time.Millisecond)
	if _, err := store.SaveRoute(RouteRecord{RouteKey: key, SessionID: sessionID, CreatedAt: created}); err != nil {
		t.Fatalf("save route: %v", err)
	}

	if err := store.TouchRoute(key); err != nil {
		t.Fatalf("touch: %v", err)
	}
	rec, _, err := store.LookupRoute(key)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if !rec.LastSeenAt.After(created) {
		t.Fatalf("last_seen_at 没被刷新：%v（应当晚于 created %v）", rec.LastSeenAt, created)
	}
	// Touch 不能动绑定本身。
	if rec.SessionID != sessionID {
		t.Fatalf("touch 改动了 session id: %q", rec.SessionID)
	}

	// 不存在的键 Touch 是空操作而非错误（适配器不必先查再刷）。
	if err := store.TouchRoute("telegram:1:group:missing"); err != nil {
		t.Fatalf("touch missing key should be a no-op, got %v", err)
	}
}

func TestSqliteSessionStore_RouteDeleteAndCascade(t *testing.T) {
	store := newRoutesTestStore(t)
	key := "telegram:1:private:9"

	// 显式解绑。
	sessionID := newRouteSession(t, store)
	if _, err := store.SaveRoute(RouteRecord{RouteKey: key, SessionID: sessionID}); err != nil {
		t.Fatalf("save route: %v", err)
	}
	if err := store.DeleteRoute(key); err != nil {
		t.Fatalf("delete route: %v", err)
	}
	if _, ok, _ := store.LookupRoute(key); ok {
		t.Fatal("route still visible after delete")
	}

	// 会话被删 → 绑定级联消失。下一条消息会新建会话，而不是写进幽灵会话。
	cascadeKey := "telegram:1:group:-7"
	cascadeSession := newRouteSession(t, store)
	if _, err := store.SaveRoute(RouteRecord{RouteKey: cascadeKey, SessionID: cascadeSession}); err != nil {
		t.Fatalf("save cascade route: %v", err)
	}
	if err := store.DeleteSession(cascadeSession); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if _, ok, err := store.LookupRoute(cascadeKey); err != nil {
		t.Fatalf("lookup after cascade: %v", err)
	} else if ok {
		t.Fatal("会话删除后绑定仍在：下一条消息会写进已删除的会话")
	}
}

func TestSqliteSessionStore_RouteRejectsIncompleteRequests(t *testing.T) {
	store := newRoutesTestStore(t)

	if _, err := store.SaveRoute(RouteRecord{SessionID: "sess_x"}); err == nil {
		t.Fatal("缺少 route_key 应当报错，否则会写出一行不可查的绑定")
	}
	if _, err := store.SaveRoute(RouteRecord{RouteKey: "telegram:1:group:-1"}); err == nil {
		t.Fatal("缺少 session_id 应当报错")
	}
	// 空键查询是「没有」而不是错误：调用方常在键算不出来时走到这里。
	if _, ok, err := store.LookupRoute(""); err != nil || ok {
		t.Fatalf("lookup empty key = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}
