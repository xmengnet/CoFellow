package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/plugin"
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

// seedPluginCatalog 往临时插件目录里写一份含 n 个插件的市场快照，
// 让列表类用例不再依赖「本机恰好装了原版 ZCode、有官方目录快照」。
func seedPluginCatalog(t *testing.T, app *ChatApp, id string, n int) {
	t.Helper()
	store := plugin.NewStore(t.TempDir())
	if err := store.EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories: %v", err)
	}
	if err := store.AddMarketplace(plugin.KnownMarketplaceRecord{
		ID:     id,
		Name:   "测试市场",
		Source: plugin.MarketplaceSource{Type: plugin.SourceTypeDirectory, Path: t.TempDir()},
	}); err != nil {
		t.Fatalf("AddMarketplace: %v", err)
	}
	entries := make([]plugin.MarketplaceEntry, 0, n)
	for i := 0; i < n; i++ {
		entries = append(entries, plugin.MarketplaceEntry{
			Name:        fmt.Sprintf("plugin-%03d", i),
			Category:    "开发工具",
			Description: fmt.Sprintf("第 %d 个测试插件", i),
		})
	}
	manifest := &plugin.MarketplaceManifest{Name: "测试市场", Plugins: entries}
	if err := store.SaveMarketplaceCatalog(id, manifest); err != nil {
		t.Fatalf("SaveMarketplaceCatalog: %v", err)
	}
	app.PluginStore = store
}

// 首屏必须只渲染一页，并给出「显示更多」入口；否则打开市场要建上百行。
//
// 目录由用例自己种下：分页是**按区块**的，用「各区块总数之和」判断
// 有没有超过一页是错的（每个区块都没超，合起来超了，就没有「显示更多」
// 可点）。此前这条用例在装了原版 ZCode 的机器上靠宿主的官方目录恰好
// 过关，CI 上没有那份目录就红。
func TestPluginListPaginatesFirstScreen(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	seedPluginCatalog(t, app, "test-market", pluginListPageSize*3)
	app.OpenPluginStore()

	paged := ""
	for _, s := range app.PluginStoreState.GroupedPlugins() {
		if len(s.Items) > pluginListPageSize {
			t.Errorf("section %q rendered %d items on first screen, want <= %d",
				s.Name, len(s.Items), pluginListPageSize)
		}
		if s.Total > pluginListPageSize && paged == "" {
			paged = s.Name
		}
	}
	if paged == "" {
		t.Fatalf("种下的目录应有一页以上，实际没有区块超过 %d 条", pluginListPageSize)
	}

	app.PluginStoreState.SearchQuery = ""
	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), " ¶ "), "显示更多") {
		t.Errorf("区块 %q 超过一页，首屏应有「显示更多」入口", paged)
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

// 详情页必须渲染元信息（分类 / 许可证 / 外链 / 标签），不能只显示描述。
func TestPluginDetailRendersMetadata(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	// 未安装插件的详情页会在后台下载清单；结果必须经派发器回到 UI 线程。
	// 无派发器时后台写 Preview* 与 Tester 渲染并发（go test -race 实测）。
	disp := &testUIDispatcher{}
	app.Dispatcher = disp.Post
	app.OpenPluginStore()

	entry := plugin.MarketplaceEntry{
		Name:        "meta-plugin",
		DisplayName: "Meta Plugin",
		Description: "元信息测试",
		Category:    "developer-tools",
		Author:      "ACME",
		Icon:        plugin.BuiltinIconRef("cofellow-git"),
		Tags:        []string{"alpha", "beta"},
		Listing: &plugin.StoreListing{
			DisplayName: "Meta Plugin",
			Category:    "developer-tools",
			Homepage:    "https://example.com/home",
			Repository:  "https://github.com/acme/meta-plugin",
			License:     "Apache-2.0",
		},
	}
	app.OpenPluginDetail(entry)

	tt := ui.NewTester(disp.View(app.View), 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")

	for _, want := range []string{"作者", "ACME", "分类", "开发者工具", "许可证", "Apache-2.0",
		"官网", "仓库", "acme/meta-plugin", "alpha", "beta"} {
		if !strings.Contains(joined, want) {
			t.Errorf("详情页缺少元信息 %q", want)
		}
	}
}

// 推荐位大卡片必须同时渲染描述与标签（普通行只有一行描述）。
func TestPluginFeaturedRowRendersTags(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenPluginStore()
	app.PluginStoreState.Catalogs = []plugin.MarketplaceCatalog{{
		ID: "test-market",
		Catalog: &plugin.MarketplaceManifest{
			Featured: []string{"featured-one"},
			Plugins: []plugin.MarketplaceEntry{{
				Name:        "featured-one",
				DisplayName: "Featured One",
				Description: "推荐位描述",
				Category:    "utilities",
				Tags:        []string{"tag-alpha", "tag-beta"},
				Listing:     &plugin.StoreListing{DisplayName: "Featured One", Category: "utilities"},
			}},
		},
	}}

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")

	if !strings.Contains(joined, "推荐") {
		t.Error("缺少推荐分组标题")
	}
	if !strings.Contains(joined, "Featured One") {
		t.Error("推荐位未渲染插件名")
	}
	if !strings.Contains(joined, "tag-alpha") {
		t.Error("推荐位未渲染标签")
	}
}

// 内置插件的 builtin: 图标应能直接解码成位图（不联网、不落盘）。
func TestBuiltinIconBitmapDecodes(t *testing.T) {
	ref := plugin.BuiltinIconRef("cofellow-review")
	if ref == "" {
		t.Fatal("builtin icon ref empty")
	}
	bmp := pluginIconBitmap(ref, nil)
	if bmp == nil {
		t.Fatal("builtin icon should decode synchronously")
	}
	if w, h := bmp.Size(); w <= 0 || h <= 0 {
		t.Fatalf("decoded bitmap has zero size: %dx%d", w, h)
	}
}

// 分类 chips 只在目录里真有多个分类时出现，并且点击可切换筛选。
func TestPluginCategoryFilterRendersChips(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenPluginStore()
	app.PluginStoreState.Catalogs = []plugin.MarketplaceCatalog{{
		ID: "test-market",
		Catalog: &plugin.MarketplaceManifest{Plugins: []plugin.MarketplaceEntry{
			{Name: "dev-a", DisplayName: "Dev A", Category: "developer-tools"},
			{Name: "prod-a", DisplayName: "Prod A", Category: "productivity"},
		}},
	}}

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	joined := strings.Join(tt.Texts(), " ¶ ")
	if !strings.Contains(joined, "开发者工具") || !strings.Contains(joined, "生产力") {
		t.Fatalf("分类 chips 未渲染，文本=%q", joined)
	}
	if !strings.Contains(joined, "全部") {
		t.Error("缺少「全部」chip")
	}
}
