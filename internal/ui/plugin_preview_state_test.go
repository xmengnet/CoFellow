package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/plugin"
)

// 打开未安装插件时：先进入加载态，预览完成后回填清单与技能摘要。
//
// 这里不联网：用本地已缓存目录的条目（内置插件），验证「有本地目录时立即可用」，
// 以及状态字段不会残留上一次插件的预览结果。
func TestOpenPluginDetailResetsPreviewState(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenPluginStore()

	var entry plugin.MarketplaceEntry
	for _, c := range app.PluginStoreState.Catalogs {
		for i := range c.Catalog.Plugins {
			if c.Catalog.Plugins[i].Name == "documents" {
				entry = c.Catalog.Plugins[i]
			}
		}
	}
	if entry.Name == "" {
		t.Skip("documents 不在目录中")
	}

	// 模拟上一次预览残留（用户切到另一个插件前留下的状态）。
	app.PluginStoreState.PreviewSkills = []plugin.PreviewSkill{{Name: "stale"}}
	app.PluginStoreState.PreviewCommands = []string{"stale-cmd"}
	app.PluginStoreState.PreviewError = "stale error"

	app.OpenPluginDetail(entry)

	if app.PluginStoreState.PreviewError != "" {
		t.Errorf("preview error from previous plugin leaked: %q", app.PluginStoreState.PreviewError)
	}
	if len(app.PluginStoreState.PreviewSkills) != 0 {
		t.Errorf("stale skills leaked: %+v", app.PluginStoreState.PreviewSkills)
	}
	if len(app.PluginStoreState.PreviewCommands) != 0 {
		t.Errorf("stale commands leaked: %+v", app.PluginStoreState.PreviewCommands)
	}
	// 内置插件有本地目录，清单应立即可用，不进入加载态。
	if app.PluginStoreState.SelectedManifest == nil {
		t.Error("built-in plugin with local cache should have a manifest immediately")
	}
	if app.PluginStoreState.PreviewLoading {
		t.Error("local manifest must not trigger background download")
	}
}

// 未安装且无本地目录的插件：必须进入加载态并交给后台预览，
// 而不是显示「尚未安装」这种无用文案。
func TestOpenPluginDetailStartsPreviewForUninstalled(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenPluginStore()

	// 用合成条目而不是从真实目录里挑：真实目录里的云端条目可能按名字回退到
	// 内置安装（已安装，不该进预览），挑中哪条取决于用户机器的状态。
	entry := plugin.MarketplaceEntry{
		Name:     "uninstalled-preview-fixture",
		Category: "developer-tools",
		Source: &plugin.MarketplaceSource{
			Type:        plugin.SourceTypeURL,
			URL:         "https://example.invalid/preview.zip",
			ArchiveType: "zip",
		},
	}
	app.PluginStoreState.Catalogs = []plugin.MarketplaceCatalog{{
		ID: "my-market", Name: "my-market",
		Catalog: &plugin.MarketplaceManifest{Name: "my-market",
			Plugins: []plugin.MarketplaceEntry{entry}},
	}}

	app.OpenPluginDetail(entry)
	if !app.PluginStoreState.PreviewLoading {
		t.Error("uninstalled plugin should enter preview loading state")
	}
	if app.PluginStoreState.SelectedManifest != nil {
		t.Error("uninstalled plugin must not claim a manifest before preview completes")
	}
}
