package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreLifecycle(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewStore(tmpDir)

	// 1. 测试初始化默认市场
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories failed: %v", err)
	}

	marketplaces := store.ListMarketplaces()
	if len(marketplaces) < 2 {
		t.Fatalf("expected at least 2 default marketplaces, got %d", len(marketplaces))
	}

	foundOfficial := false
	foundClaude := false
	for _, m := range marketplaces {
		if m.ID == OfficialMarketplaceID {
			foundOfficial = true
		}
		if m.ID == ClaudeMarketplaceID {
			foundClaude = true
		}
	}
	if !foundOfficial || !foundClaude {
		t.Errorf("default marketplaces missing official (%v) or claude (%v)", foundOfficial, foundClaude)
	}

	// 2. 测试已安装插件持久化与启停
	record := &InstalledPluginRecord{
		ID:          "demo-plugin@zcode-plugins-official",
		Name:        "demo-plugin",
		Marketplace: OfficialMarketplaceID,
		Version:     "1.0.0",
		InstallPath: filepath.Join(tmpDir, "cache", "demo-plugin"),
		Enabled:     true,
		Scope:       "user",
	}

	if err := store.SaveInstalled(record); err != nil {
		t.Fatalf("SaveInstalled failed: %v", err)
	}

	inst, ok := store.GetInstalled("demo-plugin@zcode-plugins-official")
	if !ok || !inst.Enabled {
		t.Fatalf("expected installed plugin enabled=true, got ok=%v, inst=%+v", ok, inst)
	}

	// 测试禁用
	if err := store.SetPluginEnabled("demo-plugin@zcode-plugins-official", false); err != nil {
		t.Fatalf("SetPluginEnabled failed: %v", err)
	}
	inst, _ = store.GetInstalled("demo-plugin@zcode-plugins-official")
	if inst.Enabled {
		t.Errorf("expected plugin to be disabled")
	}

	// 测试配置更新
	cfg := map[string]string{"apiKey": "secret-123"}
	if err := store.SetPluginUserConfig("demo-plugin@zcode-plugins-official", cfg); err != nil {
		t.Fatalf("SetPluginUserConfig failed: %v", err)
	}
	inst, _ = store.GetInstalled("demo-plugin@zcode-plugins-official")
	if inst.UserConfig["apiKey"] != "secret-123" {
		t.Errorf("expected apiKey to be secret-123, got %s", inst.UserConfig["apiKey"])
	}

	// 3. 测试目录保存与读取
	catalog := &MarketplaceManifest{
		Name: "test-market",
		Plugins: []MarketplaceEntry{
			{Name: "p1", Version: "0.1.0"},
		},
	}
	if err := store.SaveMarketplaceCatalog("test-market", catalog); err != nil {
		t.Fatalf("SaveMarketplaceCatalog failed: %v", err)
	}
	loadedCat, err := store.LoadMarketplaceCatalog("test-market")
	if err != nil || loadedCat.Name != "test-market" || len(loadedCat.Plugins) != 1 {
		t.Fatalf("LoadMarketplaceCatalog failed: %v, loaded: %+v", err, loadedCat)
	}

	// 4. 移除插件
	if err := store.RemoveInstalled("demo-plugin@zcode-plugins-official"); err != nil {
		t.Fatalf("RemoveInstalled failed: %v", err)
	}
	if _, ok := store.GetInstalled("demo-plugin@zcode-plugins-official"); ok {
		t.Errorf("plugin should have been removed")
	}
}

// TestSetPluginUserConfigCreatesBuiltinRecord 覆盖内置插件首次配置的场景：
// 内置插件没有安装记录，保存配置必须补记录，且不能把默认启用态改成停用。
func TestSetPluginUserConfigCreatesBuiltinRecord(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewStore(tmpDir)
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories failed: %v", err)
	}

	pluginDir := filepath.Join(tmpDir, "builtin", "pdf")
	if err := os.MkdirAll(filepath.Join(pluginDir, ".zcode-plugin"), 0o755); err != nil {
		t.Fatalf("create plugin dir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, ".zcode-plugin", "plugin.json"),
		[]byte(`{"name":"pdf","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatalf("write manifest failed: %v", err)
	}

	catalog := &MarketplaceManifest{
		Name: "official",
		Plugins: []MarketplaceEntry{
			{Name: "pdf", Version: "1.0.0", CachePath: pluginDir},
		},
	}
	if err := store.SaveMarketplaceCatalog(OfficialMarketplaceID, catalog); err != nil {
		t.Fatalf("SaveMarketplaceCatalog failed: %v", err)
	}

	id := "pdf@" + OfficialMarketplaceID
	cfg := map[string]string{"apiKey": "{{SECRET_9dk2m4xq}}"}
	if err := store.SetPluginUserConfig(id, cfg); err != nil {
		t.Fatalf("SetPluginUserConfig failed: %v", err)
	}

	record, ok := store.GetInstalled(id)
	if !ok {
		t.Fatalf("expected builtin record to be created")
	}
	if record.UserConfig["apiKey"] != "{{SECRET_9dk2m4xq}}" {
		t.Errorf("expected saved config, got %+v", record.UserConfig)
	}
	if !record.Enabled {
		t.Errorf("default-enabled builtin must stay enabled after saving config")
	}
}
