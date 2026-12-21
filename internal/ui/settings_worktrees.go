package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/locales"
)

// renderSettingsWorktrees 渲染「设置 → Worktrees」。
//
// 与原版一致：管理面按设备统一列出本机所有受管 worktree（含遗留项），
// 列表内容与项目右键的 Worktrees… 弹窗共用同一份扫描结果与行组件。
func (app *ChatApp) renderSettingsWorktrees(c *ui.Context, tk *theme.Tokens) {
	app.ensureWorktreeManagerLoaded()

	ui.Column(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
			ui.Column(c).FillWidth().Padding(20).Gap(14).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
					display.Text(c, "Worktrees", display.TextProps{
						FontSize: FontTitle, Strong: true,
					})
					if !app.WorktreeManagerLoading {
						total := int64(0)
						for _, entry := range app.WorktreeManagerEntries {
							total += entry.Size
						}
						display.Text(c, locales.SettingsWorktreesSummary(
							len(app.WorktreeManagerEntries), formatWorktreeSize(total)),
							display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
					}
					ui.Spacer(c)
					refresh := worktreeSmallButton(c, tk, locales.SettingsWorktreesRefreshList(), locales.SettingsWorktreesRefresh())
					if refresh.Clicked() {
						app.RefreshWorktreeManager()
					}
				})

				display.Text(c,
					locales.SettingsWorktreesDescription(),
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})

				if app.WorktreeManagerLoading {
					display.Text(c, locales.SettingsWorktreesScanning(), display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					})
					return
				}
				if app.WorktreeManagerErr != "" {
					display.Text(c, locales.SettingsWorktreesReadFailed()+app.WorktreeManagerErr, display.TextProps{
						Type: display.TextDanger, FontSize: FontSmall,
					})
					return
				}
				if len(app.WorktreeManagerEntries) == 0 {
					display.Text(c, locales.SettingsWorktreesEmpty(),
						display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
					return
				}

				app.renderWorktreeGroups(c, tk, app.WorktreeManagerEntries)
			})
		})
	})
}
