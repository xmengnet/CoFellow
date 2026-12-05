package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// newKindFilterApp 构造一家同时有对话/嵌入/语音模型的供应商。
func newKindFilterApp(t *testing.T) *ChatApp {
	t.Helper()
	withTempHome(t)
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "gw", Name: "GW", BaseURL: "https://gw.example/v1", APIKey: "k",
		Models: []config.ModelSpec{
			{ID: "chat-1"},
			{ID: "embed-1", Kind: config.ModelKindEmbedding},
			{ID: "voxtral-1", Kind: config.ModelKindTranscription},
		},
	}}
	cfg.Selection = config.Selection{ProviderID: "gw", ModelID: "chat-1"}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionModelProvider)
	app.SettingsDraft.SelectProviderForInspection("gw")
	return app
}

// TestModelKindFilterShowsOnlySelectedKind 守住类型筛选：
// 选「语音」时只应出现语音模型卡，对话/嵌入模型必须隐藏。
func TestModelKindFilterShowsOnlySelectedKind(t *testing.T) {
	app := newKindFilterApp(t)
	app.SettingsDraft.ModelKindFilter = config.ModelKindTranscription

	tt := ui.NewTesterWith(app.View, 1180, 860, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("启用模型 voxtral-1"); !ok {
		t.Fatal("voice model card missing under the voice filter")
	}
	for _, id := range []string{"chat-1", "embed-1"} {
		if _, ok := tt.Find("启用模型 " + id); ok {
			t.Fatalf("model %s still rendered under the voice filter", id)
		}
	}
}

// TestModelKindFilterExplainsEmptyVoice 守住空态指引：
// 没有语音模型时不能只渲染一片空白，必须告诉用户去语音页手填——
// 网关的 /models 不列语音模型是常态。
func TestModelKindFilterExplainsEmptyVoice(t *testing.T) {
	withTempHome(t)
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "gw", Name: "GW", BaseURL: "https://gw.example/v1",
		Models: []config.ModelSpec{{ID: "chat-1"}},
	}}
	cfg.Selection = config.Selection{ProviderID: "gw", ModelID: "chat-1"}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionModelProvider)
	app.SettingsDraft.SelectProviderForInspection("gw")
	app.SettingsDraft.ModelKindFilter = config.ModelKindTranscription

	tt := ui.NewTesterWith(app.View, 1180, 860, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("这家供应商没有语音模型。多数网关的 /models 不返回语音模型；到「设置 → 语音」可以直接手填模型名（例如 mistral/voxtral-mini-latest）。"); !ok {
		t.Fatal("empty voice state does not tell the user how to type a model name")
	}
}

// TestModelKindFilterCountsAllKinds 守住筛选标签的计数：
// 标签上要直接显示三类模型各有几个，用户不点也能知道有没有语音模型。
func TestModelKindFilterCountsAllKinds(t *testing.T) {
	app := newKindFilterApp(t)

	tt := ui.NewTesterWith(app.View, 1180, 860, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	for _, label := range []string{"全部 3", "对话 1", "嵌入 1", "语音 1"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("filter label %q missing", label)
		}
	}
}

// TestSelectProviderResetsKindFilter 守住切换供应商时筛选复位：
// 上一家停在「语音」，换一家不该还空着。
func TestSelectProviderResetsKindFilter(t *testing.T) {
	app := newKindFilterApp(t)
	app.SettingsDraft.ModelKindFilter = config.ModelKindTranscription
	app.SettingsDraft.SelectProviderForInspection("gw")
	if app.SettingsDraft.ModelKindFilter != "" {
		t.Fatalf("filter = %q after switching provider, want empty", app.SettingsDraft.ModelKindFilter)
	}
}
