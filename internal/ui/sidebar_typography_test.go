package ui

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
)

// TestSidebarSelectionExclusivity 验证侧栏选中态唯一性与导航/会话切换行为：
// 1. 在对话主视图下，当前会话在侧栏展示；
// 2. 切到自动化（ActiveTab=1）或插件市场（ActiveTab=2）时，任务列表不高亮任何会话，消除双选中混乱；
// 3. 新建任务草稿态不高亮任何历史会话。
func TestSidebarSelectionExclusivity(t *testing.T) {
	dir := t.TempDir()
	prevHome := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	sess, err := store.CreateSession(".", "测试任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.SelectSession(sess.ID)

	if app.ActiveTab != 0 {
		t.Fatalf("expected ActiveTab=0 on select session, got %d", app.ActiveTab)
	}
	if app.CurrentSession == nil || app.CurrentSession.ID != sess.ID {
		t.Fatalf("expected current session to be %s", sess.ID)
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 切换到自动化：ActiveTab 应为 1
	if err := tt.Click("Automations"); err != nil {
		t.Fatalf("click Automations: %v", err)
	}
	tt.Frame()
	if app.ActiveTab != 1 {
		t.Fatalf("expected ActiveTab=1 after clicking Automations, got %d", app.ActiveTab)
	}

	// 切换到插件市场：ActiveTab 应为 2
	if err := tt.Click("Plugins"); err != nil {
		t.Fatalf("click Plugins: %v", err)
	}
	tt.Frame()
	if app.ActiveTab != 2 {
		t.Fatalf("expected ActiveTab=2 after clicking Plugins, got %d", app.ActiveTab)
	}

	// 点击新建任务：进入草稿态，ActiveTab 切回 0
	if err := tt.Click("+ New Task"); err != nil {
		t.Fatalf("click + New Task: %v", err)
	}
	tt.Frame()
	if app.ActiveTab != 0 {
		t.Fatalf("expected ActiveTab=0 after + New Task, got %d", app.ActiveTab)
	}
	if !app.Draft {
		t.Fatalf("expected draft state after + New Task")
	}
}

// TestSidebarSectionTitlesExist 验证侧栏分区标题「项目」与「任务」正常渲染。
func TestSidebarSectionTitlesExist(t *testing.T) {
	dir := t.TempDir()
	prevHome := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	_, _ = store.CreateSession(".", "独立测试任务")
	app := NewChatApp(nil, store, nil, nil)
	app.AddProject(&ProjectItem{ID: "proj1", Name: "项目一", Path: "/tmp/proj1"})

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("项目") {
		t.Errorf("expected '项目' section title in sidebar, texts=%v", tt.Texts())
	}
	if !tt.HasText("任务") {
		t.Errorf("expected '任务' section title in sidebar, texts=%v", tt.Texts())
	}
	if !tt.HasText("新建任务") {
		t.Errorf("expected '新建任务' in sidebar, texts=%v", tt.Texts())
	}
}

// TestSidebarTaskRowIndentationAlignment 验证项目下子会话与任务区独立会话在 X 轴上的缩进严格对齐。
func TestSidebarTaskRowIndentationAlignment(t *testing.T) {
	dir := t.TempDir()
	prevHome := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	activeSess, _ := store.CreateSession(".", "活动会话")
	_, _ = store.CreateSessionWithProject("/tmp/proj1", "项目子任务条目", "proj1", "")
	_, _ = store.CreateSession(".", "独立任务条目")

	app := NewChatApp(nil, store, nil, nil)
	app.SelectSession(activeSess.ID)
	app.AddProject(&ProjectItem{ID: "proj1", Name: "项目一", Path: "/tmp/proj1"})
	app.SetProjectsExpanded(true)
	app.SetProjectExpanded("proj1", true)
	app.SetTasksExpanded(true)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	rectProj, okProj := tt.Find("项目子任务条目")
	if !okProj {
		t.Fatalf("expected '项目子任务条目' in tree, texts=%v", tt.Texts())
	}
	rectTask, okTask := tt.Find("独立任务条目")
	if !okTask {
		t.Fatalf("expected '独立任务条目' in tasks section, texts=%v", tt.Texts())
	}

	if rectProj.X != rectTask.X {
		t.Errorf("expected horizontal alignment between project sub-task and standalone task: got proj X=%f, task X=%f",
			rectProj.X, rectTask.X)
	}
}

// TestSidebarRunningIndicatorDoesNotShiftTitle 钉住「前置状态指示器不进流」。
//
// 运行中 spinner 与未读蓝点曾经作为行内第一个子元素参与布局，12px 指示器
// 加上行内 Gap 6px 会把该行标题整体右移 18px：同列其它任务的标题不动，
// 侧栏的对齐线就断了（用户看到的就是「动画把文字挤到后面」）。
//
// 现在指示器是 Absolute 叠在行左缘的 12px 缩进槽里，因此该断言要求：
//  1. 同一行在空闲态与运行态的标题 X 完全一致；
//  2. 同一列里运行中任务与安静任务的标题 X 完全一致；
//  3. spinner 自身不被窗口左缘裁掉（宽高都等于 12）且右缘不越过标题起点。
func TestSidebarRunningIndicatorDoesNotShiftTitle(t *testing.T) {
	dir := t.TempDir()
	prevHome := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	running, err := store.CreateSession(".", "运行中的任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	quiet, err := store.CreateSession(".", "安静的任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	// 未读点与运行中指示器共用同一条前置槽，都不能挤动标题。
	if err := store.SetSessionUnread(quiet.ID, true); err != nil {
		t.Fatalf("SetSessionUnread: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.SetTasksExpanded(true)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	idle, ok := tt.Find("运行中的任务")
	if !ok {
		t.Fatalf("expected '运行中的任务' row, texts=%v", tt.Texts())
	}
	quietRect, ok := tt.Find("安静的任务")
	if !ok {
		t.Fatalf("expected '安静的任务' row, texts=%v", tt.Texts())
	}

	markSessionRunning(app, running)
	tt.Frame()
	tt.Frame()

	runRect, ok := tt.Find("运行中的任务")
	if !ok {
		t.Fatalf("expected '运行中的任务' row while running, texts=%v", tt.Texts())
	}
	if runRect.X != idle.X {
		t.Errorf("running indicator must not shift the title: idle X=%f, running X=%f", idle.X, runRect.X)
	}
	if runRect.X != quietRect.X {
		t.Errorf("running row title must stay aligned with idle rows: running X=%f, quiet X=%f",
			runRect.X, quietRect.X)
	}

	var spinner ui.Rect
	found := false
	for _, a := range tt.AccessAll() {
		if a.Name == "运行中的任务 正在运行" {
			spinner, found = a.Bounds, true
			break
		}
	}
	if !found {
		t.Fatalf("running spinner must expose an accessible label")
	}
	if spinner.X < 0 {
		t.Errorf("running spinner must not be clipped by the sidebar's left edge: X=%f", spinner.X)
	}
	if spinner.W != 12 || spinner.H != 12 {
		t.Errorf("running spinner must keep its full 12x12 box in the slot: got %vx%v", spinner.W, spinner.H)
	}
	if spinner.X+spinner.W > runRect.X {
		t.Errorf("running spinner must stay left of the title: spinner right=%f, title X=%f",
			spinner.X+spinner.W, runRect.X)
	}
}

// TestSidebarSelectedPillCoversStatusSlot 钉住「选中/悬停底色要把状态槽一起盖住」。
//
// 状态指示器画在行外（行左缘再往左 10px）。底色若只铺行内区域，运行中的
// spinner 会有一半露在选中底色之外，选中行看着像被切掉一块（用户报障）。
//
// 断言方式：取 spinner 左缘再往左 2px 的像素——那里 spinner 还没落笔，
// 只会是底色。它必须不同于侧栏背景色（选中 pill 要铺到那里）。
func TestSidebarSelectedPillCoversStatusSlot(t *testing.T) {
	dir := t.TempDir()
	prevHome := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	running, err := store.CreateSession(".", "运行中的任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := store.CreateSession(".", "安静的任务"); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.SetTasksExpanded(true)
	app.SelectSession(running.ID)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	markSessionRunning(app, running)
	tt.Frame()
	tt.Frame()

	var title, spinner ui.Rect
	foundSpinner := false
	for _, a := range tt.AccessAll() {
		switch a.Name {
		case "运行中的任务":
			if a.Bounds.X < 320 && a.Bounds.W != 0 {
				title = a.Bounds
			}
		case "运行中的任务 正在运行":
			spinner, foundSpinner = a.Bounds, true
		}
	}
	if title.W == 0 || !foundSpinner {
		t.Fatalf("expected running row and spinner, texts=%v", tt.Texts())
	}

	img := tt.Image()
	midY := int(title.Y + title.H/2)
	// spinner 左缘再左 2px：spinner 没落笔，这里只可能是行底色。
	slotX := int(spinner.X) - 2
	if slotX < 2 {
		t.Fatalf("spinner slot sits off the sidebar: spinner.X=%f", spinner.X)
	}
	slot := img.RGBAAt(slotX, midY)
	page := img.RGBAAt(1, midY) // 侧栏背景基准
	if slot.R == page.R && slot.G == page.G && slot.B == page.B {
		t.Errorf("selected pill must cover the status slot: pixel at x=%d is the sidebar background (%d,%d,%d)",
			slotX, slot.R, slot.G, slot.B)
	}
}

// TestSidebarPinnedBadgeSharesStatusSlot 钉住「置顶图标与运行中 spinner 同槽」。
//
// 置顶曾经是行内第一个子元素（14px + 行内 Gap 6px），置顶行标题会比普通行
// 右移 20px；运行中 spinner 却画在行外的前置状态槽里。现在两者共用同一条
// 12px 槽，因此该断言要求：
//  1. 置顶行的标题 X 与普通行完全一致（置顶图标不再挤动标题）；
//  2. 置顶图标与 spinner 落在同一个 X、同为 12px；
//  3. 分支来源 / 伙伴来源徽标排在标题之后，同样不改变标题起点。
func TestSidebarPinnedBadgeSharesStatusSlot(t *testing.T) {
	dir := t.TempDir()
	prevHome := config.AppHome()
	config.SetCustomAppHome(dir)
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	store, err := session.NewSessionStore(filepath.Join(dir, "sessions"))
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	pinned, err := store.CreateSession(".", "置顶的任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := store.CreateSession(".", "普通的任务"); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	running, err := store.CreateSession(".", "运行中的任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	pinned.Pinned = true
	pinned.ParentSessionID = "parent-session"
	if err := store.SaveSession(pinned); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.SetTasksExpanded(true)
	app.BuddyTaskOwners = map[string]string{pinned.ID: "小助手"}

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()

	plainRect, ok := tt.Find("普通的任务")
	if !ok {
		t.Fatalf("expected '普通的任务' row, texts=%v", tt.Texts())
	}
	pinnedRect, ok := tt.Find("置顶的任务")
	if !ok {
		t.Fatalf("expected '置顶的任务' row, texts=%v", tt.Texts())
	}
	if pinnedRect.X != plainRect.X {
		t.Errorf("pinned indicator must not shift the title: plain X=%f, pinned X=%f",
			plainRect.X, pinnedRect.X)
	}

	pinRect, ok := tt.Find("置顶的任务 已置顶")
	if !ok {
		t.Fatalf("pinned row must expose the pinned indicator, texts=%v", tt.Texts())
	}
	if pinRect.W != 12 || pinRect.H != 12 {
		t.Errorf("pinned indicator must match the spinner's 12x12 slot: got %vx%v", pinRect.W, pinRect.H)
	}
	if pinRect.X+pinRect.W > pinnedRect.X {
		t.Errorf("pinned indicator must stay left of the title: right=%f, title X=%f",
			pinRect.X+pinRect.W, pinnedRect.X)
	}

	// 分支来源 / 伙伴来源属于元信息：排在标题之后，不占前置状态槽。
	for _, label := range []string{"从其他会话分支", "由伙伴开启"} {
		badge, ok := tt.Find(label)
		if !ok {
			t.Fatalf("pinned row must show the %q badge, texts=%v", label, tt.Texts())
		}
		if badge.X < pinnedRect.X {
			t.Errorf("%q badge must sit after the title: badge X=%f, title X=%f",
				label, badge.X, pinnedRect.X)
		}
	}

	// 同一列里运行中 spinner 与置顶图标必须落在同一个槽位。
	markSessionRunning(app, running)
	tt.Frame()
	tt.Frame()

	spinnerRect, ok := tt.Find("运行中的任务 正在运行")
	if !ok {
		t.Fatalf("running row must expose the spinner label, texts=%v", tt.Texts())
	}
	if pinRect.X != spinnerRect.X {
		t.Errorf("pinned indicator and spinner must share the same slot X: pin=%f, spinner=%f",
			pinRect.X, spinnerRect.X)
	}
}
