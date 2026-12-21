package ui

import (
	"context"
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件是 browser 工具 WebView 后端的桌面宿主：
// 在右侧 Side Pane 打开一个应用内浏览器面板，并把页面句柄交给工具。
//
// 线程模型：
//   - 工具在后台 goroutine 调用 EnsureBrowserView；
//   - 创建 WebView / 打开 Tab 必须回 UI 主线程，经 app.Dispatcher（win.Update）；
//   - 句柄的 LoadURL/Eval/CapturePage/GoBack 由 mygo Page 保证可从任意 goroutine 调用；
//   - Destroy 关闭页面并把 Tab 关闭投递回主线程。

const browserTabID = "browser"

// EnsureBrowserView 实现 tools.BrowserViewHost。
func (app *ChatApp) EnsureBrowserView(ctx context.Context) (tools.BrowserViewHandle, error) {
	if !app.webViewAvailable() {
		return nil, errWebViewUnavailable
	}
	if app.Dispatcher == nil {
		return nil, fmt.Errorf("%s", locales.BrowserPaneDispatcherUnavailable())
	}
	type result struct {
		handle tools.BrowserViewHandle
		err    error
	}
	ch := make(chan result, 1)
	app.Dispatcher(func() {
		h, err := app.ensureBrowserViewOnMain()
		ch <- result{handle: h, err: err}
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		return r.handle, r.err
	}
}

// ensureBrowserViewOnMain 在主线程创建/复用浏览器面板。主线程 only。
func (app *ChatApp) ensureBrowserViewOnMain() (tools.BrowserViewHandle, error) {
	app.mu.Lock()
	var existing *BrowserTabData
	for _, tab := range app.SidePaneTabs {
		if tab.ID != browserTabID {
			continue
		}
		if data, ok := tab.Data.(*BrowserTabData); ok {
			existing = data
		}
		break
	}
	app.mu.Unlock()

	if existing != nil && existing.View != nil && !existing.View.IsDestroyed() {
		app.ActivateSidePaneTab(browserTabID)
		return &browserViewHandle{app: app, view: existing.View}, nil
	}

	view, err := app.newWebView(webViewBrowser, "", false)
	if err != nil {
		return nil, err
	}
	data := &BrowserTabData{View: view}
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       browserTabID,
		Kind:     SidePaneTabBrowser,
		Title:    locales.BrowserPaneTitle(),
		Subtitle: locales.BrowserPaneAgentControlling(),
		Closable: true,
		Data:     data,
	})
	return &browserViewHandle{app: app, view: view}, nil
}

// browserViewHandle 是 tools.BrowserViewHandle 的桌面实现。
type browserViewHandle struct {
	app  *ChatApp
	view *mygo.WebView
}

func (h *browserViewHandle) LoadURL(url string) error {
	if h == nil || h.view == nil {
		return fmt.Errorf("%s", locales.BrowserPaneClosed())
	}
	return h.view.Page().LoadURL(url)
}

func (h *browserViewHandle) Eval(js string) (any, error) {
	if h == nil || h.view == nil {
		return nil, fmt.Errorf("%s", locales.BrowserPaneClosed())
	}
	return h.view.Page().Eval(js)
}

func (h *browserViewHandle) CapturePage() ([]byte, error) {
	if h == nil || h.view == nil {
		return nil, fmt.Errorf("%s", locales.BrowserPaneClosed())
	}
	return h.view.CapturePage()
}

func (h *browserViewHandle) GoBack() {
	if h == nil || h.view == nil {
		return
	}
	h.view.Page().GoBack()
}

func (h *browserViewHandle) Destroy() {
	if h == nil {
		return
	}
	if h.view != nil {
		h.view.Destroy()
		h.view = nil
	}
	if h.app == nil {
		return
	}
	if h.app.Dispatcher != nil {
		h.app.Dispatcher(func() { h.app.CloseSidePaneTab(browserTabID) })
		return
	}
	h.app.CloseSidePaneTab(browserTabID)
}

func (h *browserViewHandle) Alive() bool {
	return h != nil && h.view != nil && !h.view.IsDestroyed()
}

// renderBrowserView 渲染应用内浏览器面板。
func (app *ChatApp) renderBrowserView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	data, ok := tab.Data.(*BrowserTabData)
	if !ok || data == nil || data.View == nil {
		ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.Globe(), display.IconProps{Size: 24}).TextColor(tk.TextTertiary)
			display.Text(c, locales.BrowserPaneNotStarted(), display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
		})
		return
	}
	page := data.View.Page()

	ui.Column(c).Fill().Children(func() {
		sidePaneHeaderRow(c, tk).Children(func() {
			display.Icon(c, lucide.Globe(), display.IconProps{Size: display.IconSmall}).TextColor(tk.Primary)
			sidePaneHeaderTitle(c, locales.BrowserPaneTitle(), display.TextProps{
				FontSize: FontBody, Strong: true, Rows: 1,
			})
			ui.Spacer(c)
			sidePaneHeaderChip(display.Tag(c, locales.BrowserPaneAgentControlling(), display.TagProps{
				Size: theme.Small, Color: display.TagProcessing,
			}))
			if action.Button(c, locales.BrowserPaneBack(), action.ButtonProps{Variant: action.Text, Size: theme.Middle}).Clicked() {
				page.GoBack()
			}
			if action.Button(c, locales.CommonRefresh(), action.ButtonProps{Variant: action.Text, Size: theme.Middle}).Clicked() {
				page.Reload()
			}
			if action.Button(c, locales.BrowserPaneStop(), action.ButtonProps{Variant: action.Text, Size: theme.Middle}).Clicked() {
				page.Stop()
			}
			if action.Button(c, locales.BrowserPaneSystemBrowser(), action.ButtonProps{Variant: action.Text, Size: theme.Middle}).Clicked() {
				if u := page.URL(); isHTTPURL(u) {
					go mygo.Shell.OpenExternal(u)
				}
			}
			if action.Button(c, locales.CommonClose(), action.ButtonProps{Variant: action.Text, Size: theme.Middle}).Clicked() {
				app.CloseSidePaneTab(browserTabID)
			}
		})

		ui.Row(c).Padding(4, 12).Children(func() {
			display.Text(c, page.URL(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		})

		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.WebView(c, data.View).Fill().Radius(tk.BorderRadiusSM)
		})
	})
}

// ClearBrowserData 清除应用内浏览器的 Cookie/Storage/缓存。
// 只影响 WebView 后端的持久 session；chromedp 的独立 profile 不受影响。
func (app *ChatApp) ClearBrowserData() {
	if browserWebSession == nil {
		return
	}
	if err := browserWebSession.ClearData(mygo.SiteDataAll); err != nil {
		app.toast(feedback.ToastError, locales.BrowserPaneClearFailed(), err.Error())
		return
	}
	app.toast(feedback.ToastSuccess, locales.BrowserPaneCleared(), locales.BrowserPaneClearedDetail())
}
