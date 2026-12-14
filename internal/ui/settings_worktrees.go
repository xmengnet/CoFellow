package ui

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/theme"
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
						display.Text(c, fmt.Sprintf("%d 个 · 约 %s",
							len(app.WorktreeManagerEntries), formatWorktreeSize(total)),
							display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
					}
					ui.Spacer(c)
					refresh := worktreeSmallButton(c, tk, "刷新 worktree 列表", "刷新")
					if refresh.Clicked() {
						app.RefreshWorktreeManager()
					}
				})

				display.Text(c,
					"本机所有项目的受管 worktree。删除后使用它的任务会保留，但变为只读；未提交改动和未跟踪文件会一并丢失。",
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})

				if app.WorktreeManagerLoading {
					display.Text(c, "正在扫描 worktree…", display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					})
					return
				}
				if app.WorktreeManagerErr != "" {
					display.Text(c, "读取失败："+app.WorktreeManagerErr, display.TextProps{
						Type: display.TextDanger, FontSize: FontSmall,
					})
					return
				}
				if len(app.WorktreeManagerEntries) == 0 {
					display.Text(c, "还没有 worktree。在新建任务时勾选「worktree」即可创建。",
						display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
					return
				}

				app.renderWorktreeGroups(c, tk, app.WorktreeManagerEntries)
			})
		})
	})
}
