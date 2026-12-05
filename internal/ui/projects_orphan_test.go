package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/session"
)

// 会话带着 projectId、但项目清单里已经没有该条目时，
// 侧栏必须把它作为「孤儿项目」补出来渲染，而不是让它从侧栏彻底消失。
//
// 这条用例对应真实报障：projects.json 被写坏后，项目区空白、
// 任务区也看不到这些会话（任务区只收 ProjectID 为空的），只有搜索能搜到。
func TestProjectsWithOrphansRecoversMissingProject(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Projects = nil // 模拟项目清单丢失

	sessionProjects := map[string][]session.SessionMeta{
		"ZCode": {
			{ID: "s1", ProjectID: "ZCode", WorkspacePath: "/home/dev/VSCode/ZCode"},
			{ID: "s2", ProjectID: "ZCode", WorkspacePath: "/home/dev/VSCode/ZCode"},
		},
	}

	got := app.projectsWithOrphansLocked(sessionProjects)
	if len(got) != 1 {
		t.Fatalf("got %d projects, want 1 orphan (%+v)", len(got), got)
	}
	if got[0].ID != "ZCode" {
		t.Errorf("orphan ID = %q, want ZCode", got[0].ID)
	}
	// 路径从会话的 workspacePath 反推，不能为空——否则「查看文件」等操作无处可去。
	if got[0].Path != "/home/dev/VSCode/ZCode" {
		t.Errorf("orphan path = %q", got[0].Path)
	}
}

// 清单里已有的项目不能因为会话聚类而重复出现。
func TestProjectsWithOrphansDoesNotDuplicate(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Projects = []*ProjectItem{
		{ID: "ZCode", Name: "ZCode", Path: "/home/dev/VSCode/ZCode"},
	}
	sessionProjects := map[string][]session.SessionMeta{
		"ZCode": {{ID: "s1", ProjectID: "ZCode"}},
		"Other": {{ID: "s2", ProjectID: "Other", WorkspacePath: "/tmp/other"}},
	}

	got := app.projectsWithOrphansLocked(sessionProjects)
	if len(got) != 2 {
		t.Fatalf("got %d projects, want 2", len(got))
	}
	seen := map[string]int{}
	for _, p := range got {
		seen[p.ID]++
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("project %q appears %d times", id, n)
		}
	}
}

// 孤儿项目只存在于渲染结果里，不能顺手写回 projects.json（渲染路径不该有持久化副作用）。
func TestProjectsWithOrphansDoesNotPersist(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Projects = nil
	sessionProjects := map[string][]session.SessionMeta{
		"ZCode": {{ID: "s1", ProjectID: "ZCode", WorkspacePath: "/w"}},
	}

	got := app.projectsWithOrphansLocked(sessionProjects)
	if len(got) != 1 {
		t.Fatalf("want 1 orphan, got %d", len(got))
	}
	// 内存里的 Projects 必须保持原样（空），不被渲染逻辑污染。
	if len(app.Projects) != 0 {
		t.Errorf("render path mutated app.Projects: %+v", app.Projects)
	}
}
