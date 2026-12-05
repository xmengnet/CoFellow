package plugin

import "testing"

// catalogWith 构造一个最小市场目录（图标回填是纯函数，不需要落盘）。
func catalogWith(id string, entries ...MarketplaceEntry) MarketplaceCatalog {
	return MarketplaceCatalog{
		ID:      id,
		Name:    id,
		Catalog: &MarketplaceManifest{Name: id, Plugins: entries},
	}
}

// TestBackfillOfficialIcons_FillsFromLowerPriorityChannel 只在装载期补图标：
// 云端条目没写 icon 时，用内置快照的 builtin:<name> 补上。
//
// 这是用户报障「插件市场这些都没图标」的直接原因：旧版客户端写入的云端
// 目录快照没有 icon 字段，而商店按优先级只展示云端那一条。
func TestBackfillOfficialIcons_FillsFromLowerPriorityChannel(t *testing.T) {
	builtinIcon := BuiltinIconRef("cofellow-git")
	if builtinIcon == "" {
		t.Fatal("builtin icon ref for cofellow-git is empty")
	}

	catalogs := []MarketplaceCatalog{
		catalogWith(CloudMarketplaceID,
			MarketplaceEntry{Name: "cofellow-git", Version: "0.1.0"},
			MarketplaceEntry{Name: "github", Version: "0.1.4", Icon: "https://cdn.example/github.png"},
		),
		catalogWith(OfficialMarketplaceID,
			MarketplaceEntry{Name: "cofellow-git", Version: "0.1.0", Icon: builtinIcon},
			MarketplaceEntry{Name: "github", Version: "0.1.4", Icon: "https://cdn.example/github-stale.png"},
		),
		catalogWith(BuiltinMarketplaceID,
			MarketplaceEntry{Name: "cofellow-git", Version: "0.1.0", Icon: builtinIcon},
		),
	}

	BackfillOfficialIcons(catalogs)

	git := catalogs[0].Catalog.Plugins[0]
	if git.Icon != builtinIcon {
		t.Errorf("cloud cofellow-git icon = %q, want inherited %q", git.Icon, builtinIcon)
	}
	if git.Listing != nil && git.Listing.Icon != builtinIcon {
		t.Errorf("listing icon = %q, want %q", git.Listing.Icon, builtinIcon)
	}

	// 已有图标不能被旧快照覆盖。
	if got := catalogs[0].Catalog.Plugins[1].Icon; got != "https://cdn.example/github.png" {
		t.Errorf("cloud github icon = %q, want cloud value", got)
	}
}

// TestBackfillOfficialIcons_WritesListingToo 条目只有 listing.icon 时也算「有图标」，
// 借来的图标要同时写进条目与 listing，因为列表读前者、详情页读后者。
func TestBackfillOfficialIcons_WritesListingToo(t *testing.T) {
	catalogs := []MarketplaceCatalog{
		catalogWith(CloudMarketplaceID,
			MarketplaceEntry{
				Name:    "obsidian",
				Listing: &StoreListing{DisplayName: "Obsidian"},
			},
		),
		catalogWith(OfficialMarketplaceID,
			MarketplaceEntry{
				Name: "obsidian",
				Icon: "https://cdn.example/obsidian.png",
				// listing 存在但没图标：借来的值必须写进 listing，不能只在顶层。
				Listing: &StoreListing{DisplayName: "Obsidian"},
			},
		),
	}

	BackfillOfficialIcons(catalogs)

	entry := catalogs[0].Catalog.Plugins[0]
	if entry.Icon != "https://cdn.example/obsidian.png" {
		t.Errorf("entry icon = %q", entry.Icon)
	}
	if entry.Listing == nil || entry.Listing.Icon != "https://cdn.example/obsidian.png" {
		t.Errorf("listing icon not backfilled: %+v", entry.Listing)
	}
}

// TestBackfillOfficialIcons_IgnoresCustomMarket 用户自建市场是另一个发布者，
// 既不该被官方图标改写，也不该作为图标来源。
func TestBackfillOfficialIcons_IgnoresCustomMarket(t *testing.T) {
	catalogs := []MarketplaceCatalog{
		catalogWith(CloudMarketplaceID, MarketplaceEntry{Name: "github", Version: "0.1.4"}),
		catalogWith("my-market",
			MarketplaceEntry{Name: "github", Version: "9.9.9", Icon: "https://my.example/github.png"},
		),
	}

	BackfillOfficialIcons(catalogs)

	if got := catalogs[0].Catalog.Plugins[0].Icon; got != "" {
		t.Errorf("cloud github must not inherit icon from custom market, got %q", got)
	}
	if got := catalogs[1].Catalog.Plugins[0].Icon; got != "https://my.example/github.png" {
		t.Errorf("custom marketplace entry must be left untouched, got %q", got)
	}
}

// TestLoadAllCatalogs_BackfillsOfficialIcons 装载入口必须调用回填：
// 桌面端与 Web 端都从这里取目录，漏接就等于没修。
func TestLoadAllCatalogs_BackfillsOfficialIcons(t *testing.T) {
	store := newBuiltinMarketStore(t)

	builtinIcon := BuiltinIconRef("cofellow-git")
	if builtinIcon == "" {
		t.Fatal("builtin icon ref for cofellow-git is empty")
	}

	// 写一份「旧版客户端形态」的云端快照：条目齐全但没有 icon 字段。
	cloud := &MarketplaceManifest{
		Name:    CloudMarketplaceID,
		Plugins: []MarketplaceEntry{{Name: "cofellow-git", Version: DefaultVersion}},
	}
	if err := store.SaveMarketplaceCatalog(CloudMarketplaceID, cloud); err != nil {
		t.Fatalf("SaveMarketplaceCatalog: %v", err)
	}

	for _, cat := range store.LoadAllCatalogs() {
		if cat.ID != CloudMarketplaceID || cat.Catalog == nil {
			continue
		}
		for _, entry := range cat.Catalog.Plugins {
			if entry.Name != "cofellow-git" {
				continue
			}
			if entry.Icon != builtinIcon {
				t.Fatalf("cloud cofellow-git icon = %q, want %q", entry.Icon, builtinIcon)
			}
			return
		}
		t.Fatal("cloud catalog has no cofellow-git entry")
	}
	t.Fatalf("%s catalog missing from LoadAllCatalogs", CloudMarketplaceID)
}
