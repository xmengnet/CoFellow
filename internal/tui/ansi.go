package tui

import (
	"strconv"
	"strings"
)

// ANSI 转义序列的生成与剥离。
//
// 渲染器只需要两类序列：SGR（颜色/样式，以 'm' 结尾）和光标移动。
// 不引入完整的 ANSI 库：我们的输出是自己生成的，输入只有「已有样式
// 的字符串」一种，覆盖到 SGR 就够了。

// 常用 SGR 序列。用常量而不是 fmt 拼接：这些在每帧渲染里被反复写，
// 字符串拼接会拖慢热路径。
const (
	Reset     = "\x1b[0m"
	Bold      = "\x1b[1m"
	Dim       = "\x1b[2m"
	Italic    = "\x1b[3m"
	Underline = "\x1b[4m"

	// 前景色（16 色）
	FgBlack   = "\x1b[30m"
	FgRed     = "\x1b[31m"
	FgGreen   = "\x1b[32m"
	FgYellow  = "\x1b[33m"
	FgBlue    = "\x1b[34m"
	FgMagenta = "\x1b[35m"
	FgCyan    = "\x1b[36m"
	FgWhite   = "\x1b[37m"
	FgGray    = "\x1b[90m"

	// 光标控制
	CursorUp   = "\x1b[A"
	CursorDown = "\x1b[B"
	CursorHome = "\x1b[H"
	ClearLine  = "\x1b[2K" // 清整行
	// ClearToEnd 从光标处清到行尾（CSI 0K）。
	//
	// 差量渲染必须用它而不是 ClearLine：先写新内容再清整行会把刚写的
	// 内容一起擦掉——实测表现为「输入后什么都不显示」。
	ClearToEnd  = "\x1b[K"
	ClearScreen = "\x1b[2J"
	ClearBelow  = "\x1b[0J"
	HideCursor  = "\x1b[?25l"
	ShowCursor  = "\x1b[?25h"
	CarriageRet = "\r"
	NewLine     = "\r\n"
)

// StripANSI 去掉字符串里的 SGR 序列，保留可见文本。
//
// 只处理以 'm' 结尾的 CSI：渲染器自己只产出 SGR，正文里出现的
// 方括号（如 "[x]"）不能被误伤。
func StripANSI(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && s[j] != 'm' {
				j++
			}
			if j < len(s) {
				i = j
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ansiSeqLen 返回从 s[0]（ESC）开始的一条 ANSI 序列的字节长度。
//
// 只认 CSI（ESC [ ... 终止字节）与两字节的 ESC x 形式；认不出时按 1 处理，
// 保证调用方至少能前进，不会死循环。
func ansiSeqLen(s string) int {
	if len(s) == 0 || s[0] != 0x1b {
		return 1
	}
	if len(s) == 1 {
		return 1
	}
	if s[1] != '[' {
		return 2 // ESC + 单字节（如 ESC c 复位）
	}
	for i := 2; i < len(s); i++ {
		// CSI 的终止字节在 0x40..0x7e 之间。
		if s[i] >= 0x40 && s[i] <= 0x7e {
			return i + 1
		}
	}
	return len(s)
}

// IsStyled 判断字符串是否已包含 SGR 序列。
func IsStyled(s string) bool {
	return strings.ContainsRune(s, '\x1b')
}

// MergeStyle 在已有样式外面套一层样式，避免内层 Reset 提前关掉外层。
//
// 纯字符串拼接做不到这一点：`\x1b[1m` + `粗\x1b[0m细` + `\x1b[0m`
// 会让「细」部分丢掉加粗。所以内层的每个 Reset 都要重新打开外层样式。
func MergeStyle(style, s string) string {
	if style == "" || s == "" {
		return s
	}
	// 内层每个 Reset 之后补一次外层样式，末尾再统一 Reset。
	patched := strings.ReplaceAll(s, Reset, Reset+style)
	return style + patched + Reset
}

// CursorToColumn 生成「移动到绝对列」的序列（1-based）。
func CursorToColumn(col int) string {
	if col <= 0 {
		col = 1
	}
	return "\x1b[" + strconv.Itoa(col) + "G"
}

// CursorMoveUp 生成「上移 n 行」的序列。
func CursorMoveUp(n int) string {
	if n <= 0 {
		return ""
	}
	return "\x1b[" + strconv.Itoa(n) + "A"
}

// CursorMoveDown 生成「下移 n 行」的序列。
func CursorMoveDown(n int) string {
	if n <= 0 {
		return ""
	}
	return "\x1b[" + strconv.Itoa(n) + "B"
}

// BeginSynchronizedUpdate / EndSynchronizedUpdate 是 DECSET 2026：
// 终端在两次调用之间不做中间重绘，避免闪烁。不支持该序列的终端会忽略。
const (
	BeginSynchronizedUpdate = "\x1b[?2026h"
	EndSynchronizedUpdate   = "\x1b[?2026l"
)

// BeginBracketedPaste / EndBracketedPaste 是 DECSET 2004：
// 开启后终端把粘贴内容包在 \x1b[200~ … \x1b[201~ 之间。
// 没有它时多行粘贴会被当成多次回车，每行都触发一次提交。
const (
	BeginBracketedPaste = "\x1b[?2004h"
	EndBracketedPaste   = "\x1b[?2004l"
)
