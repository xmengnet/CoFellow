package plugin

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// ImportMode 导入模式（软链引用 或 完整复制）
type ImportMode string

const (
	ImportModeSymlink ImportMode = "symlink"
	ImportModeCopy    ImportMode = "copy"
)

// DiscoveredLocalPlugin 本地外部 Agent 扫描到的插件候选
type DiscoveredLocalPlugin struct {
	SourceAgent string    `json:"sourceAgent"` // 如 "Claude Code", "Codex CLI", "OpenCode"
	SourcePath  string    `json:"sourcePath"`  // 外部插件所在的绝对路径
	Manifest    *Manifest `json:"manifest"`
}

// LocalAgentDir 描述一个外部 Agent 的插件扫描来源
type LocalAgentDir struct {
	Name string
	Path string
}

// ScanDefaultExternalAgents 扫描常见外部 Agent 的用户级和工作区级插件目录
func ScanDefaultExternalAgents(workspaceDir string) ([]DiscoveredLocalPlugin, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("get user home failed: %w", err)
	}

	searchDirs := []LocalAgentDir{
		{Name: "Claude Code", Path: filepath.Join(home, ".claude", "plugins")},
		{Name: "Codex CLI", Path: filepath.Join(home, ".codex", "plugins")},
		{Name: "OpenCode", Path: filepath.Join(home, ".config", "opencode", "plugins")},
		{Name: "Continue", Path: filepath.Join(home, ".continue", "plugins")},
		{Name: "Goose", Path: filepath.Join(home, ".config", "goose", "plugins")},
	}

	if workspaceDir != "" {
		searchDirs = append(searchDirs,
			LocalAgentDir{Name: "Workspace Claude", Path: filepath.Join(workspaceDir, ".claude", "plugins")},
			LocalAgentDir{Name: "Workspace Codex", Path: filepath.Join(workspaceDir, ".codex", "plugins")},
		)
	}

	var results []DiscoveredLocalPlugin
	for _, src := range searchDirs {
		plugins, _ := ScanPluginDirectory(src.Path, src.Name)
		results = append(results, plugins...)
	}

	return results, nil
}

// ScanPluginDirectory 扫描特定目录下的一级子文件夹，探测有效插件
func ScanPluginDirectory(baseDir, sourceAgent string) ([]DiscoveredLocalPlugin, error) {
	if stat, err := os.Stat(baseDir); err != nil || !stat.IsDir() {
		return nil, nil
	}

	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return nil, err
	}

	var found []DiscoveredLocalPlugin
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		subPath := filepath.Join(baseDir, entry.Name())
		manifest, err := LoadManifestFromDir(subPath)
		if err == nil && manifest != nil {
			found = append(found, DiscoveredLocalPlugin{
				SourceAgent: sourceAgent,
				SourcePath:  subPath,
				Manifest:    manifest,
			})
		}
	}

	return found, nil
}

// ImportLocalPlugin 将外部扫描到的本地插件导入到当前应用的存储中心
func ImportLocalPlugin(store *Store, candidate DiscoveredLocalPlugin, mode ImportMode) (*InstalledPluginRecord, error) {
	if store == nil {
		return nil, fmt.Errorf("store cannot be nil")
	}

	mkt := "imported"
	pluginName := candidate.Manifest.Name
	version := candidate.Manifest.Version
	destCacheDir := store.CacheDir(mkt, pluginName, version)

	if err := os.MkdirAll(filepath.Dir(destCacheDir), 0755); err != nil {
		return nil, fmt.Errorf("create import parent dir failed: %w", err)
	}

	// 清理原有同名缓存
	_ = os.RemoveAll(destCacheDir)

	if mode == ImportModeSymlink {
		if err := os.Symlink(candidate.SourcePath, destCacheDir); err != nil {
			// 若软链创建失败（如 Windows 权限或跨盘符），自动优雅回退为复制模式
			if err := copyDir(candidate.SourcePath, destCacheDir); err != nil {
				return nil, fmt.Errorf("symlink failed and fallback copy failed: %w", err)
			}
			mode = ImportModeCopy
		}
	} else {
		if err := copyDir(candidate.SourcePath, destCacheDir); err != nil {
			return nil, fmt.Errorf("copy plugin dir failed: %w", err)
		}
	}

	record := &InstalledPluginRecord{
		ID:          fmt.Sprintf("%s@%s", pluginName, mkt),
		Name:        pluginName,
		Marketplace: mkt,
		Version:     version,
		InstallPath: destCacheDir,
		InstalledAt: time.Now().UTC().Format(time.RFC3339),
		Enabled:     true,
		Scope:       "user",
		SourceType:  string(mode),
	}

	if err := store.SaveInstalled(record); err != nil {
		return nil, fmt.Errorf("save installed record failed: %w", err)
	}

	return record, nil
}

// copyDir 递归复制目录
func copyDir(src, dst string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(dst, srcInfo.Mode()); err != nil {
		return err
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())

		if entry.IsDir() {
			if err := copyDir(srcPath, dstPath); err != nil {
				return err
			}
		} else {
			if err := copyFile(srcPath, dstPath); err != nil {
				return err
			}
		}
	}
	return nil
}

// copyFile 复制单文件并保留权限
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	return err
}
