package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/config"
)

// TestSettingsSkillsHasNoWebSearchCard 技能页不再承载 WebSearch 配置：
// 技能页只列技能，工具级开关与来源勾选统一归 MCP 服务器页。
func TestSettingsSkillsHasNoWebSearchCard(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionSkill)
	app.SettingsDraft.WebSearch.Enabled = true
	app.SettingsDraft.WebSearchUI.ConfigExpanded = true

	tt := ui.NewTesterWith(app.View, 1280, 2400, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, unwanted := range []string{
		"参与检索的来源",
		"模式: 自动（推荐）",
		"前往 MCP 服务器配置",
		"切换 WebSearch",
	} {
		if tt.HasText(unwanted) {
			t.Errorf("skills page must not render WebSearch config %q", unwanted)
		}
	}
}

// TestSettingsSearchPluginMasterSwitch 内置插件行的「联网搜索」开关
// 绑定 WebSearch 总开关，点击落盘并即时生效（唯一持久化启停入口）。
func TestSettingsSearchPluginMasterSwitch(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionPlugin)
	app.SettingsDraft.WebSearch.Enabled = true
	app.PluginStore = nil // 只测行渲染与开关，不依赖真实插件目录

	tt := ui.NewTesterWith(app.View, 1280, 2400, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("CoFellow 联网搜索") {
		t.Fatal("plugin page must render the built-in search plugin")
	}
	if err := tt.Click("切换联网搜索"); err != nil {
		t.Fatalf("failed to click search master switch: %v", err)
	}
	tt.Frame()
	if app.SettingsDraft.WebSearch.Enabled {
		t.Fatal("expected master switch to persist disabled state")
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.WebSearch.Enabled {
		t.Fatal("expected WebSearch.Enabled=false to be written to disk")
	}
}

// TestSearchPluginConfigSources 验证搜索插件配置弹窗展示全部来源、帮助入口、
// 搜索行为分组与展开后的凭证表单。
func TestSearchPluginConfigSources(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionMCP)
	app.SettingsDraft.WebSearchUI.SearchModalOpen = true
	app.SettingsDraft.WebSearchUI.ExpandedProviderID = config.WebSearchProviderTavily

	tt := ui.NewTesterWith(app.View, 1400, 3400, ui.TesterOptions{Dark: true})
	tt.Frame()

	for _, want := range []string{
		"联网搜索来源",
		"直连搜索服务",
		"0 / 12 已启用",
		"WebSearch 总开关关闭",
		"查看 Key 获取方式",
		"DeepSeek 搜索",
		"Tavily",
		"Brave Search",
		"Exa",
		"Bocha",
		"Google PSE",
		"SearXNG",
		"Search1API",
		"Jina Search",
		"Firecrawl",
		"Kagi",
		"Anspire 安思派",
		"已停用",
		"搜索行为",
		"搜索来源模式",
		"单次最大结果数",
		"时间范围",
		"MCP 搜索引擎兜底（可选）",
		"API Key",
		"接口地址（可选）",
		"Tavily 深度",
		"搜索深度",
		"网页提取深度",
	} {
		if !tt.HasText(want) {
			t.Errorf("MCP WebSearch section missing %q", want)
		}
	}
}

// TestSettingsMCPWebSearchNoMCPHidesAutoSniff 钉住「没有 MCP 服务时」的表现：
// 不展示无对象的自动嗅探，只保留说明与添加入口。
func TestSettingsMCPWebSearchNoMCPHidesAutoSniff(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionMCP)
	app.SettingsDraft.WebSearchUI.SearchModalOpen = true

	tt := ui.NewTesterWith(app.View, 1400, 3200, ui.TesterOptions{Dark: true})
	tt.Frame()

	if tt.HasText("自动智能嗅探") {
		t.Error("auto-sniff chip must not render without any MCP server")
	}
	if !tt.HasText("尚未配置 MCP 搜索服务") || !tt.HasText("添加 MCP 服务器") {
		t.Error("empty MCP state must explain direct providers and offer add entry")
	}
}

// TestTavilyDepthLivesInProviderEditor 深度属于 Tavily 来源展开区：
// 收起 Tavily 时不出现，展开时才出现，避免又落回「搜索行为」底部。
func TestTavilyDepthLivesInProviderEditor(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionMCP)
	app.SettingsDraft.WebSearchUI.SearchModalOpen = true
	app.SettingsDraft.WebSearchUI.ExpandedProviderID = ""

	tt := ui.NewTesterWith(app.View, 1400, 3200, ui.TesterOptions{Dark: true})
	tt.Frame()
	if tt.HasText("Tavily 深度") {
		t.Fatal("Tavily depth must stay collapsed with its provider editor")
	}

	app.SettingsDraft.WebSearchUI.ExpandedProviderID = config.WebSearchProviderTavily
	tt = ui.NewTesterWith(app.View, 1400, 3600, ui.TesterOptions{Dark: true})
	tt.Frame()
	for _, want := range []string{"Tavily 深度", "搜索深度", "网页提取深度"} {
		if !tt.HasText(want) {
			t.Errorf("expanded Tavily editor missing %q", want)
		}
	}
}

// TestSettingsWebSearchDocsLink 验证「查看 Key 获取方式」通过宿主
// 打开 LobeHub 在线搜索文档，而不是自行拼接系统命令。
func TestSettingsWebSearchDocsLink(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionMCP)
	app.SettingsDraft.WebSearchUI.SearchModalOpen = true

	tt := ui.NewTesterWith(app.View, 1400, 1200, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Open LobeHub Search Docs"); err != nil {
		t.Fatalf("click docs link: %v", err)
	}
	tt.Frame()

	opened := tt.OpenedURLs()
	if len(opened) != 1 || opened[0] != lobeHubSearchDocsURL {
		t.Fatalf("opened URLs = %v, want [%s]", opened, lobeHubSearchDocsURL)
	}
}

// TestSettingsWebSearchDeepSeekDocsLink DeepSeek 不在 LobeHub 文档里，
// 展开它的编辑器时按钮要指向 DeepSeek 官方 Search 指南。
func TestSettingsWebSearchDeepSeekDocsLink(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionMCP)
	app.SettingsDraft.WebSearchUI.SearchModalOpen = true
	app.SettingsDraft.WebSearchUI.ExpandedProviderID = config.WebSearchProviderDeepSeek

	tt := ui.NewTesterWith(app.View, 1400, 2400, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("Open Provider Docs DeepSeek 搜索"); err != nil {
		t.Fatalf("click DeepSeek docs link: %v", err)
	}
	tt.Frame()

	opened := tt.OpenedURLs()
	if len(opened) != 1 || opened[0] != deepSeekSearchDocsURL {
		t.Fatalf("opened URLs = %v, want [%s]", opened, deepSeekSearchDocsURL)
	}
}

// TestSettingsWebSearchSavesAndHotUpdates 验证保存设置会把直连搜索凭证
// 同时写入磁盘并回调 Runtime 热更新。
func TestSettingsWebSearchSavesAndHotUpdates(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	var updated config.WebSearchConfig
	app.OnWebSearchConfigUpdated = func(cfg config.WebSearchConfig) { updated = cfg }
	app.OpenSettings(SettingsSectionMCP)

	key := "tavily" + "-hot-key"
	app.SettingsDraft.WebSearch.Enabled = true
	for i := range app.SettingsDraft.WebSearch.Providers {
		if app.SettingsDraft.WebSearch.Providers[i].ID == config.WebSearchProviderTavily {
			app.SettingsDraft.WebSearch.Providers[i].Enabled = true
			app.SettingsDraft.WebSearch.Providers[i].APIKey = key
		}
	}
	app.SettingsDraft.WebSearch.TimeRange = "week"
	app.SaveSettings()

	if updated.TimeRange != "week" {
		t.Fatalf("hot updated timeRange = %q, want week", updated.TimeRange)
	}
	found := false
	for _, provider := range updated.Providers {
		if provider.ID == config.WebSearchProviderTavily && provider.APIKey == key && provider.Enabled {
			found = true
		}
	}
	if !found {
		t.Fatal("hot updated config must contain saved Tavily key")
	}

	loaded, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	found = false
	for _, provider := range loaded.WebSearch.Providers {
		if provider.ID == config.WebSearchProviderTavily && provider.APIKey == key && provider.Enabled {
			found = true
		}
	}
	if !found {
		t.Fatal("saved config must contain Tavily key")
	}
}

// TestMoveWebSearchProvider 验证拖动行的落点语义：
// 落在目标行下半区插到它之后，上半区插到它之前。
func TestMoveWebSearchProvider(t *testing.T) {
	base := []config.WebSearchProviderConfig{
		{ID: config.WebSearchProviderTavily},
		{ID: config.WebSearchProviderBrave},
		{ID: config.WebSearchProviderExa},
	}

	if got := moveWebSearchProvider(base, config.WebSearchProviderTavily, config.WebSearchProviderTavily, false); got != nil {
		t.Fatalf("dropping a row on itself must not move it: %+v", got)
	}
	if got := moveWebSearchProvider(base, "unknown", config.WebSearchProviderBrave, false); got != nil {
		t.Fatalf("unknown dragged provider must not move: %+v", got)
	}

	got := moveWebSearchProvider(base, config.WebSearchProviderTavily, config.WebSearchProviderBrave, true)
	if ids := providerIDs(got); ids != "brave,tavily,exa" {
		t.Fatalf("move tavily after brave = %s", ids)
	}

	got = moveWebSearchProvider(base, config.WebSearchProviderExa, config.WebSearchProviderTavily, false)
	if ids := providerIDs(got); ids != "exa,tavily,brave" {
		t.Fatalf("move exa before tavily = %s", ids)
	}
}

// TestSettingsWebSearchDragReorder 用真实指针事件拖动列表行，
// 验证 UI 从 Press/Move/Release 到持久化的完整链路。
func TestSettingsWebSearchDragReorder(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionMCP)
	app.SettingsDraft.WebSearchUI.SearchModalOpen = true

	tt := ui.NewTesterWith(app.View, 1400, 2800, ui.TesterOptions{Dark: true})
	tt.Frame()

	find := func(label string) ui.Rect {
		rect, ok := tt.Find(label)
		if !ok {
			t.Fatalf("search source row %q not found", label)
		}
		return rect
	}
	from := find("搜索来源 Tavily")
	target := find("搜索来源 Brave Search")

	startX, startY := from.X+from.W/2, from.Y+from.H/2
	endX, endY := target.X+target.W/2, target.Y+target.H*0.8
	tt.Press(startX, startY)
	tt.Move(startX, startY+10)
	tt.Frame()
	tt.Move(endX, endY)
	tt.Frame()
	tt.Release(endX, endY)
	tt.Frame()

	providers := app.SettingsDraft.WebSearch.Providers
	if len(providers) != len(config.DefaultWebSearchProviders()) {
		t.Fatalf("provider count after drag = %d, want %d", len(providers), len(config.DefaultWebSearchProviders()))
	}
	// DeepSeek 是默认列表第一项，拖动不涉及它；Tavily 落在 Brave 下半区即换到其后。
	if providerIDs(providers[:3]) != "deepseek,brave,tavily" {
		t.Fatalf("order after drag = %s, want deepseek,brave,tavily", providerIDs(providers))
	}

	loaded, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if len(loaded.WebSearch.Providers) < 3 {
		t.Fatalf("persisted provider count = %d, want at least 3", len(loaded.WebSearch.Providers))
	}
	if got := providerIDs(loaded.WebSearch.Providers[:3]); got != "deepseek,brave,tavily" {
		t.Fatalf("persisted order after drag = %s, want deepseek,brave,tavily", got)
	}
}

func providerIDs(providers []config.WebSearchProviderConfig) string {
	ids := make([]string, 0, len(providers))
	for _, provider := range providers {
		ids = append(ids, provider.ID)
	}
	return strings.Join(ids, ",")
}

// TestSettingsMCPHasSearchPluginPointer MCP 页保留联网搜索入口：
// 点「打开配置」打开内置插件配置弹窗，而不是在本页重复渲染来源列表。
func TestSettingsMCPHasSearchPluginPointer(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionMCP)

	tt := ui.NewTesterWith(app.View, 1400, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("CoFellow 联网搜索") {
		t.Fatal("MCP page must point to the built-in search plugin")
	}
	if err := tt.Click("打开配置"); err != nil {
		t.Fatalf("click search plugin pointer: %v", err)
	}
	tt.Frame()
	if !app.SettingsDraft.WebSearchUI.SearchModalOpen {
		t.Fatal("clicking the pointer must open the search plugin modal")
	}
	if !tt.HasText("联网搜索来源") {
		t.Fatal("search plugin modal must render provider list")
	}
}
