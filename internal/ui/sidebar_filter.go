package ui

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/locales"
)

// 本文件是侧栏任务搜索与视图筛选的纯逻辑层（无 mygo 依赖，便于单测）：
//   - 任务搜索：标题 + 正文匹配，命中处截窗生成摘要片段；
//   - 视图筛选：按项目 / 按分组 / 最近更新 / 按未读的行集合与日期分段。
//
// 口径对齐原版：
//   - 搜索片段半径见 packages/services/src/session/taskIndexRepo.ts 的
//     TASK_SEARCH_SNIPPET_{PREFIX,SUFFIX}_RADIUS / MAX_CHARS / LIMIT；
//   - 日期分段见 packages/ui/src/project-sidebar/timelineDates.ts。
// 规范：docs/ui/sidebar-search-filter-spec.md。

const (
	searchSnippetPrefixRadius = 20
	searchSnippetSuffixRadius = 72
	searchSnippetMaxRunes     = 140
	searchSnippetLimit        = 4
	// sidebarSearchResultLimit 搜索结果最多展示的会话数（原版 TaskSearchDialog 是 9）。
	sidebarSearchResultLimit = 9
	// sidebarSearchRecentLimit 空查询时展示的近期任务数。
	sidebarSearchRecentLimit = 9
	// sidebarFlatPageSize 最近更新 / 按未读视图的分页大小（原版为 20）。
	sidebarFlatPageSize = 20
)

// SidebarView 侧栏任务区的视图模式，取值与原版 ProjectSidebarView 一致。
type SidebarView string

const (
	SidebarViewProjects SidebarView = "projects" // 按项目（默认，含未归类任务区）
	SidebarViewGrouped  SidebarView = "grouped"  // 按分组
	SidebarViewTimeline SidebarView = "timeline" // 最近更新（日期分段）
	SidebarViewUnread   SidebarView = "unread"   // 按未读
)

// NormalizeSidebarView 把落盘值收敛到合法视图；未知值回落到按项目。
func NormalizeSidebarView(raw string) SidebarView {
	switch SidebarView(raw) {
	case SidebarViewGrouped, SidebarViewTimeline, SidebarViewUnread:
		return SidebarView(raw)
	}
	return SidebarViewProjects
}

// persistedSidebarView 返回该写入 ui-state.json 的视图值。
// 默认视图存空串：老版本读到空值即「按项目」，也不会把默认值当成用户选择。
func persistedSidebarView(view SidebarView) string {
	if view == "" || view == SidebarViewProjects {
		return ""
	}
	return string(view)
}

// SidebarViewLabel 视图的中文名（与菜单文案同源）。
func SidebarViewLabel(v SidebarView) string {
	switch v {
	case SidebarViewGrouped:
		return locales.SidebarFilterByGroup()
	case SidebarViewTimeline:
		return locales.SidebarFilterRecent()
	case SidebarViewUnread:
		return locales.SidebarFilterUnread()
	default:
		return locales.SidebarFilterByProject()
	}
}

// TaskSearchHit 一条任务搜索结果。
// Snippet 是命中正文的摘要（标题命中但正文未命中时为空）；
// 同一会话最多产出一条结果——原版弹窗可以按片段展开多条，侧栏搜索不需要。
type TaskSearchHit struct {
	Meta    session.SessionMeta
	Snippet string
}

// SearchTasks 在给定会话元数据与正文索引上执行搜索。
//
// 语义（docs/ui/sidebar-search-filter-spec.md §3）：
//   - 空查询返回近期任务（置顶优先、更新时间倒序），Snippet 为空；
//   - 非空查询匹配标题或正文（大小写不敏感），归档会话始终排除；
//   - 标题命中但正文未命中时，Snippet 回退为正文开头，避免结果行只有标题。
func SearchTasks(metas []session.SessionMeta, bodies map[string]string, query string, limit int) []TaskSearchHit {
	if limit <= 0 {
		limit = sidebarSearchResultLimit
	}
	q := strings.ToLower(strings.TrimSpace(query))

	candidates := make([]session.SessionMeta, 0, len(metas))
	for _, meta := range metas {
		if meta.Archived {
			continue
		}
		candidates = append(candidates, meta)
	}
	sortSidebarSessions(candidates)

	if q == "" {
		if len(candidates) > limit {
			candidates = candidates[:limit]
		}
		hits := make([]TaskSearchHit, 0, len(candidates))
		for _, meta := range candidates {
			hits = append(hits, TaskSearchHit{Meta: meta})
		}
		return hits
	}

	hits := make([]TaskSearchHit, 0, limit)
	for _, meta := range candidates {
		title := strings.TrimSpace(meta.Title)
		body := bodies[meta.ID]
		titleMatch := strings.Contains(strings.ToLower(title), q)
		bodyMatch := strings.Contains(strings.ToLower(body), q)
		if !titleMatch && !bodyMatch {
			continue
		}
		snippet := ""
		if bodyMatch {
			if snippets := buildSearchSnippets(body, q); len(snippets) > 0 {
				snippet = snippets[0]
			}
		} else if body != "" {
			// 标题命中：给一段正文开头，让结果行不至于只剩标题。
			snippet = normalizeSearchSnippetText(body)
		}
		hits = append(hits, TaskSearchHit{Meta: meta, Snippet: snippet})
		if len(hits) >= limit {
			break
		}
	}
	return hits
}

// sortSidebarSessions 置顶优先 + 更新时间倒序（与 SessionStore.ListSessions 同序）。
func sortSidebarSessions(metas []session.SessionMeta) {
	sort.SliceStable(metas, func(i, j int) bool {
		if metas[i].Pinned != metas[j].Pinned {
			return metas[i].Pinned
		}
		return metas[i].UpdatedAt.After(metas[j].UpdatedAt)
	})
}

// sortSidebarSessionsWithRunning 是侧栏任务行的两层排序（对齐原版
// compareTaskListItemsWithRunningFirst）：
//
//  1. 置顶优先：CoFellow 的置顶是用户显式偏好，原版由更上层处理；
//  2. 运行中的会话整体置顶，运行层内按创建时间倒序，**禁止用 UpdatedAt 决胜**——
//     运行中的会话每步工具调用都会刷新 updated_at，按它排会让同一批运行中的
//     任务互相换位（用户看到的「每次调用工具就改顺序」）；
//  3. 非运行会话按 UpdatedAt 倒序：最近完成的在前，用户中途给较早的会话发消息
//     会先进入运行层拍到上面，完成后按新的完成时间回到非运行层。
//
// isRunning 为 nil 时退化为纯时间排序，方便测试与无运行态的调用方。
func sortSidebarSessionsWithRunning(metas []session.SessionMeta, isRunning func(string) bool) {
	sort.SliceStable(metas, func(i, j int) bool {
		a, b := metas[i], metas[j]
		if a.Pinned != b.Pinned {
			return a.Pinned
		}
		aRunning := isRunning != nil && isRunning(a.ID)
		bRunning := isRunning != nil && isRunning(b.ID)
		if aRunning != bRunning {
			return aRunning
		}
		if aRunning {
			if !a.CreatedAt.Equal(b.CreatedAt) {
				return a.CreatedAt.After(b.CreatedAt)
			}
			// 运行层禁止以 UpdatedAt 决胜；ID 是不会随事件变化的稳定 tie-break。
			return a.ID > b.ID
		}
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			return a.UpdatedAt.After(b.UpdatedAt)
		}
		return a.ID > b.ID
	})
}

// buildSearchSnippets 以匹配点为中心截窗，返回最多 searchSnippetLimit 条摘要。
// 与命中窗口重叠的后续命中被跳过，避免几条摘要几乎一样。
func buildSearchSnippets(text, query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || strings.TrimSpace(text) == "" {
		return nil
	}
	runes := []rune(text)
	lowerRunes := []rune(strings.ToLower(text))
	queryRunes := []rune(q)

	var snippets []string
	type window struct{ start, end int }
	var windows []window

	searchFrom := 0
	for len(snippets) < searchSnippetLimit {
		matchIndex := indexRunes(lowerRunes, queryRunes, searchFrom)
		if matchIndex < 0 {
			break
		}
		start := matchIndex - searchSnippetPrefixRadius
		if start < 0 {
			start = 0
		}
		end := matchIndex + len(queryRunes) + searchSnippetSuffixRadius
		if end > len(runes) {
			end = len(runes)
		}
		overlaps := false
		for _, w := range windows {
			if min(w.end, end)-max(w.start, start) > 0 {
				overlaps = true
				break
			}
		}
		if !overlaps {
			prefix, suffix := "", ""
			if start > 0 {
				prefix = "..."
			}
			if end < len(runes) {
				suffix = "..."
			}
			snippet := normalizeSearchSnippetText(prefix + string(runes[start:end]) + suffix)
			if snippet != "" {
				snippets = append(snippets, snippet)
				windows = append(windows, window{start, end})
			}
		}
		searchFrom = matchIndex + len(queryRunes)
		if searchFrom <= matchIndex {
			break
		}
	}
	return snippets
}

// indexRunes 在小写 rune 切片里查找模式，从 from 开始。
func indexRunes(haystack, needle []rune, from int) int {
	if len(needle) == 0 || from < 0 || from >= len(haystack) {
		return -1
	}
	for i := from; i+len(needle) <= len(haystack); i++ {
		matched := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

// normalizeSearchSnippetText 折叠连续空白并截断到单条上限（原版 normalizeSearchSnippetText）。
func normalizeSearchSnippetText(text string) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	runes := []rune(collapsed)
	if len(runes) > searchSnippetMaxRunes {
		runes = runes[:searchSnippetMaxRunes]
	}
	return string(runes)
}

// SidebarGroup 视图里的一个分组（或「未分组」这类伪分组）。
type SidebarGroup struct {
	Key      string
	Title    string
	Sessions []session.SessionMeta
}

// SidebarGroupOptions 返回任务右键「移动到分组」子菜单里可选的已有分组。
//
// 分组的唯一事实是 session.SessionMeta.GroupID，这里只做去重与排序，
// 不落盘、也不引入第二份分组清单（见 docs/ui/sidebar-task-groups-spec.md §2.2）。
// 归档会话上的组名同样保留：组里的任务可能暂时全部归档，但组名不该从菜单里消失。
func SidebarGroupOptions(metas []session.SessionMeta) []string {
	seen := make(map[string]bool, 4)
	groups := make([]string, 0, 4)
	for _, meta := range metas {
		group := strings.TrimSpace(meta.GroupID)
		if group == "" || seen[group] {
			continue
		}
		seen[group] = true
		groups = append(groups, group)
	}
	sort.Strings(groups)
	return groups
}

// PinnedSidebarSessions 返回已置顶且未归档的会话（按更新时间倒序）。
// 原版分组视图把置顶任务单独渲染在组列表上方，不混进分组。
func PinnedSidebarSessions(metas []session.SessionMeta) []session.SessionMeta {
	out := make([]session.SessionMeta, 0, len(metas))
	for _, meta := range metas {
		if meta.Archived || !meta.Pinned {
			continue
		}
		out = append(out, meta)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

// GroupSidebarSessions 按 GroupID 分组：有分组的按组名排序，未分组的排在最后。
// 组内走两层排序（运行中置顶 + 创建时间稳定 / 非运行按完成时间）；
// 归档与置顶会话都不进分组（置顶由 PinnedSidebarSessions 单独渲染）。
func GroupSidebarSessions(metas []session.SessionMeta, isRunning func(string) bool) []SidebarGroup {
	byKey := make(map[string][]session.SessionMeta)
	var order []string
	for _, meta := range metas {
		if meta.Archived || meta.Pinned {
			continue
		}
		key := strings.TrimSpace(meta.GroupID)
		if _, ok := byKey[key]; !ok {
			order = append(order, key)
		}
		byKey[key] = append(byKey[key], meta)
	}

	groups := make([]SidebarGroup, 0, len(order))
	for _, key := range order {
		list := byKey[key]
		sortSidebarSessionsWithRunning(list, isRunning)
		title := key
		if title == "" {
			title = locales.SidebarUngrouped()
		}
		groups = append(groups, SidebarGroup{Key: key, Title: title, Sessions: list})
	}
	// 未分组固定在末尾：它没有用户选择的组名，不参与组间排序。
	sort.SliceStable(groups, func(i, j int) bool {
		if (groups[i].Key == "") != (groups[j].Key == "") {
			return groups[j].Key == ""
		}
		return groups[i].Title < groups[j].Title
	})
	return groups
}

// UnreadSidebarSessions 返回未归档且标记未读的会话。
// 与时间线同口径：纯按更新时间倒序，置顶不改变未读视图的顺序。
func UnreadSidebarSessions(metas []session.SessionMeta) []session.SessionMeta {
	out := make([]session.SessionMeta, 0, len(metas))
	for _, meta := range metas {
		if meta.Archived || !meta.Unread {
			continue
		}
		out = append(out, meta)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

// TimelineSidebarSessions 返回全部未归档会话。
//
// 排序口径与原版时间线一致：纯按更新时间倒序，**不**把置顶项提前。
// 时间线是按日期看「最近做了什么」，置顶会让同一段里出现时间倒序被打断的行。
func TimelineSidebarSessions(metas []session.SessionMeta) []session.SessionMeta {
	out := make([]session.SessionMeta, 0, len(metas))
	for _, meta := range metas {
		if meta.Archived {
			continue
		}
		out = append(out, meta)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

// TimelineHeading 一个日期分段标题；Key 相同表示同一段（相邻比较用）。
type TimelineHeading struct {
	Key   string
	Title string
}

// TimelineHeadingAt 返回时间戳 now 对应会话时间的日期分段标题。
// 分段口径对齐原版 timelineDates.ts，周起点按中文习惯从周一开始。
func TimelineHeadingAt(timestamp, now time.Time) TimelineHeading {
	local := now.Local()
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	day := timestamp.Local()
	dayStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.Local)

	// 按日历日算差，不用小时差：夏令时切换日只有 23 小时，按小时取整会算少一天。
	daysAgo := calendarDaysBetween(dayStart, today)

	switch {
	case daysAgo <= 0:
		return TimelineHeading{Key: "today", Title: locales.SidebarToday()}
	case daysAgo == 1:
		return TimelineHeading{Key: "yesterday", Title: locales.SidebarYesterday()}
	case daysAgo <= 3:
		label := locales.SidebarDaysAgo(daysAgo)
		// key 带上天数：相邻比较时「2 天前」和「3 天前」必须是两个分段。
		return TimelineHeading{Key: "daysAgo:" + strconv.Itoa(daysAgo), Title: label}
	}

	// 周一为一周起点：time.Weekday 里周日是 0，需要换算。
	weekStart := today.AddDate(0, 0, -weekdayIndexFromMonday(today))
	lastWeekStart := weekStart.AddDate(0, 0, -7)
	monthStart := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.Local)
	lastMonthStart := monthStart.AddDate(0, -1, 0)

	switch {
	case !dayStart.Before(weekStart):
		return TimelineHeading{Key: "thisWeek", Title: locales.SidebarThisWeek()}
	case !dayStart.Before(lastWeekStart):
		return TimelineHeading{Key: "lastWeek", Title: locales.SidebarLastWeek()}
	case !dayStart.Before(monthStart):
		return TimelineHeading{Key: "thisMonth", Title: locales.SidebarThisMonth()}
	case !dayStart.Before(lastMonthStart):
		return TimelineHeading{Key: "lastMonth", Title: locales.SidebarLastMonth()}
	}
	return TimelineHeading{Key: "older", Title: locales.SidebarOlder()}
}

// weekdayIndexFromMonday 返回 date 距本周周一的天数：周一 0 … 周日 6。
func weekdayIndexFromMonday(date time.Time) int {
	return (int(date.Weekday()) + 6) % 7
}

// calendarDaysBetween 返回两个「当天零点」之间的日历天数差。
// 用 UTC 重建同一天再相减，绕开夏令时当天 23/25 小时的偏差。
func calendarDaysBetween(from, to time.Time) int {
	utcFrom := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	utcTo := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC)
	return int(utcTo.Sub(utcFrom).Hours() / 24)
}
