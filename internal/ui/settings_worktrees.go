package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/locales"
)

// renderSettingsWorktrees 渲染「设置 → Worktrees」。
//
// 与原版一致：管理面按设备统一列出本机所有受管 worktree（含遗留项），
// 列表内容与项目右键的 Worktrees… 弹窗共用同一份扫描结果与行组件。
//
// 版式与其它设置页统一：页首标题 + 说明，下面一张描边列表卡片，
// 卡片表头放统计与刷新，卡片内按项目分组、行间用分隔线。整页走 settingsScrollBody，
// 内容超出时由外层滚动区滚动（旧实现把 ScrollArea 塞进一个没有尺寸约束的列里，
// 滚动区拿不到可视高度，于是整页滚不动）。
func (app *ChatApp) renderSettingsWorktrees(c *ui.Context, tk *theme.Tokens) {
	app.ensureWorktreeManagerLoaded()

	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, "Worktrees", locales.SettingsWorktreesDescription())

		if app.WorktreeManagerLoading {
			app.renderWorktreeSkeleton(c, tk)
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

		total := int64(0)
		for _, entry := range app.WorktreeManagerEntries {
			total += entry.Size
		}
		settingsListCard(c, tk, func() {
			display.Text(c, locales.SettingsWorktreesSummary(
				len(app.WorktreeManagerEntries), formatWorktreeSize(total)),
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			ui.Spacer(c)
			refresh := worktreeSmallButton(c, tk, locales.SettingsWorktreesRefreshList(), locales.SettingsWorktreesRefresh())
			if refresh.Clicked() {
				app.RefreshWorktreeManager()
			}
		}, func() {
			app.renderWorktreeGroups(c, tk, app.WorktreeManagerEntries)
		})
	})
}

// renderWorktreeSkeleton 扫描中的骨架屏：一张卡片里铺几行占位，避免整页空白。
func (app *ChatApp) renderWorktreeSkeleton(c *ui.Context, tk *theme.Tokens) {
	const anim = display.SkeletonFade
	settingsListCard(c, tk, func() {
		display.Skeleton(c, display.SkeletonProps{Width: 120, Height: 12, Animation: anim})
	}, func() {
		for i := 0; i < 4; i++ {
			if i > 0 {
				settingsCardDivider(c, tk)
			}
			ui.Column(c).FillWidth().Padding(10, settingsRowPaddingX).Gap(6).Children(func() {
				display.Skeleton(c, display.SkeletonProps{Width: 220, Height: 14, Animation: anim})
				display.Skeleton(c, display.SkeletonProps{Width: 320, Height: 11, Animation: anim})
			})
		}
	})
}
