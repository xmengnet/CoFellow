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

// DiffViewOptions 控制差异视图的可选细节。
type DiffViewOptions struct {
	// HideFileHeaders 隐藏 `--- a/…` / `+++ b/…` 两行文件头。
	// 工具卡摘要已经写明文件名，卡内再重复一遍只是噪声；
	// 侧栏全文差异视图仍需要它来标明来源。
	HideFileHeaders bool
}

// DiffView 原生高保真差异对比自绘组件。
//
// 对齐原版 LightweightDiffPreview：
// 1. 固定宽度行号槽（Gutter），单列显示该行在对应侧的行号；
// 2. 左侧 2px Accent 颜色指示条（增加纯绿，删除纯红）；
// 3. 彻底剥离 unified diff 前导 `+/-` 符号，保持代码缩进和字符对齐；
// 4. Hunk 分隔条（`@@ ... @@`）以低调文字呈现；
// 5. 使用主题令牌（Success/Error/Fill/Text 系列），深浅色自适应。
func DiffView(c *ui.Context, diffText string) {
	DiffViewWith(c, diffText, DiffViewOptions{})
}

// DiffViewWith 是带选项的差异视图入口。
//
// 改造前是双行号槽 + 槽底色 + 槽分隔线 + 外框描边：一张 diff 里叠了
// 三层不同深浅的灰，主体反而不突出。现在只保留单列行号与行底色，
// 卡片本身就是外框，不再和调用方的容器套两层。
func DiffViewWith(c *ui.Context, diffText string, opts DiffViewOptions) {
	tk := theme.TokensOf(c)
	items := ParseDiffLines(diffText)

	if len(items) == 0 {
		ui.Row(c).FillWidth().Padding(12, 16).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			display.Text(c, "没有检测到文件变更差异", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		})
		return
	}

	// 外层框体：只有圆角与底色，不描边（深色下 BorderSecondary 不可见，
	// 浅色下描边又会和行底色抢边界）。
	ui.Column(c).AlignSelf(ui.Stretch).Radius(tk.BorderRadiusSM).
		Background(tk.FillQuaternary).Clip().Children(func() {
		for _, item := range items {
			line := item

			// 1. Hunk Header：弱色文字单独成行，不再铺灰底。
			if line.Kind == DiffLineHunk {
				ui.Row(c).FillWidth().Padding(4, 10).Children(func() {
					display.Text(c, line.Raw, display.TextProps{
						FontSize: FontCaption,
						Code:     true,
					}).TextColor(tk.TextQuaternary).Selectable()
				})
				continue
			}

			// 2. 文件头 (--- / +++)：卡内可隐藏，侧栏视图保留。
			if line.Kind == DiffLineHeader {
				if opts.HideFileHeaders {
					continue
				}
				ui.Row(c).FillWidth().Padding(3, 10).Children(func() {
					display.Text(c, line.Raw, display.TextProps{
						FontSize: FontCaption,
						Code:     true,
					}).TextColor(tk.TextTertiary).Selectable()
				})
				continue
			}

			// 3. 普通代码行（增/删/上下文）
			rowBg := ui.Transparent
			accentColor := ui.Transparent
			textFg := tk.TextSecondary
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
				// 左侧 2px Accent Bar
				ui.Box(c).Width(2).FillHeight().Background(accentColor)

				// Gutter：单列行号。删除行显示旧行号，其余显示新行号——
				// 工具卡预览不需要并排两列，双槽只会把代码挤窄。
				num := line.NewNum
				if line.Kind == DiffLineRemoved {
					num = line.OldNum
				}
				numStr := ""
				if num > 0 {
					numStr = fmt.Sprintf("%d", num)
				}
				ui.Row(c).Width(40).FillHeight().PaddingX(4).
					AlignItems(ui.Center).Justify(ui.End).Children(func() {
					display.Text(c, numStr, display.TextProps{
						FontSize: FontCaption,
						Code:     true,
					}).TextColor(numFg)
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
