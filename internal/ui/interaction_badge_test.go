package ui

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/session"
)

// TestSidebarShowsAwaitingBadge 验证侧栏任务行在「有提问待作答」时显示「等待确认」，
// 且不影响同一列表里的其它任务。
func TestSidebarShowsAwaitingBadge(t *testing.T) {
	dir := t.TempDir()
	prevHome := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	waiting, _ := store.CreateSession(".", "等待作答的任务")
	_, _ = store.CreateSession(".", "普通任务")

	app := NewChatApp(nil, store, nil, nil)
	// 先切到等待会话再挂提问：SelectSession 会调用 LeavePlanMode 解除旧会话的
	// 阻塞等待（多会话并行下这是刻意的），在切会话前挂的提问会被取消。
	app.SelectSession(waiting.ID)
	app.PlanCtrl = plan.NewController()

	tt := ui.NewTesterWith(app.View, 1100, 760, ui.TesterOptions{Dark: true})
	tt.Frame()
	if tt.HasText("等待确认") {
		t.Fatalf("no pending interaction yet, texts=%v", tt.Texts())
	}

	// 让「等待作答的任务」真的挂起一个提问（阻塞在协程里，事件登记完成后即可见）。
	ctrl := plan.NewController()
	app.PlanCtrl = ctrl
	go func() {
		_, _ = ctrl.AskQuestions(context.Background(), []plan.Question{{
			Question: "选哪个方向？",
			Options:  []plan.QuestionOption{{Label: "左"}, {Label: "右"}},
		}})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(ctrl.GetPendingQuestions()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if len(ctrl.GetPendingQuestions()) == 0 {
		t.Fatal("question was never registered")
	}

	tt.Frame()
	if _, ok := tt.Find("等待作答的任务"); !ok {
		t.Fatalf("waiting task missing from sidebar, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("等待确认"); !ok {
		t.Fatalf("sidebar should show the awaiting badge, texts=%v", tt.Texts())
	}
	// 胶囊只属于有待办的那一行：另一条任务仍是普通相对时间，不出现第二个胶囊。
	badges := 0
	for _, txt := range tt.Texts() {
		if txt == "等待确认" {
			badges++
		}
	}
	if badges != 1 {
		t.Fatalf("exactly one row should show the awaiting badge, got %d", badges)
	}
	if !tt.HasText("普通任务") {
		t.Fatalf("other tasks must stay listed, texts=%v", tt.Texts())
	}
}

// TestAwaitingSessionsFromPermissionBroker 验证权限审批也会点亮「等待确认」。
func TestAwaitingSessionsFromPermissionBroker(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = app.AskPermission(ctx, permission.Request{ToolName: "bash", SessionID: "sess-perm"})
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		n := len(app.PendingPermissions)
		app.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	set := app.refreshAwaitingInteractions()
	if !set["sess-perm"] {
		t.Fatalf("pending permission should mark the session awaiting, got %+v", set)
	}
}
