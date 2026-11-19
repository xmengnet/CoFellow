package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/plugin"
)

// 插件列表必须渲染出名称与描述（详情页描述之外的第二层信息）。
func TestPluginListRendersNameAndDescription(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenPluginStore()
	if len(app.PluginStoreState.Catalogs) == 0 {
		t.Skip("本机没有插件目录快照")
	}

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
