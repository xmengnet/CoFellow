package ui

import (
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/terminal"
)

// 本文件承担终端网格的选区、复制与粘贴（见 docs/ui-shell-spec.md §17）：
//   - 左键拖选、双击选词、三击选行，选中格在 terminalRow 里换底色；
//   - 复制按流式语义拼文本（每行去尾空格，行间 \n）；
//   - 粘贴把剪贴板文本写进 PTY（换行归一为 \r）；
//   - 右键菜单（复制/粘贴/全选）挂在终端网格上；右键事件不吞，交给 mygo 弹菜单。
//
// 为什么不复用 mygo 的 Selectable()：它的选区以「段落」为单位，终端一行里换色
// 的字符段各自成段，默认复制会在色段之间插换行，复制出来会碎行；且段落文本一变
// 就清空选区，终端一有输出选区就没了。终端语义（去尾空格、\n→\r、Ctrl+C=SIGINT）
// 也都要自己管，索性在网格内自绘选区。

// terminalPos 是网格上的一格。l 是内容行号：L = Scrollback - scroll + viewY，
// 即「history ++ 实时屏幕」拼接空间的行号——屏幕滚动、历史追加时同一段内容的
// L 不变，选区因此能跟着内容走；历史截断（>4000 行）会让 L 整体平移，由
// terminalSel.fromTo 按 Scrollback 增量重定基。
type terminalPos struct {
	x, l int
}

// terminalSelUnit 是双击/三击确定的选取粒度，拖动时按同粒度扩展。
type terminalSelUnit int

const (
	selUnitChar terminalSelUnit = iota
	selUnitWord
	selUnitLine
)

// terminalSel 是一个终端标签的网格选区。anchor 是固定端，caret 是活动端。
type terminalSel struct {
	active   bool
	anchor   terminalPos
	caret    terminalPos
	unit     terminalSelUnit
	dragging bool
	hist     int // 锚定时的 Scrollback，用于历史截断后的重定基
}

// clear 收起选区。
func (s *terminalSel) clear() {
	s.active = false
	s.dragging = false
	s.anchor, s.caret = terminalPos{}, terminalPos{}
	s.unit = selUnitChar
}

// normalized 返回归一化的选区两端（含端点的格子范围），不带重定基。
func (s terminalSel) normalized() (from, to terminalPos, ok bool) {
	if !s.active {
		return terminalPos{}, terminalPos{}, false
	}
	from, to = s.anchor, s.caret
	if to.l < from.l || (to.l == from.l && to.x < from.x) {
		from, to = to, from
	}
	return from, to, true
}

// fromTo 返回归一化后的选区；没有选区时 ok=false。
// scrollback 是当前历史行数：历史截断会让内容坐标整体平移，这里按锚定时的
// hist 与当前值的差修正两端（仅在缩小时），再把起点夹回内容范围。
func (s *terminalSel) fromTo(scrollback int) (from, to terminalPos, ok bool) {
	if !s.active {
		return terminalPos{}, terminalPos{}, false
	}
	if d := scrollback - s.hist; d < 0 {
		// 历史被截断（只可能缩不增）：所有内容行号整体前移 |d|。
		s.anchor.l += d
		s.caret.l += d
		s.hist = scrollback
	}
	from, to, ok = s.normalized()
	if !ok {
		return terminalPos{}, terminalPos{}, false
	}
	if to.l < 0 {
		// 选区整体落在被截断的历史里，无内容可选，直接放弃。
		s.clear()
		return terminalPos{}, terminalPos{}, false
	}
	if from.l < 0 {
		// 起点越过截断线：从保留的第一行选起。
		from = terminalPos{x: 0, l: 0}
	}
	return from, to, true
}

// contains 报告 p 是否落在选区内（右键保持选区的判定）。
func (s terminalSel) contains(p terminalPos) bool {
	from, to, ok := s.normalized()
	if !ok {
		return false
	}
	if p.l < from.l || p.l > to.l {
		return false
	}
	if p.l == from.l && p.x < from.x {
		return false
	}
	if p.l == to.l && p.x > to.x {
		return false
	}
	return true
}

// terminalGeom 是终端网格的每帧几何：terminalBody 写入，指针事件读取。
type terminalGeom struct {
	adv, cellH float32
	cols, rows int
	// baseL 是渲染帧 viewY=0 行的内容行号（Scrollback - scroll）。
	// 指针事件发生在两帧之间时，用渲染帧的基准换算才指得中画面上的格子。
	baseL int
}

// posAt 把网格内的指针坐标换算成格子（越界向内夹取）。
func (g terminalGeom) posAt(x, y float32) terminalPos {
	col, row := 0, 0
	if g.adv > 0 {
		col = int((x - terminalPaddingX) / g.adv)
		if x < terminalPaddingX {
			col = -1 // int() 向零截断，负数要显式修正后再夹
		}
	}
	if g.cellH > 0 {
		row = int((y - terminalPaddingY) / g.cellH)
		if y < terminalPaddingY {
			row = -1
		}
	}
	if col < 0 {
		col = 0
	}
	if row < 0 {
		row = 0
	}
	if col > g.cols-1 {
		col = g.cols - 1
	}
	if row > g.rows-1 {
		row = g.rows - 1
	}
	return terminalPos{x: col, l: g.baseL + row}
}

// terminalWordRune 选词单元：字母/数字 + 常见路径与标识符符号
// （对齐 VTE 双击选词习惯，方便一次选中路径/命令名）。
func terminalWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) ||
		r == '_' || r == '-' || r == '.' || r == '/' || r == '@' || r == '+' || r == ':' || r == '~'
}

// terminalWordBounds 返回 line 上 x 所在词的闭区间列范围；x 落在空白/标点上
// 时返回单格 (x, x)。line 可为 nil（退化为单格）。
func terminalWordBounds(line []terminal.Cell, x int) (int, int) {
	if len(line) == 0 || x < 0 || x >= len(line) {
		return x, x
	}
	if !terminalWordRune(line[x].Ch) {
		return x, x
	}
	a, b := x, x
	for a > 0 && terminalWordRune(line[a-1].Ch) {
		a--
	}
	for b+1 < len(line) && terminalWordRune(line[b+1].Ch) {
		b++
	}
	return a, b
}

// rowAt 取内容行 l 的格子；越界返回 nil。
func (tab *TerminalTab) rowAt(l int) []terminal.Cell {
	if tab.Sess == nil {
		return nil
	}
	sb := tab.Sess.Scrollback()
	var snap terminal.Snapshot
	var top int
	if l < sb {
		snap = tab.Sess.SnapshotAt(sb - l)
		top = snap.Scrollback - (sb - l)
	} else {
		snap = tab.Sess.SnapshotAt(0)
		top = snap.Scrollback
	}
	if i := l - top; i >= 0 && i < len(snap.Lines) {
		return snap.Lines[i]
	}
	return nil
}

// rowsFor 取内容行 [fromL, toL] 的格子。选区通常不超过一屏，一次窗口即可；
// 全选等超屏场景逐窗拼接。历史并发增长让窗口顶偏移时重试，几次内收敛。
func (tab *TerminalTab) rowsFor(fromL, toL int) [][]terminal.Cell {
	if tab.Sess == nil || fromL > toL {
		return nil
	}
	sess := tab.Sess
	out := make([][]terminal.Cell, 0, toL-fromL+1)
	l := fromL
	if l < 0 {
		l = 0
	}
	for attempt := 0; l <= toL && attempt < 16; attempt++ {
		sb := sess.Scrollback()
		var snap terminal.Snapshot
		var top int
		if l < sb {
			offset := sb - l
			snap = sess.SnapshotAt(offset)
			top = snap.Scrollback - offset
		} else {
			snap = sess.SnapshotAt(0)
			top = snap.Scrollback
		}
		i := l - top
		if i < 0 || i >= len(snap.Lines) {
			// 历史在两次调用间变了，窗口顶对不上；重算一次。
			continue
		}
		for ; i < len(snap.Lines) && l <= toL; i++ {
			out = append(out, snap.Lines[i])
			l++
		}
	}
	return out
}

// selectionText 返回选区的复制文本；没有选区时 ok=false。
func (tab *TerminalTab) selectionText() (string, bool) {
	if tab.Sess == nil {
		return "", false
	}
	from, to, ok := tab.sel.fromTo(tab.Sess.Scrollback())
	if !ok {
		return "", false
	}
	rows := tab.rowsFor(from.l, to.l)
	if len(rows) == 0 {
		return "", false
	}
	return terminalStreamText(rows, from.x, to.x), true
}

// copySelection 把选区文本写进剪贴板；没有选区返回 false。
func (tab *TerminalTab) copySelection(svc ui.Services) bool {
	text, ok := tab.selectionText()
	if !ok {
		return false
	}
	svc.WriteClipboard(text)
	return true
}

// pasteClipboard 把剪贴板文本粘贴进 PTY。
func (tab *TerminalTab) pasteClipboard(svc ui.Services) {
	tab.pasteText(svc.ReadClipboard())
}

// pasteText 把文本粘贴进 PTY：换行归一为 \r（回车键发的就是 \r，保证
// 「复制→粘贴」往返一致），并清预编辑、回到实时屏幕、收起选区。
func (tab *TerminalTab) pasteText(text string) {
	if text == "" || tab.Sess == nil {
		return
	}
	tab.preedit = ""
	tab.scroll = 0
	tab.sel.clear()
	_ = tab.Sess.Write(terminalPasteBytes(text))
}

// selectAll 选中整个回看缓冲 + 实时屏幕。
func (tab *TerminalTab) selectAll() {
	if tab.Sess == nil {
		return
	}
	snap := tab.Sess.SnapshotAt(0)
	sb := tab.Sess.Scrollback()
	tab.sel = terminalSel{
		active: true,
		anchor: terminalPos{x: 0, l: 0},
		caret:  terminalPos{x: snap.Cols - 1, l: sb + snap.Rows - 1},
		unit:   selUnitLine,
		hist:   sb,
	}
}

// terminalPasteBytes 把粘贴文本的换行归一为 \r：\r\n 与 \n 都算换行，
// 裸 \r 保留（三者混合的极端输入按「\r\n 优先」两趟替换处理）。
func terminalPasteBytes(text string) []byte {
	text = strings.ReplaceAll(text, "\r\n", "\r")
	text = strings.ReplaceAll(text, "\n", "\r")
	return []byte(text)
}

// terminalRowText 取 line 上 [x0, x1] 闭区间的文本并去尾部空格。
func terminalRowText(line []terminal.Cell, x0, x1 int) string {
	if x0 < 0 {
		x0 = 0
	}
	if x1 > len(line)-1 {
		x1 = len(line) - 1
	}
	if x0 > x1 {
		return ""
	}
	var b strings.Builder
	for _, cell := range line[x0 : x1+1] {
		ch := cell.Ch
		if ch == 0 {
			ch = ' '
		}
		b.WriteRune(ch)
	}
	return strings.TrimRight(b.String(), " ")
}

// terminalStreamText 按流式语义把选中的行拼成复制文本：首行从 fromX 到行尾、
// 中间整行、末行行首到 toX，每行去尾部空格，行间 \n（与 xterm/GNOME 一致）。
func terminalStreamText(rows [][]terminal.Cell, fromX, toX int) string {
	var b strings.Builder
	for i, line := range rows {
		x0, x1 := 0, len(line)-1
		if i == 0 {
			x0 = fromX
		}
		if i == len(rows)-1 {
			x1 = toX
		}
		b.WriteString(terminalRowText(line, x0, x1))
		if i < len(rows)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// handleTerminalPointer 处理网格上的指针手势（选区）。
// 返回 true 表示接管（左键按下后 moves/up 会继续送来）；
// 右键永远返回 false，把事件交给 mygo 的 menuPress 打开右键菜单。
func (app *ChatApp) handleTerminalPointer(tab *TerminalTab, ev ui.InputEvent) bool {
	if tab == nil || tab.Sess == nil {
		return false
	}
	switch ev.Kind {
	case ui.InputPointerDown:
		p := tab.geom.posAt(ev.X, ev.Y)
		if ev.Button != 0 {
			// 右键/中键：点在选区内保持选区（方便接着复制），点在选区外收起。
			if tab.sel.active && !tab.sel.contains(p) {
				tab.sel.clear()
			}
			return false
		}
		tab.selBegin(p, ev.Clicks)
		return true
	case ui.InputPointerMove:
		if !tab.sel.dragging {
			return false
		}
		tab.selExtend(tab.geom.posAt(ev.X, ev.Y))
		return true
	case ui.InputPointerUp:
		if !tab.sel.dragging {
			return false
		}
		tab.sel.dragging = false
		return true
	}
	return false
}

// selBegin 左键按下：收起旧选区、立新锚点；双击选词、三击选行。
func (tab *TerminalTab) selBegin(p terminalPos, clicks int) {
	tab.sel.clear()
	tab.sel.dragging = true
	tab.sel.hist = tab.Sess.Scrollback()
	tab.sel.anchor, tab.sel.caret = p, p
	switch {
	case clicks >= 3:
		tab.sel.unit = selUnitLine
		tab.sel.anchor = terminalPos{x: 0, l: p.l}
		tab.sel.caret = terminalPos{x: tab.geom.cols - 1, l: p.l}
		tab.sel.active = true
	case clicks == 2:
		tab.sel.unit = selUnitWord
		a, b := terminalWordBounds(tab.rowAt(p.l), p.x)
		tab.sel.anchor = terminalPos{x: a, l: p.l}
		tab.sel.caret = terminalPos{x: b, l: p.l}
		tab.sel.active = true
	default:
		tab.sel.unit = selUnitChar
		// 单击先不激活：拖出距离才成选区（与真实终端一致）。
	}
}

// selExtend 拖动扩展：按按下时确定的粒度吸附活动端。
func (tab *TerminalTab) selExtend(p terminalPos) {
	switch tab.sel.unit {
	case selUnitWord:
		a, b := terminalWordBounds(tab.rowAt(p.l), p.x)
		if p.l < tab.sel.anchor.l || (p.l == tab.sel.anchor.l && p.x < tab.sel.anchor.x) {
			tab.sel.caret = terminalPos{x: a, l: p.l}
		} else {
			tab.sel.caret = terminalPos{x: b, l: p.l}
		}
		tab.sel.active = true
	case selUnitLine:
		if p.l < tab.sel.anchor.l {
			tab.sel.caret = terminalPos{x: 0, l: p.l}
		} else {
			tab.sel.caret = terminalPos{x: tab.geom.cols - 1, l: p.l}
		}
		tab.sel.active = true
	default:
		tab.sel.caret = p
		if p != tab.sel.anchor {
			tab.sel.active = true
		}
	}
}

// terminalContextMenu 终端网格的右键菜单：复制/粘贴/全选。
// build 在菜单打开时、以及选中项的下一帧运行（Chosen 报告），所以动作都
// 写在这里而不是外部状态里；svc 从当前帧的 Context 取，安全跨帧使用。
func (app *ChatApp) terminalContextMenu(c *ui.Context, grid ui.Element, tab *TerminalTab) {
	grid.ContextMenu(func(m *ui.Menu) {
		// normalized 不做截断重定基，纯查询（fromTo 会原地修正锚点，不能拿来当判定）。
		_, _, has := tab.sel.normalized()
		if m.Item("复制").Disabled(!has).Chosen() {
			tab.copySelection(c.Services())
		}
		if m.Item("粘贴").Chosen() {
			tab.pasteClipboard(c.Services())
		}
		m.Separator()
		if m.Item("全选").Chosen() {
			tab.selectAll()
		}
	})
}
