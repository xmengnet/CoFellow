package plugin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/logging"
)

// InstallOutcome 描述一次安装的结果来源，供 UI 提示与诊断使用。
type InstallOutcome struct {
	Record *InstalledPluginRecord
	// Mode 说明这次是「直接采用本地缓存」还是「下载安装」。
	Mode string
}

// InstallFromCatalog 依据真实市场目录条目安装插件。
//
// 支持的来源：
//   - 目录条目带 cachePath（内置插件，source="filesystem"）：直接采用该目录，
//     不复制、不下载，卸载时只移除安装记录；
//   - source.url + zip：下载 → SHA256 校验 → 解压 → 原子激活到 cache 目录；
//   - source 为本地 directory/file：直接复制；
//   - git-subdir / git 仓库 / 相对市场仓库路径：抓 GitHub 归档并提取子目录，
//     不依赖本机 git。
func InstallFromCatalog(
	ctx context.Context,
	store *Store,
	marketplace string,
	entry MarketplaceEntry,
	progress func(string),
) (outcome *InstallOutcome, err error) {
	// 安装失败的原因（下载 404、校验不符、解压失败、缺执行位）只回给 UI 的
	// 一次提示；落日志才能在用户事后反馈时还原。成功也记一条，便于对时间线。
	defer func() {
		if err == nil {
			if outcome != nil {
				pluginLog.Info("plugin.install.completed", "Plugin installed", logging.Fields{
					Status: "completed",
					Context: map[string]any{
						"plugin":      entry.Name,
						"marketplace": marketplace,
						"mode":        outcome.Mode,
					},
				})
			}
			return
		}
		sourceType := ""
		if entry.Source != nil {
			sourceType = string(entry.Source.Type)
		}
		pluginLog.Error("plugin.install.failed", "Plugin install failed", err, logging.Fields{
			Status: "failed",
			Context: map[string]any{
				"plugin":      entry.Name,
				"marketplace": marketplace,
				"sourceType":  sourceType,
			},
		})
	}()

	if store == nil {
		return nil, fmt.Errorf("plugin store is nil")
	}
	if entry.Name == "" {
		return nil, fmt.Errorf("plugin entry has no name")
	}
	if progress == nil {
		progress = func(string) {}
	}

	id := fmt.Sprintf("%s@%s", entry.Name, marketplace)

	// 1) 内置插件：目录里已经给出解包好的本地根目录，直接采用
	if entry.CachePath != "" {
		if stat, err := os.Stat(entry.CachePath); err == nil && stat.IsDir() {
			record := newInstalledRecord(id, entry, marketplace, entry.CachePath, "builtin")
			if err := store.SaveInstalled(record); err != nil {
				return nil, fmt.Errorf("save installed record failed: %w", err)
			}
			if err := store.SetPluginEnabledPersistent(id, true); err != nil {
				return nil, err
			}
			return &InstallOutcome{Record: record, Mode: "内置插件（本地采用）"}, nil
		}
	}

	if entry.Source == nil {
		return nil, fmt.Errorf("plugin %s has no installable source", entry.Name)
	}

	version := entry.Version
	if version == "" {
		version = DefaultVersion
	}
	destDir := store.CacheDir(marketplace, entry.Name, version)

	switch entry.Source.Type {
	case SourceTypeURL:
		progress(fmt.Sprintf("正在下载 %s …", displayLabel(entry)))
		downloader := NewDownloader(0)

		tmpPath, err := downloader.DownloadToTemp(ctx, entry.Source.URL, entry.Source.SHA256)
		if err != nil {
			return nil, fmt.Errorf("下载失败: %w", err)
		}
		defer os.Remove(tmpPath)

		progress("正在解压并校验插件清单 …")
		if err := ExtractZipAndActivate(tmpPath, destDir); err != nil {
			return nil, fmt.Errorf("解压失败: %w", err)
		}

	case SourceTypeDirectory:
		progress("正在复制本地插件目录 …")
		if err := copyDir(entry.Source.Path, destDir); err != nil {
			return nil, fmt.Errorf("复制失败: %w", err)
		}

	case SourceTypeFile:
		return nil, fmt.Errorf("暂不支持从单个文件安装插件: %s", entry.Source.Path)

	case SourceTypeRelative:
		// 相对市场仓库根的路径：GitHub 市场按仓库归档取子目录；
		// 本地目录市场（plugin-creator 生成的 dev 市场）则直接复制市场根下的目录。
		if localRoot := localMarketplaceRoot(store, marketplace); localRoot != "" {
			srcDir, err := resolveRelativePluginDir(localRoot, entry.Source.Path)
			if err != nil {
				return nil, err
			}
			progress("正在复制本地插件目录 …")
			if err := copyDir(srcDir, destDir); err != nil {
				return nil, fmt.Errorf("复制失败: %w", err)
			}
			break
		}
		repo, ref, subPath, err := resolveRepoSource(store, marketplace, entry)
		if err != nil {
			return nil, err
		}
		progress(fmt.Sprintf("正在从 %s 拉取 %s …", repo, displayLabel(entry)))
		if err := installFromRepoSubdir(ctx, repo, ref, subPath, destDir, progress); err != nil {
			return nil, err
		}

	case SourceTypeGitSubdir, SourceTypeGit, SourceTypeGitHub:
		repo, ref, subPath, err := resolveRepoSource(store, marketplace, entry)
		if err != nil {
			return nil, err
		}
		progress(fmt.Sprintf("正在从 %s 拉取 %s …", repo, displayLabel(entry)))
		if err := installFromRepoSubdir(ctx, repo, ref, subPath, destDir, progress); err != nil {
			return nil, err
		}

	default:
		return nil, fmt.Errorf("未知的插件来源类型: %s", entry.Source.Type)
	}

	// 安装产物必须包含可识别的清单，否则视为安装失败并清掉半成品
	if _, _, err := FindManifestFile(destDir); err != nil {
		_ = os.RemoveAll(destDir)
		return nil, fmt.Errorf("安装包内没有可识别的插件清单")
	}

	record := newInstalledRecord(id, entry, marketplace, destDir, "downloaded")
	if err := store.SaveInstalled(record); err != nil {
		return nil, fmt.Errorf("save installed record failed: %w", err)
	}
	if err := store.SetPluginEnabledPersistent(id, true); err != nil {
		return nil, err
	}

	return &InstallOutcome{Record: record, Mode: "已下载安装"}, nil
}

// resolveRepoSource 把目录条目解析成 (GitHub owner/repo, ref, 子目录)。
//
// 三种形态：
//   - git-subdir：source.url 是仓库地址，source.path 是子目录；
//   - git / github：source 直接指向仓库，插件就在仓库根；
//   - relative："./plugins/xxx"，相对市场仓库根 —— 市场自身的仓库地址来自
//     known_marketplaces.json 的 source.repo。
func resolveRepoSource(store *Store, marketplace string, entry MarketplaceEntry) (repo, ref, subPath string, err error) {
	source := entry.Source
	if source == nil {
		return "", "", "", fmt.Errorf("插件 %s 缺少来源信息", entry.Name)
	}

	switch source.Type {
	case SourceTypeGitSubdir:
		repo = githubRepoFromURL(source.URL)
		ref = source.Ref
		subPath = source.Path

	case SourceTypeGit:
		repo = githubRepoFromURL(source.URL)
		ref = source.Ref

	case SourceTypeGitHub:
		repo = strings.TrimSuffix(source.Repo, ".git")
		ref = source.Ref

	case SourceTypeRelative:
		// 相对路径相对市场仓库根：市场必须是 github 来源
		if store != nil {
			for _, known := range store.ListMarketplaces() {
				if known.ID != marketplace {
					continue
				}
				repo = known.Source.Repo
				if repo == "" {
					repo = githubRepoFromURL(known.Source.URL)
				}
				ref = known.Source.Ref
			}
		}
		subPath = source.Path
	}

	if repo == "" {
		return "", "", "", fmt.Errorf("无法解析插件 %s 的仓库地址（来源类型 %s）", entry.Name, source.Type)
	}
	return repo, ref, strings.TrimPrefix(subPath, "./"), nil
}

func newInstalledRecord(
	id string,
	entry MarketplaceEntry,
	marketplace, installPath, sourceType string,
) *InstalledPluginRecord {
	now := time.Now().UTC().Format(time.RFC3339)
	return &InstalledPluginRecord{
		ID:          id,
		Name:        entry.Name,
		Marketplace: marketplace,
		Version:     entry.Version,
		InstallPath: installPath,
		InstalledAt: now,
		Enabled:     true,
		Scope:       "user",
		SourceType:  sourceType,
	}
}

func displayLabel(entry MarketplaceEntry) string {
	if entry.DisplayName != "" {
		return entry.DisplayName
	}
	return entry.Name
}

// localMarketplaceRoot 返回本地目录市场的根路径；不是本地市场时返回空串。
func localMarketplaceRoot(store *Store, marketplace string) string {
	if store == nil {
		return ""
	}
	for _, known := range store.ListMarketplaces() {
		if known.ID != marketplace {
			continue
		}
		if known.Source.Type != SourceTypeDirectory {
			return ""
		}
		path := strings.TrimSpace(known.Source.Path)
		if path == "" {
			path = strings.TrimSpace(known.Source.URL)
		}
		path = strings.TrimPrefix(path, "file://")
		if path == "" {
			return ""
		}
		if fi, err := os.Stat(path); err == nil && fi.IsDir() {
			return path
		}
		return ""
	}
	return ""
}

// resolveRelativePluginDir 把市场目录里的相对 source 解析成插件目录，
// 并阻止 ../ 逃逸到市场根之外。
func resolveRelativePluginDir(root, rel string) (string, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("解析市场目录失败: %w", err)
	}
	target, err := filepath.Abs(filepath.Join(rootAbs, filepath.FromSlash(rel)))
	if err != nil {
		return "", fmt.Errorf("解析插件目录失败: %w", err)
	}
	relPath, err := filepath.Rel(rootAbs, target)
	if err != nil || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("插件目录越界: %s", rel)
	}
	return target, nil
}
