package tui

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// simTerminal 是一个**模拟真实终端**的测试替身。
//
// 为什么需要它：fakeTerminal 只记录字节，断言不到「光标最后停在哪」。
// 而 TUI 的 bug 恰恰都出在这里——行超宽被终端折行、光标相对移动算错、
// 滚动后行号漂移。这些只有把「网格 + 光标 + 折行 + 滚动」都模拟出来
// 才能复现。
type simTerminal struct {
	width, height int
	grid          [][]rune
	cursorRow     int
	cursorCol     int
	// pendingWrap 模拟终端的「延迟折行」：写满最后一列后光标不立刻换行，
	// 下一个字符才换。真实终端（xterm/kitty）都是这个语义。
	pendingWrap bool
	// scrolled 记录滚动次数，便于断言「内容是否把屏幕顶出去了」。
	scrolled int
}

func newSimTerminal(w, h int) *simTerminal {
	grid := make([][]rune, h)
	for i := range grid {
		grid[i] = make([]rune, w)
		for j := range grid[i] {
			grid[i][j] = ' '
		}
	}
	return &simTerminal{width: w, height: h, grid: grid}
}

func (s *simTerminal) Size() (int, int) { return s.width, s.height }
func (s *simTerminal) IsTerminal() bool { return true }

// lineAt 返回某一行的可见文本（去掉行尾空格）。
func (s *simTerminal) lineAt(row int) string {
	if row < 0 || row >= s.height {
		return ""
	}
	return strings.TrimRight(string(s.grid[row]), " ")
}

// cursorLine 返回光标所在行的可见文本。
func (s *simTerminal) cursorLine() string { return s.lineAt(s.cursorRow) }

func (s *simTerminal) scroll() {
	copy(s.grid, s.grid[1:])
	last := s.grid[s.height-1]
	for i := range last {
		last[i] = ' '
	}
	s.scrolled++
}

func (s *simTerminal) newline() {
	s.cursorCol = 0
	s.pendingWrap = false
	s.cursorRow++
	if s.cursorRow >= s.height {
		s.scroll()
		s.cursorRow = s.height - 1
	}
}

func (s *simTerminal) put(r rune) {
	if s.pendingWrap {
		s.newline()
	}
	if s.cursorCol >= s.width {
		s.newline()
	}
	s.grid[s.cursorRow][s.cursorCol] = r
	s.cursorCol++
	if s.cursorCol >= s.width {
		// 延迟折行：光标停在最后一列，等下一个字符再换行。
		s.cursorCol = s.width - 1
		s.pendingWrap = true
	}
}

// Write 解析 ANSI 序列并更新网格与光标。
func (s *simTerminal) Write(str string) {
	for i := 0; i < len(str); {
		if str[i] == 0x1b {
			n := ansiSeqLen(str[i:])
			s.applyCSI(str[i : i+n])
			i += n
			continue
		}
		r, size := utf8.DecodeRuneInString(str[i:])
		switch r {
		case '\r':
			s.cursorCol = 0
			s.pendingWrap = false
		case '\n':
			s.newline()
		default:
			s.put(r)
		}
		i += size
	}
}

func (s *simTerminal) applyCSI(seq string) {
	if len(seq) < 3 || seq[1] != '[' {
		return
	}
	body := seq[2 : len(seq)-1]
	final := seq[len(seq)-1]
	// 私有模式（?2026h / ?25l / ?2004h）不影响网格。
	if strings.HasPrefix(body, "?") {
		return
	}
	num := 0
	if body != "" {
		v, err := strconv.Atoi(body)
		if err != nil {
			return
		}
		num = v
	}
	switch final {
	case 'A': // 上移
		if num <= 0 {
			num = 1
		}
		s.cursorRow -= num
		if s.cursorRow < 0 {
			s.cursorRow = 0
		}
		s.pendingWrap = false
	case 'B': // 下移
		if num <= 0 {
			num = 1
		}
		s.cursorRow += num
		if s.cursorRow >= s.height {
			s.cursorRow = s.height - 1
		}
		s.pendingWrap = false
	case 'G': // 绝对列（1-based）
		if num <= 0 {
			num = 1
		}
		s.cursorCol = num - 1
		if s.cursorCol >= s.width {
			s.cursorCol = s.width - 1
		}
		s.pendingWrap = false
	case 'H': // 光标归位
		s.cursorRow, s.cursorCol = 0, 0
		s.pendingWrap = false
	case 'K': // 清行：0/缺省 = 光标到行尾，2 = 整行
		start := 0
		if num == 0 {
			start = s.cursorCol
		}
		for j := start; j < s.width; j++ {
			s.grid[s.cursorRow][j] = ' '
		}
	case 'J': // 清屏
		for r := range s.grid {
			for j := range s.grid[r] {
				s.grid[r][j] = ' '
			}
		}
	}
}

// TestSim_TypingKeepsCursorInInput 用模拟终端钉住「打字时光标始终在输入行」。
//
// 这是用户实测反馈的回归：输入后内容不显示、光标跑到屏幕上方。
// 根因有两层——渲染完不定位光标；定位之后下一帧又按「光标在末行」算
// 相对移动，于是每帧多偏移一次，光标逐帧上漂。
func TestSim_TypingKeepsCursorInInput(t *testing.T) {
	sim := newSimTerminal(60, 20)
	app := NewApp(NewScreen(sim))
	app.render()

	for _, r := range "hello" {
		app.handleKey(Key{Runes: []rune{r}})
		app.render()

		line := sim.cursorLine()
		if !strings.Contains(line, "❯") {
			t.Fatalf("输入 %q 后光标不在输入行：光标行=%q 全部行=%v",
				string(r), line, simLines(sim))
		}
		if !strings.Contains(line, app.EditorText()) {
			t.Fatalf("输入行没有显示内容：光标行=%q 期望包含 %q", line, app.EditorText())
		}
	}
}

// TestSim_CursorColumnFollowsText 光标列跟着文本走（含宽字符）。
func TestSim_CursorColumnFollowsText(t *testing.T) {
	sim := newSimTerminal(60, 20)
	app := NewApp(NewScreen(sim))
	app.render()

	app.handleKey(Key{Runes: []rune("abc")})
	app.render()
	if got := sim.cursorCol; got != 5 { // "❯ " 2 列 + 3
		t.Fatalf("abc 后光标列 = %d，期望 5", got)
	}

	app.handleKey(Key{Runes: []rune("你好")})
	app.render()
	if got := sim.cursorCol; got != 9 { // 2 + 3 + 4
		t.Fatalf("abc你好 后光标列 = %d，期望 9", got)
	}
}

// TestSim_LongInputWrapsWithoutCorruption 长输入换行后光标仍在输入区。
func TestSim_LongInputWrapsWithoutCorruption(t *testing.T) {
	sim := newSimTerminal(40, 20)
	app := NewApp(NewScreen(sim))
	app.render()

	app.handleKey(Key{Runes: []rune(strings.Repeat("x", 90))})
	app.render()

	line := sim.cursorLine()
	if !strings.Contains(line, "x") {
		t.Fatalf("长输入换行后光标不在输入区：%q", line)
	}
	// 输入区应占 3 行（40-2=38 列/行，90 个 x → 38+38+14）。
	if sim.scrolled != 0 {
		t.Fatalf("20 行终端不该滚动，实际滚动 %d 次", sim.scrolled)
	}
}

// TestSim_OverlongLineIsClamped 超宽行被兜底截断，不会把界面顶乱。
func TestSim_OverlongLineIsClamped(t *testing.T) {
	sim := newSimTerminal(20, 10)
	screen := NewScreen(sim)
	screen.RenderAt([]string{"短", strings.Repeat("y", 100), "尾"}, 2, 0)

	// 超宽行被截断成一行，光标仍在第 3 行（没有被折行顶下去）。
	if sim.cursorRow != 2 {
		t.Fatalf("光标行 = %d，期望 2（超宽行应被截断而不是折行）", sim.cursorRow)
	}
}

func simLines(s *simTerminal) []string {
	out := make([]string, s.height)
	for i := range out {
		out[i] = s.lineAt(i)
	}
	return out
}
