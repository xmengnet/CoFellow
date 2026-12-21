package ui

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件承担 Side Pane 的 HTML 预览：默认用 WebView 渲染，可切源码。
//
// 与 SVG 预览的分工：
//   - SVG 有纯 Go 渲染器，WebView 只是可选后端；
//   - HTML 没有纯 Go 渲染器，WebView 是唯一预览路径；不可用时只显示源码。
//
// 安全边界见 webview_host.go：Untrusted + ContentRules 断网 + CSP。

// isHTMLPath 判断预览是否应按 HTML 处理。
func isHTMLPath(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".html" || ext == ".htm"
}

// readHTMLSource 读取 HTML 的磁盘原文。
// 有会话工作区时按工作区解析相对路径；失败再回退调用方路径。
func (app *ChatApp) readHTMLSource(path string) string {
	resolved := path
	if root := app.resolveCurrentWorkspaceRoot(); root != "" && !filepath.IsAbs(resolved) {
		resolved = filepath.Join(root, resolved)
	}
	raw, err := os.ReadFile(resolved)
	if err != nil && resolved != path {
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return ""
	}
	return string(raw)
}

// renderHTMLFileView 渲染 HTML 预览与源码共用的文件视图。
func (app *ChatApp) renderHTMLFileView(c *ui.Context, data *FileTabData) {
	tk := themeutil.Of(c)

	ui.Column(c).Fill().Children(func() {
		app.renderHTMLHeader(c, tk, data)

		if data.HTMLError != "" {
			ui.Row(c).Padding(6, 16).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
				Children(func() {
					display.Text(c, locales.SidePaneHTMLPreviewFailed()+data.HTMLError, display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
					})
				})
		}

		if !data.HTMLPreview {
			app.renderFileSource(c, data, detectCodeLanguage(data.Path))
			return
		}

		if data.HTMLWebView == nil {
			baseURL := "file://" + filepath.Dir(app.resolveLocalPath(data.Path)) + "/"
			view, err := app.newWebView(webViewArtifact, baseURL, false)
			if err != nil {
				data.HTMLError = err.Error()
				data.HTMLPreview = false
				app.renderFileSource(c, data, detectCodeLanguage(data.Path))
				return
			}
			data.HTMLWebView = view
			view.Page().OnDidFailLoad(func(loadErr *mygo.LoadError) {
				data.HTMLError = loadErr.Error()
				if app.WebViewWindow != nil {
					app.WebViewWindow.Invalidate()
				}
			})
			html := injectHTMLCSP(injectHTMLTheme(data.Content, tk), artifactCSP)
			view.Page().LoadHTML(html, baseURL)
		}

		// 页面自己滚动；不要放进 sidePaneBody 的滚动容器。
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.WebView(c, data.HTMLWebView).Fill().Radius(tk.BorderRadiusSM)
		})
	})
}

// renderHTMLHeader 渲染 HTML 文件顶栏：路径、HTML 标签、行数、预览/源码切换、
// 在系统浏览器打开。
func (app *ChatApp) renderHTMLHeader(c *ui.Context, tk *theme.Tokens, data *FileTabData) {
	sidePaneHeaderRow(c, tk).Children(func() {
		renderFileTypeIcon(c, data.Path, fileIconSizeTab)
		sidePaneHeaderTitle(c, data.Path, display.TextProps{
			FontSize: FontBody, Strong: true, Code: true, Rows: 1,
		})
		ui.Spacer(c)
		sidePaneHeaderChip(display.Tag(c, "HTML", display.TagProps{
			Size: theme.Small, Color: display.TagProcessing,
		}))
		sidePaneHeaderMeta(c, locales.SidePaneLineCount(data.LineCount), display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall,
		})
		sidePaneHeaderChip(app.htmlViewSwitch(c, data))
		openBtn := sidePaneHeaderChip(action.Button(c, locales.SidePaneOpenInBrowser(), action.ButtonProps{
			Variant: action.Text, Size: theme.Middle,
		}))
		if openBtn.Clicked() {
			openFileInDefaultApp(app.resolveLocalPath(data.Path))
		}
	})
}

// htmlViewSwitch 在文件顶栏切换「预览 / 源码」。
// 状态写回 FileTabData，Tab 关闭前保持用户选择。
func (app *ChatApp) htmlViewSwitch(c *ui.Context, data *FileTabData) ui.Element {
	tk := themeutil.Of(c)
	options := []string{locales.SidePaneViewPreview(), locales.SidePaneViewSource()}
	selected := 1
	if data.HTMLPreview {
		selected = 0
	}

	return ui.Row(c).Shrink(0).Height(24).PaddingX(3).Gap(2).Radius(tk.BorderRadiusSM).
		Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).Children(func() {
		for i, label := range options {
			item := i
			button := ui.ButtonBase(c).Height(20).PaddingX(8).Radius(tk.BorderRadiusSM).
				Cursor(ui.CursorPointer).Label("HTML " + label)
			if i == selected {
				button.Background(tk.BgElevated)
			}
			button.Children(func() {
				textColor := tk.TextSecondary
				if i == selected {
					textColor = tk.Text
				}
				display.Text(c, label, display.TextProps{
					FontSize: FontCaption,
					Strong:   i == selected,
				}).TextColor(textColor)
			})
			if button.Clicked() {
				data.HTMLPreview = item == 0
				// 切到源码时销毁 WebView：一个 web 进程约 130MB RSS，
				// 隐藏保留不值得；切回预览会按需重建。
				if !data.HTMLPreview && data.HTMLWebView != nil {
					data.HTMLWebView.Destroy()
					data.HTMLWebView = nil
				}
			}
		}
	})
}
