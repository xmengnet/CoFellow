package tui

import (
	"strings"
)

// 终端里的 Markdown 渲染（轻量版）。
//
// 目标不是完整渲染：终端只有 SGR 与字符网格，表格、图片、嵌套引用都
// 收益很低。这里只处理「让长答案可读」的几类：
//
//   - 代码块：整块套背景色，内容原样保留（不解析里面的 Markdown）；
//   - 行内代码：反引号内用醒目色；
//   - 标题：加粗 + 颜色，去掉 `#`；
//   - 列表：`-` / `*` 换成圆点，保持缩进；
//   - 加粗 / 斜体：只处理最常见的一层，嵌套交给原样输出。
//
// 与桌面端的差别是有意的：那边有 Web/手机端共用的完整 Markdown 渲染器，
// 终端这边受限于「一行只能是字符 + SGR」，过度解析反而会吃掉用户
// 想看到的原文。

// MarkdownStyle 是一组渲染样式。
type MarkdownStyle struct {
	CodeBlockBg string // 代码块底色（SGR 背景色）
	InlineCode  string // 行内代码前景色
	Heading     string // 标题样式
	Bold        string // 加粗
	Italic      string // 斜体
	Quote       string // 引用块
	Bullet      string // 列表符号
}

// DefaultMarkdownStyle 是默认样式。
//
// 用 256 色而不是真彩色：真彩色在部分终端（尤其旧版 Windows Terminal
// 与某些 SSH 客户端）会降级成不可读的高对比色。
func DefaultMarkdownStyle() MarkdownStyle {
	return MarkdownStyle{
		CodeBlockBg: "\x1b[48;5;236m",
		InlineCode:  FgYellow,
		Heading:     FgCyan + Bold,
		Bold:        Bold,
		Italic:      Italic,
		Quote:       FgGray,
		Bullet:      FgCyan,
	}
}

// RenderMarkdown 把 Markdown 文本渲染成终端行。
//
// width 是可用列数；每行都保证不超过它。
func RenderMarkdown(text string, width int, style MarkdownStyle) []string {
	if text == "" {
		return nil
	}
	var out []string
	inFence := false
	fenceLang := ""

	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, "\r")

		// 代码围栏：进出都不渲染围栏本身，只标一个角标。
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "```") {
			if !inFence {
				inFence = true
				fenceLang = strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
				label := "代码"
				if fenceLang != "" {
					label = fenceLang
				}
				out = append(out, style.Quote+"┌ "+label+Reset)
				continue
			}
			inFence = false
			fenceLang = ""
			out = append(out, style.Quote+"└"+Reset)
			continue
		}

		if inFence {
			// 代码块内容原样保留：不解析 Markdown，也不再包 Markdown 样式。
			for _, wrapped := range Wrap(line, max(1, width-2)) {
				out = append(out, style.CodeBlockBg+" "+PadRight(wrapped, max(1, width-2))+" "+Reset)
			}
			continue
		}

		out = append(out, renderMarkdownLine(line, width, style)...)
	}
	// 围栏没闭合时补一个收尾，避免最后一行看起来像正文。
	if inFence {
		out = append(out, style.Quote+"└"+Reset)
	}
	return out
}

// renderMarkdownLine 渲染一行非代码内容。
func renderMarkdownLine(line string, width int, style MarkdownStyle) []string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return []string{""}
	}

	// 标题：`#` 数量决定层级，去掉前缀后加粗上色。
	if level, title := headingText(trimmed); level > 0 {
		prefix := ""
		if level <= 2 {
			prefix = strings.Repeat("▌", max(1, 3-level))
		}
		styled := style.Heading + prefix + title + Reset
		return Wrap(styled, width)
	}

	// 引用：`>` 换成竖线。
	if strings.HasPrefix(trimmed, ">") {
		body := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
		return Wrap(style.Quote+"│ "+body+Reset, width)
	}

	// 列表：`-` / `*` / `+` 换成圆点，保留缩进。
	if indent, marker, body := listItem(line); marker != "" {
		pad := strings.Repeat(" ", indent)
		return Wrap(pad+style.Bullet+"• "+Reset+inlineMarkdown(body, style), width)
	}

	return Wrap(inlineMarkdown(line, style), width)
}

// headingText 解析标题行，返回层级与正文。
func headingText(line string) (level int, title string) {
	n := 0
	for n < len(line) && line[n] == '#' {
		n++
	}
	if n == 0 || n > 6 {
		return 0, ""
	}
	// `#标题` 不是合法 Markdown 标题，要求 `#` 后有空格。
	if n < len(line) && line[n] != ' ' {
		return 0, ""
	}
	return n, strings.TrimSpace(line[n:])
}

// listItem 解析列表行，返回缩进、标记与正文。
func listItem(line string) (indent int, marker, body string) {
	i := 0
	for i < len(line) && line[i] == ' ' {
		i++
	}
	if i >= len(line) {
		return 0, "", ""
	}
	switch line[i] {
	case '-', '*', '+':
		if i+1 < len(line) && line[i+1] == ' ' {
			return i, string(line[i]), strings.TrimSpace(line[i+2:])
		}
	}
	return 0, "", ""
}

// inlineMarkdown 处理行内样式：`code`、**bold**、*italic*。
//
// 顺序很重要：先处理反引号（里面的 `*` 不该被当成加粗），
// 再处理加粗（`**` 必须先于 `*`，否则 `**x**` 会被拆成两个斜体）。
func inlineMarkdown(line string, style MarkdownStyle) string {
	var b strings.Builder
	i := 0
	for i < len(line) {
		// 行内代码
		if line[i] == '`' {
			if end := strings.IndexByte(line[i+1:], '`'); end >= 0 {
				code := line[i+1 : i+1+end]
				b.WriteString(style.InlineCode + code + Reset)
				i += end + 2
				continue
			}
		}
		// 加粗：** 先于 *
		if strings.HasPrefix(line[i:], "**") {
			if end := strings.Index(line[i+2:], "**"); end >= 0 {
				b.WriteString(style.Bold + line[i+2:i+2+end] + Reset)
				i += end + 4
				continue
			}
		}
		// 斜体：单个 *，且不与 ** 冲突（上面已处理）
		if line[i] == '*' && !strings.HasPrefix(line[i:], "**") {
			if end := strings.IndexByte(line[i+1:], '*'); end >= 0 {
				b.WriteString(style.Italic + line[i+1:i+1+end] + Reset)
				i += end + 2
				continue
			}
		}
		b.WriteByte(line[i])
		i++
	}
	return b.String()
}

// RenderDiff 把 unified diff 渲染成带颜色的行。
//
// 只认三种前缀（`+` / `-` / ` `）与 `@@` 块头：
// diff 本身没有歧义，全部解析反而容易把代码里的 `+++` 误判成文件头。
func RenderDiff(text string, width int) []string {
	if text == "" {
		return nil
	}
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		var styled string
		switch {
		case strings.HasPrefix(line, "@@"):
			styled = FgCyan + line + Reset
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			// 文件头不是增删行，用灰色区分。
			styled = FgGray + line + Reset
		case strings.HasPrefix(line, "+"):
			styled = FgGreen + line + Reset
		case strings.HasPrefix(line, "-"):
			styled = FgRed + line + Reset
		default:
			styled = line
		}
		out = append(out, Wrap(styled, width)...)
	}
	return out
}
