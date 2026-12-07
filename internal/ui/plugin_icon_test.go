package ui

import (
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/internal/skills"
)

// 图标缓存键必须稳定：同一 URL 每次都得到同一个键，不同 URL 不冲突。
func TestPluginIconKeyStable(t *testing.T) {
	url := "https://cdn-zcode.z.ai/zcode/official-plugin/assets/documents/icon.png"
	if got, want := pluginIconKey(url), pluginIconKey(url); got != want {
		t.Fatalf("key not stable: %q vs %q", got, want)
	}
	if pluginIconKey(url) == pluginIconKey(url+"?v=2") {
		t.Error("different urls must not share a cache key")
	}
	if pluginIconKey("  "+url+"  ") != pluginIconKey(url) {
		t.Error("whitespace must not change the key")
	}
}

// iconURLOf 优先条目字段，其次 listing。
func TestIconURLOf(t *testing.T) {
	cases := []struct {
		name  string
		entry plugin.MarketplaceEntry
		want  string
	}{
		{"entry field", plugin.MarketplaceEntry{Icon: "https://a/icon.png"}, "https://a/icon.png"},
		{"listing only", plugin.MarketplaceEntry{Listing: &plugin.StoreListing{Icon: "https://b/icon.png"}}, "https://b/icon.png"},
		{"entry wins", plugin.MarketplaceEntry{Icon: "https://a/icon.png",
			Listing: &plugin.StoreListing{Icon: "https://b/icon.png"}}, "https://a/icon.png"},
		{"none", plugin.MarketplaceEntry{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := iconURLOf(tc.entry); got != tc.want {
				t.Errorf("iconURLOf = %q, want %q", got, tc.want)
			}
		})
	}
}

// 无品牌图标时的首字母兜底：英文取大写、中文取字、跳过分隔符。
func TestInitialOf(t *testing.T) {
	cases := map[string]string{
		"documents":     "D",
		"GitHub":        "G",
		"-leading-dash": "L",
		"中文插件":          "中",
		"":              "",
	}
	for name, want := range cases {
		got := initialOf(plugin.MarketplaceEntry{Name: name, DisplayName: name})
		if got != want {
			t.Errorf("initialOf(%q) = %q, want %q", name, got, want)
		}
	}
}

// 内置插件默认启用集合只保留通用 Office 能力；创作者插件已由内置版取代，
// 原版与 ZCode/宿主强耦合项都不再默认启用。
func TestDefaultEnabledExcludesZCodeSpecificPlugins(t *testing.T) {
	for _, name := range []string{
		"image-search", "zcode-site", "computer-use", "node-repl-host",
		"browser-use", "skill-creator", "plugin-creator", "zcode-guide",
	} {
		if plugin.DefaultEnabledOfficialPlugins[name] {
			t.Errorf("%s must be disabled by default (ZCode- or host-coupled)", name)
		}
	}
	// 通用本地文档能力必须保留。
	for _, name := range []string{"documents", "spreadsheets", "presentations", "pdf"} {
		if !plugin.DefaultEnabledOfficialPlugins[name] {
			t.Errorf("%s should stay enabled by default", name)
		}
	}
}

// 技能能力行必须能拿到 SKILL.md 的 name/description（而不是只显示目录名）。
func TestSkillCollectionParsesDescriptions(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("user home not available")
	}
	root := filepath.Join(home, ".zcode", "cli", "plugins", "cache", "zcode-plugins-official", "documents", "0.2.1")
	if _, err := os.Stat(root); err != nil {
		t.Skip("documents plugin cache not present")
	}
	dir := filepath.Join(root, "skills")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skip("no skills dir")
	}

	parsed := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		sk, err := skills.ParseSkillFile(filepath.Join(dir, e.Name(), "SKILL.md"))
		if err != nil {
			continue
		}
		if sk.Name == "" || sk.Description == "" {
			t.Errorf("skill %s parsed without name/description", e.Name())
		}
		parsed++
	}
	if parsed == 0 {
		t.Skip("no SKILL.md in this plugin")
	}
}

// 图标磁盘缓存目录落在应用数据目录下（不写系统路径）。
func TestPluginIconDirUnderAppHome(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	// 还原到调用前的值（TestMain 钉住的临时目录），不能 ResetAppHome：
	// 后者会回落到真实 ~/.cofellow，让后续用例把 UI 状态写进用户 profile。
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	want := filepath.Join(home, "plugin-icons")
	if got := pluginIconDir(); got != want {
		t.Errorf("pluginIconDir = %q, want %q", got, want)
	}
}
