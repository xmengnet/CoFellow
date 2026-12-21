package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/locales"
)

// projectContextMenu 渲染项目行的上下文菜单，并返回菜单的 open 指针。
//
// 修复背景：项目行悬停出现的「⋯」以前只是一个没有接点击的 ActionIcon，
// 实际菜单只能靠右键打开。现在「⋯」与右键共用这一个 ContextMenuBase：
//   - 右键由 mygo 在指针处展开；
//   - 「⋯」点击把 open 置为 true，由 mygo 在项目行下方展开（同一组条目）；
//   - 返回的指针交给调用方，在「⋯」的 Clicked() 里翻转。
//
// 条目清单与右键版本保持一一对应，不再另外维护一份 overlay.MenuItem 列表。
func (app *ChatApp) projectContextMenu(c *ui.Context, row ui.Element, p *ProjectItem, tk *theme.Tokens, toggle bool) *bool {
	open := ui.Local(row, "projectContextMenu", func() bool { return false })
	// 「⋯」点击与菜单构建在同一帧完成：先翻转 open，再交给 ContextMenuBase，
	// 菜单才能立刻展开，而不是等下一次输入事件才刷新。
	if toggle {
		*open = !*open
	}
	m := ui.ContextMenuBase(c, row, open)

	m.Popup(func(panel ui.Element) {
		menuPanel(panel, tk)
		panel.Children(func() {
			if menuRow(c, m.Item(), tk, locales.ProjectMenuNewTask(), lucide.MessageCirclePlus(), "", false) {
				app.handleProjectContextMenuAction(c, p, "new_task")
			}
			if menuRow(c, m.Item(), tk, locales.ProjectMenuViewFiles(), lucide.ListTree(), "", false) {
				app.handleProjectContextMenuAction(c, p, "view_files")
			}
			if menuRow(c, m.Item(), tk, locales.ProjectMenuOpenInFileManager(), lucide.FolderOpen(), "", false) {
				app.handleProjectContextMenuAction(c, p, "open_fm")
			}
			if menuRow(c, m.Item(), tk, locales.ProjectMenuEdit(), lucide.Pencil(), "", false) {
				app.handleProjectContextMenuAction(c, p, "edit_project")
			}
			// Worktrees 管理只在 Git 项目上出现（作为入口门槛）；弹窗本身是
			// 设备级列表，会列出所有项目的受管 worktree（含遗留项）。
			if app.canManageWorktrees(p.Path) {
				if menuRow(c, m.Item(), tk, "Worktrees…", lucide.GitBranch(), "", false) {
					app.WorktreeManagerOpen = true
					app.WorktreeManagerConfirmPath = ""
					app.RefreshWorktreeManager()
				}
			}
			if menuRow(c, m.Item(), tk, locales.ProjectMenuPin(), lucide.Pin(), "", false) {
				app.handleProjectContextMenuAction(c, p, "pin_project")
			}
			if menuRow(c, m.Item(), tk, locales.ProjectMenuRemove(), lucide.Trash2(), "", true) {
				app.handleProjectContextMenuAction(c, p, "delete_project")
			}

			menuDivider(c, tk)

			if menuRow(c, m.Item(), tk, locales.ProjectMenuManage(), lucide.FolderCog(), "", false) {
				app.handleProjectContextMenuAction(c, p, "manage_projects")
			}
		})
	})

	return open
}
