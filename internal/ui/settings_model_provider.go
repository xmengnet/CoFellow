package ui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/model"
)

// 本文件承载「设置 → 模型设置」分区，版式见 docs/config/settings-spec.md §11。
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
	refresh := action.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{
		Size: theme.Small, Title: "重新载入配置",
	})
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

	row := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: action.Text, Size: theme.Middle,
	}).FillWidth().Justify(ui.Start).Label("供应商 " + p.Name)
	if active {
		row.Background(tk.FillSecondary)
	}

	row.Children(func() {
		display.Icon(c, providerConfigLogo(&p), display.IconProps{Size: display.IconSmall})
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
		app.SettingsDraft.SelectProviderForInspection(p.ID)
		app.clearProtocolProbeState()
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
			display.Icon(c, providerConfigLogo(p), display.IconProps{Size: display.IconMiddle})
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

		settingsFormField(c, "接口地址", "支持 OpenAI 兼容 / OpenAI Responses / Anthropic 原生", func() {
			field.Input(c, &p.BaseURL, field.InputProps{
				Variant: field.InputOutlined, Size: formFieldSize,
				Placeholder: "https://api.example.com/v1",
			}).FillWidth()
		})

		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				// 半宽列里不写右侧提示：它会紧贴右列的标签，读成一串。
				settingsFormField(c, "接口协议", "", func() {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						field.Select(c, &p.Protocol, field.SelectProps{
							Variant: field.InputOutlined, Size: formFieldSize,
							Options: []field.SelectOption{
								{Value: config.ProtocolOpenAI, Label: "OpenAI 兼容"},
								{Value: config.ProtocolResponses, Label: "OpenAI Responses"},
								{Value: config.ProtocolAnthropic, Label: "Anthropic 原生"},
							},
						}).Grow(1).Basis(0).MinWidth(0)
						app.settingsProbeProtocolButton(c, tk, p)
					})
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

		app.settingsProtocolProbeNotice(c, tk, p)
	})
}

// settingsProbeProtocolButton 「接口协议」右侧的探测按钮。
//
// 放在协议下拉旁边而不是单独一行：探测的产出就是「该选哪个协议」，
// 控件与它要填的字段必须相邻，否则用户看完结果还得回头找下拉在哪。
func (app *ChatApp) settingsProbeProtocolButton(c *ui.Context, tk *theme.Tokens, p *config.ProviderConfig) {
	d := &app.SettingsDraft

	label := "检测"
	if d.IsProbingProtocol {
		label = "检测中"
	}
	// 高度对齐下拉（theme.Middle = 32px）：两个控件并排却不齐高会显得很业余。
	btn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: action.Default, Size: theme.Middle,
	}).Shrink(0).Label("检测接口协议")

	btn.Children(func() {
		icon := lucide.Wand2()
		if d.IsProbingProtocol {
			icon = lucide.LoaderCircle()
		}
		display.Icon(c, icon, display.IconProps{Size: 12}).TextColor(tk.TextSecondary)
		display.Text(c, label, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
	})

	if btn.Clicked() && !d.IsProbingProtocol {
		app.ProbeProviderProtocol(p.ID)
	}
}

// settingsProtocolProbeNotice 探测结果提示区。
//
// 命中且与当前协议不同时给出「切换」确认：探测是启发式的（400/422 也算端点存在），
// 自动改写会把用户原本能用的配置改坏，也没有撤销入口。
func (app *ChatApp) settingsProtocolProbeNotice(c *ui.Context, tk *theme.Tokens, p *config.ProviderConfig) {
	d := &app.SettingsDraft
	if d.ProtocolProbeMessage == "" && d.ProtocolProbeSuggest == "" {
		return
	}

	if d.ProtocolProbeSuggest != "" {
		ui.Row(c).FillWidth().Padding(8, 12).Radius(tk.BorderRadius).
			Background(tk.FillSecondary).Border(1, tk.BorderSecondary).
			AlignItems(ui.Center).Gap(10).Children(func() {
			display.Icon(c, lucide.Info(), display.IconProps{Size: 14}).TextColor(tk.Primary).Shrink(0)
			display.Text(c, "检测到该地址支持 "+config.ProtocolLabel(d.ProtocolProbeSuggest)+"，是否切换？",
				display.TextProps{FontSize: FontSmall, Rows: 2}).Grow(1).Basis(0).MinWidth(0)
			if action.Button(c, "切换", action.ButtonProps{Size: theme.Small}).Clicked() {
				app.ApplyProbedProtocol(p.ID)
			}
			if action.Button(c, "忽略", action.ButtonProps{Size: theme.Small}).Clicked() {
				d.ProtocolProbeSuggest = ""
				d.ProtocolProbeMessage = ""
			}
		})
		return
	}

	display.Text(c, d.ProtocolProbeMessage, display.TextProps{
		Type: display.TextSecondary, FontSize: FontCaption, Rows: 3,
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
			fetch := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Filled, Size: theme.Small,
			}).Shrink(0).Label("获取模型列表")
			fetch.Children(func() {
				display.Icon(c, lucide.RefreshCw(), display.IconProps{Size: 12}).TextColor(tk.Text)
				display.Text(c, fetchLabel, display.TextProps{FontSize: FontCaption})
			})
			if fetch.Clicked() && !d.IsFetchingModels {
				app.FetchProviderModels(p.ID)
			}

			addModel := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Filled, Size: theme.Small,
			}).Shrink(0).Label("添加模型")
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
			// 按用途分成三类。嵌入与语音模型不是对话模型的「另一种」：
			// 混排会让用户在聊天菜单里找不到某个模型时无从判断是被折叠还是被删了。
			chatModels := make([]config.ModelSpec, 0, len(p.Models))
			embeddingModels := make([]config.ModelSpec, 0, len(p.Models))
			transcriptionModels := make([]config.ModelSpec, 0, len(p.Models))
			for _, model := range p.Models {
				switch {
				case model.IsEmbedding():
					embeddingModels = append(embeddingModels, model)
				case model.IsTranscription():
					transcriptionModels = append(transcriptionModels, model)
				default:
					chatModels = append(chatModels, model)
				}
			}

			// 类型筛选标签（对齐子智能体页的 action.Segmented 用法）。
			// 数量为 0 的类型不禁用：空态本身就是信息——「这家供应商没有语音模型」
			// 比「按钮点了没反应」有用，点进去还有手填入口的指引。
			kinds := []struct {
				id    string
				label string
			}{
				{"", fmt.Sprintf("全部 %d", len(p.Models))},
				{config.ModelKindChat, fmt.Sprintf("对话 %d", len(chatModels))},
				{config.ModelKindEmbedding, fmt.Sprintf("嵌入 %d", len(embeddingModels))},
				{config.ModelKindTranscription, fmt.Sprintf("语音 %d", len(transcriptionModels))},
			}
			labels := make([]string, len(kinds))
			selected := 0
			for i, k := range kinds {
				labels[i] = k.label
				if d.ModelKindFilter == k.id {
					selected = i
				}
			}
			action.Segmented(c, &selected, labels, action.SegmentedProps{Size: theme.Small})
			if selected >= 0 && selected < len(kinds) {
				d.ModelKindFilter = kinds[selected].id
			}
			filter := d.ModelKindFilter

			renderGroup := func(models []config.ModelSpec) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, model := range models {
						app.settingsModelCard(c, tk, model)
					}
				})
			}
			renderEmptyKind := func(text string) {
				ui.Row(c).FillWidth().Padding(12, 14).Radius(tk.BorderRadius).Gap(8).
					Border(1, tk.BorderSecondary).AlignItems(ui.Center).Children(func() {
					display.Icon(c, lucide.Info(), display.IconProps{Size: 14}).TextColor(tk.TextTertiary)
					display.Text(c, text, display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall, Rows: 3,
					})
				})
			}

			// 单类型视图：只列该类，空时给出下一步怎么做。
			switch filter {
			case config.ModelKindChat:
				renderGroup(chatModels)
				if len(chatModels) == 0 {
					renderEmptyKind("这家供应商没有对话模型。")
				}
				return
			case config.ModelKindEmbedding:
				renderGroup(embeddingModels)
				if len(embeddingModels) == 0 {
					renderEmptyKind("这家供应商没有嵌入模型。到「设置 → 知识库」可以选择或手填嵌入模型。")
				}
				return
			case config.ModelKindTranscription:
				renderGroup(transcriptionModels)
				if len(transcriptionModels) == 0 {
					// 这句话就是用户最容易卡住的地方：网关的 /models 常常
					// 不列语音模型，手填才是唯一路径。
					renderEmptyKind("这家供应商没有语音模型。多数网关的 /models 不返回语音模型；" +
						"到「设置 → 语音」可以直接手填模型名（例如 mistral/voxtral-mini-latest）。")
				}
				return
			}

			// 全部视图：保持原有的分组堆叠。
			renderGroup(chatModels)

			if len(embeddingModels) > 0 {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					display.Text(c, fmt.Sprintf("嵌入模型（%d）", len(embeddingModels)), display.TextProps{
						FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
					})
					display.Text(c, "不出现在聊天模型菜单，供知识库向量化使用", display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary,
					})
				})
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, model := range embeddingModels {
						app.settingsModelCard(c, tk, model)
					}
				})
			}

			if len(transcriptionModels) > 0 {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					display.Text(c, fmt.Sprintf("语音识别模型（%d）", len(transcriptionModels)), display.TextProps{
						FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
					})
					display.Text(c, "不出现在聊天模型菜单，供输入框语音转文字使用", display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary,
					})
				})
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, model := range transcriptionModels {
						app.settingsModelCard(c, tk, model)
					}
				})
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
	if card.Hovered() {
		// 悬停反馈放在整张卡片上：模型 ID 是卡片里最大的可点区域，
		// 只给它单独加底色会在卡片内部留下一条突兀的浅色条。
		card.Background(tk.FillTertiary)
	}
	if selected {
		card.Border(1, theme.Mix(tk.Border, tk.Primary, 0.45))
	}

	card.Children(func() {
		settingsToggle(c, tk, !model.Disabled, "启用模型 "+model.ID, func() {
			app.ToggleModelEnabled(provider.ID, model.ID)
		})

		// 模型 ID 是选择入口：整段可点，选中时前置勾选。
		// 不用 action.Text 按钮：它的 hover 底色只覆盖 ID 这一段，
		// 在整行卡片里看起来像一条内嵌的浅色条；悬停反馈交给整张卡片。
		cell := ui.ButtonBase(c).Grow(1).Basis(0).MinWidth(0).Height(24).
			Padding(0, 4).Radius(tk.BorderRadiusSM).
			AlignItems(ui.Center).Justify(ui.Start).Gap(6).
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
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
				for _, badge := range modelBadges(model) {
					modelBadge(c, tk, badge)
				}
			})
		}

		// 嵌入/语音模型没有对话接口，连接测试只会得到误导性的失败；
		// 它们的真实可用性分别由知识库与语音设置页的「测试并保存」校验。
		if model.IsChatModel() {
			app.settingsModelTestButton(c, tk, provider.ID, model.ID)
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

// settingsModelTestButton 模型行内的连接测试按钮：图标随状态变化。
//
// 状态优先级：测中 → 最近结果（成功/失败）→ 未测（灰）。
// 失败时卡片右侧不再追加一行错误文本：行高固定 44px，展开会把列表挤得
// 参差不齐；完整原因放进 tooltip，需要时悬停即可看到。
func (app *ChatApp) settingsModelTestButton(c *ui.Context, tk *theme.Tokens, providerID, modelID string) {
	d := &app.SettingsDraft
	key := modelTestKey(providerID, modelID)
	testing := d.TestingModels[key]
	result, hasResult := d.ModelTestResults[key]

	icon := lucide.Zap()
	title := "测试模型 " + modelID
	color := tk.TextTertiary
	danger := false

	switch {
	case testing:
		icon = lucide.LoaderCircle()
		title = "正在测试 " + modelID
		color = tk.Primary
	case hasResult && result.Success:
		icon = lucide.CheckCircle()
		title = "连接成功 · " + result.Message
		color = tk.Success
	case hasResult:
		icon = lucide.XCircle()
		title = "连接失败 · " + result.Message
		color = tk.Error
		danger = true
	}

	btn := action.ActionIcon(c, icon, action.ActionIconProps{
		Size: theme.Small, Title: title, Danger: danger,
	})
	// ActionIcon 的 Title 只作为无障碍名，不保证渲染 tooltip；颜色与鼠标手型
	// 直接作用在返回元素上，避免再去猜库内部节点结构。
	btn.Cursor(ui.CursorPointer)
	if testing || hasResult {
		btn.TextColor(color)
	}

	if btn.Clicked() && !testing {
		app.TestModelConnection(providerID, modelID)
	}
}

// modelMetaName 卡片主标签：一律用模型 ID（见 model_label.go）。
// 展示名与 ID 不同时追加在 ID 之后，不再另起一行挤压元标签。
func modelMetaName(m config.ModelSpec) string {
	return modelLabel(m.ID)
}

// modelBadgeSpec 是模型卡上的一个能力图标：图标 + 悬停提示 + 分类。
//
// 用图标而不是文字标签：一行模型卡要同时表达上下文、输出、视觉、思考、
// 工具、来源等多项能力，文字标签会把模型 ID 挤成省略号（900px 窗口实测）。
// 完整说明放进 tooltip，鼠标悬停即可看到。
type modelBadgeSpec struct {
	Icon  *ui.SVG
	Label string
	Kind  modelBadgeKind
}

// modelBadgeKind 是能力分类，只用于选色。
type modelBadgeKind int

const (
	modelBadgeNeutral modelBadgeKind = iota
	modelBadgeVision
	modelBadgeImage
	modelBadgeReasoning
	modelBadgeTools
)

// modelBadgeColor 取能力分类色。
//
// 用主题色板（Green/Blue/Purple/Orange）而不是写死 RGB：这些 token 会随
// 亮/暗主题与用户配色一起变，写死色在浅色主题下会偏暗、在暗色下会刺眼。
// 分类语义与 Cherry Studio / LobeHub 的模型列表一致：
// 绿=视觉、蓝=出图、紫=思考、橙=工具。
func modelBadgeColor(tk *theme.Tokens, kind modelBadgeKind) ui.Color {
	switch kind {
	case modelBadgeVision:
		return tk.Green
	case modelBadgeImage:
		return tk.Blue
	case modelBadgeReasoning:
		return tk.Purple
	case modelBadgeTools:
		return tk.Orange
	}
	return tk.TextTertiary
}

// modelBadges 把模型能力映射成图标徽标。
//
// 思考相关标签按能力形态区分：toggle 是「思考开关」，always 是「始终思考」，
// 只有真正可调档的才是「思考档位」。三者混用一个「思考」标签会让用户
// 点开编辑后扑空（找不到并不存在的强度选项）。
// 来源（models.dev / 型号规则 / 供应商声明）并入思考提示，用于判断这组能力值
// 该不该信——它也是排障时的第一手信息，但不值得单独占一个图标。
func modelBadges(m config.ModelSpec) []modelBadgeSpec {
	if m.IsEmbedding() {
		// 嵌入模型不是「缺能力」的对话模型：先给出用途标签，再跳过对话能力标签，
		// 否则会显示成「无工具 + 上下文 0」，看起来像坏掉的条目。
		return []modelBadgeSpec{{
			Icon:  lucide.Database(),
			Label: "嵌入模型（供知识库向量化）",
		}}
	}
	if m.IsTranscription() {
		// 语音模型同理：它不是「无工具无上下文」的坏条目，
		// 而是只服务于输入框录音转文字的专用模型。
		return []modelBadgeSpec{{
			Icon:  lucide.Mic(),
			Label: "语音识别模型（供输入框语音转文字）",
		}}
	}

	var out []modelBadgeSpec
	// 上下文与输出合并成一个「容量」图标：两者都是数字，分开会占两个图标位，
	// 而用户扫列表时通常只关心「够不够大」。
	if m.ContextWindow > 0 || m.MaxOutputTokens > 0 {
		parts := make([]string, 0, 2)
		if m.ContextWindow > 0 {
			parts = append(parts, "上下文 "+formatTokenCount(m.ContextWindow))
		}
		if m.MaxOutputTokens > 0 {
			parts = append(parts, "输出 "+formatTokenCount(m.MaxOutputTokens))
		}
		out = append(out, modelBadgeSpec{Icon: lucide.Gauge(), Label: strings.Join(parts, " · ")})
	}
	if m.SupportsVision {
		out = append(out, modelBadgeSpec{
			Icon: lucide.Eye(), Label: "支持视觉输入", Kind: modelBadgeVision,
		})
	}
	if m.SupportsImageOutput {
		out = append(out, modelBadgeSpec{
			Icon: lucide.Image(), Label: "回复中可生成图片", Kind: modelBadgeImage,
		})
	}
	if m.ImageGeneration {
		out = append(out, modelBadgeSpec{
			Icon: lucide.ImagePlus(), Label: "纯图片模型（独立图片端点）", Kind: modelBadgeImage,
		})
	}
	if spec, ok := reasoningBadge(m); ok {
		out = append(out, spec)
	}
	if m.SupportsTools {
		out = append(out, modelBadgeSpec{
			Icon: lucide.Wrench(), Label: "支持工具调用", Kind: modelBadgeTools,
		})
	} else {
		out = append(out, modelBadgeSpec{
			Icon: lucide.WrenchOff(), Label: "不支持工具调用",
		})
	}
	return out
}

// reasoningBadge 把思考能力与来源合成一个图标：来源是「这组档位可不可信」的
// 注解，单独放一个徽标只会增加噪音。
func reasoningBadge(m config.ModelSpec) (modelBadgeSpec, bool) {
	suffix := ""
	if label := reasoningSourceLabel(m.ReasoningSource); label != "" {
		suffix = "（来源：" + label + "）"
	}
	switch config.EffectiveReasoningMode(m) {
	case config.ModelReasoningModeToggle:
		return modelBadgeSpec{Icon: lucide.Brain(), Label: "思考开关" + suffix, Kind: modelBadgeReasoning}, true
	case config.ModelReasoningModeAlways:
		return modelBadgeSpec{Icon: lucide.Brain(), Label: "始终思考" + suffix, Kind: modelBadgeReasoning}, true
	case config.ModelReasoningModeBudget, config.ModelReasoningModeLevels:
		label := "思考档位"
		if len(m.ReasoningLevels) > 0 {
			label += "：" + strings.Join(m.ReasoningLevels, " / ")
		}
		return modelBadgeSpec{Icon: lucide.Brain(), Label: label + suffix, Kind: modelBadgeReasoning}, true
	}
	return modelBadgeSpec{}, false
}

// modelBadge 卡片上的能力图标：14px 图标 + 悬停提示。
// 图标本身不占文字宽度，模型 ID 因此能拿到更多空间；完整说明放在 tooltip 里。
// Label 给图标一个无障碍名（图标本身没有文字，读屏与测试都靠它识别能力）。
func modelBadge(c *ui.Context, tk *theme.Tokens, spec modelBadgeSpec) {
	el := ui.Row(c).Shrink(0).Size(20, 20).Radius(tk.BorderRadiusXS).
		AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorHelp).
		Label(spec.Label)
	if el.Hovered() {
		el.Background(tk.FillTertiary)
	}
	el.Children(func() {
		display.Icon(c, spec.Icon, display.IconProps{Size: 14}).
			TextColor(modelBadgeColor(tk, spec.Kind))
	})
	overlay.Tooltip(c, el, spec.Label, overlay.TooltipProps{Placement: overlay.Top})
}

// settingsAddProviderPanel 右栏的「添加供应商」二级视图：返回条 + 两列卡片栅格。
func (app *ChatApp) settingsAddProviderPanel(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).FillHeight().Children(func() {
		ui.Row(c).Height(56).Shrink(0).Padding(0, 20).AlignItems(ui.Center).Gap(8).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
			back := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Text, Size: theme.Small,
			}).Justify(ui.Start).Label("返回供应商详情")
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
			display.Icon(c, providerLogo(preset.Logo), display.IconProps{Size: display.IconMiddle})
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

// settingsModelReasoningEditor 档位编辑区：chip 列表 + 常用档位 + 下发形态。
//
// 版式（对齐原版 ProviderModelReasoningSettings，但把「CEL 表达式」换成预设下拉）：
//
//	推理等级（从低到高）              [常用档位 ▾]
//	[低 ✕] [中 ✕] [高 ✕] [+]
//	推理参数映射  [reasoning_effort ▾]
//	→ {"reasoning_effort": "high"}
//
// 为什么 chip 而不是逗号分隔的文本框：档位是「有序、可增删的集合」，
// chip 能直接表达顺序与单项删除；文本框里删一个中间项要手动改逗号，
// 而且顺序（原版明确要求从低到高）在纯文本里完全看不出来。
func (app *ChatApp) settingsModelReasoningEditor(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft) {
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		// 标题行：左标题，右「常用档位」快捷填充。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, "推理等级（从低到高）", display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
			})
			ui.Spacer(c)
			app.settingsReasoningPresetMenu(c, tk, d)
		})

		// 来源说明：告诉用户这组档位是从哪来的，决定要不要信。
		// 没有来源时不渲染——空白比「手动」标签更诚实（后者会把「没数据」当成一种来源）。
		if label := reasoningSourceLabel(d.ReasoningSource); label != "" {
			display.Text(c, "档位来源："+label, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		}

		app.settingsReasoningChips(c, tk, d)

		// 下发形态：决定档位落成请求体里的哪个字段。
		settingsFormField(c, "推理参数映射", "", func() {
			field.Select(c, &d.ReasoningMap, field.SelectProps{
				Variant: field.InputOutlined, Size: formFieldSize,
				Options: reasoningMapSelectOptions(),
			}).FillWidth()
		})
		// 预览行：把「保存后请求体会多出什么」直接摆出来。
		// 用户看不出 reasoning_effort 与 reasoning.effort 的区别时，
		// 这一行是他们唯一的判断依据。
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Children(func() {
			display.Text(c, "请求体：", display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			}).Shrink(0)
			display.Text(c, model.ReasoningMapPreview(model.ParseReasoningMap(d.ReasoningMap)),
				display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Code: true, Rows: 2,
				}).Grow(1).Basis(0).MinWidth(0)
		})
	})
}

// settingsReasoningChips 档位 chip 列表：已存在的档位 + 新增按钮 / 内联输入框。
func (app *ChatApp) settingsReasoningChips(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft) {
	ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
		for i, level := range d.ReasoningLevels {
			app.settingsReasoningChip(c, tk, d, i, level)
		}
		if d.EditingLevelIndex == len(d.ReasoningLevels) {
			app.settingsReasoningLevelInput(c, tk, d)
			return
		}
		app.settingsAddReasoningLevelButton(c, tk, d)
	})
}

// settingsReasoningChip 单个档位 chip：点名字进编辑，右侧 ✕ 删除。
//
// 只显示档位值本身（等宽小字），不叠中文展示名：原版 chip 也只有一个短词，
// 而「关闭 none」这种双段写法会把六档模型撑成三行，chip 行失去可扫读性。
func (app *ChatApp) settingsReasoningChip(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft, index int, level string) {
	if d.EditingLevelIndex == index {
		app.settingsReasoningLevelInput(c, tk, d)
		return
	}

	ui.Row(c).Shrink(0).Height(26).Radius(tk.BorderRadiusSM).Border(1, tk.BorderSecondary).
		Background(tk.BgElevated).AlignItems(ui.Center).Children(func() {
		label := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
			Variant: action.Text, Size: theme.Small,
		}).Label("编辑档位 " + level)
		label.Children(func() {
			display.Text(c, level, display.TextProps{
				FontSize: FontCaption, Code: true, Rows: 1,
			})
		})
		overlay.Tooltip(c, label,
			ReasoningLevelLabel(level)+" · 点击编辑", overlay.TooltipProps{Placement: overlay.Bottom})
		if label.Clicked() {
			d.BeginLevelEdit(index, level)
		}

		remove := action.ActionIcon(c, lucide.X(), action.ActionIconProps{
			GlyphSize: 10, BlockSize: 18, Title: "删除档位 " + level,
		})
		if remove.Clicked() {
			d.RemoveLevel(index)
		}
	})
}

// settingsReasoningLevelInput 档位内联输入框（编辑已有项或新增）。
func (app *ChatApp) settingsReasoningLevelInput(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft) {
	input := field.Input(c, &d.LevelInput, field.InputProps{
		Variant: field.InputOutlined, Size: theme.Small,
		Placeholder: "如 low / high / max",
	}).Width(132)

	// 进入编辑的第一帧聚焦。用 AutoFocus 而不是 Focus：Focus 每帧都会把焦点
	// 抢回来，用户点别处切不走；AutoFocus 只在挂载那一帧给一次。
	if !d.levelEditingTracked {
		d.levelEditingTracked = true
		input.AutoFocus()
	}

	// 空值与非重复校验：重复时不提交，把红框留在原处（错误留在用户眼前）。
	duplicate := false
	value := strings.TrimSpace(d.LevelInput)
	if value != "" {
		for i, existing := range d.ReasoningLevels {
			if i != d.EditingLevelIndex && strings.EqualFold(strings.TrimSpace(existing), value) {
				duplicate = true
				break
			}
		}
	}
	if duplicate {
		input.BorderColor(tk.Error)
		overlay.Tooltip(c, input, "档位不能重复", overlay.TooltipProps{Placement: overlay.Bottom})
	}

	// Enter 提交。Esc/失焦不自动提交：Enter 是最明确的意图，
	// 而失焦提交会在用户点「保存」时与 CommitModelDialog 抢时序。
	if input.Submitted() {
		d.CommitLevelEdit()
		d.levelEditingTracked = false
	}
}

// settingsAddReasoningLevelButton chip 行尾的「+」。
//
// 尺寸与 chip 一致（26 高）：高度不同会让 Wrap 把按钮挤到下一行——
// 行内最高元素决定行高，28 的按钮与 26 的 chip 混排时剩下的 2px
// 不足以再放一个 chip，但足以把按钮自己换到新行。
func (app *ChatApp) settingsAddReasoningLevelButton(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft) {
	add := action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
		Variant: action.ActionIconOutlined, GlyphSize: 12, BlockSize: 24, Title: "添加推理等级",
	})
	if add.Clicked() {
		d.BeginLevelEdit(len(d.ReasoningLevels), "")
	}
}

// reasoningPreset 是一组常用档位。
type reasoningPreset struct {
	Label  string
	Levels []string
}

// reasoningPresets 常用档位组合。
//
// 取值来源是原版 builtin 规则库里真实出现过的组合（按出现频次取前几组），
// 覆盖 OpenAI 三档、网关四档、Anthropic 开关两档与全档位：
// 手打档位名对普通用户太难过，这是必须的降级路径。
var reasoningPresets = []reasoningPreset{
	{"low / medium / high", []string{config.ReasoningLow, config.ReasoningMedium, config.ReasoningHigh}},
	{"low / high / max", []string{config.ReasoningLow, config.ReasoningHigh, config.ReasoningMax}},
	{"none / low / medium / high / xhigh / max", []string{
		config.ReasoningNone, config.ReasoningLow, config.ReasoningMedium,
		config.ReasoningHigh, config.ReasoningXHigh, config.ReasoningMax,
	}},
	{"关闭 / 开启（两档开关）", []string{config.ReasoningNone, config.ReasoningEnabled}},
}

// settingsReasoningPresetMenu 「常用档位」下拉：一键填入一组档位。
func (app *ChatApp) settingsReasoningPresetMenu(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft) {
	open := false
	chosen := overlay.DropdownMenu(c, &open, overlay.DropdownMenuProps{
		Items: []overlay.MenuItem{
			{Key: "p0", Label: reasoningPresets[0].Label},
			{Key: "p1", Label: reasoningPresets[1].Label},
			{Key: "p2", Label: reasoningPresets[2].Label},
			{Key: "p3", Label: reasoningPresets[3].Label},
		},
	}, func(t ui.Element) {
		t.Height(24).Padding(0, 8).Radius(tk.BorderRadiusSM).Shrink(0).
			AlignItems(ui.Center).Justify(ui.Center).Gap(4).
			Cursor(ui.CursorPointer).Label("常用档位")
		if t.Hovered() {
			t.Background(tk.FillTertiary)
		}
		t.Children(func() {
			display.Text(c, "常用档位", display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary,
			})
			display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: 11}).TextColor(tk.TextTertiary)
		})
	})

	if chosen == "" {
		return
	}
	for i := range reasoningPresets {
		if chosen == fmt.Sprintf("p%d", i) {
			d.SetLevels(reasoningPresets[i].Levels)
			return
		}
	}
}

// reasoningMapSelectOptions 把映射预设转成下拉选项。
//
// 只用短名做 label：下拉宽度受半栏限制，把 JSON 示例塞进 label 会被截成
// 「thinking.adaptive · {"thinking":{"type":"adaptive"},"outp…」。
// 生成结构由字段下方的预览行展示，那里可以独占整行。
func reasoningMapSelectOptions() []field.SelectOption {
	options := make([]field.SelectOption, 0, len(model.ReasoningMapOptions))
	for _, opt := range model.ReasoningMapOptions {
		options = append(options, field.SelectOption{Value: string(opt.Value), Label: opt.Label})
	}
	return options
}

// settingsModelFooter 模型分区专属底栏：右「取消 / 保存并生效」。
// 其他分区不出现底栏（见 docs/config/settings-spec.md §11.2 第 7 条）。
//
// 不再有「测试连接」：测试入口已下放到每个模型行——一个供应商挂十几个模型时，
// 底部单按钮只能测「当前选中」那一个，既不知道测的是哪个，也没法逐个排查。
func (app *ChatApp) settingsModelFooter(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).FillWidth().Height(56).Shrink(0).Padding(0, 20).AlignItems(ui.Center).Gap(8).
		BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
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
	d.beginModelDialogNumbers()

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

		if d.Error != "" {
			feedback.Alert(c, "无法保存模型", feedback.AlertProps{
				Type:        feedback.Error,
				Variant:     feedback.Soft,
				Description: d.Error,
				Selectable:  true,
			})
		}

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
		d.noteModelDialogNumbers()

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
				{"支持生成图片", &d.ImageOutput},
				{"纯图片模型（独立图片端点）", &d.ImageGeneration},
				{"支持工具调用", &d.Tools},
				{"嵌入模型（仅用于知识库，不在聊天菜单显示）", &d.Embedding},
				{"语音识别模型（仅用于录音转文字，不在聊天菜单显示）", &d.Transcription},
			}
			for i, row := range rows {
				if i > 0 {
					settingsDivider(c, tk)
				}
				// 用途互斥：Kind 只能是三者之一，同时勾上会在保存时静默丢掉一个。
				// 这里勾一个就清另一个，用户看到的勾选状态与将要落盘的 kind 一致。
				before := *row.value
				ui.Row(c).FillWidth().Padding(6, 0).AlignItems(ui.Center).Children(func() {
					app.settingsCheckbox(c, row.label, row.value)
				})
				if *row.value && !before {
					switch row.value {
					case &d.Embedding:
						d.Transcription = false
					case &d.Transcription:
						d.Embedding = false
					}
				}
			}
			settingsDivider(c, tk)
			ui.Row(c).FillWidth().Padding(6, 0).AlignItems(ui.Center).Children(func() {
				// 勾选框与 chip 列表双向绑定：
				//   - 勾上：展开编辑器，用户自己填档位（不凭空造 low/medium/high）；
				//   - 取消：立刻清空 chip 列表，用户看得见档位消失，保存才写 nil。
				//
				// 旧实现取消勾选是不可见的破坏——弹窗里没渲染过档位，
				// 用户勾掉一个框之后磁盘上的四档就没了，完全无从察觉。
				before := d.Reasoning
				app.settingsCheckbox(c, "支持思考档位", &d.Reasoning)
				if before && !d.Reasoning {
					d.SetLevels(nil)
				}
			})
		})

		// 「支持思考档位」勾上之后才展开档位编辑：没勾时整段收起，
		// 避免给不支持思考的模型展示一堆空控件。
		if d.Reasoning {
			app.settingsModelReasoningEditor(c, tk, d)
		}

		settingsDivider(c, tk)
		app.settingsModelRequestOverrides(c, tk, d)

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

// settingsModelBadgesVisible 模型卡片是否显示能力图标。
// 详情区低于 340 时只保留开关、ID 与操作按钮：图标虽然窄，但模型 ID
// 仍需要足够宽度才不会被截成省略号。
func (app *ChatApp) settingsModelBadgesVisible(c *ui.Context) bool {
	return app.modelDetailWidth(c) >= 340
}

// settingsModelRequestOverrides 渲染「请求覆盖」三段：内置工具、自定义 Headers、自定义 Body。
//
// 放在模型弹窗里而不是独立页：这三项都是「某个模型怎么发请求」的一部分，
// 与上下文/能力同屏才能对照着改；而独立页会让用户在两个界面之间来回跳。
func (app *ChatApp) settingsModelRequestOverrides(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft) {
	provider := app.SettingsDraft.ProviderByID(d.Provider)
	protocol := ""
	if provider != nil {
		protocol = provider.Protocol
	}

	// 段 4：内置工具。候选按「供应商 + 模型 + 协议」现算，
	// 没有候选时整段不渲染——不给用户看点了必然 400 的选项。
	model := config.ModelSpec{
		ID:                  strings.TrimSpace(d.ID),
		Name:                strings.TrimSpace(d.Name),
		SupportsImageOutput: d.ImageOutput,
	}
	if suggested := config.SuggestBuiltinTools(d.Provider, model, protocol); len(suggested) > 0 {
		settingsFieldLabel(c, "服务端内置工具", "由上游执行，客户端不执行；启用后本模型不再提供本地 WebSearch")
		ui.Column(c).FillWidth().Radius(tk.BorderRadius).Border(1, tk.BorderSecondary).
			Padding(4, 12).Children(func() {
			for i, spec := range suggested {
				if i > 0 {
					settingsDivider(c, tk)
				}
				ui.Row(c).FillWidth().Padding(6, 0).AlignItems(ui.Center).Children(func() {
					checked := containsStringFold(d.BuiltinTools, spec.Type)
					app.settingsCheckbox(c, spec.Label, &checked)
					if checked != containsStringFold(d.BuiltinTools, spec.Type) {
						d.BuiltinTools = toggleString(d.BuiltinTools, spec.Type, checked)
					}
				})
				display.Text(c, spec.Hint, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 2,
				})
			}
			// 已存但不在候选里的条目：只提示，不静默丢弃。
			// 规则升级或模型改名后它们本来就不再生效（见 EffectiveBuiltinTools），
			// 但用户有权知道自己勾过什么。
			if stale := staleBuiltinTools(d.BuiltinTools, suggested); len(stale) > 0 {
				display.Text(c, "已失效（当前模型/协议不支持）："+strings.Join(stale, "、"), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 2,
				})
			}
		})
		settingsDivider(c, tk)
	}

	// 段 5：自定义 Headers。
	settingsFieldLabel(c, "自定义 Headers", "同名头覆盖内置默认值（大小写不敏感）")
	// 删除延迟到循环之后：在 range 体内删元素时，range 的长度在循环开始时
	// 就已固定，下一轮会读到已不存在的下标（线上崩溃：index out of range）。
	removeHeaderAt := -1
	for i := range d.CustomHeaders {
		row := &d.CustomHeaders[i]
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.End).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsFormField(c, "名称", "如 X-Tenant", func() {
					field.Input(c, &row.Name, field.InputProps{
						Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "X-Tenant",
					}).FillWidth()
				})
			})
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsFormField(c, "值", "", func() {
					field.Input(c, &row.Value, field.InputProps{
						Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "acme",
					}).FillWidth()
				})
			})
			if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
				Size: theme.Small, Title: "删除该请求头",
			}).Clicked() {
				removeHeaderAt = i
			}
		})
	}
	if removeHeaderAt >= 0 {
		d.CustomHeaders = append(d.CustomHeaders[:removeHeaderAt], d.CustomHeaders[removeHeaderAt+1:]...)
	}
	if action.Button(c, "+ 添加请求头", action.ButtonProps{Size: theme.Small}).Clicked() {
		d.CustomHeaders = append(d.CustomHeaders, config.CustomHeader{})
	}

	settingsDivider(c, tk)

	// 段 6：自定义 Body。
	settingsFieldLabel(c, "自定义 Body", "顶层替换；两边都是对象时递归合并；tools 追加去重")
	// 同上：删除延迟到循环之后。BodyDraft 与 CustomBody 必须同步删，
	// 否则下标会错位到别的行。
	// 先把两份切片对齐成等长：BodyDraft 是 RawMessage 的文本镜像，
	// 两者错位会让输入框显示到别的行上去。多出来的 draft 直接截断
	// （它没有对应的 CustomBody，保存时本来就会被丢弃）。
	if len(d.BodyDraft) > len(d.CustomBody) {
		d.BodyDraft = d.BodyDraft[:len(d.CustomBody)]
	}
	for len(d.BodyDraft) < len(d.CustomBody) {
		d.BodyDraft = append(d.BodyDraft, "")
	}

	removeBodyAt := -1
	for i := range d.CustomBody {
		item := &d.CustomBody[i]
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.End).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsFormField(c, "Body Key", "", func() {
					field.Input(c, &item.Key, field.InputProps{
						Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "reasoning",
					}).FillWidth()
				})
				settingsFormField(c, "Body 值（JSON）", "", func() {
					// 文本先落到 BodyDraft，校验通过才写回 RawMessage：
					// 边输边解析会让用户删到一半的 JSON 立刻变成「非法」。
					if field.Input(c, &d.BodyDraft[i], field.InputProps{
						Variant: field.InputOutlined, Size: formFieldSize,
						Placeholder: `{"effort":"max"}`,
					}).FillWidth().Changed() {
						if json.Valid([]byte(strings.TrimSpace(d.BodyDraft[i]))) {
							item.Value = json.RawMessage(strings.TrimSpace(d.BodyDraft[i]))
						}
					}
				})
			})
			if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
				Size: theme.Small, Title: "删除该 Body 字段",
			}).Clicked() {
				removeBodyAt = i
			}
		})
		if i < len(d.BodyDraft) && strings.TrimSpace(d.BodyDraft[i]) != "" &&
			!json.Valid([]byte(strings.TrimSpace(d.BodyDraft[i]))) {
			display.Text(c, "JSON 不合法，保存时该条会被丢弃", display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		}
	}
	if removeBodyAt >= 0 {
		d.CustomBody = append(d.CustomBody[:removeBodyAt], d.CustomBody[removeBodyAt+1:]...)
		// BodyDraft 可能与 CustomBody 等长或更短（渲染时才补齐），
		// 只在长度够时同步删，避免另一处越界。
		if removeBodyAt < len(d.BodyDraft) {
			d.BodyDraft = append(d.BodyDraft[:removeBodyAt], d.BodyDraft[removeBodyAt+1:]...)
		}
	}
	if action.Button(c, "+ 添加 Body 字段", action.ButtonProps{Size: theme.Small}).Clicked() {
		d.CustomBody = append(d.CustomBody, config.CustomBody{})
		d.BodyDraft = append(d.BodyDraft, "")
	}

	// 保护键提示：说清楚哪些字段改了也不会生效，省得用户以为功能坏了。
	if keys := config.ProtectedCustomBodyKeys(protocol); len(keys) > 0 {
		display.Text(c, "以下字段不允许覆盖："+strings.Join(keys, " / "), display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption, Rows: 2,
		})
	}
}

// containsString 判断字符串切片是否含目标值（大小写不敏感）。
func containsStringFold(list []string, want string) bool {
	for _, item := range list {
		if strings.EqualFold(item, want) {
			return true
		}
	}
	return false
}

// toggleString 按勾选状态增删条目。
func toggleString(list []string, item string, checked bool) []string {
	if checked {
		if containsStringFold(list, item) {
			return list
		}
		return append(list, item)
	}
	out := make([]string, 0, len(list))
	for _, existing := range list {
		if strings.EqualFold(existing, item) {
			continue
		}
		out = append(out, existing)
	}
	return out
}

// staleBuiltinTools 返回已勾选但不在当前候选里的条目。
func staleBuiltinTools(selected []string, suggested []config.BuiltinToolSpec) []string {
	var out []string
	for _, toolType := range selected {
		kept := false
		for _, spec := range suggested {
			if spec.Type == toolType {
				kept = true
				break
			}
		}
		if !kept {
			out = append(out, config.BuiltinToolLabel(toolType))
		}
	}
	return out
}
