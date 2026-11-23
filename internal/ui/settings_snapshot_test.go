package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/config"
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
			app.OpenSettings(SettingsSectionProjects)
		}},
		{"cofellow_settings_archives.png", func() {
			app.OpenSettings(SettingsSectionArchives)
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
		{"cofellow_settings_skills_search.png", 1280, 1100, 1600, func() {
			app.OpenSettings(SettingsSectionSkill)
			d := &app.SettingsDraft
			d.WebSearch.Enabled = true
			d.WebSearchUI.ConfigExpanded = true
			for i := range d.WebSearch.Providers {
				switch d.WebSearch.Providers[i].ID {
				case config.WebSearchProviderTavily, config.WebSearchProviderBrave:
					d.WebSearch.Providers[i].Enabled = true
					d.WebSearch.Providers[i].APIKey = "snapshot-placeholder"
				}
			}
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
