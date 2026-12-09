package service

// routes_test.go：服务层路由门面的行为契约。
//
// 这里测的是**退化路径**与**并发首建的返回值语义**——持久化路径已在
// internal/session/routes_test.go 覆盖，不必重复。

import (
	"sync"
	"testing"
)

func TestService_ResolveRoute_MemoryFallback(t *testing.T) {
	var logs []string
	var logMu sync.Mutex
	svc := New(Deps{
		Logf: func(format string, args ...any) {
			logMu.Lock()
			logs = append(logs, format)
			logMu.Unlock()
		},
	})

	if svc.RouteBound() {
		t.Fatal("无 SQLite 存储时不应报告已持久化")
	}

	// 未绑定。
	if id, ok, err := svc.ResolveRoute("telegram:1:group:-1"); err != nil || ok {
		t.Fatalf("resolve unbound = (%q, %v, %v), want (\"\", false, nil)", id, ok, err)
	}

	if _, err := svc.BindRoute("telegram:1:group:-1", "sess_a"); err != nil {
		t.Fatalf("bind: %v", err)
	}
	id, ok, err := svc.ResolveRoute("telegram:1:group:-1")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if !ok || id != "sess_a" {
		t.Fatalf("resolve = (%q, %v), want (sess_a, true)", id, ok)
	}

	// 空键是「没有」而不是错误。
	if _, ok, err := svc.ResolveRoute(""); err != nil || ok {
		t.Fatalf("resolve empty = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	// 解绑。
	if err := svc.UnbindRoute("telegram:1:group:-1"); err != nil {
		t.Fatalf("unbind: %v", err)
	}
	if _, ok, _ := svc.ResolveRoute("telegram:1:group:-1"); ok {
		t.Fatal("解绑后仍能解析出会话")
	}

	// 降级日志只记一次（多条消息不能刷满日志）。
	logMu.Lock()
	n := len(logs)
	logMu.Unlock()
	if n != 1 {
		t.Fatalf("降级日志打了 %d 次，want 1（每来一条消息打一行会刷满日志）", n)
	}
}

func TestService_BindRoute_FirstBindingWins(t *testing.T) {
	svc := New(Deps{})

	first, err := svc.BindRoute("telegram:1:private:7", "sess_first")
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	second, err := svc.BindRoute("telegram:1:private:7", "sess_second")
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	if first != "sess_first" {
		t.Fatalf("首次绑定返回 %q", first)
	}
	// 关键：第二次绑定必须返回**赢家**，调用方据此提交，
	// 否则消息会进一个没绑上的会话。
	if second != "sess_first" {
		t.Fatalf("重复绑定返回 %q，want sess_first（输方必须拿到赢家会话）", second)
	}
}

func TestService_BindRoute_ConcurrentFirstCreate(t *testing.T) {
	svc := New(Deps{})

	const n = 16
	results := make([]string, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			id, err := svc.BindRoute("telegram:1:group:-9", sessionIDFor(i))
			if err != nil {
				t.Errorf("goroutine %d: %v", i, err)
				return
			}
			results[i] = id
		}(i)
	}
	close(start)
	wg.Wait()

	winner := results[0]
	for i, got := range results {
		if got != winner {
			t.Fatalf("goroutine %d 拿到 %q，与 %q 不一致：会写进没绑定的会话", i, got, winner)
		}
	}
}

func TestService_BindRoute_RejectsEmpty(t *testing.T) {
	svc := New(Deps{})
	if _, err := svc.BindRoute("", "sess_a"); err == nil {
		t.Fatal("空路由键应当报错")
	}
	if _, err := svc.BindRoute("telegram:1:group:-1", ""); err == nil {
		t.Fatal("空会话 ID 应当报错")
	}
}

func sessionIDFor(i int) string {
	return "sess_" + string(rune('a'+i))
}
