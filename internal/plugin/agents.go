package plugin

import (
	"os"
	"path/filepath"
)

// 插件子代理（agents/*.md）的只读投影。
//
// 契约：插件目录只读；只把「目录」交给 subagent.Store，Markdown 的解析、去重、
// 启停仍由 subagent 包负责，避免两套解析口径。被 ZCode 强耦合门控的插件不收集。

// LoadPluginAgentDirs 返回已启用插件声明的子代理目录（绝对路径）。
// 目录不存在时跳过；返回顺序稳定（按插件 ID 排序由调用方的 EffectivePlugins 保证）。
func LoadPluginAgentDirs(store *Store) []string {
	return LoadPluginAgentDirsForWorkspace(store, "")
}

// LoadPluginAgentDirsForWorkspace 按项目级启停覆盖过滤插件子代理目录。
// workspaceKey 为空时等价于用户视图。
func LoadPluginAgentDirsForWorkspace(store *Store, workspaceKey string) []string {
	if store == nil {
		return nil
	}
	var out []string
	for _, item := range store.EffectivePluginsForWorkspace(workspaceKey) {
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
		for _, rel := range manifest.Agents {
			dir := filepath.Join(item.InstallPath, filepath.FromSlash(rel))
			if stat, err := os.Stat(dir); err != nil || !stat.IsDir() {
				continue
			}
			out = append(out, dir)
		}
	}
	return out
}
