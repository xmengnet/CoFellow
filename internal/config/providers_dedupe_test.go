package config

import "testing"

// TestEnsureProvidersDedupes 历史迁移曾把同一模型追加两次（如 deepseek-reasoner），
// 加载时必须合并成一条，并保留元数据更完整的那份（更大窗口/输出、能力开关取或）。
func TestEnsureProvidersDedupes(t *testing.T) {
	cfg := DefaultConfig()
	p, ok := cfg.FindProvider("deepseek")
	if !ok {
		t.Fatal("deepseek preset missing")
	}
	p.Models = append(p.Models,
		ModelSpec{ID: "deepseek-reasoner", ContextWindow: 131072, MaxOutputTokens: 8192},
		ModelSpec{ID: "deepseek-reasoner", ContextWindow: 131072, MaxOutputTokens: 65536, SupportsTools: true},
	)
	cfg.UpsertProvider(p)
	// 重复供应商条目
	cfg.Providers = append(cfg.Providers, p)

	cfg.EnsureProviders()

	providers := 0
	for _, got := range cfg.Providers {
		if got.ID == "deepseek" {
			providers++
		}
	}
	if providers != 1 {
		t.Errorf("deepseek provider count = %d, want 1", providers)
	}

	got, _ := cfg.FindProvider("deepseek")
	models := 0
	for _, m := range got.Models {
		if m.ID != "deepseek-reasoner" {
			continue
		}
		models++
		if m.MaxOutputTokens != 65536 {
			t.Errorf("merged max output = %d, want 65536", m.MaxOutputTokens)
		}
		if !m.SupportsTools {
			t.Error("merged model should keep SupportsTools=true")
		}
	}
	if models != 1 {
		t.Errorf("deepseek-reasoner count = %d, want 1", models)
	}
}
