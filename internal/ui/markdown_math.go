package ui

import (
	"sync"

	"github.com/caelyreth/untie"
	untiemygo "github.com/caelyreth/untie/contrib/mygo"
	"github.com/caelyreth/untie/render"
	"github.com/egoist/mygo/ui"
	mmd "github.com/egoist/mygo/ui/markdown"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/assets"
)

// 本文件把会话正文的 LaTeX 公式接到 untie（纯 Go TeX 排版器）。
//
// 改造前：markdownOptions 只设了 Theme 与 WrapCode，没有装数学回调。
// MyGo 的解析器认得数学（parser.Default 含 ExtMath），但渲染回调为 nil 时
// 直接吐原始 TeX——块级是等宽灰字横向滚动，行内退化成 muted 代码文本。
//
// 改造后：两处回调都装上，公式渲染成 MyGo 原生元素（可选中、可无障碍朗读）。
// 接线点只有 markdown_render.go 的 markdownOptions，conversation.go / chat.go
// 的渲染结构一行都不用改。

var (
	mathFontOnce sync.Once
	mathFontSet  *untie.FontSet
	mathFontErr  error

	// mathRenderers 按正文字号缓存适配器。
	// untiemygo.New 的 BaseSize/DisplaySize 在构造时固定，而外观设置里的正文字号
	// 可随时变化，因此按字号记忆重建（实测 12 µs，允许频繁切换）。
	// 适配器本身并发安全（README 与 -race 实测），所以缓存可直接跨帧共享。
	mathRenderersMu sync.Mutex
	mathRenderers   = map[float32]*untiemygo.Renderer{}
)

// mathDrawPadding 是块级公式四周留白（DIP）。
// 它同时参与宽度计算（宽度里要先扣掉两倍 padding），必须与 DrawOptions 一致，
// 否则测量与绘制会错位。
const mathDrawPadding float32 = 4

// initMathFont 加载内嵌数学字体，只做一次（实测 16.5 ms）。
func initMathFont() (*untie.FontSet, error) {
	mathFontOnce.Do(func() {
		mathFontSet, mathFontErr = untie.LoadMathFont(assets.MathFontTTF)
	})
	return mathFontSet, mathFontErr
}

// mathRendererFor 返回与正文字号匹配的适配器；字号变化才重建。
// 字体加载失败时返回 nil，调用方须降级为原始 TeX。
func (app *ChatApp) mathRendererFor(bodySize float32) *untiemygo.Renderer {
	if bodySize <= 0 {
		bodySize = 16
	}
	fonts, err := initMathFont()
	if err != nil || fonts == nil {
		return nil
	}

	mathRenderersMu.Lock()
	defer mathRenderersMu.Unlock()
	if r, ok := mathRenderers[bodySize]; ok {
		return r
	}

	r, err := untiemygo.New(fonts, untiemygo.Options{
		Dialect:      untie.TeX,
		BaseSize:     bodySize,
		DisplaySize:  bodySize * 1.5,
		CacheEntries: 128,
		Draw: untiemygo.DrawOptions{
			Padding: mathDrawPadding,
			// 块级公式左对齐：与 Web 端 KaTeX 默认的 text-align: left 一致，
			// 长公式折行后续行与首行同一左边界，比居中更好读。
			Align: render.AlignStart,
		},
	})
	if err != nil || r == nil {
		return nil
	}
	mathRenderers[bodySize] = r
	return r
}

// mathInlineMath 是 MyGo 的 Options.InlineMath 回调。
// size 由所在文本的字号决定，天然跟随外观设置，不需要重建渲染器。
func (app *ChatApp) mathInlineMath(tex string, size float32) (mmd.InlineObject, bool) {
	r := app.mathRendererFor(app.chatFontSize())
	if r == nil {
		return mmd.InlineObject{}, false
	}
	return r.InlineMath(tex, size)
}

// mathDisplayMath 是 MyGo 的 Options.Math 回调（块级公式）。
//
// 走 DisplayMathWidth 而不是 BindMarkdown：后者装的是「整体等比缩小」语义，
// 长公式在窄消息列里会被压成几像素高不可读；按宽度渲染会换成多行，字号正常。
// 宽度取 conversationWidth（已扣侧栏与右侧面板），与消息列完全同源。
func (app *ChatApp) mathDisplayMath(c *ui.Context, tex string) {
	r := app.mathRendererFor(app.chatFontSize())
	if r == nil {
		app.mathFallback(c, tex)
		return
	}
	width := app.conversationWidth(c)
	if width <= 0 {
		app.mathFallback(c, tex)
		return
	}
	r.DisplayMathWidth(c, tex, width)
}

// mathFallback 在字体或排版失败时显示可选中的原始 TeX。
//
// 为什么不静默隐藏：与 Web 端 KaTeX 的报错语义一致——宁可让用户看到源码，
// 也不要让内容凭空消失（公式里可能承载关键信息）。
func (app *ChatApp) mathFallback(c *ui.Context, tex string) {
	tk := theme.TokensOf(c)
	ui.Text(c, tex).FontSize(app.chatFontSize()).TextColor(tk.Error)
}
