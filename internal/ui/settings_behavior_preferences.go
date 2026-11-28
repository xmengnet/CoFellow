package ui

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/config"
	"zcode-go/internal/tools"
)

// 本文件承担「设置 → 常规」里两组新偏好，外观照参考图：
//
//	离开电脑时
//	┌───────────────────────────────────────────────────────────┐
//	│ 保持电脑唤醒                                   [开关]      │
//	│ 开启后本机不进入休眠，后台 Agent 与定时任务可持续运行      │
//	│ （仍可关闭显示器 / 锁屏）。                                │
//	└───────────────────────────────────────────────────────────┘
//
//	消息输入
//	┌───────────────────────────────────────────────────────────┐
//	│ 使用 Ctrl+Enter 发送                           [开关]      │
//	│ 开启后 Enter 换行，Ctrl/Cmd+Enter 发送。                   │
//	├───────────────────────────────────────────────────────────┤
//	│ 运行中发送方式                            ( 排队 | 插话 )  │
//	│ 排队：本轮结束后依次发送；插话：立即注入当前轮次。          │
//	└───────────────────────────────────────────────────────────┘
//
// 两组的开关都走与其他即时生效项相同的顺序：先写盘，成功后才翻转 UI 事实，
// 写盘失败时界面与磁盘保持一致（否则用户会看到「点了没生效但下次打开又开着」）。

// 运行中发送方式的界面取值。与 config.SendMode* 一一对应，
// 单独列出是为了让分段控件的中文文案集中在一处，不散落在渲染代码里。
var sendModeOptions = []string{"排队", "插话"}

var sendModeValues = []string{config.SendModeQueue, config.SendModeSteer}

// 工具加载策略的界面取值。deferred=true 是默认（按需加载），
// 第二个选项保留全量下发以便对照与回退。
var toolLoadingOptions = []string{"按需加载", "全量下发"}

// renderToolLoadingSettings 「Agent 工具」分组：每轮请求把多少工具 schema 发给模型。
//
// 这是本版对上下文预算的核心开关：插件多时工具面可以到 80+，
// 按需加载只发常驻内置工具，MCP/插件工具由 ToolSearch 按需取回。
// 右侧同时给出真实统计（常驻 / 按需），让用户看得见「省下了多少」。
func (app *ChatApp) renderToolLoadingSettings(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	deferred := app.SettingsDraft.ToolLoadingDeferred
	app.mu.Unlock()

	settingsCardGroup(c, tk, "Agent 工具",
		"按需加载：MCP 与插件工具只在公告里列名，模型用 ToolSearch 取回定义后再调用。", func() {
			settingsCardRow(c, "工具加载",
				"按需加载（推荐）每轮只发送常驻内置工具的完整定义，插件工具按需取回；"+
					"全量下发会把全部工具的 schema 都发给模型，插件多时 token 成本明显上升。", func() {
					selected := 0
					if !deferred {
						selected = 1
					}
					before := selected
					action.Segmented(c, &selected, toolLoadingOptions,
						action.SegmentedProps{Size: theme.Small})
					if selected != before {
						app.SetToolLoading(selected == 0)
					}
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, "工具面统计",
				"常驻工具每轮都会发送定义；按需工具只在首次用到时取回一次，之后本会话内保持可用。", func() {
					app.renderToolSurfaceStats(c, tk, deferred)
				})
		})
}

// renderToolSurfaceStats 展示当前注册表的工具构成（常驻 / 按需）。
//
// 数据来自 Runtime.Tools() 的实时快照，因此开关插件后数字会跟着变——
// 用户能直接看到「装了 PDF 之后按需工具从 0 变成 12」这类因果。
func (app *ChatApp) renderToolSurfaceStats(c *ui.Context, tk *theme.Tokens, deferred bool) {
	resident, onDemand := 0, 0
	var metas []tools.ToolMetadata
	if app.BuiltinToolCatalog != nil {
		metas = app.BuiltinToolCatalog()
	}
	for _, meta := range metas {
		if meta.Deferrable {
			onDemand++
			continue
		}
		resident++
	}

	ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
		display.Tag(c, fmt.Sprintf("常驻 %d", resident), display.TagProps{Size: theme.Small, Color: display.TagBlue})
		display.Tag(c, fmt.Sprintf("按需 %d", onDemand), display.TagProps{Size: theme.Small, Color: display.TagGray})
		if deferred && onDemand > 0 {
			display.Text(c, fmt.Sprintf("· 每轮省 %d 个工具定义", onDemand), display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary,
			})
		}
	})
}

// renderKeepAwakeSettings 「离开电脑时」分组。
func (app *ChatApp) renderKeepAwakeSettings(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	on := app.SettingsDraft.KeepAwake
	app.mu.Unlock()

	settingsCardGroup(c, tk, "离开电脑时", "", func() {
		settingsCardRow(c, "保持电脑唤醒",
			"开启后本机不进入休眠，后台 Agent 与定时任务可持续运行（仍可关闭显示器 / 锁屏）。", func() {
				settingsToggle(c, tk, on, "保持电脑唤醒开关", func() {
					app.SetKeepAwake(!on)
				})
			})
	})
}

// renderComposerSettings 「消息输入」分组。
func (app *ChatApp) renderComposerSettings(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	ctrlEnter := app.SettingsDraft.CtrlEnterSend
	sendMode := app.SettingsDraft.SendMode
	app.mu.Unlock()

	settingsCardGroup(c, tk, "消息输入", "", func() {
		settingsCardRow(c, "使用 Ctrl+Enter 发送",
			"开启后 Enter 换行，Ctrl/Cmd+Enter 发送；关闭时 Enter 发送、Shift+Enter 换行。", func() {
				settingsToggle(c, tk, ctrlEnter, "Ctrl+Enter 发送开关", func() {
					app.SetComposerPreferences(!ctrlEnter, sendMode)
				})
			})

		settingsCardDivider(c, tk)

		settingsCardRow(c, "运行中发送方式",
			"排队：本轮结束后依次发送，输入只显示在输入框上方；插话：立即注入当前轮次，下一步模型推理时生效。", func() {
				selected := 0
				for i, v := range sendModeValues {
					if v == sendMode {
						selected = i
						break
					}
				}
				before := selected
				action.Segmented(c, &selected, sendModeOptions,
					action.SegmentedProps{Size: theme.Small})
				if selected != before && selected >= 0 && selected < len(sendModeValues) {
					app.SetComposerPreferences(ctrlEnter, sendModeValues[selected])
				}
			})
	})
}

// SetKeepAwake 保存「保持电脑唤醒」并热应用到底层行为服务。
//
// 写盘失败时不翻转 UI，也不改动持锁状态：界面显示的永远是真实生效的值。
func (app *ChatApp) SetKeepAwake(enabled bool) {
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	on := enabled
	cfg.Behavior.KeepAwake = &on
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, "保存保持唤醒设置失败", err.Error())
		return
	}

	app.mu.Lock()
	app.KeepAwake = enabled
	app.SettingsDraft.KeepAwake = enabled
	powerMgr := app.PowerMgr
	app.mu.Unlock()

	// 底层服务是「是否该持锁」的唯一执行者；UI 只做投影。
	// 放在锁外：Keeper 的实现可能同步回调宿主，反向取 UI 锁会死锁。
	powerMgr.SetEnabled(enabled)
}

// SetComposerPreferences 保存「消息输入」两项偏好。
//
// 两项写在同一段里，因此一次提交两个值：分段控件与开关各自只改自己那一项，
// 但都走这里，避免两条写盘路径互相覆盖（先读磁盘再改成自己关心的字段）。
func (app *ChatApp) SetComposerPreferences(ctrlEnterSend bool, sendMode string) {
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	on := ctrlEnterSend
	cfg.Behavior.CtrlEnterSend = &on
	cfg.Behavior.SendModeValue = sendMode
	cfg.Behavior.Normalize()
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, "保存消息输入设置失败", err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.CtrlEnterSend = cfg.Behavior.IsCtrlEnterSend()
	app.SettingsDraft.SendMode = cfg.Behavior.SendMode()
	app.CtrlEnterSend = cfg.Behavior.IsCtrlEnterSend()
	app.SendMode = cfg.Behavior.SendMode()
	app.mu.Unlock()
}

// applyComposerPreferences 把磁盘上的发送偏好投影到界面字段。
// 在「打开设置」与「配置热更新」两处调用，保证界面与磁盘不漂移。
func (app *ChatApp) applyComposerPreferences() {
	cfg, err := config.LoadConfig()
	if err == nil && cfg != nil {
		cfg.Behavior.Normalize()
		app.mu.Lock()
		app.CtrlEnterSend = cfg.Behavior.IsCtrlEnterSend()
		app.SendMode = cfg.Behavior.SendMode()
		app.mu.Unlock()
		return
	}
	// 读盘失败时保持既有投影，不把界面清成默认值。
}

// SetToolLoading 保存「工具加载」策略并热应用到运行时。
//
// 与其它行为偏好同一顺序：先读盘上最新配置（只改本字段，避免覆盖供应商/密钥），
// 写盘成功后才更新草稿并通知宿主。写盘失败时草稿保持不变，
// 不会出现「界面已切到按需加载、运行时仍全量下发」的分裂状态。
func (app *ChatApp) SetToolLoading(deferred bool) {
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	if deferred {
		cfg.Behavior.ToolLoading = config.ToolLoadingDefer
	} else {
		cfg.Behavior.ToolLoading = config.ToolLoadingFull
	}
	cfg.Behavior.Normalize()
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, "保存工具加载设置失败", err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.ToolLoadingDeferred = cfg.Behavior.ToolLoadingDeferred()
	onChanged := app.OnToolLoadingChanged
	app.mu.Unlock()

	// 在锁外回调：宿主会遍历所有会话 runner，反向取 UI 锁会死锁。
	if onChanged != nil {
		onChanged(cfg.Behavior.ToolLoadingDeferred())
	}

	if deferred {
		app.toast(feedback.ToastSuccess, "已切换为按需加载",
			"MCP 与插件工具只在公告里列名，模型用 ToolSearch 取回定义后再调用")
	} else {
		app.toast(feedback.ToastWarning, "已切换为全量下发",
			"每轮都会把全部工具 schema 发给模型，插件多时 token 成本明显上升")
	}
}
