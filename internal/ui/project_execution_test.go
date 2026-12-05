package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/plan"

	"github.com/egoist/mygo/ui"
)

// newProjectExecutionApp 构造一个带临时数据目录、已登记项目的 App。
func newProjectExecutionApp(t *testing.T, projectID string) *ChatApp {
	t.Helper()
	useTempAppHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.AddProject(&ProjectItem{ID: projectID, Name: projectID, Path: t.TempDir()})
	return app
}

// 项目内新建任务必须继承该项目上次选的档位；没有记录的项目回落到全局配置。
//
// 回归背景（两段）：
//  1. 档位/模型原本只有全局一份，在 A 项目选了「完全访问」后切到 B 项目新建任务
//     会沿用 A 的档位，用户需要每次重选 —— 引入项目偏好解决；
//  2. 但偏好读取最初写成「项目没有记录就保留当前值」，切到从未配置过的 B 项目时
//     会继承上一个项目的档位（档位泄漏）。现在没有记录必须回落到全局配置。
func TestNewTaskInProjectInheritsPermissionMode(t *testing.T) {
	app := newProjectExecutionApp(t, "alpha")

	// 在项目内把档位切到完全访问：selectPermissionMode 会写全局配置并记到项目偏好。
	app.NewTaskWithProject("alpha", "alpha", "")
	app.selectPermissionMode(config.PermissionModeYolo)
	if app.PermissionMode != config.PermissionModeYolo {
		t.Fatalf("mode = %q, want yolo", app.PermissionMode)
	}
	p := app.findProjectLocked("alpha")
	if p == nil || p.Execution == nil || p.Execution.PermissionMode != config.PermissionModeYolo {
		t.Fatalf("project execution not recorded: %+v", p.Execution)
	}

	// 未记录偏好的另一个项目：回落到全局配置，不被 alpha 的项目偏好污染。
	app.AddProject(&ProjectItem{ID: "beta", Name: "beta", Path: t.TempDir()})
	setPersistedPermission(t, config.PermissionModeBuild, nil)
	app.NewTaskWithProject("beta", "beta", "")
	if app.PermissionMode != config.PermissionModeBuild {
		t.Fatalf("beta 无项目偏好时应回落到全局 build，got %q", app.PermissionMode)
	}

	// 回到 alpha 新建任务：继承 alpha 记录过的 yolo。
	app.NewTaskWithProject("alpha", "alpha", "")
	if app.PermissionMode != config.PermissionModeYolo {
		t.Fatalf("alpha 新建任务应继承 yolo，got %q", app.PermissionMode)
	}
}

// 未归类任务（不属于任何项目）不写项目偏好，也不受项目偏好影响：
// 它始终使用全局配置的档位与计划开关。
func TestUngroupedTaskKeepsGlobalExecution(t *testing.T) {
	app := newProjectExecutionApp(t, "alpha")
	app.NewTaskWithProject("alpha", "alpha", "")
	app.selectPermissionMode(config.PermissionModeYolo)

	// 把全局配置改成 guarded：未归类任务必须跟随全局，而不是沿用 alpha 的 yolo。
	setPersistedPermission(t, config.PermissionModeGuarded, nil)

	app.enterDraft("", "", ".")
	if app.PermissionMode != config.PermissionModeGuarded {
		t.Fatalf("未归类任务应使用全局档位 guarded，got %q", app.PermissionMode)
	}
}

// 项目偏好同时记录计划开关，且与档位独立继承。
func TestProjectExecutionInheritsPlanEnabled(t *testing.T) {
	app := newProjectExecutionApp(t, "alpha")
	app.PlanCtrl = plan.NewController()

	app.NewTaskWithProject("alpha", "alpha", "")
	app.setPlanEnabled(false)
	if p := app.findProjectLocked("alpha"); p == nil || p.Execution == nil ||
		p.Execution.PlanEnabled == nil || *p.Execution.PlanEnabled {
		t.Fatalf("project plan preference not recorded: %+v", p)
	}

	// 切到没有记录的项目：回落到全局（默认开启）。
	setPersistedPermission(t, config.PermissionModeBuild, boolPtrTest(true))
	app.AddProject(&ProjectItem{ID: "beta", Name: "beta", Path: t.TempDir()})
	app.NewTaskWithProject("beta", "beta", "")
	if !app.PlanEnabled {
		t.Fatalf("beta 无项目偏好时应回落到全局 planEnabled=true")
	}

	// 回到 alpha：继承它记录的 planEnabled=false。
	app.NewTaskWithProject("alpha", "alpha", "")
	if app.PlanEnabled {
		t.Fatalf("alpha 新建任务应继承 planEnabled=false")
	}
}

// setPersistedPermission 直接改磁盘配置里的档位/计划开关，作为「全局基线」。
func setPersistedPermission(t *testing.T, mode string, plan *bool) {
	t.Helper()
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		cfg = config.DefaultConfig()
	}
	if mode != "" {
		cfg.Permission.Mode = mode
	}
	if plan != nil {
		cfg.Permission.PlanEnabled = plan
	}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
}

// boolPtrTest 返回 bool 的指针，用于构造计划开关。
func boolPtrTest(v bool) *bool { return &v }

// 项目偏好持久化：写盘后重新读盘仍能取到。
func TestProjectExecutionPersists(t *testing.T) {
	app := newProjectExecutionApp(t, "alpha")
	app.NewTaskWithProject("alpha", "alpha", "")
	app.selectPermissionMode(config.PermissionModeBuild)

	if err := SaveProjects(app.Projects); err != nil {
		t.Fatalf("SaveProjects: %v", err)
	}
	loaded := LoadProjects()
	if len(loaded) != 1 || loaded[0].Execution == nil {
		t.Fatalf("execution not persisted: %+v", loaded)
	}
	if loaded[0].Execution.PermissionMode != config.PermissionModeBuild {
		t.Fatalf("persisted mode = %q, want build", loaded[0].Execution.PermissionMode)
	}
}

// 计划卡片只在有方案正文或待审批时渲染：空方案态不再输出那句占位文案。
func TestPlanCardHiddenWhilePlanIsEmpty(t *testing.T) {
	app := newProjectExecutionApp(t, "alpha")
	app.PlanCtrl = plan.NewController()
	app.enterDraft("", "", ".")

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	for _, gone := range []string{"实施计划", "正在探索代码并制定方案"} {
		if _, ok := tt.Find(gone); ok {
			t.Errorf("empty plan state should not render %q", gone)
		}
	}

	// 产出方案正文后应出现卡片（ExitPlanMode 要求先进入计划模式）。
	if err := app.PlanCtrl.EnterPlanMode(); err != nil {
		t.Fatalf("EnterPlanMode: %v", err)
	}
	if err := app.PlanCtrl.ExitPlanMode("# 方案\n1. 改 A\n2. 跑测试", nil); err != nil {
		t.Fatalf("ExitPlanMode: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("实施计划"); !ok {
		t.Error("plan card should render once plan content exists")
	}
}
