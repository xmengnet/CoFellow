package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/plugin"
)

// 插件列表必须渲染出名称与描述（详情页描述之外的第二层信息）。
//
// 用搜索定位到 documents：列表首屏只渲染一页（pluginListPageSize），
// 官方目录 75 条里 documents 排不进首页，直接断言首屏含它会依赖目录顺序。
func TestPluginListRendersNameAndDescription(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenPluginStore()
	// 不能只判 Catalogs 非空：云端种子与内置市场默认就存在，但 documents
	// 只随 ZCode 官方目录下发；抓取失败时应当跳过而不是误报渲染缺失。
	hasDocuments := false
	for _, c := range app.PluginStoreState.Catalogs {
		for _, p := range c.Catalog.Plugins {
			if p.Name == "documents" {
				hasDocuments = true
			}
		}
	}
	if !hasDocuments {
		t.Skip("本机没有包含 documents 的目录快照")
	}

	app.PluginStoreState.SearchQuery = "documents"

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")

	if !strings.Contains(joined, "Documents") {
		t.Fatal("列表未渲染出插件名")
	}
	if !strings.Contains(joined, "DOCX document production skills") {
		t.Error("列表未渲染出插件描述")
	}
}

// 首屏必须只渲染一页，并给出「显示更多」入口；否则打开市场要建上百行。
func TestPluginListPaginatesFirstScreen(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenPluginStore()
	if len(app.PluginStoreState.Catalogs) == 0 {
		t.Skip("本机没有插件目录快照")
	}

	sections := app.PluginStoreState.GroupedPlugins()
	total := 0
	for _, s := range sections {
		total += s.Total
		if len(s.Items) > pluginListPageSize {
			t.Errorf("section %q rendered %d items on first screen, want <= %d",
				s.Name, len(s.Items), pluginListPageSize)
		}
	}
	if total <= pluginListPageSize {
		t.Skip("本机目录太小，无法验证分页")
	}

	app.PluginStoreState.SearchQuery = ""
	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), " ¶ "), "显示更多") {
		t.Error("首屏应有「显示更多」入口")
	}
}

// 详情页必须列出技能的真实描述，而不是只显示清单里的目录名。
func TestPluginDetailListsSkillDescriptions(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenPluginStore()

	var target *plugin.MarketplaceEntry
	for _, c := range app.PluginStoreState.Catalogs {
		for i := range c.Catalog.Plugins {
			if c.Catalog.Plugins[i].Name == "documents" {
				e := c.Catalog.Plugins[i]
				target = &e
			}
		}
	}
	if target == nil {
		t.Skip("documents 插件不在目录中")
	}

	app.OpenPluginDetail(*target)
	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")

	if !strings.Contains(joined, "能力清单") {
		t.Error("详情页缺少能力清单分区")
	}
	// 技能行至少包含技能名；有 SKILL.md 时还应包含描述。
	if !strings.Contains(joined, "docx") {
		t.Error("详情页技能行没有技能名")
	}
	if !strings.Contains(joined, "Complete DOCX document creation") {
		t.Error("详情页技能行没有 SKILL.md 描述")
	}
}

// 图标兜底：没有品牌图标时用首字母，而不是所有插件都画同一个语义图标。
func TestPluginIconFallsBackToInitial(t *testing.T) {
	// 该 URL 不存在 → 必然 miss，渲染时应回落到首字母。
	if bmp := pluginIconBitmap("https://invalid.invalid/none.png", nil); bmp != nil {
		t.Fatal("unexpected bitmap for invalid url")
	}
	if got := initialOf(plugin.MarketplaceEntry{Name: "documents", DisplayName: "Documents"}); got != "D" {
		t.Errorf("initialOf = %q, want D", got)
	}
}

// 「添加」菜单必须真的能展开：此前 trigger 漏了 Clicked 绑定，
// AddMenuOpen 永远是 false，按钮点了毫无反应。
func TestPluginAddMenuRendersItems(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenPluginStore()

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), " ¶ "), "创建插件") {
		t.Fatal("添加菜单默认应关闭")
	}

	app.PluginStoreState.AddMenuOpen = true
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	// 菜单只有两项：创建插件、添加插件市场。不再有「添加某个插件」这种入口。
	for _, want := range []string{"创建插件", "添加插件市场"} {
		if !strings.Contains(joined, want) {
			t.Errorf("添加菜单缺少条目: %s", want)
		}
	}
	if strings.Contains(joined, "重新读取本地市场目录") {
		t.Error("维护类动作应移到「市场源」弹窗，不再出现在添加菜单里")
	}
	app.PluginStoreState.AddMenuOpen = false
	tt.Frame()
}

// 「市场源」弹窗：列出接入的市场，内置源不可删、其余可删。
func TestMarketplaceSourcesModal(t *testing.T) {
	app := newFixtureApp(t)
	app.OpenPluginStore()
	app.PluginStoreState.SourcesOpen = true

	// ZCode 兼容源 + 用户市场 + CoFellow 内置/云端市场。
	sources := app.MarketplaceSources()
	if len(sources) != 4 {
		t.Fatalf("expected 4 sources, got %d: %+v", len(sources), sources)
	}
	byID := map[string]MarketplaceSourceItem{}
	for _, s := range sources {
		byID[s.ID] = s
	}
	if got := byID[plugin.OfficialMarketplaceID]; got.Removable {
		t.Error("official marketplace must not be removable")
	}
	if got := byID[plugin.BuiltinMarketplaceID]; got.Removable {
		t.Error("builtin marketplace must not be removable")
	}
	if got := byID[plugin.CloudMarketplaceID]; got.Removable {
		t.Error("cloud marketplace must not be removable")
	}
	if got := byID["my-market"]; !got.Removable {
		t.Error("user-added marketplace should be removable")
	}

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	if !strings.Contains(joined, "市场源") {
		t.Error("弹窗未渲染标题")
	}
	if !strings.Contains(joined, "ZCode 官方市场") {
		t.Error("弹窗未列出官方市场")
	}
	if !strings.Contains(joined, "CoFellow 官方市场") {
		t.Error("弹窗未列出 CoFellow 官方市场")
	}
}

// 删除市场源后列表与快照都要消失，而官方源拒绝删除。
func TestRemoveMarketplaceSource(t *testing.T) {
	app := newFixtureApp(t)
	app.OpenPluginStore()

	app.RemoveMarketplaceSource(plugin.OfficialMarketplaceID)
	found := false
	for _, s := range app.MarketplaceSources() {
		if s.ID == plugin.OfficialMarketplaceID {
			found = true
		}
	}
	if !found {
		t.Fatal("官方市场不应被删除")
	}

	app.RemoveMarketplaceSource("my-market")
	for _, s := range app.MarketplaceSources() {
		if s.ID == "my-market" {
			t.Fatal("用户市场应已被删除")
		}
	}
	for _, c := range app.PluginStoreState.Catalogs {
		if c.ID == "my-market" {
			t.Fatal("删除后目录快照不应再被装载")
		}
	}
}

// 地址解析：URL / GitHub 简写 / 仓库地址 / 本地路径。
func TestParseMarketplaceInput(t *testing.T) {
	cases := []struct {
		in       string
		wantType plugin.MarketplaceSourceType
		wantID   string
	}{
		// 父目录没有区分度时回落到主机名，仍然稳定可读。
		{"https://example.com/marketplace.json", plugin.SourceTypeURL, "example.com"},
		{"https://cdn.example.com/foo/marketplace.json", plugin.SourceTypeURL, "foo"},
		{"anthropics/claude-plugins-official", plugin.SourceTypeGitHub, "claude-plugins-official"},
		{"https://github.com/anthropics/skills", plugin.SourceTypeGitHub, "skills"},
		{"/opt/skills/my-market", plugin.SourceTypeDirectory, "my-market"},
	}
	for _, c := range cases {
		src, err := parseMarketplaceInput(c.in)
		if err != nil {
			t.Errorf("%s: unexpected error %v", c.in, err)
			continue
		}
		if src.Type != c.wantType {
			t.Errorf("%s: type = %s, want %s", c.in, src.Type, c.wantType)
		}
		if got := deriveMarketplaceID(src); got != c.wantID {
			t.Errorf("%s: id = %q, want %q", c.in, got, c.wantID)
		}
	}

	if _, err := parseMarketplaceInput(""); err == nil {
		t.Error("空地址应报错")
	}
	if _, err := parseMarketplaceInput("not a url"); err == nil {
		t.Error("无法识别的地址应报错")
	}
}

// 列表页不应再出现「公开 / 社区 / 个人」分段胶囊。
func TestPluginListHasNoSegmentPills(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenPluginStore()
	if len(app.PluginStoreState.Catalogs) == 0 {
		t.Skip("本机没有插件目录快照")
	}

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	for _, gone := range []string{"Segment 公开", "Segment 社区", "Segment 个人"} {
		if strings.Contains(joined, gone) {
			t.Errorf("分段胶囊应已移除: %s", gone)
		}
	}
}

// TestPluginListMarksIncompatibleEntries 商店默认隐藏强耦合条目，并给出可见的
// 「已隐藏 N 个」提示；展开后行上带「不可用」标签，而不是给一个装了也没用的安装按钮。
func TestPluginListMarksIncompatibleEntries(t *testing.T) {
	app := newFixtureApp(t)
	app.OpenPluginStore()
	app.PluginStoreState.Catalogs = []plugin.MarketplaceCatalog{{
		ID:   plugin.OfficialMarketplaceID,
		Name: "zcode-plugins-official",
		Catalog: &plugin.MarketplaceManifest{
			Name: "zcode-plugins-official",
			Plugins: []plugin.MarketplaceEntry{
				{Name: "documents", Category: "productivity", Description: "DOCX skills"},
				{Name: "browser-use", Category: "developer-tools", Description: "Browser automation"},
			},
		},
	}}

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	if !strings.Contains(joined, "已隐藏 1 个与 ZCode 强耦合") {
		t.Fatalf("列表缺少隐藏提示: %s", joined)
	}
	if strings.Contains(joined, "browser-use") {
		t.Fatal("不可用条目默认不应渲染")
	}

	app.PluginStoreState.ShowIncompatible = true
	tt.Frame()
	joined = strings.Join(tt.Texts(), " ¶ ")
	if !strings.Contains(joined, "browser-use") {
		t.Fatal("展开后应渲染不可用条目")
	}
	if !strings.Contains(joined, "不可用") {
		t.Error("不可用条目缺少标签")
	}
}

// TestPluginDetailExplainsIncompatibility 详情页要说清「为什么不可用」，
// 并且不渲染安装按钮。
func TestPluginDetailExplainsIncompatibility(t *testing.T) {
	app := newFixtureApp(t)
	app.OpenPluginStore()
	entry := plugin.MarketplaceEntry{
		Name: "browser-use", Category: "developer-tools", Description: "Browser automation",
	}
	app.PluginStoreState.Catalogs = []plugin.MarketplaceCatalog{{
		ID:      plugin.OfficialMarketplaceID,
		Name:    "zcode-plugins-official",
		Catalog: &plugin.MarketplaceManifest{Name: "zcode-plugins-official", Plugins: []plugin.MarketplaceEntry{entry}},
	}}

	app.OpenPluginDetail(entry)
	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	if !strings.Contains(joined, "当前不可用：") {
		t.Fatalf("详情页缺少不可用原因: %s", joined)
	}
	for _, text := range tt.Texts() {
		if text == "安装" {
			t.Fatal("不可用条目不应渲染安装按钮")
		}
	}
}

// TestPluginDetailBuiltinHasNoUninstall 内置插件随应用分发，详情页只给启停开关，
// 渲染一个必然失效的「卸载」只会误导用户；从商店下载的插件仍可卸载。
func TestPluginDetailBuiltinHasNoUninstall(t *testing.T) {
	app := newFixtureApp(t)

	cacheDir := t.TempDir()
	writeFile(t, filepath.Join(cacheDir, ".cofellow-plugin", "plugin.json"),
		`{"name":"cofellow-guide","version":"0.1.0","description":"使用指南"}`)
	entry := plugin.MarketplaceEntry{
		Name: "cofellow-guide", Version: "0.1.0", Category: "utilities",
		Description: "使用指南", CachePath: cacheDir,
	}
	app.PluginStoreState.Catalogs = []plugin.MarketplaceCatalog{{
		ID: plugin.CloudMarketplaceID, Name: "cofellow-official",
		Catalog: &plugin.MarketplaceManifest{Name: "cofellow-official",
			Plugins: []plugin.MarketplaceEntry{entry}},
	}}

	app.OpenPluginDetail(entry)
	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	for _, text := range tt.Texts() {
		if text == "卸载" {
			t.Fatal("内置插件详情页不应渲染卸载按钮")
		}
	}
}

// TestPluginDetailDownloadedPluginCanUninstall 对照用例：非内置安装仍需卸载入口。
func TestPluginDetailDownloadedPluginCanUninstall(t *testing.T) {
	app := newFixtureApp(t)
	app.OpenPluginStore()

	var target plugin.MarketplaceEntry
	for _, cat := range app.PluginStoreState.Catalogs {
		for _, p := range cat.Catalog.Plugins {
			if p.Name == "pdf" {
				target = p
			}
		}
	}
	if target.Name == "" {
		t.Fatal("fixture missing pdf entry")
	}

	app.OpenPluginDetail(target)
	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	found := false
	for _, text := range tt.Texts() {
		if text == "卸载" {
			found = true
		}
	}
	if !found {
		t.Fatal("已安装的下载插件应保留卸载按钮")
	}
}
