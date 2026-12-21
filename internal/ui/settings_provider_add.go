package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// settingsAddProviderPanel 右栏的「添加供应商」二级视图：返回条 + 两列卡片栅格。
func (app *ChatApp) settingsAddProviderPanel(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).FillHeight().Children(func() {
		ui.Row(c).Height(56).Shrink(0).Padding(0, 20).AlignItems(ui.Center).Gap(8).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
			back := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Text, Size: theme.Small,
			}).Justify(ui.Start).Label(locales.SettingsProviderBackToDetail())
			back.Children(func() {
				display.Icon(c, lucide.ArrowLeft(), display.IconProps{Size: 13}).TextColor(tk.TextSecondary)
				display.Text(c, locales.SettingsProviderBack(), display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			})
			if back.Clicked() {
				app.SettingsAddProviderOpen = false
			}
			display.Text(c, locales.SettingsProviderAddProvider(), display.TextProps{FontSize: FontBody, Strong: true})
		})

		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
			ui.Column(c).FillWidth().AlignItems(ui.Start).Padding(16, 20, 20, 20).Children(func() {
				ui.Column(c).FillWidth().MaxWidth(settingsContentMaxWidth).Gap(10).Children(func() {
					display.Text(c, locales.SettingsProviderAddHint(),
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
		Cursor(ui.CursorPointer).Label(locales.SettingsProviderAddPreset() + preset.Name)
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
			display.Tag(c, locales.SettingsProviderDisabled(), display.TagProps{Size: theme.Small, Color: display.TagWarning})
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
		Cursor(ui.CursorPointer).Label(locales.SettingsProviderCreateCustom())
	if card.Hovered() {
		card.Background(tk.FillTertiary)
	}
	card.Children(func() {
		ui.Box(c).Size(32, 32).Shrink(0).Radius(tk.BorderRadius).Background(tk.Fill).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			display.Icon(c, lucide.Plus(), display.IconProps{Size: 16}).TextColor(tk.TextSecondary)
		})
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
			display.Text(c, locales.SettingsProviderCreateCustom(), display.TextProps{
				FontSize: FontBody, Strong: true, Rows: 1,
			})
			display.Text(c, locales.SettingsProviderCustomHint(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		})
		display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
	})
	if card.Clicked() {
		app.AddCustomProvider()
	}
}
