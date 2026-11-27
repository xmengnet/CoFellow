package config

import (
	"os"
	"testing"
)

func TestDefaultWebSearchConfig_ProviderChain(t *testing.T) {
	cfg := DefaultWebSearchConfig()
	if cfg.Enabled {
		t.Fatal("WebSearch must default disabled")
	}
	if cfg.Source != WebSearchSourceAuto {
		t.Fatalf("default source = %q, want auto", cfg.Source)
	}
	if cfg.TimeRange != "anytime" {
		t.Fatalf("default timeRange = %q, want anytime", cfg.TimeRange)
	}
	if len(cfg.Providers) != len(webSearchProviderOrder) {
		t.Fatalf("default providers = %d, want %d", len(cfg.Providers), len(webSearchProviderOrder))
	}
	for i, id := range webSearchProviderOrder {
		if cfg.Providers[i].ID != id {
			t.Fatalf("provider[%d] = %q, want %q", i, cfg.Providers[i].ID, id)
		}
		if cfg.Providers[i].Enabled {
			t.Fatalf("provider %q should default disabled", id)
		}
	}
}

func TestWebSearchProviderOrder_MatchesLobeHub(t *testing.T) {
	want := []string{
		WebSearchProviderDeepSeek,
		WebSearchProviderTavily,
		WebSearchProviderBrave,
		WebSearchProviderExa,
		WebSearchProviderBocha,
		WebSearchProviderGoogle,
		WebSearchProviderSearXNG,
		WebSearchProviderSearch1API,
		WebSearchProviderJina,
		WebSearchProviderFirecrawl,
		WebSearchProviderKagi,
		WebSearchProviderAnspire,
	}
	if len(webSearchProviderOrder) != len(want) {
		t.Fatalf("provider order length = %d, want %d", len(webSearchProviderOrder), len(want))
	}
	for i := range want {
		if webSearchProviderOrder[i] != want[i] {
			t.Fatalf("provider[%d] = %q, want %q", i, webSearchProviderOrder[i], want[i])
		}
	}
}

func TestWebSearchConfigNormalize_PreservesOrderAndFillsMissing(t *testing.T) {
	cfg := WebSearchConfig{
		Source:    "invalid",
		TimeRange: "quarter",
		Providers: []WebSearchProviderConfig{
			{ID: WebSearchProviderBrave, Enabled: true, APIKey: "brave-key"},
			{ID: "unknown-provider", APIKey: "ignored"},
			{ID: WebSearchProviderBrave, APIKey: "duplicate"},
		},
	}
	cfg.Normalize()

	if cfg.Source != WebSearchSourceAuto {
		t.Fatalf("source = %q, want auto", cfg.Source)
	}
	if cfg.TimeRange != "anytime" {
		t.Fatalf("timeRange = %q, want anytime", cfg.TimeRange)
	}
	if cfg.Providers[0].ID != WebSearchProviderBrave || cfg.Providers[0].APIKey != "brave-key" || !cfg.Providers[0].Enabled {
		t.Fatalf("existing provider order/fields must be preserved: %+v", cfg.Providers[0])
	}
	if len(cfg.Providers) != len(webSearchProviderOrder) {
		t.Fatalf("providers = %d, want %d", len(cfg.Providers), len(webSearchProviderOrder))
	}
	seen := make(map[string]bool, len(cfg.Providers))
	for _, provider := range cfg.Providers {
		if seen[provider.ID] {
			t.Fatalf("duplicate provider %q", provider.ID)
		}
		seen[provider.ID] = true
		if provider.ID != WebSearchProviderBrave && provider.Enabled {
			t.Fatalf("filled provider %q must default disabled", provider.ID)
		}
	}
}

func TestWebSearchConfigNormalize_MigratesLegacyAllEnabledDefaults(t *testing.T) {
	clearWebSearchEnv(t)
	cfg := DefaultWebSearchConfig()
	cfg.Enabled = true
	for i := range cfg.Providers {
		cfg.Providers[i].Enabled = true
	}

	cfg.Normalize()

	if cfg.Enabled {
		t.Fatal("legacy untouched defaults must be disabled")
	}
	for _, provider := range cfg.Providers {
		if provider.Enabled {
			t.Fatalf("legacy provider %q must be disabled", provider.ID)
		}
	}
	if cfg.DefaultsRevision == nil || *cfg.DefaultsRevision != 1 {
		t.Fatalf("defaults revision = %v, want 1", cfg.DefaultsRevision)
	}
}

func TestWebSearchConfigNormalize_MigratesLegacyConfigWithoutProviders(t *testing.T) {
	clearWebSearchEnv(t)
	cfg := WebSearchConfig{
		Enabled:    true,
		Source:     WebSearchSourceAuto,
		MaxResults: 5,
	}

	cfg.Normalize()

	if cfg.Enabled {
		t.Fatal("legacy config without providers must be disabled")
	}
	if len(cfg.Providers) != len(webSearchProviderOrder) {
		t.Fatalf("providers = %d, want %d", len(cfg.Providers), len(webSearchProviderOrder))
	}
	for _, provider := range cfg.Providers {
		if provider.Enabled {
			t.Fatalf("filled provider %q must default disabled", provider.ID)
		}
	}
	if cfg.DefaultsRevision == nil || *cfg.DefaultsRevision != 1 {
		t.Fatalf("defaults revision = %v, want 1", cfg.DefaultsRevision)
	}
}

// TestLoadConfig_MigratesLegacyWebSearchWithoutProvidersKey 覆盖真实读取路径：
// DefaultConfig 会预填 Providers，必须按原始 JSON 判断旧配置是否缺少来源段。
func TestLoadConfig_MigratesLegacyWebSearchWithoutProvidersKey(t *testing.T) {
	clearWebSearchEnv(t)
	prev := AppHome()
	SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { SetCustomAppHome(prev) })

	legacy := []byte(`{
  "webSearch": {
    "enabled": true,
    "source": "auto",
    "maxResults": 5
  }
}`)
	if err := os.WriteFile(ConfigFilePath(), legacy, 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if cfg.WebSearch.Enabled {
		t.Fatal("legacy config without providers must be disabled")
	}
	if len(cfg.WebSearch.Providers) != len(webSearchProviderOrder) {
		t.Fatalf("providers = %d, want %d", len(cfg.WebSearch.Providers), len(webSearchProviderOrder))
	}
	for _, provider := range cfg.WebSearch.Providers {
		if provider.Enabled {
			t.Fatalf("provider %q must default disabled", provider.ID)
		}
	}
}

func TestWebSearchConfigNormalize_KeepsLegacySingleKeyConfig(t *testing.T) {
	clearWebSearchEnv(t)
	legacyKey := "legacy" + "-key"
	cfg := WebSearchConfig{
		Enabled:    true,
		Source:     WebSearchSourceAuto,
		APIKey:     legacyKey,
		Endpoint:   "https://search.example.com",
		MaxResults: 5,
	}

	cfg.Normalize()

	if !cfg.Enabled {
		t.Fatal("legacy single-key search config must keep the user's enabled state")
	}
	if cfg.APIKey != legacyKey || cfg.Endpoint != "https://search.example.com" {
		t.Fatal("legacy single-key search config must keep its credentials")
	}
}

func TestWebSearchConfigNormalize_KeepsUserConfiguredLegacy(t *testing.T) {
	clearWebSearchEnv(t)
	cfg := DefaultWebSearchConfig()
	cfg.Enabled = true
	for i := range cfg.Providers {
		cfg.Providers[i].Enabled = true
		if cfg.Providers[i].ID == WebSearchProviderTavily {
			cfg.Providers[i].APIKey = "configured-key"
		}
	}

	cfg.Normalize()

	if !cfg.Enabled {
		t.Fatal("a configured source must keep the user's enabled state")
	}
	found := false
	for _, provider := range cfg.Providers {
		if provider.ID == WebSearchProviderTavily && provider.Enabled && provider.APIKey == "configured-key" {
			found = true
		}
	}
	if !found {
		t.Fatal("configured provider must keep its credentials and enabled state")
	}
}

func TestWebSearchConfigNormalize_KeepsExplicitUserChoice(t *testing.T) {
	clearWebSearchEnv(t)
	cfg := DefaultWebSearchConfig()
	cfg.Enabled = true

	cfg.Normalize()

	if !cfg.Enabled {
		t.Fatal("an explicit WebSearch enabled choice must be preserved")
	}
}

func clearWebSearchEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"DEEPSEEK_API_KEY",
		"TAVILY_API_KEY",
		"BRAVE_API_KEY",
		"EXA_API_KEY",
		"BOCHA_API_KEY",
		"GOOGLE_PSE_API_KEY",
		"GOOGLE_PSE_ENGINE_ID",
		"SEARXNG_URL",
		"SEARCH1API_SEARCH_API_KEY",
		"SEARCH1API_API_KEY",
		"JINA_READER_API_KEY",
		"JINA_API_KEY",
		"FIRECRAWL_API_KEY",
		"KAGI_API_KEY",
		"ANSPIRE_API_KEY",
	} {
		t.Setenv(key, "")
	}
}

func TestWebSearchProviderConfig_IsConfigured(t *testing.T) {
	cases := []struct {
		name     string
		provider WebSearchProviderConfig
		want     bool
	}{
		{"deepseek-key", WebSearchProviderConfig{ID: WebSearchProviderDeepSeek, APIKey: "key"}, true},
		{"deepseek-empty", WebSearchProviderConfig{ID: WebSearchProviderDeepSeek}, false},
		{"tavily-key", WebSearchProviderConfig{ID: WebSearchProviderTavily, APIKey: "key"}, true},
		{"brave-empty", WebSearchProviderConfig{ID: WebSearchProviderBrave}, false},
		{"google-needs-engine", WebSearchProviderConfig{ID: WebSearchProviderGoogle, APIKey: "key"}, false},
		{"google-ready", WebSearchProviderConfig{ID: WebSearchProviderGoogle, APIKey: "key", EngineID: "cx"}, true},
		{"searxng-url", WebSearchProviderConfig{ID: WebSearchProviderSearXNG, Endpoint: "https://searx.example.com"}, true},
		{"searxng-empty", WebSearchProviderConfig{ID: WebSearchProviderSearXNG}, false},
		{"search1api-key", WebSearchProviderConfig{ID: WebSearchProviderSearch1API, APIKey: "key"}, true},
		{"search1api-empty", WebSearchProviderConfig{ID: WebSearchProviderSearch1API}, false},
		{"jina-key", WebSearchProviderConfig{ID: WebSearchProviderJina, APIKey: "key"}, true},
		{"jina-empty", WebSearchProviderConfig{ID: WebSearchProviderJina}, false},
		{"firecrawl-key", WebSearchProviderConfig{ID: WebSearchProviderFirecrawl, APIKey: "key"}, true},
		{"firecrawl-empty", WebSearchProviderConfig{ID: WebSearchProviderFirecrawl}, false},
		{"kagi-key", WebSearchProviderConfig{ID: WebSearchProviderKagi, APIKey: "key"}, true},
		{"kagi-empty", WebSearchProviderConfig{ID: WebSearchProviderKagi}, false},
		{"anspire-key", WebSearchProviderConfig{ID: WebSearchProviderAnspire, APIKey: "key"}, true},
		{"anspire-empty", WebSearchProviderConfig{ID: WebSearchProviderAnspire}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.provider.IsConfigured(); got != tc.want {
				t.Fatalf("IsConfigured() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWebSearchProviderConfig_EnvFallback(t *testing.T) {
	tests := []struct {
		envKey   string
		provider string
	}{
		{"DEEPSEEK_API_KEY", WebSearchProviderDeepSeek},
		{"TAVILY_API_KEY", WebSearchProviderTavily},
		{"SEARCH1API_SEARCH_API_KEY", WebSearchProviderSearch1API},
		{"JINA_READER_API_KEY", WebSearchProviderJina},
		{"FIRECRAWL_API_KEY", WebSearchProviderFirecrawl},
		{"KAGI_API_KEY", WebSearchProviderKagi},
		{"ANSPIRE_API_KEY", WebSearchProviderAnspire},
	}
	for _, tc := range tests {
		t.Run(tc.provider, func(t *testing.T) {
			t.Setenv(tc.envKey, "env-key")
			provider := WebSearchProviderConfig{ID: tc.provider}
			if !provider.IsConfigured() {
				t.Fatalf("expected %s to mark provider configured", tc.envKey)
			}
		})
	}
}

// TestWebSearchConfigNormalize_TavilyDepth 钉住深度字段的归一化：
// advanced 原样保留，空值/非法值回落到 basic（GUI 不跟随环境变量）。
func TestWebSearchConfigNormalize_TavilyDepth(t *testing.T) {
	cfg := WebSearchConfig{TavilySearchDepth: "ADVANCED", TavilyExtractDepth: "deep"}
	cfg.Normalize()
	if cfg.TavilySearchDepth != WebSearchDepthAdvanced {
		t.Fatalf("search depth = %q, want advanced", cfg.TavilySearchDepth)
	}
	if cfg.TavilyExtractDepth != WebSearchDepthBasic {
		t.Fatalf("extract depth = %q, want basic", cfg.TavilyExtractDepth)
	}

	cfg = WebSearchConfig{}
	cfg.Normalize()
	if cfg.TavilySearchDepth != WebSearchDepthBasic || cfg.TavilyExtractDepth != WebSearchDepthBasic {
		t.Fatalf("empty depths must fall back to basic: %+v", cfg)
	}
}
