package config

import "testing"

// 嵌入模型不能出现在对话模型菜单，也不能被选为当前对话模型。
func TestEnabledModels_ExcludesEmbeddings(t *testing.T) {
	p := ProviderConfig{Models: []ModelSpec{
		{ID: "deepseek-chat"},
		{ID: "mistral/mistral-embed", Kind: ModelKindEmbedding},
		{ID: "text-embedding-3-small"}, // 未标 kind，按命名族识别
		{ID: "bge-m3", Kind: ModelKindEmbedding, Disabled: true},
	}}

	chat := p.EnabledModels()
	if len(chat) != 1 || chat[0].ID != "deepseek-chat" {
		t.Fatalf("EnabledModels() = %+v, want only deepseek-chat", chat)
	}

	embedding := p.EnabledEmbeddingModels()
	if len(embedding) != 2 {
		t.Fatalf("EnabledEmbeddingModels() = %+v, want 2 enabled entries", embedding)
	}
}

func TestLooksLikeEmbeddingModel(t *testing.T) {
	cases := map[string]bool{
		"mistral/mistral-embed":          true,
		"copilot/text-embedding-3-small": true,
		"text-embedding-3-large":         true,
		"bge-m3":                         true,
		"nomic-embed-text":               true,
		"qwen3-embedding":                true,
		"deepseek-chat":                  false,
		"claude-sonnet-4-5":              false,
		"gpt-6-luna":                     false,
		// 名字里带 embed 但不是嵌入模型的少数情况，宁多显示不误藏：
		"embedded-systems-codegen-model": true,
	}
	for id, want := range cases {
		if got := LooksLikeEmbeddingModel(id); got != want {
			t.Errorf("LooksLikeEmbeddingModel(%q) = %v, want %v", id, got, want)
		}
	}
}

func TestNormalizeModelKind(t *testing.T) {
	if NormalizeModelKind("embedding") != ModelKindEmbedding {
		t.Error("embedding should normalize to ModelKindEmbedding")
	}
	if NormalizeModelKind("chat") != "" {
		t.Error("chat should normalize to empty (default)")
	}
	if NormalizeModelKind("bogus") != "" {
		t.Error("unknown kinds must fall back to the chat default")
	}
}

// kind 必须随配置往返：写入模型目录后再读出来仍是嵌入模型。
func TestModelKindRoundTrip(t *testing.T) {
	home := t.TempDir()
	prev := AppHome()
	SetCustomAppHome(home)
	t.Cleanup(func() { SetCustomAppHome(prev) })

	cfg := DefaultConfig()
	cfg.Providers = []ProviderConfig{{
		ID: "gw", Name: "Gateway", Protocol: ProtocolOpenAI, BaseURL: "http://localhost:1234/v1",
		Models: []ModelSpec{
			{ID: "mistral/mistral-embed", Kind: ModelKindEmbedding},
			{ID: "glm-4-flash"},
		},
	}}
	cfg.Selection = Selection{ProviderID: "gw", ModelID: "glm-4-flash"}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	loaded, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	p, ok := loaded.FindProvider("gw")
	if !ok {
		t.Fatal("provider gw missing after round trip")
	}
	m, ok := p.ModelByID("mistral/mistral-embed")
	if !ok || !m.IsEmbedding() {
		t.Fatalf("embedding kind lost in round trip: %+v", m)
	}
	if chat := p.EnabledModels(); len(chat) != 1 || chat[0].ID != "glm-4-flash" {
		t.Fatalf("chat models after load = %+v", chat)
	}
}

// 选择被指到嵌入模型时必须回落到对话模型：否则请求会打到 /chat/completions。
func TestResolveSelection_SkipsEmbeddingModel(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Providers = []ProviderConfig{{
		ID: "gw", Name: "Gateway", Protocol: ProtocolOpenAI, BaseURL: "http://localhost:1234/v1",
		Models: []ModelSpec{
			{ID: "mistral/mistral-embed", Kind: ModelKindEmbedding},
			{ID: "glm-4-flash"},
		},
	}}
	cfg.Selection = Selection{ProviderID: "gw", ModelID: "mistral/mistral-embed"}

	resolved, ok := cfg.ResolveSelection()
	if !ok {
		t.Fatal("ResolveSelection should fall back to a chat model")
	}
	if resolved.ModelName != "glm-4-flash" {
		t.Errorf("resolved model = %q, want glm-4-flash", resolved.ModelName)
	}

	// 按模型 ID 反查供应商也必须跳过嵌入模型。
	if _, _, found := cfg.FindProviderByModelID("mistral/mistral-embed"); found {
		t.Error("FindProviderByModelID must not return an embedding model")
	}
}
