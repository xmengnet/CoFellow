package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// 本文件承担「设置 → 行为与工具 → 预览与渲染」分组。
//
// 门控：只有 mygo.WebViewAvailable() 为 true 时才渲染这一组。
// 不可用时整组隐藏，保持现有纯 Go / 源码 / chromedp 行为，不出现
// 「点了没反应」的假选项（对齐原版 visualize 插件禁用时整段省略的做法）。

// browserBackendOptions 是分段控件的展示文案；用函数而不是包级 var，
// 否则 init 时就把当时的界面语言固化下来。
func browserBackendOptions() []string {
	return []string{locales.SettingsPreviewBackendBuiltin(), locales.SettingsPreviewBackendWebView()}
}

var browserBackendValues = []string{config.BrowserBackendChromedp, config.BrowserBackendWebView}

// renderPreviewSettings 渲染「预览与渲染」分组。
func (app *ChatApp) renderPreviewSettings(c *ui.Context, tk *theme.Tokens) {
	if !app.WebViewAvailable {
		return
	}
	d := &app.SettingsDraft

	settingsCardGroup(c, tk, locales.SettingsPreviewGroupTitle(),
		locales.SettingsPreviewGroupDescription(), func() {
			settingsCardRow(c, locales.SettingsPreviewHTMLRow(),
				locales.SettingsPreviewHTMLRowDescription(), func() {
					settingsToggle(c, tk, d.HTMLPreview, locales.SettingsPreviewHTMLToggle(), func() {
						app.SetHTMLPreview(!d.HTMLPreview)
					})
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, locales.SettingsPreviewSVGRow(),
				locales.SettingsPreviewSVGRowDescription(), func() {
					settingsToggle(c, tk, d.SVGWebView, locales.SettingsPreviewSVGToggle(), func() {
						app.SetSVGWebView(!d.SVGWebView)
					})
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, locales.SettingsPreviewBrowserBackendRow(),
				locales.SettingsPreviewBrowserBackendDescription(), func() {
					selected := 0
					if d.BrowserBackend == config.BrowserBackendWebView {
						selected = 1
					}
					before := selected
					action.Segmented(c, &selected, browserBackendOptions(), action.SegmentedProps{Size: theme.Small})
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
		app.toast(feedback.ToastError, locales.SettingsPreviewSaveFailed(), err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.HTMLPreview = enabled
	app.PreviewHTMLBackend = cfg.Preview.HTMLBackendValue(app.WebViewAvailable)
	app.mu.Unlock()

	if enabled {
		app.toast(feedback.ToastSuccess, locales.SettingsPreviewHTMLEnabledTitle(),
			locales.SettingsPreviewHTMLEnabledDescription())
	} else {
		app.toast(feedback.ToastSuccess, locales.SettingsPreviewHTMLDisabledTitle(),
			locales.SettingsPreviewHTMLDisabledDescription())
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
		app.toast(feedback.ToastError, locales.SettingsPreviewSaveFailed(), err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.SVGWebView = enabled
	app.PreviewSVGBackend = cfg.Preview.SVGBackendValue(app.WebViewAvailable)
	app.mu.Unlock()

	if enabled {
		app.toast(feedback.ToastSuccess, locales.SettingsPreviewSVGEnabledTitle(),
			locales.SettingsPreviewSVGEnabledDescription())
	} else {
		app.toast(feedback.ToastSuccess, locales.SettingsPreviewSVGNativeTitle(),
			locales.SettingsPreviewSVGNativeDescription())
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
		app.toast(feedback.ToastError, locales.SettingsPreviewBrowserSaveFailed(), err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.BrowserBackend = cfg.Browser.BackendValue()
	app.mu.Unlock()

	if backend == config.BrowserBackendWebView {
		app.toast(feedback.ToastSuccess, locales.SettingsPreviewBrowserWebViewTitle(),
			locales.SettingsPreviewBrowserWebViewDescription())
	} else {
		app.toast(feedback.ToastSuccess, locales.SettingsPreviewBrowserBuiltinTitle(),
			locales.SettingsPreviewBrowserBuiltinDescription())
	}
}
