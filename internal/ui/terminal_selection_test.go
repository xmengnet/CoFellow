package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/terminal"
)

// 终端选区/复制/粘贴的回归（2026-11-21 用户报障：终端只能输入，没有复制粘贴的
// 右键和快捷键）。语义见 docs/ui-shell-spec.md §17：
//   - 复制按流式语义拼文本（每行去尾空格，行间 \n）；
//   - 粘贴把换行归一为 \r（回车键发的就是 \r，保证复制→粘贴往返一致）；
//   - 右键菜单复制/粘贴/全选；Ctrl+Shift+C/V 在终端内消费。

// cellsOf 把字符串转成终端行的格子（默认样式）。
func cellsOf(s string) []terminal.Cell {
	out := make([]terminal.Cell, 0, len(s))
	for _, r := range s {
		out = append(out, terminal.Cell{Ch: r, Style: terminal.Style{DefaultFg: true, DefaultBg: true}})
	}
	return out
}

func rowsOf(ss ...string) [][]terminal.Cell {
	out := make([][]terminal.Cell, 0, len(ss))
	for _, s := range ss {
		out = append(out, cellsOf(s))
	}
	return out
}

// TestTerminalCopyStreamText 流式裁剪：首行从 fromX 到行尾、中间整行、
// 末行行首到 toX，每行去尾部空格，行间 \n。
func TestTerminalCopyStreamText(t *testing.T) {
	cases := []struct {
		name       string
		rows       [][]terminal.Cell
		fromX, toX int
		want       string
	}{
		{"单行精确范围", rowsOf("hello"), 1, 3, "ell"},
		{"单行去尾空格", rowsOf("hello     "), 0, 9, "hello"},
		{"单行超界夹取", rowsOf("end"), 0, 99, "end"},
		{
			"多行流式",
			rowsOf("aa  ", "middle   ", "  zz"),
			1, 3,
			// 首行从 x=1 到行尾、中间整行、末行行首到 x=3（含端点 4 格）。
			"a\nmiddle\n  zz",
		},
		{
			"空行保留",
			rowsOf("ab", "", "cd"),
			0, 1,
			"ab\n\ncd",
		},
		{
			"整屏末行只到 toX",
			rowsOf("0123456789", "0123456789"),
			2, 6,
			"23456789\n0123456",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := terminalStreamText(tc.rows, tc.fromX, tc.toX); got != tc.want {
				t.Errorf("terminalStreamText = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestTerminalPasteNewlines 粘贴文本的换行归一：\r\n 与 \n 都换成 \r，裸 \r 保留。
func TestTerminalPasteNewlines(t *testing.T) {
	cases := []struct{ in, want string }{
		{"a\nb", "a\rb"},
		{"a\r\nb", "a\rb"},
		{"a\r\n\nb", "a\r\rb"},
		{"plain text", "plain text"},
		{"keep\rcr", "keep\rcr"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := string(terminalPasteBytes(tc.in)); got != tc.want {
			t.Errorf("terminalPasteBytes(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestTerminalWordBounds 双击选词的边界：字母数字与路径符号为词，空白/标点断词。
func TestTerminalWordBounds(t *testing.T) {
	line := cellsOf("echo foo-bar/x 123")
	cases := []struct {
		x       int
		a, b    int
		comment string
	}{
		{0, 0, 3, "命令词 echo"},
		{5, 5, 13, "路径词 foo-bar/x"},
		{13, 5, 13, "词尾也算这个词"},
		{4, 4, 4, "空白退化为单格"},
		{15, 15, 17, "数字词 123"},
		{99, 99, 99, "越界退化为单格"},
	}
	for _, tc := range cases {
		a, b := terminalWordBounds(line, tc.x)
		if a != tc.a || b != tc.b {
			t.Errorf("%s: wordBounds(%d) = (%d,%d), want (%d,%d)", tc.comment, tc.x, a, b, tc.a, tc.b)
		}
	}
}

// TestTerminalSelNormalize 选区归一、contains 与历史截断重定基。
func TestTerminalSelNormalize(t *testing.T) {
	var s terminalSel
	if _, _, ok := s.normalized(); ok {
		t.Fatal("空选区不应报 ok")
	}
	if s.contains(terminalPos{x: 0, l: 0}) {
		t.Fatal("空选区不应包含任何点")
	}

	// 反向拖出的选区要归一。
	s = terminalSel{active: true, anchor: terminalPos{x: 8, l: 7}, caret: terminalPos{x: 3, l: 7}}
	from, to, ok := s.normalized()
	if !ok || from != (terminalPos{x: 3, l: 7}) || to != (terminalPos{x: 8, l: 7}) {
		t.Fatalf("同行反向归一 = %v..%v ok=%v", from, to, ok)
	}
	// 跨行反向同理。
	s.anchor, s.caret = terminalPos{x: 9, l: 10}, terminalPos{x: 1, l: 2}
	from, to, _ = s.normalized()
	if from != (terminalPos{x: 1, l: 2}) || to != (terminalPos{x: 9, l: 10}) {
		t.Fatalf("跨行反向归一 = %v..%v", from, to)
	}

	// contains：端点含、界外不含。
	if !s.contains(terminalPos{x: 1, l: 2}) || !s.contains(terminalPos{x: 5, l: 6}) || !s.contains(terminalPos{x: 9, l: 10}) {
		t.Error("端点/中间点都应在选区内")
	}
	if s.contains(terminalPos{x: 0, l: 2}) || s.contains(terminalPos{x: 10, l: 10}) || s.contains(terminalPos{x: 1, l: 1}) {
		t.Error("选区外的点不应被包含")
	}

	// 历史截断：Scrollback 从 100 缩到 80，两端整体前移 20。
	s = terminalSel{active: true, anchor: terminalPos{x: 9, l: 30}, caret: terminalPos{x: 5, l: 25}, hist: 100}
	from, to, ok = s.fromTo(80)
	if !ok || from != (terminalPos{x: 5, l: 5}) || to != (terminalPos{x: 9, l: 10}) {
		t.Errorf("截断重定基 = %v..%v ok=%v, want {5 5}..{9 10}", from, to, ok)
	}
	if s.hist != 80 {
		t.Errorf("重定基后 hist = %d, want 80", s.hist)
	}

	// 起点越过截断线：夹回第 0 行。
	s = terminalSel{active: true, anchor: terminalPos{x: 9, l: 30}, caret: terminalPos{x: 5, l: 5}, hist: 100}
	from, to, ok = s.fromTo(80)
	if !ok || from != (terminalPos{}) || to != (terminalPos{x: 9, l: 10}) {
		t.Errorf("起点夹取 = %v..%v ok=%v, want {0 0}..{9 10}", from, to, ok)
	}

	// 整体落在截断区：放弃选区。
	s = terminalSel{active: true, anchor: terminalPos{x: 1, l: 5}, caret: terminalPos{x: 9, l: 8}, hist: 100}
	if _, _, ok = s.fromTo(80); ok || s.active {
		t.Error("整体截断的选区应被放弃")
	}

	// 历史只增不减，增长不应平移。
	s = terminalSel{active: true, anchor: terminalPos{x: 0, l: 40}, caret: terminalPos{x: 5, l: 50}, hist: 100}
	from, to, ok = s.fromTo(120)
	if !ok || from.l != 40 || to.l != 50 {
		t.Errorf("增长后不应平移，实际 %v..%v", from, to)
	}
}

// TestTerminalSelPosAt 指针坐标到格子的换算与夹取。
func TestTerminalSelPosAt(t *testing.T) {
	g := terminalGeom{adv: 10, cellH: 20, cols: 80, rows: 24, baseL: 50}
	p := g.posAt(terminalPaddingX+3*10+2, terminalPaddingY+4*20+3)
	if p.x != 3 || p.l != 54 {
		t.Errorf("posAt = %+v, want {3 54}", p)
	}
	// 左/上越界夹到 0。
	p = g.posAt(0, 0)
	if p.x != 0 || p.l != 50 {
		t.Errorf("越界夹取 = %+v, want {0 50}", p)
	}
	// 右/下越界夹到 cols-1/rows-1。
	p = g.posAt(9999, 9999)
	if p.x != 79 || p.l != 50+23 {
		t.Errorf("越界夹取 = %+v, want {79 73}", p)
	}
}

// findTerminalMarker 返回快照里 marker 所在输出行（不含 echo 回显行）的行/列。
// 行尾可能有 shell 的 RPROMPT 噪声，用 Index 定位 marker 起始列即可。
func findTerminalMarker(tab *TerminalTab, marker string) (row, col int, ok bool) {
	snap := tab.Sess.Snapshot()
	for y, line := range snap.Lines {
		text := terminalRowText(line, 0, len(line)-1)
		if strings.Contains(text, "echo") {
			continue // 命令回显行
		}
		if idx := strings.Index(text, marker); idx >= 0 {
			return y, idx, true
		}
	}
	return 0, 0, false
}

// terminalTestReady 打开终端抽屉、聚焦网格并完成 shell 握手。
func terminalTestReady(t *testing.T, app *ChatApp, tt *ui.Tester) *TerminalTab {
	t.Helper()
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
	// 握手探针：PTY 创建到 zsh 就绪之间写入会被初始化吞掉，
	// 只有看到回显才认为 shell 能接收输入（同 TestTerminalWheelScrollsBack）。
	tt.Type("echo __READY__")
	tt.TypeKey(0, ui.KeyEnter, "\r")
	tt.Frame()
	waitTerminalText(t, tab, 15*time.Second, func(s string) bool {
		return strings.Contains(s, "__READY__")
	})
	return tab
}

// terminalTestPrint 让 shell 打印一行固定内容，等到输出行真正落地（而不是
// 命令回显就返回——Contains 会先命中敲进去的命令）。
func terminalTestPrint(t *testing.T, tab *TerminalTab, tt *ui.Tester, marker string) {
	t.Helper()
	tt.Type("echo " + marker)
	tt.TypeKey(0, ui.KeyEnter, "\r")
	tt.Frame()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, ok := findTerminalMarker(tab, marker); ok {
			// 输出落地后给一帧时间让 geom 跟上快照。
			tt.Frame()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%q 的输出行未出现", marker)
}

// terminalCellCenter 返回格子 (col, row) 中心的窗口坐标。
func terminalCellCenter(app *ChatApp, tt *ui.Tester, col, row int) (x, y float32) {
	grid, ok := tt.Find("终端输入区")
	if !ok {
		return 0, 0
	}
	adv := app.terminalAdv
	if adv <= 0 {
		adv = terminalFontSize * 0.6
	}
	cellH := terminalFontSize * terminalLineGap
	return grid.X + terminalPaddingX + (float32(col)+0.5)*adv,
		grid.Y + terminalPaddingY + (float32(row)+0.5)*cellH
}

// TestTerminalCopySelectionDrag 拖选出选区后 Ctrl+Shift+C，剪贴板 = 选区文本。
// 回归点：快捷键此前是「放行给应用」的死键，现在由终端自己消费。
func TestTerminalCopySelectionDrag(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})

	tab := terminalTestReady(t, app, tt)
	terminalTestPrint(t, tab, tt, "DRAGSEL_123")

	row, col, ok := findTerminalMarker(tab, "DRAGSEL_123")
	if !ok {
		t.Fatal("输出行未找到")
	}
	x1, y1 := terminalCellCenter(app, tt, col, row)
	x2, y2 := terminalCellCenter(app, tt, col+len("DRAGSEL_123")-1, row)
	tt.Press(x1, y1)
	tt.Move(x2, y2)
	tt.Release(x2, y2)
	tt.Frame()

	if !tab.sel.active {
		t.Fatal("拖选后应有选区")
	}
	tt.TypeKey(ui.Ctrl|ui.Shift, ui.KeyC, "")
	tt.Frame()
	if got := tt.Clipboard(); got != "DRAGSEL_123" {
		t.Errorf("剪贴板 = %q, want %q", got, "DRAGSEL_123")
	}
}

// TestTerminalSelWordAndLineClicks 双击选词、三击选行的范围正确。
func TestTerminalSelWordAndLineClicks(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})

	tab := terminalTestReady(t, app, tt)
	terminalTestPrint(t, tab, tt, "WORDSEL_77")

	row, col, ok := findTerminalMarker(tab, "WORDSEL_77")
	if !ok {
		t.Fatal("输出行未找到")
	}
	x, y := terminalCellCenter(app, tt, col+2, row)

	// 双击：整个词。
	tt.ClickAt(x, y)
	tt.ClickAt(x, y)
	tt.Frame()
	text, ok := tab.selectionText()
	if !ok || text != "WORDSEL_77" {
		t.Fatalf("双击选词 = %q ok=%v, want WORDSEL_77", text, ok)
	}

	// 三击：整行（从 0 到 cols-1）。
	tt.ClickAt(x, y)
	tt.ClickAt(x, y)
	tt.ClickAt(x, y)
	tt.Frame()
	from, to, ok := tab.sel.normalized()
	if !ok || from.x != 0 || to.x != tab.geom.cols-1 {
		t.Fatalf("三击选行范围 = %v..%v ok=%v, want 0..%d", from, to, ok, tab.geom.cols-1)
	}
	if text, _ := tab.selectionText(); !strings.Contains(text, "WORDSEL_77") {
		t.Errorf("整行复制文本 = %q, want 含 WORDSEL_77", text)
	}
}

// TestTerminalMenuCopyPaste 右键菜单链路：无选区时「复制」禁用；
// 「全选」→「复制」写入剪贴板；「粘贴」把文本送进 PTY（换行归一为 \r）。
func TestTerminalMenuCopyPaste(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})

	tab := terminalTestReady(t, app, tt)
	terminalTestPrint(t, tab, tt, "MENU_SEL_9")

	x, y := terminalCellCenter(app, tt, 3, 3)
	tt.RightClickAt(x, y)
	tt.Frame()
	items := tt.Menu()
	if len(items) == 0 {
		t.Fatal("右键没有弹出菜单")
	}
	joined := strings.Join(items, ",")
	for _, want := range []string{"复制", "粘贴", "全选"} {
		if !strings.Contains(joined, want) {
			t.Errorf("右键菜单缺少 %q：%v", want, items)
		}
	}
	// 无选区时「复制」应禁用。
	if err := tt.ChooseMenuItem("复制"); err == nil {
		t.Error("无选区时「复制」应禁用")
	}

	// 全选 → 复制。
	if err := tt.ChooseMenuItem("全选"); err != nil {
		t.Fatalf("全选: %v", err)
	}
	tt.Frame()
	if !tab.sel.active {
		t.Fatal("全选后应有选区")
	}
	tt.RightClickAt(x, y)
	tt.Frame()
	if err := tt.ChooseMenuItem("复制"); err != nil {
		t.Fatalf("复制: %v", err)
	}
	tt.Frame()
	if !strings.Contains(tt.Clipboard(), "MENU_SEL_9") {
		t.Errorf("剪贴板应含选区内容，实际 %q", tt.Clipboard())
	}

	// 粘贴：文本应到达 shell（回显到屏幕）。
	tt.SetClipboard("paste-req-α")
	tt.RightClickAt(x, y)
	tt.Frame()
	if err := tt.ChooseMenuItem("粘贴"); err != nil {
		t.Fatalf("粘贴: %v", err)
	}
	tt.Frame()
	waitTerminalText(t, tab, 15*time.Second, func(s string) bool {
		return strings.Contains(s, "paste-req-α")
	})
}

// TestTerminalMenuPasteNormalizesNewlines 粘贴多行文本时 \n 归一为 \r
// （与回车键一致），逐行送达 shell。
func TestTerminalMenuPasteNormalizesNewlines(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})

	tab := terminalTestReady(t, app, tt)
	x, y := terminalCellCenter(app, tt, 3, 3)

	// 两行文本一次粘贴：第一行立即提交执行（\n→\r 后等价敲了回车）。
	tt.SetClipboard("echo PASTE_NL_A\necho PASTE_NL_B")
	tt.RightClickAt(x, y)
	tt.Frame()
	if err := tt.ChooseMenuItem("粘贴"); err != nil {
		t.Fatalf("粘贴: %v", err)
	}
	tt.Frame()
	waitTerminalText(t, tab, 15*time.Second, func(s string) bool {
		return strings.Contains(tab.Sess.PlainText(), "PASTE_NL_A") &&
			strings.Contains(tab.Sess.PlainText(), "PASTE_NL_B")
	})
}

// TestTerminalSelClearsOnInput 选中后打字：选区消失并回到实时屏幕。
func TestTerminalSelClearsOnInput(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})

	tab := terminalTestReady(t, app, tt)
	terminalTestPrint(t, tab, tt, "CLEARSEL_5")
	row, col, ok := findTerminalMarker(tab, "CLEARSEL_5")
	if !ok {
		t.Fatal("输出行未找到")
	}
	x1, y1 := terminalCellCenter(app, tt, col, row)
	x2, y2 := terminalCellCenter(app, tt, col+3, row)
	tt.Press(x1, y1)
	tt.Move(x2, y2)
	tt.Release(x2, y2)
	tt.Frame()
	if !tab.sel.active {
		t.Fatal("拖选后应有选区")
	}
	tab.scroll = 5 // 假装正在回看历史
	tt.Type("x")
	tt.Frame()
	if tab.sel.active {
		t.Error("打字后选区应收起")
	}
	if tab.scroll != 0 {
		t.Errorf("打字后应回到实时屏幕，scroll = %d", tab.scroll)
	}
}

// TestTerminalSelHighlightSnapshot 导出选中高亮的终端快照（人工验收用）。
func TestTerminalSelHighlightSnapshot(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell")
	}
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})

	tab := terminalTestReady(t, app, tt)
	terminalTestPrint(t, tab, tt, "HILITE_42")
	row, col, ok := findTerminalMarker(tab, "HILITE_42")
	if !ok {
		t.Fatal("输出行未找到")
	}
	x1, y1 := terminalCellCenter(app, tt, col, row)
	x2, y2 := terminalCellCenter(app, tt, col+4, row)
	tt.Press(x1, y1)
	tt.Move(x2, y2)
	tt.Release(x2, y2)
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	if img := tt.Image(); img != nil {
		p := "/tmp/cofellow_terminal_selection.png"
		savePNG(t, p, img)
		t.Logf("✨ 终端选区高亮快照: %s", p)
	}
}
