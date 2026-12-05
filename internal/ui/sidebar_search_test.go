package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// newSidebarTestApp 构造一个带真实会话存储的 App：侧栏搜索/筛选都依赖
// SessionStore 与正文索引，只给内存桩无法覆盖正文命中。
func newSidebarTestApp(t *testing.T) (*ChatApp, *session.SessionStore) {
	t.Helper()
	dir := t.TempDir()
	// 同时隔离 AppHome：侧栏视图偏好落盘在 AppHome 下的 ui-state.json。
	// 只隔离 sessions 目录时，用例会读到真实用户上次选的视图
	// （实测「default view must be 按项目, got "unread"」）。
	prevHome := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	return app, store
}

// writeSession 建一个带正文的会话并显式设定更新时间，便于验证排序与日期分段。
// 不走 SaveSession：它会把 UpdatedAt 覆盖成当前时间，所有行都会落进「今天」，
// 排序与分段断言就成了假通过。这里直接写会话 JSON 文件，绕开那层覆盖。
func writeSession(t *testing.T, store *session.SessionStore, title, body string, updated time.Time) *session.Session {
	t.Helper()
	sess, err := store.CreateSession(".", title)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if body != "" {
		sess.Messages = []types.ModelMessage{{Role: types.RoleUser, Content: types.NewTextContent(body)}}
	}
	sess.UpdatedAt = updated
	data, err := json.MarshalIndent(sess, "", "  ")
	if err != nil {
		t.Fatalf("marshal session: %v", err)
	}
	if err := os.WriteFile(filepath.Join(store.BaseDir(), sess.ID+".json"), data, 0o600); err != nil {
		t.Fatalf("write session: %v", err)
	}
	return sess
}

// 侧栏 🔍 必须真的打开搜索弹窗，而不是只画一个图标
// （回归：旧实现 action.ActionIcon 的返回值被丢弃，点击毫无反应）。
func TestSidebarSearchButtonOpensModal(t *testing.T) {
	app, store := newSidebarTestApp(t)
	writeSession(t, store, "排查构建失败", "composer 的输入框被裁切", time.Now())
	app.AddProject(&ProjectItem{ID: "ZCode", Name: "ZCode", Path: "/tmp/ZCode"})

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if app.SidebarSearchState.Open {
		t.Fatal("search modal must start closed")
	}
	if tt.HasText("搜索任务标题或内容") {
		// 占位符不是 label，不该被 Texts 命中；真正出现在打开后的是分区标题。
		t.Log("placeholder label visible before open (unexpected but harmless)")
	}

	if err := tt.Click("搜索任务"); err != nil {
		t.Fatalf("failed to click the sidebar search button: %v", err)
	}
	tt.Frame()

	if !app.SidebarSearchState.Open {
		t.Fatal("expected the search modal to open after clicking 搜索任务")
	}
	if !tt.HasText("近期任务") {
		t.Errorf("expected the recent-tasks section, texts=%v", tt.Texts())
	}
	if !tt.HasText("排查构建失败") {
		t.Errorf("expected the seeded session in the recent list, texts=%v", tt.Texts())
	}
}

// 输入正文里才有的词，结果必须出现并带命中片段。
func TestSidebarSearchFindsBodyText(t *testing.T) {
	app, store := newSidebarTestApp(t)
	hit := writeSession(t, store, "无关标题 A", "这里提到了独有关键词 zeroconf 的排查过程", time.Now())
	writeSession(t, store, "无关标题 B", "完全不相干的内容", time.Now().Add(-time.Hour))

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("搜索任务"); err != nil {
		t.Fatalf("open search: %v", err)
	}
	tt.Frame()

	// 直接写入查询词并驱动一帧：无头环境下输入框已 AutoFocus。
	app.SidebarSearchState.Query = "zeroconf"
	tt.Frame()
	tt.Frame()

	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	hits := app.searchResults(metas)
	if len(hits) != 1 || hits[0].Meta.ID != hit.ID {
		t.Fatalf("expected exactly the body match, got %+v", hits)
	}
	if !strings.Contains(hits[0].Snippet, "zeroconf") {
		t.Errorf("snippet must contain the match, got %q", hits[0].Snippet)
	}
	if !tt.HasText("搜索结果 · 1") {
		t.Errorf("expected the result counter, texts=%v", tt.Texts())
	}
	if !tt.HasText("zeroconf") {
		t.Errorf("expected the snippet row to render, texts=%v", tt.Texts())
	}
}

// 点击结果行：关闭弹窗、切换会话、清空查询。
func TestSidebarSearchSelectsResult(t *testing.T) {
	app, store := newSidebarTestApp(t)
	target := writeSession(t, store, "要打开的任务", "正文里有 picker 关键词", time.Now())

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("搜索任务"); err != nil {
		t.Fatalf("open search: %v", err)
	}
	tt.Frame()

	app.SidebarSearchState.Query = "picker"
	tt.Frame()
	tt.Frame()

	if err := tt.Click("任务:要打开的任务"); err != nil {
		t.Fatalf("click result row: %v", err)
	}
	tt.Frame()

	if app.SidebarSearchState.Open {
		t.Error("selecting a result must close the modal")
	}
	if app.SidebarSearchState.Query != "" {
		t.Errorf("selecting a result must clear the query, got %q", app.SidebarSearchState.Query)
	}
	if app.CurrentSession == nil || app.CurrentSession.ID != target.ID {
		t.Errorf("expected the selected session to become current")
	}
}

// 归档会话不出现在搜索结果里（规范 §3）。
func TestSidebarSearchExcludesArchived(t *testing.T) {
	app, store := newSidebarTestApp(t)
	archived := writeSession(t, store, "已归档任务", "关键词 alpha", time.Now())
	if err := store.SetSessionArchived(archived.ID, true); err != nil {
		t.Fatalf("SetSessionArchived: %v", err)
	}

	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	app.SidebarSearchState.Query = "alpha"
	if hits := app.searchResults(metas); len(hits) != 0 {
		t.Errorf("archived sessions must not match, got %+v", hits)
	}
}

// ☰ 必须是视图菜单：四项齐备、当前项打勾、点击切换并落盘。
func TestSidebarFilterMenuSwitchesView(t *testing.T) {
	app, store := newSidebarTestApp(t)
	writeSession(t, store, "任务一", "", time.Now())

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if app.SidebarFilter.View != "" && app.SidebarFilter.View != SidebarViewProjects {
		t.Fatalf("default view must be 按项目, got %q", app.SidebarFilter.View)
	}

	if err := tt.Click("筛选任务"); err != nil {
		t.Fatalf("failed to click the filter button: %v", err)
	}
	tt.Frame()

	for _, label := range []string{"按项目", "按分组", "最近更新", "按未读"} {
		if !tt.HasText(label) {
			t.Errorf("expected view menu item %q, texts=%v", label, tt.Texts())
		}
	}

	if err := tt.Click("侧栏视图:最近更新"); err != nil {
		t.Fatalf("failed to choose a view: %v", err)
	}
	tt.Frame()

	if app.SidebarFilter.View != SidebarViewTimeline {
		t.Fatalf("expected view to switch to timeline, got %q", app.SidebarFilter.View)
	}
	if app.SidebarFilter.MenuOpen {
		t.Error("choosing a view must close the menu")
	}

	// 选择必须落盘：重建 App 后仍是上次的视图。
	restarted := NewChatApp(nil, store, nil, nil)
	if restarted.SidebarFilter.View != SidebarViewTimeline {
		t.Errorf("view preference must persist across restart, got %q", restarted.SidebarFilter.View)
	}
}

// 「最近更新」按日期分段渲染；「按未读」只显示未读会话。
func TestSidebarViewsRenderExpectedRows(t *testing.T) {
	app, store := newSidebarTestApp(t)
	now := time.Now()
	writeSession(t, store, "今天的任务", "", now)
	writeSession(t, store, "昨天的任务", "", now.Add(-26*time.Hour))
	unread := writeSession(t, store, "未读任务", "", now.Add(-time.Minute))
	if err := store.SetSessionUnread(unread.ID, true); err != nil {
		t.Fatalf("SetSessionUnread: %v", err)
	}

	app.SetSidebarView(SidebarViewTimeline)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 用精确文本匹配而不是 HasText：后者是子串匹配，「昨天」会被标题「昨天的任务」误命中。
	if !hasExactText(tt.Texts(), "今天") {
		t.Errorf("timeline view must render the 今天 heading, texts=%v", tt.Texts())
	}
	if !hasExactText(tt.Texts(), "昨天") {
		t.Errorf("timeline view must render the 昨天 heading, texts=%v", tt.Texts())
	}

	app.SetSidebarView(SidebarViewUnread)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("未读任务") {
		t.Errorf("unread view must show unread sessions, texts=%v", tt.Texts())
	}
	if tt.HasText("今天的任务") {
		t.Errorf("unread view must hide read sessions, texts=%v", tt.Texts())
	}
}

// 分组视图：组头可折叠，折叠后组内任务行不再渲染（默认展开）。
func TestSidebarGroupedViewCollapses(t *testing.T) {
	app, store := newSidebarTestApp(t)
	writeSession(t, store, "对话里的任务", "", time.Now())

	app.SetSidebarView(SidebarViewGrouped)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("未分组") {
		t.Fatalf("expected the 未分组 group, texts=%v", tt.Texts())
	}
	if !tt.HasText("对话里的任务") {
		t.Fatalf("groups must start expanded, texts=%v", tt.Texts())
	}

	if err := tt.Click("未分组"); err != nil {
		t.Fatalf("click group header: %v", err)
	}
	tt.Frame()
	tt.Frame()

	if !app.SidebarFilter.GroupCollapsed[""] {
		t.Error("clicking the group header must collapse the group")
	}
	if tt.HasText("对话里的任务") {
		t.Errorf("collapsed group must hide its rows, texts=%v", tt.Texts())
	}

	// 再点一次展开。
	if err := tt.Click("未分组"); err != nil {
		t.Fatalf("click group header again: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if app.SidebarFilter.GroupCollapsed[""] {
		t.Error("clicking again must expand the group")
	}
	if !tt.HasText("对话里的任务") {
		t.Errorf("expanded group must show its rows, texts=%v", tt.Texts())
	}
}

// hasExactText 报告 texts 里是否有与 s 完全相等的行。
func hasExactText(texts []string, s string) bool {
	for _, text := range texts {
		if text == s {
			return true
		}
	}
	return false
}

// 空态：按未读没有内容时给出明确提示，而不是空白列表。
func TestSidebarUnreadViewEmptyState(t *testing.T) {
	app, store := newSidebarTestApp(t)
	writeSession(t, store, "已读任务", "", time.Now())

	app.SetSidebarView(SidebarViewUnread)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("暂无未读任务") {
		t.Errorf("expected the unread empty hint, texts=%v", tt.Texts())
	}
}
