package tui

import (
	"strings"
	"sync"
	"testing"
)

// fakeTerminal 记录渲染器写出的全部内容，并可设定尺寸。
type fakeTerminal struct {
	width, height int
	written       strings.Builder
}

func newFakeTerminal(w, h int) *fakeTerminal {
	return &fakeTerminal{width: w, height: h}
}

func (f *fakeTerminal) Size() (int, int) { return f.width, f.height }
func (f *fakeTerminal) IsTerminal() bool { return true }
func (f *fakeTerminal) Write(s string)   { f.written.WriteString(s) }
func (f *fakeTerminal) output() string   { return f.written.String() }
func (f *fakeTerminal) reset()           { f.written.Reset() }

// TestScreen_FirstRenderWritesEveryLine 钉住首帧行为：逐行输出，用 \r\n 分隔。
func TestScreen_FirstRenderWritesEveryLine(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)

	full := screen.Render([]string{"第一行", "第二行", "第三行"})
	if !full {
		t.Fatal("首帧应报告全量重绘")
	}
	out := term.output()
	for _, want := range []string{"第一行", "第二行", "第三行"} {
		if !strings.Contains(out, want) {
			t.Errorf("输出缺少 %q", want)
		}
	}
	// 首帧不该清屏（否则一启动就把用户的 shell 历史抹了）。
	if strings.Contains(out, ClearScreen) {
		t.Error("首帧不应清屏")
	}
}

// TestScreen_NoChangeWritesNothing 钉住「内容没变就不写终端」。
//
// 这是流式渲染的性能基础：每帧无条件重写会让终端闪烁并拖慢长会话。
func TestScreen_NoChangeWritesNothing(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)
	lines := []string{"a", "b"}

	screen.Render(lines)
	term.reset()

	screen.Render(lines)
	if got := term.output(); got != "" {
		t.Fatalf("内容未变时不应有任何输出，实际 %q", got)
	}
}

// TestScreen_AppendOnlyWritesNewLines 钉住追加场景：只画新增的行。
//
// 流式输出是最常见的路径：每来一个 token 就追加一次，
// 若每帧重画全部历史，几千行后会明显卡顿。
func TestScreen_AppendOnlyWritesNewLines(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)

	screen.Render([]string{"a", "b"})
	term.reset()

	screen.Render([]string{"a", "b", "c"})
	out := term.output()
	if !strings.Contains(out, "c") {
		t.Fatalf("应写出新增的行，实际 %q", out)
	}
	// 已稳定的前缀不应重画。
	if strings.Contains(out, "\r\nab") {
		t.Errorf("不应重画未变化的前缀，实际 %q", out)
	}
}

// TestScreen_ChangedLineRedrawsInPlace 钉住「中间某行变了」的场景。
func TestScreen_ChangedLineRedrawsInPlace(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)

	screen.Render([]string{"a", "b", "c"})
	term.reset()

	screen.Render([]string{"a", "B!", "c"})
	out := term.output()
	if !strings.Contains(out, "B!") {
		t.Fatalf("应重写变化的行，实际 %q", out)
	}
	// 覆盖旧内容必须清掉行尾残留。这里必须是「清到行尾」而不是「清整行」：
	// 清整行会把刚写进去的内容一起擦掉（实测表现为「输入后什么都不显示」）。
	if !strings.Contains(out, ClearToEnd) {
		t.Error("重写行时应补「清到行尾」序列")
	}
	if strings.Contains(out, ClearLine) {
		t.Error("重写行时不能用「清整行」，会把刚写的内容擦掉")
	}
	// 变化在第 2 行（索引 1），光标应从末行往上移 1 行。
	if !strings.Contains(out, CursorMoveUp(1)) {
		t.Errorf("应从末行上移一行，实际 %q", out)
	}
}

// TestScreen_ShrinkClearsTail 钉住「内容变短」：原地清掉多余的行。
//
// 若改用滚动，被删掉的内容会留在 scrollback 里，用户往上翻还能看到，
// 与「已经删除」的事实矛盾。
func TestScreen_ShrinkClearsTail(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)

	screen.Render([]string{"a", "b", "c"})
	term.reset()

	screen.Render([]string{"a"})
	out := term.output()
	if !strings.Contains(out, ClearLine) {
		t.Fatalf("应清掉多余的行，实际 %q", out)
	}
	if strings.Contains(out, ClearScreen) {
		t.Error("少量缩短不应整屏重画")
	}
}

// TestScreen_SizeChangeForcesFullRender 钉住尺寸变化的处理。
//
// 宽度变了所有换行位置都会变，差量没有意义；而且旧内容已经错位，
// 必须清屏重画。
func TestScreen_SizeChangeForcesFullRender(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)
	screen.Render([]string{"a", "b"})

	term.reset()
	term.width = 60
	full := screen.Render([]string{"a", "b"})
	if !full {
		t.Fatal("尺寸变化应报告全量重绘")
	}
	if !strings.Contains(term.output(), ClearScreen) {
		t.Error("尺寸变化应清屏")
	}
}

// TestScreen_ChangeAboveViewportForcesFullRender 钉住最关键的约束：
// 已经滚进 scrollback 的行改不了，只能全量重画。
func TestScreen_ChangeAboveViewportForcesFullRender(t *testing.T) {
	term := newFakeTerminal(40, 3) // 只看得见 3 行
	screen := NewScreen(term)

	// 5 行缓冲区 → 前 2 行已经滚出屏幕。
	screen.Render([]string{"a", "b", "c", "d", "e"})
	term.reset()

	// 改第 1 行（索引 0），它在视口上方。
	full := screen.Render([]string{"A", "b", "c", "d", "e"})
	if !full {
		t.Fatal("改视口上方的行应触发全量重绘")
	}
	if !strings.Contains(term.output(), ClearScreen) {
		t.Error("应清屏重画")
	}
}

// TestScreen_InvalidateForcesRedraw 覆盖 Invalidate。
func TestScreen_InvalidateForcesRedraw(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)
	lines := []string{"a"}
	screen.Render(lines)
	term.reset()

	screen.Invalidate()
	if full := screen.Render(lines); !full {
		t.Fatal("Invalidate 之后应全量重绘")
	}
	if term.output() == "" {
		t.Fatal("应重新写出内容")
	}
}

// TestScreen_EmptyLines 覆盖空缓冲区。
func TestScreen_EmptyLines(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)
	if full := screen.Render(nil); !full {
		t.Fatal("首帧即使为空也应报告全量")
	}
	// 不 panic 即通过。
}

// TestDiffLines 单独测差异算法。
func TestDiffLines(t *testing.T) {
	cases := []struct {
		name                string
		prev, next          []string
		wantFirst, wantLast int
	}{
		{"完全相同", []string{"a", "b"}, []string{"a", "b"}, -1, -1},
		{"中间不同", []string{"a", "b", "c"}, []string{"a", "X", "c"}, 1, 1},
		{"尾部追加", []string{"a"}, []string{"a", "b"}, 1, 1},
		{"尾部删除", []string{"a", "b"}, []string{"a"}, 1, 1},
		{"多处不同", []string{"a", "b", "c"}, []string{"A", "b", "C"}, 0, 2},
		{"从空开始", nil, []string{"a"}, 0, 0},
		{"清空", []string{"a"}, nil, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			first, last := diffLines(c.prev, c.next)
			if first != c.wantFirst || last != c.wantLast {
				t.Fatalf("got (%d,%d)，期望 (%d,%d)", first, last, c.wantFirst, c.wantLast)
			}
		})
	}
}

// TestScreen_RenderAt_PlacesCursor 钉住「画完把光标放回指定行」。
//
// 这是 TUI 可用性的前提：内联渲染画完后光标停在末行（状态栏），
// 不移回去的话用户敲的字和输入法预编辑都会写在状态栏上。
func TestScreen_RenderAt_PlacesCursor(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)

	lines := []string{"第一行", "第二行", "第三行"}
	screen.RenderAt(lines, 1, 3)

	out := term.output()
	// 末行是第 2 行（0-based），光标要从第 2 行上移 1 行，再移到第 4 列（1-based）。
	if !strings.Contains(out, CursorMoveUp(1)) {
		t.Fatalf("缺少上移序列：%q", out)
	}
	if !strings.Contains(out, CursorToColumn(4)) {
		t.Fatalf("缺少列定位序列：%q", out)
	}
}

// TestScreen_RenderAt_NoCursorKeepsEnd 不传光标时不额外定位（兼容旧调用）。
func TestScreen_RenderAt_NoCursorKeepsEnd(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)
	screen.Render([]string{"a", "b"})
	if strings.Contains(term.output(), CursorToColumn(1)) {
		t.Fatalf("未指定光标时不应定位：%q", term.output())
	}
}

// TestScreen_RenderAt_CursorMovesWithoutContentChange 内容没变但光标动了也要定位。
//
// 场景：左右移动光标、输入法预编辑。内容不变时差量渲染什么都不写，
// 但光标必须跟着动，否则用户看不到自己在哪。
func TestScreen_RenderAt_CursorMovesWithoutContentChange(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)
	lines := []string{"abc", "def"}
	screen.RenderAt(lines, 0, 1)
	term.reset()

	screen.RenderAt(lines, 0, 2)
	out := term.output()
	if !strings.Contains(out, CursorToColumn(3)) {
		t.Fatalf("内容不变时光标未移动：%q", out)
	}
}

// TestScreen_RenderAt_SecondFrameSyncsCursorBack 钉住「下一帧先把光标挪回末行」。
//
// 回归：placeCursor 把光标留在输入框后，差量渲染仍按「光标在末行」算相对
// 移动，于是每帧多偏移一次，光标逐帧上漂——实测表现为「光标跑到屏幕上方、
// 输入不显示」。
func TestScreen_RenderAt_SecondFrameSyncsCursorBack(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)

	lines := []string{"a", "b", "c", "d"}
	screen.RenderAt(lines, 2, 1) // 光标落在第 3 行
	term.reset()

	// 第二帧：内容变了，光标仍在第 3 行。
	lines2 := []string{"a", "b", "cX", "d"}
	screen.RenderAt(lines2, 2, 2)

	out := term.output()
	// 必须先下移 1 行回到末行（第 4 行），再上移 1 行到第 3 行。
	if !strings.Contains(out, CursorMoveDown(1)) {
		t.Fatalf("第二帧没有先把光标同步回末行：%q", out)
	}
	if !strings.Contains(out, CursorMoveUp(1)) {
		t.Fatalf("第二帧没有从末行上移到目标行：%q", out)
	}
}

// TestScreen_RenderAt_ManyFramesDoNotDrift 连续多帧后光标仍在同一行。
func TestScreen_RenderAt_ManyFramesDoNotDrift(t *testing.T) {
	term := newFakeTerminal(40, 10)
	screen := NewScreen(term)

	lines := []string{"a", "b", "c", "d", "e"}
	for i := 0; i < 5; i++ {
		screen.RenderAt(lines, 3, i)
	}
	// 最后一帧的落点必须是第 4 行（0-based 3），不能漂到上面。
	if screen.cursorLine != 3 {
		t.Fatalf("光标漂移：cursorLine = %d，期望 3", screen.cursorLine)
	}
}

// TestScreen_ShrinkClearsTail 内容变短时旧行必须被清掉。
//
// 回归：clearTail 的移动方向写反了（该上移却下移），旧行根本没清，
// 屏幕上还留着 "b"/"c"，下一帧光标也从错误位置起算。
func TestScreen_ShrinkClearsTail_Grid(t *testing.T) {
	sim := newSimTerminal(20, 10)
	s := NewScreen(sim)
	s.Render([]string{"a", "b", "c"})
	s.Render([]string{"a"})

	if got := sim.lineAt(1); got != "" {
		t.Fatalf("第 2 行未清掉：%q", got)
	}
	if got := sim.lineAt(2); got != "" {
		t.Fatalf("第 3 行未清掉：%q", got)
	}
	if sim.lineAt(0) != "a" {
		t.Fatalf("保留行被破坏：%q", sim.lineAt(0))
	}
}

// TestScreen_ShrinkWithChangeClearsTail 保留区也变化时尾部同样要清。
//
// 回归：diffRender 的循环上界是 len(lines)，清不到尾部——补全菜单关闭、
// 浮层消失后底部会残留旧输入行与旧状态栏（正是「状态栏被覆盖」）。
func TestScreen_ShrinkWithChangeClearsTail(t *testing.T) {
	sim := newSimTerminal(20, 10)
	s := NewScreen(sim)
	s.Render([]string{"a", "b", "c"})
	s.Render([]string{"A"})

	if sim.lineAt(0) != "A" {
		t.Fatalf("保留行未更新：%q", sim.lineAt(0))
	}
	if sim.lineAt(1) != "" || sim.lineAt(2) != "" {
		t.Fatalf("尾部未清：row1=%q row2=%q", sim.lineAt(1), sim.lineAt(2))
	}
}

// TestScreen_InvalidateClearsScreen Ctrl+L 必须清屏重画，不能叠在旧内容上。
func TestScreen_InvalidateClearsScreen(t *testing.T) {
	sim := newSimTerminal(20, 10)
	s := NewScreen(sim)
	s.Render([]string{"旧内容一", "旧内容二", "旧内容三"})
	s.Invalidate()
	s.Render([]string{"新"})

	if sim.lineAt(0) != "新" {
		t.Fatalf("新内容不在首行：%q", sim.lineAt(0))
	}
	if sim.lineAt(1) != "" || sim.lineAt(2) != "" {
		t.Fatalf("旧内容残留：row1=%q row2=%q", sim.lineAt(1), sim.lineAt(2))
	}
}

// TestScreen_ConcurrentInvalidate 渲染与 Invalidate 并发不能有数据竞争。
func TestScreen_ConcurrentInvalidate(t *testing.T) {
	sim := newSimTerminal(40, 10)
	s := NewScreen(sim)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			s.RenderAt([]string{"a", "b"}, 1, 0)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			s.Invalidate()
		}
	}()
	wg.Wait()
}

// TestScreen_TabExpanded 制表符按 8 列 tab stop 展开，宽度算得对。
func TestScreen_TabExpanded(t *testing.T) {
	sim := newSimTerminal(40, 10)
	s := NewScreen(sim)
	s.Render([]string{"a\tb"})

	// "a" + 7 空格 + "b" = 9 列。
	if got := sim.lineAt(0); got != "a       b" {
		t.Fatalf("tab 未按 8 列展开：%q", got)
	}
}
