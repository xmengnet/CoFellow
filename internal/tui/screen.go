package tui

import (
	"strings"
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
}

// NewScreen 创建渲染器。
func NewScreen(out Terminal) *Screen {
	return &Screen{out: out, width: 80, height: 24}
}

// Size 返回渲染器当前认定的尺寸。
func (s *Screen) Size() (width, height int) { return s.width, s.height }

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
	width, height := s.out.Size()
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
		return true
	}

	// 2) 找差异区间。
	firstChanged, lastChanged := diffLines(s.prev, lines)
	if firstChanged == -1 {
		// 没有变化：只更新记账，不写终端。
		s.prev = lines
		s.viewportTop = viewportTop
		return false
	}

	prevViewportTop := s.viewportTop

	// 3) 改变发生在视口上方（已经滚进 scrollback）：差量改不到，重画。
	if firstChanged < prevViewportTop {
		s.fullRender(lines, height, true)
		return true
	}

	// 4) 全部是删除：清掉多出来的行，不需要滚屏。
	if firstChanged >= len(lines) {
		s.clearTail(len(lines), prevViewportTop, height)
		s.prev = lines
		s.viewportTop = viewportTop
		return false
	}

	// 5) 常规差量：只在视口内重写受影响的行。
	s.diffRender(lines, firstChanged, lastChanged, prevViewportTop, height)
	return false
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
		b.WriteString(ClearLine) // 清掉这一行后半截的旧内容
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
}

// Invalidate 强制下一帧全量重绘。
//
// 用途：主题切换、终端被外部程序写乱（比如用户按了 Ctrl+L）。
func (s *Screen) Invalidate() {
	s.rendered = false
	s.prev = nil
}

// Finish 在退出时补一个换行，让 shell 提示符不粘在最后一行上。
func (s *Screen) Finish() {
	s.out.Write("\r\n")
}
