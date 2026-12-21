package ui

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件实现侧栏「任务列表」标题行的两个入口（对齐原版
// packages/ui/src/project-sidebar/ProjectSidebarListHeader.tsx）：
//
//	🔍 Search      → 任务搜索弹窗（原版打开命令中心；这里只做其中的任务分区）
//	☰ ListFilter  → 视图筛选菜单（按项目 / 按分组 / 最近更新 / 按未读）
//
// 规范：docs/ui/sidebar-search-filter-spec.md。
// 纯逻辑（匹配、片段截窗、日期分段）在 sidebar_filter.go，正文索引在
// internal/session/search_index.go。

// SidebarSearchState 任务搜索弹窗的瞬时状态（不落盘）。
type SidebarSearchState struct {
	Open  bool
	Query string
	Index int // 当前高亮的结果行
	// hits 与 signature 是上一次查询的结果缓存：查询词、会话元数据都不变时复用，
	// 避免每帧重算搜索结果。它们是派生缓存，不是事实。
	hits      []TaskSearchHit
	signature string
}

// SidebarFilterState 侧栏视图筛选状态。View 是唯一事实并落盘 ui-state.json；
// 其余是瞬时 UI 状态。
type SidebarFilterState struct {
	View     SidebarView
	MenuOpen bool
	ShowAll  bool // 最近更新 / 按未读视图是否已展开全部（每页 sidebarFlatPageSize 条）
	// GroupCollapsed 记录「按分组」视图里被用户折叠的组；缺省即展开。
	GroupCollapsed map[string]bool
}

// renderSidebarSearch 在 View 根部挂载搜索弹窗与全局快捷键。
// 弹窗未打开时只注册 Ctrl/Cmd+K；mygo 的 Context.Shortcut 在模态弹窗打开时
// 返回 false，因此其它弹窗（设置、确认框）显示期间不会误开搜索。
func (app *ChatApp) renderSidebarSearch(c *ui.Context, metas []session.SessionMeta) {
	// 有更高优先级的模态在显示时，搜索既不该被快捷键打开，也不该叠在上面。
	if app.hasBlockingModal() {
		return
	}
	if c.Shortcut(ui.Cmd, ui.KeyK) || c.Shortcut(ui.Ctrl, ui.KeyK) {
		app.sidebarSearch()
	}
	app.renderSidebarSearchModal(c, metas)
}

// hasBlockingModal 报告当前是否有需要独占键盘的模态弹窗。
// 只列真正会截获输入的那些；侧栏搜索本身不算。
//
// 注：mygo 的 Context.Shortcut 已经会在 modal 内返回 false，这里额外挡一层，
// 是因为设置弹窗、权限审批等属于「用户正在进行的一次决策」，快捷键不应插队。
func (app *ChatApp) hasBlockingModal() bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.SettingsOpen || app.YoloConfirmOpen ||
		app.CreateProjectModalOpen || app.EditProjectModalOpen || app.TrustFolderModalOpen ||
		app.RenameModalOpen || app.CreateGroupModalOpen || app.ArchiveConfirmID != "" || app.DeleteConfirmID != "" || app.PendingPermission != nil ||
		app.PreviewImage != nil
}

// sidebarSearch 打开任务搜索弹窗。
func (app *ChatApp) sidebarSearch() {
	app.mu.Lock()
	app.SidebarSearchState.Open = true
	app.SidebarSearchState.Query = ""
	app.SidebarSearchState.Index = 0
	app.mu.Unlock()
}

// CloseSidebarSearch 关闭弹窗并清空查询（下一次打开是干净状态）。
func (app *ChatApp) CloseSidebarSearch() {
	app.mu.Lock()
	app.SidebarSearchState.Open = false
	app.SidebarSearchState.Query = ""
	app.SidebarSearchState.Index = 0
	app.SidebarSearchState.hits = nil
	app.mu.Unlock()
}

// SetSidebarView 切换视图并持久化（唯一写入口）。
func (app *ChatApp) SetSidebarView(view SidebarView) {
	app.mu.Lock()
	app.SidebarFilter.View = view
	app.SidebarFilter.MenuOpen = false
	// 切视图回到第一页：用户换视图就是想重新看，不该继承上一个视图的展开态。
	app.SidebarFilter.ShowAll = false
	app.mu.Unlock()
	app.saveSidebarState()
}

// searchResults 返回当前查询的结果；查询与会话元数据都不变时复用上一次结果。
// 只在 UI 线程（渲染期）调用：弹窗状态本身也只由 UI 线程写入。
func (app *ChatApp) searchResults(metas []session.SessionMeta) []TaskSearchHit {
	signature := strings.TrimSpace(app.SidebarSearchState.Query) + "\x00" + sidebarMetaSignature(metas)
	if app.SidebarSearchState.hits != nil && app.SidebarSearchState.signature == signature {
		return app.SidebarSearchState.hits
	}

	bodies := map[string]string(nil)
	if app.SessionStore != nil {
		bodies = app.SessionStore.SearchBodies()
	}
	hits := SearchTasks(metas, bodies, app.SidebarSearchState.Query, sidebarSearchResultLimit)
	app.SidebarSearchState.hits = hits
	app.SidebarSearchState.signature = signature
	return hits
}

// sidebarMetaSignature 生成会话元数据的轻量签名，用来判断搜索结果缓存是否失效。
func sidebarMetaSignature(metas []session.SessionMeta) string {
	var b strings.Builder
	for _, meta := range metas {
		b.WriteString(meta.ID)
		b.WriteByte('|')
		b.WriteString(meta.Title)
		b.WriteByte('|')
		if meta.Archived {
			b.WriteByte('a')
		}
		if meta.Pinned {
			b.WriteByte('p')
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// sidebarSearchToggle 渲染标题行的 🔍 按钮。
func (app *ChatApp) sidebarSearchToggle(c *ui.Context) {
	btn, fg := iconButtonLook(c, iconButtonProps{
		Label: locales.SidebarSearchTasks(), Tip: locales.SidebarSearchTasks(), Size: iconBtnMiddle,
		Active: app.SidebarSearchState.Open,
	})
	iconButtonWithIcon(c, btn, lucide.Search(), iconBtnMiddle, fg)
	if btn.Clicked() {
		app.sidebarSearch()
	}
}

// sidebarFilterToggle 渲染标题行的 ☰ 按钮与视图菜单。
func (app *ChatApp) sidebarFilterToggle(c *ui.Context) {
	tk := themeutil.Of(c)

	btn, fg := iconButtonLook(c, iconButtonProps{
		Label: locales.SidebarFilterTasks(), Tip: locales.SidebarFilterView(), Size: iconBtnMiddle,
		Active: app.SidebarFilter.View != SidebarViewProjects,
	})
	iconButtonWithIcon(c, btn, lucide.ListFilter(), iconBtnMiddle, fg)
	if btn.Clicked() {
		app.SidebarFilter.MenuOpen = !app.SidebarFilter.MenuOpen
	}

	if !app.SidebarFilter.MenuOpen {
		return
	}
	ui.PopoverBase(c, btn, &app.SidebarFilter.MenuOpen, func(panel ui.Element) {
		panel.AttachTo(btn, ui.AnchorBottomEnd, ui.AnchorTopEnd).
			Margin(6, 0, 0, 0).AttachedOrigin().
			Width(190).Padding(4).Gap(2).Radius(tk.BorderRadius).
			Background(tk.BgElevated).Border(1, tk.BorderSecondary)
		tk.Elevate(panel, theme.BoxShadowSecondary)

		panel.Children(func() {
			views := []struct {
				view SidebarView
				icon *ui.SVG
			}{
				{SidebarViewProjects, lucide.Folder()},
				{SidebarViewGrouped, lucide.Hash()},
				{SidebarViewTimeline, lucide.Clock()},
				{SidebarViewUnread, lucide.Bell()},
			}
			for _, item := range views {
				view := item.view
				active := app.SidebarFilter.View == view
				row := ui.ButtonBase(c).FillWidth().Height(30).Padding(0, 8).Radius(tk.BorderRadiusSM).
					AlignItems(ui.Center).Gap(8).Cursor(ui.CursorPointer).
					Label(locales.SidebarViewLabel(SidebarViewLabel(view)))
				if row.Hovered() {
					row.Background(tk.FillTertiary)
				}
				row.Children(func() {
					display.Icon(c, item.icon, display.IconProps{Size: display.IconSmall}).
						TextColor(tk.TextSecondary)
					display.Text(c, SidebarViewLabel(view), display.TextProps{FontSize: FontBody})
					ui.Spacer(c)
					if active {
						display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall}).
							TextColor(tk.Primary)
					}
				})
				if row.Clicked() {
					app.SetSidebarView(view)
				}
			}
		})
	})
}

// renderSidebarSearchModal 渲染任务搜索弹窗。
// 每帧在 View 根部调用一次：弹窗未打开时立即返回，不产生元素。
func (app *ChatApp) renderSidebarSearchModal(c *ui.Context, metas []session.SessionMeta) {
	if !app.SidebarSearchState.Open {
		return
	}
	tk := themeutil.Of(c)

	open := true
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.5))

		// 宽度收敛到窗口：窄窗口下保留 48px 边距（与原版命令中心一致）。
		width := float32(560)
		if w, _ := c.Size(); w-48 < width {
			width = w - 48
		}
		panel.Width(width).Padding(0).Radius(12).AlignItems(ui.Stretch).
			Background(tk.BgElevated).Border(1, tk.Border).Gap(0).
			Shadow(0, 24, 64, 0, ui.RGBA(0, 0, 0, 0.45))

		panel.Children(func() {
			ui.Column(c).FillWidth().Gap(0).Children(func() {
				app.sidebarSearchField(c, tk, metas)
				app.sidebarSearchResults(c, tk, metas)
			})
		})
	})

	if !open {
		app.CloseSidebarSearch()
	}
}

// sidebarSearchField 渲染搜索输入区（🔍 图标 + 输入框）。
func (app *ChatApp) sidebarSearchField(c *ui.Context, tk *theme.Tokens, metas []session.SessionMeta) {
	ui.Row(c).FillWidth().Padding(10, 12).AlignItems(ui.Center).Gap(8).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		display.Icon(c, lucide.Search(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)

		in := ui.TextInputBase(c, &app.SidebarSearchState.Query).Grow(1).Height(24).AutoFocus().
			Placeholder(locales.SidebarSearchPlaceholder()).PlaceholderColor(tk.TextPlaceholder)
		in.Label(locales.SidebarSearchPlaceholder())

		hits := app.searchResults(metas)
		in.OnTextKey(func(k ui.TextKey) bool {
			switch k.Key {
			case ui.KeyDown:
				if len(hits) > 0 {
					app.SidebarSearchState.Index = (app.SidebarSearchState.Index + 1) % len(hits)
				}
				return true
			case ui.KeyUp:
				if len(hits) > 0 {
					n := len(hits)
					app.SidebarSearchState.Index = (app.SidebarSearchState.Index - 1 + n) % n
				}
				return true
			case ui.KeyEnter:
				if index := app.SidebarSearchState.Index; index >= 0 && index < len(hits) {
					id := hits[index].Meta.ID
					app.CloseSidebarSearch()
					app.SelectSession(id)
				}
				return true
			}
			return false
		})

		if strings.TrimSpace(app.SidebarSearchState.Query) != "" {
			if action := iconButton(c, lucide.X(), iconButtonProps{
				Label: locales.SidebarClearSearch(), Tip: locales.SidebarClear(), Size: iconBtnSmall,
			}); action.Clicked() {
				app.SidebarSearchState.Query = ""
				app.SidebarSearchState.Index = 0
			}
		}
	})
}

// sidebarSearchResults 渲染结果列表（最多 sidebarSearchResultLimit 条）。
func (app *ChatApp) sidebarSearchResults(c *ui.Context, tk *theme.Tokens, metas []session.SessionMeta) {
	hits := app.searchResults(metas)
	emptyQuery := strings.TrimSpace(app.SidebarSearchState.Query) == ""

	ui.Column(c).FillWidth().MaxHeight(420).Children(func() {
		ui.Scroll(c).Vertical().Fill().Padding(6).Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				// 分区标题：空查询是「近期任务」，否则是结果计数。
				header := locales.SidebarRecentTasks()
				if !emptyQuery {
					header = locales.SidebarSearchResults(len(hits))
				}
				ui.Row(c).FillWidth().Padding(2, 8).Children(func() {
					display.Text(c, header, display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption, Strong: true,
					})
				})

				if len(hits) == 0 {
					ui.Row(c).FillWidth().Padding(16, 8).Children(func() {
						message := locales.SidebarNoRecentTasks()
						if !emptyQuery {
							message = locales.SidebarNoSearchResults()
						}
						display.Text(c, message, display.TextProps{
							Type: display.TextSecondary, FontSize: FontBody,
						})
					})
					return
				}

				if app.SidebarSearchState.Index >= len(hits) {
					app.SidebarSearchState.Index = len(hits) - 1
				}
				for i, hit := range hits {
					app.sidebarSearchResultRow(c, tk, hit, i == app.SidebarSearchState.Index)
				}
			})
		})
	})
}

// sidebarSearchResultRow 渲染一行结果：标题 + 命中片段 + 右侧相对时间。
func (app *ChatApp) sidebarSearchResultRow(c *ui.Context, tk *theme.Tokens, hit TaskSearchHit, selected bool) {
	// 与侧栏任务行同一口径：搜索命中也要剥掉「<项目名> · 」前缀，
	// 否则同一个会话在列表和搜索结果里显示成两个名字。
	title := app.displaySessionTitle(hit.Meta)

	// 行高随片段自适应：有片段时是两行（标题 + 摘要），否则是单行。
	row := ui.ButtonBase(c).FillWidth().Padding(6, 8).Radius(tk.BorderRadiusSM).
		Cursor(ui.CursorPointer).Label(locales.SidebarTaskLabel(title))
	if selected {
		row.Background(tk.FillSecondary)
	} else if row.Hovered() {
		row.Background(tk.FillTertiary)
	}

	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
				if hit.Meta.Pinned {
					display.Icon(c, lucide.Pin(), display.IconProps{Size: display.IconSmall}).
						TextColor(tk.TextTertiary)
				}
				display.Text(c, title, display.TextProps{
					FontSize: FontBody, Strong: selected, Rows: 1,
				})
			})
			if hit.Snippet != "" {
				display.Text(c, hit.Snippet, display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall, Rows: 1,
				})
			}
		})
		if ts := formatRelativeTime(hit.Meta.UpdatedAt); ts != "" {
			display.Text(c, ts, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		}
	})

	if row.Clicked() {
		id := hit.Meta.ID
		app.CloseSidebarSearch()
		app.SelectSession(id)
	}
}

// sidebarRenderImprovedSections 按当前视图渲染任务区。
// 「按项目」走原有 项目树 + 未归类任务；其余三视图共用一套平铺/分组渲染。
func (app *ChatApp) sidebarRenderTaskViews(c *ui.Context, sessions []session.SessionMeta, currentID string) {
	// 「移动到分组」子菜单的可选分组是渲染投影，但不必每帧重算：它与项目聚类
	// 共用侧栏派生模型的缓存键（同一份会话切片 + 同一伙伴/运行态窗口），
	// 菜单打开期间最多陈旧一个 sidebarRunningWindow，用户看不出来。
	view := NormalizeSidebarView(string(app.SidebarFilter.View))
	app.sidebarGroupNames = app.sidebarModelFor(sessions, view).groupNames

	activeSessionID := currentID
	// 当处于非会话相关主页面（如自动化 ActiveTab==1、插件市场 ActiveTab==2）或草稿态时，
	// 会话列表不再显示选中高亮，避免同时存在多个选中态造成视觉混乱。
	if app.ActiveTab >= 1 || app.Draft {
		activeSessionID = ""
	}

	switch app.SidebarFilter.View {
	case SidebarViewGrouped:
		app.renderGroupedSection(c, sessions, activeSessionID)
	case SidebarViewTimeline:
		app.renderTimelineSection(c, sessions, activeSessionID)
	case SidebarViewUnread:
		app.renderUnreadSection(c, sessions, activeSessionID)
	default:
		app.renderProjectsSection(c, sessions, activeSessionID)
		app.renderTasksSection(c, sessions, activeSessionID)
	}
}

// renderGroupedSection 「按分组」视图：置顶区 + 组头（含条数）+ 组内任务行。
// 置顶任务单独渲染在分组上方，不混进任何组——原版 grouped 视图同样是
// ProjectTaskRows kind="pinned" 与 TaskGroupedView 两块。
func (app *ChatApp) renderGroupedSection(c *ui.Context, sessions []session.SessionMeta, currentID string) {
	tk := themeutil.Of(c)
	// 置顶/分组来自侧栏派生模型（见 sidebar_model.go）：组内两层排序与
	// 「未分组固定末尾」的组间排序都在构建期完成，这里只遍历。
	// model 里的切片共享只读，不得原地排序或追加。
	model := app.sidebarModelFor(sessions, SidebarViewGrouped)
	pinned := model.pinned
	groups := model.groups

	if len(pinned) == 0 && len(groups) == 0 {
		app.renderSidebarEmptyHint(c, locales.SidebarNoTasks())
		return
	}

	if len(pinned) > 0 {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			ui.Row(c).FillWidth().Padding(8, 6, 2, 6).Children(func() {
				display.Text(c, locales.SidebarPinned(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontBody, Strong: true,
				})
			})
			ui.Column(c).FillWidth().Padding(0, 0, 2, 12).Gap(2).Children(func() {
				for _, meta := range pinned {
					app.renderTaskItemRow(c, meta, currentID == meta.ID, tk)
				}
			})
		})
	}

	for _, group := range groups {
		g := group
		// GroupCollapsed 里没有记录 = 展开，这是默认态。
		collapsed := app.SidebarFilter.GroupCollapsed[g.Key]
		head := ui.Row(c).FillWidth().Height(28).Padding(0, 6).Radius(4).
			AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer)
		if head.Hovered() {
			head.Background(tk.FillTertiary)
		}
		head.Children(func() {
			icon := lucide.ChevronDown()
			if collapsed {
				icon = lucide.ChevronRight()
			}
			display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
			display.Text(c, g.Title, display.TextProps{
				Type: display.TextSecondary, FontSize: FontBody, Strong: true,
			})
			ui.Spacer(c)
			display.Text(c, strconv.Itoa(len(g.Sessions)), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})
		if head.Clicked() {
			if app.SidebarFilter.GroupCollapsed == nil {
				app.SidebarFilter.GroupCollapsed = make(map[string]bool)
			}
			app.SidebarFilter.GroupCollapsed[g.Key] = !collapsed
		}
		if collapsed {
			continue
		}

		ui.Column(c).FillWidth().Padding(0, 0, 2, 12).Gap(2).Children(func() {
			for _, meta := range g.Sessions {
				app.renderTaskItemRow(c, meta, currentID == meta.ID, tk)
			}
		})
	}
}

// renderTimelineSection 「最近更新」视图：日期分段 + 平铺任务行。
func (app *ChatApp) renderTimelineSection(c *ui.Context, sessions []session.SessionMeta, currentID string) {
	tk := themeutil.Of(c)
	// 时间线的过滤 + 按更新时间倒序来自侧栏派生模型（见 sidebar_model.go）。
	// 返回切片共享只读，renderFlatTaskList 只用 [:limit] 切片，不修改内容。
	list := app.sidebarModelFor(sessions, SidebarViewTimeline).timeline
	if len(list) == 0 {
		app.renderSidebarEmptyHint(c, locales.SidebarNoTasks())
		return
	}
	app.renderFlatTaskList(c, tk, list, currentID, true)
}

// renderUnreadSection 「按未读」视图：只显示未读会话。
func (app *ChatApp) renderUnreadSection(c *ui.Context, sessions []session.SessionMeta, currentID string) {
	tk := themeutil.Of(c)
	// 未读列表同样来自侧栏派生模型；共享只读，调用方不得原地改。
	list := app.sidebarModelFor(sessions, SidebarViewUnread).unread
	if len(list) == 0 {
		app.renderSidebarEmptyHint(c, locales.SidebarNoUnreadTasks())
		return
	}
	app.renderFlatTaskList(c, tk, list, currentID, false)
}

// renderFlatTaskList 渲染平铺任务列表（最近更新 / 按未读共用），
// 带日期分段与「显示更多」分页。
func (app *ChatApp) renderFlatTaskList(c *ui.Context, tk *theme.Tokens, list []session.SessionMeta, currentID string, withHeadings bool) {
	limit := sidebarFlatPageSize
	total := len(list)
	visible := list
	if !app.SidebarFilter.ShowAll && total > limit {
		visible = list[:limit]
	}

	now := time.Now()
	previousHeading := ""
	// 缩进与项目/分组/任务区一致（12px）：任务行的运行中/未读指示器画在
	// 这条槽里（见 renderTaskItemRow 的 Absolute 前置槽），缩进不统一会让
	// 平铺视图里的指示器被窗口左缘裁掉。
	ui.Column(c).FillWidth().Padding(0, 0, 0, 12).Gap(2).Children(func() {
		for _, meta := range visible {
			if withHeadings {
				heading := TimelineHeadingAt(meta.UpdatedAt, now)
				if heading.Key != previousHeading {
					previousHeading = heading.Key
					ui.Row(c).FillWidth().Padding(8, 6, 2, 6).Children(func() {
						display.Text(c, heading.Title, display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
						})
					})
				}
			}
			app.renderTaskItemRow(c, meta, currentID == meta.ID, tk)
		}

		if !app.SidebarFilter.ShowAll && total > limit {
			more := ui.ButtonBase(c).FillWidth().Height(26).Padding(0, 8).Radius(tk.BorderRadiusSM).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(locales.ShellShowMore())
			if more.Hovered() {
				more.Background(tk.FillTertiary)
			}
			more.Children(func() {
				display.Text(c, locales.ShellShowMore(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
			if more.Clicked() {
				app.SidebarFilter.ShowAll = true
			}
		}
	})
}

// renderSidebarEmptyHint 侧栏空态提示（不同视图各一句）。
func (app *ChatApp) renderSidebarEmptyHint(c *ui.Context, message string) {
	ui.Row(c).FillWidth().Padding(4, 8).Children(func() {
		display.Text(c, message, display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption,
		})
	})
}
