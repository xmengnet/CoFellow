package plugin

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// newBuiltinMarketStore 构造一个与真实 ~/.zcode 完全隔离的 Store。
// 显式设置 COFELLOW_PLUGIN_DIR 会同时关闭 sharedDir 复用（见 SharedPluginsDir）。
func newBuiltinMarketStore(t *testing.T) *Store {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "store")
	t.Setenv("COFELLOW_PLUGIN_DIR", dir)
	store := NewStore(dir)
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}
	return store
}

// TestBuiltinMarketplaceRegisteredAndSeeded 内置市场必须登记为本地 directory 源，
// 并在启动时写好目录快照，商店无需联网即可看到 CoFellow 自己的插件。
func TestBuiltinMarketplaceRegisteredAndSeeded(t *testing.T) {
	store := newBuiltinMarketStore(t)

	var record *KnownMarketplaceRecord
	for _, r := range store.ListMarketplaces() {
		if r.ID == BuiltinMarketplaceID {
			copied := r
			record = &copied
		}
	}
	if record == nil {
		t.Fatalf("%s not registered in known marketplaces", BuiltinMarketplaceID)
	}
	if record.Source.Type != SourceTypeDirectory {
		t.Fatalf("source type = %q, want %q", record.Source.Type, SourceTypeDirectory)
	}
	if record.Source.Path == "" {
		t.Fatal("builtin marketplace source path is empty")
	}

	catalog, err := store.LoadMarketplaceCatalog(BuiltinMarketplaceID)
	if err != nil {
		t.Fatalf("LoadMarketplaceCatalog: %v", err)
	}
	if len(catalog.Plugins) != len(builtinPluginDefs) {
		t.Fatalf("catalog plugins = %d, want %d", len(catalog.Plugins), len(builtinPluginDefs))
	}
	for _, entry := range catalog.Plugins {
		if entry.CachePath == "" {
			t.Fatalf("entry %s missing cachePath", entry.Name)
		}
		if stat, err := os.Stat(entry.CachePath); err != nil || !stat.IsDir() {
			t.Fatalf("entry %s cachePath %q is not a directory: %v", entry.Name, entry.CachePath, err)
		}
		if entry.Description == "" {
			t.Fatalf("entry %s missing description from plugin.json", entry.Name)
		}
		if entry.Source == nil || entry.Source.Type != SourceTypeFile {
			t.Fatalf("entry %s source = %+v, want filesystem", entry.Name, entry.Source)
		}
		if entry.Version == "" || entry.DisplayName == "" {
			t.Fatalf("entry %s missing version/displayName: %+v", entry.Name, entry)
		}
	}

	// LoadAllCatalogs 是商店列表的唯一数据源，必须包含内置市场。
	var sawBuiltin bool
	for _, cat := range store.LoadAllCatalogs() {
		if cat.ID == BuiltinMarketplaceID {
			sawBuiltin = true
		}
	}
	if !sawBuiltin {
		t.Fatal("LoadAllCatalogs does not include builtin marketplace")
	}
}

// TestEffectivePluginsBuiltinNotDuplicated 内置插件同时存在于目录快照与解包目录时，
// 只能出现一次，且 ID 保持 "<name>@cofellow-builtin"（兼容历史启用态）。
func TestEffectivePluginsBuiltinNotDuplicated(t *testing.T) {
	store := newBuiltinMarketStore(t)

	counts := make(map[string]int)
	for _, p := range store.EffectivePlugins() {
		counts[p.Name]++
		if p.Name != "cofellow-guide" {
			continue
		}
		wantID := "cofellow-guide@" + BuiltinMarketplaceID
		if p.ID != wantID {
			t.Fatalf("id = %q, want %q", p.ID, wantID)
		}
		if !p.Builtin || !p.Enabled {
			t.Fatalf("builtin guide = %+v, want builtin+enabled", p)
		}
	}
	for name, n := range counts {
		if n != 1 {
			t.Fatalf("plugin %s appears %d times, want 1", name, n)
		}
	}
}

// TestBuiltinMarketplaceRefreshAndToggle 内置市场可刷新；启停走与其它插件相同的
// 路径，停用后补一条安装记录，不会被「默认启用」重新拉起。
func TestBuiltinMarketplaceRefreshAndToggle(t *testing.T) {
	store := newBuiltinMarketStore(t)

	catalog, err := store.RefreshCatalog(context.Background(), BuiltinMarketplaceID)
	if err != nil {
		t.Fatalf("RefreshCatalog: %v", err)
	}
	if len(catalog.Plugins) != len(builtinPluginDefs) {
		t.Fatalf("refreshed plugins = %d, want %d", len(catalog.Plugins), len(builtinPluginDefs))
	}

	id := "cofellow-guide@" + BuiltinMarketplaceID
	if err := store.SetPluginEnabled(id, false); err != nil {
		t.Fatalf("SetPluginEnabled(false): %v", err)
	}
	for _, p := range store.EffectivePlugins() {
		if p.ID == id && p.Enabled {
			t.Fatalf("plugin %s still enabled after toggle off", id)
		}
	}

	if err := store.SetPluginEnabled(id, true); err != nil {
		t.Fatalf("SetPluginEnabled(true): %v", err)
	}
	for _, p := range store.EffectivePlugins() {
		if p.ID == id && !p.Enabled {
			t.Fatalf("plugin %s still disabled after toggle on", id)
		}
	}
}

func TestIsProtectedMarketplace(t *testing.T) {
	if !IsProtectedMarketplace(BuiltinMarketplaceID) {
		t.Fatal("builtin marketplace must be protected")
	}
	if !IsProtectedMarketplace(OfficialMarketplaceID) {
		t.Fatal("official marketplace must be protected")
	}
	if IsProtectedMarketplace("user-market") {
		t.Fatal("user marketplace must be removable")
	}
}

// 内置插件目录必须带品牌图标，且图标引用是内置伪 URL（不走网络）。
func TestBuiltinMarketplace_IconsPresent(t *testing.T) {
	catalog := buildBuiltinMarketplace(t.TempDir())
	if len(catalog.Plugins) == 0 {
		t.Fatal("empty builtin catalog")
	}
	for _, entry := range catalog.Plugins {
		if entry.Icon == "" {
			t.Errorf("%s: missing icon", entry.Name)
			continue
		}
		if !HasBuiltinIcon(entry.Icon) {
			t.Errorf("%s: icon %q should be a builtin ref", entry.Name, entry.Icon)
		}
		name := BuiltinIconName(entry.Icon)
		data, ok := BuiltinIconBytes(name)
		if !ok || len(data) == 0 {
			t.Errorf("%s: embedded icon bytes missing", entry.Name)
		}
		if entry.Listing == nil || entry.Listing.Icon != entry.Icon {
			t.Errorf("%s: listing icon out of sync", entry.Name)
		}
	}
}

// 非内嵌引用不能被误判为内置图标。
func TestBuiltinIconName_RejectsExternalURLs(t *testing.T) {
	cases := map[string]string{
		"https://cdn.example.com/a.png": "",
		"":                              "",
		"builtin:cofellow-git":          "cofellow-git",
		"  builtin:cofellow-review  ":    "cofellow-review",
	}
	for ref, want := range cases {
		if got := BuiltinIconName(ref); got != want {
			t.Errorf("BuiltinIconName(%q) = %q, want %q", ref, got, want)
		}
	}
}
