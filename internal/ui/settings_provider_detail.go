package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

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
		display.Text(c, locales.SettingsProviderNoneSelected(), display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, locales.SettingsProviderNoneSelectedHint(),
			display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 2})
		if action.Button(c, locales.SettingsProviderAddProvider(), action.ButtonProps{Variant: action.Primary, Size: theme.Middle}).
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
						Placeholder: locales.SettingsProviderNamePlaceholder(),
					}).Width(220)
					if action.Button(c, locales.SettingsProviderDone(), action.ButtonProps{Size: theme.Small}).Clicked() ||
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
				display.Tag(c, locales.SettingsProviderReady(), display.TagProps{Size: theme.Small, Color: display.TagSuccess})
			} else if !p.Disabled {
				display.Tag(c, locales.SettingsProviderNotConfigured(), display.TagProps{Size: theme.Small, Color: display.TagWarning})
			}
			settingsToggle(c, tk, !p.Disabled, locales.SettingsProviderEnableProvider()+p.Name, func() {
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
		{Key: "remove", Label: locales.SettingsProviderRemoveProvider(), Icon: lucide.Trash2(), Danger: true},
	}
	if isCustom {
		items = append([]overlay.MenuItem{
			{Key: "rename", Label: locales.SettingsProviderRename(), Icon: lucide.Pencil()},
			{Divider: true},
		}, items...)
	}

	chosen := overlay.DropdownMenu(c, &app.SettingsProviderMenuOpen,
		overlay.DropdownMenuProps{Items: items},
		func(t ui.Element) {
			t.Size(28, 28).Radius(tk.BorderRadius).Shrink(0).
				AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).
				Label(locales.SettingsProviderActions() + p.Name)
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
		settingsFieldLabel(c, locales.SettingsProviderConnection(), locales.SettingsProviderCredentialsHint())

		settingsFormField(c, locales.SettingsProviderBaseURL(), locales.SettingsProviderBaseURLHint(), func() {
			field.Input(c, &p.BaseURL, field.InputProps{
				Variant: field.InputOutlined, Size: formFieldSize,
				Placeholder: "https://api.example.com/v1",
			}).FillWidth()
		})

		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				// 半宽列里不写右侧提示：它会紧贴右列的标签，读成一串。
				settingsFormField(c, locales.SettingsProviderProtocol(), "", func() {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						field.Select(c, &p.Protocol, field.SelectProps{
							Variant: field.InputOutlined, Size: formFieldSize,
							Options: []field.SelectOption{
								{Value: config.ProtocolOpenAI, Label: locales.SettingsProviderProtocolOpenAI()},
								{Value: config.ProtocolResponses, Label: "OpenAI Responses"},
								{Value: config.ProtocolAnthropic, Label: locales.SettingsProviderProtocolAnthropic()},
							},
						}).Grow(1).Basis(0).MinWidth(0)
						app.settingsProbeProtocolButton(c, tk, p)
					})
				})
			})
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsFormField(c, locales.SettingsProviderAPIKey(), "", func() {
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

	label := locales.SettingsProviderProbe()
	if d.IsProbingProtocol {
		label = locales.SettingsProviderProbing()
	}
	// 高度对齐下拉（theme.Middle = 32px）：两个控件并排却不齐高会显得很业余。
	btn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: action.Default, Size: theme.Middle,
	}).Shrink(0).Label(locales.SettingsProviderProbeProtocol())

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
			display.Text(c, locales.SettingsProviderProbeSuggestion(config.ProtocolLabel(d.ProtocolProbeSuggest)),
				display.TextProps{FontSize: FontSmall, Rows: 2}).Grow(1).Basis(0).MinWidth(0)
			if action.Button(c, locales.SettingsProviderSwitch(), action.ButtonProps{Size: theme.Small}).Clicked() {
				app.ApplyProbedProtocol(p.ID)
			}
			if action.Button(c, locales.SettingsProviderIgnore(), action.ButtonProps{Size: theme.Small}).Clicked() {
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
