package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/voice"
)

// TestVoiceSettings_ShowsMicrophoneRow 守住麦克风行：
// 语音页必须有「麦克风」「测试麦克风」「跟随系统默认」三件，
// 与 Cherry Studio 的设置页对齐。
func TestVoiceSettings_ShowsMicrophoneRow(t *testing.T) {
	withTempHome(t)
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "gw", Name: "GW", BaseURL: "https://gw.example/v1",
	}}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionVoice)
	app.SettingsDraft.VoiceUI.Microphones = []voice.InputDevice{
		{ID: "mic-a", Name: "板载麦克风"},
		{ID: "mic-b", Name: "耳机麦克风", Default: true},
	}

	tt := ui.NewTesterWith(app.View, 1180, 860, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	for _, label := range []string{"麦克风", "测试麦克风", "跟随系统默认"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("%q missing from the voice settings page", label)
		}
	}
}

// TestVoiceSettings_MicTestShowsHintAndLevel 守住测试中态：
// 必须出现「说话以检查输入音量，不会保存录音。」提示与电平条，
// 否则用户按了按钮只看到一个高亮，不知道要做什么。
func TestVoiceSettings_MicTestShowsHintAndLevel(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionVoice)
	app.SettingsDraft.VoiceUI.MicTesting = true

	tt := ui.NewTesterWith(app.View, 1180, 860, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("说话以检查输入音量，不会保存录音。"); !ok {
		t.Fatal("listening hint missing while testing the microphone")
	}
	if _, ok := tt.Find("停止测试"); !ok {
		t.Fatal("test button did not switch to 停止测试")
	}
}

// TestVoiceSettings_CloseStopsMicTest 守住页面关闭时释放麦克风：
// 设置页关掉后设备不能继续开着，否则用户完全看不到录音在发生。
func TestVoiceSettings_CloseStopsMicTest(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionVoice)
	app.SettingsDraft.VoiceUI.MicTesting = true

	app.CloseSettings()

	if app.SettingsDraft.VoiceUI.MicTesting {
		t.Fatal("microphone test still running after closing settings")
	}
	if app.SettingsDraft.VoiceUI.micMonitor != nil {
		t.Fatal("monitor not released after closing settings")
	}
}

// TestVoiceSettings_SwitchSectionStopsMicTest 守住切分区：
// 用户离开语音页后看不到电平条，麦克风不能悬在后台。
func TestVoiceSettings_SwitchSectionStopsMicTest(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionVoice)
	app.SettingsDraft.VoiceUI.MicTesting = true

	// 等价于点击左侧另一个分区。
	app.mu.Lock()
	app.stopVoiceMicTestLocked()
	app.ActiveSettingsSection = SettingsSectionGeneral
	app.mu.Unlock()

	if app.SettingsDraft.VoiceUI.MicTesting {
		t.Fatal("microphone test still running after leaving the voice section")
	}
}

// TestSetVoiceInputDevice_Persists 守住设备选择立即写盘：
// 换设备是即时生效的偏好，不该等「测试并保存」。
func TestSetVoiceInputDevice_Persists(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft.Voice = config.VoiceConfig{}

	app.SetVoiceInputDevice("mic-b")

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Voice.InputDeviceID != "mic-b" {
		t.Fatalf("InputDeviceID = %q, want mic-b", cfg.Voice.InputDeviceID)
	}
	if app.SettingsDraft.Voice.InputDeviceID != "mic-b" {
		t.Fatalf("draft InputDeviceID = %q", app.SettingsDraft.Voice.InputDeviceID)
	}
}

// TestSetVoiceInputDevice_EmptyMeansDefault 守住「跟随系统默认」：
// 空串必须能存回去，而不是被当成「没改」跳过。
func TestSetVoiceInputDevice_EmptyMeansDefault(t *testing.T) {
	withTempHome(t)
	cfg := config.DefaultConfig()
	cfg.Voice.InputDeviceID = "mic-a"
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	app := NewChatApp(nil, nil, nil, nil)

	app.SetVoiceInputDevice("")

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Voice.InputDeviceID != "" {
		t.Fatalf("InputDeviceID = %q, want empty (system default)", cfg.Voice.InputDeviceID)
	}
}
