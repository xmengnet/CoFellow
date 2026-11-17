package ui

// 计划模式的会话级状态清理。
//
// 修复背景：PlanController 是单例（挂在 ChatApp 上），旧实现只在 Composer 里
// EnterPlanMode，「切到别的档位」和「切换会话」都不会退出，导致：
//   - 会话顶部一直挂着「实施计划」横幅；
//   - 顶栏一直显示「计划」胶囊；
//   - 换个会话后仍然显示上一个会话的计划状态。
//
// 约定：计划模式是会话级状态。切换会话、新建任务、切到非计划档位都必须调用这里。

// resetPlanStateLocked 清理计划模式状态（调用方需持有 app.mu）。
func (app *ChatApp) resetPlanStateLocked() {
	if app.PlanCtrl != nil {
		app.PlanCtrl.LeavePlanMode()
	}
	// 档位回落到默认值：plan 是临时状态，不应跟着用户跨会话保留。
	if app.PermissionMode == "plan" {
		app.PermissionMode = "yolo"
	}
	app.PlanExpanded = false
	app.SelectedAnswers = make(map[string]string)
}

// selectPermissionMode 切换执行档位，并同步计划模式的开/关状态。
//
// 这是档位切换的唯一入口：Composer 菜单只调用它，不再各自判断 plan。
// 离开 plan 时必须显式退出 PlanController，否则会话顶部横幅会一直挂着。
func (app *ChatApp) selectPermissionMode(mode string) {
	app.PermissionMode = mode
	app.ModeMenuOpen = false
	if app.PlanCtrl == nil {
		return
	}
	if mode == "plan" {
		_ = app.PlanCtrl.EnterPlanMode()
		return
	}
	app.PlanCtrl.LeavePlanMode()
}
