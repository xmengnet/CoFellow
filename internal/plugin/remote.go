package plugin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/logging"
)

// 公开市场源：没有本地 ZCode 安装时，从这两个地址拉取目录即可获得完整插件市场。
const (
	// OfficialCatalogURL ZCode 官方市场目录（CDN，含内置与官方 CDN 插件）。
	OfficialCatalogURL = "https://cdn-zcode.z.ai/zcode/official-plugin/marketplace.json"
	// ClaudeCatalogURL Claude Code 官方市场目录（公开 GitHub 仓库，317 个插件）。
	ClaudeCatalogURL = "https://raw.githubusercontent.com/anthropics/claude-plugins-official/main/.claude-plugin/marketplace.json"
)

// catalogFetchTimeout 单个市场目录的下载预算。
const catalogFetchTimeout = 30 * time.Second

// RefreshCatalog 从远端重新拉取指定市场目录并落盘到 marketplaces/<id>/marketplace.json。
//
// 目录地址优先取 known_marketplaces.json 里登记的 source：
//   - url  → 直接下载该 URL；
//   - github → 依次尝试 .cofellow-plugin / .claude-plugin 与仓库根的
//     marketplace.json（自有约定优先，其余是 Claude 生态的常见布局）。
func (s *Store) RefreshCatalog(ctx context.Context, marketplaceID string) (*MarketplaceManifest, error) {
	var record *KnownMarketplaceRecord
	for _, known := range s.ListMarketplaces() {
		if known.ID == marketplaceID {
			copied := known
			record = &copied
			break
		}
	}
	if record == nil {
		return nil, fmt.Errorf("unknown marketplace %q", marketplaceID)
	}

	candidates := catalogURLs(record)
	if len(candidates) == 0 {
		return nil, fmt.Errorf("marketplace %q has no fetchable source", marketplaceID)
	}

	var lastErr error
	for _, url := range candidates {
		catalog, err := fetchCatalog(ctx, url)
		if err != nil {
			lastErr = err
			continue
		}

		if err := s.SaveMarketplaceCatalog(marketplaceID, catalog); err != nil {
			return nil, err
		}
		_ = s.touchMarketplace(marketplaceID, len(catalog.Plugins))
		return catalog, nil
	}
	return nil, lastErr
}

// RefreshAllCatalogs 拉取全部已知市场目录，返回成功数量与首个错误。
func (s *Store) RefreshAllCatalogs(ctx context.Context) (int, error) {
	refreshed := 0
	var firstErr error

	for _, known := range s.ListMarketplaces() {
		if _, err := s.RefreshCatalog(ctx, known.ID); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", known.ID, err)
			}
			continue
		}
		refreshed++
	}
	return refreshed, firstErr
}

// catalogURLs 依据市场登记信息推导可能的市场目录地址（按顺序尝试）。
func catalogURLs(record *KnownMarketplaceRecord) []string {
	source := record.Source

	switch source.Type {
	case SourceTypeURL:
		if source.URL == "" {
			return nil
		}
		if source.ArchiveType == "zip" {
			// 条目级 zip 不是目录，跳过
			return nil
		}
		return []string{source.URL}

	case SourceTypeDirectory:
		// 本地目录市场：用户填的是市场根目录（或 marketplace.json 文件本身）。
		// 这是 plugin-creator 生成的 dev 市场形态，也是「添加插件市场」粘贴
		// 本地路径时唯一可行的读取方式。
		path := strings.TrimSpace(source.Path)
		if path == "" {
			path = strings.TrimSpace(source.URL)
		}
		path = strings.TrimPrefix(path, "file://")
		if path == "" {
			return nil
		}
		if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
			return []string{"file://" + path}
		}
		return []string{
			"file://" + filepath.Join(path, ".cofellow-plugin", "marketplace.json"),
			"file://" + filepath.Join(path, ".claude-plugin", "marketplace.json"),
			"file://" + filepath.Join(path, "marketplace.json"),
		}

	case SourceTypeGitHub:
		repo := strings.TrimSuffix(source.Repo, ".git")
		if repo == "" {
			return nil
		}
		ref := source.Ref
		if ref == "" {
			ref = "HEAD"
		}
		return []string{
			fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/.cofellow-plugin/marketplace.json", repo, ref),
			fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/.claude-plugin/marketplace.json", repo, ref),
			fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/marketplace.json", repo, ref),
		}

	case SourceTypeGit:
		if repo := githubRepoFromURL(source.URL); repo != "" {
			ref := source.Ref
			if ref == "" {
				ref = "HEAD"
			}
			return []string{
				fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/.cofellow-plugin/marketplace.json", repo, ref),
				fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/.claude-plugin/marketplace.json", repo, ref),
				fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/marketplace.json", repo, ref),
			}
		}
	}

	return nil
}

// githubRepoFromURL 从 GitHub 仓库地址解析 "owner/repo"，非 GitHub 地址返回空串。
func githubRepoFromURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimSuffix(trimmed, ".git")

	for _, prefix := range []string{
		"https://github.com/",
		"http://github.com/",
		"git@github.com:",
		"ssh://git@github.com/",
	} {
		if !strings.HasPrefix(trimmed, prefix) {
			continue
		}
		rest := strings.TrimPrefix(trimmed, prefix)
		parts := strings.Split(rest, "/")
		if len(parts) < 2 {
			return ""
		}
		return parts[0] + "/" + parts[1]
	}
	return ""
}

// fetchCatalog 下载并解析一份市场目录。
func fetchCatalog(ctx context.Context, url string) (catalog *MarketplaceManifest, err error) {
	// 市场拉取失败（个人源 404、私有仓库鉴权、JSON 语法错）只回给设置页一次；
	// 落日志时去掉 query，避免把 ?token=… 这类私有凭据写进磁盘。
	defer func() {
		if err != nil {
			pluginLog.Log(logging.LevelWarn, "plugin.catalog.failed", "Marketplace catalog fetch failed", err, logging.Fields{
				Status:  "failed",
				Context: map[string]any{"source": logSafeURL(url)},
			})
		}
	}()
	// 错误文案同样只带 host+path：err 会进日志的 error.message，
	// 若消息里保留 ?token=… 前面的脱敏就白做了。
	safeURL := logSafeURL(url)
	// 本地目录市场：README/plugin-creator 都会给出 file:// 或绝对路径。
	// 不走 HTTP 客户端，直接读盘；否则「添加本地市场」永远报 no fetchable source。
	if strings.HasPrefix(url, "file://") {
		path := strings.TrimPrefix(url, "file://")
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read catalog %s failed: %w", safeURL, err)
		}
		catalog, err = ParseMarketplaceCatalog(data)
		if err != nil {
			return nil, err
		}
		if catalog.Name == "" {
			return nil, fmt.Errorf("catalog %s has no name", safeURL)
		}
		return catalog, nil
	}

	ctx, cancel := context.WithTimeout(ctx, catalogFetchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download catalog %s failed: %w", safeURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download catalog %s failed: HTTP %d", safeURL, resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return nil, err
	}

	catalog, err = ParseMarketplaceCatalog(data)
	if err != nil {
		return nil, err
	}
	if catalog.Name == "" {
		return nil, fmt.Errorf("catalog %s has no name", safeURL)
	}
	return catalog, nil
}

// touchMarketplace 刷新市场的 lastUpdated 与 pluginCount。
func (s *Store) touchMarketplace(id string, pluginCount int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	records := s.loadKnownMarketplacesLocked()
	for i := range records {
		if records[i].ID != id {
			continue
		}
		records[i].LastUpdated = time.Now().UTC().Format(time.RFC3339)
		records[i].PluginCount = pluginCount
		return s.saveKnownMarketplacesLocked(records)
	}
	return nil
}

// EnsureCatalogAvailable 确保指定市场有本地目录快照；没有就拉一次。
// 离线或网络失败时返回错误，调用方据此展示诊断而不是空白列表。
func (s *Store) EnsureCatalogAvailable(ctx context.Context, marketplaceID string) (*MarketplaceManifest, error) {
	if catalog, err := s.LoadMarketplaceCatalog(marketplaceID); err == nil {
		return catalog, nil
	}
	return s.RefreshCatalog(ctx, marketplaceID)
}

// catalogCachePath 返回目录快照路径（测试与诊断用）。
func catalogCachePath(baseDir, marketplaceID string) string {
	return filepath.Join(baseDir, "marketplaces", marketplaceID, "marketplace.json")
}

// CatalogFileExists 判断某市场目录快照是否已落盘。
func (s *Store) CatalogFileExists(marketplaceID string) bool {
	_, err := os.Stat(catalogCachePath(s.baseDir, marketplaceID))
	return err == nil
}
