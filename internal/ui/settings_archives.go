package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/config"
	"zcode-go/internal/session"
)

// 本文件实现「设置 → 归档管理」：
//   - 只展示 archived=true 的会话，按项目分组；
//   - 恢复只清归档标记；删除永久移除会话 JSON，必须二次确认；
//   - 本期不提供自动归档开关 / 保留天数（见 docs/settings-spec.md §6）。

const archiveUnclassifiedKey = "__unclassified__"

// ArchiveManagerState 是归档管理页的临时 UI 状态，不写配置。
type ArchiveManagerState struct {
	Query         string                // 搜索会话标题 / 项目名 / 工作区路径
	Expanded      map[string]bool       // 分组折叠状态：group key -> 是否展开
	ConfirmOpen   bool                  // 删除确认框是否打开
	PendingDelete []archiveDeleteTarget // 打开确认框时冻结的待删除会话
}

// archiveDeleteTarget 冻结一个待删除会话的展示信息，避免确认期间列表刷新导致错删。
type archiveDeleteTarget struct {
	ID    string
	Title string
}

// archiveSessionGroup 一个项目下的归档会话分组。
type archiveSessionGroup struct {
	key      string
	title    string
	sessions []session.SessionMeta
}

// archiveSessionIDs 返回分组内全部会话 ID。
func archiveSessionIDs(list []session.SessionMeta) []string {
	ids := make([]string, 0, len(list))
	for _, m := range list {
		ids = append(ids, m.ID)
	}
	return ids
}

// archiveTargets 把会话元数据转成确认框使用的删除目标。
func archiveTargets(list []session.SessionMeta) []archiveDeleteTarget {
	targets := make([]archiveDeleteTarget, 0, len(list))
	for _, m := range list {
		targets = append(targets, archiveDeleteTarget{ID: m.ID, Title: m.Title})
	}
	return targets
}

// requestDelete 冻结待删除批次并打开确认框。
func (st *ArchiveManagerState) requestDelete(targets []archiveDeleteTarget) {
	if len(targets) == 0 {
		return
	}
	st.PendingDelete = append([]archiveDeleteTarget(nil), targets...)
	st.ConfirmOpen = true
}

// archiveProjectTitle 分组标题：项目名 / 未归类 / 已移除的项目。
func archiveProjectTitle(projects []*ProjectItem, projectID string) string {
	if projectID == "" {
		return "未归类"
	}
	for _, p := range projects {
		if p.ID == projectID {
			return p.Name
		}
	}
	return "已移除的项目 · " + projectID
}

// buildArchiveGroups 过滤并分组归档会话；组内与组间均按更新时间倒序。
func buildArchiveGroups(projects []*ProjectItem, archived []session.SessionMeta, query string) []archiveSessionGroup {
	q := strings.ToLower(strings.TrimSpace(query))
	byKey := make(map[string]*archiveSessionGroup)
	for _, m := range archived {
		if !m.Archived {
			continue
		}
		key := m.ProjectID
		if key == "" {
			key = archiveUnclassifiedKey
		}
		title := archiveProjectTitle(projects, m.ProjectID)
		if q != "" &&
			!strings.Contains(strings.ToLower(m.Title), q) &&
			!strings.Contains(strings.ToLower(m.WorkspacePath), q) &&
			!strings.Contains(strings.ToLower(title), q) {
			continue
		}
		group := byKey[key]
		if group == nil {
			group = &archiveSessionGroup{key: key, title: title}
			byKey[key] = group
		}
		group.sessions = append(group.sessions, m)
	}

	groups := make([]archiveSessionGroup, 0, len(byKey))
	for _, group := range byKey {
		sort.SliceStable(group.sessions, func(i, j int) bool {
			return group.sessions[i].UpdatedAt.After(group.sessions[j].UpdatedAt)
		})
		groups = append(groups, *group)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		left, right := archiveLatestUpdate(groups[i]), archiveLatestUpdate(groups[j])
		if left.Equal(right) {
			return groups[i].title < groups[j].title
		}
		return left.After(right)
	})
	return groups
}

// archiveLatestUpdate 取分组内最近的更新时间，用于组间排序。
func archiveLatestUpdate(group archiveSessionGroup) time.Time {
	var latest time.Time
	for _, m := range group.sessions {
		if m.UpdatedAt.After(latest) {
			latest = m.UpdatedAt
		}
	}
	return latest
}

// renderArchiveManagement 「设置 → 归档管理」整页。
func (app *ChatApp) renderArchiveManagement(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.ArchiveManager
	if st.Expanded == nil {
		st.Expanded = make(map[string]bool)
	}

	var metas []session.SessionMeta
	if app.SessionStore != nil {
		metas, _ = app.SessionStore.ListSessions()
	}
	archived := make([]session.SessionMeta, 0, len(metas))
	for _, m := range metas {
		if m.Archived {
			archived = append(archived, m)
		}
	}
	groups := buildArchiveGroups(app.Projects, archived, st.Query)
	visible := make([]session.SessionMeta, 0, len(archived))
	for _, group := range groups {
		visible = append(visible, group.sessions...)
	}
	searching := strings.TrimSpace(st.Query) != ""
	deleteTargets := visible
	deleteLabel := "删除筛选结果"
	if !searching {
		deleteTargets = archived
		deleteLabel = "全部删除"
	}

	ui.Column(c).Fill().Children(func() {
		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
			ui.Column(c).FillWidth().Padding(20).Gap(14).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
					display.Text(c, "已归档的会话", display.TextProps{FontSize: FontTitle, Strong: true})
					display.Text(c, fmt.Sprintf("%d 个", len(archived)), display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					})
					ui.Spacer(c)
					if len(deleteTargets) > 0 {
						app.archiveDeleteButton(c, tk, deleteLabel, len(deleteTargets), func() {
							st.requestDelete(archiveTargets(deleteTargets))
						})
					}
				})

				display.Text(c,
					"归档会话不会出现在侧栏任务列表中。可以恢复到原项目，或永久删除；删除后无法恢复。",
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})

				ui.Column(c).Width(320).Children(func() {
					field.Input(c, &st.Query, field.InputProps{
						Variant:     field.InputFilled,
						Size:        formFieldSize,
						Placeholder: "搜索已归档会话",
						Prefix:      lucide.Search(),
					}).Label("搜索已归档会话")
				})

				if len(groups) == 0 {
					ui.Column(c).FillWidth().Padding(32).AlignItems(ui.Center).Gap(8).Children(func() {
						display.Icon(c, lucide.Archive(), display.IconProps{Size: 20}).TextColor(tk.TextTertiary)
						message := "暂无归档会话"
						if searching {
							message = "没有匹配的归档会话"
						}
						display.Text(c, message, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
					})
					return
				}

				for _, group := range groups {
					app.renderArchiveGroup(c, tk, group, st, searching)
				}
			})
		}).Grow(1).Basis(0).MinHeight(0)
	})

	app.renderArchiveDeleteDialog(c, tk)
}

// renderArchiveGroup 一个项目分组：组头可折叠，展开后是归档会话行。
func (app *ChatApp) renderArchiveGroup(c *ui.Context, tk *theme.Tokens, group archiveSessionGroup, st *ArchiveManagerState, searching bool) {
	expanded := searching || st.Expanded[group.key]

	head := ui.Row(c).FillWidth().Height(34).Padding(0, 8).Radius(tk.BorderRadius).
		AlignItems(ui.Center).Gap(8).Cursor(ui.CursorPointer)
	if head.Hovered() {
		head.Background(tk.FillTertiary)
	}
	head.Children(func() {
		chevron := lucide.ChevronRight()
		if expanded {
			chevron = lucide.ChevronDown()
		}
		display.Icon(c, chevron, display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
		display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
		display.Text(c, group.title, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
		display.Text(c, fmt.Sprintf("%d 个会话", len(group.sessions)), display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption,
		})
		ui.Spacer(c)

		if action.ActionIcon(c, lucide.ArchiveRestore(), action.ActionIconProps{
			Size: theme.Small, Title: "恢复 " + group.title + " 的全部会话",
		}).Clicked() {
			app.restoreArchivedSessions(archiveSessionIDs(group.sessions))
		}
		if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
			Size: theme.Small, Title: "删除 " + group.title + " 的全部会话",
		}).Clicked() {
			st.requestDelete(archiveTargets(group.sessions))
		}
	})
	if head.Clicked() && !searching {
		st.Expanded[group.key] = !expanded
	}

	if !expanded {
		return
	}

	ui.Column(c).FillWidth().Radius(10).Clip().Border(1, tk.BorderSecondary).
		Background(tk.BgElevated).Children(func() {
		for i, m := range group.sessions {
			if i > 0 {
				ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)
			}
			app.renderArchiveSessionRow(c, tk, m, st)
		}
	})
}

// renderArchiveSessionRow 单条归档会话：标题 / 工作区 / 更新时间 + 恢复 + 删除。
func (app *ChatApp) renderArchiveSessionRow(c *ui.Context, tk *theme.Tokens, m session.SessionMeta, st *ArchiveManagerState) {
	row := ui.Row(c).FillWidth().MinHeight(46).Padding(0, 12).AlignItems(ui.Center).Gap(10)
	if row.Hovered() {
		row.Background(tk.FillTertiary)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
			display.Text(c, m.Title, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			meta := formatProjectActivity(m.UpdatedAt)
			if m.WorkspacePath != "" && m.WorkspacePath != "." {
				meta += " · " + m.WorkspacePath
			}
			display.Text(c, meta, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Code: true, Rows: 1,
			})
		})

		if action.Button(c, "恢复", action.ButtonProps{
			Variant: action.Default, Size: theme.Small,
		}).Clicked() {
			app.restoreArchivedSession(m.ID)
		}
		if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
			Size: theme.Small, Title: "删除会话 " + m.Title,
		}).Clicked() {
			st.requestDelete([]archiveDeleteTarget{{ID: m.ID, Title: m.Title}})
		}
	})
}

// archiveDeleteButton 归档页顶部的红色删除入口（全部删除 / 删除筛选结果）。
func (app *ChatApp) archiveDeleteButton(c *ui.Context, tk *theme.Tokens, label string, count int, onClick func()) {
	text := fmt.Sprintf("%s (%d)", label, count)
	btn := ui.ButtonBase(c).Height(28).PaddingX(10).Radius(tk.BorderRadiusSM).AlignItems(ui.Center).Gap(6).
		Cursor(ui.CursorPointer).Label(text)
	if btn.Hovered() {
		btn.Background(tk.ErrorFillSecondary)
	}
	btn.Children(func() {
		display.Icon(c, lucide.Trash2(), display.IconProps{Size: display.IconSmall}).TextColor(tk.ErrorText)
		display.Text(c, text, display.TextProps{FontSize: FontSmall, Strong: true}).TextColor(tk.ErrorText)
	})
	if btn.Clicked() {
		onClick()
	}
}

// renderArchiveDeleteDialog 永久删除确认：冻结的批次在确认前不会再变化。
func (app *ChatApp) renderArchiveDeleteDialog(c *ui.Context, tk *theme.Tokens) {
	st := &app.SettingsDraft.ArchiveManager
	if !st.ConfirmOpen {
		st.PendingDelete = nil
		return
	}
	targets := append([]archiveDeleteTarget(nil), st.PendingDelete...)
	if len(targets) == 0 {
		st.ConfirmOpen = false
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
			display.Text(c, fmt.Sprintf("删除 %d 个归档会话？", len(targets)), display.TextProps{
				FontSize: FontTitle, Strong: true,
			})
			display.Text(c, "会话记录会从磁盘永久删除，操作无法撤销。", display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})

			shown := targets
			if len(shown) > 6 {
				shown = shown[:6]
			}
			ui.Column(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadius).Gap(2).
				Background(tk.FillTertiary).Children(func() {
				for _, target := range shown {
					display.Text(c, target.Title, display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1})
				}
				if len(targets) > len(shown) {
					display.Text(c, fmt.Sprintf("等 %d 个会话", len(targets)), display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption,
					})
				}
			})

			ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
				if action.Button(c, "取消", action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				}).Clicked() {
					open = false
				}
				remove := action.Button(c, "删除", action.ButtonProps{
					Variant: action.Default, Size: theme.Middle,
				})
				remove.Background(tk.ErrorFill).Border(1, tk.ErrorBorder).TextColor(tk.ErrorText)
				if remove.Clicked() {
					ids := make([]string, 0, len(targets))
					for _, target := range targets {
						ids = append(ids, target.ID)
					}
					app.deleteArchivedSessions(ids)
					open = false
				}
			})
		})
	})

	if !open {
		st.ConfirmOpen = false
		st.PendingDelete = nil
	}
}

// restoreArchivedSession 恢复单个归档会话（只清 archived 标记）。
func (app *ChatApp) restoreArchivedSession(id string) {
	if app.SessionStore == nil {
		return
	}
	if err := app.SessionStore.SetSessionArchived(id, false); err != nil {
		app.StatusMessage = "恢复归档会话失败: " + err.Error()
		return
	}
	app.StatusMessage = "已恢复归档会话"
}

// restoreArchivedSessions 批量恢复归档会话，返回成功数量。
func (app *ChatApp) restoreArchivedSessions(ids []string) int {
	if app.SessionStore == nil || len(ids) == 0 {
		return 0
	}
	restored := 0
	for _, id := range ids {
		if err := app.SessionStore.SetSessionArchived(id, false); err == nil {
			restored++
		}
	}
	if restored > 0 {
		app.StatusMessage = fmt.Sprintf("已恢复 %d 个归档会话", restored)
	}
	return restored
}

// deleteArchivedSessions 永久删除归档会话，返回实际删除数量。
// 只删除当前仍处于归档状态的会话；若当前打开会话被删，优先切到未归档会话，否则回草稿态。
func (app *ChatApp) deleteArchivedSessions(ids []string) int {
	if app.SessionStore == nil || len(ids) == 0 {
		return 0
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			wanted[id] = true
		}
	}
	if len(wanted) == 0 {
		return 0
	}

	app.mu.Lock()
	defer app.mu.Unlock()

	list, _ := app.SessionStore.ListSessions()
	archived := make(map[string]bool, len(list))
	for _, m := range list {
		if m.Archived {
			archived[m.ID] = true
		}
	}

	deleted := 0
	deletedIDs := make(map[string]bool, len(wanted))
	for id := range wanted {
		if !archived[id] {
			continue
		}
		if err := app.SessionStore.DeleteSession(id); err != nil {
			continue
		}
		deleted++
		deletedIDs[id] = true
		delete(app.InputDrafts, id)
	}
	if deleted == 0 {
		return 0
	}

	if app.CurrentSession != nil && deletedIDs[app.CurrentSession.ID] {
		app.CurrentSession = nil
		app.Messages = nil
		app.ActiveTab = 0
		app.Input = ""
		next, _ := app.SessionStore.ListSessions()
		activated := false
		for _, m := range next {
			if m.Archived {
				continue
			}
			if sess, err := app.SessionStore.LoadSession(m.ID); err == nil {
				app.activateSessionLocked(sess, false)
				activated = true
				break
			}
		}
		if !activated {
			app.Draft = true
			app.DraftProjectID = ""
			app.DraftProjectName = ""
			app.DraftWorkspacePath = config.DefaultWorkspaceDir()
			app.ShowBackToBottom = false
			app.restoreInputLocked()
		}
	}

	app.saveSidebarState()
	app.StatusMessage = fmt.Sprintf("已删除 %d 个归档会话", deleted)
	return deleted
}
