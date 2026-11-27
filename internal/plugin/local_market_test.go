package plugin

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestLocalDirectoryMarketplaceRefreshAndInstall 覆盖 plugin-creator 生成的
// dev 市场形态：本地目录 + marketplace.json + 相对 source（"./demo"）。
func TestLocalDirectoryMarketplaceRefreshAndInstall(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("COFELLOW_PLUGIN_DIR", filepath.Join(tmpDir, "store"))
	store := NewStore(filepath.Join(tmpDir, "store"))
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}

	marketDir := filepath.Join(tmpDir, "dev-market")
	pluginDir := filepath.Join(marketDir, "demo")
	if err := os.MkdirAll(filepath.Join(pluginDir, ".zcode-plugin"), 0o755); err != nil {
		t.Fatalf("mkdir plugin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, ".zcode-plugin", "plugin.json"),
		[]byte(`{"name":"demo","version":"1.0.0","description":"demo plugin","skills":"skills"}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	skillDir := filepath.Join(pluginDir, "skills", "demo-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: demo-skill\ndescription: demo\n---\nbody"), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(marketDir, "marketplace.json"),
		[]byte(`{
			"name": "dev-market",
			"plugins": [
				{"name":"demo","version":"1.0.0","description":"demo plugin","source":"./demo"}
			]
		}`), 0o644); err != nil {
		t.Fatalf("write marketplace: %v", err)
	}

	if err := store.AddMarketplace(KnownMarketplaceRecord{
		ID:   "dev-market",
		Name: "dev-market",
		Source: MarketplaceSource{
			Type: SourceTypeDirectory,
			Path: marketDir,
			URL:  marketDir,
		},
	}); err != nil {
		t.Fatalf("AddMarketplace: %v", err)
	}

	catalog, err := store.RefreshCatalog(context.Background(), "dev-market")
	if err != nil {
		t.Fatalf("RefreshCatalog: %v", err)
	}
	if len(catalog.Plugins) != 1 || catalog.Plugins[0].Name != "demo" {
		t.Fatalf("catalog plugins = %+v", catalog.Plugins)
	}

	outcome, err := InstallFromCatalog(context.Background(), store, "dev-market", catalog.Plugins[0], nil)
	if err != nil {
		t.Fatalf("InstallFromCatalog: %v", err)
	}
	if outcome.Record == nil {
		t.Fatal("nil install record")
	}
	if _, err := os.Stat(filepath.Join(outcome.Record.InstallPath, "skills", "demo-skill", "SKILL.md")); err != nil {
		t.Fatalf("installed plugin missing skill: %v", err)
	}
}

// TestResolveRelativePluginDirRejectsEscape 防止 marketplace.json 用 ../ 指向市场外。
func TestResolveRelativePluginDirRejectsEscape(t *testing.T) {
	root := t.TempDir()
	if _, err := resolveRelativePluginDir(root, "../outside"); err == nil {
		t.Fatal("expected path traversal to be rejected")
	}
	inside, err := resolveRelativePluginDir(root, "./demo")
	if err != nil {
		t.Fatalf("resolve inside: %v", err)
	}
	if inside != filepath.Join(root, "demo") {
		t.Fatalf("inside = %q", inside)
	}
}
