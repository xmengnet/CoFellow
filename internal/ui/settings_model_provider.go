package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/locales"
)

const (
	modelBadgeNeutral modelBadgeKind = iota
	modelBadgeVision
	modelBadgeImage
	modelBadgeReasoning
	modelBadgeTools
)

func (app *ChatApp) renderModelProviderSection(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Children(func() {
		// 顶部说明与动作栏：与原生一致，说明占左侧、刷新与新增靠右。
		ui.Row(c).FillWidth().Shrink(0).Padding(16, 20, 12, 20).AlignItems(ui.Center).Gap(12).
			Children(func() {
				display.Text(c,
					locales.SettingsModelProviderIntro(),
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

func (app *ChatApp) modelProviderHeaderActions(c *ui.Context, tk *theme.Tokens) {
	refresh := action.ActionIcon(c, lucide.RefreshCw(), action.ActionIconProps{
		Size: theme.Small, Title: locales.SettingsModelProviderReload(),
	})
	if refresh.Clicked() {
		app.ReloadSettingsDraft()
	}

	// 添加供应商：用 Lobe 的 Primary 按钮，视觉上比旧的自绘灰底按钮更像主操作。
	if action.Button(c, locales.SettingsProviderAddProvider(), action.ButtonProps{Variant: action.Primary, Size: theme.Middle}).
		Clicked() {
		app.SettingsAddProviderOpen = true
		app.SettingsProviderMenuOpen = false
	}
}
