package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// 本文件承担「设置 → 行为与工具 → 浏览器工具」分组。
//
// 为什么需要这个开关：browser 工具的默认行为是 headless（无窗口、空闲自动
// 回收），因为它是给模型读页面用的，每次调用弹一个最大化窗口会打断用户。
// 但有些场景用户想看着浏览器在做什么（调试自动化、确认登录态、接管操作），
// 这时需要能临时切回可见窗口。原版 ZCode 的浏览器是内嵌 Electron 视图，
// 不存在「弹独立窗口」的问题，所以这里是 CoFellow 特有的补偿开关。
//
// 行为边界：
//   - 只影响**之后拉起**的浏览器进程；已经在跑的窗口不因开关变化被关闭；
//   - 可见窗口不会被空闲回收（用户可能正在看），headless 才会；
//   - 写盘失败时草稿保持原值，不出现「界面已开、磁盘没变」。

// renderBrowserSettings 渲染「浏览器工具」分组。
func (app *ChatApp) renderBrowserSettings(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	showWindow := app.SettingsDraft.BrowserShowWindow
	backend := app.SettingsDraft.BrowserBackend
	app.mu.Unlock()

	settingsCardGroup(c, tk, locales.SettingsBrowserGroupTitle(),
		locales.SettingsBrowserGroupDescription(), func() {
			if backend == config.BrowserBackendWebView {
				settingsCardRow(c, locales.SettingsBrowserShowWindowRow(),
					locales.SettingsBrowserShowWindowWebViewDescription(), func() {
						display.Text(c, locales.SettingsBrowserBuiltinOnly(), display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall,
						})
					})
			} else {
				settingsCardRow(c, locales.SettingsBrowserShowWindowRow(),
					locales.SettingsBrowserShowWindowDescription(), func() {
						settingsToggle(c, tk, showWindow, locales.SettingsBrowserShowWindowToggle(), func() {
							app.SetBrowserShowWindow(!showWindow)
						})
					})
			}
			if app.WebViewAvailable {
				settingsCardDivider(c, tk)
				settingsCardRow(c, locales.SettingsBrowserClearDataRow(),
					locales.SettingsBrowserClearDataDescription(), func() {
						if action.Button(c, locales.SettingsBrowserClearButton(), action.ButtonProps{
							Variant: action.Default, Size: theme.Small,
						}).Clicked() {
							app.ClearBrowserData()
						}
					})
			}
		})
}

// SetBrowserShowWindow 保存「显示浏览器窗口」偏好并投影到草稿。
//
// provider 回调每次拉起浏览器时读取 config.json，所以这里不需要通知宿主：
// 下一次调用 browser 工具起就按新值决定窗口可见性。已经在跑的进程保持原状，
// 免得用户在设置页点一下就把正看着的窗口关掉。
func (app *ChatApp) SetBrowserShowWindow(show bool) {
	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	if cfg.Browser.IsShowWindow() == show {
		app.mu.Lock()
		app.SettingsDraft.BrowserShowWindow = show
		app.mu.Unlock()
		return
	}

	cfg.Browser.ShowWindow = &show
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, locales.SettingsBrowserSaveFailed(), err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.BrowserShowWindow = cfg.Browser.IsShowWindow()
	app.mu.Unlock()

	if show {
		app.toast(feedback.ToastSuccess, locales.SettingsBrowserWindowEnabledTitle(),
			locales.SettingsBrowserWindowEnabledDescription())
		return
	}
	app.toast(feedback.ToastSuccess, locales.SettingsBrowserHeadlessTitle(),
		locales.SettingsBrowserHeadlessDescription())
}
