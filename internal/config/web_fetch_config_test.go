package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultWebFetchConfig_PreservesTavilyFallback(t *testing.T) {
	cfg := DefaultWebFetchConfig()
	if cfg.Source != WebFetchSourceAuto {
		t.Fatalf("source = %q, want auto", cfg.Source)
	}
	if len(cfg.Providers) != 2 {
		t.Fatalf("providers = %d, want 2", len(cfg.Providers))
	}
	if cfg.Providers[0].ID != WebFetchProviderDeepSeek || cfg.Providers[0].Enabled {
		t.Fatalf("deepseek = %+v, want disabled first", cfg.Providers[0])
	}
	if cfg.Providers[1].ID != WebFetchProviderTavily || !cfg.Providers[1].Enabled {
		t.Fatalf("tavily = %+v, want enabled fallback", cfg.Providers[1])
	}
}

func TestWebFetchConfigNormalize_ZeroValueUsesDefaults(t *testing.T) {
	var cfg WebFetchConfig
	cfg.Normalize()

	if cfg.Source != WebFetchSourceAuto {
		t.Fatalf("source = %q, want auto", cfg.Source)
	}
	if len(cfg.Providers) != 2 {
		t.Fatalf("providers = %d, want 2", len(cfg.Providers))
	}
	if !webFetchConfigProviderEnabled(cfg, WebFetchProviderTavily) {
		t.Fatal("zero-value webFetch must inherit the default Tavily fallback")
	}
}

func TestWebFetchConfigNormalize_PreservesOrderAndDropsUnknown(t *testing.T) {
	cfg := WebFetchConfig{
		Source: "invalid",
		Providers: []WebFetchProviderConfig{
			{ID: WebFetchProviderTavily, Enabled: false},
			{ID: "unknown", Enabled: true},
			{ID: WebFetchProviderTavily, Enabled: true},
		},
	}
	cfg.Normalize()

	if cfg.Source != WebFetchSourceAuto {
		t.Fatalf("source = %q, want auto", cfg.Source)
	}
	if len(cfg.Providers) != 2 {
		t.Fatalf("providers = %d, want 2", len(cfg.Providers))
	}
	if cfg.Providers[0].ID != WebFetchProviderTavily || cfg.Providers[0].Enabled {
		t.Fatalf("tavily = %+v, want preserved disabled", cfg.Providers[0])
	}
	if cfg.Providers[1].ID != WebFetchProviderDeepSeek || cfg.Providers[1].Enabled {
		t.Fatalf("filled deepseek = %+v, want disabled", cfg.Providers[1])
	}
}

func TestWebFetchConfigNormalize_DoesNotReenableExplicitProviderChoice(t *testing.T) {
	cfg := WebFetchConfig{
		Source: WebFetchSourceProvider,
		Providers: []WebFetchProviderConfig{
			{ID: WebFetchProviderDeepSeek, Enabled: true},
		},
	}
	cfg.Normalize()

	if cfg.Source != WebFetchSourceProvider {
		t.Fatalf("source = %q, want provider", cfg.Source)
	}
	if len(cfg.Providers) != 2 {
		t.Fatalf("providers = %d, want 2", len(cfg.Providers))
	}
	if cfg.Providers[0].ID != WebFetchProviderDeepSeek || !cfg.Providers[0].Enabled {
		t.Fatalf("deepseek = %+v, want enabled", cfg.Providers[0])
	}
	if cfg.Providers[1].ID != WebFetchProviderTavily || cfg.Providers[1].Enabled {
		t.Fatalf("filled tavily = %+v, want disabled", cfg.Providers[1])
	}
}

func TestLoadConfig_DefaultWebFetchPreservesTavilyFallback(t *testing.T) {
	dir := t.TempDir()
	prev := AppHome()
	SetCustomAppHome(dir)
	t.Cleanup(func() { SetCustomAppHome(prev) })

	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"webSearch":{"enabled":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.WebFetch.Source != WebFetchSourceAuto {
		t.Fatalf("source = %q, want auto", cfg.WebFetch.Source)
	}
	if !webFetchConfigProviderEnabled(cfg.WebFetch, WebFetchProviderTavily) {
		t.Fatal("old config without webFetch must keep Tavily fallback enabled")
	}
}

func TestAppConfigJSONRoundTrip_WebFetch(t *testing.T) {
	cfg := DefaultConfig()
	cfg.WebFetch.Source = WebFetchSourceProvider
	for i := range cfg.WebFetch.Providers {
		if cfg.WebFetch.Providers[i].ID == WebFetchProviderDeepSeek {
			cfg.WebFetch.Providers[i].Enabled = true
		}
	}

	data, err := cfg.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	var back AppConfig
	if err := back.UnmarshalJSON(data); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if back.WebFetch.Source != WebFetchSourceProvider {
		t.Fatalf("source = %q, want provider", back.WebFetch.Source)
	}
	if !webFetchConfigProviderEnabled(back.WebFetch, WebFetchProviderDeepSeek) {
		t.Fatal("DeepSeek fetch provider must survive JSON round-trip")
	}
}

func webFetchConfigProviderEnabled(cfg WebFetchConfig, id string) bool {
	for _, provider := range cfg.Providers {
		if provider.ID == id {
			return provider.Enabled
		}
	}
	return false
}
