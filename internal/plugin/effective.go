package plugin

import (
	"os"
	"path/filepath"
)

// DefaultEnabledOfficialPlugins 官方内置插件里默认启用的集合。
// 与 ZCode 的 DEFAULT_ENABLED_OFFICIAL_PLUGIN_IDS 对齐：电脑控制、交互视图等
// 需要额外能力的内置插件默认关闭，其余随应用常驻可用。
var DefaultEnabledOfficialPlugins = map[string]bool{
	"browser-use":    true,
	"image-search":   true,
	"documents":      true,
	"pdf":            true,
	"presentations":  true,
	"spreadsheets":   true,
	"node-repl-host": true,
	"skill-creator":  true,
	"plugin-creator": true,
	"zcode-guide":    true,
	"zcode-site":     true,
}

// EffectivePlugin 运行时真正可用的插件视图：
// 既有真实安装记录，也包含目录里带 cachePath 的内置插件。
type EffectivePlugin struct {
	ID          string
	Name        string
	Marketplace string
	Version     string
	InstallPath string
	Enabled     bool
	// UserConfig 该插件的用户配置（来自安装记录；内置插件通常为空）。
	UserConfig map[string]string
	// Builtin 表示这是随应用分发的内置插件（未写入 installed_plugins.json）。
	Builtin bool
}

// EffectivePlugins 汇总「实际可加载」的插件集合：
//
//  1. installed_plugins.json 里的安装记录（启用态来自 config.json enabledPlugins）；
//  2. 官方目录中带 cachePath 且目录存在的内置插件 —— 未显式停用时按
//     DefaultEnabledOfficialPlugins 决定默认启用与否。
//
// 这是投影层（skills / MCP）和 UI 开关共用的唯一事实来源。
func (s *Store) EffectivePlugins() []EffectivePlugin {
	installed := s.ListInstalled()
	enabledState := s.loadEnabledPlugins()

	byID := make(map[string]struct{}, len(installed))
	out := make([]EffectivePlugin, 0, len(installed))

	for _, record := range installed {
		byID[record.ID] = struct{}{}
		out = append(out, EffectivePlugin{
			ID:          record.ID,
			Name:        record.Name,
			Marketplace: record.Marketplace,
			Version:     record.Version,
			InstallPath: record.InstallPath,
			Enabled:     record.Enabled,
			UserConfig:  record.UserConfig,
		})
	}

	for _, catalog := range s.LoadAllCatalogs() {
		for _, entry := range catalog.Catalog.Plugins {
			id := entry.Name + "@" + catalog.ID
			if _, ok := byID[id]; ok {
				continue
			}
			if entry.CachePath == "" {
				continue
			}
			if stat, err := os.Stat(filepath.Clean(entry.CachePath)); err != nil || !stat.IsDir() {
				continue
			}

			enabled := false
			if explicit, ok := enabledState[id]; ok {
				enabled = explicit
			} else if catalog.ID == OfficialMarketplaceID {
				enabled = DefaultEnabledOfficialPlugins[entry.Name]
			}

			out = append(out, EffectivePlugin{
				ID:          id,
				Name:        entry.Name,
				Marketplace: catalog.ID,
				Version:     entry.Version,
				InstallPath: entry.CachePath,
				Enabled:     enabled,
				Builtin:     true,
			})
		}
	}

	return out
}

// loadEnabledPlugins 读取 config.json 的 plugins.enabledPlugins（无锁，调用方自持）。
func (s *Store) loadEnabledPlugins() map[string]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if state := s.loadEnabledPluginsLocked(); state != nil {
		return state
	}
	return map[string]bool{}
}
