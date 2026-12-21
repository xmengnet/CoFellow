package ui

import (
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// 本文件是 HTML / SVG / 浏览器三处 WebView 的共享宿主。
//
// 设计取舍：
//   - 三处共用同一套创建/销毁、安全 handler 与 CSP，避免各自漂移；
//   - 所有 WebView 都是 Untrusted：禁 Go 桥、权限、弹窗、下载、跨源导航；
//   - HTML artifact / SVG 额外用 ContentRules 断网；浏览器面板需要网络，
//     不应用 ContentRules，只放行 http(s) 导航；
//   - 创建失败一律返回错误，由调用方回退源码/纯 Go，不把错误页当预览；
//   - artifact/SVG 用独立 ephemeral session：不共享 App 前端 Cookie/Storage，
//     最后一个页面关闭后数据释放；浏览器面板用持久 session 保留登录态。

var (
	// artifactWebSession 是 HTML/SVG 预览的临时会话：内存态，不落盘，
	// 与 App 前端会话隔离。所有 artifact 页面共享它，最后一个页面关闭即释放。
	artifactWebSession = mygo.NewEphemeralSession()
	// browserWebSession 是浏览器面板的持久会话：保留登录态与站点数据。
	browserWebSession = mygo.NewSession("browser")
)

// webViewProfile 决定 WebView 的安全策略。
type webViewProfile int

const (
	// webViewArtifact 是 HTML artifact 预览：断网、禁脚本外联、禁弹窗/下载。
	webViewArtifact webViewProfile = iota
	// webViewSVG 是 SVG 预览：断网、禁脚本，只允许内联样式与 data 资源。
	webViewSVG
	// webViewBrowser 是浏览器面板：允许 http(s) 导航与网络，其余仍按不可信处理。
	webViewBrowser
)

// webViewUnavailableError 是「当前环境不支持 WebView」的错误值。
//
// 文案在 Error() 里按当前界面语言取：包级 var 若直接存 fmt.Errorf 的结果，
// 会在 init 时把当时的语言固化下来，切换语言后错误提示不会跟着变。
type webViewUnavailableError struct{}

func (webViewUnavailableError) Error() string { return locales.WebviewHostUnsupported() }

var errWebViewUnavailable error = webViewUnavailableError{}

// webViewAvailable 报告当前是否真的能创建 WebView。
func (app *ChatApp) webViewAvailable() bool {
	return app != nil && app.WebViewAvailable && app.WebViewWindow != nil
}

// htmlPreviewEnabled 报告 HTML 预览是否应使用 WebView。
//
// 只看能力探测与设置，不看窗口：设置页在窗口创建前就要显示开关；
// 真正创建时 newWebView 仍会检查窗口，失败回退源码。
func (app *ChatApp) htmlPreviewEnabled() bool {
	return app != nil && app.WebViewAvailable &&
		app.PreviewHTMLBackend == config.PreviewBackendWebView
}

// svgWebViewEnabled 报告 SVG 预览是否应使用 WebView。
func (app *ChatApp) svgWebViewEnabled() bool {
	return app != nil && app.WebViewAvailable &&
		app.PreviewSVGBackend == config.PreviewBackendWebView
}

// newWebView 创建带安全策略的 WebView。
//
// allowedFilePrefix 是 artifact 允许留在页面内的 file:// 前缀（通常是
// LoadHTML 的 baseURL）；空串表示不允许任何 file: 导航。浏览器 profile
// 忽略它，只放行 http(s)。
//
// scrollToContainer 为 true 时滚轮交给外层原生滚动容器（内联交互视图用），
// 页面按内容高度撑开；false 时页面自己滚动（侧栏预览/浏览器面板用）。
//
// 必须在主线程调用（View 帧内）；CompileContentRules 也要求应用已初始化。
func (app *ChatApp) newWebView(profile webViewProfile, allowedFilePrefix string, scrollToContainer bool) (*mygo.WebView, error) {
	if !app.webViewAvailable() {
		return nil, errWebViewUnavailable
	}
	opts := mygo.WebViewOptions{
		Page:              mygo.PageOptions{Untrusted: true},
		BackgroundColor:   "light-dark(#ffffff, #1e1e1e)",
		ScrollToContainer: scrollToContainer,
	}
	if profile == webViewBrowser {
		opts.Page.Session = browserWebSession
	} else {
		opts.Page.Session = artifactWebSession
		rules, err := artifactContentRules()
		if err != nil {
			return nil, err
		}
		opts.Page.ContentRules = []*mygo.ContentRules{rules}
	}
	view, err := app.WebViewWindow.NewWebView(opts)
	if err != nil {
		return nil, err
	}
	view.Page().SetPermissionHandler(func(req mygo.PermissionRequest) bool { return false })
	view.Page().SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
	view.Page().OnWillDownload(func(e *mygo.DownloadEvent) { e.PreventDefault() })
	view.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
		if profile == webViewBrowser {
			// 浏览器面板需要正常导航；非 http(s) 一律阻止。
			if isHTTPURL(e.URL) {
				return
			}
			e.PreventDefault()
			return
		}
		// artifact / SVG：只允许 about 与 artifact 目录内的 file: 留在页面内；
		// 外链交给系统浏览器，javascript:/data:/其他 file: 一律阻止。
		if strings.HasPrefix(e.URL, "about:") {
			return
		}
		if strings.HasPrefix(e.URL, "file:") {
			if allowedFilePrefix != "" && strings.HasPrefix(e.URL, allowedFilePrefix) {
				return
			}
			e.PreventDefault()
			return
		}
		e.PreventDefault()
		if isHTTPURL(e.URL) && e.UserInitiated {
			go mygo.Shell.OpenExternal(e.URL)
		}
	})
	return view, nil
}

func isHTTPURL(raw string) bool {
	return strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")
}

var (
	artifactRulesOnce sync.Once
	artifactRules     *mygo.ContentRules
	artifactRulesErr  error
)

// artifactContentRules 编译一次「阻断 http(s)」的 ContentRules。
//
// 必须在 App.Run 之后调用（CompileContentRules 需要应用已初始化）；
// 首次 WebView 创建发生在 View 帧内，满足这个条件。
func artifactContentRules() (*mygo.ContentRules, error) {
	artifactRulesOnce.Do(func() {
		artifactRules, artifactRulesErr = mygo.CompileContentRules(
			"cofellow-artifact-block-net",
			`[{"trigger":{"url-filter":"^https?://"},"action":{"type":"block"}}]`,
		)
	})
	return artifactRules, artifactRulesErr
}

// artifactCSP 是 HTML artifact 的 CSP：允许内联脚本/样式与 data/blob，
// 禁止网络、frame、object、表单与 base 改写。
const artifactCSP = "default-src 'none'; script-src 'unsafe-inline' data: blob:; " +
	"style-src 'unsafe-inline' data:; img-src data: blob: file:; font-src data:; " +
	"connect-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'"

// svgCSP 是 SVG 预览的 CSP：不执行脚本，只允许内联样式与 data 图片/字体。
const svgCSP = "default-src 'none'; script-src 'none'; style-src 'unsafe-inline'; " +
	"img-src data:; font-src data:; connect-src 'none'; frame-src 'none'; " +
	"object-src 'none'; base-uri 'none'; form-action 'none'"

// injectHTMLCSP 在文档最前面注入 CSP 与 color-scheme meta。
//
// 优先插到 <head> 之后；没有 head 时插到 doctype 之后；再没有就插到
// <html> 之后；都没有就放最前面。HTML 解析器会把它们归入 head，
// 且先于作者脚本生效。
func injectHTMLCSP(html, csp string) string {
	meta := `<meta http-equiv="Content-Security-Policy" content="` + csp + `">` +
		`<meta name="color-scheme" content="light dark">`
	return injectAfterHead(html, meta)
}

// injectHTMLTheme 注入 App 主题的 color-scheme 与常用 CSS 变量。
//
// 作者片段用 var(--background)/var(--foreground) 等即可跟随 App 主题；
// 硬编码颜色的片段不受影响，但 color-scheme 仍会正确。
func injectHTMLTheme(html string, tk *theme.Tokens) string {
	vars := themeCSSVariables(tk)
	if vars == "" {
		return html
	}
	return injectAfterHead(html, "<style>:root{"+vars+"}</style>")
}

// themeCSSVariables 返回 App 主题的 color-scheme 与常用 CSS 变量声明。
// HTML artifact 与 SVG 包装文档共用，避免两套变量名漂移。
func themeCSSVariables(tk *theme.Tokens) string {
	if tk == nil {
		return ""
	}
	scheme := "light"
	if tk.Dark {
		scheme = "dark"
	}
	return fmt.Sprintf(`color-scheme:%s;`+
		`--background:%s;--foreground:%s;--card:%s;--card-foreground:%s;`+
		`--border:%s;--primary:%s;--primary-foreground:%s;`+
		`--muted:%s;--muted-foreground:%s`,
		scheme,
		cssColor(tk.BgLayout), cssColor(tk.Text),
		cssColor(tk.BgElevated), cssColor(tk.Text),
		cssColor(tk.BorderSecondary),
		cssColor(tk.Primary), cssColor(tk.PrimaryForeground),
		cssColor(tk.FillTertiary), cssColor(tk.TextSecondary))
}

func cssColor(c ui.Color) string {
	return fmt.Sprintf("rgba(%d,%d,%d,%.3f)", c.R, c.G, c.B, float64(c.A)/255)
}

// injectAfterHead 把 snippet 插到 <head> 之后；没有 head 时依次退到
// doctype、<html> 之后，最后放最前面。
func injectAfterHead(html, snippet string) string {
	lower := strings.ToLower(html)
	for _, tag := range []string{"<head", "<!doctype", "<html"} {
		if i := strings.Index(lower, tag); i >= 0 {
			if j := strings.Index(lower[i:], ">"); j >= 0 {
				pos := i + j + 1
				return html[:pos] + snippet + html[pos:]
			}
		}
	}
	return snippet + html
}
