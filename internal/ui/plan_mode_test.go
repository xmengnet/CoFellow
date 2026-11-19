package ui

import (
	"testing"

	"zcode-go/internal/config"
	"zcode-go/internal/core/plan"
	"zcode-go/internal/session"
)

// TestSelectPermissionModePersists 档位切换必须落盘、更新界面并通知宿主，
// 且重启后维持。档位现在不含 plan（计划是独立开关，见下一个用例）。
func TestSelectPermissionModePersists(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.PlanCtrl = plan.NewController()

	var notified []string
	app.OnPermissionModeChanged = func(mode string) { notified = append(notified, mode) }

	app.selectPermissionMode(config.PermissionModeYolo)
	if app.PermissionMode != config.PermissionModeYolo {
		t.Errorf("permission mode = %q, want yolo", app.PermissionMode)
	}
	if len(notified) != 1 || notified[0] != config.PermissionModeYolo {
		t.Errorf("host should be notified of the switch, got %v", notified)
	}

	// 档位是配置事实：切换后必须立即落盘，重启后维持。
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Permission.Mode != config.PermissionModeYolo {
		t.Errorf("persisted mode = %q, want yolo", cfg.Permission.Mode)
	}

	restarted := NewChatApp(nil, nil, nil, nil)
	if restarted.PermissionMode != config.PermissionModeYolo {
		t.Errorf("restarted mode = %q, want yolo from config", restarted.PermissionMode)
	}
}

// TestPlanEnabledAndModeAreIndependent 计划开关与权限档位是两个独立事实：
// 切档位不能顺手改计划开关，关计划也不能改档位。它们分别写盘、分别回调。
func TestPlanEnabledAndModeAreIndependent(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.PlanCtrl = plan.NewController()

	var modes []string
	var plans []bool
	app.OnPermissionModeChanged = func(mode string) { modes = append(modes, mode) }
	app.OnPlanEnabledChanged = func(enabled bool) { plans = append(plans, enabled) }

	// 默认计划开启（等价于旧版 plan 档位的首轮体验）。
	app.setPlanEnabled(true)
	if !app.PlanCtrl.IsInPlanMode() {
		t.Fatal("plan controller should enter plan mode when enabled")
	}

	// 切档位：计划态保持，档位回调触发，计划回调不触发。
	app.selectPermissionMode(config.PermissionModeBuild)
	if !app.PlanCtrl.IsInPlanMode() {
		t.Error("switching the permission mode must not turn plan mode off")
	}
	if app.PermissionMode != config.PermissionModeBuild {
		t.Errorf("mode = %q, want build", app.PermissionMode)
	}
	if len(modes) != 1 || len(plans) != 1 {
		t.Errorf("expected exactly one mode callback and one plan callback, got modes=%v plans=%v", modes, plans)
	}

	// 关计划：档位保持，计划态退出，计划回调触发。
	app.setPlanEnabled(false)
	if app.PlanCtrl.IsInPlanMode() {
		t.Error("plan mode should be off after setPlanEnabled(false)")
	}
	if app.PermissionMode != config.PermissionModeBuild {
		t.Errorf("turning plan off must not change the mode, got %q", app.PermissionMode)
	}
	if len(modes) != 1 || len(plans) != 2 {
		t.Errorf("expected mode callback unchanged and a second plan callback, got modes=%v plans=%v", modes, plans)
	}

	// 两者分别落盘。
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Permission.Mode != config.PermissionModeBuild {
		t.Errorf("persisted mode = %q, want build", cfg.Permission.Mode)
	}
	if cfg.Permission.PlanModeEnabled() {
		t.Error("persisted planEnabled should be false")
	}
}

// TestSessionSwitchResetsPlanState 计划运行态是会话级的：
// 切到另一个会话时必须清掉，不能把上一个会话的方案卡片带过去。
// 档位与计划开关都是配置事实，不随会话切换重置。
func TestSessionSwitchResetsPlanState(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.PlanCtrl = plan.NewController()
	app.PermissionMode = config.PermissionModeBuild
	app.PlanEnabled = true
	app.PlanExpanded = true
	app.PlanCtrl.EnterPlanMode()

	app.mu.Lock()
	app.activateSessionLocked(&session.Session{ID: "sess_other", WorkspacePath: "."}, false)
	app.mu.Unlock()

	if app.PlanCtrl.IsInPlanMode() {
		t.Error("plan mode leaked into another session")
	}
	if app.PermissionMode != config.PermissionModeBuild {
		t.Errorf("permission mode = %q, 档位是配置事实，切会话不应重置", app.PermissionMode)
	}
	if !app.PlanEnabled {
		t.Error("planEnabled is a config fact and must not reset on session switch")
	}
	if app.PlanExpanded {
		t.Error("PlanExpanded should reset when switching sessions")
	}
}

// TestYoloRequiresConfirmation 切到完全访问前必须二次确认：
// 直接调用 requestSwitchMode 不应立即落值，而是打开确认弹窗。
func TestYoloRequiresConfirmation(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.PermissionMode = config.PermissionModeBuild

	app.requestSwitchMode(config.PermissionModeYolo)

	if !app.YoloConfirmOpen {
		t.Fatal("switching to yolo should open the confirmation modal")
	}
	if app.PermissionMode != config.PermissionModeBuild {
		t.Errorf("mode changed before confirmation: %q", app.PermissionMode)
	}
}

// TestNonYoloSwitchSkipsConfirmation 其它档位不走确认，直接落值。
func TestNonYoloSwitchSkipsConfirmation(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.PermissionMode = config.PermissionModeBuild

	app.requestSwitchMode(config.PermissionModeGuarded)

	if app.YoloConfirmOpen {
		t.Fatal("guarded must not require yolo confirmation")
	}
	if app.PermissionMode != config.PermissionModeGuarded {
		t.Errorf("mode = %q, want guarded", app.PermissionMode)
	}
}

// TestApplyInitialPlanStateSyncsController 构造期 PlanCtrl 尚未注入，
// syncPermissionModeFromConfig 无法进入计划态；注入后必须补一次，
// 否则界面显示计划模式而控制器停在 none。
func TestApplyInitialPlanStateSyncsController(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.PlanEnabled = true

	app.PlanCtrl = plan.NewController()
	if app.PlanCtrl.IsInPlanMode() {
		t.Fatal("controller should start outside plan mode")
	}

	app.ApplyInitialPlanState()

	if !app.PlanCtrl.IsInPlanMode() {
		t.Fatal("ApplyInitialPlanState should sync the controller with PlanEnabled")
	}
}
