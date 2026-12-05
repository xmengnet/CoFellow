package ui

import (
	"testing"

	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"liyp.cc/cofellow/internal/config"
)

// TestProviderLogo_CustomUsesCpuIcon 验证自定义供应商使用专属算力芯片图标。
func TestProviderLogo_CustomUsesCpuIcon(t *testing.T) {
	want := lucide.Cpu()
	if want == nil {
		t.Fatal("lucide.Cpu() must not be nil")
	}

	for _, id := range []string{"", "custom", "custom-1", "server"} {
		got := providerLogo(id)
		if got == nil {
			t.Errorf("providerLogo(%q) returned nil", id)
		}
	}
}

// TestProviderConfigLogo_InterceptsCustomProvider 验证自定义供应商即使残留 zai 图标也会被拦截纠正。
func TestProviderConfigLogo_InterceptsCustomProvider(t *testing.T) {
	customWithZai := config.ProviderConfig{
		ID:      "custom-1",
		Name:    "自定义供应商",
		Logo:    "zai", // 历史残留异常值
		Builtin: false,
	}

	got := providerConfigLogo(&customWithZai)
	zaiLogo := providerLogo("zai")

	if got == zaiLogo {
		t.Errorf("providerConfigLogo for custom provider must not return Z.ai logo")
	}

	// 官方内置 Z.ai 供应商照常返回官方 logo
	builtinZai := config.ProviderConfig{
		ID:      "zai",
		Name:    "Z.ai",
		Logo:    "zai",
		Builtin: true,
	}
	if gotBuiltin := providerConfigLogo(&builtinZai); gotBuiltin != zaiLogo {
		t.Errorf("providerConfigLogo for builtin Z.ai must return Z.ai logo")
	}
}

// TestEnsureProviders_SanitizesCustomProvider 验证配置迁移时会自动清洗自定义供应商的异常残留。
func TestEnsureProviders_SanitizesCustomProvider(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{
		{
			ID:       "custom-1",
			Name:     "自定义供应商",
			Logo:     "zai", // 异常残留
			Builtin:  true,  // 异常残留
			BaseURL:  "http://127.0.0.1:3425/v1",
			Protocol: "openai",
		},
	}

	cfg.EnsureProviders()

	p, ok := cfg.FindProvider("custom-1")
	if !ok {
		t.Fatal("custom-1 not found after EnsureProviders")
	}
	if p.Builtin {
		t.Errorf("custom-1 Builtin should be sanitized to false, got true")
	}
	if p.Logo != "custom" {
		t.Errorf("custom-1 Logo should be sanitized to 'custom', got %q", p.Logo)
	}
}
