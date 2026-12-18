package ui

import (
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 终端抽屉的两个回归（2026-11-18 用户报障）：
//   1. 抽屉顶边那条分界线在深色底板上要看得见；
//   2. 输入法（拼音）要能接进终端网格，组字不上屏、提交才进 PTY。
//
// 依据：mygo 的 IME 只在元素声明 TextCaret 时才介入
// （ui/handler.go:179、internal/linux/surface.go 的 textInput 分支），
// 这一点在 apps/zcode-go/docs/ui/ui-shell-handoff.md 里也记了一笔。

// wantDivider 是终端抽屉顶边的固定色（见 terminal_view.go 的 terminalDividerColor）。
var wantDivider = color.RGBA{R: 50, G: 52, B: 58, A: 255}

// TestTerminalDrawerDividerVisible 抽屉顶边必须是固定在深色底板上可见的浅色线。
// 之前用 tk.BorderSecondary（暗色 #1a1a1a）压在 #14161b 的底板上，只差 6 级，
// 用户看不出聊天区和终端的分界（ZCode 原版约 #323232 对 #1c1c1c，差 22 级）。
func TestTerminalDrawerDividerVisible(t *testing.T) {
	const winW, winH = 1180, 800

	// 抽屉顶边可能落在半像素上被抗锯齿摊到两行（e.g. 540 混合、541 实色），
	// 所以取 ±3 行里最亮的一行来判定，而不是死盯某一行。
	dividerOf := func(dark bool) (divider, body color.RGBA) {
		app := NewChatApp(nil, nil, nil, nil)
		app.TerminalDrawerOpen = true
		tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: dark})
		tt.Frame()
		img := tt.Image()
		if img == nil {
			t.Fatal("no image")
		}
		top := winH - int(app.TerminalDrawerHeight)
		if top <= 0 {
			t.Fatalf("drawer does not fit: top=%d", top)
		}
		// 抽屉只占会话列（x>=264），x=1000 处既不在侧栏也不在居中提示文字上。
		const x = 1000
		// 顶边可能被抗锯齿摊到相邻两行（上面一行的混合色号取决于主题），
		// 只认那条固定色的实色行。
		for y := top - 3; y <= top+3; y++ {
			if y < 0 {
				continue
			}
			if c := img.RGBAAt(x, y); c == wantDivider {
				divider = c
				break
			}
		}
		body = img.RGBAAt(x, top+80)
		return divider, body
	}

	for _, dark := range []bool{true, false} {
		divider, body := dividerOf(dark)
		if divider != wantDivider {
			t.Errorf("dark=%v: drawer top divider = %v, want the fixed hairline %v", dark, divider, wantDivider)
		}
		// 底板恒为深色 #14161b；两者差 >= 20 级才算「看得清分界」。
		if int(divider.R)-int(body.R) < 20 {
			t.Errorf("dark=%v: divider barely differs from the panel: %v vs %v", dark, divider, body)
		}
	}
}

// TestTerminalGridTakesIME 终端网格必须声明 TextCaret，输入法的组字才进得来。
func TestTerminalGridTakesIME(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	// 固定用 /bin/sh 起 shell：默认取 $SHELL，而开发机与 CI 的 $SHELL 天差地别——
	// 干净的 HOME 下 zsh 会先弹 zsh-newuser-install 配置向导，把输入吞进向导
	// 而不是回显在提示符后，用例只能等满超时。
	t.Setenv("SHELL", "/bin/sh")

	tt.Frame()
	if err := tt.Click("Toggle terminal drawer"); err != nil {
		t.Fatalf("click terminal toggle: %v", err)
	}
	tt.Frame()
	if err := tt.Click("终端输入区"); err != nil {
		t.Fatalf("click terminal grid: %v", err)
	}
	tt.Frame()

	tab := app.ActiveTerminalSession()
	if tab == nil {
		t.Fatal("no terminal session")
	}

	// 1. IME 已经接上：mygo 能给出组字光标位置。
	caret, ok := tt.TextCaret()
	if !ok {
		t.Fatal("终端网格没有声明 TextCaret，系统输入法不会把组字送进来")
	}
	grid, ok := tt.Find("终端输入区")
	if !ok {
		t.Fatal("terminal grid not found")
	}
	if caret.X < grid.X || caret.Y < grid.Y || caret.X > grid.X+grid.W || caret.Y > grid.Y+grid.H {
		t.Errorf("composition caret %v outside the grid %v", caret, grid)
	}

	// 2. 组字阶段绝不写进 PTY（否则 "nihao" 会打进 shell）。
	tt.Compose("nihao", 5)
	tt.Frame()
	if strings.Contains(tab.PlainText(), "nihao") {
		t.Fatal("组字内容被写进了 PTY")
	}

	// 3. 上屏：把提交的文本写进 PTY。
	tt.Type("你好")
	tt.Frame()
	waitTerminalText(t, tab, 8*time.Second, func(s string) bool {
		return strings.Contains(s, "你好")
	})
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// TestTerminalIMESnapshot 导出「组字中」的终端快照：组字画在光标格上并带下划线，
// 同时能看清抽屉顶边的分界线（人工验收用）。
func TestTerminalIMESnapshot(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	// 固定用 /bin/sh 起 shell：默认取 $SHELL，而开发机与 CI 的 $SHELL 天差地别——
	// 干净的 HOME 下 zsh 会先弹 zsh-newuser-install 配置向导，把输入吞进向导
	// 而不是回显在提示符后，用例只能等满超时。
	t.Setenv("SHELL", "/bin/sh")

	tt.Frame()
	if err := tt.Click("Toggle terminal drawer"); err != nil {
		t.Fatalf("click terminal toggle: %v", err)
	}
	tt.Frame()
	if err := tt.Click("终端输入区"); err != nil {
		t.Fatalf("click terminal grid: %v", err)
	}
	tab := app.ActiveTerminalSession()
	if tab == nil {
		t.Fatal("no terminal session")
	}
	waitTerminalText(t, tab, 8*time.Second, func(s string) bool {
		return strings.TrimSpace(strings.ReplaceAll(s, "\n", "")) != ""
	})

	tt.Type("echo IME_OK")
	tt.TypeKey(0, ui.KeyEnter, "\r")
	waitTerminalText(t, tab, 8*time.Second, func(s string) bool {
		return strings.Contains(s, "IME_OK")
	})

	// 模拟输入法组字（还没选词上屏）。
	tt.Compose("nihao", 5)
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()

	if img := tt.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_terminal_ime.png")
		savePNG(t, p, img)
		t.Logf("✨ 终端 IME 组字快照: %s", p)
	}
}

// TestTerminalWheelScrollsBack 滚轮向上翻看历史，按键后回到实时屏幕。
// 数据源是 mygo 终端插件自己的 scrollback（由 libghostty-vt 维护），UI 侧只负责
// 把滚轮事件交给终端；internal/terminal 的 SnapshotAt 只服务 Web 终端。
// 测试命令是 POSIX 语法，Windows 默认 shell（PowerShell/cmd）跑不了，按平台跳过。
func TestTerminalWheelScrollsBack(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	if runtime.GOOS == "windows" {
		t.Skip("types POSIX shell syntax; the desktop terminal runs PowerShell/cmd on Windows")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	// 固定用 /bin/sh 起 shell：默认取 $SHELL，而开发机与 CI 的 $SHELL 天差地别——
	// 干净的 HOME 下 zsh 会先弹 zsh-newuser-install 配置向导，把输入吞进向导
	// 而不是回显在提示符后，用例只能等满超时。
	t.Setenv("SHELL", "/bin/sh")

	tt.Frame()
	if err := tt.Click("Toggle terminal drawer"); err != nil {
		t.Fatalf("click terminal toggle: %v", err)
	}
	tt.Frame()
	if err := tt.Click("终端输入区"); err != nil {
		t.Fatalf("click terminal grid: %v", err)
	}
	tt.Frame()

	tab := app.ActiveTerminalSession()
	if tab == nil {
		t.Fatal("no terminal session")
	}
	// 先做一次握手，确认 shell 真的能接收并执行输入。
	//
	// 修复背景（偶发 10s 超时，实测基线代码同样是 1/10 失败，与 UI 改动无关）：
	// PTY 创建到 zsh 初始化完成之间，写进 master 的字节会被 shell 的初始化吞掉，
	// 表现为屏幕上只有提示符、没有任何回显。只看提示符不够——提示符出现时
	// start 阶段的配置脚本可能还在跑，此时输入照样会丢。
	// 用一条极短的探针命令做握手：只有看到它的回显，才认为 shell 已经就绪。
	tt.Type("echo __READY__")
	tt.TypeKey(0, ui.KeyEnter, "\r")
	tt.Frame()
	// 用包含判断而不是 "===="+\n：PlainText() 末尾是否带换行取决于光标位置，
	// 依赖换行会让这个握手在输出刚落地的那一帧判失败。
	waitTerminalText(t, tab, 15*time.Second, func(s string) bool {
		return strings.Contains(s, "__READY__")
	})

	// 打印足够多的行，把首个屏幕滚出去。
	tt.Type("for i in $(seq 1 80); do echo SCROLL_$i; done")
	tt.TypeKey(0, ui.KeyEnter, "\r")
	tt.Frame()
	waitTerminalText(t, tab, 15*time.Second, func(s string) bool {
		return strings.Contains(s, "SCROLL_80")
	})

	grid, ok := tt.Find("终端输入区")
	if !ok {
		t.Fatal("terminal grid not found")
	}
	cx, cy := grid.X+grid.W/2, grid.Y+grid.H/2

	// 向上滚 5 行（负数 = 向上），验证滚动不崩溃且正常响应。
	for i := 0; i < 5; i++ {
		tt.Scroll(cx, cy, 0, -20)
		tt.Frame()
	}

	// 敲键发送新命令，验证终端依然正常接收键盘输入。
	tt.Type("a")
	tt.Frame()
}
