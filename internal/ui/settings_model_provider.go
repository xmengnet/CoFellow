package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/config"
)

// 本文件承载「设置 → 模型设置」分区，版式见 docs/settings-spec.md §11。
//
// 结构对齐原生 ZCode 的 ModelProviderSection：左侧供应商导航（按启用状态分两组）
// + 右侧详情（页头 + 连接 + API 密钥 + 模型目录卡片），中间只有一条竖线；
// 整块内容直接铺在设置弹窗的底色上，不再套第二层带描边的面板。

// modelProviderRailGroup 导航分组。
type modelProviderRailGroup struct {
	title     string
	providers []config.ProviderConfig
}

// modelProviderGroups 把草稿里的供应商按启用状态分成两组。
//
// 不按「已添加 / 内置」分组：本应用的配置里所有内置预设始终存在（默认启用或停用），
// 「已添加」对每个条目都成立，分组会退化成永远只有一组，还误导用户以为剩下那些
// 目录条目尚未加入。按启用状态分组才是用户真正要区分的两堆。
func modelProviderGroups(d *SettingsDraft) []modelProviderRailGroup {
	var enabled, disabled []config.ProviderConfig
	for _, p := range d.Providers {
		if p.Disabled {
			disabled = append(disabled, p)
		} else {
			enabled = append(enabled, p)
		}
	}
	var groups []modelProviderRailGroup
	if len(enabled) > 0 {
		groups = append(groups, modelProviderRailGroup{title: "已启用", providers: enabled})
	}
	if len(disabled) > 0 {
		groups = append(groups, modelProviderRailGroup{title: "已停用", providers: disabled})
	}
	return groups
}

// renderModelProviderSection 模型设置：供应商导航 + 详情 / 添加供应商。
func (app *ChatApp) renderModelProviderSection(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		// 顶部说明与动作栏：与原生一致，说明占左侧、刷新与新增靠右。
		ui.Row(c).FillWidth().Shrink(0).Padding(16, 20, 12, 20).AlignItems(ui.Center).Gap(12).
			Children(func() {
				display.Text(c,
					"管理自定义模型供应商，配置后可在聊天时选择使用。",
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 1},
				).Grow(1).Basis(0).MinWidth(0)

				app.modelProviderHeaderActions(c, tk)
			})

		ui.Row(c).Grow(1).Basis(0).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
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

// modelProviderHeaderActions 右上动作组：刷新配置 + 添加供应商。
func (app *ChatApp) modelProviderHeaderActions(c *ui.Context, tk *theme.Tokens) {
	refresh := ui.ButtonBase(c).Size(28, 28).Radius(tk.BorderRadius).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).
		Cursor(ui.CursorPointer).Label("重新载入模型配置")
	if refresh.Hovered() {
		refresh.Background(tk.FillTertiary)
	}
	refresh.Children(func() {
		display.Icon(c, lucide.RefreshCw(), display.IconProps{Size: 14}).TextColor(tk.TextSecondary)
	})
	overlay.Tooltip(c, refresh, "重新载入配置", overlay.TooltipProps{Placement: overlay.Bottom})
	if refresh.Clicked() {
		app.ReloadSettingsDraft()
	}

	// 添加供应商：用 Lobe 的 Primary 按钮，视觉上比旧的自绘灰底按钮更像主操作。
	if action.Button(c, "添加供应商", action.ButtonProps{Variant: action.Primary, Size: theme.Middle}).
		Clicked() {
		app.SettingsAddProviderOpen = true
		app.SettingsProviderMenuOpen = false
	}
}

// settingsProviderRail 左栏：分组标题 + 供应商条目（32px 高，选中用 FillSecondary）。
func (app *ChatApp) settingsProviderRail(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft

	ui.Column(c).Width(app.settingsProviderRailWidthSpan(c)).FillHeight().Shrink(0).
		Padding(4, 8, 12, 8).Children(func() {
		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				groups := modelProviderGroups(d)
				if len(groups) == 0 {
					ui.Column(c).Padding(8).Children(func() {
						display.Text(c, "还没有供应商", display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall,
						})
					})
					return
				}
				for _, group := range groups {
					g := group
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						ui.Row(c).Height(26).Padding(0, 8).AlignItems(ui.Center).Children(func() {
							display.Text(c, g.title, display.TextProps{
								Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
							})
						})
						for _, provider := range g.providers {
							app.settingsProviderRailItem(c, tk, provider)
						}
					})
				}
			})
		}).Grow(1).Basis(0).MinHeight(0)
	})
}

// settingsProviderRailItem 左栏条目：logo + 名称 + 右侧状态点。
func (app *ChatApp) settingsProviderRailItem(c *ui.Context, tk *theme.Tokens, p config.ProviderConfig) {
	active := app.SettingsDraft.SelectedProviderID == p.ID

	row := ui.ButtonBase(c).FillWidth().Height(32).Padding(0, 8).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Justify(ui.Start).Gap(8).
		Cursor(ui.CursorPointer).Label("供应商 " + p.Name)
	if active {
		row.Background(tk.FillSecondary)
	} else if row.Hovered() {
		row.Background(tk.FillTertiary)
	}

	row.Children(func() {
		ui.Icon(c, providerConfigLogo(&p)).Size(16, 16)
		name := display.Text(c, p.Name, display.TextProps{FontSize: FontBody, Rows: 1})
		name.Grow(1).Basis(0).MinWidth(0)
		switch {
		case p.Disabled:
			name.TextColor(tk.TextTertiary)
		case active:
			name.TextColor(tk.Text)
		default:
			name.TextColor(tk.TextSecondary)
		}
		ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(providerStatusColor(tk, p, active))
	})

	if row.Clicked() && !active {
		app.SettingsDraft.SelectProvider(p.ID)
		app.SettingsDraft.TestResultMessage = ""
		app.SettingsDraft.SaveResultMessage = ""
		app.SettingsAddProviderOpen = false
		app.SettingsProviderMenuOpen = false
		app.SettingsProviderRename = false
	}
}

// providerStatusColor 导航条目右侧状态点。
func providerStatusColor(tk *theme.Tokens, p config.ProviderConfig, active bool) ui.Color {
	switch {
	case p.Disabled:
		return tk.TextQuaternary
	case p.Ready():
		return tk.Success
	case active:
		return tk.Warning
	default:
		return tk.TextTertiary
	}
}

// settingsProviderDetail 右栏：页头 + 可滚动表单 + 固定底栏。
func (app *ChatApp) settingsProviderDetail(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft
	p := d.Provider()

	if p == nil {
		app.settingsProviderEmptyState(c, tk)
		return
	}

	app.settingsProviderHeader(c, tk, p)

	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
			// 内容列限宽：1920 上面板能到 1600，表单不限宽时标签与输入框会相距
			// 一千多像素，读起来像两张表。左对齐而不是居中：左侧紧邻供应商导航，
			// 居中会在导航与表单之间留出一条空带。
			ui.Column(c).FillWidth().AlignItems(ui.Start).Padding(16, 20, 20, 20).Children(func() {
				ui.Column(c).FillWidth().MaxWidth(settingsContentMaxWidth).Gap(16).Children(func() {
					app.settingsProviderConnection(c, tk, p)
					settingsDivider(c, tk)
					app.settingsProviderModels(c, tk, p)
				})
			})
		}).Grow(1).Basis(0).MinHeight(0)
	})

	app.settingsModelFooter(c, tk)
}

// settingsProviderEmptyState 没有选中供应商时的空态。
func (app *ChatApp) settingsProviderEmptyState(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).FillHeight().AlignItems(ui.Center).Justify(ui.Center).Gap(10).Children(func() {
		display.Icon(c, lucide.Box(), display.IconProps{Size: 28}).TextColor(tk.TextTertiary)
		display.Text(c, "还没有选择供应商", display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, "从左侧选择一个供应商，或点击「添加供应商」开始配置。",
			display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 2})
		if action.Button(c, "添加供应商", action.ButtonProps{Variant: action.Primary, Size: theme.Middle}).
			Clicked() {
			app.SettingsAddProviderOpen = true
		}
	})
}

// settingsProviderHeader 详情页头：logo + 名称（自定义可原地改名）+ 协议标签，
// 右侧是启用开关与「⋯」菜单（重命名 / 移除）。底部一行状态说明。
func (app *ChatApp) settingsProviderHeader(c *ui.Context, tk *theme.Tokens, p *config.ProviderConfig) {
	isCustom := strings.HasPrefix(p.ID, "custom-")

	ui.Row(c).FillWidth().Shrink(0).Padding(14, 20).AlignItems(ui.Center).Gap(10).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		ui.Box(c).Size(32, 32).Shrink(0).Radius(tk.BorderRadius).Background(tk.Fill).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Icon(c, providerConfigLogo(p)).Size(20, 20)
		})

		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				if isCustom && app.SettingsProviderRename {
					// 改名是显式编辑态：描边输入框 + 明确的「完成」动作，
					// 不再用无边框输入框混在文本里（旧版用户看不出能改）。
					nameInput := field.Input(c, &p.Name, field.InputProps{
						Variant: field.InputOutlined, Size: theme.Small,
						Placeholder: "供应商名称（如 OneAPI 中转）",
					}).Width(220)
					if action.Button(c, "完成", action.ButtonProps{Size: theme.Small}).Clicked() ||
						nameInput.Submitted() {
						app.SettingsProviderRename = false
					}
				} else {
					display.Text(c, p.Name, display.TextProps{
						FontSize: FontTitle, Strong: true, Rows: 1,
					}).Grow(1).Basis(0).MinWidth(0)
				}
				display.Tag(c, protocolLabel(p.Protocol), display.TagProps{
					Size: theme.Small, Color: display.TagGray,
				})
			})
			display.Text(c, providerStateText(p), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		})

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			if p.Ready() {
				display.Tag(c, "已就绪", display.TagProps{Size: theme.Small, Color: display.TagSuccess})
			} else if !p.Disabled {
				display.Tag(c, "未配置", display.TagProps{Size: theme.Small, Color: display.TagWarning})
			}
			settingsToggle(c, tk, !p.Disabled, "启用供应商 "+p.Name, func() {
				app.ToggleProviderEnabled(p.ID)
			})
			app.settingsProviderMenu(c, tk, p)
		})
	})
}

// settingsProviderMenu 页头「⋯」菜单：重命名（仅自定义）/ 移除。
func (app *ChatApp) settingsProviderMenu(c *ui.Context, tk *theme.Tokens, p *config.ProviderConfig) {
	isCustom := strings.HasPrefix(p.ID, "custom-")
	items := []overlay.MenuItem{
		{Key: "remove", Label: "移除供应商", Icon: lucide.Trash2(), Danger: true},
	}
	if isCustom {
		items = append([]overlay.MenuItem{
			{Key: "rename", Label: "重命名", Icon: lucide.Pencil()},
			{Divider: true},
		}, items...)
	}

	chosen := overlay.DropdownMenu(c, &app.SettingsProviderMenuOpen,
		overlay.DropdownMenuProps{Items: items},
		func(t ui.Element) {
			t.Size(28, 28).Radius(tk.BorderRadius).Shrink(0).
				AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).
				Label("供应商操作 " + p.Name)
			if t.Hovered() {
				t.Background(tk.FillTertiary)
			}
			t.Children(func() {
				display.Icon(c, lucide.MoreHorizontal(), display.IconProps{Size: 14}).
					TextColor(tk.TextSecondary)
			})
		})

	switch chosen {
	case "rename":
		app.SettingsProviderRename = true
	case "remove":
		app.RemoveDraftProvider(p.ID)
		app.SettingsProviderMenuOpen = false
		app.SettingsProviderRename = false
	}
}

// settingsProviderConnection 连接与鉴权字段：接口地址占整行，
// 接口协议与 API 密钥各占半行（窄面板里右对齐定宽控件会把长 URL 挤成省略号）。
func (app *ChatApp) settingsProviderConnection(c *ui.Context, tk *theme.Tokens, p *config.ProviderConfig) {
	ui.Column(c).FillWidth().Gap(12).Children(func() {
		settingsFieldLabel(c, "连接", "凭据仅保存在本地 ~/.cofellow/config.json（0600 权限）")

		settingsFormField(c, "接口地址", "支持 OpenAI 兼容与 Anthropic 原生协议", func() {
			field.Input(c, &p.BaseURL, field.InputProps{
				Variant: field.InputOutlined, Size: formFieldSize,
				Placeholder: "https://api.example.com/v1",
			}).FillWidth()
		})

		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				// 半宽列里不写右侧提示：它会紧贴右列的标签，读成一串。
				settingsFormField(c, "接口协议", "", func() {
					field.Select(c, &p.Protocol, field.SelectProps{
						Variant: field.InputOutlined, Size: formFieldSize,
						Options: []field.SelectOption{
							{Value: "openai", Label: "OpenAI 兼容"},
							{Value: "anthropic", Label: "Anthropic 原生"},
						},
					}).FillWidth()
				})
			})
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsFormField(c, "API 密钥", "", func() {
					field.InputPassword(c, &p.APIKey, field.InputProps{
						Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "sk-...",
					}).FillWidth()
				})
			})
		})

		if app.SettingsDraft.FetchResultMessage != "" {
			messageColor := tk.Success
			if !app.SettingsDraft.FetchSuccess {
				messageColor = tk.Error
			}
			display.Text(c, app.SettingsDraft.FetchResultMessage, display.TextProps{
				FontSize: FontCaption, Rows: 2,
			}).TextColor(messageColor)
		}
	})
}

// settingsProviderModels 模型目录：标题行（计数 + 获取列表 + 添加）+ 卡片列表。
func (app *ChatApp) settingsProviderModels(c *ui.Context, tk *theme.Tokens, p *config.ProviderConfig) {
	d := &app.SettingsDraft

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, fmt.Sprintf("模型（%d）", len(p.Models)), display.TextProps{
				FontSize: FontSmall, Strong: true, Type: display.TextSecondary,
			})
			ui.Spacer(c)

			fetchLabel := "获取列表"
			if d.IsFetchingModels {
				fetchLabel = "获取中..."
			}
			fetch := ui.ButtonBase(c).Height(26).Padding(0, 10).Radius(tk.BorderRadiusSM).Shrink(0).
				Background(tk.Fill).AlignItems(ui.Center).Justify(ui.Start).Gap(4).
				Cursor(ui.CursorPointer).Label("获取模型列表")
			if fetch.Hovered() {
				fetch.Background(tk.FillSecondary)
			}
			fetch.Children(func() {
				display.Icon(c, lucide.RefreshCw(), display.IconProps{Size: 12}).TextColor(tk.Text)
				display.Text(c, fetchLabel, display.TextProps{FontSize: FontCaption})
			})
			if fetch.Clicked() && !d.IsFetchingModels {
				app.FetchProviderModels(p.ID)
			}

			addModel := ui.ButtonBase(c).Height(26).Padding(0, 10).Radius(tk.BorderRadiusSM).Shrink(0).
				Background(tk.Fill).AlignItems(ui.Center).Justify(ui.Start).Gap(4).
				Cursor(ui.CursorPointer).Label("添加模型")
			if addModel.Hovered() {
				addModel.Background(tk.FillSecondary)
			}
			addModel.Children(func() {
				display.Icon(c, lucide.Plus(), display.IconProps{Size: 12}).TextColor(tk.Text)
				display.Text(c, "添加模型", display.TextProps{FontSize: FontCaption})
			})
			if addModel.Clicked() {
				app.OpenModelDialog(p.ID, "")
			}
		})

		if len(p.Models) == 0 {
			ui.Row(c).FillWidth().Padding(12, 14).Radius(tk.BorderRadius).Gap(8).
				Border(1, tk.BorderSecondary).AlignItems(ui.Center).Children(func() {
				display.Icon(c, lucide.Info(), display.IconProps{Size: 14}).TextColor(tk.TextTertiary)
				display.Text(c, "暂无模型。可点「获取列表」从接口导入，或「添加模型」手工填写。",
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 2})
			})
			return
		}

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			for _, model := range p.Models {
				app.settingsModelCard(c, tk, model)
			}
		})
	})
}

// settingsModelCard 单个模型一行卡片：开关 → ID → 元标签 → 操作。
// 卡片自带表面与描边，让「模型」与上方连接字段在视觉上分成两块。
//
// 元标签是可选的富余信息：面板窄到放不下时整段收起，把宽度让给模型 ID。
// 旧版把开关 + ID + 元数据 + 两个图标塞进一行，900px 窗口里 ID 直接被挤成「…」。
func (app *ChatApp) settingsModelCard(c *ui.Context, tk *theme.Tokens, model config.ModelSpec) {
	provider := app.SettingsDraft.Provider()
	if provider == nil {
		return
	}
	selected := app.SettingsDraft.Selection.ModelID == model.ID &&
		app.SettingsDraft.Selection.ProviderID == provider.ID

	card := ui.Row(c).FillWidth().MinHeight(44).Padding(6, 12).Radius(tk.BorderRadius).
		Background(tk.BgElevated).Border(1, tk.BorderSecondary).
		AlignItems(ui.Center).Gap(10).ClipX()
	if selected {
		card.Border(1, tk.Border)
	}

	card.Children(func() {
		settingsToggle(c, tk, !model.Disabled, "启用模型 "+model.ID, func() {
			app.ToggleModelEnabled(provider.ID, model.ID)
		})

		// 模型 ID 是选择入口：整段可点，选中时前置勾选。
		cell := ui.ButtonBase(c).Grow(1).Basis(0).MinWidth(0).Height(28).Padding(0, 6).
			Radius(tk.BorderRadiusSM).AlignItems(ui.Center).Justify(ui.Start).Gap(6).
			Cursor(ui.CursorPointer).Label("选择模型 " + model.ID)
		cell.Children(func() {
			if selected {
				display.Icon(c, lucide.Check(), display.IconProps{Size: 13}).TextColor(tk.Primary)
			}
			display.Text(c, modelMetaName(model), display.TextProps{
				FontSize: FontBody, Code: true, Rows: 1,
			}).Grow(1).Basis(0).MinWidth(0)
		})
		if cell.Clicked() {
			app.SelectDraftModel(provider.ID, model.ID)
		}

		if app.settingsModelBadgesVisible(c) {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
				for _, badge := range modelBadges(model) {
					modelBadge(c, tk, badge)
				}
			})
		}

		if action.ActionIcon(c, lucide.Pencil(), action.ActionIconProps{
			Size: theme.Small, Title: "编辑模型 " + model.ID,
		}).Clicked() {
			app.OpenModelDialog(provider.ID, model.ID)
		}
		if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
			Size: theme.Small, Title: "删除模型 " + model.ID, Danger: true,
		}).Clicked() {
			app.DeleteDraftModel(provider.ID, model.ID)
		}
	})
}

// modelMetaName 卡片主标签：一律用模型 ID（见 model_label.go）。
// 展示名与 ID 不同时追加在 ID 之后，不再另起一行挤压元标签。
func modelMetaName(m config.ModelSpec) string {
	return modelLabel(m.ID)
}

// modelBadges 元标签：上下文 / 输出 / 视觉 / 思考 / 无工具。
func modelBadges(m config.ModelSpec) []string {
	var out []string
	if m.ContextWindow > 0 {
		out = append(out, "上下文 "+formatTokenCount(m.ContextWindow))
	}
	if m.MaxOutputTokens > 0 {
		out = append(out, "输出 "+formatTokenCount(m.MaxOutputTokens))
	}
	if m.SupportsVision {
		out = append(out, "视觉")
	}
	if len(m.ReasoningLevels) > 0 {
		out = append(out, "思考")
	}
	if !m.SupportsTools {
		out = append(out, "无工具")
	}
	return out
}

// modelBadge 卡片上的小号元标签：11px、2px 圆角、FillTertiary 底。
func modelBadge(c *ui.Context, tk *theme.Tokens, label string) {
	ui.Row(c).Shrink(0).Height(18).Padding(0, 6).Radius(tk.BorderRadiusXS).
		Background(tk.FillTertiary).AlignItems(ui.Center).Children(func() {
		display.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
	})
}

// settingsAddProviderPanel 右栏的「添加供应商」二级视图：返回条 + 两列卡片栅格。
func (app *ChatApp) settingsAddProviderPanel(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).FillHeight().Children(func() {
		ui.Row(c).Height(56).Shrink(0).Padding(0, 20).AlignItems(ui.Center).Gap(8).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
			back := ui.ButtonBase(c).Height(28).Padding(0, 8).Radius(tk.BorderRadiusSM).
				AlignItems(ui.Center).Justify(ui.Start).Gap(4).
				Cursor(ui.CursorPointer).Label("返回供应商详情")
			if back.Hovered() {
				back.Background(tk.FillTertiary)
			}
			back.Children(func() {
				display.Icon(c, lucide.ArrowLeft(), display.IconProps{Size: 13}).TextColor(tk.TextSecondary)
				display.Text(c, "返回", display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			})
			if back.Clicked() {
				app.SettingsAddProviderOpen = false
			}
			display.Text(c, "添加供应商", display.TextProps{FontSize: FontBody, Strong: true})
		})

		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
			ui.Column(c).FillWidth().AlignItems(ui.Start).Padding(16, 20, 20, 20).Children(func() {
				ui.Column(c).FillWidth().MaxWidth(settingsContentMaxWidth).Gap(10).Children(func() {
					display.Text(c, "选择内置目录里的供应商，或创建一个兼容任意中转的自定义供应商。",
						display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 2})

					presets := config.BuiltinProviderPresets
					for i := 0; i < len(presets); i += 2 {
						idx := i
						ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Start).Children(func() {
							app.settingsAddProviderCard(c, tk, presets[idx])
							if idx+1 < len(presets) {
								app.settingsAddProviderCard(c, tk, presets[idx+1])
							} else {
								ui.Box(c).Grow(1).Basis(0)
							}
						})
					}

					app.settingsAddProviderCustomCard(c, tk)
				})
			})
		}).Grow(1).Basis(0).MinHeight(0)
	})
}

// settingsAddProviderCard 预设卡片：logo + 名称与协议标签 + 模型摘要 + 右侧箭头。
// 内部所有文本都限制行数并用 Grow/Basis(0) 占位，卡片自身不会被长模型名撑开。
func (app *ChatApp) settingsAddProviderCard(c *ui.Context, tk *theme.Tokens, preset config.ProviderPreset) {
	existing := app.SettingsDraft.ProviderByID(preset.ID)

	card := ui.ButtonBase(c).Grow(1).Basis(0).MinWidth(0).Height(64).Padding(0, 14).Radius(10).
		Background(tk.BgElevated).Border(1, tk.BorderSecondary).
		AlignItems(ui.Center).Justify(ui.Start).Gap(10).
		Cursor(ui.CursorPointer).Label("添加 " + preset.Name)
	if card.Hovered() {
		card.Background(tk.FillTertiary)
	}

	card.Children(func() {
		ui.Box(c).Size(32, 32).Shrink(0).Radius(tk.BorderRadius).Background(tk.Fill).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Icon(c, providerLogo(preset.Logo)).Size(20, 20)
		})
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				display.Text(c, preset.Name, display.TextProps{
					FontSize: FontBody, Strong: true, Rows: 1,
				}).Grow(1).Basis(0).MinWidth(0)
				display.Tag(c, protocolLabel(preset.Protocol), display.TagProps{
					Size: theme.Small, Color: display.TagGray,
				})
			})
			display.Text(c, presetModelText(preset), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		})
		// 内置预设默认就在配置里，所以「已添加」对每张卡都成立，没有信息量；
		// 只有已经存在但被停用时才需要一个状态标签说明「再点一次只是选中它」。
		if existing != nil && existing.Disabled {
			display.Tag(c, "已停用", display.TagProps{Size: theme.Small, Color: display.TagWarning})
		}
		display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
	})

	if card.Clicked() {
		app.AddProviderFromPreset(preset.ID)
	}
}

// settingsAddProviderCustomCard 自定义供应商入口（整行卡片）。
func (app *ChatApp) settingsAddProviderCustomCard(c *ui.Context, tk *theme.Tokens) {
	card := ui.ButtonBase(c).FillWidth().Height(64).Padding(0, 14).Radius(10).
		Background(tk.BgElevated).Border(1, tk.BorderSecondary).
		AlignItems(ui.Center).Justify(ui.Start).Gap(10).
		Cursor(ui.CursorPointer).Label("创建自定义供应商")
	if card.Hovered() {
		card.Background(tk.FillTertiary)
	}
	card.Children(func() {
		ui.Box(c).Size(32, 32).Shrink(0).Radius(tk.BorderRadius).Background(tk.Fill).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			display.Icon(c, lucide.Plus(), display.IconProps{Size: 16}).TextColor(tk.TextSecondary)
		})
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			display.Text(c, "创建自定义供应商", display.TextProps{
				FontSize: FontBody, Strong: true, Rows: 1,
			})
			display.Text(c, "OneAPI / NewAPI / OpenRouter 等兼容中转", display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		})
		display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
	})
	if card.Clicked() {
		app.AddCustomProvider()
	}
}

// settingsModelFooter 模型分区专属底栏：左「测试连接」，右「取消 / 保存并生效」。
// 其他分区不出现底栏（见 docs/settings-spec.md §11.2 第 7 条）。
func (app *ChatApp) settingsModelFooter(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft

	ui.Row(c).FillWidth().Height(56).Shrink(0).Padding(0, 20).AlignItems(ui.Center).Gap(8).
		BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
		testLabel := "测试连接"
		if d.IsTestingConnection {
			testLabel = "测试中..."
		}
		if action.Button(c, testLabel, action.ButtonProps{Size: theme.Middle}).Clicked() &&
			!d.IsTestingConnection {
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

// settingsFieldLabel 分区内的小标题（12px 次要色粗体），用于给一组字段命名。
func settingsFieldLabel(c *ui.Context, title, hint string) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		display.Text(c, title, display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
		})
		ui.Spacer(c)
		if hint != "" {
			display.Text(c, hint, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		}
	})
}

// settingsFormField 字段：标题在上，控件整行填满在下（不再用 label 左 / 控件右）。
func settingsFormField(c *ui.Context, label, hint string, control func()) {
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, label, display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
			})
			ui.Spacer(c)
			if hint != "" {
				display.Text(c, hint, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				})
			}
		})
		control()
	})
}

// settingsToggle 开关控件：直接复用 Lobe 的 choice.Switch。
//
// 保留「回调式」调用契约（onClick 由调用方决定写哪份状态），视觉与交互交给库：
// Switch 自己处理悬停、按下与滑块位移过渡。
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

// settingsDivider 分区内分割线。
// 颜色统一用 FillSecondary 而不是 BorderSecondary：深色主题下 1px 的
// BorderSecondary 与底色几乎同色，分隔线等于没画。
func settingsDivider(c *ui.Context, tk *theme.Tokens) {
	ui.Box(c).FillWidth().Height(1).Background(tk.FillSecondary)
}

// renderSettingsModelDialog 模型新增/编辑弹窗。
//
// 版式重排（2026-11-20）：旧版字段标题与控件上下紧贴、上下文/输出两列没有说明、
// 三个勾选项挤成一行，读起来像一张没分组的大表单。现在按「标识 → 容量 → 能力」
// 三段组织：段标题 12px 次要色粗体，字段标签与控件同列，两个数值框各带单位说明，
// 能力开关放在带描边的行卡片里，底部操作右对齐。
func (app *ChatApp) renderSettingsModelDialog(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft.ModelDialog
	if !d.Open {
		return
	}
	// 用户没动过输入框时，每帧把 int 事实投影到浮点镜像，
	// 保证界面显示的是真实值而不是上一次的残留。
	d.syncModelDialogNumbers()

	appModal(c, &d.Open, 480, func() {
		title := "添加模型"
		if d.Editing != "" {
			title = "编辑模型"
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				display.Text(c, title, display.TextProps{FontSize: FontTitle, Strong: true})
				display.Text(c, "模型属于当前供应商，保存后可在聊天页选择。", display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				})
			})
			ui.Spacer(c)
			if action.ActionIcon(c, lucide.X(), action.ActionIconProps{
				Size: theme.Small, Title: "关闭模型弹窗",
			}).Clicked() {
				app.CloseModelDialog()
			}
		})

		// 段 1：标识
		settingsFieldLabel(c, "标识", "")
		settingsFormField(c, "模型 ID", "调用接口时使用的 model 字段", func() {
			field.Input(c, &d.ID, field.InputProps{
				Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "deepseek-chat",
			}).FillWidth()
		})
		settingsFormField(c, "展示名称", "留空时直接显示模型 ID", func() {
			field.Input(c, &d.Name, field.InputProps{
				Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "DeepSeek Chat",
			}).FillWidth()
		})

		settingsDivider(c, tk)

		// 段 2：容量
		settingsFieldLabel(c, "容量", "留 0 表示未知，运行时按默认预算处理")
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsFormField(c, "上下文窗口", "tokens", func() {
					// 直接绑定浮点镜像：Changed() 置位 NumbersEdited，
					// 保存时才会把镜像写回 int（见 settings.go 的注释）。
					if field.InputNumber(c, &d.ContextValue, field.InputNumberProps{
						Variant: field.InputOutlined, Size: formFieldSize, Min: 0, Step: 1000,
					}).FillWidth().Changed() {
						d.NumbersEdited = true
					}
				})
			})
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsFormField(c, "最大输出", "tokens", func() {
					if field.InputNumber(c, &d.OutputValue, field.InputNumberProps{
						Variant: field.InputOutlined, Size: formFieldSize, Min: 0, Step: 1000,
					}).FillWidth().Changed() {
						d.NumbersEdited = true
					}
				})
			})
		})

		settingsDivider(c, tk)

		// 段 3：能力
		settingsFieldLabel(c, "能力", "决定聊天页哪些功能可用")
		ui.Column(c).FillWidth().Radius(tk.BorderRadius).Border(1, tk.BorderSecondary).
			Padding(4, 12).Children(func() {
			rows := []struct {
				label string
				value *bool
			}{
				{"支持视觉", &d.Vision},
				{"支持工具调用", &d.Tools},
				{"支持思考档位", &d.Reasoning},
			}
			for i, row := range rows {
				if i > 0 {
					settingsDivider(c, tk)
				}
				ui.Row(c).FillWidth().Padding(6, 0).AlignItems(ui.Center).Children(func() {
					app.settingsCheckbox(c, row.label, row.value)
				})
			}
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
}

// settingsProviderRailWidthSpan 供应商导航宽度：面板够宽时用 224，
// 面板变窄时收到 176，至少给详情区留出可读的宽度。
//
// 注意用的是 settingsPanelSpan 推导出的面板宽度，不是 c.Size()：后者是窗口宽度，
// 面板只有窗口的 90%，按窗口算会把「详情区还很宽」判断成「已经放不下」。
func (app *ChatApp) settingsProviderRailWidthSpan(c *ui.Context) float32 {
	panelWidth, _ := app.settingsPanelSpan(c)
	if panelWidth < 760 {
		return 156
	}
	if panelWidth < 980 {
		return 176
	}
	return settingsProviderRailWidth
}

// modelDetailWidth 详情区可用宽度：面板宽 − 一级导航 − 竖线 − 二级导航 − 两侧内边距。
func (app *ChatApp) modelDetailWidth(c *ui.Context) float32 {
	panelWidth, _ := app.settingsPanelSpan(c)
	return panelWidth - settingsRailWidth - 1 - app.settingsProviderRailWidthSpan(c) - 40
}

// settingsModelBadgesVisible 模型卡片是否显示元标签。
// 详情区低于 430 时只保留开关、ID 与操作按钮：ID 是用户真正要点的那一段，
// 不能被元标签挤成省略号。
func (app *ChatApp) settingsModelBadgesVisible(c *ui.Context) bool {
	return app.modelDetailWidth(c) >= 430
}
