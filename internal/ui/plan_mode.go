package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 权限档位与计划模式的状态管理与写入。
//
// 这两个是**独立事实**（规则见 docs/config/settings-spec.md §7）：
//   - 档位（permission.mode）：决定工具的允许/询问/拒绝，取值 build/guarded/yolo/edit；
//   - 计划开关（permission.planEnabled）：只表示「下一个任务是否从计划开始」。
//
// 旧实现把 plan 当成四选一档位之一，导致 ApprovePlan 之后权限服务的 mode 仍是 plan，
// permission.Check 里的 `mode == ModePlan` 闸门继续拒绝非只读工具——方案批准后用户
// 依然写不了文件。拆分后闸门只由 plan.Controller 的运行态驱动，见 permission.Check。
//
// 会话级状态清理：PlanController 是单例（挂在 ChatApp 上）。切会话、新建任务、
// 关闭计划开关都必须退出运行态，否则会话顶部一直挂着计划卡片。
// 但**档位与 planEnabled 都是配置事实，切会话不重置它们**。

// resetPlanStateLocked 清理计划模式的界面运行态（调用方需持有 app.mu）。
//
// 多会话注册表（PlanReg != nil）下各会话持有独立 PlanController，切会话只重置 UI 投影，
// 不能调 LeavePlanMode 误杀原会话仍在后台挂起的审批或提问。
// 仅在无注册表的单例兼容路径（PlanReg == nil）下才复位全局 PlanCtrl。
func (app *ChatApp) resetPlanStateLocked() {
	if app.PlanReg == nil && app.PlanCtrl != nil {
		app.PlanCtrl.LeavePlanMode()
	}
	app.PlanExpanded = false
	app.PlanFeedbackText = ""
	app.PlanFeedbackRequestID = ""
	app.resetQuestionAnswers()
	app.QuestionFlow = QuestionFlowState{}
}

// QuestionFlowState 是澄清提问的纯 UI 进度：同一批问题共享 RequestID，
// Index 指向当前展示的题目。底层 ask.Controller 仍一次等待、一次提交；
// 这里只负责把多题拆成一页一题，避免所有问题同时铺开。
type QuestionFlowState struct {
	RequestID string
	Index     int
}

// prepareQuestionFlow 在渲染前对齐当前提问批次并夹取题号。
//
// 规则：
//   - 没有待答问题：清空进度，但不改写 SelectedAnswers（提交路径需要先读后清）；
//   - RequestID 变化：题号归零并清空上一批答案，防止旧进度污染新提问；
//   - 同一批次：保留题号和已选答案，只把越界题号夹回合法范围。
func (app *ChatApp) prepareQuestionFlow(requestID string, questions []plan.Question) []plan.Question {
	if len(questions) == 0 {
		app.QuestionFlow = QuestionFlowState{}
		return nil
	}
	if app.QuestionFlow.RequestID != requestID {
		app.QuestionFlow = QuestionFlowState{RequestID: requestID, Index: 0}
		app.resetQuestionAnswers()
	}
	if app.QuestionFlow.Index < 0 {
		app.QuestionFlow.Index = 0
	}
	if app.QuestionFlow.Index >= len(questions) {
		app.QuestionFlow.Index = len(questions) - 1
	}
	return questions
}

// resetQuestionAnswers 清空一批提问的全部作答（选项 + 手输 + 输入缓冲）。
// 提交、忽略与换批都走这里，避免三处各清一半导致下一批复用上一批的答案。
func (app *ChatApp) resetQuestionAnswers() {
	app.SelectedAnswers = make(map[string]string)
	app.QuestionCustomAnswers = make(map[string]string)
	app.QuestionCustomText = ""
	app.QuestionCustomFor = ""
}

// clearQuestionCustomLocked 丢掉某题的手输答案。调用方是单选题的「点选项」路径：
// 原版同题内选项与手输互斥，选了选项就要把输入框一起清掉。
func (app *ChatApp) clearQuestionCustomLocked(question string) {
	if app.QuestionCustomAnswers != nil {
		delete(app.QuestionCustomAnswers, question)
	}
	app.QuestionCustomText = ""
	app.QuestionCustomFor = ""
}

// applyQuestionCustomChange 记录某题的手输答案，并在单选题里让它与选项互斥。
//
// 互斥规则来自原版 ElicitationDialog：单选题的选项与自定义输入是同一个「值」的
// 两种来源，输入了就清掉选项；多选题则允许两者并存（会以 ", " 拼接提交）。
func (app *ChatApp) applyQuestionCustomChange(question, text string, multiSelect bool) {
	if app.QuestionCustomAnswers == nil {
		app.QuestionCustomAnswers = make(map[string]string)
	}
	// 原样保存（含中间态的空格），只在完全清空时删除：组件每帧用
	// 「绑定缓冲 vs 已存答案」判断是否有变化，若把 " " 规范成空串，
	// 用户敲空格时会每帧都回报一次相同的变化。
	if text == "" {
		delete(app.QuestionCustomAnswers, question)
	} else {
		app.QuestionCustomAnswers[question] = text
	}
	if strings.TrimSpace(text) == "" || multiSelect || app.SelectedAnswers == nil {
		return
	}
	delete(app.SelectedAnswers, question)
}

// syncQuestionCustomBuffer 在换题/换批时把输入缓冲同步成该题已存的手输答案。
//
// 输入框绑定的是同一个字符串（它把指针存在 editor 上跨帧写入），所以必须在
// 归属变化时显式改写它，否则上一题的手输内容会跟着翻页残留、也不会有回填。
func (app *ChatApp) syncQuestionCustomBuffer(requestID string, questions []plan.Question) {
	if len(questions) == 0 {
		return
	}
	index := app.QuestionFlow.Index
	if index < 0 {
		index = 0
	}
	if index >= len(questions) {
		index = len(questions) - 1
	}
	key := requestID + "\x00" + questions[index].Question
	if app.QuestionCustomFor == key {
		return
	}
	app.QuestionCustomFor = key
	app.QuestionCustomText = ""
	if app.QuestionCustomAnswers != nil {
		app.QuestionCustomText = app.QuestionCustomAnswers[questions[index].Question]
	}
}

// composeQuestionAnswers 把选项与手输答案合并成提交给内核的 map（题面 → 答案）。
//
// 两者都存在时用 ", " 连接（多选会自然形成一列答案）；完全没有作答的题目省略，
// 让模型看到的是「用户只答了哪几题」而不是一串空字符串。
func composeQuestionAnswers(questions []plan.Question, selected, custom map[string]string) map[string]string {
	out := make(map[string]string, len(questions))
	for _, q := range questions {
		parts := make([]string, 0, 2)
		if v := strings.TrimSpace(selected[q.Question]); v != "" {
			parts = append(parts, v)
		}
		if v := strings.TrimSpace(custom[q.Question]); v != "" {
			parts = append(parts, v)
		}
		if len(parts) > 0 {
			out[q.Question] = strings.Join(parts, ", ")
		}
	}
	return out
}

// normalizePermissionMode 把任意输入收敛为合法档位，空值/未知值回落到配置默认。
// 历史值 plan 不属于合法档位，同样回落到默认（迁移由 config.Normalize 负责）。
func normalizePermissionMode(mode string) string {
	switch mode {
	case config.PermissionModeYolo, config.PermissionModeGuarded,
		config.PermissionModeBuild, config.PermissionModeEdit:
		return mode
	default:
		return config.DefaultPermissionMode
	}
}

// syncPermissionModeFromConfig 从磁盘配置读取档位、计划开关与记忆开关，投影到界面。
// 启动时调用一次；读盘失败时用配置默认值，保证界面与运行时口径一致。
//
// 计划运行态不在这里进入：PlanCtrl 由宿主在构造之后才注入（见 cmd/app/main.go），
// 构造期 app.PlanCtrl 还是 nil。运行态由宿主注入后调用 ApplyInitialPlanState 补上。
func (app *ChatApp) syncPermissionModeFromConfig() {
	mode := config.DefaultPermissionMode
	planEnabled := config.DefaultPlanEnabled
	memoryEnabled := true
	// 通知偏好同样只来自磁盘；LoadConfig 失败时按默认全开（与 Normalize 同口径）。
	notifications := notificationDraftFromConfig(config.DefaultConfig())
	closeAction := config.CloseActionUnset
	if cfg, err := config.LoadConfig(); err == nil && cfg != nil {
		mode = normalizePermissionMode(cfg.Permission.Mode)
		planEnabled = cfg.Permission.PlanModeEnabled()
		memoryEnabled = cfg.MemoryEnabled()
		notifications = notificationDraftFromConfig(cfg)
		// 关闭行为：未设置时保持未设置（首次关闭要询问），不能替用户选默认值。
		closeAction = cfg.Behavior.CloseAction
	}
	app.PermissionMode = mode
	app.PlanEnabled = planEnabled
	app.MemoryEnabled = memoryEnabled
	app.SettingsDraft.Notifications = notifications
	app.CloseBehavior = config.BehaviorConfig{CloseAction: closeAction}
	app.SettingsDraft.CloseAction = closeAction
}

// ApplyInitialPlanState 在 PlanCtrl 注入之后补一次计划运行态，让界面与控制器一致。
//
// 修复背景：syncPermissionModeFromConfig 在 NewChatApp 构造期执行，那时 PlanCtrl
// 尚未注入，旧实现里 applyPlanModeFor 直接返回，结果是「配置 plan、界面显示 plan，
// 但控制器停在 none」，用户必须手动切一次档位才对齐。默认含计划模式时这是主路径。
func (app *ChatApp) ApplyInitialPlanState() {
	app.mu.Lock()
	enabled := app.PlanEnabled
	app.mu.Unlock()
	app.applyPlanRuntime(enabled)
}

// selectPermissionMode 切换执行档位：写盘 → 更新界面事实 → 通知宿主热应用。
//
// 这是档位切换的唯一入口（Composer 模式面板、设置页调用）。**不涉及计划开关**：
// 档位与计划是两件事，混在一起会出现「换个档位顺手关掉计划」的意外副作用。
func (app *ChatApp) selectPermissionMode(mode string) {
	app.selectPermissionModeForTarget("", mode)
}

// selectPermissionModeForTarget 切换权限档位：targetSessionID 非空时只改该辅助对话 child 会话。
func (app *ChatApp) selectPermissionModeForTarget(targetSessionID, mode string) {
	if targetSessionID != "" {
		if tab := app.sideChatTabDataBySession(targetSessionID); tab != nil {
			tab.ModeMenuOpen = false
		}
		_ = app.applySideChatPermissionMode(targetSessionID, mode)
		return
	}
	mode = normalizePermissionMode(mode)

	app.mu.Lock()
	app.PermissionMode = mode
	app.ModeMenuOpen = false

	var currentSessionID string
	if app.CurrentSession != nil {
		currentSessionID = app.CurrentSession.ID
		app.CurrentSession.PermissionMode = mode
		if app.SessionStore != nil && !app.Draft {
			_ = app.SessionStore.SaveSession(app.CurrentSession)
		}
	}
	if app.CurrentSession == nil || app.Draft {
		_ = app.persistPermission(mode, nil)
		app.rememberProjectExecutionLocked(app.currentProjectIDLocked())
	}

	onChanged := app.OnPermissionModeChanged
	onSessionChanged := app.OnSessionPermissionModeChanged
	app.mu.Unlock()

	if onSessionChanged != nil && currentSessionID != "" {
		onSessionChanged(currentSessionID, mode)
	}
	if onChanged != nil {
		onChanged(mode)
	}
}

// setPlanEnabled 切换计划模式开关：写盘 → 更新界面事实 → 切换控制器运行态 → 通知宿主。
//
// 关闭时立即 LeavePlanMode，卡片与顶栏胶囊随之消失；开启时若当前不在计划态则进入。
// 开启不会自动提交方案，只是把下一次任务置为「先出计划」。
func (app *ChatApp) setPlanEnabled(enabled bool) {
	app.mu.Lock()
	app.PlanEnabled = enabled
	app.ModeMenuOpen = false

	if app.CurrentSession != nil {
		app.CurrentSession.PlanEnabled = &enabled
		if app.SessionStore != nil && !app.Draft {
			_ = app.SessionStore.SaveSession(app.CurrentSession)
		}
	}
	if app.CurrentSession == nil || app.Draft {
		_ = app.persistPermission("", &enabled)
		app.rememberProjectExecutionLocked(app.currentProjectIDLocked())
	}

	onChanged := app.OnPlanEnabledChanged
	app.applyPlanRuntimeLocked(enabled)
	app.mu.Unlock()

	if onChanged != nil {
		onChanged(enabled)
	}
}

// togglePlanEnabled 供面板勾选项使用：按当前值取反后写入。
func (app *ChatApp) togglePlanEnabled() {
	app.mu.Lock()
	next := !app.PlanEnabled
	app.mu.Unlock()
	app.setPlanEnabled(next)
}

// applyPlanRuntime 让 PlanController 的运行态与计划开关保持一致（自己加锁）。
// 供锁外的调用方使用；已持锁的调用方必须用 applyPlanRuntimeLocked。
func (app *ChatApp) applyPlanRuntime(enabled bool) {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.applyPlanRuntimeLocked(enabled)
}

// applyPlanRuntimeLocked 是 applyPlanRuntime 的持锁版本（调用方需持有 app.mu）。
//
// 开启且当前不在计划态时才进入：已在制定/待审时不重置，否则会把用户正在看的
// 方案卡片清空（EnterPlanMode 会清 planContent 与 allowedPrompts）。
//
// 单独拆出持锁版本是为了避免死锁：项目偏好的 applyExecutionBaselineLocked
// 与 enterDraft 都已在临界区内，再调自己加锁的版本会永久等待。
func (app *ChatApp) applyPlanRuntimeLocked(enabled bool) {
	ctrl := app.currentPlanCtrlLocked()
	if ctrl == nil {
		return
	}
	if !enabled {
		ctrl.LeavePlanMode()
		app.PlanExpanded = false
		app.PlanFeedbackText = ""
		app.PlanFeedbackRequestID = ""
		return
	}
	if !ctrl.IsInPlanMode() {
		_ = ctrl.EnterPlanMode()
	}
}

// persistPermission 把档位与计划开关中「需要改的那一项」写盘，保留其它字段。
//
// mode 为空表示不改档位；planEnabled 为 nil 表示不改开关。两项都不传时直接返回，
// 避免无意义的磁盘写。走一次 LoadConfig 再 SaveConfig，保证不会丢掉其它字段。
func (app *ChatApp) persistPermission(mode string, planEnabled *bool) error {
	if mode == "" && planEnabled == nil {
		return nil
	}
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		cfg = config.DefaultConfig()
	}
	if mode != "" {
		cfg.Permission.Mode = mode
	}
	if planEnabled != nil {
		cfg.Permission.PlanEnabled = planEnabled
	}
	return config.SaveConfig(cfg)
}

// requestSwitchMode 是档位切换的 UI 入口：切到完全访问前先弹二次确认。
//
// 为什么要确认：yolo 会放开文件写入、终端命令与网络访问，且不再逐次询问。
// 原版（packages/ui/src/hooks/useConfirmDialog.ts）对同一转换也做显式确认，
// Go 版此前直接落值，属于缺失的安全护栏。
func (app *ChatApp) requestSwitchMode(mode string) {
	app.requestSwitchModeForTarget("", mode)
}

// requestSwitchModeForTarget 档位切换入口（targetSessionID 在闭包构建时捕获，保证点击/确认时归属准确）。
func (app *ChatApp) requestSwitchModeForTarget(targetSessionID, mode string) {
	mode = normalizePermissionMode(mode)
	if targetSessionID != "" {
		tab := app.sideChatTabDataBySession(targetSessionID)
		_, _, _, cur := app.sideChatModelSelection(tab)
		if mode == config.PermissionModeYolo && cur != config.PermissionModeYolo {
			if tab != nil {
				tab.ModeMenuOpen = false // 关掉侧栏自己的权限菜单，避免浮层遮挡确认弹窗
			}
			app.mu.Lock()
			app.YoloConfirmOpen = true
			app.yoloConfirmMode = mode
			app.yoloConfirmSessionID = targetSessionID
			app.ModeMenuOpen = false
			app.mu.Unlock()
			return
		}
		_ = app.applySideChatPermissionMode(targetSessionID, mode)
		return
	}

	// 原版语义：用户在底栏模式菜单中切换到其他模式时，计划模式无需申请审批，
	// 用户可以自己切换，底栏立即跟随，且解除计划只读模式。
	app.mu.Lock()
	isPlan := app.PlanEnabled || (app.currentPlanCtrlLocked() != nil && app.currentPlanCtrlLocked().IsInPlanMode())
	current := app.PermissionMode
	app.mu.Unlock()

	if isPlan {
		app.setPlanEnabled(false)
	}

	// 已经是该档位且未开启计划时直接关面板，不重复弹确认。
	if mode == current && !isPlan {
		app.mu.Lock()
		app.ModeMenuOpen = false
		app.mu.Unlock()
		return
	}

	if mode == config.PermissionModeYolo {
		app.mu.Lock()
		app.YoloConfirmOpen = true
		app.yoloConfirmMode = mode
		app.yoloConfirmSessionID = ""
		app.ModeMenuOpen = false
		app.mu.Unlock()
		return
	}

	app.selectPermissionMode(mode)
}

// renderYoloConfirmModal 渲染「完全访问」二次确认弹窗。
// 文案与条目对齐原版的 mode.yoloConfirmation.* 三组能力清单。
func (app *ChatApp) renderYoloConfirmModal(c *ui.Context) {
	if !app.YoloConfirmOpen {
		return
	}
	tk := themeutil.Of(c)

	appModal(c, &app.YoloConfirmOpen, 460, func() {
		display.Text(c, locales.PlanModeYoloConfirmTitle(), display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, locales.PlanModeYoloConfirmDescription(),
			display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})

		items := []struct {
			title string
			desc  string
		}{
			{locales.PlanModeYoloFilesTitle(), locales.PlanModeYoloFilesDescription()},
			{locales.PlanModeYoloTerminalTitle(), locales.PlanModeYoloTerminalDescription()},
			{locales.PlanModeYoloNetworkTitle(), locales.PlanModeYoloNetworkDescription()},
		}
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for _, item := range items {
				it := item
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						display.Icon(c, lucide.CircleAlert(), display.IconProps{Size: 12}).TextColor(tk.Warning)
						display.Text(c, it.title, display.TextProps{FontSize: FontSmall, Strong: true})
					})
					display.Text(c, it.desc, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
				})
			}
		})

		display.Text(c, locales.PlanModeYoloConfirmFootnote(),
			display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, locales.PlanModeYoloCancel(), action.ButtonProps{Variant: action.Default}).Clicked() {
				app.mu.Lock()
				app.YoloConfirmOpen = false
				app.yoloConfirmMode = ""
				app.yoloConfirmSessionID = ""
				app.mu.Unlock()
			}
			if action.Button(c, locales.PlanModeYoloEnable(), action.ButtonProps{Variant: action.Primary}).Clicked() {
				app.mu.Lock()
				mode := app.yoloConfirmMode
				sid := app.yoloConfirmSessionID
				app.YoloConfirmOpen = false
				app.yoloConfirmMode = ""
				app.yoloConfirmSessionID = ""
				app.mu.Unlock()
				if sid != "" {
					_ = app.applySideChatPermissionMode(sid, mode)
				} else if mode != "" {
					app.selectPermissionMode(mode)
				}
			}
		})
	})
}
