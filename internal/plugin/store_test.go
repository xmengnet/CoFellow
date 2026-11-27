package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreLifecycle(t *testing.T) {
	tmpDir := t.TempDir()
	// 隔离共享目录：否则 loadKnownMarketplacesLocked 会从真实 ~/.zcode/cli/plugins
	// 回退读到开发机的 known_marketplaces.json，断言就依赖开发机状态而假通过。
	t.Setenv("COFELLOW_PLUGIN_DIR", tmpDir)
	store := NewStore(tmpDir)

	// 1. 测试初始化默认市场
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories failed: %v", err)
	}

	marketplaces := store.ListMarketplaces()
	if len(marketplaces) == 0 {
		t.Fatal("expected the official marketplace to be seeded")
	}

	foundOfficial := false
	for _, m := range marketplaces {
		if m.ID == OfficialMarketplaceID {
			foundOfficial = true
		}
		if m.ID == ClaudeMarketplaceID {
			t.Errorf("Claude marketplace must not be auto-seeded")
		}
	}
	if !foundOfficial {
		t.Error("default marketplaces missing official")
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

// TestDefaultMarketplacesExcludeClaude 确认默认市场里不再自动种入 Claude 官方市场。
//
// 这个用例必须隔离 COFELLOW_PLUGIN_DIR：否则 SharedPluginsDir() 会指向真实的
// ~/.zcode/cli/plugins，loadKnownMarketplacesLocked 从那里回退读到开发机上的
// known_marketplaces.json，断言就会依赖开发机的实际状态而假通过。
func TestDefaultMarketplacesExcludeClaude(t *testing.T) {
	t.Setenv("COFELLOW_PLUGIN_DIR", t.TempDir())
	store := NewStore("")
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories failed: %v", err)
	}

	var ids []string
	for _, m := range store.ListMarketplaces() {
		ids = append(ids, m.ID)
	}
	for _, id := range ids {
		if id == ClaudeMarketplaceID {
			t.Fatalf("Claude marketplace must not be auto-seeded, got %v", ids)
		}
	}
	foundOfficial := false
	for _, id := range ids {
		if id == OfficialMarketplaceID {
			foundOfficial = true
		}
	}
	if !foundOfficial {
		t.Fatalf("official marketplace should still be seeded, got %v", ids)
	}
}

// TestPruneAutoSeededMarketplaces 确认旧版本写下的 Claude 市场会被清理，
// 且用户自己添加的市场不受影响。
func TestPruneAutoSeededMarketplaces(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("COFELLOW_PLUGIN_DIR", dir)
	store := NewStore("")

	// 模拟旧版本留下的状态：Claude 市场与自己添加的市场同时存在。
	if err := store.saveKnownMarketplacesLocked([]KnownMarketplaceRecord{
		{ID: OfficialMarketplaceID, Name: "ZCode Official Marketplace"},
		{ID: ClaudeMarketplaceID, Name: "Claude Official Plugins"},
		{ID: "my-market", Name: "My Market"},
	}); err != nil {
		t.Fatalf("seed marketplaces: %v", err)
	}
	claudeCatalog := filepath.Join(dir, "marketplaces", ClaudeMarketplaceID)
	if err := os.MkdirAll(claudeCatalog, 0o755); err != nil {
		t.Fatalf("mkdir catalog: %v", err)
	}
	if err := os.WriteFile(filepath.Join(claudeCatalog, "marketplace.json"),
		[]byte(`{"name":"claude-plugins-official","plugins":[]}`), 0o644); err != nil {
		t.Fatalf("write catalog: %v", err)
	}

	removed := store.PruneAutoSeededMarketplaces()
	if len(removed) != 1 || removed[0] != ClaudeMarketplaceID {
		t.Fatalf("expected Claude marketplace removed, got %v", removed)
	}

	remaining := map[string]bool{}
	for _, m := range store.ListMarketplaces() {
		remaining[m.ID] = true
	}
	if remaining[ClaudeMarketplaceID] {
		t.Error("Claude marketplace should be gone from known_marketplaces.json")
	}
	if !remaining["my-market"] || !remaining[OfficialMarketplaceID] {
		t.Errorf("unrelated marketplaces must survive, got %v", remaining)
	}
	if _, err := os.Stat(claudeCatalog); !os.IsNotExist(err) {
		t.Error("catalog snapshot should be removed too, otherwise it still loads from disk")
	}

	// 幂等：再跑一次不应有任何变化。
	if again := store.PruneAutoSeededMarketplaces(); len(again) != 0 {
		t.Errorf("prune should be idempotent, removed %v", again)
	}
}
