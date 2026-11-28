package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/config"
	"zcode-go/internal/remotehost"
)

// TestSettingsVisualSnapshots 导出设置弹窗各状态快照，用于视觉回归：
// 模型设置详情、添加供应商栅格、计划中分区、常规分区。
func TestSettingsVisualSnapshots(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	cases := []struct {
		name    string
		prepare func()
	}{
		{"cofellow_settings_model.png", func() {
			app.OpenSettings(SettingsSectionModelProvider)
		}},
		{"cofellow_settings_add_provider.png", func() {
			app.OpenSettings(SettingsSectionModelProvider)
			app.SettingsAddProviderOpen = true
		}},
		{"cofellow_settings_planned.png", func() {
			app.OpenSettings(SettingsSectionShortcuts)
		}},
		{"cofellow_settings_general.png", func() {
			app.OpenSettings(SettingsSectionGeneral)
		}},
		{"cofellow_settings_projects.png", func() {
			app.Projects = []*ProjectItem{
				{ID: "cofellow", Name: "CoFellow", Path: "/home/dev/VSCode/CoFellow"},
				{ID: "mygo", Name: "mygo", Path: "/home/dev/VSCode/mygo"},
				{ID: "aur", Name: "Aur", Path: "/tmp/aur"},
			}
			app.OpenSettings(SettingsSectionProjects)
			if app.SettingsDraft.ProjectManager.Selected == nil {
				app.SettingsDraft.ProjectManager.Selected = map[string]bool{}
			}
			app.SettingsDraft.ProjectManager.Selected["cofellow"] = true
		}},
		{"cofellow_settings_archives.png", func() {
			app.OpenSettings(SettingsSectionArchives)
		}},
		{"cofellow_settings_personalization.png", func() {
			app.OpenSettings(SettingsSectionPersonalization)
		}},
		{"cofellow_settings_subagents.png", func() {
			app.OpenSettings(SettingsSectionSubagents)
		}},
		{"cofellow_settings_import.png", func() {
			app.OpenSettings(SettingsSectionImport)
		}},
		{"cofellow_settings_memory.png", func() {
			app.OpenSettings(SettingsSectionMemory)
		}},
		{"cofellow_settings_plugins.png", func() {
			app.OpenSettings(SettingsSectionPlugin)
		}},
		{"cofellow_settings_hooks.png", func() {
			app.OpenSettings(SettingsSectionHooks)
		}},
		{"cofellow_settings_usage.png", func() {
			app.OpenSettings(SettingsSectionUsage)
		}},
		{"cofellow_settings_web_search.png", func() {
			app.OpenSettings(SettingsSectionPlugin)
			d := &app.SettingsDraft
			d.WebSearchUI.SearchModalOpen = true
			d.WebSearch.Enabled = true
			d.WebSearch.Source = config.WebSearchSourceProvider
		}},
		{"cofellow_settings_model_disabled.png", func() {
			app.OpenSettings(SettingsSectionModelProvider)
			app.SettingsDraft.SelectProvider("kimi")
			app.ToggleModelEnabled("kimi", "moonshot-v1-128k")
			app.ToggleProviderEnabled("minimax")
		}},
		{"cofellow_settings_model_dialog.png", func() {
			app.OpenSettings(SettingsSectionModelProvider)
			app.OpenModelDialog("deepseek", "")
		}},
		{"cofellow_composer_model_menu.png", func() {
			app.CloseModelDialog()
			app.CloseSettings()
			app.ApplyModelSelection("zai", "glm-4.6", config.ReasoningHigh)
			app.ModelMenuOpen = true
		}},
	}

	for _, tc := range cases {
		tc.prepare()
		tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
		tt.Frame()
		time.Sleep(30 * time.Millisecond)
		tt.Frame()

		img := tt.Image()
		if img == nil {
			t.Fatalf("expected non-nil image for %s", tc.name)
		}
		path := filepath.Join(os.TempDir(), tc.name)
		savePNG(t, path, img)
		t.Logf("✨ settings snapshot exported: %s", path)
	}

	app.CloseSettings()
}

// TestSettingsSearchVisualSnapshots 导出 MCP 页搜索来源列表与技能页
// 来源勾选卡片的快照，用来核对长列表、展开编辑与分组间距。
func TestSettingsSearchVisualSnapshots(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)

	cases := []struct {
		name          string
		width, height int
		scrollY       float32
		prepare       func()
	}{
		{"cofellow_settings_mcp_search.png", 1400, 1200, 0, func() {
			app.OpenSettings(SettingsSectionMCP)
			app.SettingsDraft.MCPServers = map[string]config.MCPServerConfig{
				"searxng-http": {
					Type:  "http",
					URL:   "https://mcp.example.com/mcp",
					Scope: "user",
					Headers: map[string]string{
						"Authorization": "Bearer demo",
					},
				},
				"filesystem": {
					Type:    "stdio",
					Command: "npx",
					Args:    []string{"-y", "@modelcontextprotocol/server-filesystem", "/tmp"},
					Scope:   "user",
				},
			}
		}},
		{"cofellow_settings_mcp_search_expanded.png", 1400, 1200, 0, func() {
			app.OpenSettings(SettingsSectionMCP)
			d := &app.SettingsDraft
			d.WebSearch.Enabled = true
			d.WebSearch.TimeRange = "week"
			for i := range d.WebSearch.Providers {
				switch d.WebSearch.Providers[i].ID {
				case config.WebSearchProviderTavily:
					d.WebSearch.Providers[i].Enabled = true
					d.WebSearch.Providers[i].APIKey = "snapshot-placeholder"
				case config.WebSearchProviderBrave:
					d.WebSearch.Providers[i].Enabled = true
					d.WebSearch.Providers[i].APIKey = "snapshot-placeholder"
				}
			}
			d.WebSearchUI.ExpandedProviderID = config.WebSearchProviderTavily
		}},
		{"cofellow_settings_mcp_search_behavior.png", 1400, 1200, 900, func() {
			app.OpenSettings(SettingsSectionMCP)
			d := &app.SettingsDraft
			d.WebSearch.Enabled = true
			d.WebSearch.TimeRange = "week"
			d.WebSearchUI.FilterExpanded = true
			d.MCPServers = map[string]config.MCPServerConfig{
				"searxng-http": {
					Type:  "http",
					URL:   "https://mcp.example.com/mcp",
					Scope: "user",
				},
			}
			for i := range d.WebSearch.Providers {
				if d.WebSearch.Providers[i].ID == config.WebSearchProviderTavily {
					d.WebSearch.Providers[i].Enabled = true
					d.WebSearch.Providers[i].APIKey = "snapshot-placeholder"
				}
			}
		}},
		{"cofellow_settings_mcp_http_modal.png", 1400, 1200, 0, func() {
			app.OpenSettings(SettingsSectionMCP)
			m := &app.SettingsDraft.MCPManager
			m.EditModalOpen = true
			m.IsNew = true
			m.DraftName = "remote-search"
			m.DraftType = "http"
			m.DraftURL = "https://mcp.example.com/mcp"
			m.DraftHeaders = "Authorization: Bearer snapshot-placeholder"
			m.DraftTimeoutStr = "30000"
			m.DraftProtocolVersion = "auto"
			m.DraftScope = "user"
		}},
		// 技能页快照：只有「已安装」+ 按插件分组的技能，不再有 WebSearch 卡片。
		{"cofellow_settings_skills_search.png", 1280, 1100, 0, func() {
			app.OpenSettings(SettingsSectionSkill)
			app.SkillCatalog = func() []SkillItem {
				return []SkillItem{
					{Name: "paseo-advisor", Description: "Spin up a single agent as an advisor",
						Path: "/home/test/.cofellow/skills/paseo-advisor/SKILL.md"},
					{Name: "pdf-create", Description: "生成 PDF 文档",
						Path: "/plugins/pdf/skills/pdf-create/SKILL.md", PluginName: "pdf"},
					{Name: "pdf-edit", Description: "编辑现有 PDF",
						Path: "/plugins/pdf/skills/pdf-edit/SKILL.md", PluginName: "pdf"},
				}
			}
			app.InvalidateSkillsCache()
		}},
		// 常规页快照：工具加载两档与工具面统计。
		// 往下滚到「Agent 工具」：常规页前两组路径卡片占了首屏。
		{"cofellow_settings_tool_loading.png", 1280, 1100, 900, func() {
			app.SkillCatalog = nil
			app.OpenSettings(SettingsSectionGeneral)
		}},
	}

	for _, tc := range cases {
		tc.prepare()
		tt := ui.NewTesterWith(app.View, tc.width, tc.height, ui.TesterOptions{Dark: true})
		tt.Frame()
		if tc.scrollY > 0 {
			tt.Scroll(760, 520, 0, tc.scrollY)
			tt.Frame()
		}
		time.Sleep(30 * time.Millisecond)
		tt.Frame()

		img := tt.Image()
		if img == nil {
			t.Fatalf("expected non-nil image for %s", tc.name)
		}
		path := filepath.Join(os.TempDir(), tc.name)
		savePNG(t, path, img)
		t.Logf("✨ settings snapshot exported: %s", path)
	}

	app.CloseSettings()
}

// TestWebSearchSettingsTallSnapshot 单独渲染「搜索行为」卡片，
// 让「MCP 兜底」与「高级域名过滤」同时出现在首屏，便于核对版式。
// 走弹窗整页时这两段落在 560 高的内部滚动区之外，快照看不到。
func TestWebSearchSettingsTallSnapshot(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionPlugin)

	d := &app.SettingsDraft
	d.WebSearchUI.SearchModalOpen = true
	d.WebSearch.Enabled = true
	d.WebSearch.Source = config.WebSearchSourceProvider
	d.WebSearch.TimeRange = "week"
	d.WebSearch.MaxResults = 8
	d.WebSearch.MCPToolName = "mcp__magpie-memory"
	d.MCPServers = map[string]config.MCPServerConfig{
		"magpie-memory": {Type: "stdio", Command: "npx", Scope: "user"},
		"searxng":       {Type: "http", URL: "https://mcp.example.com/mcp", Scope: "user", Disabled: true},
	}
	d.WebSearchUI.FilterExpanded = true

	view := func(c *ui.Context) {
		app.applyTheme(c)
		tk := theme.TokensOf(c)
		ui.Column(c).Fill().Padding(20).Background(tk.BgContainer).Children(func() {
			ui.Column(c).Width(820).Children(func() {
				app.renderWebSearchBehaviorCard(c, tk, &app.SettingsDraft)
			})
		})
	}
	tt := ui.NewTesterWith(view, 900, 1300, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil image")
	}
	path := filepath.Join(os.TempDir(), "cofellow_web_search_tall.png")
	savePNG(t, path, img)
	t.Logf("✨ web search snapshot exported: %s", path)
}

// TestRemoteSettingsQRSnapshot 导出「远程设备」页，核对 Lobe QRCode 的
// 白底卡片、圆角与内边距。
func TestRemoteSettingsQRSnapshot(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionRemote)

	app.mu.Lock()
	app.RemoteStatus = remotehost.Status{
		Enabled:     true,
		Running:     true,
		GatewayURL:  "https://cofellow-gateway.your-domain.example",
		PairingURL:  "https://cofellow-gateway.your-domain.example/c/demo-pairing-capability",
		DeviceCount: 0,
	}
	app.RemotePairing = remotehost.Pairing{
		URL: "https://cofellow-gateway.your-domain.example/c/demo-pairing-capability",
	}
	app.mu.Unlock()

	tt := ui.NewTesterWith(app.View, 1180, 1100, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()

	img := tt.Image()
	if img == nil {
		t.Fatal("expected non-nil image")
	}
	path := filepath.Join(os.TempDir(), "cofellow_remote_qr.png")
	savePNG(t, path, img)
	t.Logf("✨ remote QR snapshot exported: %s", path)
}

// TestSkillScopePopoverSnapshot 导出技能作用域下拉，核对平铺列表的选中态。
func TestSkillScopePopoverSnapshot(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionSkill)
	app.Projects = []*ProjectItem{
		{ID: "cofellow", Name: "CoFellow", Path: "/home/dev/VSCode/CoFellow"},
		{ID: "mygo", Name: "mygo", Path: "/home/dev/VSCode/mygo"},
		{ID: "aur", Name: "Aur", Path: "/tmp/aur"},
		{ID: "zcode-go", Name: "zcode-go", Path: "/tmp/zcode-go"},
	}
	app.SetScopeMenuOpen(true)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	if img := tt.Image(); img != nil {
		savePNG(t, filepath.Join(os.TempDir(), "cofellow_skill_scope.png"), img)
	}
}

// TestPluginAddMenuSnapshot 导出插件市场「添加」菜单，核对 DropdownMenu 版式。
func TestPluginAddMenuSnapshot(t *testing.T) {
	app := newFixtureApp(t)
	app.OpenPluginStore()
	app.PluginStoreState.AddMenuOpen = true

	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	if img := tt.Image(); img != nil {
		savePNG(t, filepath.Join(os.TempDir(), "cofellow_plugin_add_menu.png"), img)
	}
}

// TestTopBarLongTitleSnapshot 顶栏：长会话标题 + 长模型名时，
// 标题先截断、模型胶囊保持单行，不撑破 48px 标题栏。
func TestTopBarLongTitleSnapshot(t *testing.T) {
	withTempHome(t)

	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentModelLabel = "deepseek-v4.1-flash"

	view := func(c *ui.Context) {
		app.applyTheme(c)
		app.topBar(c,
			"你给我简单看下当前项目的内核部分，我想学习下整体架构和关键路径",
			"sess_17915939042239935514")
	}
	tt := ui.NewTesterWith(view, 1180, 48, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	tt.Frame()
	if img := tt.Image(); img != nil {
		savePNG(t, filepath.Join(os.TempDir(), "cofellow_topbar_long.png"), img)
	}

	// 窄窗口同样不许折行：标题要截得更短，模型胶囊与 ID 仍是单行。
	narrow := ui.NewTesterWith(view, 900, 48, ui.TesterOptions{Dark: true})
	narrow.Frame()
	time.Sleep(30 * time.Millisecond)
	narrow.Frame()
	if img := narrow.Image(); img != nil {
		savePNG(t, filepath.Join(os.TempDir(), "cofellow_topbar_narrow.png"), img)
	}
}
