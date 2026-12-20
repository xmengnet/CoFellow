package ui

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/ui/themeutil"
)

// 本文件是 SVG 预览的可选 WebView 后端。
//
// 纯 Go 渲染器（side_pane_svg.go + svg_animation.go）仍是默认回退：
// 轻量、无脚本、无 web 进程。WebView 后端只在系统支持 WebView 且设置开启时
// 使用，换来完整 SMIL/CSS 动画与更接近浏览器的渲染；脚本由 CSP 禁止。

// renderSVGWebViewPreview 用 WebView 渲染 SVG。
// 创建/加载失败时回退纯 Go 预览（若解析成功）或源码。
func (app *ChatApp) renderSVGWebViewPreview(c *ui.Context, data *FileTabData) {
	tk := themeutil.Of(c)
	if data.SVGWebViewError != "" {
		app.fallbackSVGPreview(c, data)
		return
	}
	if data.SVGWebView == nil {
		view, err := app.newWebView(webViewSVG, "", false)
		if err != nil {
			data.SVGWebViewError = err.Error()
			app.fallbackSVGPreview(c, data)
			return
		}
		data.SVGWebView = view
		view.Page().OnDidFailLoad(func(loadErr *mygo.LoadError) {
			data.SVGWebViewError = loadErr.Error()
			if app.WebViewWindow != nil {
				app.WebViewWindow.Invalidate()
			}
		})
		view.Page().LoadHTML(svgHTMLDocument(data.Content, tk), "")
	}
	ui.Column(c).Grow(1).MinWidth(0).Children(func() {
		ui.WebView(c, data.SVGWebView).Fill().Radius(tk.BorderRadiusSM)
	})
}

// fallbackSVGPreview WebView 失败时回退：纯 Go 能解析就纯 Go，否则源码。
func (app *ChatApp) fallbackSVGPreview(c *ui.Context, data *FileTabData) {
	if data.SVG != nil {
		app.renderSVGPreview(c, data)
		return
	}
	data.SVGSource = true
	app.renderFileSource(c, data, detectCodeLanguage(data.Path))
}

// svgHTMLDocument 把 SVG 原文包成 HTML 文档：居中、等比缩放、透明背景。
//
// 去掉 XML 声明与 doctype：HTML 解析器会把它们当注释/文本，内联 SVG 才是
// 浏览器真正渲染的路径。CSP 禁止脚本与外部资源，保持与纯 Go 渲染器一致。
func svgHTMLDocument(svg string, tk *theme.Tokens) string {
	s := strings.TrimSpace(svg)
	if strings.HasPrefix(s, "<?xml") {
		if i := strings.Index(s, "?>"); i >= 0 {
			s = strings.TrimSpace(s[i+2:])
		}
	}
	if strings.HasPrefix(strings.ToLower(s), "<!doctype") {
		if i := strings.Index(s, ">"); i >= 0 {
			s = strings.TrimSpace(s[i+1:])
		}
	}
	style := `html,body{margin:0;height:100%;background:var(--background,transparent);` +
		`color:var(--foreground,inherit);display:flex;align-items:center;` +
		`justify-content:center;overflow:auto}` +
		`svg{max-width:100%;max-height:100%}`
	if vars := themeCSSVariables(tk); vars != "" {
		style = ":root{" + vars + "}" + style
	}
	return `<!doctype html><html><head><meta charset="utf-8">` +
		`<meta http-equiv="Content-Security-Policy" content="` + svgCSP + `">` +
		`<meta name="color-scheme" content="light dark">` +
		`<style>` + style + `</style>` +
		`</head><body>` + s + `</body></html>`
}
