package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Ctrl/Cmd+K 必须能打开搜索弹窗；有阻塞型模态在显示时不得抢键盘。
func TestSidebarSearchShortcut(t *testing.T) {
	app, _ := newSidebarTestApp(t)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	tt.Key(ui.Ctrl, ui.KeyK)
	tt.Frame()
	if !app.SidebarSearchState.Open {
		t.Fatal("Ctrl+K must open the sidebar search modal")
	}

	// 关闭后再按一次仍然可用（快捷键不是一次性的）。
	app.CloseSidebarSearch()
	tt.Frame()
	if app.SidebarSearchState.Open {
		t.Fatal("CloseSidebarSearch must close the modal")
	}
	tt.Key(ui.Ctrl, ui.KeyK)
	tt.Frame()
	if !app.SidebarSearchState.Open {
		t.Error("Ctrl+K must reopen the modal after closing it")
	}
}

// 设置弹窗打开时，Ctrl+K 不能越权打开搜索并叠在设置上面。
func TestSidebarSearchShortcutYieldsToSettings(t *testing.T) {
	app, _ := newSidebarTestApp(t)
	app.OpenSettings(SettingsSectionModelProvider)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyK)
	tt.Frame()

	if app.SidebarSearchState.Open {
		t.Error("search must not open while the settings dialog is showing")
	}
}

// 搜索缓存：查询词与会话元数据不变时复用结果，变化时重算。
func TestSidebarSearchResultCache(t *testing.T) {
	app, store := newSidebarTestApp(t)
	writeSession(t, store, "缓存命中任务", "正文内容", time.Now())

	metas, err := store.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}

	app.SidebarSearchState.Query = "缓存"
	first := app.searchResults(metas)
	if len(first) != 1 {
		t.Fatalf("expected one hit, got %+v", first)
	}
	if again := app.searchResults(metas); len(again) != 1 || again[0].Meta.ID != first[0].Meta.ID {
		t.Errorf("unchanged query must reuse the cached hits, got %+v", again)
	}

	// 新增一个会话后签名变化，结果必须重算（新会话进入「近期任务」）。
	writeSession(t, store, "另一个任务", "", time.Now().Add(time.Minute))
	metas, _ = store.ListSessions()
	app.SidebarSearchState.Query = ""
	if recent := app.searchResults(metas); len(recent) != 2 {
		t.Errorf("expected both sessions after the store changed, got %+v", recent)
	}
}
