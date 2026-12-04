package plugin

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 本文件把随二进制分发的官方插件导出成一个可托管的静态市场：
//
//	<outDir>/index.html                        市场首页（人看的）
//	<outDir>/plugins/marketplace.json          客户端拉取的目录
//	<outDir>/plugins/pkgs/<name>-<version>.zip 插件包（带 SHA256）
//
// 设计约束：
//   - 产物必须可复现：相同输入两次构建得到相同 zip 字节与相同 sha256，
//     否则每次发布都会制造一个「新版本」；
//   - 目录里的下载地址是绝对 URL（客户端不做相对路径解析），由 baseURL 拼出；
//   - 打包内容与二进制内嵌的一致（同一个 embed FS），避免「商店版本」与
//     「内置版本」代码不同步。

// CloudMarketplaceCatalogPath 是站点内市场目录的固定相对路径。
const CloudMarketplaceCatalogPath = "plugins/marketplace.json"

// CloudMarketplaceBaseURL 返回云端市场站点根地址。
//
// 它从 CloudMarketplaceURL 推导而不是各写一份：切换域名时只改一个常量，
// 目录地址与插件包下载地址不会不同步。
func CloudMarketplaceBaseURL() string {
	return strings.TrimSuffix(CloudMarketplaceURL, "/"+CloudMarketplaceCatalogPath)
}

// curatedCloudPlugins 是推荐进云端市场的常用第三方插件。
//
// 只收「纯 skills」条目：不依赖 ZCode 桌面宿主、UI 面板或账号服务，装进纯 Go 端
// 就能被 ProjectAll 投影。包仍由原发布者的 CDN 提供，这里只维护目录元数据，
// 不重新托管第三方产物。
//
// 品牌图标直接指向原发布者 CDN 上的 assets 目录（不是 plugins 目录）：
// 前者是长期稳定的素材地址，后者只在插件版本目录下，版本一升就 404。
const (
	githubIconURL   = "https://cdn-zcode.z.ai/zcode/official-plugin/assets/github/icon.png"
	gitlabIconURL   = "https://cdn-zcode.z.ai/zcode/official-plugin/assets/gitlab/icon.png"
	obsidianIconURL = "https://cdn-zcode.z.ai/zcode/official-plugin/assets/obsidian/icon.png"
)

var curatedCloudPlugins = []MarketplaceEntry{
	{
		Name:           "github",
		Version:        "0.1.4",
		DisplayName:    "GitHub",
		Category:       "developer-tools",
		Icon:           githubIconURL,
		Description:    "基于 GitHub CLI 的 GitHub 工作流，覆盖提交、Pull Request、Issue、Release、Actions、仓库与 Codespaces。",
		ComponentTypes: []string{"skill"},
		PublisherType:  "official",
		Tags: []string{"git", "pull-request", "issue", "release", "actions"},
		Source: &MarketplaceSource{
			Type:        SourceTypeURL,
			URL:         "https://cdn-zcode.z.ai/zcode/official-plugin/plugins/github/0.1.4/plugin.zip",
			SHA256:      "cf6b899331709398421b670e61f6cb2cb2aaefc31fae95330da66a9cfecdc8fe",
			ArchiveType: "zip",
		},
		Listing: &StoreListing{
			DisplayName:    "GitHub",
			Icon:           githubIconURL,
			Category:       "developer-tools",
			ComponentTypes: []string{"skill"},
			Homepage:       "https://cli.github.com",
			Repository:     "https://github.com/cli/cli",
			License:        "MIT",
		},
	},
	{
		Name:           "gitlab",
		Version:        "0.1.3",
		DisplayName:    "GitLab",
		Category:       "developer-tools",
		Icon:           gitlabIconURL,
		Description:    "基于官方 GitLab CLI 的 Merge Request、Issue、CI/CD、仓库、Release 与 API 工作流。",
		ComponentTypes: []string{"skill"},
		PublisherType:  "official",
		Source: &MarketplaceSource{
			Type:        SourceTypeURL,
			URL:         "https://cdn-zcode.z.ai/zcode/official-plugin/plugins/gitlab/0.1.3/plugin.zip",
			SHA256:      "398816e8782b1aa40b8f1f920805242c3a8688764c3073ef4576f0ae1d602c8a",
			ArchiveType: "zip",
		},
		Tags:    []string{"gitlab", "merge-request", "ci", "pipeline"},
		Listing: &StoreListing{
			DisplayName:    "GitLab",
			Icon:           gitlabIconURL,
			Category:       "developer-tools",
			ComponentTypes: []string{"skill"},
			Homepage:       "https://gitlab.com",
		},
	},
	{
		Name:           "obsidian",
		Version:        "0.1.2",
		DisplayName:    "Obsidian",
		Category:       "productivity",
		Icon:           obsidianIconURL,
		Description:    "Obsidian 创作技能：Markdown 笔记、Bases 视图、JSON Canvas、库操作、网页正文提取与 Mermaid/Excalidraw 图表。",
		ComponentTypes: []string{"skill"},
		PublisherType:  "official",
		Source: &MarketplaceSource{
			Type:        SourceTypeURL,
			URL:         "https://cdn-zcode.z.ai/zcode/official-plugin/plugins/obsidian/0.1.2/plugin.zip",
			SHA256:      "16ce018f2249ba4f6f4ff838dd964f0bfcdcd730118cca49242259e39eb60a3f",
			ArchiveType: "zip",
		},
		Tags:    []string{"notes", "markdown", "canvas", "knowledge-base"},
		Listing: &StoreListing{
			DisplayName:    "Obsidian",
			Icon:           obsidianIconURL,
			Category:       "productivity",
			ComponentTypes: []string{"skill"},
			Homepage:       "https://obsidian.md",
		},
	},
}

// cloudFeaturedPlugins 是商店「推荐」分组展示的插件名（顺序即展示顺序）。
var cloudFeaturedPlugins = []string{
	"cofellow-git", "cofellow-review", "cofellow-project-doctor",
	"cofellow-search", "github", "gitlab", "obsidian",
}

// pluginZipEpoch 是 zip 内所有条目的固定修改时间。
// zip 格式不接受 1970 之前的时间，且真实 mtime 会让产物不可复现。
var pluginZipEpoch = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// BuildOfficialMarketplace 导出官方插件市场到 outDir，返回目录清单。
//
// baseURL 是站点根地址（例如 https://cofellow.your-domain.example），用于生成插件包的
// 绝对下载地址；不带尾斜杠也可以。
func BuildOfficialMarketplace(outDir, baseURL string) (*MarketplaceManifest, error) {
	if strings.TrimSpace(outDir) == "" {
		return nil, fmt.Errorf("outDir 不能为空")
	}
	base, err := normalizeMarketplaceBaseURL(baseURL)
	if err != nil {
		return nil, err
	}

	pkgDir := filepath.Join(outDir, "plugins", "pkgs")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建输出目录失败: %w", err)
	}

	for _, def := range builtinPluginDefs {
		archiveName := fmt.Sprintf("%s-%s.zip", def.Name, def.Version)
		archivePath := filepath.Join(pkgDir, archiveName)
		if _, err := writeBuiltinArchive(archivePath, def); err != nil {
			return nil, fmt.Errorf("打包 %s 失败: %w", def.Name, err)
		}
	}

	// 内置图标随站点一起托管：目录里给客户端的是 builtin:<name>（二进制内嵌），
	// 但站点的访问者、以及把这份目录当成第三方源接入的其它客户端都读不到
	// 二进制，所以导出时改写成站点内的绝对 URL。
	iconDir := filepath.Join(outDir, "plugins", "icons")
	if err := os.MkdirAll(iconDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建图标目录失败: %w", err)
	}

	catalog, err := buildCloudCatalog(base)
	if err != nil {
		return nil, err
	}
	for i := range catalog.Plugins {
		name := BuiltinIconName(catalog.Plugins[i].Icon)
		if name == "" {
			continue
		}
		data, ok := BuiltinIconBytes(name)
		if !ok {
			return nil, fmt.Errorf("内置图标 %s 缺失", name)
		}
		if err := os.WriteFile(filepath.Join(iconDir, name+".png"), data, 0o644); err != nil {
			return nil, fmt.Errorf("写入内置图标 %s 失败: %w", name, err)
		}
		url := base + "/plugins/icons/" + name + ".png"
		catalog.Plugins[i].Icon = url
		if catalog.Plugins[i].Listing != nil {
			catalog.Plugins[i].Listing.Icon = url
		}
	}
	if err := writeMarketplaceCatalog(filepath.Join(outDir, "plugins", "marketplace.json"), catalog); err != nil {
		return nil, err
	}
	if err := writeMarketplaceIndex(filepath.Join(outDir, "index.html"), base, catalog); err != nil {
		return nil, err
	}
	// GitHub Pages 默认用 Jekyll 处理站点，下划线开头的路径会被忽略；
	// 市场里没有这类路径，但保留 .nojekyll 可以少一层构建与转义。
	if err := os.WriteFile(filepath.Join(outDir, ".nojekyll"), nil, 0o644); err != nil {
		return nil, fmt.Errorf("写入 .nojekyll 失败: %w", err)
	}
	return catalog, nil
}

// buildCloudCatalog 组装云端市场目录：内置插件 + 推荐的第三方插件。
//
// 内置插件的下载地址与 SHA256 由确定性打包实时算出，因此「运行时本地种子」
// 与「CI 发布的站点」在同一版本下逐字节一致；第三方条目直接沿用原发布者
// 的 CDN 地址与哈希。
func buildCloudCatalog(base string) (*MarketplaceManifest, error) {
	entries := make([]MarketplaceEntry, 0, len(builtinPluginDefs)+len(curatedCloudPlugins))
	for _, def := range builtinPluginDefs {
		manifest, err := loadBuiltinManifest(def)
		if err != nil {
			return nil, err
		}
		if manifest.Name != def.Name {
			return nil, fmt.Errorf("内置插件 %s 的清单 name=%q 与登记不一致", def.Name, manifest.Name)
		}
		if manifest.Version != def.Version {
			return nil, fmt.Errorf("内置插件 %s 的清单版本 %q 与登记版本 %q 不一致",
				def.Name, manifest.Version, def.Version)
		}

		archiveName := fmt.Sprintf("%s-%s.zip", def.Name, def.Version)
		_, digest, err := builtinArchiveBytes(def)
		if err != nil {
			return nil, fmt.Errorf("打包 %s 失败: %w", def.Name, err)
		}
		icon := BuiltinIconRef(def.Name)
		entries = append(entries, MarketplaceEntry{
			Name:           def.Name,
			Version:        def.Version,
			Description:    manifest.Description,
			DisplayName:    def.DisplayName,
			Category:       def.Category,
			Icon:           icon,
			ComponentTypes: def.Components,
			Tags:           append([]string(nil), def.Tags...),
			PublisherType:  "official",
			Source: &MarketplaceSource{
				Type:        SourceTypeURL,
				URL:         base + "/plugins/pkgs/" + archiveName,
				SHA256:      digest,
				ArchiveType: "zip",
			},
			Listing: &StoreListing{
				DisplayName:    def.DisplayName,
				Icon:           icon,
				Category:       def.Category,
				ComponentTypes: def.Components,
			},
		})
	}
	entries = append(entries, curatedCloudPlugins...)

	return &MarketplaceManifest{
		Name:        "cofellow-official",
		Description: "CoFellow 官方插件市场（云端，随插件独立更新）",
		Featured:    append([]string(nil), cloudFeaturedPlugins...),
		Plugins:     entries,
	}, nil
}

// SeedCloudCatalog 在本地还没有云端目录快照时写入一份种子目录。
//
// 首次启动/离线时商店也能看到官方插件与推荐条目；一旦用户或自动刷新拉到
// 远端目录，就以远端为准，不再用种子覆盖。
func (s *Store) SeedCloudCatalog() error {
	if catalog, err := s.LoadMarketplaceCatalog(CloudMarketplaceID); err == nil && catalog != nil {
		return nil
	}
	catalog, err := buildCloudCatalog(CloudMarketplaceBaseURL())
	if err != nil {
		return err
	}
	return s.SaveMarketplaceCatalog(CloudMarketplaceID, catalog)
}

// loadBuiltinManifest 读取内嵌插件清单。
//
// 只用清单里的 name/version/description；剩余字段留给安装后的解析器，
// 这里不为打包引入第二套清单语义。
func loadBuiltinManifest(def builtinPluginDef) (*Manifest, error) {
	sub, err := fs.Sub(builtinPluginFS, def.SourceDir)
	if err != nil {
		return nil, fmt.Errorf("读取内置插件 %s 失败: %w", def.Name, err)
	}
	data, err := fs.ReadFile(sub, ManifestPathCoFellow)
	if err != nil {
		return nil, fmt.Errorf("内置插件 %s 缺少 %s: %w", def.Name, ManifestPathCoFellow, err)
	}
	var raw rawManifest
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("解析内置插件 %s 清单失败: %w", def.Name, err)
	}
	version := strings.TrimSpace(raw.Version)
	if version == "" {
		version = DefaultVersion
	}
	return &Manifest{
		Name:        strings.TrimSpace(raw.Name),
		Version:     version,
		Description: raw.Description,
	}, nil
}

// builtinArchiveBytes 把一个内置插件目录打成确定性 zip，返回字节与 SHA256。
//
// 打包与哈希共用同一份字节：运行时本地种子和 CI 发布的站点因此不会出现
// 「内容相同、哈希不同」的偏差。
func builtinArchiveBytes(def builtinPluginDef) ([]byte, string, error) {
	sub, err := fs.Sub(builtinPluginFS, def.SourceDir)
	if err != nil {
		return nil, "", err
	}

	paths := make([]string, 0, 16)
	err = fs.WalkDir(sub, ".", func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		paths = append(paths, p)
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	// 固定顺序：WalkDir 本身有序，但显式排序让意图不依赖实现细节。
	sort.Strings(paths)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, p := range paths {
		data, readErr := fs.ReadFile(sub, p)
		if readErr != nil {
			return nil, "", readErr
		}
		header := &zip.FileHeader{
			Name:     path.Clean(p),
			Method:   zip.Deflate,
			Modified: pluginZipEpoch,
		}
		header.SetMode(0o644)
		writer, createErr := zw.CreateHeader(header)
		if createErr != nil {
			return nil, "", createErr
		}
		if _, writeErr := writer.Write(data); writeErr != nil {
			return nil, "", writeErr
		}
	}
	if err := zw.Close(); err != nil {
		return nil, "", err
	}

	data := buf.Bytes()
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:]), nil
}

// writeBuiltinArchive 把确定性 zip 落盘，返回文件 SHA256。
func writeBuiltinArchive(dest string, def builtinPluginDef) (string, error) {
	data, digest, err := builtinArchiveBytes(def)
	if err != nil {
		return "", err
	}
	tmp := dest + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return digest, nil
}

func normalizeMarketplaceBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSuffix(strings.TrimSpace(raw), "/")
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("baseURL 必须是完整地址（例如 https://cofellow.your-domain.example）: %q", raw)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("baseURL 只支持 http/https: %q", raw)
	}
	return trimmed, nil
}

func writeMarketplaceCatalog(dest string, catalog *MarketplaceManifest) error {
	data, err := json.MarshalIndent(catalog, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化市场目录失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o644)
}

// marketplaceIndexData 是首页模板的数据。
type marketplaceIndexData struct {
	BaseURL  string
	Catalog  string
	Plugins  []marketplaceIndexPlugin
	PageName string
}

type marketplaceIndexPlugin struct {
	Name        string
	DisplayName string
	Version     string
	Description string
	Download    string
}

func writeMarketplaceIndex(dest, baseURL string, catalog *MarketplaceManifest) error {
	data := marketplaceIndexData{
		BaseURL:  baseURL,
		Catalog:  baseURL + "/" + CloudMarketplaceCatalogPath,
		PageName: "CoFellow 插件市场",
	}
	for _, entry := range catalog.Plugins {
		download := ""
		if entry.Source != nil {
			download = entry.Source.URL
		}
		data.Plugins = append(data.Plugins, marketplaceIndexPlugin{
			Name:        entry.Name,
			DisplayName: entry.DisplayName,
			Version:     entry.Version,
			Description: entry.Description,
			Download:    download,
		})
	}

	file, err := os.Create(dest)
	if err != nil {
		return fmt.Errorf("创建市场首页失败: %w", err)
	}
	defer file.Close()
	if err := marketplaceIndexTemplate.Execute(file, data); err != nil {
		return fmt.Errorf("渲染市场首页失败: %w", err)
	}
	return nil
}

var marketplaceIndexTemplate = template.Must(template.New("marketplace-index").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.PageName}}</title>
<style>
  :root { color-scheme: light dark; }
  body { margin: 0; padding: 48px 20px; font: 15px/1.6 -apple-system, "Segoe UI", "PingFang SC", sans-serif; }
  main { max-width: 760px; margin: 0 auto; }
  h1 { font-size: 28px; margin: 0 0 8px; }
  p.lead { margin: 0 0 28px; opacity: .72; }
  code { padding: 2px 6px; border-radius: 6px; background: rgba(127,127,127,.16); word-break: break-all; }
  ul { list-style: none; padding: 0; display: grid; gap: 12px; }
  li { border: 1px solid rgba(127,127,127,.28); border-radius: 12px; padding: 14px 16px; }
  .name { font-weight: 600; }
  .version { opacity: .6; font-size: 13px; margin-left: 8px; }
  .desc { margin: 6px 0 10px; opacity: .78; font-size: 14px; }
  a { color: inherit; }
</style>
</head>
<body>
<main>
  <h1>{{.PageName}}</h1>
  <p class="lead">在 CoFellow 中打开「商店 → 添加 → 添加插件市场」，填入下面的地址：<br>
  <code>{{.Catalog}}</code></p>
  <ul>
  {{- range .Plugins}}
    <li>
      <div><span class="name">{{if .DisplayName}}{{.DisplayName}}{{else}}{{.Name}}{{end}}</span><span class="version">v{{.Version}}</span></div>
      <div class="desc">{{.Description}}</div>
      {{if .Download}}<a href="{{.Download}}">下载插件包</a>{{end}}
    </li>
  {{- end}}
  </ul>
</main>
</body>
</html>
`))
