package tui

import (
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// 内联差量渲染器。
//
// 与 alt-screen 全屏渲染的区别在「历史归谁」：
//
//   - alt-screen：应用独占一屏，退出后内容消失，终端原生拖选被应用
//     的 mouse reporting 抢走；
//   - 内联（本文件）：新内容用 "\r\n" 追加，超出屏幕时终端自己向上
//     滚动，旧行沉入**终端原生 scrollback**。退出后仍能翻历史、能拖选复制。
//
// 代价是渲染器必须自己记账：它只能重画「当前屏幕上的最后 height 行」，
// 更早的行一旦进入 scrollback 就再也改不了。下面的算法就是围绕这个
// 约束设计的（与 PiG 的 tui/tui.go 同构，去掉了图片、鼠标与远程渲染）。

// Screen 是一个内联渲染器实例。
type Screen struct {
	out      Terminal
	width    int
	height   int
	prev     []string // 上一帧的行
	rendered bool     // 是否已经画过至少一帧
	// viewportTop 是上一帧里「屏幕第一行」对应的缓冲区行号。
	// 缓冲区比屏幕高时，前面的行已经滚进 scrollback。
	viewportTop int
	// maxLines 是历史上渲染过的最大行数，用来判断内容是否缩短。
	maxLines int
	// cursorLine/cursorCol 是**上一帧结束时硬件光标在缓冲区里的位置**。
	//
	// 差量渲染的相对移动（上移 N 行）以它为基准。不能假设光标停在末行：
	// 定位到输入框之后它就不在末行了，下一帧若还按「末行」算，光标会
	// 每帧往上漂——实测表现为「光标跑到屏幕上方、输入不显示」。
	cursorLine int
	cursorCol  int
}

// NewScreen 创建渲染器。
func NewScreen(out Terminal) *Screen {
	return &Screen{out: out, width: 80, height: 24}
}

// Size 返回终端当前尺寸。
//
// 必须实时问终端，不能返回上一帧缓存的 s.width/s.height：
// 首帧缓存还是默认的 80x24，按它排版会让第一屏在窄终端上错位；
// 窗口 resize 后也会有一帧用旧宽度。
func (s *Screen) Size() (width, height int) {
	width, height = s.out.Size()
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 24
	}
	return width, height
}

// Render 把 lines 画到终端，并返回本次是否为全量重绘。
//
// lines 是**整个缓冲区**（全部历史 + 当前内容），不是一屏：
// 渲染器自己算视口、自己做差量。调用方只管把内容拼好。
//
// 算法（对应 PiG tui/tui.go 的 Render）：
//  1. 尺寸变化 → 全量重绘（换行位置全变，差量没有意义）；
//  2. 首帧 → 全量内联输出；
//  3. diff 前后两帧的行数组，得 [firstChanged, lastChanged]；
//  4. 没有变化 → 什么都不做；
//  5. 只有删除 → 原地清掉多出来的行；
//  6. firstChanged 在视口上方（已进 scrollback）→ 全量重绘；
//  7. 否则光标移到 firstChanged，重写受影响的行。
func (s *Screen) Render(lines []string) (full bool) {
	return s.RenderAt(lines, -1, -1)
}

// RenderAt 与 Render 相同，但画完后把硬件光标放到 (cursorLine, cursorCol)。
//
// cursorLine 是 lines 的下标，cursorCol 是显示列（0-based）。
// cursorLine < 0 表示不定位（保持渲染后的位置）。
//
// 为什么必须定位：内联渲染画完后光标停在**末行末尾**（状态栏）。
// 不把它移回输入框，用户敲的字和输入法的候选/预编辑就会落在状态栏上——
// 表现为「输入内容不显示」「状态栏文字被覆盖」。
func (s *Screen) RenderAt(lines []string, cursorLine, cursorCol int) (full bool) {
	// 先把光标从上一帧的落点挪回末行：后续所有相对移动都以「末行」为基准。
	s.syncCursorToEnd()

	width, height := s.out.Size()
	// 防御：任何一行超过终端宽度都会被终端折成两行，渲染器的行数记账就错了
	// （「上移 N 行」会落到错误位置，表现为光标乱跑）。组件自己应该换行，
	// 这里兜底截断——宁可少显示几个字，也不能让整块界面错位。
	lines = clampLines(lines, width)
	if width <= 0 {
		width = 80
	}
	if height <= 0 {
		height = 24
	}

	// 1) 尺寸变化：全量重绘。宽变导致换行位置全变，高变导致视口错位。
	sizeChanged := s.rendered && (width != s.width || height != s.height)
	viewportTop := max(0, len(lines)-height)
	if !s.rendered || sizeChanged {
		s.width, s.height = width, height
		s.fullRender(lines, height, sizeChanged)
		s.placeCursor(lines, cursorLine, cursorCol, height)
		return true
	}

	// 2) 找差异区间。
	firstChanged, lastChanged := diffLines(s.prev, lines)
	if firstChanged == -1 {
		// 没有变化：只更新记账，不写终端。
		s.prev = lines
		s.viewportTop = viewportTop
		// 内容没变但光标可能动了（左右移动、输入法预编辑）。
		s.placeCursor(lines, cursorLine, cursorCol, height)
		return false
	}

	prevViewportTop := s.viewportTop

	// 3) 改变发生在视口上方（已经滚进 scrollback）：差量改不到，重画。
	if firstChanged < prevViewportTop {
		s.fullRender(lines, height, true)
		s.placeCursor(lines, cursorLine, cursorCol, height)
		return true
	}

	// 4) 全部是删除：清掉多出来的行，不需要滚屏。
	if firstChanged >= len(lines) {
		s.clearTail(len(lines), prevViewportTop, height)
		s.prev = lines
		s.viewportTop = viewportTop
		s.placeCursor(lines, cursorLine, cursorCol, height)
		return false
	}

	// 5) 常规差量：只在视口内重写受影响的行。
	s.diffRender(lines, firstChanged, lastChanged, prevViewportTop, height)
	s.placeCursor(lines, cursorLine, cursorCol, height)
	return false
}

// clampLines 把超过 width 列的行截断到 width。
//
// 只在真的超宽时才复制切片，正常帧零分配。
func clampLines(lines []string, width int) []string {
	if width <= 0 {
		return lines
	}
	need := false
	for _, l := range lines {
		if StringWidth(l) > width {
			need = true
			break
		}
	}
	if !need {
		return lines
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if StringWidth(l) > width {
			out[i] = truncateStyled(l, width)
		} else {
			out[i] = l
		}
	}
	return out
}

// truncateStyled 按显示宽度截断，保留 ANSI 序列并在末尾补 Reset。
//
// 与 Truncate 的区别：Truncate 会剥掉样式（用于纯文本场景），
// 这里要保住颜色——截断是兜底路径，不该顺带把整行变成无色。
func truncateStyled(s string, width int) string {
	if width <= 0 {
		return ""
	}
	var b strings.Builder
	used := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			n := ansiSeqLen(s[i:])
			b.WriteString(s[i : i+n])
			i += n
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		w := runewidth.RuneWidth(r)
		if used+w > width {
			break
		}
		b.WriteRune(r)
		used += w
		i += size
	}
	b.WriteString(Reset)
	return b.String()
}

// syncCursorToEnd 把硬件光标从上一帧的落点挪回上一帧的末行。
//
// 差量渲染（diffRender / clearTail）都假设「光标停在末行」，
// 而 placeCursor 会把光标留在输入框。不同步回来的话，每帧的相对移动
// 都会多算一次偏移，光标逐帧上漂。
func (s *Screen) syncCursorToEnd() {
	if !s.rendered || len(s.prev) == 0 {
		return
	}
	target := len(s.prev) - 1
	if s.cursorLine == target {
		return
	}
	var b strings.Builder
	if s.cursorLine > target {
		b.WriteString(CursorMoveUp(s.cursorLine - target))
	} else {
		b.WriteString(CursorMoveDown(target - s.cursorLine))
	}
	b.WriteString(CarriageRet)
	s.out.Write(b.String())
	s.cursorLine = target
	s.cursorCol = 0
}

// placeCursor 把硬件光标移到 (line, col)。
//
// 前提：调用前光标停在末行末尾（fullRender / diffRender / clearTail 都保证这点）。
// 目标行已经滚进 scrollback 时定位不到，保持原位——那种情况只可能是
// 缓冲区比屏幕高且光标在很上面，输入框永远在底部，不会发生。
func (s *Screen) placeCursor(lines []string, line, col, height int) {
	if line < 0 || len(lines) == 0 {
		return
	}
	viewportTop := max(0, len(lines)-height)
	if line < viewportTop {
		return
	}
	if line >= len(lines) {
		line = len(lines) - 1
	}
	var b strings.Builder
	if up := len(lines) - 1 - line; up > 0 {
		b.WriteString(CursorMoveUp(up))
	}
	b.WriteString(CarriageRet)
	if col > 0 {
		b.WriteString(CursorToColumn(col + 1)) // CHA 是 1-based
	}
	s.out.Write(b.String())
	s.cursorLine = line
	s.cursorCol = col
}

// diffLines 返回首个与末个不同的行号。完全相同时返回 (-1, -1)。
func diffLines(prev, next []string) (first, last int) {
	first, last = -1, -1
	n := max(len(prev), len(next))
	for i := 0; i < n; i++ {
		var oldL, newL string
		if i < len(prev) {
			oldL = prev[i]
		}
		if i < len(next) {
			newL = next[i]
		}
		if oldL != newL {
			if first == -1 {
				first = i
			}
			last = i
		}
	}
	return first, last
}

// fullRender 全量重画。
//
// clear=false（首帧）时直接用 "\r\n" 逐行输出，让终端自然滚动；
// clear=true 时先清屏再画，因为之前的行已经错位，只能重来。
func (s *Screen) fullRender(lines []string, height int, clear bool) {
	var b strings.Builder
	b.WriteString(BeginSynchronizedUpdate)
	if clear {
		// 清屏 + 清回滚区：尺寸变化后旧内容全部作废。
		b.WriteString(ClearScreen)
		b.WriteString("\x1b[3J")
		b.WriteString(CursorHome)
	} else {
		// 首帧：光标可能停在上一行末尾（横幅刚打完），先回车再写。
		b.WriteString(CarriageRet)
	}
	for i, line := range lines {
		if i > 0 {
			b.WriteString(NewLine)
		}
		b.WriteString(line)
	}
	b.WriteString(EndSynchronizedUpdate)
	s.out.Write(b.String())

	s.rendered = true
	s.prev = lines
	s.viewportTop = max(0, len(lines)-height)
	if len(lines) > s.maxLines {
		s.maxLines = len(lines)
	}
	if len(lines) > 0 {
		s.cursorLine = len(lines) - 1
		s.cursorCol = StringWidth(lines[len(lines)-1])
	} else {
		s.cursorLine, s.cursorCol = 0, 0
	}
}

// clearTail 处理「内容变短」：把多出来的行原地清掉。
//
// 不能靠滚动，因为滚动会把旧内容推进 scrollback，
// 用户往上翻会看到已经删除的内容。
func (s *Screen) clearTail(newLen, prevViewportTop, height int) {
	extra := len(s.prev) - newLen
	if extra <= 0 {
		return
	}
	// 多出来的行如果超过一屏，直接重画（清不完也看不见意义）。
	if extra > height {
		s.fullRender(s.prev[:newLen], height, true)
		return
	}
	// 光标当前在上一帧的最后一行；先回到新内容的最后一行。
	var b strings.Builder
	b.WriteString(BeginSynchronizedUpdate)
	moveDown := extra - 1
	if moveDown > 0 {
		b.WriteString(CursorMoveDown(moveDown))
	}
	b.WriteString(CarriageRet)
	for i := 0; i < extra; i++ {
		b.WriteString(ClearLine)
		if i < extra-1 {
			b.WriteString(CursorDown)
			b.WriteString(CarriageRet)
		}
	}
	// 回到新的末行。
	if extra > 1 {
		b.WriteString(CursorMoveUp(extra - 1))
	}
	b.WriteString(EndSynchronizedUpdate)
	s.out.Write(b.String())
}

// diffRender 重写 [firstChanged, lastChanged] 这些行。
//
// 关键前提：这些行都还在屏幕上（firstChanged >= prevViewportTop）。
// 光标当前停在上一帧的最后一行，需要先移上去。
func (s *Screen) diffRender(lines []string, firstChanged, lastChanged, prevViewportTop, height int) {
	var b strings.Builder
	b.WriteString(BeginSynchronizedUpdate)

	// 光标现在在 prev 的末行；目标行是 firstChanged。
	// 相对移动的行数是 firstChanged - (len(prev)-1)。
	delta := firstChanged - (len(s.prev) - 1)
	if delta < 0 {
		b.WriteString(CursorMoveUp(-delta))
	} else if delta > 0 {
		b.WriteString(CursorMoveDown(delta))
	}
	b.WriteString(CarriageRet)

	for i := firstChanged; i <= lastChanged && i < len(lines); i++ {
		b.WriteString(lines[i])
		// 清掉这一行后半截的旧内容。必须用 ClearToEnd：ClearLine 是清整行，
		// 会把刚写进去的内容一起擦掉。
		b.WriteString(ClearToEnd)
		if i < lastChanged {
			// 换到下一行：如果已经到屏幕底部，换行会让终端滚动，
			// 这时新行会进入视口底部——与追加语义一致。
			b.WriteString(NewLine)
		}
	}

	// 把光标放回缓冲区末行（下一帧的相对移动以它为基准）。
	tail := len(lines) - 1 - lastChanged
	if tail > 0 {
		b.WriteString(CursorMoveDown(tail))
	}
	b.WriteString(EndSynchronizedUpdate)
	s.out.Write(b.String())

	s.prev = lines
	s.viewportTop = max(0, len(lines)-height)
	if len(lines) > s.maxLines {
		s.maxLines = len(lines)
	}
	if len(lines) > 0 {
		s.cursorLine = len(lines) - 1
		s.cursorCol = StringWidth(lines[len(lines)-1])
	} else {
		s.cursorLine, s.cursorCol = 0, 0
	}
}

// Invalidate 强制下一帧全量重绘。
//
// 用途：主题切换、终端被外部程序写乱（比如用户按了 Ctrl+L）。
func (s *Screen) Invalidate() {
	s.rendered = false
	s.prev = nil
	s.cursorLine = 0
	s.cursorCol = 0
}

// Finish 在退出时补一个换行，让 shell 提示符不粘在最后一行上。
func (s *Screen) Finish() {
	s.out.Write("\r\n")
}
