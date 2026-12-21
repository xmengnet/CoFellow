package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/locales"
)

// 本文件提供自绘右键菜单（ContextMenuBase）共用的行样式与分组分隔线，
// 让任务菜单、项目菜单与「移动到分组」子菜单共用同一套 Lobe 视觉，
// 并支持菜单项右侧的「›」子菜单指示（docs/ui-reference/02-sidebar.md §7）。

// menuPanel 给右键菜单面板套用 Lobe 浮层样式（圆角、内边距、抬升阴影）。
func menuPanel(panel ui.Element, tk *theme.Tokens) {
	panel.Padding(4).Radius(tk.BorderRadius).MinWidth(220).Background(tk.BgElevated)
	tk.Elevate(panel, theme.BoxShadowSecondary)
}

// menuRow 渲染一行菜单项，返回本帧是否被点击。
// label 是文案，icon 是前置图标（可空），trailing 是右侧标记（如「›」子菜单指示），
// danger 使用错误色（归档/删除等破坏性操作）。
func menuRow(c *ui.Context, item ui.Element, tk *theme.Tokens, label string, icon *ui.SVG, trailing string, danger bool) bool {
	item.Padding(6, 12).MinHeight(32).Radius(tk.BorderRadiusSM).
		AlignSelf(ui.Stretch).FontSize(FontBody).Cursor(ui.CursorPointer)

	fg, iconColor := tk.Text, tk.TextSecondary
	if danger {
		fg, iconColor = tk.Error, tk.Error
	}
	if item.IsDisabled() {
		// 禁用项（如「移动到分组」里当前所在的分组）用弱化色 + 半透明，
		// 让「不可选」在视觉上成立，而不只是点击无效。
		fg, iconColor = tk.TextDisabled, tk.TextDisabled
		item.Opacity(0.5)
	}
	switch {
	case item.IsDisabled():
		// 禁用项不画 hover/pressed 底色，避免看起来仍可点。
	case item.Pressed():
		item.Background(tk.FillSecondary)
	case item.Highlighted() && danger:
		item.Background(tk.ErrorBg)
	case item.Highlighted():
		item.Background(tk.FillTertiary)
	}
	item.TextColor(fg)

	item.Children(func() {
		ui.Row(c).Grow(1).AlignItems(ui.Center).Children(func() {
			if icon != nil {
				ui.Icon(c, icon).FontSize(14).TextColor(iconColor).Margin(0, 10, 0, 0)
			}
			ui.Text(c, label).Grow(1).SingleLine()
			if trailing != "" {
				ui.Text(c, trailing).FontSize(FontSmall).TextColor(tk.TextTertiary).Padding(0, 4, 0, 0)
			}
		})
	})

	return !item.IsDisabled() && item.Clicked()
}

// menuDivider 渲染菜单分组之间的 1px 分割线。
func menuDivider(c *ui.Context, tk *theme.Tokens) {
	ui.Box(c).Height(1).Margin(4, 0).AlignSelf(ui.Stretch).Background(tk.Border)
}

// menuSubmenuRow 渲染子菜单触发项：文案 + 右侧「›」指示，悬停时由 mygo 自动展开子菜单。
func menuSubmenuRow(c *ui.Context, item ui.Element, tk *theme.Tokens, label string, icon *ui.SVG) {
	item.Padding(6, 12).MinHeight(32).Radius(tk.BorderRadiusSM).
		AlignSelf(ui.Stretch).FontSize(FontBody).Cursor(ui.CursorPointer)
	item.HasPopup(ui.PopupMenu)
	if item.Pressed() {
		item.Background(tk.FillSecondary)
	} else if item.Highlighted() {
		item.Background(tk.FillTertiary)
	}
	item.TextColor(tk.Text)
	item.Children(func() {
		ui.Row(c).Grow(1).AlignItems(ui.Center).Children(func() {
			if icon != nil {
				ui.Icon(c, icon).FontSize(14).TextColor(tk.TextSecondary).Margin(0, 10, 0, 0)
			}
			ui.Text(c, label).Grow(1).SingleLine()
			ui.Text(c, "›").FontSize(FontBody).TextColor(tk.TextTertiary)
		})
	})
}

// shortTitle 规整任务标题，侧栏单行展示用。
func shortTitle(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return locales.MenusUntitledTask()
	}
	return title
}
