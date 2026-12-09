package ui

import (
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
)

// 项目级执行偏好（模型 + 档位）的读写。
//
// 归属约定：偏好挂在项目实体上（projects.json 的 execution 段），
// 而不是挂在会话或全局配置上。这样：
//   - 同一项目下新建任务自动继承上次选的模型与档位，不用每次重选；
//   - 不同项目互不影响（各自一套偏好）；
//   - 未归类任务（不属于任何项目）继续沿用全局 config.selection / permission.mode。
//
// 写入口是 rememberProjectExecutionLocked / recordProjectExecutionForCurrentContext，
// 读入口是 applyProjectExecutionLocked。

// applyProjectExecutionLocked 把项目偏好投影到界面字段（调用方需持有 app.mu）。
//
// 返回值是需要在**解锁之后**执行的宿主回调：UI 层持有锁时回调宿主可能反向拿锁
// 造成死锁，因此这里只收集、不执行，由调用方在临界区外统一派发。
//
// 项目没有 execution 段时**回落到全局配置**，而不是「保留当前值」：
// 后者在切换项目时会泄漏上一个项目的档位（A 项目选了 yolo，切到从没配置过的 B
// 项目仍然是 yolo，用户以为 B 用的是全局默认）。
func (app *ChatApp) applyProjectExecutionLocked(projectID string) []func() {
	var exec *ProjectExecution
	if projectID != "" {
		if p := app.findProjectLocked(projectID); p != nil {
			exec = p.Execution
		}
	}

	// 全局基线：项目没有偏好时用它兜底。
	globalMode, globalPlan := app.globalPermissionBaseline()
	if exec == nil {
		return app.applyExecutionBaselineLocked(globalMode, globalPlan)
	}

	var after func()
	mode := globalMode
	if exec.PermissionMode != "" {
		mode = exec.PermissionMode
	}
	plan := globalPlan
	if exec.PlanEnabled != nil {
		plan = *exec.PlanEnabled
	}

	// 档位：只有与当前值不同才切换，避免每次新建任务都触发一次写盘与回调。
	mode = normalizePermissionMode(mode)
	if mode != app.PermissionMode {
		app.PermissionMode = mode
		if onChanged := app.OnPermissionModeChanged; onChanged != nil {
			after = chain(after, func() { onChanged(mode) })
		}
	}
	// 计划开关：同上，只在变化时切换运行态与回调。
	if plan != app.PlanEnabled {
		app.PlanEnabled = plan
		app.applyPlanRuntimeLocked(plan)
		if onChanged := app.OnPlanEnabledChanged; onChanged != nil {
			after = chain(after, func() { onChanged(plan) })
		}
	}

	// 模型：用配置目录把 providerID/modelID 解析成展示名与上下文信息。
	// 模型可能已被用户在设置页关闭或删除，此时跳过，保留当前选择。
	if exec.ProviderID == "" || exec.ModelID == "" {
		return collect(after)
	}
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return collect(after)
	}
	provider, ok := cfg.FindProvider(exec.ProviderID)
	if !ok || provider.Disabled {
		return collect(after)
	}
	if _, found := provider.ModelByID(exec.ModelID); !found {
		return collect(after)
	}
	model, _ := provider.ModelByID(exec.ModelID)
	reasoning := config.ClampReasoningLevel(model.ReasoningLevels, exec.ReasoningLevel)
	app.applySelectionToState(cfg, exec.ProviderID, exec.ModelID, reasoning)
	return collect(after)
}

// globalPermissionBaseline 读取全局档位与计划开关作为项目偏好的兜底值
// （调用方需持有 app.mu）。
func (app *ChatApp) globalPermissionBaseline() (string, bool) {
	mode := config.DefaultPermissionMode
	plan := config.DefaultPlanEnabled
	if cfg, err := config.LoadConfig(); err == nil && cfg != nil {
		mode = normalizePermissionMode(cfg.Permission.Mode)
		plan = cfg.Permission.PlanModeEnabled()
	}
	return mode, plan
}

// applyExecutionBaselineLocked 把（回落到全局的）档位与计划开关投影到界面，
// 返回需要在解锁后派发的宿主回调。
func (app *ChatApp) applyExecutionBaselineLocked(mode string, plan bool) []func() {
	var after func()
	if mode != app.PermissionMode {
		app.PermissionMode = mode
		if onChanged := app.OnPermissionModeChanged; onChanged != nil {
			after = chain(after, func() { onChanged(mode) })
		}
	}
	if plan != app.PlanEnabled {
		app.PlanEnabled = plan
		app.applyPlanRuntimeLocked(plan)
		if onChanged := app.OnPlanEnabledChanged; onChanged != nil {
			after = chain(after, func() { onChanged(plan) })
		}
	}
	return collect(after)
}

// findProjectLocked 按 ID 查找项目（调用方需持有 app.mu）。
func (app *ChatApp) findProjectLocked(id string) *ProjectItem {
	for _, p := range app.Projects {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// rememberProjectExecutionLocked 把当前模型与档位记到项目实体并写盘
// （调用方需持有 app.mu）。
//
// 只在确实属于某个项目时记录：未归类任务没有项目可挂，写全局配置由
// ApplyModelSelection / selectPermissionMode 自己负责。
// 写盘在后台进行，不阻塞输入区的档位切换与模型切换。
func (app *ChatApp) rememberProjectExecutionLocked(projectID string) {
	if projectID == "" {
		return
	}
	p := app.findProjectLocked(projectID)
	if p == nil {
		return
	}

	next := ProjectExecution{
		ProviderID:     app.currentProviderIDLocked(),
		ModelID:        app.CurrentModel,
		ReasoningLevel: app.currentReasoningLevelLocked(),
		PermissionMode: app.PermissionMode,
		PlanEnabled:    planPtr(app.PlanEnabled),
	}
	// 与既有值相同则不写盘：切档位/切模型会高频触发，避免无意义的磁盘写。
	if p.Execution != nil &&
		p.Execution.ProviderID == next.ProviderID &&
		p.Execution.ModelID == next.ModelID &&
		p.Execution.ReasoningLevel == next.ReasoningLevel &&
		p.Execution.PermissionMode == next.PermissionMode &&
		boolPtrEqual(p.Execution.PlanEnabled, next.PlanEnabled) {
		return
	}
	p.Execution = &next

	projects := append([]*ProjectItem(nil), app.Projects...)
	// 走统一入口：写入会被登记到 projectsWriteWG，测试与退出路径可等待，
	// 不会在临时目录被删之后才落盘。
	SaveProjectsAsync(projects)
}

// recordProjectExecutionForCurrentContext 按当前上下文（打开会话或草稿）的项目归属
// 记录偏好。自己加锁，供事件处理函数在锁外用。
func (app *ChatApp) recordProjectExecutionForCurrentContext() {
	app.mu.Lock()
	projectID := app.currentProjectIDLocked()
	app.rememberProjectExecutionLocked(projectID)
	app.mu.Unlock()
}

// currentProjectIDLocked 返回当前上下文的项目归属（调用方需持有 app.mu）。
func (app *ChatApp) currentProjectIDLocked() string {
	if app.Draft || app.CurrentSession == nil {
		return app.DraftProjectID
	}
	return app.CurrentSession.ProjectID
}

// currentProviderIDLocked 返回当前选中模型所属的供应商 ID（调用方需持有 app.mu）。
// 直接取界面投影字段，与 applySelectionToState 的写入同源。
func (app *ChatApp) currentProviderIDLocked() string {
	return app.CurrentProviderID
}

// currentReasoningLevelLocked 把界面上的思考档位展示名还原成配置里的档位值。
func (app *ChatApp) currentReasoningLevelLocked() string {
	for _, level := range app.CurrentReasoningLevels {
		if ReasoningLevelLabel(level) == app.ThoughtLevel {
			return level
		}
	}
	return ""
}

// chain 把回调串成单个 func，便于在锁外一次性派发。
func chain(prev, next func()) func() {
	if prev == nil {
		return next
	}
	return func() {
		prev()
		next()
	}
}

// collect 把可选回调包成切片。
func collect(fn func()) []func() {
	if fn == nil {
		return nil
	}
	return []func(){fn}
}

// planPtr 把 bool 包成指针，用于项目偏好里的 PlanEnabled 字段。
func planPtr(v bool) *bool { return &v }

// boolPtrEqual 比较两个可选布尔是否相等（nil 与 nil 相等）。
func boolPtrEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// applySessionExecutionLocked 恢复会话专属的执行偏好（模型/模式/计划开关）。
// 调用方需持有 app.mu，返回需要在解锁后调用的回调列表。
//
// 优先级：会话专属配置 > 所在项目偏好 > 全局基线。
// 这保证了每个会话是完全独立的，切换会话时既不丢失该会话上次的配置，也不会把配置带到别的会话中。
func (app *ChatApp) applySessionExecutionLocked(sess *session.Session) []func() {
	if sess == nil {
		return nil
	}

	var after func()

	// 1. 档位模式：会话有则用会话的，否则回落到项目/全局
	targetMode := ""
	if sess.PermissionMode != "" {
		targetMode = normalizePermissionMode(sess.PermissionMode)
	}
	// 2. 计划开关：会话有则用会话的，否则回落
	var targetPlan *bool
	if sess.PlanEnabled != nil {
		targetPlan = sess.PlanEnabled
	}

	// 3. 模型选择：会话有则用会话的，否则回落
	targetProvider := sess.ProviderID
	targetModel := sess.ModelID
	targetReasoning := sess.ReasoningLevel

	// 如果缺少任意项，从项目偏好或全局基线补齐
	var projectExec *ProjectExecution
	if sess.ProjectID != "" {
		if p := app.findProjectLocked(sess.ProjectID); p != nil {
			projectExec = p.Execution
		}
	}
	globalMode, globalPlan := app.globalPermissionBaseline()

	if targetMode == "" {
		if projectExec != nil && projectExec.PermissionMode != "" {
			targetMode = normalizePermissionMode(projectExec.PermissionMode)
		} else {
			targetMode = globalMode
		}
	}
	if targetPlan == nil {
		if projectExec != nil && projectExec.PlanEnabled != nil {
			targetPlan = projectExec.PlanEnabled
		} else {
			targetPlan = &globalPlan
		}
	}

	// 应用档位
	if targetMode != app.PermissionMode {
		app.PermissionMode = targetMode
		if onChanged := app.OnPermissionModeChanged; onChanged != nil {
			after = chain(after, func() { onChanged(targetMode) })
		}
	}
	// 无论界面展示是否变化，切到会话时都必须向运行时同步该会话的生效模式
	if onSessionChanged := app.OnSessionPermissionModeChanged; onSessionChanged != nil && sess.ID != "" {
		sid := sess.ID
		tm := targetMode
		after = chain(after, func() { onSessionChanged(sid, tm) })
	}
	// 应用计划开关
	planVal := *targetPlan
	if planVal != app.PlanEnabled {
		app.PlanEnabled = planVal
		app.applyPlanRuntimeLocked(planVal)
		if onChanged := app.OnPlanEnabledChanged; onChanged != nil {
			after = chain(after, func() { onChanged(planVal) })
		}
	}

	// 应用模型
	if targetProvider == "" || targetModel == "" {
		if projectExec != nil && projectExec.ProviderID != "" && projectExec.ModelID != "" {
			targetProvider = projectExec.ProviderID
			targetModel = projectExec.ModelID
			targetReasoning = projectExec.ReasoningLevel
		}
	}

	if targetProvider != "" && targetModel != "" {
		cfg, err := config.LoadConfig()
		if err == nil && cfg != nil {
			if provider, ok := cfg.FindProvider(targetProvider); ok && !provider.Disabled {
				if model, found := provider.ModelByID(targetModel); found {
					targetReasoning = config.ClampReasoningLevel(model.ReasoningLevels, targetReasoning)
					app.applySelectionToState(cfg, targetProvider, targetModel, targetReasoning)
					cfg.Selection = config.Selection{
						ProviderID:     targetProvider,
						ModelID:        targetModel,
						ReasoningLevel: targetReasoning,
					}
					if resolved, ok := cfg.ResolveSelection(); ok {
						cfg.Model = resolved
					}
					if app.ModelClientFactory != nil {
						client := app.ModelClientFactory(cfg.Model)
						if app.Runner != nil {
							app.Runner.SetModel(client)
							app.Runner.SetModelInfo(targetProvider, targetModel)
							SetModelFingerprint(app.Runner, cfg.Model)
							SetModelFollowsGlobal(app.Runner, false)
							SetModelReasoningLevel(app.Runner, cfg.Selection.ReasoningLevel)
							agentsession.SetBudgetForModel(app.Runner, cfg, cfg.Model)
						}
						if sess != nil && sess.ID != "" {
							sessRunner := app.runnerFor(sess.ID, sessionWorkspacePath(sess))
							if sessRunner != nil && sessRunner != app.Runner {
								sessRunner.SetModel(client)
								sessRunner.SetModelInfo(targetProvider, targetModel)
								SetModelFingerprint(sessRunner, cfg.Model)
								SetModelFollowsGlobal(sessRunner, false)
								SetModelReasoningLevel(sessRunner, cfg.Selection.ReasoningLevel)
								agentsession.SetBudgetForModel(sessRunner, cfg, cfg.Model)
							}
						}
					} else {
						if app.Runner != nil {
							app.Runner.SetModelInfo(targetProvider, targetModel)
						}
						if sess != nil && sess.ID != "" {
							sessRunner := app.runnerFor(sess.ID, sessionWorkspacePath(sess))
							if sessRunner != nil && sessRunner != app.Runner {
								sessRunner.SetModelInfo(targetProvider, targetModel)
							}
						}
					}
					// 打开已有会话是「恢复该会话的模型」，不能把它的选择写成全局默认；
					// 只有草稿态（新建任务）才以当前选择作为新的全局基准。
					if app.Draft {
						if onUpdated := app.OnModelConfigUpdated; onUpdated != nil {
							resolved := cfg.Model
							after = chain(after, func() { onUpdated(resolved) })
						}
					}
				}
			}
		}
	}

	return collect(after)
}
