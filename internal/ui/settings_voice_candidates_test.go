package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// TestVoiceSettings_SyncsCandidatesFromDraft 守住「模型设置里刚勾的语音模型
// 立刻出现在语音页下拉」：候选是打开设置页时的快照，不同步的话用户必须
// 关掉设置页再打开才能选到。
func TestVoiceSettings_SyncsCandidatesFromDraft(t *testing.T) {
	withTempHome(t)
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "gw", Name: "GW", BaseURL: "https://gw.example/v1",
		Models: []config.ModelSpec{{ID: "chat-1"}},
	}}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionVoice)
	app.SettingsDraft.VoiceUI.ProviderID = "gw"
	app.SettingsDraft.VoiceUI.lastProviderID = "gw"
	app.SettingsDraft.VoiceUI.Candidates = nil
	app.SettingsDraft.VoiceUI.candidatesSig = ""

	// 模拟用户在「模型设置」里给该供应商勾上语音识别模型。
	for i := range app.SettingsDraft.Providers {
		if app.SettingsDraft.Providers[i].ID == "gw" {
			app.SettingsDraft.Providers[i].Models = append(
				app.SettingsDraft.Providers[i].Models,
				config.ModelSpec{ID: "mistral/voxtral-mini-latest", Kind: config.ModelKindTranscription},
			)
		}
	}

	tt := ui.NewTesterWith(app.View, 1180, 860, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if len(app.SettingsDraft.VoiceUI.Candidates) != 1 ||
		app.SettingsDraft.VoiceUI.Candidates[0].ID != "mistral/voxtral-mini-latest" {
		t.Fatalf("candidates = %+v, want the draft's transcription model", app.SettingsDraft.VoiceUI.Candidates)
	}
}
