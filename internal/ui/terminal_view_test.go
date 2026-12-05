package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
)

// TestTerminalKeySequence 覆盖按键到 VT 转义序列的映射（不依赖真实 shell）。
func TestTerminalKeySequence(t *testing.T) {
	cases := []struct {
		name string
		ev   ui.InputEvent
		want string
	}{
		{"enter", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyEnter}, "\r"},
		{"tab", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyTab}, "\t"},
		{"shift+tab", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyTab, Mods: ui.Shift}, "\x1b[Z"},
		{"backspace", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyBackspace}, "\x7f"},
		{"escape", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyEscape}, "\x1b"},
		{"up", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyUp}, "\x1b[A"},
		{"down", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyDown}, "\x1b[B"},
		{"right", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyRight}, "\x1b[C"},
		{"left", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyLeft}, "\x1b[D"},
		{"home", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyHome}, "\x1b[H"},
		{"end", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyEnd}, "\x1b[F"},
		{"delete", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyDelete}, "\x1b[3~"},
		{"ctrl+c", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyC, Mods: ui.Ctrl}, "\x03"},
		{"ctrl+d", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyD, Mods: ui.Ctrl}, "\x04"},
		{"ctrl+l", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyL, Mods: ui.Ctrl}, "\x0c"},
		{"plain letter", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyM}, ""},
	}
	for _, c := range cases {
		if got := terminalKeySequence(c.ev); got != c.want {
			t.Errorf("%s: terminalKeySequence = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestAnsiColorMapping 覆盖 16 色 / 256 色 / 真彩的换算。
func TestAnsiColorMapping(t *testing.T) {
	if got := ansiRGB(2); got != ansiPalette[2] {
		t.Errorf("ansiRGB(2) = %#x, want palette green %#x", got, ansiPalette[2])
	}
	// 196 是 256 色立方里的纯红 (255,0,0)
	if got := ansiRGB(196); got != 0xFF0000 {
		t.Errorf("ansiRGB(196) = %#x, want 0xff0000", got)
	}
	// 232 是灰阶起点
	if got := ansiRGB(232); got != 0x080808 {
		t.Errorf("ansiRGB(232) = %#x, want 0x080808", got)
	}
	// 真彩直通
	if got := ansiRGB(0x123456); got != 0x123456 {
		t.Errorf("ansiRGB(truecolor) = %#x, want 0x123456", got)
	}
}

// TestTerminalDrawerRunsRealShell 验证抽屉展开后跑的是一条真实 PTY 会话：
// 屏幕上要出现 shell 提示符，而不是一条写死的占位文案。
func TestTerminalDrawerRunsRealShell(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if err := tt.Click("Toggle terminal drawer"); err != nil {
		t.Fatalf("click terminal toggle: %v", err)
	}
	tt.Frame()

	tab := app.ActiveTerminalSession()
	if tab == nil || tab.Term == nil {
		t.Fatalf("expected a live terminal session")
	}

	prompt := waitTerminalText(t, tab, terminalTestTimeout, func(s string) bool {
		return strings.TrimSpace(strings.ReplaceAll(s, "\n", "")) != ""
	})
	if strings.Contains(prompt, "暂无命令输出") {
		t.Errorf("terminal must show a real shell prompt, not the old placeholder:\n%s", prompt)
	}

	// 头部要画出终端类型与标签
	tt.Frame()
	if _, ok := tt.Find("终端"); !ok {
		t.Errorf("expected terminal header label")
	}
	if _, ok := tt.Find("新建终端"); !ok {
		t.Errorf("expected new-terminal button")
	}
}

// TestTerminalTypingReachesShell 验证键盘输入真的送到了 shell：
// 点一下网格获得焦点，输入命令并回车，输出要出现在网格里。
func TestTerminalTypingReachesShell(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Toggle terminal drawer"); err != nil {
		t.Fatalf("click terminal toggle: %v", err)
	}
	tt.Frame()

	tab := app.ActiveTerminalSession()
	if tab == nil {
		t.Fatalf("no terminal session")
	}
	waitTerminalText(t, tab, terminalTestTimeout, func(s string) bool {
		return strings.TrimSpace(strings.ReplaceAll(s, "\n", "")) != ""
	})

	// 点击终端网格拿焦点
	if err := tt.Click("终端输入区"); err != nil {
		t.Fatalf("click terminal grid: %v", err)
	}
	tt.Frame()

	tt.Type("echo TERM_ECHO_OK")
	tt.TypeKey(0, ui.KeyEnter, "\r")
	tt.Frame()

	waitTerminalText(t, tab, terminalTestTimeout, func(s string) bool {
		return strings.Contains(s, "TERM_ECHO_OK")
	})
}

// TestTerminalTabsLifecycle 验证多标签：新建、重名编号、关闭后选相邻标签。
func TestTerminalTabsLifecycle(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	first := app.StartTerminalSession()
	if first == nil {
		t.Fatalf("failed to open first terminal")
	}
	second := app.StartTerminalSession()
	if second == nil {
		t.Fatalf("failed to open second terminal")
	}
	if len(app.Terminals) != 2 {
		t.Fatalf("expected 2 terminals, got %d", len(app.Terminals))
	}
	if first.Title == second.Title {
		t.Errorf("duplicate terminal titles should be numbered: %q vs %q", first.Title, second.Title)
	}
	if app.ActiveTerminalID != second.ID {
		t.Errorf("new terminal should become active")
	}

	app.StopTerminalSession(second.ID)
	if len(app.Terminals) != 1 {
		t.Fatalf("expected 1 terminal after close, got %d", len(app.Terminals))
	}
	if app.ActiveTerminalID != first.ID {
		t.Errorf("expected the remaining terminal to become active, got %q", app.ActiveTerminalID)
	}

	app.StopTerminalSession(first.ID)
	if len(app.Terminals) != 0 || app.ActiveTerminalID != "" {
		t.Errorf("closing the last terminal should leave none active")
	}
}

// TestSidePaneTerminalEntryStartsSession 验证右侧面板「终端」入口直接起会话。
func TestSidePaneTerminalEntryStartsSession(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	app.SidePaneOpen = true
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	if err := tt.Click("终端"); err != nil {
		t.Fatalf("click side pane terminal entry: %v", err)
	}
	tt.Frame()

	if !app.TerminalDrawerOpen {
		t.Errorf("expected drawer to open")
	}
	if app.ActiveTerminalSession() == nil {
		t.Errorf("expected a live terminal session from the side pane entry")
	}
}

// TestTerminalSnapshot 导出终端抽屉的真实渲染快照。
func TestTerminalSnapshot(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Toggle terminal drawer"); err != nil {
		t.Fatalf("click terminal toggle: %v", err)
	}
	tt.Frame()

	tab := app.ActiveTerminalSession()
	waitTerminalText(t, tab, terminalTestTimeout, func(s string) bool {
		return strings.TrimSpace(s) != ""
	})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()

	if img := tt.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_terminal_drawer.png")
		savePNG(t, p, img)
		t.Logf("✨ Terminal drawer snapshot: %s", p)
	}
}

// waitTerminalText 轮询终端屏幕文本直到满足条件或超时。
// terminalTestTimeout 是等待真实 shell 给出输出的上限。
//
// 终端启动的是用户的登录 shell，会 source ~/.zshrc 等启动文件；装了 oh-my-zsh、
// 版本管理器或大量插件的机器上，提示符出现要几秒。原先写死 8 秒，在本机
// zsh 配置下全量跑测试时会间歇性超时——而屏内容为空，看起来像"终端坏了"，
// 实际只是余量不够。放宽到 25 秒：正常机器仍在 1 秒内完成，慢环境不再误报。
const terminalTestTimeout = 25 * time.Second

func waitTerminalText(t *testing.T, tab *TerminalTab, timeout time.Duration, ok func(string) bool) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		last = tab.PlainText()
		if ok(last) {
			return last
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for terminal output; screen:\n%s", last)
	return last
}

// TestTerminalDrawerClosesWithLastTab 验证关掉最后一个终端后底部抽屉自动收起。
func TestTerminalDrawerClosesWithLastTab(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	tab := app.StartTerminalSession()
	app.TerminalDrawerOpen = true
	if tab == nil {
		t.Fatalf("failed to start terminal")
	}

	app.StopTerminalSession(tab.ID)
	if app.TerminalDrawerOpen {
		t.Errorf("closing the last terminal should collapse the drawer")
	}
}

// TestTerminalDrawerIsResizable 验证抽屉在可拖拽的 Split 里渲染：
// 分隔条存在，且抽屉渲染高度跟随 TerminalDrawerHeight。
func TestTerminalDrawerIsResizable(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	app.StartTerminalSession()
	app.TerminalDrawerOpen = true
	app.TerminalDrawerHeight = 320

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	rect, ok := tt.Find("终端输入区")
	if !ok {
		t.Fatalf("terminal grid not rendered")
	}
	// 抽屉底部应贴近窗口底部（800），高度约等于 TerminalDrawerHeight。
	bottom := rect.Y + rect.H
	if bottom < 780 {
		t.Errorf("terminal grid should reach the window bottom, bottom=%v", bottom)
	}
	if rect.H < 200 {
		t.Errorf("expected the drawer to be about 320px tall, grid height=%v", rect.H)
	}
}

// TestTerminalFocusOnOpen 验证抽屉打开后键盘焦点直接落在终端上：
// 不点网格直接输入，字符要进 shell，而不是被输入框抢走。
func TestTerminalFocusOnOpen(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Toggle terminal drawer"); err != nil {
		t.Fatalf("click toggle: %v", err)
	}
	tt.Frame()

	tab := app.ActiveTerminalSession()
	if tab == nil {
		t.Fatalf("no terminal session")
	}
	// 等提示符
	waitTerminalText(t, tab, terminalTestTimeout, func(s string) bool {
		return strings.TrimSpace(strings.ReplaceAll(s, "\n", "")) != ""
	})

	// 不点击网格，直接输入
	tt.Type("echo FOCUS_OK")
	tt.TypeKey(0, ui.KeyEnter, "\r")
	tt.Frame()

	waitTerminalText(t, tab, terminalTestTimeout, func(s string) bool {
		return strings.Contains(s, "FOCUS_OK")
	})

	if strings.Contains(app.Input, "FOCUS_OK") {
		t.Errorf("typed text leaked into the composer instead of the terminal: %q", app.Input)
	}
}

// TestTerminalDrawerDragResize 验证草稿态（无消息）往上拖时：
//   - 抽屉会长高，但顶边不会越过输入卡下沿（terminalDrawerCap）；
//   - 输入卡本身不动（抽屉是覆盖层，不参与布局）。
//
// 会话态（有消息）的「顶起输入框」行为见 TestTerminalDockPushesComposer。
func TestTerminalDrawerDragResize(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	app.StartTerminalSession()
	app.TerminalDrawerOpen = true
	app.TerminalDrawerHeight = 200

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	before := app.TerminalDrawerHeight
	beforeComposer := app.composerBottom

	bar, ok := tt.Find("Resize terminal")
	if !ok {
		t.Fatal("terminal resize bar not found")
	}
	// 从分隔条往上拖 120px，远超草稿态的封顶高度。
	tt.Press(bar.X+bar.W/2, bar.Y+2)
	tt.Move(bar.X+bar.W/2, bar.Y-58)
	tt.Move(bar.X+bar.W/2, bar.Y-118)
	tt.Release(bar.X+bar.W/2, bar.Y-118)
	tt.Frame()

	if app.TerminalDrawerHeight <= before {
		t.Errorf("dragging up should grow the drawer: before=%v after=%v", before, app.TerminalDrawerHeight)
	}
	// 输入框一个像素都不能动。
	if app.composerBottom != beforeComposer {
		t.Errorf("草稿态上拉不能移动输入框: before=%v after=%v", beforeComposer, app.composerBottom)
	}
	// 抽屉顶边（分隔条）必须落在输入卡下沿之下。
	bar2, ok := tt.Find("Resize terminal")
	if !ok {
		t.Fatal("terminal resize bar disappeared")
	}
	if bar2.Y < app.composerBottom {
		t.Errorf("抽屉顶边 %v 越过了输入卡下沿 %v", bar2.Y, app.composerBottom)
	}
}

// TestTerminalDockPushesComposer 会话态（有消息）：抽屉占位，往上拖会把
// 消息区与贴底的输入框一起顶上去。
func TestTerminalDockPushesComposer(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	app.StartTerminalSession()
	app.TerminalDrawerOpen = true
	app.TerminalDrawerHeight = 260
	app.Messages = []*ChatMessageItem{{
		ID:   1,
		Role: types.RoleAssistant,
		Text: "已经有一轮对话内容。",
		Done: true,
	}}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	before := app.TerminalDrawerHeight

	bar, ok := tt.Find("Resize terminal")
	if !ok {
		t.Fatal("terminal resize bar not found")
	}
	tt.Press(bar.X+bar.W/2, bar.Y+2)
	tt.Move(bar.X+bar.W/2, bar.Y-58)
	tt.Move(bar.X+bar.W/2, bar.Y-118)
	tt.Release(bar.X+bar.W/2, bar.Y-118)
	tt.Frame()

	if app.TerminalDrawerHeight < before+40 {
		t.Errorf("会话态上拉应把抽屉拉高: before=%v after=%v", before, app.TerminalDrawerHeight)
	}
	// 抽屉顶边跟着往上走（输入框在会话列底部，随之被顶上去）。
	bar2, _ := tt.Find("Resize terminal")
	if bar2.Y > bar.Y-40 {
		t.Errorf("抽屉顶边没有跟着拖拽上移: before=%v after=%v", bar.Y, bar2.Y)
	}
}
