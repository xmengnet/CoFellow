package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
)

// 本文件承担「设置 → 行为与工具 → 预览与渲染」分组。
//
// 门控：只有 mygo.WebViewAvailable() 为 true 时才渲染这一组。
// 不可用时整组隐藏，保持现有纯 Go / 源码 / chromedp 行为，不出现
// 「点了没反应」的假选项（对齐原版 visualize 插件禁用时整段省略的做法）。

var browserBackendOptions = []string{"内置浏览器", "应用内 WebView"}
var browserBackendValues = []string{config.BrowserBackendChromedp, config.BrowserBackendWebView}

// renderPreviewSettings 渲染「预览与渲染」分组。
func (app *ChatApp) renderPreviewSettings(c *ui.Context, tk *theme.Tokens) {
	if !app.WebViewAvailable {
		return
	}
	d := &app.SettingsDraft

	settingsCardGroup(c, tk, "预览与渲染",
		"HTML / SVG 用系统 WebView 渲染，还是保持纯 Go / 源码。只在当前系统支持 WebView 时显示。", func() {
			settingsCardRow(c, "HTML / 交互视图预览",
				"开启后在右侧面板用 WebView 渲染 HTML artifacts；关闭后只显示源码，且不向模型宣告交互视图。", func() {
					settingsToggle(c, tk, d.HTMLPreview, "HTML 预览开关", func() {
						app.SetHTMLPreview(!d.HTMLPreview)
					})
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, "SVG 预览",
				"开启后用 WebView 渲染 SVG（完整 SMIL/CSS 动画）；关闭后用纯 Go 渲染器（轻量、无脚本）。", func() {
					settingsToggle(c, tk, d.SVGWebView, "SVG WebView 开关", func() {
						app.SetSVGWebView(!d.SVGWebView)
					})
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, "浏览器后端",
				"内置浏览器：无窗口/独立窗口、完整自动化、整页截图、CLI/Web 可用；应用内 WebView：右侧面板可见、可接管，输入与整页截图能力有限。", func() {
					selected := 0
					if d.BrowserBackend == config.BrowserBackendWebView {
						selected = 1
					}
					before := selected
					action.Segmented(c, &selected, browserBackendOptions, action.SegmentedProps{Size: theme.Small})
					if selected != before && selected >= 0 && selected < len(browserBackendValues) {
						app.SetBrowserBackend(browserBackendValues[selected])
					}
				})
		})
}

// SetHTMLPreview 保存「HTML / 交互视图预览」开关。
//
// 写盘成功后才翻转 UI 事实；同时更新 ChatApp 的运行时投影，
// 下一次打开 HTML 文件即按新值决定预览/源码。
func (app *ChatApp) SetHTMLPreview(enabled bool) {
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	if enabled {
		cfg.Preview.HTMLBackend = config.PreviewBackendWebView
	} else {
		cfg.Preview.HTMLBackend = config.PreviewBackendSource
	}
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, "保存预览设置失败", err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.HTMLPreview = enabled
	app.PreviewHTMLBackend = cfg.Preview.HTMLBackendValue(app.WebViewAvailable)
	app.mu.Unlock()

	if enabled {
		app.toast(feedback.ToastSuccess, "已开启 HTML 预览", "打开 HTML 文件时用 WebView 渲染")
	} else {
		app.toast(feedback.ToastSuccess, "已关闭 HTML 预览", "HTML 文件只显示源码")
	}
}

// SetSVGWebView 保存「SVG 预览用 WebView」开关。
func (app *ChatApp) SetSVGWebView(enabled bool) {
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	if enabled {
		cfg.Preview.SVGBackend = config.PreviewBackendWebView
	} else {
		cfg.Preview.SVGBackend = config.PreviewBackendNative
	}
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, "保存预览设置失败", err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.SVGWebView = enabled
	app.PreviewSVGBackend = cfg.Preview.SVGBackendValue(app.WebViewAvailable)
	app.mu.Unlock()

	if enabled {
		app.toast(feedback.ToastSuccess, "已开启 SVG WebView 预览", "下次打开 SVG 时生效")
	} else {
		app.toast(feedback.ToastSuccess, "已切换为纯 Go SVG 预览", "下次打开 SVG 时生效")
	}
}

// SetBrowserBackend 保存浏览器后端偏好。
//
// 浏览器工具每次调用读取 config.json，所以这里不需要通知宿主；
// 下一次调用即按新后端执行（WebView 不可用时工具侧回退 chromedp）。
func (app *ChatApp) SetBrowserBackend(backend string) {
	if backend != config.BrowserBackendWebView {
		backend = config.BrowserBackendChromedp
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	if cfg.Browser.BackendValue() == backend {
		app.mu.Lock()
		app.SettingsDraft.BrowserBackend = backend
		app.mu.Unlock()
		return
	}
	cfg.Browser.Backend = backend
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, "保存浏览器设置失败", err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.BrowserBackend = cfg.Browser.BackendValue()
	app.mu.Unlock()

	if backend == config.BrowserBackendWebView {
		app.toast(feedback.ToastSuccess, "已切换为应用内 WebView", "下一次浏览器调用生效")
	} else {
		app.toast(feedback.ToastSuccess, "已切换为内置浏览器", "下一次浏览器调用生效")
	}
}
