package ui

import (
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/session"
)

func searchMeta(id, title string, updated time.Time, mutate func(*session.SessionMeta)) session.SessionMeta {
	meta := session.SessionMeta{ID: id, Title: title, UpdatedAt: updated}
	if mutate != nil {
		mutate(&meta)
	}
	return meta
}

// 搜索必须同时命中标题与正文，并把归档会话排除在外
// （docs/ui/sidebar-search-filter-spec.md §3）。
func TestSearchTasksMatchesTitleAndBody(t *testing.T) {
	now := time.Now()
	metas := []session.SessionMeta{
		searchMeta("a", "重构 composer 布局", now.Add(-time.Minute), nil),
		searchMeta("b", "排查构建失败", now.Add(-2*time.Minute), nil),
		searchMeta("c", "已归档的 composer 记录", now.Add(-3*time.Minute), func(m *session.SessionMeta) {
			m.Archived = true
		}),
	}
	bodies := map[string]string{
		"a": "这次只改了侧栏宽度。",
		"b": "composer 的输入框在窄窗口下被裁切。",
		"c": "composer",
	}

	byTitle := SearchTasks(metas, bodies, "重构", sidebarSearchResultLimit)
	if len(byTitle) != 1 || byTitle[0].Meta.ID != "a" {
		t.Fatalf("title match should return session a, got %+v", byTitle)
	}

	byBody := SearchTasks(metas, bodies, "composer", sidebarSearchResultLimit)
	if len(byBody) != 2 {
		t.Fatalf("body match should return two active sessions, got %d", len(byBody))
	}
	for _, hit := range byBody {
		if hit.Meta.ID == "c" {
			t.Error("archived session must not appear in search results")
		}
		if hit.Snippet == "" {
			t.Errorf("session %s matched the body and must carry a snippet", hit.Meta.ID)
		}
	}

	// 大小写不敏感。
	if got := SearchTasks(metas, bodies, "COMPOSER", sidebarSearchResultLimit); len(got) != 2 {
		t.Errorf("search must be case insensitive, got %d", len(got))
	}

	// 空查询返回近期任务（置顶优先），不带片段。
	metas[1].Pinned = true
	recent := SearchTasks(metas, bodies, "  ", sidebarSearchResultLimit)
	if len(recent) == 0 || recent[0].Meta.ID != "b" {
		t.Errorf("empty query should list pinned recent tasks first, got %+v", recent)
	}
	for _, hit := range recent {
		if hit.Snippet != "" {
			t.Errorf("recent list must not carry snippets, got %q", hit.Snippet)
		}
	}
}

// 标题命中但正文未命中时，片段回退为正文开头，避免结果行只有标题。
func TestSearchTasksFallsBackToBodyPreview(t *testing.T) {
	now := time.Now()
	metas := []session.SessionMeta{searchMeta("a", "标题里有关键词", now, nil)}
	bodies := map[string]string{"a": strings.Repeat("无关正文 ", 30) + "尾巴"}

	hits := SearchTasks(metas, bodies, "关键词", sidebarSearchResultLimit)
	if len(hits) != 1 {
		t.Fatalf("expected one hit, got %d", len(hits))
	}
	if hits[0].Snippet == "" {
		t.Fatal("title-only match must still show a body preview")
	}
	if runes := []rune(hits[0].Snippet); len(runes) > searchSnippetMaxRunes {
		t.Errorf("snippet must be capped at %d runes, got %d", searchSnippetMaxRunes, len(runes))
	}
}

// 片段以命中点为中心截窗，前后被截断时补省略号。
func TestBuildSearchSnippetsCentersOnMatch(t *testing.T) {
	prefix := strings.Repeat("前", 40)
	suffix := strings.Repeat("后", 200)
	text := prefix + "命中关键词" + suffix

	snippets := buildSearchSnippets(text, "关键词")
	if len(snippets) == 0 {
		t.Fatal("expected at least one snippet")
	}
	if !strings.HasPrefix(snippets[0], "...") {
		t.Errorf("snippet with truncated prefix should start with ..., got %q", snippets[0])
	}
	if !strings.HasSuffix(snippets[0], "...") {
		t.Errorf("snippet with truncated suffix should end with ..., got %q", snippets[0])
	}
	if !strings.Contains(snippets[0], "关键词") {
		t.Errorf("snippet must contain the match, got %q", snippets[0])
	}

	// 相邻命中窗口重叠时只保留一条，避免几条摘要几乎一样。
	repeat := strings.Repeat("关键词", 8)
	if got := buildSearchSnippets(repeat, "关键词"); len(got) != 1 {
		t.Errorf("overlapping matches should merge into one snippet, got %d: %v", len(got), got)
	}
}

// 日期分段对齐原版 timelineDates：今天/昨天/N 天前/本周/上周/本月/上月/更早。
func TestTimelineHeadingAt(t *testing.T) {
	// 2026-11-19 是周四，本周从 11-16（周一）开始。
	now := time.Date(2026, 11, 19, 15, 0, 0, 0, time.Local)
	cases := []struct {
		name string
		when time.Time
		key  string
	}{
		{"今天", time.Date(2026, 11, 19, 9, 0, 0, 0, time.Local), "today"},
		{"昨天", time.Date(2026, 11, 18, 9, 0, 0, 0, time.Local), "yesterday"},
		{"两天前", time.Date(2026, 11, 17, 9, 0, 0, 0, time.Local), "daysAgo:2"},
		{"三天前", time.Date(2026, 11, 16, 9, 0, 0, 0, time.Local), "daysAgo:3"},
		{"上周", time.Date(2026, 11, 11, 9, 0, 0, 0, time.Local), "lastWeek"},
		{"本月", time.Date(2026, 11, 3, 9, 0, 0, 0, time.Local), "thisMonth"},
		{"上月", time.Date(2026, 10, 20, 9, 0, 0, 0, time.Local), "lastMonth"},
		{"更早", time.Date(2026, 8, 20, 9, 0, 0, 0, time.Local), "older"},
	}
	for _, tc := range cases {
		if got := TimelineHeadingAt(tc.when, now); got.Key != tc.key {
			t.Errorf("%s: expected key %q, got %q (%s)", tc.name, tc.key, got.Key, got.Title)
		}
	}
}

// 分组视图：按 GroupID 分组，未分组固定排在最后，组内按更新时间倒序；
// 置顶任务不进任何分组（单独渲染）。
func TestGroupSidebarSessions(t *testing.T) {
	now := time.Now()
	metas := []session.SessionMeta{
		searchMeta("a", "对话里的旧任务", now.Add(-3*time.Hour), func(m *session.SessionMeta) { m.GroupID = "对话" }),
		searchMeta("b", "对话里的新任务", now.Add(-time.Hour), func(m *session.SessionMeta) { m.GroupID = "对话" }),
		searchMeta("c", "独立任务", now, nil),
		searchMeta("d", "已归档", now, func(m *session.SessionMeta) { m.Archived = true }),
		searchMeta("e", "置顶任务", now, func(m *session.SessionMeta) { m.Pinned = true }),
	}

	groups := GroupSidebarSessions(metas, nil)
	if len(groups) != 2 {
		t.Fatalf("expected two groups (归档/置顶 excluded), got %d", len(groups))
	}
	if groups[0].Title != "对话" {
		t.Errorf("named group should come first, got %q", groups[0].Title)
	}
	if groups[1].Title != "未分组" {
		t.Errorf("ungrouped must be last, got %q", groups[1].Title)
	}
	if len(groups[0].Sessions) != 2 || groups[0].Sessions[0].ID != "b" {
		t.Errorf("group rows must be sorted by update time desc, got %+v", groups[0].Sessions)
	}
	for _, group := range groups {
		for _, meta := range group.Sessions {
			if meta.ID == "e" {
				t.Error("pinned tasks must not appear inside a group")
			}
		}
	}

	pinned := PinnedSidebarSessions(metas)
	if len(pinned) != 1 || pinned[0].ID != "e" {
		t.Errorf("expected only the active pinned task, got %+v", pinned)
	}
}

// 时间线是纯时间序：置顶任务不会被打到最前面（原版 timeline 同口径）。
func TestTimelineIgnoresPinned(t *testing.T) {
	now := time.Now()
	metas := []session.SessionMeta{
		searchMeta("new", "最新但没置顶", now, nil),
		searchMeta("old-pinned", "旧的置顶任务", now.Add(-48*time.Hour), func(m *session.SessionMeta) {
			m.Pinned = true
		}),
	}
	list := TimelineSidebarSessions(metas)
	if len(list) != 2 || list[0].ID != "new" {
		t.Errorf("timeline must be ordered by time alone, got %+v", list)
	}
}

// 未读视图只包含未归档且标记未读的会话。
func TestUnreadSidebarSessions(t *testing.T) {
	now := time.Now()
	metas := []session.SessionMeta{
		searchMeta("a", "未读", now.Add(-time.Minute), func(m *session.SessionMeta) { m.Unread = true }),
		searchMeta("b", "已读", now, nil),
		searchMeta("c", "未读但归档", now, func(m *session.SessionMeta) {
			m.Unread = true
			m.Archived = true
		}),
	}
	unread := UnreadSidebarSessions(metas)
	if len(unread) != 1 || unread[0].ID != "a" {
		t.Fatalf("expected only the active unread session, got %+v", unread)
	}
}

// 落盘视图值的归一化：未知值与空值回落「按项目」。
func TestNormalizeSidebarView(t *testing.T) {
	cases := map[string]SidebarView{
		"":         SidebarViewProjects,
		"projects": SidebarViewProjects,
		"grouped":  SidebarViewGrouped,
		"timeline": SidebarViewTimeline,
		"unread":   SidebarViewUnread,
		"garbage":  SidebarViewProjects,
	}
	for raw, want := range cases {
		if got := NormalizeSidebarView(raw); got != want {
			t.Errorf("NormalizeSidebarView(%q) = %q, want %q", raw, got, want)
		}
	}
}

// 两层排序：运行中整体置顶，运行层按创建时间稳定（不看 UpdatedAt），
// 非运行层按完成时间倒序。对齐原版 compareTaskListItemsWithRunningFirst。
func TestSortSidebarSessionsWithRunning(t *testing.T) {
	now := time.Now()
	metas := []session.SessionMeta{
		searchMeta("done-old", "已完成旧任务", now.Add(-4*time.Hour), nil),
		searchMeta("done-new", "已完成新任务", now.Add(-time.Hour), nil),
		// 运行中的旧任务：UpdatedAt 比 done-new 还新（工具调用刚刷新过），
		// 但它必须留在运行层，而不是按 UpdatedAt 混进非运行层。
		searchMeta("run-old", "运行中旧任务", now.Add(-30*time.Minute), func(m *session.SessionMeta) {
			m.CreatedAt = now.Add(-3 * time.Hour)
		}),
		searchMeta("run-new", "运行中新任务", now.Add(-10*time.Minute), func(m *session.SessionMeta) {
			m.CreatedAt = now.Add(-2 * time.Hour)
		}),
	}
	running := map[string]bool{"run-old": true, "run-new": true}
	sortSidebarSessionsWithRunning(metas, func(id string) bool { return running[id] })

	got := make([]string, len(metas))
	for i, m := range metas {
		got[i] = m.ID
	}
	want := []string{"run-new", "run-old", "done-new", "done-old"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("two-layer order mismatch: got %v, want %v", got, want)
	}
}

// 运行层内 UpdatedAt 变化不能改变顺序：模拟工具调用刷新 updated_at。
func TestSortSidebarSessionsWithRunning_StableAcrossToolCalls(t *testing.T) {
	now := time.Now()
	metas := []session.SessionMeta{
		searchMeta("a", "任务 A", now.Add(-time.Minute), func(m *session.SessionMeta) {
			m.CreatedAt = now.Add(-2 * time.Hour)
		}),
		searchMeta("b", "任务 B", now.Add(-2*time.Minute), func(m *session.SessionMeta) {
			m.CreatedAt = now.Add(-time.Hour)
		}),
	}
	running := func(string) bool { return true }
	sortSidebarSessionsWithRunning(metas, running)
	if metas[0].ID != "b" || metas[1].ID != "a" {
		t.Fatalf("running layer must sort by createdAt desc, got %v", []string{metas[0].ID, metas[1].ID})
	}
	// 模拟 A 的工具调用刷新 updated_at：顺序必须不变。
	metas[1].UpdatedAt = now.Add(time.Minute)
	sortSidebarSessionsWithRunning(metas, running)
	if metas[0].ID != "b" || metas[1].ID != "a" {
		t.Fatalf("tool-call updatedAt bump must not reorder running layer, got %v", []string{metas[0].ID, metas[1].ID})
	}
}
