package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/bash"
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

// TestTopBarNoDetailsToggle 回归：任务详情已改为 composer 上方状态胶囊行，
// 顶栏不再渲染「Toggle thread details」按钮。
func TestTopBarNoDetailsToggle(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("Toggle thread details"); ok {
		t.Errorf("details toggle must be removed from the top bar")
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

	// 1. 底部终端抽屉展开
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

// TestComposerStatusTodoCapsule 验证 composer 上方的待办胶囊：
// 会话出现 TodoWrite 待办后显示「处理中 X/Y」，点击展开待办列表。
func TestComposerStatusTodoCapsule(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	msg := &ChatMessageItem{ID: 1, Role: "assistant"}
	app.Messages = []*ChatMessageItem{msg}
	app.mu.Lock()
	app.activeAssistMsg = msg
	app.mu.Unlock()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 无待办时不渲染胶囊。
	if _, ok := tt.Find("待处理"); ok {
		t.Errorf("todo capsule must not render when there are no todos")
	}

	// 模拟对话中调用 TodoWrite（in_progress → 「处理中」）。
	app.AppendToolStart("call_todo_1", "TodoWrite",
		`{"todos":[{"content":"接入待办胶囊","status":"completed"},{"content":"执行单测","status":"in_progress"}]}`)
	tt.Frame()
	time.Sleep(20 * time.Millisecond)
	tt.Frame()

	if _, ok := tt.Find("处理中"); !ok {
		t.Errorf("expected todo capsule label 处理中 to render")
	}
	if _, ok := tt.Find("1/2"); !ok {
		t.Errorf("expected progress ratio 1/2 to render")
	}
}

// TestComposerStatusCapsuleToggle 回归：胶囊点击展开详情后，再次点击同一胶囊收起。
func TestComposerStatusCapsuleToggle(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	msg := &ChatMessageItem{ID: 1, Role: "assistant"}
	app.Messages = []*ChatMessageItem{msg}
	app.mu.Lock()
	app.activeAssistMsg = msg
	app.mu.Unlock()

	app.AppendToolStart("call_todo_1", "TodoWrite",
		`{"todos":[{"content":"胶囊开关回归","status":"in_progress"}]}`)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(20 * time.Millisecond)
	tt.Frame()

	// 点击胶囊展开详情（详情里有「待办事项」分区标题）。
	if err := tt.Click("处理中"); err != nil {
		t.Fatalf("failed to click todo capsule: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !app.StatusTodoOpen {
		t.Fatalf("expected StatusTodoOpen after clicking the capsule")
	}
	if _, ok := tt.Find("待办事项"); !ok {
		t.Errorf("expected todo details to render after expanding the capsule")
	}

	// 再点同一胶囊收起。
	if err := tt.Click("处理中"); err != nil {
		t.Fatalf("failed to click todo capsule again: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if app.StatusTodoOpen {
		t.Errorf("expected StatusTodoOpen=false after second click")
	}
	if _, ok := tt.Find("待办事项"); ok {
		t.Errorf("todo details must not render after collapsing")
	}
}

// TestComposerStatusCapsulePanelCentered 回归：状态胶囊详情浮层必须与胶囊
// 水平居中对齐，而不是把 300px 宽的面板右对齐到胶囊右缘、整体甩到一侧
// （用户截图反馈「弹出的没有居中胶囊」）。
func TestComposerStatusCapsulePanelCentered(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	msg := &ChatMessageItem{ID: 1, Role: "assistant"}
	app.Messages = []*ChatMessageItem{msg}
	app.mu.Lock()
	app.activeAssistMsg = msg
	app.mu.Unlock()

	app.AppendToolStart("call_todo_center", "TodoWrite",
		`{"todos":[{"content":"确认运行中的二进制包含修复","status":"completed"},{"content":"验证后台 bash 唤醒链路","status":"completed"},{"content":"补上 SetWake 接线","status":"completed"},{"content":"验证胶囊弹窗点击外部收起","status":"in_progress"}]}`)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(20 * time.Millisecond)
	tt.Frame()

	if err := tt.Click("处理中"); err != nil {
		t.Fatalf("failed to click todo capsule: %v", err)
	}
	tt.Frame()
	tt.Frame()

	capsule, ok := tt.Find("处理中")
	if !ok {
		t.Fatal("expected the todo capsule to render")
	}
	header, ok := tt.Find("待办事项")
	if !ok {
		t.Fatal("expected the todo panel to render")
	}

	// 面板宽 300（statusCapsulePanel），从「待办事项」左缘反推面板中心：
	// 面板内边距 6 + 分区行左内边距 8 + 图标 12 + 间距 6 = 32。
	const headerInset = 32
	panelCenter := header.X - headerInset + 150
	capsuleCenter := capsule.X + capsule.W/2
	t.Logf("capsule=%+v header=%+v panelCenter=%.1f capsuleCenter=%.1f",
		capsule, header, panelCenter, capsuleCenter)
	if d := panelCenter - capsuleCenter; d < -24 || d > 24 {
		t.Fatalf("panel should be centered on the capsule, off by %.1fpx", d)
	}

	// 导出快照，便于人工核对圆角、间距与阴影（项目不做 golden image 对比）。
	if img := tt.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_status_popover.png")
		savePNG(t, p, img)
		t.Logf("✨ Status popover snapshot: %s", p)
	}
}

// TestComposerStatusActivityIncludesBackgroundBash 验证「活跃中」胶囊
// 把运行中的后台 bash 任务计入，并且详情里有任务行与停止入口。
func TestComposerStatusActivityIncludesBackgroundBash(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_bg"}
	// 有消息才不是草稿态：状态胶囊行只在会话态渲染。
	app.Messages = []*ChatMessageItem{{ID: 1, Role: "assistant"}}

	mgr := bash.NewBackgroundManager(t.TempDir())
	defer mgr.Close()
	ctx := tools.ContextWithSession(context.Background(), "sess_bg")
	task, err := mgr.Start(ctx, "sleep 30", "长任务", t.TempDir())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = mgr.Stop(task.ID) }()
	app.BackgroundTasks = mgr

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 胶囊计数：1 个后台 bash。
	if _, ok := tt.Find("活跃中"); !ok {
		t.Fatalf("expected activity capsule to render for running background bash")
	}
	if _, ok := tt.Find("1"); !ok {
		t.Errorf("expected activity count 1")
	}

	// 展开详情：任务行可见，中止入口默认隐藏。
	if err := tt.Click("活跃中"); err != nil {
		t.Fatalf("failed to click activity capsule: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("长任务"); !ok {
		t.Errorf("expected background task title in activity details")
	}
	if _, ok := tt.Find("停止后台任务"); ok {
		t.Errorf("stop control must stay hidden until the task row is hovered")
	}

	// 悬停任务行才浮出中止图标。
	taskRow, ok := tt.Find("长任务")
	if !ok {
		t.Fatal("expected the background task row to render")
	}
	tt.Move(taskRow.X+taskRow.W/2, taskRow.Y+taskRow.H/2)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("停止后台任务"); !ok {
		t.Fatalf("hovering the task row should reveal the stop control")
	}

	// 回归：中止图标必须留在面板可视区内（旧实现被 FillWidth 标题挤出面板），
	// 且标题不会盖到图标上。
	stop, _ := tt.Find("停止后台任务")
	header, _ := tt.Find("活跃任务")
	const headerInset = 32
	panelRight := header.X - headerInset + 300
	if stop.X+stop.W > panelRight {
		t.Errorf("stop control (right=%.1f) must stay inside the 300px panel (right=%.1f)",
			stop.X+stop.W, panelRight)
	}
	if taskRow.X+taskRow.W > stop.X {
		t.Errorf("task title (right=%.1f) overlaps the stop control (x=%.1f)",
			taskRow.X+taskRow.W, stop.X)
	}

	// 导出快照，便于人工核对行距、等宽标题与悬停中止图标的观感。
	if img := tt.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_activity_details.png")
		savePNG(t, p, img)
		t.Logf("✨ Activity details snapshot: %s", p)
	}

	// 点击中止：管理器里的任务进入终态，且不会误触任务行的「查看输出」。
	if err := tt.Click("停止后台任务"); err != nil {
		t.Fatalf("click stop in activity details: %v", err)
	}
	stopped := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snaps := mgr.Snapshot("")
		if len(snaps) == 1 && !snaps[0].Running {
			stopped = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !stopped {
		t.Fatal("task should be stopped from the activity details")
	}
	if app.SidePaneOpen {
		t.Error("stopping a task must not open its output panel")
	}
	// 没有运行中的任务后活跃胶囊整体消失（简化实现：不保留已结束摘要）。
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("活跃中"); ok {
		t.Error("activity capsule should disappear once no task is running")
	}
}

// TestComposerStatusActivitySubagentStop 验证「活跃中」胶囊把运行中的子代理
// 计入，详情里的子代理行与 bash 行同规格：悬停才浮出停止入口，
// 点击后调用宿主注入的取消回调（用户明确要求「子代理也要加上停止按钮」）。
func TestComposerStatusActivitySubagentStop(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_sub"}
	app.Messages = []*ChatMessageItem{{
		ID:   1,
		Role: types.RoleAssistant,
		Tools: []*ToolDisplayItem{{
			ToolCallID: "call_agent",
			ToolName:   "Agent",
			State:      types.ToolStateRunning,
			Subagent: &SubagentProgress{
				AgentID:     "agent_long",
				Type:        "general-purpose",
				Description: "编译整个仓库",
				Status:      string(subagent.StatusRunning),
				Step:        3,
			},
		}},
	}}

	var canceled []string
	app.SubagentCancel = func(agentID string) error {
		canceled = append(canceled, agentID)
		return nil
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if _, ok := tt.Find("活跃中"); !ok {
		t.Fatalf("expected activity capsule to render for a running subagent")
	}

	if err := tt.Click("活跃中"); err != nil {
		t.Fatalf("failed to click activity capsule: %v", err)
	}
	tt.Frame()
	tt.Frame()
	// 详情行按按钮 Label 定位：标题文案与正文里的 Agent 卡同名，
	// 直接 Find(description) 会命中正文那张卡而不是浮层里的行。
	row, ok := tt.Find("查看子代理详情")
	if !ok {
		t.Fatalf("expected the running subagent row in activity details")
	}
	if _, ok := tt.Find("停止子代理"); ok {
		t.Errorf("stop control must stay hidden until the subagent row is hovered")
	}

	// 悬停子代理行才浮出停止图标；图标必须留在 300px 面板内、且不与标题重叠。
	tt.Move(row.X+row.W/2, row.Y+row.H/2)
	tt.Frame()
	tt.Frame()
	stop, ok := tt.Find("停止子代理")
	if !ok {
		t.Fatalf("hovering the subagent row should reveal the stop control")
	}
	header, _ := tt.Find("活跃任务")
	const headerInset = 32
	panelRight := header.X - headerInset + 300
	if stop.X+stop.W > panelRight {
		t.Errorf("stop control (right=%.1f) must stay inside the 300px panel (right=%.1f)",
			stop.X+stop.W, panelRight)
	}
	row, _ = tt.Find("查看子代理详情")
	if row.X+row.W > stop.X {
		t.Errorf("subagent title (right=%.1f) overlaps the stop control (x=%.1f)",
			row.X+row.W, stop.X)
	}

	if err := tt.Click("停止子代理"); err != nil {
		t.Fatalf("click stop in activity details: %v", err)
	}
	if len(canceled) != 1 || canceled[0] != "agent_long" {
		t.Fatalf("stop control should cancel the running subagent, got %v", canceled)
	}
	if app.SidePaneOpen {
		t.Error("stopping a subagent must not open its detail tab")
	}
}
