package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/config"
)

// 设置弹窗几何常量（宽高推导见 settings_geometry.go）。
const (
	// settingsRailWidth 是设置弹窗左侧一级导航的固定宽度。
	settingsRailWidth float32 = 208
	// settingsProviderRailWidth 是模型分区内供应商二级导航的宽度。
	settingsProviderRailWidth float32 = 224

	// formFieldSize 是设置/表单输入框与下拉框的统一尺寸。
	// 用 Middle（32px 高 / 14px 字号）而不是 Large（40px / 16px）：
	// Large 的字号比正文（13px）大 3px，会让设置页明显比应用其它区域大一圈。
	formFieldSize = theme.Middle
)

// renderSettingsModal 渲染设置弹窗。
// 直接使用 DialogBase 自绘面板：只保留一层圆角 + 一层阴影，
// 不再叠加 ui.Modal 自带的内边距/底色/描边，避免出现「两层边框」。
func (app *ChatApp) renderSettingsModal(c *ui.Context) {
	if !app.SettingsOpen {
		return
	}
	tk := theme.TokensOf(c)
	width, height := app.settingsPanelSpan(c)

	ui.DialogBase(c, &app.SettingsOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.6))

		// 宽高按窗口推导（不再是固定百分比 + 固定上限），拖拽值只作为上限内的覆盖。
		// 整个弹窗只保留这一层背景 + 一层描边，内部只靠背景层级与分割线分层。
		panel.Width(width).Height(height).
			Radius(12).Clip().Background(tk.BgContainer).
			Border(1, tk.Border).AlignItems(ui.Stretch)
		// 只加柔和投影：tk.Elevate 会额外画一圈 1px ring，
		// 与本面板自己的 Border 叠成「两层边框」，这里手工给投影。
		panel.Shadow(0, 24, 64, 0, ui.RGBA(0, 0, 0, 0.45)).
			Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.3))

		panel.Children(func() {
			ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
				app.settingsRail(c, tk)
				ui.Box(c).Width(1).FillHeight().Background(tk.Border)
				app.settingsContent(c, tk)
			})
			// 拖拽把手放在内容之后：Absolute 覆盖在面板边缘，不参与 Row 的布局。
			app.settingsPanelResizeHandles(c, tk)
		})
	})
}

// settingsRail 左侧导航栏（可滚动，与原版设置侧栏一致的三段分组）
func (app *ChatApp) settingsRail(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Width(settingsRailWidth).FillHeight().
		Padding(12, 10).Gap(8).Children(func() {
		// ← 返回工作区
		back := ui.ButtonBase(c).FillWidth().Height(32).Shrink(0).Padding(0, 8).Radius(tk.BorderRadiusSM).
			AlignItems(ui.Center).Justify(ui.Start).Gap(6).
			Cursor(ui.CursorPointer).Label("返回工作区")
		back.Background(tk.BgContainer)
		back.Children(func() {
			display.Icon(c, lucide.ArrowLeft(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, "返回工作区", display.TextProps{Type: display.TextSecondary, FontSize: FontTitle})
		})
		if back.Hovered() {
			back.Background(tk.FillTertiary)
		}
		if back.Clicked() {
			app.CloseSettings()
		}

		// 分组导航：唯一纵向滚动区，底部留白把最后一项挡在版本行之外。
		// 用 Lobe 的 ScrollArea（细滚动条 + 滚动时出现），与整个应用的滚动条外观一致；
		// 尺寸仍由这层给出，ScrollArea 自身不带 Grow/Fill。
		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
			ui.Column(c).FillWidth().Gap(10).
				Padding(2, 0, settingsRailBottomGap, 0).Children(func() {
				for _, group := range SettingsNavGroups {
					g := group
					ui.Column(c).Gap(1).Children(func() {
						settingsRailLabel(c, tk, g.Title)
						for _, section := range g.Sections {
							app.settingsNavItem(c, tk, section)
						}
					})
				}
			})
		}).Grow(1).Basis(0).MinHeight(0)

		// 底部版本指示
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Padding(0, 8).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(tk.Success)
			display.Text(c, "CoFellow v0.1.0 Native", display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})
	})
}

// settingsNavItem 单个导航项
func (app *ChatApp) settingsNavItem(c *ui.Context, tk *theme.Tokens, section SettingsSectionMeta) {
	active := app.ActiveSettingsSection == section.ID
	row := ui.ButtonBase(c).FillWidth().Height(32).Padding(0, 8).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Justify(ui.Start).Gap(8).
		Cursor(ui.CursorPointer).Label(section.Label)

	// 打开设置或切换分区时把当前项滚进可视区：归档管理等末位分区在矮窗口里
	// 默认会落在导航滚动区之外，用户看不到高亮项。只滚动一次，不干扰手动滚动。
	if active && app.SettingsDraft.NavScrolledTo != section.ID {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
		app.SettingsDraft.NavScrolledTo = section.ID
	}

	row.Background(tk.BgContainer)
	if active {
		row.Background(tk.FillSecondary)
	} else if row.Hovered() {
		row.Background(tk.FillTertiary)
	}

	row.Children(func() {
		icon := display.Icon(c, section.Icon(), display.IconProps{Size: display.IconSmall})
		if active {
			icon.TextColor(tk.Text)
		} else {
			icon.TextColor(tk.TextSecondary)
		}
		props := display.TextProps{FontSize: FontTitle}
		if active {
			props.Strong = true
		} else {
			props.Type = display.TextSecondary
		}
		display.Text(c, section.Label, props)
	})

	if row.Clicked() {
		app.ActiveSettingsSection = section.ID
		app.SettingsAddProviderOpen = false
		// 重新进入个性化时重读 AGENTS.md；载入逻辑会在文件未变时保留草稿。
		if section.ID == SettingsSectionPersonalization {
			app.personalizationReload = true
		}
	}
}

// settingsContent 右侧内容区：顶栏面包屑 + 分区内容
func (app *ChatApp) settingsContent(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).FillHeight().Children(func() {
		app.settingsHeader(c, tk)

		switch app.ActiveSettingsSection {
		case SettingsSectionModelProvider:
			app.renderModelProviderSection(c, tk)
		case SettingsSectionGeneral:
			app.renderSettingsGeneral(c, tk)
		case SettingsSectionMemory:
			app.renderSettingsMemory(c, tk)
		case SettingsSectionSkill:
			app.renderSettingsSkills(c, tk)
		case SettingsSectionPlugin:
			app.renderSettingsPlugins(c, tk)
		case SettingsSectionProjects:
			app.renderSettingsProjects(c, tk)
		case SettingsSectionUsage:
			app.renderSettingsUsage(c, tk)
		case SettingsSectionAppearance:
			app.renderAppearanceSettings(c, tk)
		case SettingsSectionBrowser:
			app.renderSettingsPlanned(c, tk, "浏览器控制",
				"内嵌浏览器与页面自动化尚未进入本阶段范围（单机版 P2）。",
				[]string{"内嵌浏览器面板与页面快照", "HTML 文件的打开方式偏好", "浏览器数据与证书管理"})
		case SettingsSectionRemoteDevices:
			app.renderSettingsPlanned(c, tk, "远程设备",
				"远程主机与设备配对属于 P2 规划，当前仅支持本机工作区。",
				[]string{"SSH / 远程主机连接管理", "设备配对与项目关联", "远程工作区会话路由"})
		case SettingsSectionComputerUse:
			app.renderSettingsPlanned(c, tk, "电脑控制",
				"桌面自动化（Computer Use）尚未接入原生后端。",
				[]string{"屏幕读取与权限状态检查", "鼠标键盘操作工具", "跨平台辅助功能授权提示"})
		case SettingsSectionShortcuts:
			app.renderSettingsShortcuts(c, tk)
		case SettingsSectionPersonalization:
			app.renderSettingsPersonalization(c, tk)
		case SettingsSectionSubagents:
			app.renderSettingsSubagents(c, tk)
		case SettingsSectionMCP:
			app.renderSettingsPlanned(c, tk, "MCP 服务器",
				"MCP 客户端已在运行时装载，但缺少可视化编辑入口。",
				[]string{"已安装 MCP 服务器列表与启停", "编辑命令 / 参数 / 环境变量", "导入 JSON 配置与鉴权"})
		case SettingsSectionCommands:
			app.renderSettingsPlanned(c, tk, "命令",
				"自定义斜杠命令尚未实现。",
				[]string{"命令清单与作用域", "新建 / 编辑 / 删除命令", "命令参数与提示词模板"})
		case SettingsSectionHooks:
			app.renderSettingsPlanned(c, tk, "钩子",
				"工具执行前后的钩子机制尚未实现。",
				[]string{"钩子事件（PreToolUse / PostToolUse）", "Runner 与执行策略", "钩子信任与失败处理"})
		case SettingsSectionDataSync:
			app.renderSettingsPlanned(c, tk, "数据同步",
				"单机版暂不做跨设备同步（P2）。",
				[]string{"设备配对与密钥交换", "会话与记忆增量同步", "冲突合并策略"})
		case SettingsSectionArchives:
			app.renderArchiveManagement(c, tk)
		case SettingsSectionImport:
			app.renderSettingsImport(c, tk)
		default:
			// 未知分区或默认分区回退到常规设置
			app.renderSettingsGeneral(c, tk)
		}
	})
}

// settingsHeader 顶栏面包屑与关闭按钮
func (app *ChatApp) settingsHeader(c *ui.Context, tk *theme.Tokens) {
	section := app.ActiveSettingsSection
	if section == "" {
		section = SettingsSectionGeneral
	}
	title := settingsSectionLabel(section)

	ui.Row(c).Height(48).Shrink(0).PaddingX(20).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Text(c, "设置", display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
			display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true})
		})

		ui.Spacer(c)

		if action.ActionIcon(c, lucide.X(), action.ActionIconProps{
			Size: theme.Small, Title: "关闭设置 (Esc)",
		}).Clicked() {
			app.CloseSettings()
		}
	})
}

// ---------------------------------------------------------------- 其他分区

// renderGeneralSection 常规：工作区与数据目录
func (app *ChatApp) renderSettingsGeneral(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft

	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, "常规", "工作区与数据目录跟随当前任务自动切换；这里只展示真实生效的路径与执行策略。")

		settingsCardGroup(c, tk, "工作区", "工具读写文件、搜索与执行命令的目录；跟随任务与项目自动切换。", func() {
			settingsCardInfoRow(c, tk, "当前工作区", d.WorkspaceRoot, func() {
				c.WriteClipboard(d.WorkspaceRoot)
			})
			settingsCardDivider(c, tk)
			settingsCardRow(c, "切换规则", "打开历史会话或新建项目任务时，工具根目录、系统提示词与记忆库会重绑到该任务的 workspace。", func() {
				display.Tag(c, "自动", display.TagProps{Size: theme.Small, Color: display.TagGray})
			})
		})

		settingsCardGroup(c, tk, "数据目录", "与 Electron 版本完全隔离，配置、会话与记忆都写在这里。", func() {
			settingsCardInfoRow(c, tk, "数据目录", d.DataDir, func() {
				c.WriteClipboard(d.DataDir)
			})
			settingsCardDivider(c, tk)
			settingsCardInfoRow(c, tk, "配置文件", d.ConfigPath, func() {
				c.WriteClipboard(d.ConfigPath)
			})
			settingsCardDivider(c, tk)
			settingsCardInfoRow(c, tk, "会话目录", config.SessionsDir(), func() {
				c.WriteClipboard(config.SessionsDir())
			})
		})

		settingsCardGroup(c, tk, "执行策略", "当前会话的默认工具权限档位。", func() {
			settingsCardRow(c, "当前档位", permissionModeDescription(app.PermissionMode), func() {
				display.Tag(c, permissionModeLabel(app.PermissionMode), display.TagProps{
					Size: theme.Middle, Color: permissionModeTagColor(app.PermissionMode),
				})
			})
		})
	})
}

// renderSettingsSkills 技能：实现见 settings_skills.go

// renderPluginSection 插件：跳转插件市场
func (app *ChatApp) renderSettingsPlugins(c *ui.Context, tk *theme.Tokens) {
	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, "插件", "插件市场用于浏览、安装与导入本地插件，安装与管理在独立页面完成。")

		settingsCardGroup(c, tk, "插件与市场", "插件浏览、安装与本地插件导入已在独立页面实现。", func() {
			settingsCardRow(c, "插件市场", "打开插件列表，查看已安装插件与可更新的扩展。", func() {
				openBtn := action.Button(c, "打开插件市场", action.ButtonProps{
					Variant: action.Primary, Size: theme.Middle,
				})
				if openBtn.Clicked() {
					app.CloseSettings()
					app.OpenPluginStore()
				}
			})
		})
	})
}

// renderSettingsProjects 项目：管理侧栏项目清单（搜索 / 勾选 / 批量移除）
func (app *ChatApp) renderSettingsProjects(c *ui.Context, tk *theme.Tokens) {
	app.renderProjectManagement(c, tk)
}

// renderUsageSection 使用统计整页（实现见 settings_usage_view.go）。
func (app *ChatApp) renderSettingsUsage(c *ui.Context, tk *theme.Tokens) {
	app.renderUsagePage(c, tk)
}

// renderPlannedSection 尚未实现的分区：说明范围，避免给出不可用的假开关
func (app *ChatApp) renderSettingsPlanned(c *ui.Context, tk *theme.Tokens, title, desc string, bullets []string) {
	app.settingsScrollBody(c, func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				display.Text(c, title, display.TextProps{FontSize: FontPage, Strong: true})
				display.Tag(c, "计划中", display.TagProps{Size: theme.Small, Color: display.TagGray})
			})
			display.Text(c, desc, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 2})
		})

		settingsCardGroup(c, tk, "计划范围", "以下能力尚未进入当前单机版范围；实现前不提供不可用的开关。", func() {
			for i, b := range bullets {
				if i > 0 {
					settingsCardDivider(c, tk)
				}
				settingsCardRow(c, b, "", func() {
					display.Tag(c, "待实现", display.TagProps{Size: theme.Small, Color: display.TagGray})
				})
			}
		})
	})
}

// ---------------------------------------------------------------- 通用小部件

// settingsScrollBody 非模型分区的统一滚动容器。
// 内容列按 Lobe 设置表单的阅读宽度收敛，避免 900px 以上的设置项横跨整块面板。
func (app *ChatApp) settingsScrollBody(c *ui.Context, body func()) {
	ui.Scroll(c).Vertical().Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(settingsPagePadding).AlignItems(ui.Center).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(settingsContentMaxWidth).
				Gap(16).Children(body)
		})
	})
}

// settingsRailLabel 左栏分组标题
// 字号用 FontSmall（12）而不是 Caption（11）：分组标题在视觉上要能与条目
// 字号（FontTitle 15）区分层级，但仍需可读；Caption 在长中文分组名上偏小。
func settingsRailLabel(c *ui.Context, tk *theme.Tokens, text string) {
	ui.Row(c).Height(28).Padding(0, 8).AlignItems(ui.Center).Children(func() {
		display.Text(c, text, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Strong: true})
	})
}

// settingsGroup 一个标题 + 说明 + 控件组
func settingsGroup(c *ui.Context, title, desc string, body func()) {
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true})
		if desc != "" {
			display.Text(c, desc, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		}
		body()
	})
}

// settingsField 表单行：标签 + 右侧提示 + 控件
func settingsField(c *ui.Context, label, hint string, control func()) {
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			display.Text(c, label, display.TextProps{FontSize: FontBody, Strong: true})
			ui.Spacer(c)
			if hint != "" {
				display.Text(c, hint, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			}
		})
		control()
	})
}

// settingsInfoRow 只读信息行：标签 + 等宽值 + 复制按钮
func (app *ChatApp) settingsInfoRow(c *ui.Context, tk *theme.Tokens, label, value string) {
	ui.Row(c).FillWidth().MinHeight(28).AlignItems(ui.Center).Gap(8).Children(func() {
		display.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
		display.Text(c, value, display.TextProps{FontSize: FontSmall, Code: true, Rows: 1})
		ui.Spacer(c)
		if action.ActionIcon(c, lucide.Copy(), action.ActionIconProps{
			Size: theme.Small, Title: "复制 " + label,
		}).Clicked() {
			c.WriteClipboard(value)
		}
	})
}

// settingsStepperRow 数值调节行（减 / 值 / 增）
func (app *ChatApp) settingsStepperRow(c *ui.Context, tk *theme.Tokens, label, hint, value string, dec, inc func()) {
	ui.Row(c).FillWidth().MinHeight(44).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			display.Text(c, label, display.TextProps{FontSize: FontBody, Strong: true})
			display.Text(c, hint, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1})
		})
		ui.Row(c).AlignItems(ui.Center).Gap(2).Shrink(0).Children(func() {
			if action.ActionIcon(c, lucide.Minus(), action.ActionIconProps{
				Size: theme.Small, Title: "减少 " + label,
			}).Clicked() {
				dec()
			}
			ui.Row(c).MinWidth(72).Justify(ui.Center).Children(func() {
				display.Text(c, value, display.TextProps{FontSize: FontBody, Code: true})
			})
			if action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
				Size: theme.Small, Title: "增加 " + label,
			}).Clicked() {
				inc()
			}
		})
	})
}

// permissionModeLabel 权限档位展示名
func permissionModeLabel(mode string) string {
	switch mode {
	case "yolo":
		return "完全访问（YOLO）"
	case "build":
		return "变更前确认"
	case "plan":
		return "计划模式"
	default:
		return "自主模式"
	}
}

// permissionModeDescription 执行策略的简短说明，避免在卡片里再出现一行孤立正文。
func permissionModeDescription(mode string) string {
	switch mode {
	case "yolo":
		return "不再逐项确认工具调用；仅建议在受信任的本地工作区使用。"
	case "build":
		return "写入类工具执行前需要确认，读取与检索直接放行。"
	case "plan":
		return "只做只读探索并先产出计划，批准后才进入执行。"
	default:
		return "按内置规则自动放行低风险操作，危险操作仍会拦截。"
	}
}

// permissionModeTagColor 把权限档位映射到 Lobe 标签语义色。
func permissionModeTagColor(mode string) display.TagColor {
	switch mode {
	case "yolo":
		return display.TagWarning
	case "plan":
		return display.TagInfo
	default:
		return display.TagSuccess
	}
}
