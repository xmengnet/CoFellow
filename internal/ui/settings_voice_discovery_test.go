package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// TestMergeDiscoveredModelsKeepsTranscription 守住拉取不删语音模型：
// 网关的 /models 不列语音模型，合并时必须把本地标记过的条目原样保留，
// 否则用户每点一次「获取模型列表」，语音入口就失效一次。
func TestMergeDiscoveredModelsKeepsTranscription(t *testing.T) {
	p := config.ProviderConfig{
		ID: "gw", BaseURL: "https://gw.example/v1",
		Models: []config.ModelSpec{
			{ID: "chat-1"},
			{ID: "mistral/voxtral-mini-latest", Kind: config.ModelKindTranscription},
			{ID: "text-embedding-3-small", Kind: config.ModelKindEmbedding},
		},
	}
	remote := []config.ModelSpec{
		{ID: "chat-1"},
		{ID: "chat-2"},
		// 远端也返回了同名语音模型，但没带 Kind：必须沿用本地的用途标记。
		{ID: "mistral/voxtral-mini-latest"},
	}
	merged := mergeDiscoveredModels(p, remote)

	byID := map[string]config.ModelSpec{}
	for _, m := range merged.Models {
		byID[m.ID] = m
	}
	if _, ok := byID["mistral/voxtral-mini-latest"]; !ok {
		t.Fatal("transcription model dropped by merge")
	}
	if kind := byID["mistral/voxtral-mini-latest"].Kind; kind != config.ModelKindTranscription {
		t.Fatalf("kind = %q, want transcription (remote entry must inherit local kind)", kind)
	}
	if _, ok := byID["text-embedding-3-small"]; !ok {
		t.Fatal("embedding model dropped by merge")
	}
	if _, ok := byID["chat-2"]; !ok {
		t.Fatal("new remote model missing")
	}
}

// TestDiscoverVoiceModelsPicksRemoteTranscription 守住拉取接线：
// 远端声明 type=transcription 的模型应被识别、写入目录并出现在候选里。
func TestDiscoverVoiceModelsPicksRemoteTranscription(t *testing.T) {
	withTempHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %q, want /v1/models", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "chat-1", "type": "model"},
				{"id": "voxtral-mini", "type": "transcription"},
				{"id": "embed-1", "type": "embedding"},
			},
		})
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "gw", Name: "GW", BaseURL: srv.URL + "/v1", APIKey: "k",
	}}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft = SettingsFromConfig(cfg, "", "")
	app.DiscoverVoiceModels("gw")

	if app.SettingsDraft.VoiceUI.Discovering {
		t.Fatal("discovery did not finish")
	}
	if len(app.SettingsDraft.VoiceUI.Candidates) != 1 ||
		app.SettingsDraft.VoiceUI.Candidates[0].ID != "voxtral-mini" {
		t.Fatalf("candidates = %+v, want only voxtral-mini", app.SettingsDraft.VoiceUI.Candidates)
	}
	if !strings.Contains(app.SettingsDraft.VoiceUI.DiscoverHint, "1 个语音模型") {
		t.Fatalf("hint = %q", app.SettingsDraft.VoiceUI.DiscoverHint)
	}
}

// TestDiscoverVoiceModelsExplainsMissingModels 守住网关场景的提示：
// 远端一个语音模型都没有时，必须明确告诉用户去手填，
// 否则按钮点了毫无变化，看起来像坏了。
func TestDiscoverVoiceModelsExplainsMissingModels(t *testing.T) {
	withTempHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"id": "chat-1", "type": "model"}},
		})
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "gw", Name: "GW", BaseURL: srv.URL + "/v1", APIKey: "k",
	}}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft = SettingsFromConfig(cfg, "", "")
	app.DiscoverVoiceModels("gw")

	if !strings.Contains(app.SettingsDraft.VoiceUI.DiscoverHint, "手填") {
		t.Fatalf("hint = %q, want it to tell the user to type the model name", app.SettingsDraft.VoiceUI.DiscoverHint)
	}
}
