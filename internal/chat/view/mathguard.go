package view

import (
	"strings"
)

// 本文件移植 Web 端（packages/ui/src/components/ai-elements/message.tsx 的
// normalizeMessageSingleDollarMath 一族）的单美元公式消毒规则。
//
// 为什么需要：开了 ExtDollarMath 之后，`export PATH=$PATH:$HOME/bin` 这种正文会被
// MyGo 的宽松启发式判成公式 `PATH:`，在编程助手里会随机冒出一段斜体/红字。
// Web 端早就踩过同一个坑，这里按同样的判据把「不像公式」的 `$` 转义成 `\$`
// （MyGo 能正确还原成字面 `$`），让真正的公式照常解析。
//
// 判据（与 Web 一致）：
//  1. 内容是紧凑的（首尾无空白、不含换行）；
//  2. 且满足三者之一：含 TeX 命令（\alpha）、含数学符号（^ _ = + 等）、
//     或整段是无空白的简单标识符（x / xy / 3.14）。
//
// 另外单独处理 `$5-$10` 这类紧凑价格区间：第二个 `$` 会被当成闭合符，
// 必须只转义第一个 `$`。

// isEscapedMarkdownChar 报告 index 处的字符是否被反斜杠转义（奇数个 \）。
func isEscapedMarkdownChar(text string, index int) bool {
	slashes := 0
	for i := index - 1; i >= 0 && text[i] == '\\'; i-- {
		slashes++
	}
	return slashes%2 == 1
}

// isSingleDollarDelimiter 判断 index 处的 `$` 是否是单美元定界符。
// 排除 `$$`（块级）与被转义的 `\$`。
func isSingleDollarDelimiter(text string, index int) bool {
	if index < 0 || index >= len(text) || text[index] != '$' {
		return false
	}
	if index > 0 && text[index-1] == '$' {
		return false
	}
	if index+1 < len(text) && text[index+1] == '$' {
		return false
	}
	return !isEscapedMarkdownChar(text, index)
}

// findClosingSingleDollar 从 start 起找下一个单美元定界符；找不到返回 -1。
func findClosingSingleDollar(text string, start int) int {
	for i := start; i < len(text); i++ {
		if isSingleDollarDelimiter(text, i) {
			return i
		}
	}
	return -1
}

// isLikelySingleDollarMath 判断 `$…$` 里的内容是否真的是公式。
func isLikelySingleDollarMath(content string) bool {
	if content == "" || content != strings.TrimSpace(content) || strings.ContainsAny(content, "\r\n") {
		return false
	}
	if hasTeXCommand(content) || hasMathSyntax(content) {
		return true
	}
	// 无空白的简单标识符，如 $x$ / $xy$ / $3.14$。
	if !strings.ContainsAny(content, " \t") && isSimpleMathIdentifier(content) {
		return true
	}
	return false
}

// hasTeXCommand 判断是否含 `\alpha` 这类 TeX 命令。
func hasTeXCommand(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			continue
		}
		if i+1 < len(s) && isASCIILetter(s[i+1]) {
			return true
		}
	}
	return false
}

// hasMathSyntax 判断是否含数学符号。
func hasMathSyntax(s string) bool {
	const symbols = `\{}^_=+-*/<>|()[]` + "∇∂∫∑√∞≈≠≤≥±×÷πΠ"
	if strings.ContainsAny(s, symbols) {
		return true
	}
	// 希腊字母区间：α-ω 与 Α-Ω（UTF-8 多字节，逐个 rune 判断）。
	for _, r := range s {
		if (r >= 0x03B1 && r <= 0x03C9) || (r >= 0x0391 && r <= 0x03A9) {
			return true
		}
	}
	return false
}

// isSimpleMathIdentifier 匹配单个字母、2–3 个字符的标识符，或数字。
func isSimpleMathIdentifier(s string) bool {
	if s == "" {
		return false
	}
	// \d+(\.\d+)?
	if isAllDigits(s) {
		return true
	}
	if i := strings.IndexByte(s, '.'); i > 0 {
		if isAllDigits(s[:i]) && isAllDigits(s[i+1:]) && i+1 < len(s) {
			return true
		}
	}
	if len(s) == 1 && isASCIILetter(s[0]) {
		return true
	}
	if len(s) >= 2 && len(s) <= 3 && isASCIILetter(s[0]) {
		for i := 1; i < len(s); i++ {
			if !isASCIILetter(s[i]) && !isASCIIDigit(s[i]) {
				return false
			}
		}
		return true
	}
	return false
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isASCIIDigit(s[i]) {
			return false
		}
	}
	return true
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }

// isCompactCurrencyRangePrefix 匹配 `5-` / `1,000.50*` 这类价格区间前缀。
func isCompactCurrencyRangePrefix(content string) bool {
	if content == "" {
		return false
	}
	last := content[len(content)-1]
	if last != '+' && last != '-' && last != '*' && last != '/' {
		return false
	}
	num := content[:len(content)-1]
	if num == "" {
		return false
	}
	// 去掉千分位逗号后必须是数字。
	digits := strings.ReplaceAll(num, ",", "")
	if !isAllDigits(digits) {
		// 允许 .5 这种省略前导零的写法。
		if strings.HasPrefix(digits, ".") && isAllDigits(digits[1:]) {
			return true
		}
		return false
	}
	return true
}

// isCurrencyAmountStart 匹配紧跟闭合符之后是否像金额（数字或 .数字）。
func isCurrencyAmountStart(rest string) bool {
	if rest == "" {
		return false
	}
	if isASCIIDigit(rest[0]) {
		return true
	}
	return rest[0] == '.' && len(rest) > 1 && isASCIIDigit(rest[1])
}

// normalizeSingleDollarInText 处理一行普通文本里的单美元公式。
func normalizeSingleDollarInText(text string) string {
	if !strings.Contains(text, "$") {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if !isSingleDollarDelimiter(text, i) {
			b.WriteByte(text[i])
			continue
		}
		closing := findClosingSingleDollar(text, i+1)
		if closing == -1 {
			b.WriteByte(text[i])
			continue
		}
		content := text[i+1 : closing]
		if isCompactCurrencyRangePrefix(content) && isCurrencyAmountStart(text[closing+1:]) {
			// `$5-$10`：第二个 `$` 不是闭合符，只转义当前这个。
			b.WriteString(`\$`)
			continue
		}
		if isLikelySingleDollarMath(content) {
			b.WriteString(text[i : closing+1])
			i = closing
			continue
		}
		// 像 `$HOME ... $PATH` 这类普通文本：只转义当前 `$`，让后面的 `$` 继续按原文扫描。
		b.WriteString(`\$`)
	}
	return b.String()
}

// normalizeSingleDollarOutsideInlineCode 跳过行内代码（`...`）后再消毒。
func normalizeSingleDollarOutsideInlineCode(line string) string {
	var b strings.Builder
	b.Grow(len(line))
	cursor := 0
	for cursor < len(line) {
		codeStart := strings.IndexByte(line[cursor:], '`')
		if codeStart == -1 {
			b.WriteString(normalizeSingleDollarInText(line[cursor:]))
			break
		}
		codeStart += cursor
		b.WriteString(normalizeSingleDollarInText(line[cursor:codeStart]))

		fenceEnd := codeStart + 1
		for fenceEnd < len(line) && line[fenceEnd] == '`' {
			fenceEnd++
		}
		marker := line[codeStart:fenceEnd]
		codeEnd := strings.Index(line[fenceEnd:], marker)
		if codeEnd == -1 {
			// 未闭合的行内代码：剩余部分整体当普通文本处理。
			b.WriteString(normalizeSingleDollarInText(line[codeStart:]))
			break
		}
		codeEnd += fenceEnd
		b.WriteString(line[codeStart : codeEnd+len(marker)])
		cursor = codeEnd + len(marker)
	}
	return b.String()
}

// markdownFence 返回该行是否为代码围栏，以及围栏字符与长度。
// 与 Web 的 markdownFencePattern（`^(?: {0,3})(`{3,}|~{3,})`）一致。
func markdownFence(line string) (marker byte, length int, ok bool) {
	start := 0
	for start < len(line) && start < 3 && line[start] == ' ' {
		start++
	}
	if start >= len(line) {
		return 0, 0, false
	}
	ch := line[start]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	n := 0
	for start+n < len(line) && line[start+n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	return ch, n, true
}

// NormalizeSingleDollarMath 是入口：整篇 Markdown 的单美元公式消毒。
//
// 只在含 `$` 时处理；代码块（围栏）与行内代码一律原样保留——
// 那里面的 `$` 可能是 shell 变量或真正的源码，不能被改写。
func NormalizeSingleDollarMath(markdown string) string {
	if !strings.Contains(markdown, "$") {
		return markdown
	}
	var b strings.Builder
	b.Grow(len(markdown))

	var fenceMarker byte
	var fenceLen int
	inFence := false

	cursor := 0
	for cursor <= len(markdown) {
		nl := strings.IndexByte(markdown[cursor:], '\n')
		var line string
		if nl == -1 {
			line = markdown[cursor:]
		} else {
			line = markdown[cursor : cursor+nl]
		}

		if inFence {
			b.WriteString(line)
			if marker, n, ok := markdownFence(line); ok && marker == fenceMarker && n >= fenceLen {
				inFence = false
			}
		} else {
			b.WriteString(normalizeSingleDollarOutsideInlineCode(line))
			if marker, n, ok := markdownFence(line); ok {
				inFence = true
				fenceMarker, fenceLen = marker, n
			}
		}

		if nl == -1 {
			break
		}
		b.WriteByte('\n')
		cursor += nl + 1
	}
	return b.String()
}
