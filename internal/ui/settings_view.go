package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/buildinfo"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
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
	tk := themeutil.Of(c)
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
		back := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
			Variant: action.Text, Size: theme.Middle,
		}).FillWidth().Shrink(0).Justify(ui.Start).Label(locales.SettingsBackToWorkspace())
		back.Children(func() {
			display.Icon(c, lucide.ArrowLeft(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, locales.SettingsBackToWorkspace(), display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		})
		if back.Clicked() {
			app.CloseSettings()
		}

		// 分组导航：唯一纵向滚动区，底部留白把最后一项挡在版本行之外。
		// 用 Lobe 的 ScrollArea（细滚动条 + 滚动时出现），与整个应用的滚动条外观一致；
		// 尺寸仍由这层给出，ScrollArea 自身不带 Grow/Fill。
		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
			ui.Column(c).FillWidth().Gap(10).
				Padding(2, 0, settingsRailBottomGap, 0).Children(func() {
				for _, group := range settingsNavGroups() {
					g := group
					ui.Column(c).Gap(1).Children(func() {
						settingsRailLabel(c, tk, g.Title())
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
			display.Text(c, "CoFellow "+buildinfo.DisplayVersion()+" Native", display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})
	})
}

// settingsNavItem 单个导航项
func (app *ChatApp) settingsNavItem(c *ui.Context, tk *theme.Tokens, section SettingsSectionMeta) {
	active := app.ActiveSettingsSection == section.ID
	label := section.Label()
	row := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: action.Text, Size: theme.Middle,
	}).FillWidth().Justify(ui.Start).Label(label)

	// 打开设置或切换分区时把当前项滚进可视区：归档管理等末位分区在矮窗口里
	// 默认会落在导航滚动区之外，用户看不到高亮项。只滚动一次，不干扰手动滚动。
	if active && app.SettingsDraft.NavScrolledTo != section.ID {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollNearest})
		app.SettingsDraft.NavScrolledTo = section.ID
	}

	if active {
		row.Background(tk.FillSecondary)
	}

	row.Children(func() {
		icon := display.Icon(c, section.Icon(), display.IconProps{Size: display.IconSmall})
		if active {
			icon.TextColor(tk.Text)
		} else {
			icon.TextColor(tk.TextSecondary)
		}
		props := display.TextProps{FontSize: FontBody}
		if active {
			props.Strong = true
		} else {
			props.Type = display.TextSecondary
		}
		display.Text(c, label, props)
	})

	if row.Clicked() {
		// 切换分区时释放语音页的测试麦克风：用户看不到电平条了，
		// 设备不该继续开着。切换到语音页本身不受影响（重新点测试即可）。
		// 渲染期不持 app.mu，这里显式加锁，与 ToggleVoiceMicTest 的
		// 后台回调串行。
		app.mu.Lock()
		app.stopVoiceMicTestLocked()
		app.mu.Unlock()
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
		case SettingsSectionKnowledge:
			app.renderSettingsKnowledge(c, tk)
		case SettingsSectionVoice:
			app.renderSettingsVoice(c, tk)
		case SettingsSectionSkill:
			app.renderSettingsSkills(c, tk)
		case SettingsSectionPlugin:
			app.renderSettingsPlugins(c, tk)
		case SettingsSectionProjects:
			app.renderSettingsProjects(c, tk)
		case SettingsSectionWorktrees:
			app.renderSettingsWorktrees(c, tk)
		case SettingsSectionUsage:
			app.renderSettingsUsage(c, tk)
		case SettingsSectionAppearance:
			app.renderAppearanceSettings(c, tk)
		case SettingsSectionShortcuts:
			app.renderSettingsShortcuts(c, tk)
		case SettingsSectionPersonalization:
			app.renderSettingsPersonalization(c, tk)
		case SettingsSectionAgentBehavior:
			app.renderSettingsAgentBehavior(c, tk)
		case SettingsSectionSubagents:
			app.renderSettingsSubagents(c, tk)
		case SettingsSectionMCP:
			app.renderSettingsMCP(c, tk)
		case SettingsSectionHooks:
			app.renderSettingsHooks(c, tk)
		case SettingsSectionArchives:
			app.renderArchiveManagement(c, tk)
		case SettingsSectionImport:
			app.renderSettingsImport(c, tk)
		case SettingsSectionRemote:
			app.renderSettingsRemote(c, tk)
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
			display.Text(c, locales.SettingsTitle(), display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
			display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true})
		})

		ui.Spacer(c)

		if action.ActionIcon(c, lucide.X(), action.ActionIconProps{
			Size: theme.Small, Title: locales.SettingsCloseSettings(),
		}).Clicked() {
			app.CloseSettings()
		}
	})
}

// ---------------------------------------------------------------- 其他分区

// renderGeneralSection 常规：工作区与数据目录
func (app *ChatApp) renderSettingsGeneral(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	beforeUILanguage := d.UILanguage

	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, locales.SettingsGeneral(), locales.SettingsGeneralIntro())

		// 界面语言：即时生效，不随表单提交。
		settingsCardGroup(c, tk, locales.SettingsUILanguageGroup(), locales.SettingsUILanguageGroupDescription(), func() {
			settingsCardRow(c, locales.SettingsUILanguage(), locales.SettingsUILanguageDescription(), func() {
				field.Select(c, &d.UILanguage, field.SelectProps{
					Variant: field.InputOutlined, Size: formFieldSize,
					Options: []field.SelectOption{
						{Value: config.UILanguageSystem, Label: locales.SettingsUILanguageSystem()},
						{Value: config.UILanguageZhHans, Label: locales.LanguageZhHans()},
						{Value: config.UILanguageEn, Label: locales.LanguageEn()},
					},
				}).Width(180)
			})
		})

		settingsCardGroup(c, tk, locales.SettingsWorkspaceGroup(), locales.SettingsWorkspaceGroupDescription(), func() {
			settingsCardInfoRow(c, tk, locales.SettingsCurrentWorkspace(), d.WorkspaceRoot, func() {
				c.WriteClipboard(d.WorkspaceRoot)
			})
			settingsCardDivider(c, tk)
			settingsCardRow(c, locales.SettingsSwitchRule(), locales.SettingsSwitchRuleDescription(), func() {
				display.Tag(c, locales.SettingsAuto(), display.TagProps{Size: theme.Small, Color: display.TagGray})
			})
		})

		settingsCardGroup(c, tk, locales.SettingsDataDirGroup(), locales.SettingsDataDirGroupDescription(), func() {
			settingsCardInfoRow(c, tk, locales.SettingsDataDir(), d.DataDir, func() {
				c.WriteClipboard(d.DataDir)
			})
			settingsCardDivider(c, tk)
			settingsCardInfoRow(c, tk, locales.SettingsConfigFile(), d.ConfigPath, func() {
				c.WriteClipboard(d.ConfigPath)
			})
			settingsCardDivider(c, tk)
			settingsCardInfoRow(c, tk, locales.SettingsSessionsDir(), config.SessionsDir(), func() {
				c.WriteClipboard(config.SessionsDir())
			})
			settingsCardDivider(c, tk)
			// 日志目录：从图标启动时 stderr 没人接，排障只能靠这里的文件。
			// 打开按钮直接用宿主文件管理器，不引入额外的导出流程。
			settingsCardRow(c, locales.SettingsRunLogs(), locales.SettingsRunLogsDescription(logging.Dir()), func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					if action.Button(c, locales.SettingsExport(), action.ButtonProps{
						Variant: action.Default, Size: theme.Middle,
					}).Clicked() {
						if path, err := logging.ExportTo(""); err != nil {
							app.StatusMessage = locales.SettingsExportLogsFailed(err.Error())
						} else {
							app.StatusMessage = locales.SettingsLogsExported(path)
							openInFileManager(path)
						}
					}
					if action.Button(c, locales.SettingsOpenDirectory(), action.ButtonProps{
						Variant: action.Default, Size: theme.Middle,
					}).Clicked() {
						openInFileManager(logging.Dir())
						app.StatusMessage = locales.SettingsOpenedInFileManager(logging.Dir())
					}
				})
			})
		})

		app.renderNotificationSettings(c, tk)
		app.renderKeepAwakeSettings(c, tk)
		app.renderEditorSessionsSettings(c, tk)
		app.renderCloseBehaviorSettings(c, tk)
	})

	if d.UILanguage != beforeUILanguage {
		app.SetUILanguage(d.UILanguage)
	}
}

// renderSettingsSkills 技能：实现见 settings_skills.go
// renderSettingsPlugins 插件：实现见 settings_plugins.go

// renderSettingsProjects 项目：管理侧栏项目清单（搜索 / 勾选 / 批量移除）

// renderSettingsProjects 项目：管理侧栏项目清单（搜索 / 勾选 / 批量移除）
func (app *ChatApp) renderSettingsProjects(c *ui.Context, tk *theme.Tokens) {
	app.renderProjectManagement(c, tk)
}

// renderUsageSection 使用统计整页（实现见 settings_usage_view.go）。
func (app *ChatApp) renderSettingsUsage(c *ui.Context, tk *theme.Tokens) {
	app.renderUsagePage(c, tk)
}

// ---------------------------------------------------------------- 通用小部件

// settingsScrollBody 非模型分区的统一滚动容器。
// 内容列按 Lobe 设置表单的阅读宽度收敛，避免 900px 以上的设置项横跨整块面板。
func (app *ChatApp) settingsScrollBody(c *ui.Context, body func()) {
	layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
		ui.Column(c).FillWidth().Padding(settingsPagePadding).AlignItems(ui.Center).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(settingsContentMaxWidth).
				Gap(16).Children(body)
		})
	}).FillWidth().Grow(1).Basis(0).MinHeight(0)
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
			Size: theme.Small, Title: locales.SettingsCopyLabel() + label,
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
				Size: theme.Small, Title: locales.SettingsDecreaseLabel() + label,
			}).Clicked() {
				dec()
			}
			ui.Row(c).MinWidth(72).Justify(ui.Center).Children(func() {
				display.Text(c, value, display.TextProps{FontSize: FontBody, Code: true})
			})
			if action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
				Size: theme.Small, Title: locales.SettingsIncreaseLabel() + label,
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
		return locales.SettingsPermissionYolo()
	case "build":
		return locales.SettingsPermissionBuild()
	case "plan":
		return locales.SettingsPermissionPlan()
	default:
		return locales.SettingsPermissionAuto()
	}
}

// permissionModeDescription 执行策略的简短说明，避免在卡片里再出现一行孤立正文。
func permissionModeDescription(mode string) string {
	switch mode {
	case "yolo":
		return locales.SettingsPermissionYoloDescription()
	case "build":
		return locales.SettingsPermissionBuildDescription()
	case "plan":
		return locales.SettingsPermissionPlanDescription()
	default:
		return locales.SettingsPermissionAutoDescription()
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
