package components

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// DiffLineKind 差异行类型
type DiffLineKind int

const (
	DiffLineContext DiffLineKind = iota
	DiffLineAdded
	DiffLineRemoved
	DiffLineHunk
	DiffLineHeader
)

// DiffLineItem 结构化解析后的单行 Diff
type DiffLineItem struct {
	Kind    DiffLineKind
	OldNum  int    // -1 表示无行号
	NewNum  int    // -1 表示无行号
	Content string // 剥离前导符号后的纯文本代码
	Raw     string // 原始文本
}

var hunkRegex = regexp.MustCompile(`^@@\s+-(\d+)(?:,\d+)?\s+\+(\d+)(?:,\d+)?\s+@@(.*)$`)

// ParseDiffLines 解析 unified diff 字符串，提取行号与状态
func ParseDiffLines(diffText string) []DiffLineItem {
	rawLines := strings.Split(diffText, "\n")
	items := make([]DiffLineItem, 0, len(rawLines))

	oldLine := 1
	newLine := 1

	for _, line := range rawLines {
		if strings.TrimRight(line, "\r") == "" && len(items) == 0 {
			continue
		}

		// 1. 检查 Hunk Header (@@ -12,5 +12,7 @@)
		if strings.HasPrefix(line, "@@") {
			matches := hunkRegex.FindStringSubmatch(line)
			if len(matches) >= 3 {
				if o, err := strconv.Atoi(matches[1]); err == nil {
					oldLine = o
				}
				if n, err := strconv.Atoi(matches[2]); err == nil {
					newLine = n
				}
			}
			items = append(items, DiffLineItem{
				Kind:    DiffLineHunk,
				OldNum:  -1,
				NewNum:  -1,
				Content: line,
				Raw:     line,
			})
			continue
		}

		// 2. 检查文件头 (--- a/... 或 +++ b/...)
		if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") {
			items = append(items, DiffLineItem{
				Kind:    DiffLineHeader,
				OldNum:  -1,
				NewNum:  -1,
				Content: line,
				Raw:     line,
			})
			continue
		}

		// 3. 检查增/删/上下文行
		switch {
		case strings.HasPrefix(line, "+"):
			content := line[1:]
			items = append(items, DiffLineItem{
				Kind:    DiffLineAdded,
				OldNum:  -1,
				NewNum:  newLine,
				Content: content,
				Raw:     line,
			})
			newLine++

		case strings.HasPrefix(line, "-"):
			content := line[1:]
			items = append(items, DiffLineItem{
				Kind:    DiffLineRemoved,
				OldNum:  oldLine,
				NewNum:  -1,
				Content: content,
				Raw:     line,
			})
			oldLine++

		case strings.HasPrefix(line, " "):
			content := line[1:]
			items = append(items, DiffLineItem{
				Kind:    DiffLineContext,
				OldNum:  oldLine,
				NewNum:  newLine,
				Content: content,
				Raw:     line,
			})
			oldLine++
			newLine++

		default:
			// 没有前导符号的普通行（如截断或上下文）
			items = append(items, DiffLineItem{
				Kind:    DiffLineContext,
				OldNum:  oldLine,
				NewNum:  newLine,
				Content: line,
				Raw:     line,
			})
			oldLine++
			newLine++
		}
	}

	return items
}

// DiffView 原生高保真差异对比自绘组件。
//
// 对齐原版 LightweightDiffPreview：
// 1. 固定宽度行号槽（Gutter），双列旧/新行号右对齐；
// 2. 左侧 3px Accent 颜色指示条（增加纯绿，删除纯红）；
// 3. 彻底剥离 unified diff 前导 `+/-` 符号，保持代码缩进和字符对齐；
// 4. Hunk 分隔条（`@@ ... @@`）以低调灰底呈现；
// 5. 使用主题令牌（Success/Error/Fill/Text 系列），深浅色自适应。
func DiffView(c *ui.Context, diffText string) {
	tk := theme.TokensOf(c)
	items := ParseDiffLines(diffText)

	if len(items) == 0 {
		ui.Row(c).FillWidth().Padding(12, 16).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			display.Text(c, "没有检测到文件变更差异", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		})
		return
	}

	// 外层框体：圆角细边框，铺满父级容器
	ui.Column(c).AlignSelf(ui.Stretch).Radius(tk.BorderRadiusSM).
		Background(tk.FillTertiary).Border(1, tk.BorderSecondary).Children(func() {
		for _, item := range items {
			line := item

			// 1. Hunk Header 特殊渲染
			if line.Kind == DiffLineHunk {
				ui.Row(c).FillWidth().Padding(4, 12).
					Background(tk.FillSecondary).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
					Children(func() {
						display.Text(c, line.Raw, display.TextProps{
							FontSize: FontCaption,
							Code:     true,
						}).TextColor(tk.TextTertiary).Selectable()
					})
				continue
			}

			// 2. 文件头 (--- / +++) 特殊渲染
			if line.Kind == DiffLineHeader {
				ui.Row(c).FillWidth().Padding(3, 12).
					Background(tk.FillQuaternary).
					Children(func() {
						display.Text(c, line.Raw, display.TextProps{
							FontSize: FontCaption,
							Code:     true,
							Strong:   true,
						}).TextColor(tk.TextSecondary).Selectable()
					})
				continue
			}

			// 3. 普通代码行（增/删/上下文）
			rowBg := ui.Transparent
			accentColor := ui.Transparent
			textFg := tk.Text
			numFg := tk.TextQuaternary

			switch line.Kind {
			case DiffLineAdded:
				rowBg = tk.SuccessFillTertiary
				accentColor = tk.Success
				textFg = tk.SuccessText
				numFg = tk.Success
			case DiffLineRemoved:
				rowBg = tk.ErrorFillTertiary
				accentColor = tk.Error
				textFg = tk.ErrorText
				numFg = tk.Error
			}

			ui.Row(c).FillWidth().Background(rowBg).Children(func() {
				// 左侧 3px Accent Bar
				ui.Box(c).Width(3).FillHeight().Background(accentColor)

				// Gutter: 旧行号 (32px) + 新行号 (32px)
				ui.Row(c).Width(68).FillHeight().PaddingX(4).
					BorderWidth(0, 1, 0, 0).BorderColor(tk.BorderSecondary).
					Background(tk.FillQuaternary).AlignItems(ui.Center).Gap(4).Children(func() {
					// 旧行号
					oldStr := ""
					if line.OldNum > 0 {
						oldStr = fmt.Sprintf("%d", line.OldNum)
					}
					ui.Row(c).Width(28).Justify(ui.End).Children(func() {
						display.Text(c, oldStr, display.TextProps{
							FontSize: FontCaption,
							Code:     true,
						}).TextColor(numFg)
					})

					// 新行号
					newStr := ""
					if line.NewNum > 0 {
						newStr = fmt.Sprintf("%d", line.NewNum)
					}
					ui.Row(c).Width(28).Justify(ui.End).Children(func() {
						display.Text(c, newStr, display.TextProps{
							FontSize: FontCaption,
							Code:     true,
						}).TextColor(numFg)
					})
				})

				// 代码内容区（去除前导 +/-/空格，保留真实代码缩进）
				codeText := line.Content
				if codeText == "" {
					codeText = " "
				}

				ui.Row(c).Grow(1).Basis(0).MinWidth(0).Padding(2, 8).Children(func() {
					display.Text(c, codeText, display.TextProps{
						FontSize: FontCaption,
						Code:     true,
					}).TextColor(textFg).Selectable()
				})
			})
		}
	})
}
