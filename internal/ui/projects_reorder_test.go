package ui

import "testing"

// 侧栏项目拖动重排的纯函数语义：只在同一置顶区内移动，跨区拒绝。
// 回归背景：对齐原版 ZCode 的 SortableProjects —— reorder 遇到
// source.pinned !== target.pinned 直接 return，置顶区与普通区各自独立排序。
func TestMoveProjectItem(t *testing.T) {
	mk := func() []*ProjectItem {
		return []*ProjectItem{
			{ID: "a", Name: "A"},
			{ID: "b", Name: "B"},
			{ID: "c", Name: "C"},
			{ID: "d", Name: "D"},
		}
	}

	cases := []struct {
		name    string
		dragged string
		target  string
		after   bool
		want    []string
		wantNil bool
	}{
		{name: "往下拖插到目标之前", dragged: "a", target: "c", after: false, want: []string{"b", "a", "c", "d"}},
		{name: "往下拖插到目标之后", dragged: "a", target: "c", after: true, want: []string{"b", "c", "a", "d"}},
		{name: "往上拖插到目标之前", dragged: "d", target: "b", after: false, want: []string{"a", "d", "b", "c"}},
		{name: "往上拖插到目标之后", dragged: "d", target: "b", after: true, want: []string{"a", "b", "d", "c"}},
		{name: "拖到自身 no-op", dragged: "b", target: "b", after: true, wantNil: true},
		{name: "未知拖动项 no-op", dragged: "zzz", target: "b", after: true, wantNil: true},
		{name: "未知落点 no-op", dragged: "a", target: "zzz", after: true, wantNil: true},
		{name: "落到紧邻之前 no-op", dragged: "a", target: "b", after: false, wantNil: true},
		{name: "落到紧邻之后是有效移动", dragged: "a", target: "b", after: true, want: []string{"b", "a", "c", "d"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := moveProjectItem(mk(), tc.dragged, tc.target, tc.after)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("expected nil (no-op), got %v", projectIDs(got))
				}
				return
			}
			if got == nil {
				t.Fatalf("expected %v, got nil", tc.want)
			}
			ids := projectIDs(got)
			if len(ids) != len(tc.want) {
				t.Fatalf("got %v, want %v", ids, tc.want)
			}
			for i := range tc.want {
				if ids[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", ids, tc.want)
				}
			}
		})
	}
}

// 跨置顶区拖动必须被拒绝：置顶项之间、普通项之间可互拖，跨界不动。
func TestMoveProjectItemRejectsCrossPinned(t *testing.T) {
	projects := []*ProjectItem{
		{ID: "p1", Pinned: true},
		{ID: "p2", Pinned: true},
		{ID: "n1"},
		{ID: "n2"},
	}

	if got := moveProjectItem(projects, "n1", "p1", false); got != nil {
		t.Fatalf("普通项拖进置顶区应被拒绝，got %v", projectIDs(got))
	}
	if got := moveProjectItem(projects, "p1", "n2", true); got != nil {
		t.Fatalf("置顶项拖出置顶区应被拒绝，got %v", projectIDs(got))
	}

	got := moveProjectItem(projects, "p2", "p1", false)
	if got == nil || got[0].ID != "p2" || got[1].ID != "p1" {
		t.Fatalf("置顶区内重排失败: %v", projectIDs(got))
	}
}

// 拖动结果必须落盘：重启后仍是拖后的顺序（顺序是显式偏好，不是「最近更新」）。
func TestMoveProjectPersistsAcrossRestart(t *testing.T) {
	useTempAppHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.AddProject(&ProjectItem{ID: "a", Name: "A", Path: t.TempDir()})
	app.AddProject(&ProjectItem{ID: "b", Name: "B", Path: t.TempDir()})
	app.AddProject(&ProjectItem{ID: "c", Name: "C", Path: t.TempDir()})

	// 新建是前插：当前顺序 c / b / a。把 a 拖到最前。
	if ids := projectIDs(app.Projects); len(ids) != 3 || ids[0] != "c" {
		t.Fatalf("初始顺序应为 c/b/a，got %v", ids)
	}
	if !app.MoveProject("a", "c", false) {
		t.Fatalf("把 a 拖到 c 之前应成功")
	}
	want := []string{"a", "c", "b"}
	if ids := projectIDs(app.Projects); len(ids) != 3 || ids[0] != want[0] || ids[1] != want[1] || ids[2] != want[2] {
		t.Fatalf("拖动后内存顺序 got %v, want %v", ids, want)
	}

	restarted := NewChatApp(nil, nil, nil, nil)
	ids := projectIDs(restarted.Projects)
	if len(ids) != 3 || ids[0] != want[0] || ids[1] != want[1] || ids[2] != want[2] {
		t.Fatalf("重启后应为 %v, got %v", want, ids)
	}

	// 落点不存在（孤儿项目）时不能写盘，也不能改内存。
	if app.MoveProject("a", "orphan", true) {
		t.Fatalf("未知落点不应成功")
	}
	if ids := projectIDs(app.Projects); ids[0] != "a" {
		t.Fatalf("失败的拖拽不应改内存顺序，got %v", ids)
	}
}
