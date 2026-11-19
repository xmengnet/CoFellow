package plugin

import (
	"os"
	"path/filepath"
)

// DefaultEnabledOfficialPlugins 官方内置插件里默认启用的集合。
//
// 取舍原则：**只保留能脱离 ZCode 运行时独立工作的插件**。
// 网络搜索、Codex/Claude 生态导入、Office 文档处理这些都是纯本地能力，
// 用系统 node 直跑即可；而下面这些依赖 ZCode 账号或 ZCode 前端协议，在纯 Go 版里
// 即使拉起进程也只会空转，因此默认关闭（用户仍可手动开启，但会看到诊断说明）：
//
//   - image-search：HTTP MCP 指向 zcode.z.ai，需要 `auth: zcode_official` 的
//     `com.zcode/official-mcp-auth` 身份头，我们不做 ZCode 登录态，调用恒返回
//     official_auth_unavailable；
//   - zcode-site：同上，且服务端接口只对 ZCode 账号开放；
//   - computer-use / node-repl-host：wrapper 需恢复 CUA broker 凭据并校验 plugin id，
//     且纯原生版没有 CUA 执行入口。
var DefaultEnabledOfficialPlugins = map[string]bool{
	"browser-use":    true,
	"documents":      true,
	"pdf":            true,
	"presentations":  true,
	"spreadsheets":   true,
	"skill-creator":  true,
	"plugin-creator": true,
	"zcode-guide":    true,
}

// zcodeCoupledPluginNames 是默认关闭的 ZCode 强耦合插件名单。
// 仅用于诊断文案：用户手动启用时说明「为什么不可用」，避免看起来像 bug。
var zcodeCoupledPluginNames = map[string]string{
	"image-search":   "需要 ZCode 账号鉴权（HTTP MCP 指向 zcode.z.ai）",
	"zcode-site":     "需要 ZCode 账号鉴权与云端站点服务",
	"computer-use":   "CUA 依赖 ZCode 桌面端的屏幕执行入口与 broker 凭据",
	"node-repl-host": "node_repl 宿主与 CUA 共用 broker 凭据",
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
