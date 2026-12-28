package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/worktree"
)

// TestGroupWorktreeEntries_UnassociatedLast 覆盖设备级列表的分组：
// 同一项目的 worktree 聚合在一起，「未关联项目」固定排在最后。
func TestGroupWorktreeEntries_UnassociatedLast(t *testing.T) {
	entries := []WorktreeEntry{
		{Path: "/wt/a", ProjectName: "Beta"},
		{Path: "/wt/b", ProjectName: "未关联项目"},
		{Path: "/wt/c", ProjectName: "Alpha"},
		{Path: "/wt/d", ProjectName: "Beta"},
	}
	groups := groupWorktreeEntries(entries)
	if len(groups) != 3 {
		t.Fatalf("groups = %d, want 3: %+v", len(groups), groups)
	}
	if groups[0].Name != "Alpha" || groups[1].Name != "Beta" || groups[2].Name != "未关联项目" {
		t.Errorf("group order = %q, %q, %q", groups[0].Name, groups[1].Name, groups[2].Name)
	}
	if len(groups[1].Entries) != 2 {
		t.Errorf("Beta should keep both entries: %+v", groups[1].Entries)
	}
}

// TestWorktreeDeleteWarning 覆盖原版 §3.11 的分级提示：
// 有无任务、目录缺失、源仓库不存在都要说清后果。
func TestWorktreeDeleteWarning(t *testing.T) {
	cases := []struct {
		name  string
		entry WorktreeEntry
		want  string
	}{
		{"missing", WorktreeEntry{Missing: true}, "只移除"},
		{"missing source", WorktreeEntry{SourceMissing: true}, "源仓库不存在"},
		{"with tasks", WorktreeEntry{TaskCount: 2}, "变为只读"},
		{"no tasks", WorktreeEntry{}, "未提交改动"},
	}
	for _, tc := range cases {
		got := worktreeDeleteWarning(tc.entry)
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: warning = %q, want contains %q", tc.name, got, tc.want)
		}
	}
}

// TestCollectWorktreeSessions 覆盖任务计数与最早任务标题：
// cwd 落在 worktree 子目录里的任务也要计入。
func TestCollectWorktreeSessions(t *testing.T) {
	earliest := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	metas := []session.SessionMeta{
		{ID: "later", Title: "later", WorkspacePath: "/wt/a/pkg/ui", CreatedAt: earliest.Add(time.Hour)},
		{ID: "earliest", Title: "earliest", WorkspacePath: "/wt/a", CreatedAt: earliest},
		{ID: "other", Title: "other", WorkspacePath: "/wt/b", CreatedAt: earliest},
	}
	count, taskID, title := collectWorktreeSessions(metas, "/wt/a")
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
	if taskID != "earliest" {
		t.Errorf("taskID = %q, want earliest", taskID)
	}
	if title != "earliest" {
		t.Errorf("title = %q, want earliest", title)
	}
}

// TestWorktreeOwnerProject 覆盖归属推导顺序：
// 任务 project_id 优先，其次源仓库匹配，最后归入「未关联项目」。
func TestWorktreeOwnerProject(t *testing.T) {
	projects := []*ProjectItem{
		{ID: "proj_alpha", Name: "Alpha", Path: "/repo/alpha"},
		{ID: "proj_beta", Name: "Beta", Path: "/repo/beta"},
	}

	// 任务记录里的 project_id 是权威，即使源仓库匹配不到。
	taskMetas := []session.SessionMeta{
		{WorkspacePath: "/wt/x/pkg", ProjectID: "proj_beta"},
	}
	if _, name := worktreeOwnerProject(worktree.Managed{Path: "/wt/x", SourceRepo: "/repo/alpha"}, projects, taskMetas); name != "Beta" {
		t.Errorf("task project should win, got %q", name)
	}

	// 没有任务时按源仓库匹配项目。
	if _, name := worktreeOwnerProject(worktree.Managed{Path: "/wt/y", SourceRepo: "/repo/alpha"}, projects, nil); name != "Alpha" {
		t.Errorf("source repo should map to Alpha, got %q", name)
	}

	// 源仓库已不存在时也仍然可见，归入未关联项目。
	if _, name := worktreeOwnerProject(worktree.Managed{Path: "/wt/z", SourceMissing: true}, projects, nil); name != "未关联项目" {
		t.Errorf("orphan should be unassociated, got %q", name)
	}
}

// TestPathWithin 覆盖前缀匹配的边界：/wt/a 不能误吞 /wt/ab。
func TestPathWithin(t *testing.T) {
	if !pathWithin("/wt/a", "/wt/a/pkg") {
		t.Error("subdirectory should be within worktree")
	}
	if pathWithin("/wt/a", "/wt/ab") {
		t.Error("sibling with shared prefix must not match")
	}
	if !pathWithin("/wt/a", "/wt/a") {
		t.Error("equal path should match")
	}
}

// TestFormatWorktreeSize 覆盖管理列表的占用格式化。
func TestFormatWorktreeSize(t *testing.T) {
	cases := []struct {
		size int64
		want string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1024, "1.0 KB"},
		{1536, "1.5 KB"},
		{1 << 20, "1.0 MB"},
		{5 << 30, "5.0 GB"},
	}
	for _, tc := range cases {
		if got := formatWorktreeSize(tc.size); got != tc.want {
			t.Errorf("formatWorktreeSize(%d) = %q, want %q", tc.size, got, tc.want)
		}
	}
}

// TestSettingsWorktrees_RendersEntries 覆盖设置页 Worktrees 分区的首屏渲染：
// 列表、状态标签与操作入口都要出现，且加载缓存命中时不再触发扫描。
func TestSettingsWorktrees_RendersEntries(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionWorktrees)
	app.mu.Lock()
	app.WorktreeManagerLoaded = true
	app.WorktreeManagerEntries = []WorktreeEntry{{
		Path:       "/tmp/worktrees/hash/abcd/CoFellow",
		RepoName:   "CoFellow",
		Bucket:     "abcd",
		Branch:     "feat/example",
		Head:       "abc1234",
		TaskCount:  1,
		TaskID:     "sess_1",
		TaskTitle:  "修复登录跳转",
		Dirty:      true,
		DirtyCount: 2,
		Size:       12 << 20,
	}}
	app.mu.Unlock()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	for _, text := range []string{"Worktrees", "修复登录跳转", "有改动 2", "打开任务", "12.0 MB"} {
		if _, ok := tt.Find(text); !ok {
			t.Errorf("settings worktrees should render %q", text)
		}
	}
}

// TestSettingsWorktrees_ScrollsToLastEntry 回归「Worktrees 页滚不动」。
//
// 旧实现把 ScrollArea 塞进一个没有尺寸约束的列里，滚动区拿不到可视高度，
// 整页滚不动，条目一多就看不到后面的行。改用 settingsScrollBody 后，
// 滚到底应能看到最后一条。
func TestSettingsWorktrees_ScrollsToLastEntry(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionWorktrees)

	entries := make([]WorktreeEntry, 0, 30)
	for i := 0; i < 30; i++ {
		entries = append(entries, WorktreeEntry{
			Path:        fmt.Sprintf("/tmp/worktrees/hash/%02d/CoFellow", i),
			ProjectName: "CoFellow",
			RepoName:    "CoFellow",
			Bucket:      fmt.Sprintf("%02d", i),
			Branch:      fmt.Sprintf("feat/branch-%02d", i),
			Head:        "abc1234",
			TaskCount:   1,
			TaskID:      fmt.Sprintf("sess_%02d", i),
			TaskTitle:   fmt.Sprintf("任务标题 %02d", i),
			Size:        1 << 20,
		})
	}
	app.mu.Lock()
	app.WorktreeManagerLoaded = true
	app.WorktreeManagerEntries = entries
	app.mu.Unlock()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	// 多滚几帧，确保到达滚动上限而不是只滚了一屏。
	for i := 0; i < 30; i++ {
		tt.Move(590, 400)
		tt.Scroll(590, 400, 0, 300)
		tt.Frame()
	}

	last, ok := tt.Find("任务标题 29")
	if !ok {
		t.Fatalf("滚到底后仍看不到最后一条 worktree")
	}
	_, panelH := settingsPanelSize(1180, 800)
	panelBottom := (800-panelH)/2 + panelH
	if last.Y+last.H > panelBottom-settingsPagePadding {
		t.Fatalf("最后一条被裁切：底边 %.1f，面板底边 %.1f（至少应留 %.0f 内边距）",
			last.Y+last.H, panelBottom, settingsPagePadding)
	}
}
