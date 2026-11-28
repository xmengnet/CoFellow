package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/session"
)

// TestSidebarProjectTasksCollapseToFive 验证项目节点下的任务列表默认只显示 5 条，
// 「显示更多」展开全部、「收起」回到预览：
//   - 用户侧栏项目树里任务多时不再无限拉长（对齐原版 ProjectTaskRows pageSize=5）；
//   - 切换只影响当前项目节点，状态不落盘（重启后回到默认 5 条预览）。
func TestSidebarProjectTasksCollapseToFive(t *testing.T) {
	dir := useTempAppHome(t)

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	for i := 0; i < 8; i++ {
		if _, err := store.CreateSessionWithProject(dir, fmt.Sprintf("项目任务-%d", i), "proj_demo", ""); err != nil {
			t.Fatalf("CreateSessionWithProject: %v", err)
		}
	}

	app := NewChatApp(nil, store, nil, nil)
	app.SetProjectsExpanded(true)
	app.AddProject(&ProjectItem{ID: "proj_demo", Name: "Demo", Path: dir})

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	countProjectRows := func() int {
		n := 0
		for _, text := range tt.Texts() {
			if strings.HasPrefix(text, "项目任务-") {
				n++
			}
		}
		return n
	}

	// 默认预览：5 条 + 「显示更多」。
	if got := countProjectRows(); got != sidebarTaskPreviewLimit {
		t.Fatalf("project tasks shown by default = %d, want %d", got, sidebarTaskPreviewLimit)
	}
	if !tt.HasText("显示更多") {
		t.Fatalf("expected 显示更多 row when tasks exceed the preview limit")
	}
	if tt.HasText("收起") {
		t.Fatalf("收起伏 only appears after expanding")
	}

	// 显示更多：全部 8 条 + 「收起」。
	if err := tt.Click("显示更多"); err != nil {
		t.Fatalf("click 显示更多: %v", err)
	}
	tt.Frame()
	if got := countProjectRows(); got != 8 {
		t.Fatalf("project tasks after 显示更多 = %d, want 8", got)
	}
	if !tt.HasText("收起") {
		t.Fatalf("expected 收起 row after expanding all tasks")
	}

	// 收起：回到 5 条预览。
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("click 收起: %v", err)
	}
	tt.Frame()
	if got := countProjectRows(); got != sidebarTaskPreviewLimit {
		t.Fatalf("project tasks after 收起 = %d, want %d", got, sidebarTaskPreviewLimit)
	}
	if !tt.HasText("显示更多") {
		t.Fatalf("expected 显示更多 to come back after collapsing")
	}
}

// TestSidebarProjectTasksShortListNoMoreRow 验证项目下任务不超过 5 条时
// 不渲染「显示更多 / 收起」，列表保持原样。
func TestSidebarProjectTasksShortListNoMoreRow(t *testing.T) {
	dir := useTempAppHome(t)

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	for i := 0; i < 3; i++ {
		if _, err := store.CreateSessionWithProject(dir, fmt.Sprintf("短列表-%d", i), "proj_short", ""); err != nil {
			t.Fatalf("CreateSessionWithProject: %v", err)
		}
	}

	app := NewChatApp(nil, store, nil, nil)
	app.SetProjectsExpanded(true)
	app.AddProject(&ProjectItem{ID: "proj_short", Name: "Short", Path: dir})

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, text := range tt.Texts() {
		if text == "显示更多" || text == "收起" {
			t.Fatalf("short project list must not render %q", text)
		}
	}
	for i := 0; i < 3; i++ {
		if !tt.HasText(fmt.Sprintf("短列表-%d", i)) {
			t.Fatalf("expected 短列表-%d to render", i)
		}
	}
}
