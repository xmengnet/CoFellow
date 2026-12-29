package ui

import (
	"testing"
	"time"

	"liyp.cc/cofellow/internal/session"
)

// 本文件回归侧栏派生模型（sidebar_model.go）的缓存语义：
// 「同一份会话切片 + 同一伙伴/运行态窗口」内只算一次，其余帧直接复用；
// 输入或运行态一变就整体重算。缓存返回的切片是共享只读的，因此这里还顺带
// 断言命中时确实是同一份底层数组（而不是每次新分配）。

func sidebarModelSampleSessions(now time.Time) []session.SessionMeta {
	return []session.SessionMeta{
		{ID: "p1-a", ProjectID: "proj_a", Title: "A1", UpdatedAt: now.Add(-2 * time.Minute)},
		{ID: "p1-b", ProjectID: "proj_a", Title: "A2", UpdatedAt: now.Add(-time.Minute)},
		{ID: "p2-a", ProjectID: "proj_b", Title: "B1", UpdatedAt: now},
		// 顺序刻意与时间倒序相反：任务区沿用输入顺序，不额外排序。
		{ID: "task-1", Title: "独立 1", UpdatedAt: now.Add(-3 * time.Minute)},
		{ID: "task-2", Title: "独立 2", UpdatedAt: now.Add(-4 * time.Minute)},
		{ID: "archived-1", Title: "已归档", Archived: true, UpdatedAt: now},
	}
}

// TestChatApp_SidebarModelFor_ReusesSameSlice 验证同一份切片连续取两次得到同一份
// 派生数据（同一个模型、同一份底层数组），且内容与改动前的每帧重算完全一致。
func TestChatApp_SidebarModelFor_ReusesSameSlice(t *testing.T) {
	app := &ChatApp{}
	now := time.Now()
	sessions := sidebarModelSampleSessions(now)

	first := app.sidebarModelFor(sessions, SidebarViewProjects)
	second := app.sidebarModelFor(sessions, SidebarViewProjects)

	if first != second {
		t.Fatal("同一份会话切片应复用同一个派生模型，而不是每帧重算")
	}
	if len(first.standalone) != 2 {
		t.Fatalf("任务区应只有 2 条独立任务，got %d", len(first.standalone))
	}
	if first.standalone[0].ID != "task-1" || first.standalone[1].ID != "task-2" {
		t.Fatalf("任务区应沿用输入顺序，got %q, %q", first.standalone[0].ID, first.standalone[1].ID)
	}
	if &second.standalone[0] != &first.standalone[0] {
		t.Fatal("命中缓存时应复用同一份任务区底层数组")
	}

	bucket := first.projectSessions["proj_a"]
	if len(bucket) != 2 {
		t.Fatalf("proj_a 应有 2 条会话，got %d", len(bucket))
	}
	// 项目内按更新时间倒序（此刻没有会话在跑，走非运行层排序）。
	if bucket[0].ID != "p1-b" || bucket[1].ID != "p1-a" {
		t.Fatalf("项目内会话应按更新时间倒序，got %q, %q", bucket[0].ID, bucket[1].ID)
	}
	for _, meta := range first.standalone {
		if meta.Archived {
			t.Fatalf("归档会话不应进入任务区: %q", meta.ID)
		}
	}
	for id, list := range first.projectSessions {
		for _, meta := range list {
			if meta.Archived || meta.ProjectID != id {
				t.Fatalf("项目 %q 桶里混入了不该出现的会话: %q", id, meta.ID)
			}
		}
	}
}

// TestChatApp_SidebarModelFor_RebuildsForDifferentSlice 验证换一份内容不同的切片
// 后会重算（不能因为长度巧合相等就复用旧结果）。
func TestChatApp_SidebarModelFor_RebuildsForDifferentSlice(t *testing.T) {
	app := &ChatApp{}
	now := time.Now()
	sessions := sidebarModelSampleSessions(now)
	first := app.sidebarModelFor(sessions, SidebarViewProjects)

	// 同一长度、不同内容（新增一条独立任务、去掉一条项目会话）。
	changed := append([]session.SessionMeta(nil), sessions...)
	changed[len(changed)-1] = session.SessionMeta{ID: "task-3", Title: "独立 3", UpdatedAt: now}

	second := app.sidebarModelFor(changed, SidebarViewProjects)
	if second == first {
		t.Fatal("内容不同的切片必须重算，不能复用旧模型")
	}
	if len(second.standalone) != 3 {
		t.Fatalf("重算后任务区应有 3 条独立任务，got %d", len(second.standalone))
	}
	if &second.standalone[0] == &first.standalone[0] {
		t.Fatal("重算后不应复用旧的底层数组")
	}
}

// TestChatApp_SidebarModelFor_RunningRevInvalidates 验证运行态指纹变化会立刻失效，
// 不等 sidebarRunningWindow 到期（运行中置顶的顺序要马上正确）。
func TestChatApp_SidebarModelFor_RunningRevInvalidates(t *testing.T) {
	app := &ChatApp{}
	sessions := sidebarModelSampleSessions(time.Now())
	first := app.sidebarModelFor(sessions, SidebarViewProjects)

	app.bumpSidebarRunningRev()

	second := app.sidebarModelFor(sessions, SidebarViewProjects)
	if second == first {
		t.Fatal("运行态变化后必须重算派生模型")
	}
	if second.running != first.running+1 {
		t.Fatalf("运行态指纹应记录本次递增: got %d want %d", second.running, first.running+1)
	}
}

// TestChatApp_SidebarModelFor_BuildsPerView 验证四个视图各自只构建自己需要的那份数据，
// 而「移动到分组」的可选分组在每个视图下都可用。
func TestChatApp_SidebarModelFor_BuildsPerView(t *testing.T) {
	now := time.Now()
	sessions := []session.SessionMeta{
		{ID: "g1", GroupID: "组一", UpdatedAt: now},
		{ID: "u1", Unread: true, UpdatedAt: now.Add(-time.Minute)},
		{ID: "pinned", Pinned: true, UpdatedAt: now.Add(-2 * time.Minute)},
		{ID: "archived", Archived: true, UpdatedAt: now},
	}

	app := &ChatApp{}
	grouped := app.sidebarModelFor(sessions, SidebarViewGrouped)
	if grouped.projectSessions != nil || grouped.standalone != nil {
		t.Fatal("按分组快照不该顺手构建项目桶/任务区")
	}
	if len(grouped.pinned) != 1 || grouped.pinned[0].ID != "pinned" {
		t.Fatalf("置顶区应只有 pinned 一条，got %d", len(grouped.pinned))
	}
	// 「组一」+「未分组」（u1 没有 GroupID，固定在末尾）。
	if len(grouped.groups) != 2 {
		t.Fatalf("分组视图应有「组一」与「未分组」两个分组，got %d", len(grouped.groups))
	}
	if grouped.groups[0].Key != "组一" || grouped.groups[0].Sessions[0].ID != "g1" {
		t.Fatalf("第一个分组应是「组一」且含 g1，got %+v", grouped.groups[0])
	}
	if grouped.groups[1].Key != "" {
		t.Fatalf("未分组应固定在末尾，got %q", grouped.groups[1].Key)
	}
	if len(grouped.groupNames) != 1 || grouped.groupNames[0] != "组一" {
		t.Fatalf("分组候选应总是构建，got %v", grouped.groupNames)
	}

	unread := app.sidebarModelFor(sessions, SidebarViewUnread)
	if unread == grouped {
		t.Fatal("切换视图必须重算，不能复用别的视图的快照")
	}
	if len(unread.unread) != 1 || unread.unread[0].ID != "u1" {
		t.Fatalf("未读视图应只有 u1，got %d", len(unread.unread))
	}

	timeline := app.sidebarModelFor(sessions, SidebarViewTimeline)
	if len(timeline.timeline) != 3 {
		t.Fatalf("时间线应包含全部未归档会话（3 条），got %d", len(timeline.timeline))
	}
}

// TestFilterEditorSessions 编辑器（ACP）会话默认不进任务列表。
//
// 编辑器每开一个线程就建一条会话，混进桌面任务列表会变成噪音。
// 设置里打开后可以跨端继续同一个对话。
func TestFilterEditorSessions(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	list := []session.SessionMeta{
		{ID: "desktop", Title: "桌面任务"},
		{ID: "editor", Title: "编辑器线程", Origin: session.OriginACP},
	}

	got := app.filterEditorSessions(list)
	if len(got) != 1 || got[0].ID != "desktop" {
		t.Fatalf("默认应只保留桌面会话，实际 %+v", got)
	}

	app.ShowEditorSessions = true
	got = app.filterEditorSessions(list)
	if len(got) != 2 {
		t.Fatalf("打开设置后应保留全部，实际 %d 条", len(got))
	}
}
