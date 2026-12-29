package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/locales"
)

// 本文件承担「设置 → 行为与工具」及「常规 → 离开电脑时」的偏好卡片。
// 外观沿用现有设置页的 Lobe 卡片/行/分段控件，不照搬原版桌面端样式：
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
// 单独列出是为了让分段控件的文案集中在一处，不散落在渲染代码里。
// 用函数而不是包级变量：文案要按当前界面语言取，包级变量会在启动时定死。
func sendModeOptions() []string {
	return []string{locales.SettingsBehaviorSendModeQueue(), locales.SettingsBehaviorSendModeSteer()}
}

var sendModeValues = []string{config.SendModeQueue, config.SendModeSteer}

// 工具加载策略的界面取值。deferred=true 是默认（按需加载），
// 第二个选项保留全量下发以便对照与回退。
func toolLoadingOptions() []string {
	return []string{locales.SettingsBehaviorToolLoadingDeferred(), locales.SettingsBehaviorToolLoadingFull()}
}

// renderSettingsAgentBehavior 渲染「行为与工具」分区。
//
// 这里集中 Agent 的工具策略、消息输入与提问行为：它们以前散落在「常规」页，
// 与数据目录、通知等应用级设置混在一起。分组和控件全部复用现有 Lobe 版式，
// 不引入原版桌面端的专属外观。
func (app *ChatApp) renderSettingsAgentBehavior(c *ui.Context, tk *theme.Tokens) {
	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, locales.SettingsAgentBehavior(),
			locales.SettingsBehaviorIntro())

		app.renderToolLoadingSettings(c, tk)
		app.renderComposerSettings(c, tk)
		app.renderTerminalSettings(c, tk)
		app.renderBrowserSettings(c, tk)
		app.renderPreviewSettings(c, tk)
		app.renderAgentInteractionSettings(c, tk)
	})
}

// renderAgentInteractionSettings 「Agent 行为」分组：回复语言与提问自动继续。
func (app *ChatApp) renderAgentInteractionSettings(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft

	settingsCardGroup(c, tk, locales.SettingsBehaviorAgentGroup(), "", func() {
		settingsCardRow(c, locales.SettingsBehaviorReplyLanguage(),
			locales.SettingsBehaviorReplyLanguageDescription(), func() {
				input := field.Input(c, &d.ReplyLanguage, field.InputProps{
					Variant:     field.InputOutlined,
					Size:        formFieldSize,
					Placeholder: locales.SettingsBehaviorReplyLanguagePlaceholder(),
				}).Width(260)

				// 回车立即保存；失焦时若内容真的变了也保存。
				// 用 saved 副本判断而不是每帧写盘：输入框每帧都重新生成，
				// 拿 Focused 的跳变做触发即可，不需要额外的 key 事件。
				if input.Submitted() {
					app.SetReplyLanguage(d.ReplyLanguage)
				}
				focused := input.Focused()
				if d.replyLanguageFocused && !focused && d.ReplyLanguage != d.replyLanguageSaved {
					app.SetReplyLanguage(d.ReplyLanguage)
				}
				d.replyLanguageFocused = focused
			})

		settingsCardDivider(c, tk)

		settingsCardRow(c, locales.SettingsBehaviorAskAutoContinue(),
			locales.SettingsBehaviorAskAutoContinueDescription(), func() {
				settingsToggle(c, tk, d.AskAutoContinue, locales.SettingsBehaviorAskAutoContinueToggle(), func() {
					app.SetAskAutoContinue(!d.AskAutoContinue)
				})
			})

		settingsCardDivider(c, tk)

		settingsCardRow(c, locales.SettingsBehaviorSubagentBackground(),
			locales.SettingsBehaviorSubagentBackgroundDescription(), func() {
				settingsToggle(c, tk, d.AgentAlwaysBackground, locales.SettingsBehaviorSubagentBackgroundToggle(), func() {
					app.SetAgentAlwaysBackground(!d.AgentAlwaysBackground)
				})
			})
	})
}

// SetReplyLanguage 保存回复语言并热应用到运行时。
//
// 写盘失败时恢复草稿为磁盘上的值，避免界面显示「已改」但实际没生效；
// 空串表示清除语言公告（config 里删除该字段）。
func (app *ChatApp) SetReplyLanguage(raw string) {
	value := config.NormalizeReplyLanguage(raw)

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	if value == cfg.Behavior.ReplyLanguageValue() {
		app.mu.Lock()
		app.SettingsDraft.ReplyLanguage = value
		app.SettingsDraft.replyLanguageSaved = value
		app.mu.Unlock()
		return
	}

	cfg.Behavior.ReplyLanguage = value
	if err := config.SaveConfig(cfg); err != nil {
		app.mu.Lock()
		app.SettingsDraft.ReplyLanguage = app.SettingsDraft.replyLanguageSaved
		app.mu.Unlock()
		app.toast(feedback.ToastError, locales.SettingsBehaviorSaveReplyLanguageFailed(), err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.ReplyLanguage = value
	app.SettingsDraft.replyLanguageSaved = value
	onChanged := app.OnReplyLanguageChanged
	app.mu.Unlock()

	// 在锁外回调：宿主会遍历所有会话 runner，反向取 UI 锁会死锁。
	if onChanged != nil {
		onChanged(value)
	}
}

// SetAskAutoContinue 保存「提问自动继续」并热应用到所有会话的提问控制器。
func (app *ChatApp) SetAskAutoContinue(enabled bool) {
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	on := enabled
	cfg.Behavior.AskAutoContinue = &on
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, locales.SettingsBehaviorSaveAskAutoContinueFailed(), err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.AskAutoContinue = enabled
	onChanged := app.OnAskAutoContinueChanged
	app.mu.Unlock()

	if onChanged != nil {
		onChanged(enabled)
	}
}

// SetAgentAlwaysBackground 保存「子智能体总在后台运行」并热应用到 Manager。
func (app *ChatApp) SetAgentAlwaysBackground(enabled bool) {
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	on := enabled
	cfg.Behavior.AgentAlwaysBackground = &on
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, locales.SettingsBehaviorSaveSubagentBackgroundFailed(), err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.AgentAlwaysBackground = enabled
	onChanged := app.OnAgentAlwaysBackgroundChanged
	app.mu.Unlock()

	if onChanged != nil {
		onChanged(enabled)
	}
}

// renderToolLoadingSettings 「Agent 工具」分组：每轮请求把多少工具 schema 发给模型。
//
// 这是本版对上下文预算的核心开关：插件多时工具面可以到 80+，
// 按需加载只发常驻内置工具，MCP/插件工具由 ToolSearch 按需取回。
// 右侧同时给出真实统计（常驻 / 按需），让用户看得见「省下了多少」。
func (app *ChatApp) renderToolLoadingSettings(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	deferred := app.SettingsDraft.ToolLoadingDeferred
	app.mu.Unlock()

	settingsCardGroup(c, tk, locales.SettingsBehaviorToolsGroup(),
		locales.SettingsBehaviorToolsGroupDescription(), func() {
			settingsCardRow(c, locales.SettingsBehaviorToolLoading(),
				locales.SettingsBehaviorToolLoadingDescription(), func() {
					selected := 0
					if !deferred {
						selected = 1
					}
					before := selected
					action.Segmented(c, &selected, toolLoadingOptions(),
						action.SegmentedProps{Size: theme.Small})
					if selected != before {
						app.SetToolLoading(selected == 0)
					}
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, locales.SettingsBehaviorToolSurfaceStats(),
				locales.SettingsBehaviorToolSurfaceStatsDescription(), func() {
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
		display.Tag(c, locales.SettingsBehaviorResidentCount(resident), display.TagProps{Size: theme.Small, Color: display.TagBlue})
		display.Tag(c, locales.SettingsBehaviorOnDemandCount(onDemand), display.TagProps{Size: theme.Small, Color: display.TagGray})
		if deferred && onDemand > 0 {
			display.Text(c, locales.SettingsBehaviorSavedPerTurn(onDemand), display.TextProps{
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

	settingsCardGroup(c, tk, locales.SettingsBehaviorKeepAwakeGroup(), "", func() {
		settingsCardRow(c, locales.SettingsBehaviorKeepAwake(),
			locales.SettingsBehaviorKeepAwakeDescription(), func() {
				settingsToggle(c, tk, on, locales.SettingsBehaviorKeepAwakeToggle(), func() {
					app.SetKeepAwake(!on)
				})
			})
	})
}

// renderEditorSessionsSettings 「任务列表」分组：是否显示编辑器（ACP）会话。
func (app *ChatApp) renderEditorSessionsSettings(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	on := app.SettingsDraft.ShowEditorSessions
	app.mu.Unlock()

	settingsCardGroup(c, tk, locales.SettingsBehaviorEditorSessionsGroup(), "", func() {
		settingsCardRow(c, locales.SettingsBehaviorShowEditorSessions(),
			locales.SettingsBehaviorShowEditorSessionsDescription(), func() {
				settingsToggle(c, tk, on, locales.SettingsBehaviorShowEditorSessionsToggle(), func() {
					app.SetShowEditorSessions(!on)
				})
			})
	})
}

// SetShowEditorSessions 切换「在任务列表显示编辑器会话」并落盘。
func (app *ChatApp) SetShowEditorSessions(enabled bool) {
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	on := enabled
	cfg.Behavior.ShowEditorSessions = &on
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, locales.SettingsBehaviorSaveKeepAwakeFailed(), err.Error())
		return
	}
	app.mu.Lock()
	app.ShowEditorSessions = enabled
	app.SettingsDraft.ShowEditorSessions = enabled
	app.mu.Unlock()
	// 侧栏列表在下一帧按新设置重建（会话元数据缓存不受影响）。
	app.dispatchUI(func() {})
}

// renderComposerSettings 「消息输入」分组。
func (app *ChatApp) renderComposerSettings(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	ctrlEnter := app.SettingsDraft.CtrlEnterSend
	sendMode := app.SettingsDraft.SendMode
	app.mu.Unlock()

	settingsCardGroup(c, tk, locales.SettingsBehaviorComposerGroup(), "", func() {
		settingsCardRow(c, locales.SettingsBehaviorCtrlEnterSend(),
			locales.SettingsBehaviorCtrlEnterSendDescription(), func() {
				settingsToggle(c, tk, ctrlEnter, locales.SettingsBehaviorCtrlEnterSendToggle(), func() {
					app.SetComposerPreferences(!ctrlEnter, sendMode)
				})
			})

		settingsCardDivider(c, tk)

		settingsCardRow(c, locales.SettingsBehaviorSendMode(),
			locales.SettingsBehaviorSendModeDescription(), func() {
				selected := 0
				for i, v := range sendModeValues {
					if v == sendMode {
						selected = i
						break
					}
				}
				before := selected
				action.Segmented(c, &selected, sendModeOptions(),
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
		app.toast(feedback.ToastError, locales.SettingsBehaviorSaveKeepAwakeFailed(), err.Error())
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
		app.toast(feedback.ToastError, locales.SettingsBehaviorSaveComposerFailed(), err.Error())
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
		app.toast(feedback.ToastError, locales.SettingsBehaviorSaveToolLoadingFailed(), err.Error())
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
		app.toast(feedback.ToastSuccess, locales.SettingsBehaviorSwitchedToDeferred(),
			locales.SettingsBehaviorSwitchedToDeferredDescription())
	} else {
		app.toast(feedback.ToastWarning, locales.SettingsBehaviorSwitchedToFull(),
			locales.SettingsBehaviorSwitchedToFullDescription())
	}
}
