// Package tui 是终端客户端的内联渲染器。
//
// 设计来源是 PiG（github.com/MichaelKinsy/PiG，它是 Pi 的 Go 移植）的
// tui 包：**内联流式渲染 + 差量重绘**，而不是 alt-screen 全屏。
//
// 为什么不用现成的 TUI 框架（bubbletea / tview / tcell）：
//
//  1. 滚轮与终端原生文本选择互斥。开启 mouse reporting 后，终端就不再
//     自己处理拖选，用户没法复制命令和代码——这是 coding agent 的刚需。
//  2. 终端回滚区对应用不透明。会话几千行后，滚出屏幕的内容框架看不见，
//     做不了「折叠历史消息」「跳到上一个提问」。
//  3. 全量 View() 与流式 token 冲突：每个字符触发整屏重解析，性能会崩。
//
// 内联渲染用 "\r\n" 追加新行，终端自然向上滚动，历史沉入**终端原生
// scrollback**。退出后仍可用滚轮 / Shift+PageUp 翻阅，拖选不受影响。
//
// 本包不依赖 internal/ui（桌面端）与任何 HTTP 层，只依赖标准库与
// 终端底层库，因此可以单独测试、单独复用。
package tui

import (
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// StringWidth 返回字符串在终端里占用的列数（CJK/emoji 算两列）。
//
// 终端宽度不等于字符数：一个汉字占 2 列，组合字符占 0 列。
// 所有「这一行能否放下」「光标该移到第几列」都必须走这里，
// 否则中文界面会整体错位。
func StringWidth(s string) int {
	if s == "" {
		return 0
	}
	// 已经含 ANSI 序列时先剥掉：转义序列不占列，但它们里面的数字
	// 会被 runewidth 当成可见字符算进去。
	if strings.ContainsRune(s, '\x1b') {
		s = StripANSI(s)
	}
	return runewidth.StringWidth(s)
}

// Truncate 把字符串截断到至多 width 列，超出时以省略号结尾。
//
// 不会切断宽字符：如果一个汉字只能占一半（剩余 1 列），
// 就直接停止，宁可少一列也不输出半个字导致的错位。
func Truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if StringWidth(s) <= width {
		return s
	}
	const ellipsis = "…"
	budget := width - runewidth.StringWidth(ellipsis)
	if budget <= 0 {
		return ellipsis
	}
	var b strings.Builder
	used := 0
	for _, r := range StripANSI(s) {
		w := runewidth.RuneWidth(r)
		if used+w > budget {
			break
		}
		b.WriteRune(r)
		used += w
	}
	b.WriteString(ellipsis)
	return b.String()
}

// PadRight 在右侧补空格到 width 列（已超宽则原样返回）。
func PadRight(s string, width int) string {
	gap := width - StringWidth(s)
	if gap <= 0 {
		return s
	}
	return s + strings.Repeat(" ", gap)
}

// Wrap 按显示宽度换行，返回多行。
//
// 三条规则：
//   - 认得宽字符（CJK 算两列）与 ANSI 序列（不占列、不拆开）；
//   - 西文尽量在空格处断开，不把单词劈成两半；
//   - 中文没有空格，按列硬断。
func Wrap(s string, width int) []string {
	if width <= 0 {
		return []string{s}
	}
	if StringWidth(s) <= width {
		return []string{s}
	}

	var lines []string
	var cur strings.Builder
	curWidth := 0
	// lastSpace 是当前行最后一个空格在 cur 里的字节偏移（-1 表示没有）。
	// 溢出时优先在这里断开，把空格之后的部分挪到下一行。
	lastSpace := -1

	flush := func() {
		lines = append(lines, cur.String())
		cur.Reset()
		curWidth = 0
		lastSpace = -1
	}

	for i := 0; i < len(s); {
		// ANSI 序列整体搬运：它不占列，而且**绝不能被拆到两行里**——
		// 拆开后终端会把后半截当普通字符打印出来（例如 `\x1b[2m` 被拆成
		// `\x1b[2` 和 `m`，屏幕上就多出一个 m）。
		if s[i] == 0x1b {
			n := ansiSeqLen(s[i:])
			cur.WriteString(s[i : i+n])
			i += n
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		w := runewidth.RuneWidth(r)

		if curWidth+w > width && curWidth > 0 {
			if lastSpace > 0 && r != ' ' {
				// 在最后一个空格处断开：空格留在上一行，之后的内容挪到下一行。
				full := cur.String()
				head, tail := full[:lastSpace], full[lastSpace+1:]
				lines = append(lines, head)
				cur.Reset()
				cur.WriteString(tail)
				curWidth = StringWidth(tail)
				lastSpace = -1
			} else {
				flush()
			}
		}

		if r == ' ' {
			lastSpace = cur.Len()
		}
		cur.WriteRune(r)
		curWidth += w
		i += size
	}
	if cur.Len() > 0 {
		lines = append(lines, cur.String())
	}
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
}
