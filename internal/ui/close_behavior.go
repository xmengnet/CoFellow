package ui

// close_behavior.go：关闭主窗口的行为（最小化到后台 / 退出）。
//
// 语义对齐图一「关闭主窗口时」那一组：
//   - 每次关闭都按设置执行；
//   - 未设置时，首次关闭会询问，可随时在设置里改。
//
// 三态取值在 config.BehaviorConfig：未设置 / 最小化 / 退出。
// 用字符串而不是 bool，正是因为「未设置」必须和「已选退出」区分开。

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// CloseConfirmOpen 是「首次关闭询问」弹窗的开关。
//
// 放在 ChatApp 而不是局部变量：询问由窗口关闭事件触发（宿主线程），
// 弹窗由 View 渲染（UI 线程），两者必须共享同一份状态。
type closeConfirmState struct {
	Open bool
}

// HandleCloseRequest 处理一次「用户点了关闭」。
//
// 返回值告诉宿主该怎么做：
//   - handled=true 时，宿主不要再自己关窗（已按设置隐藏或已在询问）；
//   - handled=false 时，宿主按原逻辑退出。
//
// 这个函数由宿主在 win.OnClose 里调用（主线程）。
func (app *ChatApp) HandleCloseRequest() (hide bool, ask bool, quit bool) {
	app.mu.Lock()
	behavior := app.CloseBehavior
	app.mu.Unlock()

	behavior.Normalize()
	switch {
	case behavior.ShouldCloseToTray():
		// 隐藏窗口，任务继续在后台跑（这是「常驻后台」的核心语义）。
		return true, false, false
	case behavior.ShouldQuit():
		return false, false, true
	default:
		// 未设置：弹一次询问，等用户选。
		app.mu.Lock()
		app.closeConfirm.Open = true
		app.mu.Unlock()
		app.dispatchUI(func() {})
		return false, true, false
	}
}

// SetCloseBehavior 保存关闭行为偏好：写盘 → 更新界面事实。
//
// 与通知开关同一套顺序：写盘失败不翻转 UI，界面与磁盘保持一致。
func (app *ChatApp) SetCloseBehavior(action string) {
	action = normalizeCloseAction(action)

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	cfg.Behavior.CloseAction = action
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, locales.CloseBehaviorSaveFailed(), err.Error())
		return
	}

	app.mu.Lock()
	// 只改这一个字段。重建整个 BehaviorConfig 会把保持唤醒、发送键偏好与
	// 发送方式一起抹成零值——它们与关闭行为互不相干，但都存在同一段里。
	app.CloseBehavior.CloseAction = action
	app.SettingsDraft.CloseAction = action
	app.mu.Unlock()
}

// normalizeCloseAction 收敛取值到三个合法状态之一。
func normalizeCloseAction(action string) string {
	switch action {
	case config.CloseActionMinimize, config.CloseActionQuit:
		return action
	default:
		return config.CloseActionUnset
	}
}

// CloseConfirmPending 报告询问弹窗是否还开着（宿主用它在 OnClose 里决定是否放行）。
func (app *ChatApp) CloseConfirmPending() bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.closeConfirm.Open
}

// renderCloseBehaviorConfirm 渲染「关闭主窗口时」询问弹窗。
//
// 两个按钮就是两个合法取值本身（不用「是/否」）。用户选择后写入配置，
// 下次关闭即静默执行；设置页里随时可改。
func (app *ChatApp) renderCloseBehaviorConfirm(c *ui.Context) {
	app.mu.Lock()
	open := app.closeConfirm.Open
	app.mu.Unlock()
	if !open {
		return
	}
	// 点遮罩 / Esc 关闭时按「取消」处理：本次不关窗，行为保持未设置，
	// 不触发 OnCloseChoiceResolved（宿主据此判定「未选」）。
	appModal(c, &app.closeConfirm.Open, 420, func() {
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			display.Text(c, locales.CloseBehaviorTitle(), display.TextProps{FontSize: FontTitle, Strong: true})
			// 只留一句后果说明。原先三层灰字（「每次关闭都按此设置执行…」+
			// 按钮下方再补一句后果）在小弹窗里堆成一片，读起来碎而啰嗦。
			// 「最小化」的真实含义必须讲清楚，所以保留这条最有用的一句。
			display.Text(c,
				locales.CloseBehaviorConfirmDescription(),
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})

			ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
				if action.Button(c, locales.CloseBehaviorMinimize(), action.ButtonProps{
					Variant: action.Primary, Size: theme.Middle,
				}).Clicked() {
					app.setCloseChoiceFromConfirm(config.CloseActionMinimize)
				}
				if action.Button(c, locales.CloseBehaviorQuit(), action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				}).Clicked() {
					app.setCloseChoiceFromConfirm(config.CloseActionQuit)
				}
			})
		})
	})
}

// setCloseChoiceFromConfirm 记录用户在询问弹窗里的选择并落盘。
//
// 写盘失败时仍然要执行用户的选择：否则用户点了「退出」却什么都没发生。
// 只是偏好没记住，下次关闭会再问一次。
func (app *ChatApp) setCloseChoiceFromConfirm(action string) {
	action = normalizeCloseAction(action)
	if action == config.CloseActionUnset {
		return
	}
	err := app.saveCloseAction(action)

	app.mu.Lock()
	app.closeConfirm.Open = false
	// 只改关闭行为。重建整个 BehaviorConfig 会把保持唤醒与消息输入偏好抹成零值
	// （与 SetCloseBehavior 同一处坑）。
	app.CloseBehavior.CloseAction = action
	app.SettingsDraft.CloseAction = action
	cb := app.OnCloseChoiceResolved
	app.mu.Unlock()

	if err != nil {
		app.toast(feedback.ToastWarning, locales.CloseBehaviorNotSaved(), locales.CloseBehaviorNotSavedDetail())
	}
	// 回调放在锁外：宿主实现会操作窗口（Hide / Quit），不能持 UI 锁。
	if cb != nil {
		cb(action)
	}
}

// saveCloseAction 把关闭行为写盘（不碰 UI 状态）。
func (app *ChatApp) saveCloseAction(action string) error {
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	cfg.Behavior.CloseAction = action
	return config.SaveConfig(cfg)
}

// renderCloseBehaviorSettings 「设置 → 常规 → 应用行为」分组。
//
// 用 Lobe 的分段控件（action.Segmented）表达两种行为：轨道上浮起一块白色
// 指示块标出当前选项，切换时平滑滑动。这比两个并排按钮更像「互斥二选一」，
// 也与设置页其它分段控件保持一致。
func (app *ChatApp) renderCloseBehaviorSettings(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	current := app.SettingsDraft.CloseAction
	app.mu.Unlock()

	settingsCardGroup(c, tk, locales.CloseBehaviorSettingsGroup(), "", func() {
		settingsCardRow(c, locales.CloseBehaviorTitle(),
			locales.CloseBehaviorSettingsDescription(), func() {
				app.renderCloseActionSegmented(c, current)
			})
	})
}

// closeActionOptions 是分段控件的两段文案，顺序与 closeActionValues 对应。
//
// 文案集中在一处：设置页与「首次关闭询问弹窗」展示同一组选项，
// 两处各自手写字符串容易在改动时不同步。
//
// 用函数而不是包级变量：包级变量会在 init 时把当时的语言固化下来。
func closeActionOptions() []string {
	return []string{locales.CloseBehaviorMinimize(), locales.CloseBehaviorQuit()}
}

// closeActionValues 是分段控件的取值，与 closeActionOptions 一一对应。
var closeActionValues = []string{config.CloseActionMinimize, config.CloseActionQuit}

// renderCloseActionSegmented 渲染「关闭主窗口时」的分段控件。
//
// 未设置（首次安装）时不高亮任何一段：语义是「还没选过，下次关闭会询问」，
// 此时把某一段画成已选会误导用户以为已经生效。
func (app *ChatApp) renderCloseActionSegmented(c *ui.Context, current string) {
	selected := -1
	for i, v := range closeActionValues {
		if v == current {
			selected = i
			break
		}
	}
	if selected < 0 {
		// Segmented 需要 -1 以外的落点才画得出来，但不该假装用户选过：
		// 用第一段作为视觉起点，同时在卡片描述里已说明「未设置时会询问」。
		selected = 0
	}

	before := selected
	action.Segmented(c, &selected, closeActionOptions(),
		action.SegmentedProps{Size: theme.Small})
	if selected != before && selected >= 0 && selected < len(closeActionValues) {
		app.SetCloseBehavior(closeActionValues[selected])
	}
}
