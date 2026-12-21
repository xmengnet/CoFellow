package ui

import (
	"github.com/lobehub/lobe-mygo/pkg/feedback"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// SetUILanguage 保存界面语言并热应用到宿主。
//
// 空串表示跟随系统；写盘失败时恢复草稿为磁盘上的值，避免界面显示
// 「已切换」但实际没生效。只影响 UI 文案，不影响 Agent 回复语言。
func (app *ChatApp) SetUILanguage(raw string) {
	value := config.NormalizeUILanguage(raw)

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	previous := cfg.UILanguageValue()
	if value == previous {
		app.mu.Lock()
		app.SettingsDraft.UILanguage = value
		app.mu.Unlock()
		return
	}

	cfg.UILanguage = value
	if err := config.SaveConfig(cfg); err != nil {
		app.mu.Lock()
		app.SettingsDraft.UILanguage = previous
		app.mu.Unlock()
		app.toast(feedback.ToastError, locales.SettingsSaveUILanguageFailed(), err.Error())
		return
	}

	app.mu.Lock()
	app.SettingsDraft.UILanguage = value
	onChanged := app.OnUILanguageChanged
	app.mu.Unlock()

	// 在锁外回调：宿主会调用 mygo.App.SetLocale，反向取 UI 锁会死锁。
	if onChanged != nil {
		onChanged(value)
	}
}
