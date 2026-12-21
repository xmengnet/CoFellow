package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/locales"
)

// taskHoverCardWidth 悬停卡片宽度：对齐原版 TaskRowIdentityHoverCard 的 w-80。
const taskHoverCardWidth float32 = 320

// taskRowHoverCard 渲染会话行的悬停信息卡（对齐原版 TaskRowIdentityHoverCard）。
//
// 触发与字段口径：
//   - 整行是触发器（原版挂在 TaskListItem / grouped row 上），鼠标停留后在行的
//     右侧顶部展开；移开即销毁，不写任何任务/工作区状态。
//   - 标题：普通任务是项目名（无项目时是工作区目录名），worktree 任务是
//     「<仓库名> · <bucket>」，与行内 worktree 图标同源。
//   - 路径：任务真正的工作目录（worktree 任务用 worktree cwd，不能用项目主目录），
//     家目录缩成 ~。
//   - 最近活动：会话 updated_at，复用侧栏的相对时间口径。
//   - 分支：HEAD 文案；游离 HEAD 显示「游离 HEAD」，非 Git 仓库不画这一行。
//
// 卡片只在真正显示时才构建内容（mygo TooltipBase 的 fn 仅在 tip 可见时调用），
// 因此每行挂一个 TooltipBase 没有常驻开销；Git 读取走 gitinfo 的 HEAD 缓存。
func (app *ChatApp) taskRowHoverCard(c *ui.Context, row ui.Element, s session.SessionMeta, tk *theme.Tokens) {
	ui.TooltipBase(c, row, func(tip ui.Element) {
		cwd := app.workspacePathForSession(s)
		worktreeRoot := strings.TrimSpace(s.WorktreeRoot)
		icon := lucide.Folder()
		if worktreeRoot != "" {
			icon = lucide.FolderGit2()
		}

		// 原版 side="right" align="start"：卡片左边缘贴住行右边缘，顶部对齐。
		// 窗口太窄、右侧放不下时翻到行的左边（Radix 的默认避让行为），
		// 避免卡片被窗口裁掉半个。
		rowRect := row.Bounds()
		windowWidth, _ := c.Size()
		if windowWidth > 0 && rowRect.X+rowRect.W+8+taskHoverCardWidth > windowWidth {
			tip.AttachTo(row, ui.AnchorTopStart, ui.AnchorTopEnd).MarginEnd(8)
		} else {
			tip.AttachTo(row, ui.AnchorTopEnd, ui.AnchorTopStart).MarginStart(8)
		}
		tip.Width(taskHoverCardWidth).Padding(12).Radius(tk.BorderRadiusLG).
			Background(tk.BgElevated).Border(1, tk.BorderSecondary)
		tk.Elevate(tip, theme.BoxShadowSecondary)

		tip.Children(func() {
			ui.Row(c).AlignItems(ui.Start).Gap(8).Children(func() {
				display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextSecondary)
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					display.Text(c, app.taskWorkspaceLabel(s, cwd), display.TextProps{
						FontSize: FontBody, Rows: 2,
					})
					display.Text(c, abbreviateHomePath(cwd), display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption,
					})
				})
			})

			ui.Row(c).AlignItems(ui.Center).Gap(8).Margin(12, 0, 0, 0).Children(func() {
				display.Icon(c, lucide.Clock(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextTertiary)
				display.Text(c, locales.TaskHoverCardRecentActivity()+formatRelativeTime(s.UpdatedAt), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
			})

			if branch := workspaceHeadLabel(cwd); branch != "" {
				ui.Box(c).FillWidth().Height(1).Margin(12, 0, 0, 0).Background(tk.BorderSecondary)
				ui.Row(c).AlignItems(ui.Center).Gap(8).Margin(12, 0, 0, 0).Children(func() {
					display.Icon(c, lucide.GitBranch(), display.IconProps{Size: display.IconSmall}).
						TextColor(tk.TextTertiary)
					display.Text(c, branch, display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption, Rows: 2,
					})
				})
			}
		})
	})
}

// taskWorkspaceLabel 返回悬停卡片的标题。
//
// worktree 任务与原版一致用「<仓库名> · <bucket>」；普通任务用项目名，
// 不属于任何项目时回落到工作区目录名（默认工作区显示「默认工作区」）。
func (app *ChatApp) taskWorkspaceLabel(s session.SessionMeta, cwd string) string {
	if root := strings.TrimSpace(s.WorktreeRoot); root != "" {
		return app.worktreeDisplayName(s, root)
	}
	if id := strings.TrimSpace(s.ProjectID); id != "" {
		if p := app.GetProject(id); p != nil && strings.TrimSpace(p.Name) != "" {
			return strings.TrimSpace(p.Name)
		}
	}
	if name := workspaceDisplayName(cwd); name != "" {
		return name
	}
	return locales.GitInfoDefaultWorkspace()
}
