package ui

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件回归审批请求按 requestID 路由（多会话并行后必须如此）。
//
// 改造前 PendingPermission 是单槽：A 会话的审批卡还在等，B 会话的审批
// 一到就把它顶掉，A 的执行协程永远等不到回答（轮次挂死）。
// 现在用请求表 + requestID，回答必须带回同一个 ID。

func approvalReq(sessionID, tool string) permission.Request {
	return permission.Request{
		ToolName:  tool,
		Meta:      tools.ToolMetadata{Name: tool},
		SessionID: sessionID,
	}
}

// 两条审批可以同时存在，各自按 requestID 回答。
func TestConcurrentPermissionsRouteByRequestID(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.PermissionRisk = permission.RiskClassifier(func(string, json.RawMessage) permission.Risk { return permission.RiskNormal })

	type result struct {
		d   permission.Decision
		err error
	}
	chA := make(chan result, 1)
	chB := make(chan result, 1)

	go func() {
		d, err := app.AskPermission(context.Background(), approvalReq("sess_a", "bash"))
		chA <- result{d, err}
	}()
	go func() {
		d, err := app.AskPermission(context.Background(), approvalReq("sess_b", "write"))
		chB <- result{d, err}
	}()

	// 等两条都登记完（顺序不定，因此轮询请求表长度）。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		n := len(app.PendingPermissions)
		app.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	app.mu.Lock()
	if len(app.PendingPermissions) != 2 {
		app.mu.Unlock()
		t.Fatalf("expected 2 pending permissions, got %d", len(app.PendingPermissions))
	}
	// 收集 requestID 与它对应的会话。
	bySession := make(map[string]string)
	for id, st := range app.PendingPermissions {
		bySession[st.SessionID] = id
	}
	app.mu.Unlock()

	// 先回答 B，再回答 A：顺序颠倒也必须各归各位。
	if !app.SubmitPermissionByID(bySession["sess_b"], permission.Allow, permission.ScopeOnce, "ok", false) {
		t.Fatal("B's request should be answerable")
	}
	if !app.SubmitPermissionByID(bySession["sess_a"], permission.Deny, "", "no", false) {
		t.Fatal("A's request should be answerable")
	}

	pick := func(ch chan result, want permission.Kind, who string) {
		select {
		case r := <-ch:
			if r.err != nil {
				t.Fatalf("%s got error: %v", who, r.err)
			}
			if r.d.Kind != want {
				t.Fatalf("%s decision = %q, want %q", who, r.d.Kind, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s never received an answer", who)
		}
	}
	pick(chB, permission.Allow, "B")
	pick(chA, permission.Deny, "A")
}

// 过期/未知 requestID 被拒绝，且不会投递给「当前」的等待者。
func TestStaleRequestIDIsRejected(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.PermissionRisk = permission.RiskClassifier(func(string, json.RawMessage) permission.Risk { return permission.RiskNormal })

	done := make(chan permission.Decision, 1)
	go func() {
		d, _ := app.AskPermission(context.Background(), approvalReq("sess_a", "bash"))
		done <- d
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		n := len(app.PendingPermissions)
		app.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if app.SubmitPermissionByID("req_nonexistent", permission.Allow, permission.ScopeOnce, "x", false) {
		t.Fatal("unknown request id must be rejected")
	}

	// 真正的请求仍然可以被回答（未知 ID 没有把表清空）。
	app.mu.Lock()
	var realID string
	for id := range app.PendingPermissions {
		realID = id
	}
	app.mu.Unlock()
	if !app.SubmitPermissionByID(realID, permission.Allow, permission.ScopeOnce, "x", false) {
		t.Fatal("the real request should still be answerable after a stale attempt")
	}
	select {
	case d := <-done:
		if d.Kind != permission.Allow {
			t.Fatalf("decision = %q, want allow", d.Kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("watcher never answered")
	}
}

// 一次取消只回收自己的请求，其它会话的审批不受影响。
func TestCancelledPermissionDoesNotAffectOthers(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.PermissionRisk = permission.RiskClassifier(func(string, json.RawMessage) permission.Risk { return permission.RiskNormal })

	ctxA, cancelA := context.WithCancel(context.Background())
	go func() { _, _ = app.AskPermission(ctxA, approvalReq("sess_a", "bash")) }()
	go func() {
		_, _ = app.AskPermission(context.Background(), approvalReq("sess_b", "write"))
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		n := len(app.PendingPermissions)
		app.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancelA()
	time.Sleep(50 * time.Millisecond)

	app.mu.Lock()
	remaining := len(app.PendingPermissions)
	onlyB := true
	for _, st := range app.PendingPermissions {
		if st.SessionID != "sess_b" {
			onlyB = false
		}
	}
	app.mu.Unlock()

	if remaining != 1 || !onlyB {
		t.Fatalf("cancelling A must leave exactly B's request: n=%d onlyB=%v", remaining, onlyB)
	}
}
