package terminal

import (
	"testing"
)

// 本文件回归「终端 Resize 后历史行补宽格子带错底色」。
//
// 现象（用户截图）：非全屏跑命令 → 切全屏 → 两批输出底色不一致（#14161B vs #1B1D23）。
// 根因：fitLine 补宽时写 Cell{Ch:' '}，Style 为零值 →
// DefaultBg=false, Bg=0 → 渲染层当作「显式背景」画成 ANSI 0 号黑底。
// 本测试直接断言补宽格子的样式必须是「默认前景/默认背景」。

// TestFitLinePadCellsUseDefaultStyle 断言补宽格子携带默认样式。
func TestFitLinePadCellsUseDefaultStyle(t *testing.T) {
	// 模拟 Resize 后变宽：原来 4 列的历史行补到 10 列。
	line := make([]Cell, 4)
	for i := range line {
		line[i] = Cell{Ch: 'x', Style: Style{DefaultFg: true, DefaultBg: true}}
	}

	out := fitLine(line, 10)
	if len(out) != 10 {
		t.Fatalf("fitLine width = %d, want 10", len(out))
	}

	// 原有内容保持不变。
	for i := 0; i < 4; i++ {
		if out[i].Ch != 'x' {
			t.Errorf("cell %d = %q, existing content must be preserved", i, out[i].Ch)
		}
	}

	// 补出来的格子：空白 + 默认前景/默认背景。
	// 若 DefaultBg 为 false，渲染层会用 ANSI 0 号黑底，形成色块。
	for i := 4; i < 10; i++ {
		cell := out[i]
		if cell.Ch != ' ' {
			t.Errorf("pad cell %d char = %q, want space", i, cell.Ch)
		}
		if !cell.Style.DefaultFg || !cell.Style.DefaultBg {
			t.Errorf("pad cell %d style = %+v; must set DefaultFg/DefaultBg "+
				"(otherwise the renderer paints ANSI-black #1B1D23)", i, cell.Style)
		}
		if cell.Style.Bg != 0 || cell.Style.Fg != 0 {
			// 即便默认标志为真，也不要残留显式色值，避免渲染层误判。
			t.Errorf("pad cell %d should not carry explicit colors: %+v", i, cell.Style)
		}
	}
}

// TestFitLineNarrowKeepsPrefix 断言变窄时保留前缀并裁掉尾部。
func TestFitLineNarrowKeepsPrefix(t *testing.T) {
	line := make([]Cell, 6)
	for i := range line {
		line[i] = Cell{Ch: rune('a' + i), Style: Style{DefaultFg: true, DefaultBg: true}}
	}

	out := fitLine(line, 3)
	if len(out) != 3 {
		t.Fatalf("fitLine width = %d, want 3", len(out))
	}
	for i := 0; i < 3; i++ {
		if want := rune('a' + i); out[i].Ch != want {
			t.Errorf("cell %d = %q, want %q", i, out[i].Ch, want)
		}
	}
}

// TestDefaultCellMatchesVTBlank 断言 defaultCell 与 vt 产出的空格子渲染一致。
// 二者必须同为「默认前景 + 默认背景」，否则补宽格子会出现色差。
func TestDefaultCellMatchesVTBlank(t *testing.T) {
	pad := defaultCell()
	if !pad.Style.DefaultFg || !pad.Style.DefaultBg {
		t.Fatalf("defaultCell style = %+v, want both default flags", pad.Style)
	}
	if pad.Style.Reverse || pad.Style.Bold || pad.Style.Underline || pad.Style.Italic {
		t.Errorf("defaultCell must not carry attributes: %+v", pad.Style)
	}
}

// TestWindowAfterResizeHasNoBlackBlocks 端到端：会话变宽后取快照，
// 补宽格子不应带 ANSI 黑底（这正是用户看到的两块色差）。
func TestWindowAfterResizeHasNoBlackBlocks(t *testing.T) {
	// 通过 windowLocked 直接验证合成逻辑，避免依赖真实 PTY。
	cols, rows := 10, 3
	live := make([][]Cell, rows)
	for y := range live {
		live[y] = make([]Cell, cols)
		for x := range live[y] {
			live[y][x] = defaultCell()
		}
	}

	// 历史行按「旧宽度」4 列存着（模拟 Resize 前写入）。
	history := [][]Cell{make([]Cell, 4)}
	for i := range history[0] {
		history[0][i] = Cell{Ch: 'o', Style: Style{DefaultFg: true, DefaultBg: true}}
	}

	s := &Session{history: history}
	window := s.windowLocked(live, 1, cols, rows)
	if len(window) == 0 {
		t.Fatal("window should not be empty")
	}

	first := window[0]
	if len(first) != cols {
		t.Fatalf("first line width = %d, want %d", len(first), cols)
	}
	for i, cell := range first {
		if cell.Style.DefaultBg {
			continue
		}
		// 未标记默认背景意味着渲染层会铺一层显式底色。
		// 只有真的带颜色的内容才允许；补宽出来的部分不允许。
		if i >= 4 && !cell.Style.DefaultBg {
			t.Errorf("padded cell %d lacks default background → renders as ANSI-black block", i)
		}
	}
}
