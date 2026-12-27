package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// 「行为与工具」页必须出现浏览器工具分组，且默认是「不显示窗口」。
func TestBrowserSettingsGroupRendered(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionAgentBehavior)

	tt := ui.NewTester(app.View, 1180, 1400)
	tt.Frame()
	joined := settingsAllText(tt)
	for _, want := range []string{"浏览器工具", "显示浏览器窗口", "headless"} {
		if !strings.Contains(joined, want) {
			t.Errorf("行为与工具页缺少 %q", want)
		}
	}
}

// 默认草稿：磁盘上没有 showWindow 时必须投影成「不显示窗口」。
func TestSettingsDraftBrowserShowWindowDefaultsOff(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionAgentBehavior)

	if app.SettingsDraft.BrowserShowWindow {
		t.Fatal("fresh config must project showWindow=false")
	}
}

// 切换开关：写盘 + 投影到草稿，且能从磁盘读回。
func TestSetBrowserShowWindowWritesAndProjects(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionAgentBehavior)

	app.SetBrowserShowWindow(true)
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !cfg.Browser.IsShowWindow() {
		t.Fatal("disk browser.showWindow should be true")
	}
	if !app.SettingsDraft.BrowserShowWindow {
		t.Fatal("draft must project showWindow=true")
	}

	app.SetBrowserShowWindow(false)
	cfg, err = config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Browser.IsShowWindow() {
		t.Fatal("disk browser.showWindow should be false")
	}
	if app.SettingsDraft.BrowserShowWindow {
		t.Fatal("draft must project showWindow=false")
	}
}

// 默认草稿：磁盘上没有 muteAudio 时必须投影成「静音」。
func TestSettingsDraftBrowserMuteAudioDefaultsOn(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionAgentBehavior)

	if !app.SettingsDraft.BrowserMuteAudio {
		t.Fatal("fresh config must project muteAudio=true")
	}
}

// 切换静音：写盘 + 投影到草稿，且能从磁盘读回。
func TestSetBrowserMuteAudioWritesAndProjects(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionAgentBehavior)

	app.SetBrowserMuteAudio(false)
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Browser.IsMuteAudio() {
		t.Fatal("disk browser.muteAudio should be false")
	}
	if app.SettingsDraft.BrowserMuteAudio {
		t.Fatal("draft must project muteAudio=false")
	}

	app.SetBrowserMuteAudio(true)
	cfg, err = config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !cfg.Browser.IsMuteAudio() {
		t.Fatal("disk browser.muteAudio should be true")
	}
	if !app.SettingsDraft.BrowserMuteAudio {
		t.Fatal("draft must project muteAudio=true")
	}
}

// 自定义启动参数：白名单内保存，非法参数拒绝且不写盘。
func TestSetBrowserLaunchArgsValidates(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.OpenSettings(SettingsSectionAgentBehavior)

	app.SetBrowserLaunchArgs("--autoplay-policy=no-user-gesture-required --use-angle=swiftshader")
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(cfg.Browser.LaunchArgs) != 2 {
		t.Fatalf("LaunchArgs = %v", cfg.Browser.LaunchArgs)
	}

	app.SetBrowserLaunchArgs("--no-sandbox")
	cfg, err = config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(cfg.Browser.LaunchArgs) != 2 {
		t.Fatalf("非法参数不应写盘：%v", cfg.Browser.LaunchArgs)
	}
}
