package ui

import (
	"testing"

	"zcode-go/internal/core/plan"
	"zcode-go/internal/session"
)

// TestSelectPermissionModeExitsPlan 切到非计划档位必须退出计划模式，
// 否则顶部横幅与顶栏胶囊会一直残留。
func TestSelectPermissionModeExitsPlan(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.PlanCtrl = plan.NewController()

	app.selectPermissionMode("plan")
	if !app.PlanCtrl.IsInPlanMode() {
		t.Fatal("plan mode should be active after selecting plan")
	}

	app.selectPermissionMode("yolo")
	if app.PlanCtrl.IsInPlanMode() {
		t.Error("plan mode should be off after switching to yolo")
	}
	if app.PermissionMode != "yolo" {
		t.Errorf("permission mode = %q, want yolo", app.PermissionMode)
	}
}

// TestSessionSwitchResetsPlanState 计划状态是会话级的：
// 切到另一个会话时必须清掉，不能把上一个会话的方案横幅带过去。
func TestSessionSwitchResetsPlanState(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.PlanCtrl = plan.NewController()
	app.selectPermissionMode("plan")
	app.PlanExpanded = true

	app.mu.Lock()
	app.activateSessionLocked(&session.Session{ID: "sess_other", WorkspacePath: "."}, false)
	app.mu.Unlock()

	if app.PlanCtrl.IsInPlanMode() {
		t.Error("plan mode leaked into another session")
	}
	if app.PermissionMode != "yolo" {
		t.Errorf("permission mode = %q, want fallback yolo", app.PermissionMode)
	}
	if app.PlanExpanded {
		t.Error("PlanExpanded should reset when switching sessions")
	}
}
