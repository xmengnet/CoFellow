package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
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
		groups = append(groups, modelProviderRailGroup{title: locales.SettingsProviderEnabled(), providers: enabled})
	}
	if len(disabled) > 0 {
		groups = append(groups, modelProviderRailGroup{title: locales.SettingsProviderDisabled(), providers: disabled})
	}
	return groups
}

// renderModelProviderSection 模型设置：供应商导航 + 详情 / 添加供应商。

// modelProviderHeaderActions 右上动作组：刷新配置 + 添加供应商。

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
						display.Text(c, locales.SettingsProviderNone(), display.TextProps{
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
	}).FillWidth().Justify(ui.Start).Label(locales.SettingsProviderRailItem() + p.Name)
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
