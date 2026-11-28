package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	agentservice "zcode-go/internal/agent/service"
	"zcode-go/internal/session"
)

// TestTopBarWindowControls 验证自绘窗口控制按钮把点击转发给注入的原生回调。
// 无边框窗口下这三个按钮是唯一的窗口操作入口，必须真的驱动窗口。
func TestTopBarWindowControls(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	var minimized, maximized, closed int
	app.OnMinimize = func() { minimized++ }
	app.OnMaximize = func() { maximized++ }
	app.OnClose = func() { closed++ }

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, label := range []string{"Minimize window", "Maximize window", "Close window"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("expected window control %q to be rendered", label)
		}
	}

	if err := tt.Click("Minimize window"); err != nil {
		t.Fatalf("failed to click minimize: %v", err)
	}
	if minimized != 1 {
		t.Errorf("expected OnMinimize called once, got %d", minimized)
	}

	if err := tt.Click("Maximize window"); err != nil {
		t.Fatalf("failed to click maximize: %v", err)
	}
	if maximized != 1 {
		t.Errorf("expected OnMaximize called once, got %d", maximized)
	}

	if err := tt.Click("Close window"); err != nil {
		t.Fatalf("failed to click close: %v", err)
	}
	if closed != 1 {
		t.Errorf("expected OnClose called once, got %d", closed)
	}
}

// TestTopBarTerminalDrawerToggle 验证第二个面板按钮切换底部终端抽屉。
func TestTopBarTerminalDrawerToggle(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if app.TerminalDrawerOpen {
		t.Fatalf("terminal drawer should start closed")
	}
	if _, ok := tt.Find("终端"); ok {
		t.Errorf("terminal drawer content must not render while closed")
	}

	if err := tt.Click("Toggle terminal drawer"); err != nil {
		t.Fatalf("failed to click terminal toggle: %v", err)
	}
	tt.Frame()

	if !app.TerminalDrawerOpen {
		t.Fatalf("expected TerminalDrawerOpen after click")
	}
	// 展开时必须真的起了一个 PTY 会话，而不是空壳抽屉。
	if len(app.Terminals) != 1 {
		t.Fatalf("expected one terminal session after opening the drawer, got %d", len(app.Terminals))
	}
	if _, ok := tt.Find("关闭终端面板"); !ok {
		t.Errorf("expected terminal drawer header to render when open")
	}

	// 再点一次收起（会话保留，再次展开仍然可用）
	if err := tt.Click("Toggle terminal drawer"); err != nil {
		t.Fatalf("failed to click terminal toggle again: %v", err)
	}
	tt.Frame()
	if app.TerminalDrawerOpen {
		t.Errorf("expected TerminalDrawerOpen to be false after second click")
	}
	if len(app.Terminals) != 1 {
		t.Errorf("closing the drawer must keep the session alive, got %d", len(app.Terminals))
	}
}

// TestTopBarDetailsPopover 验证第一个面板按钮打开线程/项目详情浮层。
func TestTopBarDetailsPopover(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("Toggle thread details"); !ok {
		t.Fatalf("expected details toggle to be rendered")
	}
	if _, ok := tt.Find("在文件管理器中打开"); ok {
		t.Errorf("details popover must not render while closed")
	}

	if err := tt.Click("Toggle thread details"); err != nil {
		t.Fatalf("failed to click details toggle: %v", err)
	}
	tt.Frame()
	time.Sleep(20 * time.Millisecond)
	tt.Frame()

	if !app.DetailsOpen {
		t.Fatalf("expected DetailsOpen after click")
	}
	if _, ok := tt.Find("在文件管理器中打开"); !ok {
		t.Errorf("expected details popover rows to render when open")
	}
	// 旧实现的「添加项目脚本」「初始化 Git 仓库」是点不动的假入口，已删除。
	// 现在 Git 信息由真实状态区块提供；非 Git 目录下不渲染该区块。
	if _, ok := tt.Find("添加项目脚本"); ok {
		t.Errorf("placeholder row 添加项目脚本 must be removed")
	}
	if _, ok := tt.Find("初始化 Git 仓库"); ok {
		t.Errorf("placeholder row 初始化 Git 仓库 must be removed")
	}
}

// TestDetailsPopoverSingleBorder 回归：详情浮层只能有一层描边。
//
// 旧实现用 overlay.Popover（自带 12px 内边距 + 圆角 + Elevate 描边），
// 又在内容里套了一层 Border + Elevate，视觉上出现双层边框和双层阴影。
// 现在改用 ui.PopoverBase，表面由调用方独占一份。
//
// 判据：在面板内边距处横向扫描，亮度的跃变只应出现两组（左描边、右描边）；
// 双层边框会产生四组。扫描线取第一行菜单项上方 6px 的纯内边距区域，避开文字。
func TestDetailsPopoverSingleBorder(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Toggle thread details"); err != nil {
		t.Fatalf("failed to click details toggle: %v", err)
	}
	tt.Frame()
	tt.Frame()

	row, ok := tt.Find("在文件管理器中打开")
	if !ok {
		t.Fatal("details popover rows not rendered")
	}
	img := tt.Image()
	if img == nil {
		t.Skip("no headless image")
	}

	y := int(row.Y) - 8 // 行上方的内边距，这一带只有面板底色与描边
	if y < 1 || y >= img.Bounds().Dy() {
		t.Skip("scan line outside image")
	}
	lum := func(x int) int {
		c := img.RGBAAt(x, y)
		return (int(c.R) + int(c.G) + int(c.B)) / 3
	}

	// 横向扫过弹窗左右各 120px：面板外的背景是平的，只有面板左右各一条 1px
	// 描边会造成亮度跃变。双层边框会在每侧产生两条，总数变成 4。
	// 扫描窗口按触发按钮定位：面板宽 300、右缘与按钮右缘对齐（见 detailsToggle）。
	// 不扫全窗口宽度——侧栏分隔线等其它 1px 线也会被计入。
	trigger, ok := tt.Find("Toggle thread details")
	if !ok {
		t.Fatal("details trigger not found")
	}
	start := int(trigger.X) - 400
	end := int(trigger.X) + 32
	if start < 1 {
		start = 1
	}
	if end >= img.Bounds().Dx() {
		end = img.Bounds().Dx() - 1
	}
	var edges []int
	prev := lum(start)
	for x := start + 1; x <= end; x++ {
		v := lum(x)
		delta := v - prev
		if delta < 0 {
			delta = -delta
		}
		// 噪声地板压掉抗锯齿与阴影渐变，只认真正的描边跃变。
		if delta >= 10 {
			edges = append(edges, x)
		}
		prev = v
	}
	// 把相距很近的跃变合并成一条边（描边描在子像素上会跨两列）。
	var groups int
	last := -10
	for _, x := range edges {
		if x-last > 3 {
			groups++
		}
		last = x
	}

	if groups != 2 {
		t.Fatalf("details popover shows %d border edges across the window (positions %v), want exactly 2 (single border)", groups, edges)
	}
}

// TestTopBarSingleRowLayout 验证顶栏是单行通栏：标题栏与 Header 合并后
// 品牌区与会话标题处于同一水平带，且品牌区宽度与侧栏宽度一致。
func TestTopBarSingleRowLayout(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SidebarOpen = true
	app.SidebarWidth = SidebarDefaultWidth

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	brand, ok := tt.Find("Toggle sidebar")
	if !ok {
		t.Fatalf("expected sidebar toggle in top bar")
	}
	title, ok := tt.Find("新任务")
	if !ok {
		t.Fatalf("expected session title in top bar")
	}
	if brand.Y != title.Y && absF32(brand.Y-title.Y) > 8 {
		t.Errorf("brand and title should share one row: brand.y=%v title.y=%v", brand.Y, title.Y)
	}
	if brand.Y > HeaderHeight {
		t.Errorf("brand controls must sit inside the 48px top bar, got y=%v", brand.Y)
	}

	winBtn, ok := tt.Find("Close window")
	if !ok {
		t.Fatalf("expected close button in top bar")
	}
	if winBtn.Y > HeaderHeight {
		t.Errorf("window controls must sit inside the top bar, got y=%v", winBtn.Y)
	}
	if winBtn.X < 900 {
		t.Errorf("window controls must be at the right edge, got x=%v", winBtn.X)
	}
}

func absF32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// TestTopBarSnapshot 导出顶栏三种状态的快照，便于人工核对视觉。
func TestTopBarSnapshot(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	// 1. 线程详情浮层展开
	app.DetailsOpen = true
	ttDetails := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttDetails.Frame()
	time.Sleep(30 * time.Millisecond)
	ttDetails.Frame()
	if img := ttDetails.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_topbar_details.png")
		savePNG(t, p, img)
		t.Logf("✨ Top bar details snapshot: %s", p)
	}
	app.DetailsOpen = false

	// 2. 底部终端抽屉展开
	app.TerminalDrawerOpen = true
	ttTerm := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttTerm.Frame()
	time.Sleep(30 * time.Millisecond)
	ttTerm.Frame()
	if img := ttTerm.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_topbar_terminal.png")
		savePNG(t, p, img)
		t.Logf("✨ Top bar terminal drawer snapshot: %s", p)
	}
	app.TerminalDrawerOpen = false

	// 3. 右侧面板启动页（ZCode「打开一个视面」清单）
	app.SidePaneOpen = true
	app.SidePaneTabs = nil
	app.ActiveSidePaneTabID = ""
	ttSurface := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	ttSurface.Frame()
	time.Sleep(30 * time.Millisecond)
	ttSurface.Frame()
	if img := ttSurface.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_sidepane_surface.png")
		savePNG(t, p, img)
		t.Logf("✨ Side pane surface snapshot: %s", p)
	}
}

// TestTopBarDetailsPopoverStaysOpenUntilToggle 回归：详情浮层不再点外部收起。
//
// 用户要求：展开后只有再次点击顶栏同一个开关按钮才收起，点击别处面板一直展示。
func TestTopBarDetailsPopoverStaysOpenUntilToggle(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if err := tt.Click("Toggle thread details"); err != nil {
		t.Fatalf("failed to open details: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !app.DetailsOpen {
		t.Fatalf("expected DetailsOpen after click")
	}

	// 点面板之外的其它按钮：面板必须保持展开，且仍正常展示内容。
	if err := tt.Click("Toggle sidebar"); err != nil {
		t.Fatalf("failed to click outside the panel: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !app.DetailsOpen {
		t.Fatalf("details must stay open after clicking outside")
	}
	if _, ok := tt.Find("在文件管理器中打开"); !ok {
		t.Errorf("details rows must still render after an outside click")
	}

	// 再点同一个开关按钮才收起。
	if err := tt.Click("Toggle thread details"); err != nil {
		t.Fatalf("failed to toggle details closed: %v", err)
	}
	tt.Frame()
	if app.DetailsOpen {
		t.Errorf("expected DetailsOpen=false after the second toggle click")
	}
	if _, ok := tt.Find("在文件管理器中打开"); ok {
		t.Errorf("details rows must not render after closing")
	}
}

// TestDetailsAutoExpandOnTodoWrite 验证对话创建待办时自动展开详情浮层：
//   - 当前会话出现 TodoWrite 待办列表 → 自动展开；
//   - 用户手动收起后，同一轮里的后续 TodoWrite 更新不再强行弹出；
//   - 新的一轮开始时重新允许自动展开；
//   - 后台会话的待办不会打扰当前界面。
func TestDetailsAutoExpandOnTodoWrite(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	msg := &ChatMessageItem{ID: 1, Role: "assistant"}
	app.Messages = []*ChatMessageItem{msg}
	app.mu.Lock()
	app.activeAssistMsg = msg
	app.mu.Unlock()

	todoInput := `{"todos":[{"content":"实现自动展开","status":"in_progress"}]}`
	app.AppendToolStart("call_todo_1", "TodoWrite", todoInput)
	if !app.DetailsOpen {
		t.Fatalf("expected details to auto-open when TodoWrite creates todos")
	}

	// 用户点开关手动收起：本轮内不再自动弹出。
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Toggle thread details"); err != nil {
		t.Fatalf("failed to close details: %v", err)
	}
	tt.Frame()
	if app.DetailsOpen {
		t.Fatalf("expected details closed after toggle click")
	}
	if !app.DetailsAutoSuppressed {
		t.Fatalf("manual dismissal must suppress auto-expand for the turn")
	}
	app.AppendToolStart("call_todo_2", "TodoWrite", `{"todos":[{"content":"实现自动展开","status":"completed"}]}`)
	if app.DetailsOpen {
		t.Fatalf("details must stay closed after manual dismissal within the same turn")
	}

	// 后台会话的待办不属于当前展示会话：不自动展开。
	app.CurrentSession = &session.Session{ID: "sess_current"}
	backgroundMsg := &ChatMessageItem{ID: 99, Role: "assistant"}
	app.mu.Lock()
	app.setActiveAssistLocked("sess_other", backgroundMsg)
	app.mu.Unlock()
	app.AppendToolStartFor("sess_other", "call_todo_bg", "TodoWrite", todoInput)
	if app.DetailsOpen {
		t.Fatalf("background session todos must not auto-open the panel")
	}

	// 新的一轮开始：抑制解除，下一次创建待办重新自动展开。
	app.onSubmissionStarted("", agentservice.Submission{ClientRef: "ref_new_turn"})
	if app.DetailsAutoSuppressed {
		t.Fatalf("a new turn must re-arm auto-expand")
	}
	app.AppendToolStart("call_todo_3", "TodoWrite", `{"todos":[{"content":"新任务","status":"pending"}]}`)
	if !app.DetailsOpen {
		t.Fatalf("expected details to auto-open again in the new turn")
	}
}

// TestDetailsBranchMenuInsideOverlay 回归：详情浮层改成常驻 Overlay 后，
// 面板内「分支」行的子菜单（PopoverBase 嵌套）仍然能正常锚定并展开。
func TestDetailsBranchMenuInsideOverlay(t *testing.T) {
	repo := t.TempDir()
	gitDir := filepath.Join(repo, ".git")
	if err := os.MkdirAll(filepath.Join(gitDir, "refs", "heads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/feature/demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "refs", "heads", "main"), []byte("abcdef0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.DraftWorkspacePath = repo
	app.DetailsOpen = true

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	row, ok := tt.Find("feature/demo")
	if !ok {
		t.Fatalf("expected branch row in details panel")
	}
	tt.ClickAt(row.X+8, row.Y+8)
	tt.Frame()
	tt.Frame()
	if !app.BranchMenuOpen {
		t.Fatalf("expected branch sub menu to open from inside the overlay panel")
	}
	if _, ok := tt.Find("切换分支"); !ok {
		t.Errorf("expected branch sub menu content to render")
	}
}

// TestTopBarDetailsTodoSection 验证任务详情浮层在对话调用 TodoWrite 后正确展示已完成和未完成任务及进度。
func TestTopBarDetailsTodoSection(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 1. 无待办任务时，详情浮层中不应展示待办事项分区
	if err := tt.Click("Toggle thread details"); err != nil {
		t.Fatalf("failed to click details toggle: %v", err)
	}
	tt.Frame()
	time.Sleep(20 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.Find("待办事项"); ok {
		t.Errorf("expected no todo section when there are no todos")
	}

	// 2. 模拟对话中调用 TodoWrite
	app.Messages = []*ChatMessageItem{
		{
			ID:   1,
			Role: "assistant",
			Parts: []MessagePart{
				{
					Kind: PartTool,
					Tool: &ToolDisplayItem{
						ToolName: "TodoWrite",
						Input:    `{"todos":[{"content":"接入任务详情待办分区","status":"completed"},{"content":"执行单测与回归验证","status":"in_progress"},{"content":"交付用户确认","status":"pending"}]}`,
					},
				},
			},
		},
	}

	todos := app.CurrentTodos()
	if len(todos) != 3 {
		t.Fatalf("expected 3 parsed todos, got %d", len(todos))
	}
	if todos[0].Status != "completed" || todos[1].Status != "in_progress" || todos[2].Status != "pending" {
		t.Fatalf("unexpected todo status: %+v", todos)
	}

	tt.Frame()
	time.Sleep(20 * time.Millisecond)
	tt.Frame()

	// 3. 验证浮层已打通展示
	if _, ok := tt.Find("待办事项"); !ok {
		t.Errorf("expected '待办事项' section header to be rendered")
	}
	if _, ok := tt.Find("1/3"); !ok {
		t.Errorf("expected progress ratio '1/3' to be rendered")
	}
	for _, expectedText := range []string{"接入任务详情待办分区", "执行单测与回归验证", "交付用户确认"} {
		if _, ok := tt.Find(expectedText); !ok {
			t.Errorf("expected todo item %q to be rendered", expectedText)
		}
	}

	// 4. 更新待办为全量完成
	app.Messages = append(app.Messages, &ChatMessageItem{
		ID:   2,
		Role: "assistant",
		Tools: []*ToolDisplayItem{
			{
				ToolName: "builtin:TodoWrite",
				Input:    `{"todos":[{"content":"接入任务详情待办分区","status":"completed"},{"content":"执行单测与回归验证","status":"completed"}]}`,
			},
		},
	})
	tt.Frame()
	time.Sleep(20 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.Find("2/2"); !ok {
		t.Errorf("expected progress ratio '2/2' to be rendered when all completed")
	}
}
