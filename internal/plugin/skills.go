package plugin

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"liyp.cc/cofellow/internal/skills"
)

// 本文件把「插件技能注册」从 Projector 中抽出来，供两条路径复用：
//
//  1. ProjectAll：插件安装/启停/切工作区后的完整投影；
//  2. Runtime.ReloadSkills：用户点「刷新技能」时只重建技能注册表，
//     不重启任何插件 MCP 子进程。
//
// 两条路径必须使用同一份扫描与优先级规则，否则会出现「刷新后插件技能
// 突然压过用户技能」这类只在某个入口复现的偏差。

// registerManifestSkills 扫描一个插件清单声明的全部技能并注册。
// 返回成功解析的技能数量（同名被覆盖也算解析成功）。
func registerManifestSkills(reg *skills.Registry, inst InstalledPluginRecord, manifest *Manifest) int {
	if reg == nil || manifest == nil || len(manifest.Skills) == 0 {
		return 0
	}

	count := 0
	for _, relSkillPath := range manifest.Skills {
		fullSkillDir := filepath.Join(inst.InstallPath, filepath.FromSlash(relSkillPath))
		stat, err := os.Stat(fullSkillDir)
		if err != nil {
			continue
		}

		if stat.IsDir() {
			// 若目录下直接有 SKILL.md，直接加载单个技能。
			directSkillFile := filepath.Join(fullSkillDir, "SKILL.md")
			if fileExists(directSkillFile) {
				if sk, err := skills.ParseSkillFile(directSkillFile); err == nil && sk != nil {
					if isSurfaceViewerSkill(manifest, sk.Name) {
						continue
					}
					sk.PluginName = manifest.Name
					_ = reg.RegisterWithSource(sk, skills.SourcePlugin)
					count++
					continue
				}
			}
			// 否则按集合扫描子目录。不能用 reg.ScanDirectoryWithSource：
			// 它拿不到插件名，注册出来的技能在设置页会落进「已安装」而不是该插件分组。
			count += scanSkillCollectionInto(reg, fullSkillDir, manifest)
		}
	}
	return count
}

// scanSkillCollectionInto 扫描技能集合目录下的每个子目录，标注插件名后注册。
// 扫描规则与 skills.Registry.ScanDirectoryWithSource 保持一致
// （只看 <dir>/<name>/SKILL.md，解析失败跳过）。
func scanSkillCollectionInto(reg *skills.Registry, baseDir string, manifest *Manifest) int {
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skillFile := filepath.Join(baseDir, entry.Name(), "SKILL.md")
		if !fileExists(skillFile) {
			continue
		}
		sk, err := skills.ParseSkillFile(skillFile)
		if err != nil || sk == nil {
			continue
		}
		if isSurfaceViewerSkill(manifest, sk.Name) {
			continue
		}
		sk.PluginName = manifest.Name
		_ = reg.RegisterWithSource(sk, skills.SourcePlugin)
		count++
	}
	return count
}

// isSurfaceViewerSkill 判断技能是否只用于驱动 ui.surfaces 面板（`*-viewer`）。
//
// CoFellow 没有面板宿主，面板绑定的 MCP 在投影层已被跳过；这类技能注册
// 出来只会让模型调用不存在的工具。制作类技能（pdf/docx/pptx/xlsx）不受影响。
// 只在插件确实声明了 UI 面板时生效，避免误伤名字以 -viewer 结尾的普通技能。
func isSurfaceViewerSkill(manifest *Manifest, name string) bool {
	if manifest == nil || len(manifest.UISurfaces) == 0 {
		return false
	}
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(name)), "-viewer")
}

// LoadPluginSkills 把所有已启用插件声明的技能注册进 reg。
//
// 按插件名排序后再注册：同一优先级下先注册者胜出，排序保证
// 「两个插件包含同名技能」时结果稳定（不会随 map/目录遍历顺序漂移）。
func LoadPluginSkills(store *Store, reg *skills.Registry) int {
	return LoadPluginSkillsForWorkspace(store, reg, "")
}

// LoadPluginSkillsForWorkspace 与 LoadPluginSkills 相同，但按项目级启停覆盖过滤。
// workspaceKey 为空时等价于用户视图。
func LoadPluginSkillsForWorkspace(store *Store, reg *skills.Registry, workspaceKey string) int {
	if store == nil || reg == nil {
		return 0
	}

	effective := store.EffectivePluginsForWorkspace(workspaceKey)
	sort.SliceStable(effective, func(i, j int) bool { return effective[i].Name < effective[j].Name })

	total := 0
	for _, item := range effective {
		if !item.Enabled {
			continue
		}
		if _, coupled := IsZCodeCoupledPlugin(item.Name); coupled {
			continue
		}
		manifest, err := LoadManifestFromDir(item.InstallPath)
		if err != nil {
			continue
		}
		inst := InstalledPluginRecord{
			ID:          item.ID,
			Name:        item.Name,
			Marketplace: item.Marketplace,
			Version:     item.Version,
			InstallPath: item.InstallPath,
			Enabled:     item.Enabled,
			UserConfig:  item.UserConfig,
		}
		total += registerManifestSkills(reg, inst, manifest)
	}
	return total
}
