package plugin

import (
	"os"
	"path/filepath"
)

// DefaultEnabledOfficialPlugins 官方内置插件里默认启用的集合。
//
// 取舍原则：默认只启用**通用、无需 ZCode 账号或 ZCode 前端协议**的本地能力。
// Office 四件套可以脱离 ZCode 运行时独立工作，因此保留默认开启；其余插件
// 要么依赖 ZCode 服务，要么依赖 Go 版不存在的宿主工具，要么是 ZCode 专属的
// 创作者/说明内容，统一改为用户按需启用：
//
//   - browser-use：技能依赖 agent.browsers，Go 版没有浏览器自动化后端（同样被门控跳过）；
//   - skill-creator / plugin-creator：生成的是 ZCode 品牌与 `.zcode-plugin` 口径，
//     CoFellow 已内置同名能力（cofellow-skill-creator / cofellow-plugin-creator），
//     原版插件在门控名单里跳过投影；
//   - zcode-guide：只讲解 ZCode 的命令、Hooks、MCP、插件与技能配置（CoFellow 另有内置指南）；
//   - image-search / zcode-site：需要 ZCode 账号鉴权与云端服务；
//   - computer-use / node-repl-host：依赖 ZCode 桌面端的 CUA broker 与执行入口。
var DefaultEnabledOfficialPlugins = map[string]bool{
	"documents":     true,
	"pdf":           true,
	"presentations": true,
	"spreadsheets":  true,
}

// zcodeCoupledPluginNames 是与 ZCode 宿主强耦合、CoFellow 无法提供其运行底座的插件。
//
// 命中后不仅默认关闭，ProjectAll 还会**跳过投影**其 skills / commands / agents / hooks / MCP：
// 投影出来只会让模型和用户看到一个注定失败的入口（如 browser-use 的 control-browser
// 技能要求 mcp__node_repl__js 与 agent.browsers，纯 Go 端两者都不存在）。
//
// 这份名单同时是商店的「不可用」判定来源：市场目录里仍会出现这些条目，
// 但它们不再作为可安装项展示，避免用户装了才发现跑不起来。
var zcodeCoupledPluginNames = map[string]string{
	"browser-use":    "浏览器自动化依赖 ZCode 桌面端注入的 node_repl 与 agent.browsers 运行时",
	"image-search":   "需要 ZCode 账号鉴权（HTTP MCP 指向 zcode.z.ai）",
	"zcode-site":     "需要 ZCode 账号鉴权与云端站点服务",
	"computer-use":   "CUA 依赖 ZCode 桌面端的屏幕执行入口与 broker 凭据",
	"node-repl-host": "node_repl 宿主与 CUA 共用 broker 凭据",
	// Android 模拟器插件依赖 ZCode 桌面端的模拟器宿主与执行入口；
	// 即使装了 ZCode，本机没有 emulator 时构建/运行流程也走不通。
	"android-emulator": "依赖 ZCode 桌面端的 Android 模拟器宿主；CoFellow 暂无对应执行入口",
	// 原版指南只讲 ~/.zcode 路径与 zcode CLI；CoFellow 已内置 cofellow-guide，
	// 投影原版技能只会让模型去改不存在的文件。
	"zcode-guide": "只讲解原版 ZCode 的配置路径与命令；请使用内置的 CoFellow 使用指南",
	// 两个创作者插件同样只产出 ZCode 口径（.zcode-plugin、~/.zcode/skills），
	// CoFellow 已内置同名技能，投影原版会与内置版同名冲突并给出错误路径。
	"plugin-creator": "只生成 ZCode 品牌与 .zcode-plugin 清单；请使用内置的 CoFellow 插件生成器",
	"skill-creator":  "只教 ~/.zcode/skills 的写法；请使用内置的 CoFellow 技能生成器",
	// 其余随包内置条目同样依赖 ZCode 宿主或前端协议。
	"visualize":               "依赖 ZCode 会话内的交互视图与前端协议；纯 Go 端没有对应渲染宿主",
	"restore-legacy-sessions": "只处理 ZCode 旧版 ACP 会话数据",
	"ios-simulator":           "依赖 ZCode 桌面端的 iOS 模拟器宿主",
	"design":                  "依赖 ZCode 的 UI 工作区与前端协议，尚未适配",
}

// IsZCodeCoupledPlugin 报告插件是否属于「纯 Go 端无法运行」的 ZCode 强耦合集合。
// 供投影层跳过、商店过滤与 UI 诊断复用同一份名单，避免多处口径漂移。
func IsZCodeCoupledPlugin(name string) (string, bool) {
	reason, ok := zcodeCoupledPluginNames[name]
	return reason, ok
}

// EffectivePlugin 运行时真正可用的插件视图：
// 既有真实安装记录，也包含目录里带 cachePath 的内置插件。
type EffectivePlugin struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Marketplace string `json:"marketplace"`
	Version     string `json:"version"`
	InstallPath string `json:"installPath"`
	Enabled     bool   `json:"enabled"`
	// EnabledSource 表示当前 Enabled 的来源：user（用户级/默认）或 workspace
	// （项目级覆盖）。设置页据此显示「项目覆盖」与「恢复用户默认」。
	EnabledSource string `json:"enabledSource"`
	// UserConfig 该插件的用户配置（来自安装记录；内置插件通常为空）。
	UserConfig map[string]string `json:"userConfig,omitempty"`
	// Builtin 表示这是随应用分发的内置插件（未写入 installed_plugins.json）。
	Builtin bool `json:"builtin"`
}

// EffectivePlugins 汇总「实际可加载」的插件集合：
//
//  1. installed_plugins.json 里的安装记录（启用态来自 enabled_plugins.json）；
//  2. 市场目录中带 cachePath 且目录存在的内置插件 —— CoFellow 官方内置默认启用，
//     ZCode 官方内置按 DefaultEnabledOfficialPlugins 决定。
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
			ID:            record.ID,
			Name:          record.Name,
			Marketplace:   record.Marketplace,
			Version:       record.Version,
			InstallPath:   record.InstallPath,
			Enabled:       record.Enabled,
			EnabledSource: "user",
			UserConfig:    record.UserConfig,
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
			if _, coupled := IsZCodeCoupledPlugin(entry.Name); coupled {
				// 纯 Go 端用不了的官方内置：不从内置列表里展示，避免假开关。
				continue
			}
			if stat, err := os.Stat(filepath.Clean(entry.CachePath)); err != nil || !stat.IsDir() {
				continue
			}

			enabled := false
			if explicit, ok := enabledState[id]; ok {
				enabled = explicit
			} else if catalog.ID == BuiltinMarketplaceID {
				// CoFellow 官方内置插件开箱即用。
				enabled = true
			} else if catalog.ID == OfficialMarketplaceID {
				enabled = DefaultEnabledOfficialPlugins[entry.Name]
			}

			byID[id] = struct{}{}
			out = append(out, EffectivePlugin{
				ID:            id,
				Name:          entry.Name,
				Marketplace:   catalog.ID,
				Version:       entry.Version,
				InstallPath:   entry.CachePath,
				Enabled:       enabled,
				EnabledSource: "user",
				Builtin:       true,
			})
		}
	}

	// 兜底：市场快照缺失或写盘失败时，仍让内置插件可用。
	// 正常情况下上面的目录循环已经登记过，byID 会让这里全部跳过。
	for _, builtin := range s.builtinPlugins() {
		id := builtin.Name + "@" + BuiltinMarketplaceID
		if _, ok := byID[id]; ok {
			continue
		}
		enabled := true
		if explicit, ok := enabledState[id]; ok {
			enabled = explicit
		}
		byID[id] = struct{}{}
		out = append(out, EffectivePlugin{
			ID:            id,
			Name:          builtin.Name,
			Marketplace:   BuiltinMarketplaceID,
			Version:       builtin.Version,
			InstallPath:   builtin.Dir,
			Enabled:       enabled,
			EnabledSource: "user",
			Builtin:       true,
		})
	}

	// 官方来源同名去重：云端 > ZCode 官方 > 内置快照。
	//
	// 云端安装记录与内置快照会同时存在（用户把内置版更新到云端版后），
	// 两份都投影会让同名技能注册两次、启停互相打架。这里只保留优先级最高的
	// 一份；用户卸载云端版后，内置版自然重新成为唯一可用项。
	best := make(map[string]int, len(out))
	for _, p := range out {
		priority := OfficialMarketplacePriority(p.Marketplace)
		if priority < 0 {
			continue
		}
		if current, ok := best[p.Name]; !ok || priority < current {
			best[p.Name] = priority
		}
	}
	if len(best) > 0 {
		filtered := out[:0]
		for _, p := range out {
			if priority := OfficialMarketplacePriority(p.Marketplace); priority >= 0 && best[p.Name] != priority {
				continue
			}
			filtered = append(filtered, p)
		}
		out = filtered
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
