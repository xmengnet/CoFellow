package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/session"
)

// 本文件实现「设置 → 项目」的管理页：
//   - 项目清单来自 ChatApp.Projects（与侧栏、项目选择器同一份事实）；
//   - 勾选只是界面草稿，确认后才走 RemoveProjects 批量移除；
//   - 移除只影响项目清单与会话归属，不删除会话、记忆或磁盘文件。

// ProjectManagerState 是项目管理页的临时 UI 状态，不写配置。
type ProjectManagerState struct {
	Query       string          // 搜索项目名 / 路径
	Selected    map[string]bool // 勾选草稿：项目 ID -> 是否选中
	ConfirmOpen bool            // 移除确认弹窗是否打开
	PendingIDs  []string        // 打开确认弹窗时冻结的待移除项目 ID
}

// projectSessionStats 单个项目的会话统计（只统计未归档会话，与侧栏项目树一致）。
type projectSessionStats struct {
	count      int
	lastActive time.Time
}

// selectedIn 返回当前可见项目中的选中项（保持项目清单顺序）。
func (st *ProjectManagerState) selectedIn(projects []*ProjectItem) []*ProjectItem {
	if st == nil || len(st.Selected) == 0 {
		return nil
	}
	out := make([]*ProjectItem, 0, len(projects))
	for _, p := range projects {
		if st.Selected[p.ID] {
			out = append(out, p)
		}
	}
	return out
}

// setSelected 写入单个项目的勾选草稿。
func (st *ProjectManagerState) setSelected(id string, selected bool) {
	if st.Selected == nil {
		st.Selected = make(map[string]bool)
	}
	if selected {
		st.Selected[id] = true
	} else {
		delete(st.Selected, id)
	}
}

// clear 清空勾选与确认状态。
func (st *ProjectManagerState) clear() {
	st.Selected = make(map[string]bool)
	st.ConfirmOpen = false
	st.PendingIDs = nil
}

// prune 丢弃已经不在项目清单里的残留选择（项目可能从侧栏右键删除）。
func (st *ProjectManagerState) prune(projects []*ProjectItem) {
	if len(st.Selected) == 0 {
		return
	}
	alive := make(map[string]bool, len(projects))
	for _, p := range projects {
		alive[p.ID] = true
	}
	for id := range st.Selected {
		if !alive[id] {
			delete(st.Selected, id)
		}
	}
}

// requestRemoval 冻结当前勾选的项目并打开确认框。
func (st *ProjectManagerState) requestRemoval(projects []*ProjectItem) {
	selected := st.selectedIn(projects)
	if len(selected) == 0 {
		return
	}
	ids := make([]string, 0, len(selected))
	for _, p := range selected {
		ids = append(ids, p.ID)
	}
	st.PendingIDs = ids
	st.ConfirmOpen = true
}

// projectStatsByID 从会话元数据聚合每个项目的会话数与最近活动时间。
func projectStatsByID(list []session.SessionMeta) map[string]projectSessionStats {
	stats := make(map[string]projectSessionStats)
	for _, m := range list {
		if m.ProjectID == "" || m.Archived {
			continue
		}
		item := stats[m.ProjectID]
		item.count++
		if m.UpdatedAt.After(item.lastActive) {
			item.lastActive = m.UpdatedAt
		}
		stats[m.ProjectID] = item
	}
	return stats
}

// filterProjects 按名称或路径过滤项目，保持清单原有顺序。
func filterProjects(projects []*ProjectItem, query string) []*ProjectItem {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return projects
	}
	out := make([]*ProjectItem, 0, len(projects))
	for _, p := range projects {
		if strings.Contains(strings.ToLower(p.Name), q) || strings.Contains(strings.ToLower(p.Path), q) {
			out = append(out, p)
		}
	}
	return out
}

// formatProjectActivity 把最近活动时间渲染成「刚刚 / N 分钟前 / 昨天 / N 天前」。
func formatProjectActivity(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	diff := time.Since(t)
	if diff < time.Minute {
		return "刚刚"
	}
	if diff < time.Hour {
		return fmt.Sprintf("%d 分钟前", int(diff.Minutes()))
	}
	if diff < 24*time.Hour {
		return fmt.Sprintf("%d 小时前", int(diff.Hours()))
	}
	days := int(diff.Hours() / 24)
	if days == 1 {
		return "昨天"
	}
	if days < 30 {
		return fmt.Sprintf("%d 天前", days)
	}
	months := days / 30
	if months < 12 {
		return fmt.Sprintf("%d 个月前", months)
	}
	return fmt.Sprintf("%d 年前", months/12)
}

// renderProjectManagement 「设置 → 项目」整页：导语 + 搜索 + 列表 + 底部选择栏。
func (app *ChatApp) renderProjectManagement(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.ProjectManager
	if st.Selected == nil {
		st.Selected = make(map[string]bool)
	}
	st.prune(app.Projects)

	var metas []session.SessionMeta
	if app.SessionStore != nil {
		metas, _ = app.SessionStore.ListSessions()
	}
	stats := projectStatsByID(metas)
	visible := filterProjects(app.Projects, st.Query)
	selected := st.selectedIn(visible)

	ui.Column(c).Fill().Children(func() {
		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
			ui.Column(c).FillWidth().Padding(20).Gap(14).Children(func() {
				display.Text(c,
					"移除项目只会把它从侧栏和项目选择器中拿掉。会话仍保留在最近和搜索中，磁盘上的文件不受影响。",
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})

				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Width(300).Children(func() {
						field.Input(c, &st.Query, field.InputProps{
							Variant:     field.InputFilled,
							Size:        formFieldSize,
							Placeholder: "搜索项目或文件夹",
							Prefix:      lucide.Search(),
						}).Label("搜索项目或文件夹")
					})
					ui.Spacer(c)
					display.Text(c, fmt.Sprintf("共 %d 个项目", len(visible)), display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					})
				})

				app.renderProjectTable(c, tk, visible, stats, st)
			})
		}).Grow(1).Basis(0).MinHeight(0)

		if len(selected) > 0 {
			app.renderProjectSelectionBar(c, tk, len(selected), len(visible))
		}
	})

	app.renderProjectRemovalDialog(c, tk)
}

// renderProjectTable 项目列表：表头全选 + 每行勾选 / 打开文件夹。
func (app *ChatApp) renderProjectTable(c *ui.Context, tk *theme.Tokens, projects []*ProjectItem, stats map[string]projectSessionStats, st *ProjectManagerState) {
	if len(projects) == 0 {
		ui.Column(c).FillWidth().Padding(32).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.Folder(), display.IconProps{Size: 20}).TextColor(tk.TextTertiary)
			message := "暂无项目"
			if strings.TrimSpace(st.Query) != "" {
				message = "没有匹配的项目"
			}
			display.Text(c, message, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
		})
		return
	}

	selectedInView := 0
	for _, p := range projects {
		if st.Selected[p.ID] {
			selectedInView++
		}
	}
	all := ui.CheckOff
	switch {
	case selectedInView == len(projects):
		all = ui.CheckOn
	case selectedInView > 0:
		all = ui.CheckMixed
	}

	ui.Column(c).FillWidth().Radius(10).Clip().Border(1, tk.BorderSecondary).
		Background(tk.BgElevated).Children(func() {
		// 表头
		ui.Row(c).FillWidth().Height(34).Padding(0, 12).AlignItems(ui.Center).Gap(10).Children(func() {
			selectAll := ui.CheckboxStateBase(c, &all).Label("全选可见项目")
			selectAll.Children(func() {
				projectCheckboxFace(c, tk, all)
			})
			if selectAll.Changed() {
				for _, p := range projects {
					if all == ui.CheckOn {
						st.setSelected(p.ID, true)
					} else {
						st.setSelected(p.ID, false)
					}
				}
			}
			display.Text(c, "项目", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Strong: true})
			ui.Spacer(c)
			projectColumnLabel(c, "会话", 48)
			projectColumnLabel(c, "最近活动", 80)
			ui.Box(c).Width(20)
		})

		for i, p := range projects {
			if i > 0 {
				ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)
			}
			app.renderProjectRow(c, tk, p, stats[p.ID], st)
		}
	})
}

// renderProjectRow 单行项目：勾选、名称与路径、会话数、最近活动、打开文件夹。
func (app *ChatApp) renderProjectRow(c *ui.Context, tk *theme.Tokens, p *ProjectItem, stats projectSessionStats, st *ProjectManagerState) {
	row := ui.Row(c).FillWidth().MinHeight(48).Padding(0, 12).AlignItems(ui.Center).
		Gap(10).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(tk.FillTertiary)
	}

	row.Children(func() {
		checked := st.Selected[p.ID]
		cb := ui.CheckboxBase(c, &checked).Label("选择项目 " + p.Name)
		cb.Children(func() {
			projectCheckboxFace(c, tk, checkedOfBool(checked))
		})
		if cb.Changed() {
			st.setSelected(p.ID, checked)
		}

		display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
			display.Text(c, p.Name, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			display.Text(c, p.Path, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Code: true, Rows: 1,
			})
		})

		projectColumnValue(c, fmt.Sprintf("%d", stats.count), 48)
		projectColumnValue(c, formatProjectActivity(stats.lastActive), 80)

		if action.ActionIcon(c, lucide.FolderOpen(), action.ActionIconProps{
			Size: theme.Small, Title: "在文件管理器中打开 " + p.Path,
		}).Clicked() {
			openInFileManager(p.Path)
		}
	})

	// 整行可点选；复选框自身是更深一层的交互目标，不会与行点击叠加成两次切换。
	if row.Clicked() {
		st.setSelected(p.ID, !st.Selected[p.ID])
	}
}

// renderProjectSelectionBar 底部选择栏：已选数量、清除与批量移除入口。
func (app *ChatApp) renderProjectSelectionBar(c *ui.Context, tk *theme.Tokens, selected, total int) {
	ui.Row(c).FillWidth().Shrink(0).MinHeight(52).Padding(10, 20).
		AlignItems(ui.Center).Gap(10).
		BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).
		Background(tk.BgElevated).Children(func() {
		display.Text(c, fmt.Sprintf("已选 %d 个", selected), display.TextProps{FontSize: FontBody, Strong: true})
		display.Text(c, fmt.Sprintf("共 %d 个", total), display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall,
		})
		if action.Button(c, "清除", action.ButtonProps{
			Variant: action.Text, Size: theme.Middle,
		}).Clicked() {
			app.SettingsDraft.ProjectManager.clear()
		}
		ui.Spacer(c)

		label := fmt.Sprintf("移除 %d 个项目", selected)
		remove := ui.ButtonBase(c).Height(32).PaddingX(12).Radius(tk.BorderRadius).
			AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label(label).
			Background(tk.ErrorFill).Border(1, tk.ErrorBorder)
		if remove.Hovered() {
			remove.Background(tk.ErrorFillSecondary)
		}
		remove.Children(func() {
			display.Icon(c, lucide.Trash2(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.ErrorText)
			display.Text(c, label, display.TextProps{FontSize: FontBody, Strong: true}).
				TextColor(tk.ErrorText)
		})
		if remove.Clicked() {
			app.SettingsDraft.ProjectManager.requestRemoval(filterProjects(app.Projects, app.SettingsDraft.ProjectManager.Query))
		}
	})
}

// renderProjectRemovalDialog 批量移除确认：冻结的 ID 在确认前不会再变化。
func (app *ChatApp) renderProjectRemovalDialog(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.ProjectManager
	if !st.ConfirmOpen {
		st.PendingIDs = nil
		return
	}

	ids := append([]string(nil), st.PendingIDs...)
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		if p := app.GetProject(id); p != nil {
			names = append(names, p.Name)
		}
	}
	if len(names) == 0 {
		st.ConfirmOpen = false
		st.PendingIDs = nil
		return
	}

	open := true
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.55))
		panel.Width(440).Padding(20).Radius(12).AlignItems(ui.Stretch).Gap(14).
			Background(tk.BgElevated).Border(1, tk.Border)
		panel.Shadow(0, 24, 64, 0, ui.RGBA(0, 0, 0, 0.45)).
			Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.3))

		panel.Children(func() {
			display.Text(c, fmt.Sprintf("移除 %d 个项目？", len(names)), display.TextProps{
				FontSize: FontTitle, Strong: true,
			})
			display.Text(c,
				"项目会从侧栏和项目选择器中移除，所属会话会回到任务列表。磁盘上的文件不会被删除。",
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})

			ui.Column(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadius).Gap(2).
				Background(tk.FillTertiary).Children(func() {
				for _, name := range names {
					display.Text(c, name, display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1})
				}
			})

			ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
				if action.Button(c, "取消", action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				}).Clicked() {
					open = false
				}
				remove := action.Button(c, "移除", action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				})
				remove.Background(tk.ErrorFill).Border(1, tk.ErrorBorder).TextColor(tk.ErrorText)
				if remove.Clicked() {
					app.RemoveProjects(ids)
					open = false
				}
			})
		})
	})

	if !open {
		st.ConfirmOpen = false
		st.PendingIDs = nil
	}
}

// projectCheckboxFace 画 16px 复选框：选中为实心勾，半选为横杠。
func projectCheckboxFace(c *ui.Context, tk *theme.Tokens, state ui.CheckState) {
	box := ui.Box(c).Size(16, 16).Radius(4).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center)
	if state == ui.CheckOff {
		box.Border(1, tk.Border).Background(tk.BgContainer)
	} else {
		box.Background(tk.Primary)
	}
	box.Children(func() {
		switch state {
		case ui.CheckOn:
			display.Icon(c, lucide.Check(), display.IconProps{Size: 11}).TextColor(tk.BgContainer)
		case ui.CheckMixed:
			ui.Box(c).Size(8, 2).Radius(1).Background(tk.BgContainer)
		}
	})
}

// checkedOfBool 把布尔勾选转换成复选框状态。
func checkedOfBool(checked bool) ui.CheckState {
	if checked {
		return ui.CheckOn
	}
	return ui.CheckOff
}

// projectColumnLabel 表头右对齐的列名。
func projectColumnLabel(c *ui.Context, label string, width float32) {
	ui.Row(c).Width(width).Justify(ui.End).Children(func() {
		display.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
	})
}

// projectColumnValue 行内右对齐的列值。
func projectColumnValue(c *ui.Context, value string, width float32) {
	ui.Row(c).Width(width).Justify(ui.End).Children(func() {
		display.Text(c, value, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 1})
	})
}
