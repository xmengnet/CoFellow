package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/config"
)

// 设置弹窗几何常量
const (
	// 面板按窗口比例铺开，但不超过最大尺寸，避免小窗口里只露出一小块
	settingsPanelWidthPercent  float32 = 92
	settingsPanelHeightPercent float32 = 88
	settingsPanelMaxWidth      float32 = 1180
	settingsPanelMaxHeight     float32 = 820
	settingsPanelMinWidth      float32 = 720
	settingsRailWidth          float32 = 208
	settingsProviderRailWidth  float32 = 216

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

	ui.DialogBase(c, &app.SettingsOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.6))

		// 尺寸放在面板自身：百分比相对窗口，再夹在最小/最大尺寸之间。
		// 整个弹窗只保留这一层背景 + 一层描边，内部只靠背景层级与分割线分层。
		panel.WidthPercent(settingsPanelWidthPercent).
			HeightPercent(settingsPanelHeightPercent).
			MinWidth(settingsPanelMinWidth).
			MaxWidth(settingsPanelMaxWidth).
			MaxHeight(settingsPanelMaxHeight).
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
		})
	})
}

// settingsRail 左侧导航栏（可滚动，与原版设置侧栏一致的三段分组）
func (app *ChatApp) settingsRail(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Width(settingsRailWidth).FillHeight().
		Padding(12, 10).Gap(8).Children(func() {
		// ← 返回工作区
		back := ui.ButtonBase(c).FillWidth().Height(32).Shrink(0).Padding(0, 8).Radius(6).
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
		ui.Scroll(c).Vertical().Grow(1).Basis(0).MinHeight(0).Children(func() {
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
		})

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
	row := ui.ButtonBase(c).FillWidth().Height(32).Padding(0, 8).Radius(6).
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
			app.renderSettingsPlanned(c, tk, "键盘快捷键",
				"快捷键注册表与自定义绑定尚未实现。",
				[]string{"命令面板 / 任务搜索快捷键", "键位录制与冲突检测", "一键恢复默认绑定"})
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
		}
	})
}

// settingsHeader 顶栏面包屑与关闭按钮
func (app *ChatApp) settingsHeader(c *ui.Context, tk *theme.Tokens) {
	title := settingsSectionLabel(app.ActiveSettingsSection)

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

// ---------------------------------------------------------------- 模型设置

// renderModelProviderSection 模型设置：标题 + 供应商面板（左栏列表 / 右栏详情或添加页）
func (app *ChatApp) renderModelProviderSection(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Padding(16, 20).Gap(14).Children(func() {
		// 标题行
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				display.Text(c, "模型设置", display.TextProps{FontSize: FontPage, Strong: true})
				display.Text(c, "管理自定义模型供应商，配置后可在聊天时选择使用。", display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
			ui.Spacer(c)

			if action.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{
				Size: theme.Small, Title: "重新载入配置",
			}).Clicked() {
				app.ReloadSettingsDraft()
			}

			addBtn := ui.ButtonBase(c).Height(30).Padding(0, 12).Radius(8).
				Background(tk.Fill).AlignItems(ui.Center).Justify(ui.Start).Gap(6).
				Cursor(ui.CursorPointer).Label("添加供应商")
			if addBtn.Hovered() {
				addBtn.Background(tk.FillSecondary)
			}
			addBtn.Children(func() {
				display.Icon(c, lucide.Plus(), display.IconProps{Size: 13}).TextColor(tk.Text)
				display.Text(c, "添加供应商", display.TextProps{FontSize: FontSmall, Strong: true})
			})
			if addBtn.Clicked() {
				app.SettingsAddProviderOpen = true
			}
		})

		// 供应商面板：唯一一层容器描边（左列表 + 右详情）
		ui.Row(c).Grow(1).Basis(0).MinHeight(0).Radius(12).Clip().
			Background(tk.BgElevated).
			AlignItems(ui.Stretch).Children(func() {
			app.settingsProviderRail(c, tk)
			ui.Box(c).Width(1).FillHeight().Background(tk.BorderSecondary)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).FillHeight().Children(func() {
				if app.SettingsAddProviderOpen {
					app.settingsAddProviderPanel(c, tk)
				} else {
					app.settingsProviderDetail(c, tk)
				}
			})
		})
	})

	app.renderSettingsModelDialog(c, tk)
}

// settingsProviderRail 面板左栏：按分组列出已添加的供应商
func (app *ChatApp) settingsProviderRail(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft

	ui.Column(c).Width(settingsProviderRailWidth).FillHeight().Background(tk.BgContainer).
		Padding(10, 8).Children(func() {
		ui.Scroll(c).Vertical().Fill().Children(func() {
			ui.Column(c).FillWidth().Gap(1).Children(func() {
				list := d.ProviderList()
				if len(list) == 0 {
					ui.Column(c).Padding(8).Children(func() {
						display.Text(c, "还没有供应商", display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption,
						})
					})
				}
				for _, provider := range list {
					app.settingsProviderRailItem(c, tk, provider)
				}
			})
		})
	})
}

// settingsProviderRailItem 左栏供应商条目（图标 + 名称 + 状态圆点）
func (app *ChatApp) settingsProviderRailItem(c *ui.Context, tk *theme.Tokens, p config.ProviderConfig) {
	active := app.SettingsDraft.SelectedProviderID == p.ID

	row := ui.ButtonBase(c).FillWidth().Height(32).Padding(0, 8).Radius(6).
		AlignItems(ui.Center).Justify(ui.Start).Gap(8).
		Cursor(ui.CursorPointer).Label("供应商 " + p.Name)
	if active {
		row.Background(tk.FillSecondary)
	} else if row.Hovered() {
		row.Background(tk.FillTertiary)
	}

	row.Children(func() {
		ui.Icon(c, providerLogo(p.Logo)).Size(16, 16)
		props := display.TextProps{FontSize: FontBody, Rows: 1}
		if active {
			props.Strong = true
		}
		name := display.Text(c, p.Name, props)
		if p.Disabled {
			name.TextColor(tk.TextTertiary)
		}
		ui.Spacer(c)

		dot := tk.TextTertiary
		switch {
		case p.Disabled:
			dot = tk.TextQuaternary
		case p.Ready():
			dot = tk.Success
		case active:
			dot = tk.Warning
		}
		ui.Box(c).Size(6, 6).Radius(3).Background(dot)
	})

	if row.Clicked() && !active {
		app.SettingsDraft.SelectProvider(p.ID)
		app.SettingsDraft.TestResultMessage = ""
		app.SettingsDraft.SaveResultMessage = ""
		app.SettingsAddProviderOpen = false
	}
}

// settingsProviderDetail 面板右栏：供应商配置与模型目录
func (app *ChatApp) settingsProviderDetail(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	p := d.Provider()

	if p == nil {
		ui.Column(c).FillHeight().AlignItems(ui.Center).Justify(ui.Center).Gap(10).Children(func() {
			display.Text(c, "还没有选择供应商", display.TextProps{FontSize: FontBody, Strong: true})
			display.Text(c, "从左侧选择一个供应商，或点击「添加供应商」开始配置。", display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
			if action.Button(c, "添加供应商", action.ButtonProps{Size: theme.Middle}).Clicked() {
				app.SettingsAddProviderOpen = true
			}
		})
		return
	}

	// 面板头
	ui.Row(c).Height(64).Shrink(0).PaddingX(20).AlignItems(ui.Center).Gap(10).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		ui.Box(c).Size(32, 32).Radius(8).Background(tk.Fill).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Icon(c, providerLogo(p.Logo)).Size(20, 20)
		})
		ui.Column(c).Gap(2).MinWidth(0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				if strings.HasPrefix(p.ID, "custom-") {
					// 自定义供应商的名称是可直接编辑的输入框。之前用无边框样式，
					// 看起来和只读文本一模一样，用户根本看不出这里能改名。
					// 这里改成描边输入框并配铅笔图标，明确「可编辑」。
					display.Icon(c, lucide.Pencil(), display.IconProps{Size: 12}).
						TextColor(tk.TextTertiary)
					field.Input(c, &p.Name, field.InputProps{
						Variant: field.InputOutlined, Size: theme.Small, Placeholder: "供应商名称（如 OneAPI 中转）",
					}).Width(200)
				} else {
					display.Text(c, p.Name, display.TextProps{FontSize: FontBody, Strong: true})
				}
				display.Tag(c, protocolLabel(p.Protocol), display.TagProps{Size: theme.Small, Color: display.TagGray})
			})
			display.Text(c, providerStateText(p), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		})
		ui.Spacer(c)
		// 右侧控件组整体不参与压缩：标签、开关、删除按钮都是短文本/定宽控件，
		// 被压缩只会变成「已..」这种不可读的截断（用户截图报障）。
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(10).Children(func() {
			if p.Ready() {
				display.Tag(c, "已就绪", display.TagProps{Size: theme.Small, Color: display.TagSuccess})
			} else {
				display.Tag(c, "未配置", display.TagProps{Size: theme.Small, Color: display.TagWarning})
			}
			settingsToggle(c, tk, !p.Disabled, "启用 "+p.Name, func() {
				app.ToggleProviderEnabled(p.ID)
			})
			if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
				Size: theme.Small, Title: "移除 " + p.Name,
			}).Clicked() {
				app.RemoveDraftProvider(p.ID)
			}
		})
	})

	// 主体
	ui.Scroll(c).Vertical().Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(20).Gap(16).Children(func() {
			settingsField(c, "API 密钥", "仅保存在本地 ~/.cofellow/config.json（0600 权限）", func() {
				// 密钥用密码框：默认掩码，点右侧眼睛才显示明文，避免投屏/截图泄漏。
				field.InputPassword(c, &p.APIKey, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "sk-...",
				}).FillWidth()
			})

			settingsField(c, "接口地址", "支持 OpenAI 兼容与 Anthropic 原生协议", func() {
				field.Input(c, &p.BaseURL, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "https://api.example.com/v1",
				}).FillWidth()
			})

			settingsField(c, "接口协议", "决定请求与流式响应的解析方式", func() {
				field.Select(c, &p.Protocol, field.SelectProps{
					Variant: field.InputOutlined, Size: formFieldSize,
					Options: []field.SelectOption{
						{Value: "openai", Label: "OpenAI 兼容（/chat/completions）"},
						{Value: "anthropic", Label: "Anthropic 原生（/messages）"},
					},
				})
			})

			settingsDivider(c, tk)

			// 模型目录
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					display.Text(c, fmt.Sprintf("模型（%d）", len(p.Models)), display.TextProps{
						FontSize: FontBody, Strong: true,
					})
					ui.Spacer(c)

					fetchLabel := "获取模型列表"
					if d.IsFetchingModels {
						fetchLabel = "获取中..."
					}
					fetchBtn := ui.ButtonBase(c).Height(26).Padding(0, 10).Radius(6).
						Background(tk.Fill).AlignItems(ui.Center).Justify(ui.Start).Gap(4).
						Cursor(ui.CursorPointer).Label("获取模型列表")
					if fetchBtn.Hovered() {
						fetchBtn.Background(tk.FillSecondary)
					}
					fetchBtn.Children(func() {
						display.Icon(c, lucide.RefreshCw(), display.IconProps{Size: 12}).TextColor(tk.Text)
						display.Text(c, fetchLabel, display.TextProps{FontSize: FontSmall})
					})
					if fetchBtn.Clicked() && !d.IsFetchingModels {
						app.FetchProviderModels(p.ID)
					}

					addModel := ui.ButtonBase(c).Height(26).Padding(0, 10).Radius(6).
						Background(tk.Fill).AlignItems(ui.Center).Justify(ui.Start).Gap(4).
						Cursor(ui.CursorPointer).Label("添加模型")
					if addModel.Hovered() {
						addModel.Background(tk.FillSecondary)
					}
					addModel.Children(func() {
						display.Icon(c, lucide.Plus(), display.IconProps{Size: 12}).TextColor(tk.Text)
						display.Text(c, "添加模型", display.TextProps{FontSize: FontSmall})
					})
					if addModel.Clicked() {
						app.OpenModelDialog(p.ID, "")
					}
				})

				if d.FetchResultMessage != "" {
					color := tk.Success
					if !d.FetchSuccess {
						color = tk.Error
					}
					display.Text(c, d.FetchResultMessage, display.TextProps{
						FontSize: FontCaption, Rows: 2,
					}).TextColor(color)
				}

				if len(p.Models) == 0 {
					display.Text(c, "暂无模型，点击「添加模型」补充。", display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					})
				}
				for _, model := range p.Models {
					app.settingsModelRow(c, tk, model)
				}

				if len(p.Models) > 0 {
					display.Text(c, "点击铅笔可修改上下文窗口、输出上限与视觉/工具能力；开关只影响聊天页可选范围。",
						display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 2})
				}
			})

			// 思考强度（仅当模型声明了档位）
			if model, ok := d.ActiveModel(); ok && len(model.ReasoningLevels) > 0 &&
				d.Selection.ModelID == model.ID {
				settingsDivider(c, tk)
				app.settingsReasoningRow(c, tk, model)
			}
		})
	})

	// 面板底栏（测试连接只出现在模型分区）。
	// 固定布局：左侧「测试连接」，右侧「取消 / 保存并生效」。
	// 保存与测试的结果统一走 Toast，不再插在按钮之间——否则提示出现/消失会让按钮横向跳动。
	ui.Row(c).FillWidth().Height(56).Shrink(0).PaddingX(20).AlignItems(ui.Center).Gap(8).
		BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
		label := "测试连接"
		if d.IsTestingConnection {
			label = "测试中..."
		}
		if action.Button(c, label, action.ButtonProps{Size: theme.Middle}).Clicked() && !d.IsTestingConnection {
			app.TestModelConnection()
		}

		ui.Spacer(c)

		if action.Button(c, "取消", action.ButtonProps{Size: theme.Middle}).Clicked() {
			app.CloseSettings()
		}
		if action.Button(c, "保存并生效", action.ButtonProps{
			Variant: action.Primary, Size: theme.Middle,
		}).Clicked() {
			app.SaveSettings()
		}
	})
}

// settingsModelRow 模型目录行：选中态 + 上下文元数据 + 编辑/删除
func (app *ChatApp) settingsModelRow(c *ui.Context, tk *theme.Tokens, model config.ModelSpec) {
	provider := app.SettingsDraft.Provider()
	if provider == nil {
		return
	}
	selected := app.SettingsDraft.Selection.ModelID == model.ID &&
		app.SettingsDraft.Selection.ProviderID == provider.ID

	row := ui.Row(c).FillWidth().Height(38).Radius(6)
	if selected {
		row.Background(tk.Fill)
	}

	row.Children(func() {
		settingsToggle(c, tk, !model.Disabled, "启用模型 "+model.ID, func() {
			app.ToggleModelEnabled(provider.ID, model.ID)
		})

		cell := ui.ButtonBase(c).Grow(1).Basis(0).Height(38).Padding(0, 10).
			AlignItems(ui.Center).Justify(ui.Start).Gap(8).
			Cursor(ui.CursorPointer).Label("模型 " + model.ID)
		cell.Children(func() {
			if selected {
				display.Icon(c, lucide.Check(), display.IconProps{Size: 12}).TextColor(tk.Primary)
			} else {
				ui.Box(c).Size(12, 12)
			}
			name := display.Text(c, model.ID, display.TextProps{FontSize: FontBody, Rows: 1})
			if model.Disabled {
				name.TextColor(tk.TextTertiary)
			}
			if model.SupportsVision {
				display.Tag(c, "视觉", display.TagProps{Size: theme.Small, Color: display.TagGray})
			}
			ui.Spacer(c)
			display.Text(c, modelMetaText(model), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		})
		if cell.Clicked() {
			app.SelectDraftModel(provider.ID, model.ID)
		}

		if action.ActionIcon(c, lucide.Pencil(), action.ActionIconProps{
			Size: theme.Small, Title: "编辑模型 " + model.ID,
		}).Clicked() {
			app.OpenModelDialog(provider.ID, model.ID)
		}
		if action.ActionIcon(c, lucide.X(), action.ActionIconProps{
			Size: theme.Small, Title: "删除模型 " + model.ID,
		}).Clicked() {
			app.DeleteDraftModel(provider.ID, model.ID)
		}
	})
}

// settingsReasoningRow 思考强度档位选择
func (app *ChatApp) settingsReasoningRow(c *ui.Context, tk *theme.Tokens, model config.ModelSpec) {
	levels := config.ReasoningLevelsSorted(model.ReasoningLevels)

	ui.Row(c).FillWidth().AlignItems(ui.Center).MinHeight(40).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			display.Text(c, "思考强度", display.TextProps{FontSize: FontBody, Strong: true})
			display.Text(c, "档位越高，模型在回答前思考得越久", display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})
		ui.Spacer(c)

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
			for _, level := range levels {
				lv := level
				active := app.SettingsDraft.Selection.ReasoningLevel == lv
				btn := ui.ButtonBase(c).Height(26).Padding(0, 12).Radius(13).
					Background(tk.FillTertiary).AlignItems(ui.Center).Justify(ui.Center).
					Cursor(ui.CursorPointer).Label("思考 " + ReasoningLevelLabel(lv))
				if active {
					btn.Background(tk.Primary)
				} else if btn.Hovered() {
					btn.Background(tk.FillSecondary)
				}
				btn.Children(func() {
					props := display.TextProps{FontSize: FontSmall}
					if active {
						props.Strong = true
					}
					display.Text(c, ReasoningLevelLabel(lv), props)
				})
				if btn.Clicked() {
					app.SetDraftReasoning(lv)
				}
			}
		})
	})
}

// settingsAddProviderPanel 面板右栏：添加供应商（内置目录卡片栅格）
func (app *ChatApp) settingsAddProviderPanel(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).FillHeight().Children(func() {
		ui.Row(c).Height(60).Shrink(0).PaddingX(12).AlignItems(ui.Center).Gap(4).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
			if action.ActionIcon(c, lucide.ArrowLeft(), action.ActionIconProps{
				Size: theme.Small, Title: "返回供应商详情",
			}).Clicked() {
				app.SettingsAddProviderOpen = false
			}
			display.Text(c, "添加供应商", display.TextProps{FontSize: FontBody, Strong: true})
		})

		ui.Scroll(c).Vertical().Fill().Children(func() {
			ui.Column(c).FillWidth().Padding(20).Gap(10).Children(func() {
				presets := config.BuiltinProviderPresets
				for i := 0; i < len(presets); i += 2 {
					idx := i
					ui.Row(c).FillWidth().Gap(10).Children(func() {
						app.settingsAddProviderCard(c, tk, presets[idx])
						if idx+1 < len(presets) {
							app.settingsAddProviderCard(c, tk, presets[idx+1])
						} else {
							ui.Box(c).Grow(1).Basis(0)
						}
					})
				}

				// 自定义供应商
				card := ui.ButtonBase(c).FillWidth().Height(62).Padding(0, 14).Radius(10).
					Background(tk.Fill).AlignItems(ui.Center).Justify(ui.Start).Gap(10).
					Cursor(ui.CursorPointer).Label("添加 创建自定义供应商")
				if card.Hovered() {
					card.Background(tk.FillSecondary)
				}
				card.Children(func() {
					ui.Box(c).Size(30, 30).Radius(8).Background(tk.BgContainer).
						AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						display.Icon(c, lucide.Plus(), display.IconProps{Size: 16}).
							TextColor(tk.TextSecondary)
					})
					ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
						display.Text(c, "创建自定义供应商", display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
						display.Text(c, "OneAPI / NewAPI / OpenRouter 等兼容中转", display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
						})
					})
					display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
				})
				if card.Clicked() {
					app.AddCustomProvider()
				}
			})
		})
	})
}

// settingsAddProviderCard 内置供应商预设卡片
func (app *ChatApp) settingsAddProviderCard(c *ui.Context, tk *theme.Tokens, preset config.ProviderPreset) {
	card := ui.ButtonBase(c).Grow(1).Basis(0).Height(62).Padding(0, 14).Radius(10).
		Background(tk.Fill).AlignItems(ui.Center).Justify(ui.Start).Gap(10).
		Cursor(ui.CursorPointer).Label("添加 " + preset.Name)
	if card.Hovered() {
		card.Background(tk.FillSecondary)
	}

	card.Children(func() {
		ui.Box(c).Size(30, 30).Radius(8).Background(tk.BgContainer).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Icon(c, providerLogo(preset.Logo)).Size(20, 20)
		})
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				display.Text(c, preset.Name, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
				display.Tag(c, protocolLabel(preset.Protocol), display.TagProps{
					Size: theme.Small, Color: display.TagGray,
				})
			})
			display.Text(c, presetModelText(preset), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		})
		display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
	})

	if card.Clicked() {
		app.AddProviderFromPreset(preset.ID)
	}
}

// renderSettingsModelDialog 模型新增/编辑弹窗
func (app *ChatApp) renderSettingsModelDialog(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft.ModelDialog
	if !d.Open {
		return
	}

	ui.DialogBase(c, &d.Open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.55))
		panel.Width(460).Radius(12).Clip().Background(tk.BgElevated).
			Border(1, tk.Border).Padding(20).Gap(14)
		panel.Children(func() {
			title := "添加模型"
			if d.Editing != "" {
				title = "编辑模型"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				display.Text(c, title, display.TextProps{FontSize: FontTitle, Strong: true})
				ui.Spacer(c)
				if action.ActionIcon(c, lucide.X(), action.ActionIconProps{
					Size: theme.Small, Title: "关闭模型弹窗",
				}).Clicked() {
					app.CloseModelDialog()
				}
			})

			settingsField(c, "模型 ID", "调用接口时使用的 model 字段", func() {
				field.Input(c, &d.ID, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "deepseek-chat",
				}).FillWidth()
			})
			settingsField(c, "展示名称", "留空时直接显示模型 ID", func() {
				field.Input(c, &d.Name, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "DeepSeek Chat",
				}).FillWidth()
			})

			ui.Row(c).FillWidth().Gap(12).Children(func() {
				ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
					display.Text(c, "上下文窗口 (tokens)", display.TextProps{FontSize: FontSmall, Strong: true})
					width := fmt.Sprintf("%d", d.Context)
					field.Input(c, &width, field.InputProps{
						Variant: field.InputOutlined, Size: formFieldSize,
					}).FillWidth()
				})
				ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
					display.Text(c, "最大输出 (tokens)", display.TextProps{FontSize: FontSmall, Strong: true})
					output := fmt.Sprintf("%d", d.Output)
					field.Input(c, &output, field.InputProps{
						Variant: field.InputOutlined, Size: formFieldSize,
					}).FillWidth()
				})
			})

			ui.Row(c).FillWidth().Gap(18).Children(func() {
				app.settingsCheckbox(c, "支持视觉", &d.Vision)
				app.settingsCheckbox(c, "支持工具调用", &d.Tools)
				app.settingsCheckbox(c, "支持思考档位", &d.Reasoning)
			})

			if d.Error != "" {
				display.Text(c, d.Error, display.TextProps{FontSize: FontCaption}).TextColor(tk.Error)
			}

			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				if action.Button(c, "取消", action.ButtonProps{Size: theme.Middle}).Clicked() {
					app.CloseModelDialog()
				}
				if action.Button(c, "保存", action.ButtonProps{
					Variant: action.Primary, Size: theme.Middle,
				}).Clicked() {
					app.CommitModelDialog()
				}
			})
		})
	})
}

// settingsToggle 开关控件：直接复用 Lobe 的 choice.Switch。
//
// 旧实现是自绘 36×20 轨道 + 16 圆钮 + 手写阴影，和插件市场页的 choice.Switch
// 并存，同一个「开关」在应用里有两套尺寸与两套动效（用户反馈 UI 割裂）。
// 这里保留原有的「回调式」调用契约（onClick 由调用方决定写哪份状态），
// 但把视觉与交互交给库：Switch 自己处理悬停、按下与滑块位移过渡。
func settingsToggle(c *ui.Context, tk *theme.Tokens, on bool, label string, onClick func()) {
	// Switch 绑定指针并原地取反，所以先记下原值，Changed 后按「取反」语义回调。
	value := on
	sw := choice.Switch(c, &value, choice.SwitchProps{Size: theme.Middle}).
		Label(label)
	if sw.Changed() {
		onClick()
	}
}

// settingsCheckbox 勾选项：复用 Lobe 的 choice.Checkbox（含勾选图形与过渡）。
func (app *ChatApp) settingsCheckbox(c *ui.Context, label string, value *bool) {
	choice.Checkbox(c, value, label, choice.CheckboxProps{})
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

// renderSkillsSection 技能：内置工具与技能扫描目录
func (app *ChatApp) renderSettingsSkills(c *ui.Context, tk *theme.Tokens) {
	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, "技能", "技能是 Agent 可复用的流程说明；启动时从工作区与用户级目录汇总加载。")

		settingsCardGroup(c, tk, "内置工具", "运行时已注册的核心工具，随每轮对话提供给模型。", func() {
			ui.Column(c).FillWidth().Gap(6).Padding(settingsRowPaddingY, settingsRowPaddingX).Children(func() {
				display.Text(c, "工具清单", display.TextProps{FontSize: FontBody})
				ui.Text(c, "read  write  edit  diff  bash  glob  grep\n"+
					"Skill  EnterPlanMode  ExitPlanMode  AskUserQuestion\n"+
					"Agent  SendMessage  CronCreate  CronList  CronDelete\n"+
					"OffPeakCreate  OffPeakList").
					Font("monospace").FontSize(FontSmall).LineHeight(1.7).
					TextColor(tk.TextSecondary).Selectable()
			})
		})

		settingsCardGroup(c, tk, "技能扫描目录", "启动时自动加载的 SKILL.md 目录，按优先级依次扫描。", func() {
			settingsCardInfoRow(c, tk, "工作区", "<workspace>/.agents/skills", func() {
				c.WriteClipboard("<workspace>/.agents/skills")
			})
			settingsCardDivider(c, tk)
			settingsCardInfoRow(c, tk, "工作区私有", "<workspace>/.cofellow/skills", func() {
				c.WriteClipboard("<workspace>/.cofellow/skills")
			})
			settingsCardDivider(c, tk)
			userSkills := filepath.Join(app.SettingsDraft.DataDir, "skills")
			settingsCardInfoRow(c, tk, "用户级", userSkills, func() {
				c.WriteClipboard(userSkills)
			})
		})
	})
}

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

// settingsDivider 分区内分割线。
// 颜色统一用 FillSecondary 而不是 BorderSecondary：深色主题下 1px 的
// BorderSecondary 与底色几乎同色，分隔线等于没画（与 settingsCardDivider 保持一致，
// 应用内不再出现「同一种线两种可见度」）。
func settingsDivider(c *ui.Context, tk *theme.Tokens) {
	ui.Box(c).FillWidth().Height(1).Background(tk.FillSecondary)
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
