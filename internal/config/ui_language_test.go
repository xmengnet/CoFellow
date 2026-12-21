package config

import "testing"

func TestNormalizeUILanguage(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", UILanguageSystem},
		{"system", UILanguageSystem},
		{"auto", UILanguageSystem},
		{"zh", UILanguageZhHans},
		{"zh-CN", UILanguageZhHans},
		{"zh-Hans", UILanguageZhHans},
		{"zh-Hans-CN", UILanguageZhHans},
		{"zh_TW", UILanguageZhHans},
		{"en", UILanguageEn},
		{"en-US", UILanguageEn},
		{"en-GB", UILanguageEn},
		{"fr", UILanguageSystem},
		{"  EN-us  ", UILanguageEn},
	}
	for _, tc := range cases {
		if got := NormalizeUILanguage(tc.in); got != tc.want {
			t.Errorf("NormalizeUILanguage(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAppConfigUILanguageValue(t *testing.T) {
	var nilCfg *AppConfig
	if got := nilCfg.UILanguageValue(); got != UILanguageSystem {
		t.Fatalf("nil config = %q, want system", got)
	}
	cfg := &AppConfig{UILanguage: "zh-CN"}
	if got := cfg.UILanguageValue(); got != UILanguageZhHans {
		t.Fatalf("UILanguageValue = %q, want zh-Hans", got)
	}
}
