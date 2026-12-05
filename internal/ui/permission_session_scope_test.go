package ui

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/session"
)

// 本文件回归「审批卡只属于当前显示会话」。
//
// 用户报障：在 B 会话里看到了 A 会话的审批卡。旧实现的展示槽 PendingPermission
// 是全局单槽：新请求一到就指向它（不管属于哪个会话），结算后又退回到
// 「任意会话最早的一条」，于是后台会话的审批会浮在当前会话的输入框上方。
// 用户在那张卡上点「允许」，批准的其实是另一个会话的操作。
//
// 侧栏「等待确认」胶囊与系统通知仍然覆盖后台会话，所以隐藏卡片不会让
// 那一轮无声挂死。

// approvalSession 构造一条带会话归属的审批请求。
func approvalSession(sessionID, tool string) permission.Request {
	return permission.Request{ToolName: tool, SessionID: sessionID}
}

// waitPendingCount 等请求表登记到指定条数。
func waitPendingCount(t *testing.T, app *ChatApp, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		n := len(app.PendingPermissions)
		app.mu.Unlock()
		if n == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	app.mu.Lock()
	n := len(app.PendingPermissions)
	app.mu.Unlock()
	t.Fatalf("pending permissions = %d, want %d", n, want)
}

// 后台会话的审批不能出现在当前会话的输入框上方。
func TestPermissionCardHiddenForOtherSession(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_b"}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _, _ = app.AskPermission(ctx, approvalSession("sess_a", "bash")) }()
	waitPendingCount(t, app, 1)

	app.mu.Lock()
	shown := app.PendingPermission
	n := len(app.PendingPermissions)
	app.mu.Unlock()
	if shown != nil {
		t.Fatalf("A 的审批不该在 B 里展示: %+v", shown)
	}
	if n != 1 {
		t.Fatalf("后台审批仍须登记在请求表里, got %d", n)
	}

	// 渲染层同样不能画出这张卡。
	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.renderInteractionDock(c, 640)
	}, 760, 560, ui.TesterOptions{Dark: true})
	tt.Frame()
	if tt.HasText("权限确认") {
		t.Fatalf("B 的交互坞画出了 A 的审批卡: %v", tt.Texts())
	}
}

// 切到发起审批的会话，卡片必须重新出现；切走再收起。
func TestPermissionCardFollowsSessionSwitch(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_b"}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _, _ = app.AskPermission(ctx, approvalSession("sess_a", "bash")) }()
	waitPendingCount(t, app, 1)

	app.mu.Lock()
	app.activateSessionLocked(&session.Session{ID: "sess_a", WorkspacePath: t.TempDir()}, false)
	shown := app.PendingPermission
	app.mu.Unlock()
	if shown == nil || shown.SessionID != "sess_a" {
		t.Fatalf("切回 A 后应展示 A 的审批卡, got %+v", shown)
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.renderInteractionDock(c, 640)
	}, 760, 560, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("权限确认") {
		t.Fatalf("A 的审批卡应可见: %v", tt.Texts())
	}

	app.mu.Lock()
	app.activateSessionLocked(&session.Session{ID: "sess_b", WorkspacePath: t.TempDir()}, false)
	app.mu.Unlock()
	tt.Frame()
	if tt.HasText("权限确认") {
		t.Fatalf("切走后 A 的审批卡必须收起: %v", tt.Texts())
	}
}

// 当前会话自己有审批时，展示自己的；「待审批 1/N」也只数本会话。
func TestPermissionCardPrefersCurrentSession(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_b"}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _, _ = app.AskPermission(ctx, approvalSession("sess_a", "bash")) }()
	waitPendingCount(t, app, 1)
	go func() { _, _ = app.AskPermission(ctx, approvalSession("sess_b", "write")) }()
	waitPendingCount(t, app, 2)

	app.mu.Lock()
	shown := app.PendingPermission
	count := app.pendingPermissionCountLocked()
	app.mu.Unlock()
	if shown == nil || shown.SessionID != "sess_b" {
		t.Fatalf("当前会话是 B，展示的应是 B 的审批: %+v", shown)
	}
	if count != 1 {
		t.Fatalf("待审批计数只算本会话, got %d", count)
	}

	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.renderInteractionDock(c, 640)
	}, 760, 560, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("权限确认：Agent 请求执行 write") {
		t.Fatalf("应展示 B 自己的审批: %v", tt.Texts())
	}
	if tt.HasText("待审批 1 / 2") {
		t.Fatal("计数跨会话泄漏：A 的审批被算进了本会话队列")
	}
}

// 隐式「当前卡」回答绝不能投递给别的会话：点了也不能批准后台的操作。
func TestSubmitPermissionDoesNotAnswerOtherSession(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_b"}

	answered := make(chan permission.Decision, 1)
	go func() {
		d, _ := app.AskPermission(context.Background(), approvalSession("sess_a", "bash"))
		answered <- d
	}()
	waitPendingCount(t, app, 1)

	app.SubmitPermission(permission.Allow, permission.ScopeOnce, "ok", false)

	select {
	case d := <-answered:
		t.Fatalf("别的会话的审批被 SubmitPermission 回答了: %+v", d)
	case <-time.After(100 * time.Millisecond):
	}
	app.mu.Lock()
	n := len(app.PendingPermissions)
	app.mu.Unlock()
	if n != 1 {
		t.Fatalf("A 的审批必须仍在等待, got %d", n)
	}

	// 显式按 RequestID 仍可正常回答（切到 A 或远端 adapter 的路径）。
	app.mu.Lock()
	var requestID string
	for id := range app.PendingPermissions {
		requestID = id
	}
	app.mu.Unlock()
	if !app.SubmitPermissionByID(requestID, permission.Deny, "", "no", false) {
		t.Fatal("按 RequestID 应能回答")
	}
	select {
	case d := <-answered:
		if d.Kind != permission.Deny {
			t.Fatalf("decision = %q, want deny", d.Kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("回答没有送达等待者")
	}
}

// 进入草稿（新任务）后，上一个会话的审批卡不能浮在空白页上。
func TestPermissionCardHiddenInDraft(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.CurrentSession = &session.Session{ID: "sess_a"}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _, _ = app.AskPermission(ctx, approvalSession("sess_a", "bash")) }()
	waitPendingCount(t, app, 1)

	app.mu.Lock()
	app.refreshPendingPermissionLocked()
	before := app.PendingPermission
	app.mu.Unlock()
	if before == nil {
		t.Fatal("当前会话自己的审批应可见")
	}

	app.enterDraft("", "", t.TempDir())

	app.mu.Lock()
	after := app.PendingPermission
	n := len(app.PendingPermissions)
	app.mu.Unlock()
	if after != nil {
		t.Fatalf("草稿页不该展示会话审批: %+v", after)
	}
	if n != 1 {
		t.Fatalf("审批请求本身不能被丢弃, got %d", n)
	}
}
