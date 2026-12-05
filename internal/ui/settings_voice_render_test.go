package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// TestSettingsVoiceRenders 保证语音设置页在「已配置」与「未配置」两种状态下
// 都能渲染：下拉没有候选、供应商为空、模型指向已删除条目都是真实会遇到的
// 状态，渲染期 panic 会让整个设置弹窗打不开。
func TestSettingsVoiceRenders(t *testing.T) {
	withTempHome(t)

	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "p1", Name: "P1", BaseURL: "https://api.example.com/v1",
		Models: []config.ModelSpec{
			{ID: "whisper-1", Kind: config.ModelKindTranscription},
		},
	}}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionVoice)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("设置"); !ok {
		t.Fatal("settings header is missing on the voice page")
	}

	// 未选择模型：同页仍要能渲染（下拉为空态）。
	app.SettingsDraft.VoiceUI.Model = ""
	app.SettingsDraft.VoiceUI.Candidates = nil
	tt.Frame()
}

// TestComposerVoiceButtonHiddenByDefault 守住「选了语音模型才显示」：
// 默认配置下输入框工具栏里没有麦克风按钮。
func TestComposerVoiceButtonHiddenByDefault(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("语音输入"); ok {
		t.Fatal("voice button rendered without a configured voice model")
	}
}

// TestComposerVoiceButtonShownWhenConfigured 守住配置后按钮出现：
// 这是「模型设置里勾语音 + 设置页选中」之后用户唯一能看到的入口。
func TestComposerVoiceButtonShownWhenConfigured(t *testing.T) {
	withTempHome(t)

	cfg := config.DefaultConfig()
	cfg.Voice = config.VoiceConfig{ProviderID: "p1", Model: "whisper-1"}
	cfg.Providers = []config.ProviderConfig{{
		ID: "p1", Name: "P1", BaseURL: "https://api.example.com/v1", APIKey: "k",
		Models: []config.ModelSpec{{ID: "whisper-1", Kind: config.ModelKindTranscription}},
	}}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("语音输入"); !ok {
		t.Fatal("voice button missing with a configured voice model")
	}
}
