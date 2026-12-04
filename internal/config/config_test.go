package config

import (
	"os"
	"testing"
)

func TestConfig_SaveAndLoadWithEnvFallback(t *testing.T) {
	ResetAppHome()
	defer ResetAppHome()

	tmpDir, err := os.MkdirTemp("", "cofellow-config-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	SetCustomAppHome(tmpDir)

	// 1. 无配置文件时加载默认配置。
	// DefaultConfig 不预设模型选择：供应商目录按「是否可用」（有 API Key 或指向
	// localhost）收敛，没有配置任何 Key 时唯一可用的是本地 Ollama。因此这里断言
	// 「选择可解析」而不是某个写死的模型名。
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if cfg.Budget.MaxContextTokens != 64000 {
		t.Fatalf("default budget mismatch: %+v", cfg.Budget)
	}
	if _, ok := cfg.ResolveSelection(); !ok {
		t.Fatalf("default config should resolve a usable selection, got %+v", cfg.Selection)
	}

	// 2. 修改配置并保存。
	// 供应商列表 + 选择是唯一事实来源：Model 由选择解析后写盘，
	// 因此这里改 selection 而不是直接改 Model。
	cfg.Selection = Selection{ProviderID: "deepseek", ModelID: "deepseek-reasoner"}
	if provider, ok := cfg.FindProvider("deepseek"); ok {
		provider.APIKey = "sk-custom-12345"
		cfg.UpsertProvider(provider)
	}
	cfg.MCPServers["git-server"] = MCPServerConfig{
		Command: "npx",
		Args:    []string{"-y", "@modelcontextprotocol/server-git"},
	}

	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig failed: %v", err)
	}

	// 3. 再次加载验证持久化生效
	reloaded, err := LoadConfig()
	if err != nil {
		t.Fatalf("re-load config failed: %v", err)
	}
	if reloaded.Model.APIKey != "sk-custom-12345" || reloaded.Model.ModelName != "deepseek-reasoner" {
		t.Fatalf("reloaded config mismatch: %+v", reloaded)
	}
	if len(reloaded.MCPServers) != 1 || reloaded.MCPServers["git-server"].Command != "npx" {
		t.Fatalf("mcp servers not saved properly: %+v", reloaded.MCPServers)
	}

	// 4. 测试环境变量覆盖
	os.Setenv("COFELLOW_MODEL", "qwen-max")
	defer os.Unsetenv("COFELLOW_MODEL")

	envLoaded, _ := LoadConfig()
	if envLoaded.Model.ModelName != "qwen-max" {
		t.Fatalf("expected env override to 'qwen-max', got %s", envLoaded.Model.ModelName)
	}
}

// TestConfig_EnsureProvidersFallbackWhenProviderDisabled 验证当 Selection 指向已禁用的供应商时，
// EnsureProviders 会自动纠偏并回退到已就绪或已启用的可用供应商，而不是残留无效的禁用供应商。
func TestConfig_EnsureProvidersFallbackWhenProviderDisabled(t *testing.T) {
	cfg := DefaultConfig()
	// 停用所有内置供应商，除了自定义供应商
	for i := range cfg.Providers {
		cfg.Providers[i].Disabled = true
	}
	custom := ProviderConfig{
		ID:       "custom-local",
		Name:     "本地端点",
		BaseURL:  "http://127.0.0.1:8000/v1",
		APIKey:   "sk-test",
		Disabled: false,
		Models: []ModelSpec{
			{ID: "local-coder", ContextWindow: 32768, MaxOutputTokens: 4096},
		},
	}
	cfg.Providers = append(cfg.Providers, custom)

	// 模拟脏数据：Selection 指向已禁用的 zai / glm-4.6
	cfg.Selection = Selection{
		ProviderID: "zai",
		ModelID:    "glm-4.6",
	}

	cfg.EnsureProviders()

	if cfg.Selection.ProviderID != "custom-local" || cfg.Selection.ModelID != "local-coder" {
		t.Fatalf("expected selection to fall back to custom-local/local-coder, got %+v", cfg.Selection)
	}
}

func TestResolveKnowledgeRerank(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Providers = []ProviderConfig{{
		ID: "gw", Name: "GW", BaseURL: "http://localhost:1/v1", APIKey: "k",
	}}
	cfg.Knowledge = KnowledgeConfig{ProviderID: "gw", Model: "embed", RerankModel: "rerank-1"}

	baseURL, apiKey, model, path, ok := cfg.ResolveKnowledgeRerank()
	if !ok || model != "rerank-1" {
		t.Fatalf("ResolveKnowledgeRerank = %q %q %q %v", baseURL, apiKey, model, ok)
	}
	if baseURL != "http://localhost:1/v1" || apiKey != "k" || path != "" {
		t.Errorf("resolved = %q %q %q", baseURL, apiKey, path)
	}

	cfg.Knowledge.RerankModel = ""
	if _, _, _, _, ok := cfg.ResolveKnowledgeRerank(); ok {
		t.Error("empty rerank model must disable reranking")
	}
}
