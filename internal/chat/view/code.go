package view

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/lobehub/lobe-mygo/pkg/action"
	lobecode "github.com/lobehub/lobe-mygo/pkg/code"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/locales"
)

// 本文件实现 Lobe Markdown 的代码块外观（对齐 lobe-mygo/pkg/markdown）：
//   - 多行/长代码：圆角卡片 + FillQuaternary 底色，悬停才浮出复制按钮与语言标签；
//   - 单行短代码：Snippet 小条（38 DIP 高，FillTertiary 底色，常驻复制）；
//   - 代码 token 颜色仍来自外观设置（Lobe / GitHub Light / GitHub Dark），
//     因此换主题依然生效，而不是锁死成 Lobe 一种配色。

// codeBlock 是所有普通围栏代码块的渲染入口（mermaid/svg 由 Options.Code 接管）。
func codeBlock(c *ui.Context, b *mmd.CodeBlockView, opts Options) {
	tk := theme.TokensOf(c)
	src := trimCodeBlock(b.Code())
	if codeBlockIsSnippet(src) {
		codeSnippet(c, tk, b.Language, src, opts)
		return
	}

	root := ui.Column(c).AlignSelf(ui.Stretch).Radius(tk.BorderRadius).Clip().
		Background(tk.FillQuaternary).Role(ui.RoleGroup).Label(codeBlockLabel(b.Language))
	// 悬停才浮出复制与语言标签，与 Lobe Highlighter 一致；这里不做淡入动画，
	// 避免 Markdown 每帧重建时动画通道被重置导致工具条永远停在透明。
	//
	// 触屏没有 hover，工具条会一直不可见——但它只是「更省视觉噪声」的装饰，
	// 复制功能本身仍可通过长按选中文本完成，所以不做额外分支。
	opacity := float32(0)
	if root.Hovered() {
		opacity = 1
	}
	root.Children(func() {
		// b.Body 自带的顶部留白只有 0.25em，补到 Lobe Highlighter 的 16 DIP。
		ui.Column(c).Padding(12, 0, 0, 0).Children(func() { b.Body(c) })
		if opts.HideInteractive {
			// 分享图片里没有悬停、也点不了：工具条只会是压在代码上的杂点。
			return
		}
		ui.Row(c).Absolute().Top(8).Right(8).AlignItems(ui.Center).Opacity(opacity).Children(func() {
			action.CopyButton(c, src, action.CopyButtonProps{Size: theme.Small})
		})
		if b.Language != "" {
			display.Tag(c, lobecode.LanguageName(b.Language), display.TagProps{}).
				Absolute().Bottom(8).Right(8).Font("monospace").
				TextColor(tk.TextSecondary).Background(tk.FillQuaternary).Opacity(opacity)
		}
	})
}

// RenderCodeBlock 按普通 Lobe 代码块外观渲染一个围栏块。
//
// 导出给外壳：外壳的 Mermaid/SVG 卡片在降级分支里要画「原始代码」，
// 那时已经离开 MyGo 的 Code 回调，需要直接调它。
func RenderCodeBlock(c *ui.Context, b *mmd.CodeBlockView, opts Options) {
	codeBlock(c, b, opts)
}

// codeSnippet 单行短代码：一条横向滚动的 Snippet，复制按钮常驻。
func codeSnippet(c *ui.Context, tk *theme.Tokens, lang, src string, opts Options) {
	root := ui.Row(c).AlignItems(ui.Center).Gap(8).Height(38).Padding(0, 8, 0, 12).
		Radius(tk.BorderRadius).Clip().Background(tk.FillTertiary).Role(ui.RoleGroup).
		Label(codeBlockLabel(lang))
	root.Children(func() {
		ui.ScrollHorizontal(c).Grow(1).MinWidth(0).Font("monospace").
			FontSize(opts.codeSize()).TabSize(4).Children(func() {
			ui.RichText(c, HighlightCode(tk, lang, src, opts)...)
		})
		if !opts.HideInteractive {
			action.CopyButton(c, src, action.CopyButtonProps{Size: theme.Small}).Shrink(0)
		}
	})
}

// HighlightCode 按外观设置的代码主题把源码切成带颜色的 Span。
//
// 导出是因为桌面外壳的终端命令行回显也复用同一套上色，
// 两处各写一份必然在换主题时漂移。
// lang 为空或未知语言时退回纯文本色。
func HighlightCode(tk *theme.Tokens, lang, src string, opts Options) []ui.Span {
	ct := CodeColors(tk, opts)
	language := editor.LanguageNamed(lang)
	if language == nil || language.Tokenizer == nil || strings.TrimSpace(lang) == "" {
		return []ui.Span{{Text: src, Color: ct.Text}}
	}
	lines := strings.Split(src, "\n")
	spans := make([]ui.Span, 0, len(lines)*4)
	var state uint64
	for i, line := range lines {
		if i > 0 {
			spans = append(spans, ui.Span{Text: "\n"})
		}
		toks, next := language.Tokenizer.Tokenize(line, state, nil)
		state = next
		start := 0
		for _, t := range toks {
			end := min(t.End, len(line))
			if end > start {
				sp := ui.Span{Text: line[start:end], Color: ct.TokenColor(t.Kind)}
				switch tok := ct.Tokens[t.Kind]; {
				case tok.Bold:
					sp.Weight = 600
				case tok.Italic:
					sp.Italic = true
				}
				spans = append(spans, sp)
			}
			start = max(start, end)
		}
		if start < len(line) {
			spans = append(spans, ui.Span{Text: line[start:], Color: ct.Text})
		}
	}
	if len(spans) == 0 {
		spans = append(spans, ui.Span{Text: " "})
	}
	return spans
}

// trimCodeBlock 去掉围栏块首尾的空行与行尾空白，与 Lobe Highlighter 的取码方式一致。
func trimCodeBlock(src string) string {
	return strings.TrimRight(strings.TrimLeft(src, "\r\n"), " \t\r\n")
}

// codeBlockIsSnippet 与 Lobe 的判定一致：单行且不超过 32 个字符。
func codeBlockIsSnippet(src string) bool {
	if strings.Contains(src, "\n") {
		return false
	}
	return utf8.RuneCountInString(src) <= 32
}

func codeBlockLabel(lang string) string {
	if lang == "" {
		return locales.CodeBlockLabel()
	}
	return locales.CodeBlockLabelWithLanguage(lang)
}
