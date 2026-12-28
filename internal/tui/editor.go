package tui

import (
	"strings"
	"unicode"
)

// Editor 是多行输入框的状态。
//
// M1 的编辑器刻意做小（约 200 行），只覆盖日常写提示词需要的操作：
// 光标移动、退格/删除、换行、历史翻页。kill-ring、撤销栈、
// 选区这些留到 M2——它们在 M1 的使用频率远低于「能顺利打字与翻历史」。
type Editor struct {
	// lines 是输入的全部行；至少有一行（空串）。
	lines [][]rune
	// row/col 是光标位置（col 是 rune 下标，不是字节）。
	row, col int
	// history 是已提交的输入，historyIdx == len(history) 表示在编辑新内容。
	history    []string
	historyIdx int
	// draft 保存「翻历史前正在编辑的内容」，翻回来时恢复。
	draft string
}

// NewEditor 创建空编辑器。
func NewEditor() *Editor {
	return &Editor{lines: [][]rune{{}}}
}

// SetText 用给定文本替换当前内容（多行用 \n 分隔）。
func (e *Editor) SetText(text string) {
	e.lines = nil
	for _, line := range strings.Split(text, "\n") {
		e.lines = append(e.lines, []rune(line))
	}
	if len(e.lines) == 0 {
		e.lines = [][]rune{{}}
	}
	e.row = len(e.lines) - 1
	e.col = len(e.lines[e.row])
}

// Text 返回当前输入的完整文本。
func (e *Editor) Text() string {
	parts := make([]string, len(e.lines))
	for i, line := range e.lines {
		parts[i] = string(line)
	}
	return strings.Join(parts, "\n")
}

// IsEmpty 报告输入框是否为空。
func (e *Editor) IsEmpty() bool {
	return len(e.lines) == 1 && len(e.lines[0]) == 0
}

// Cursor 返回光标所在的行列。
func (e *Editor) Cursor() (row, col int) { return e.row, e.col }

// CursorColumn 返回光标在整段文本里的显示列位置，
// 用于把硬件光标放到正确位置（多行时要先算出前面行的行数）。
func (e *Editor) CursorColumn() int {
	if e.row < 0 || e.row >= len(e.lines) {
		return 0
	}
	return StringWidth(string(e.lines[e.row][:e.col]))
}

// Clear 清空输入并把光标复位。
func (e *Editor) Clear() {
	e.lines = [][]rune{{}}
	e.row, e.col = 0, 0
}

// Insert 在当前光标处插入一段文本（可含换行）。
func (e *Editor) Insert(text string) {
	if text == "" {
		return
	}
	// 粘贴的多行内容要拆成多行插入，而不是塞进一行。
	//
	// 必须先剥掉 \r：Windows 剪贴板是 \r\n，行内残留的 \r 会让终端
	// 回到列 0，随后 ClearToEnd 把整行擦掉——粘贴后内容「消失」。
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	parts := strings.Split(text, "\n")
	line := e.lines[e.row]
	head := append([]rune{}, line[:e.col]...)
	tail := append([]rune{}, line[e.col:]...)

	if len(parts) == 1 {
		merged := append(head, []rune(parts[0])...)
		merged = append(merged, tail...)
		e.lines[e.row] = merged
		e.col += len([]rune(parts[0]))
		return
	}

	// 多行：首段接在当前行光标前，末段接在光标后，中间整行插入。
	var newLines [][]rune
	newLines = append(newLines, append(head, []rune(parts[0])...))
	for _, mid := range parts[1 : len(parts)-1] {
		newLines = append(newLines, []rune(mid))
	}
	last := append([]rune(parts[len(parts)-1]), tail...)
	newLines = append(newLines, last)

	rest := append([][]rune{}, e.lines[e.row+1:]...)
	e.lines = append(append(e.lines[:e.row], newLines...), rest...)
	e.row += len(newLines) - 1
	e.col = len([]rune(parts[len(parts)-1]))
}

// NewLine 在光标处换行（Enter / Shift+Enter）。
func (e *Editor) NewLine() {
	line := e.lines[e.row]
	head := append([]rune{}, line[:e.col]...)
	tail := append([]rune{}, line[e.col:]...)
	e.lines[e.row] = head
	e.lines = append(e.lines[:e.row+1], append([][]rune{tail}, e.lines[e.row+1:]...)...)
	e.row++
	e.col = 0
}

// Backspace 删除光标前一个字符。
func (e *Editor) Backspace() {
	if e.col > 0 {
		line := e.lines[e.row]
		e.lines[e.row] = append(line[:e.col-1], line[e.col:]...)
		e.col--
		return
	}
	// 行首退格：与上一行合并。
	if e.row > 0 {
		prev := e.lines[e.row-1]
		cur := e.lines[e.row]
		e.col = len(prev)
		e.lines[e.row-1] = append(prev, cur...)
		e.lines = append(e.lines[:e.row], e.lines[e.row+1:]...)
		e.row--
	}
}

// Delete 删除光标处的一个字符（Delete 键）。
func (e *Editor) Delete() {
	line := e.lines[e.row]
	if e.col < len(line) {
		e.lines[e.row] = append(line[:e.col], line[e.col+1:]...)
		return
	}
	// 行尾删除：与下一行合并。
	if e.row < len(e.lines)-1 {
		e.lines[e.row] = append(line, e.lines[e.row+1]...)
		e.lines = append(e.lines[:e.row+1], e.lines[e.row+2:]...)
	}
}

// MoveLeft 光标左移（行首时移到上一行末尾）。
func (e *Editor) MoveLeft() {
	if e.col > 0 {
		e.col--
		return
	}
	if e.row > 0 {
		e.row--
		e.col = len(e.lines[e.row])
	}
}

// MoveRight 光标右移（行尾时移到下一行开头）。
func (e *Editor) MoveRight() {
	if e.col < len(e.lines[e.row]) {
		e.col++
		return
	}
	if e.row < len(e.lines)-1 {
		e.row++
		e.col = 0
	}
}

// MoveUp 光标上移。在最上面一行时改为翻历史。
func (e *Editor) MoveUp() bool {
	if e.row > 0 {
		e.row--
		e.clampCol()
		return true
	}
	return e.historyPrev()
}

// MoveDown 光标下移。在最下面一行时改为翻历史。
func (e *Editor) MoveDown() bool {
	if e.row < len(e.lines)-1 {
		e.row++
		e.clampCol()
		return true
	}
	return e.historyNext()
}

// MoveLineStart 光标到行首。
func (e *Editor) MoveLineStart() { e.col = 0 }

// MoveLineEnd 光标到行尾。
func (e *Editor) MoveLineEnd() { e.col = len(e.lines[e.row]) }

// DeleteWordBackward 删除光标前一个词（Ctrl+W）。
//
// 「词」按 unicode 字母/数字/汉字划分：这两类在写提示词时
// 是最自然的删除单位。
func (e *Editor) DeleteWordBackward() {
	if e.col == 0 {
		e.Backspace()
		return
	}
	line := e.lines[e.row]
	start := e.col
	// 先跳过左侧的非词字符。
	for start > 0 && !isWordRune(line[start-1]) {
		start--
	}
	// 再跳过词字符。
	for start > 0 && isWordRune(line[start-1]) {
		start--
	}
	e.lines[e.row] = append(line[:start], line[e.col:]...)
	e.col = start
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}

// clampCol 保证光标不超出当前行的长度。
func (e *Editor) clampCol() {
	if e.col > len(e.lines[e.row]) {
		e.col = len(e.lines[e.row])
	}
}

// Commit 把当前内容记入历史并清空编辑器，返回提交的文本。
func (e *Editor) Commit() string {
	text := e.Text()
	trimmed := strings.TrimSpace(text)
	if trimmed != "" {
		e.history = append(e.history, text)
	}
	e.historyIdx = len(e.history)
	e.draft = ""
	e.Clear()
	return text
}

// historyPrev 切到上一条历史，返回是否有变化。
func (e *Editor) historyPrev() bool {
	if len(e.history) == 0 || e.historyIdx == 0 {
		return false
	}
	// 第一次翻历史时，把当前位置的内容存成草稿，回来时恢复。
	if e.historyIdx == len(e.history) {
		e.draft = e.Text()
	}
	e.historyIdx--
	e.SetText(e.history[e.historyIdx])
	return true
}

// historyNext 切到下一条历史；已到最后时恢复草稿。
func (e *Editor) historyNext() bool {
	if e.historyIdx >= len(e.history) {
		return false
	}
	e.historyIdx++
	if e.historyIdx == len(e.history) {
		e.SetText(e.draft)
	} else {
		e.SetText(e.history[e.historyIdx])
	}
	return true
}

// runeOffsetAt 把 (row, col) 换算成整段文本里的 rune 下标。
//
// 补全需要它：composer.TokenAt 用的是整段输入的下标，
// 而编辑器内部按行列存储。
func (e *Editor) runeOffsetAt(row, col int) int {
	if row < 0 {
		return 0
	}
	if row > len(e.lines) {
		row = len(e.lines)
	}
	offset := 0
	for i := 0; i < row && i < len(e.lines); i++ {
		offset += len(e.lines[i]) + 1 // +1 是换行
	}
	if row < len(e.lines) {
		if col > len(e.lines[row]) {
			col = len(e.lines[row])
		}
		offset += col
	}
	return offset
}

// ReplaceRange 把整段文本里 [start, end) 这一段替换成 text，并把光标放到替换末尾。
//
// 补全用它：候选替换的是「触发符之后到光标」这一截，
// 触发符本身要保留（`/help` 里的 `/` 不能被候选吃掉）。
func (e *Editor) ReplaceRange(start, end int, text string) {
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	full := []rune(e.Text())
	if start > len(full) {
		start = len(full)
	}
	if end > len(full) {
		end = len(full)
	}
	replaced := string(full[:start]) + text + string(full[end:])
	e.SetText(replaced)
	// 光标落到替换内容的末尾。
	caret := start + len([]rune(text))
	e.SetCaretOffset(caret)
}

// SetCaretOffset 把光标放到整段文本的指定 rune 下标处。
func (e *Editor) SetCaretOffset(offset int) {
	if offset < 0 {
		offset = 0
	}
	for row := 0; row < len(e.lines); row++ {
		lineLen := len(e.lines[row])
		if offset <= lineLen {
			e.row, e.col = row, offset
			return
		}
		offset -= lineLen + 1 // 换行
	}
	// 超出末尾：落到最后一行末尾。
	e.row = len(e.lines) - 1
	e.col = len(e.lines[e.row])
}
