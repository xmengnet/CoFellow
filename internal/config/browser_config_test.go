package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// browser.showWindow 是 2026-12-07 新增的浏览器工具开关。
// 缺失字段必须回落为 headless（不弹窗）：这是对齐后的默认行为，
// 旧配置升级后不能再出现「每次调用弹出最大化浏览器窗口」。

func TestBrowserConfigShowWindowDefaultsOff(t *testing.T) {
	var b BrowserConfig
	if b.IsShowWindow() {
		t.Fatal("缺失的 showWindow 字段必须回落为 headless")
	}

	on := true
	b.ShowWindow = &on
	if !b.IsShowWindow() {
		t.Fatal("显式开启后应为 true")
	}

	off := false
	b.ShowWindow = &off
	if b.IsShowWindow() {
		t.Fatal("显式关闭后应为 false")
	}
}

// 旧配置（没有 browser 段或只有 executable）读盘后必须仍是 headless。
func TestBrowserConfigLegacyJSONStaysHeadless(t *testing.T) {
	cases := []string{
		`{}`,
		`{"browser":{}}`,
		`{"browser":{"executable":"/usr/bin/chromium"}}`,
	}
	for _, raw := range cases {
		var cfg AppConfig
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		if cfg.Browser.IsShowWindow() {
			t.Errorf("%s: legacy config must stay headless", raw)
		}
	}
}

// 显式开启后必须能写盘并读回（否则设置页开关重启即失效）。
func TestBrowserConfigShowWindowRoundTrip(t *testing.T) {
	on := true
	cfg := DefaultConfig()
	cfg.Browser.ShowWindow = &on

	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(data), `"showWindow":true`) {
		t.Fatalf("browser.showWindow not serialized: %s", data)
	}

	var back AppConfig
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !back.Browser.IsShowWindow() {
		t.Fatal("showWindow=true must survive a round trip")
	}
}

// 默认配置本身必须是 headless（防止有人把默认值改成弹窗）。
func TestDefaultConfigBrowserHeadless(t *testing.T) {
	if DefaultConfig().Browser.IsShowWindow() {
		t.Fatal("DefaultConfig must keep the browser window hidden")
	}
}

// browser.muteAudio 缺失时必须默认静音：headless 播放音频用户无法手动静音。
func TestBrowserConfigMuteAudioDefaultsOn(t *testing.T) {
	var b BrowserConfig
	if !b.IsMuteAudio() {
		t.Fatal("缺失的 muteAudio 字段必须回落为静音")
	}

	off := false
	b.MuteAudio = &off
	if b.IsMuteAudio() {
		t.Fatal("显式关闭后应为 false")
	}

	on := true
	b.MuteAudio = &on
	if !b.IsMuteAudio() {
		t.Fatal("显式开启后应为 true")
	}
}

// launchArgs 必须能往返 JSON，且空值不写盘。
func TestBrowserConfigLaunchArgsRoundTrip(t *testing.T) {
	raw := `{"launchArgs":["--autoplay-policy=no-user-gesture-required","--use-angle=swiftshader"]}`
	var b BrowserConfig
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(b.LaunchArgs) != 2 {
		t.Fatalf("LaunchArgs = %v", b.LaunchArgs)
	}
	out, err := json.Marshal(BrowserConfig{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(out), "launchArgs") {
		t.Fatalf("空 launchArgs 不应写盘：%s", out)
	}
}
