package agent

import (
	"context"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// TestUpdateModelConfigDoesNotRevertProviderEdits 复现设置页「保存不生效」的根因：
//
//	UI 保存顺序是：
//	  1. config.SaveConfig(cfg)        —— 把供应商 / API Key / 选择写盘
//	  2. OnModelConfigUpdated(cfg.Model) → Runtime.UpdateModelConfig
//	  3. UpdateModelConfig 又把 Runtime 启动时读到的**旧** AppConfig 整体写回磁盘
//
// 第 3 步会用旧 Providers/Selection 重新解析并覆盖刚保存的 Key，导致"配置看起来没保存"。
func TestUpdateModelConfigDoesNotRevertProviderEdits(t *testing.T) {
	prevHome := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prevHome) })

	// 1. 首次启动：写入默认配置（各供应商均无 Key）。
	if err := config.SaveConfig(config.DefaultConfig()); err != nil {
		t.Fatalf("seed config: %v", err)
	}

	ctx := context.Background()
	rt, err := NewRuntime(ctx, RuntimeConfig{WorkspacePath: t.TempDir()})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close()

	// 2. 模拟设置页保存：给 kimi 填入 Key 并选中它。
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	p, ok := cfg.FindProvider("kimi")
	if !ok {
		t.Fatal("builtin kimi provider missing")
	}
	p.APIKey = "sk-ui-typed-key"
	p.BaseURL = "https://api.moonshot.cn/v1"
	cfg.UpsertProvider(p)
	cfg.Selection = config.Selection{ProviderID: "kimi", ModelID: p.Models[0].ID}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("ui save: %v", err)
	}

	// 3. UI 随后通知运行时热更新（真实链路中由 ChatApp.OnModelConfigUpdated 触发）。
	resolved, ok := cfg.ResolveSelection()
	if !ok {
		t.Fatal("selection did not resolve")
	}
	if err := rt.UpdateModelConfig(resolved); err != nil {
		t.Fatalf("UpdateModelConfig: %v", err)
	}

	// 4. 重新读盘：Key 与选择必须还在。
	after, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	saved, ok := after.FindProvider("kimi")
	if !ok {
		t.Fatal("kimi provider disappeared after hot update")
	}
	if saved.APIKey != "sk-ui-typed-key" {
		t.Errorf("kimi api key = %q, want the key typed in settings to survive hot update", saved.APIKey)
	}
	if after.Selection.ProviderID != "kimi" {
		t.Errorf("selection provider = %q, want kimi", after.Selection.ProviderID)
	}
}
