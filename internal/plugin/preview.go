package plugin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/skills"
)

// 未安装插件的能力预览。
//
// 目录条目只携带粗粒度的 `componentTypes`（skill/mcp/command/hook/ui），
// 具体有哪些技能、哪些 MCP server 写在插件包内的 manifest 里。
// 原版在详情页按需下载 zip 到临时目录、解析 manifest、列组件，然后清理；
// 这里沿用同一语义，但做了缓存与并发收敛：
//
//   - 成功结果按 (marketplace, name, version) 缓存在内存，进程内不重复下载；
//   - 同一插件的并发请求共享一次下载；
//   - 失败不缓存（网络恢复/稍后重试应能成功）。
//
// 注意：这**不是安装**。下载物落在临时目录，解析完立即删除，
// 不写 installed_plugins.json、不投影 skills/MCP。

// PreviewResult 是一次能力预览的结果。
type PreviewResult struct {
	Manifest *Manifest
	// Commands 是清单声明的斜杠命令名（已从目录/文件路径展开成命令名）。
	Commands []string
	// Skills 是清单声明的每个技能的已解析摘要。
	//
	// 为什么在预览阶段就把 SKILL.md 读掉：预览用的是临时解包目录，
	// 函数返回后即被删除，UI 没有机会再去读文件。这里把 name/description
	// 一次性提取出来，随结果一起交给 UI。
	Skills []PreviewSkill
	// Err 非空表示预览失败（下载失败、包内无清单等），调用方据此展示原因。
	Err error
}

const previewDownloadTimeout = 60 * time.Second

var (
	previewMu      sync.Mutex
	previewCache   = map[string]*PreviewResult{}
	previewPending = map[string]chan struct{}{}
)

// previewKey 由市场、插件名与版本组成：版本变化即视为不同插件（缓存失效）。
func previewKey(marketplace string, entry MarketplaceEntry) string {
	version := strings.TrimSpace(entry.Version)
	if version == "" {
		version = "latest"
	}
	return marketplace + "/" + entry.Name + "@" + version
}

// PreviewEntryManifest 返回未安装条目的 manifest 预览，必要时下载插件包。
//
// 已有本地缓存目录（cachePath）时直接读，不联网。
func PreviewEntryManifest(ctx context.Context, marketplace string, entry MarketplaceEntry) PreviewResult {
	// 1) 本地已有目录：直接读，零成本。
	if dir := localEntryDir(entry); dir != "" {
		if m, err := LoadManifestFromDir(dir); err == nil {
			return PreviewResult{
				Manifest: m,
				Skills:   collectSkills(dir, m.Skills),
				Commands: collectCommands(dir, m.Commands),
			}
		}
	}

	key := previewKey(marketplace, entry)

	previewMu.Lock()
	if cached, ok := previewCache[key]; ok {
		previewMu.Unlock()
		return *cached
	}
	if wait, running := previewPending[key]; running {
		previewMu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return PreviewResult{Err: ctx.Err()}
		}
		previewMu.Lock()
		cached, ok := previewCache[key]
		previewMu.Unlock()
		if ok {
			return *cached
		}
		return PreviewResult{Err: fmt.Errorf("preview did not complete")}
	}
	wait := make(chan struct{})
	previewPending[key] = wait
	previewMu.Unlock()

	result := downloadAndReadManifest(ctx, marketplace, entry)

	previewMu.Lock()
	// 失败不缓存，允许稍后重试。
	if result.Err == nil {
		previewCache[key] = &result
	}
	delete(previewPending, key)
	close(wait)
	previewMu.Unlock()

	return result
}

// localEntryDir 返回条目已经落在本地的目录（内置 cachePath 或已安装记录）。
func localEntryDir(entry MarketplaceEntry) string {
	if p := strings.TrimSpace(entry.CachePath); p != "" {
		if stat, err := os.Stat(p); err == nil && stat.IsDir() {
			return p
		}
	}
	return ""
}

// downloadAndReadManifest 下载 zip → 解包到临时目录 → 读清单 → 清理。
//
// 临时目录在函数返回前删除，不在磁盘上留任何插件内容。
func downloadAndReadManifest(ctx context.Context, marketplace string, entry MarketplaceEntry) PreviewResult {
	if entry.Source == nil || strings.TrimSpace(entry.Source.URL) == "" {
		return PreviewResult{Err: fmt.Errorf("该插件没有可下载的来源（%s）", entry.Name)}
	}
	if kind := strings.ToLower(strings.TrimSpace(string(entry.Source.ArchiveType))); kind != "" && kind != "zip" {
		return PreviewResult{Err: fmt.Errorf("暂不支持预览 %s 类型的来源", kind)}
	}

	dlCtx, cancel := context.WithTimeout(ctx, previewDownloadTimeout)
	defer cancel()

	downloader := NewDownloader(previewDownloadTimeout)
	zipPath, err := downloader.DownloadToTemp(dlCtx, entry.Source.URL, entry.Source.SHA256)
	if err != nil {
		return PreviewResult{Err: fmt.Errorf("下载插件包失败: %w", err)}
	}
	defer os.Remove(zipPath)

	tmpDir, err := os.MkdirTemp("", "cofellow-plugin-preview-*")
	if err != nil {
		return PreviewResult{Err: fmt.Errorf("创建临时目录失败: %w", err)}
	}
	defer os.RemoveAll(tmpDir)

	if err := Unzip(zipPath, tmpDir); err != nil {
		return PreviewResult{Err: fmt.Errorf("解包插件失败: %w", err)}
	}

	root, err := locateManifestRoot(tmpDir, entry.Source.Path)
	if err != nil {
		return PreviewResult{Err: err}
	}
	manifest, err := LoadManifestFromDir(root)
	if err != nil {
		return PreviewResult{Err: fmt.Errorf("插件包内没有可识别的清单: %w", err)}
	}
	return PreviewResult{
		Manifest: manifest,
		Skills:   collectSkills(root, manifest.Skills),
		Commands: collectCommands(root, manifest.Commands),
	}
}

// PreviewSkill 是预览阶段解析出来的单个技能摘要。
type PreviewSkill struct {
	Name        string
	Description string
	// Path 是清单里的原始相对路径（找不到 SKILL.md 时用于展示）。
	Path string
}

// collectSkills 遍历清单声明的 skills 路径，读取每个 SKILL.md 的 name/description。
//
// skills 既可能是「单个技能目录」（含 SKILL.md），也可能是「技能集合目录」
// （子目录各自含 SKILL.md）。两种都支持；都没有 SKILL.md 时退回原始路径，
// 保证 UI 至少能显示声明了什么。
func collectSkills(root string, declared []string) []PreviewSkill {
	var out []PreviewSkill
	for _, rel := range declared {
		dir := filepath.Join(root, filepath.FromSlash(rel))
		if sk, err := parseSkillDir(dir); err == nil {
			out = append(out, PreviewSkill{Name: sk.Name, Description: sk.Description})
			continue
		}
		// 集合目录：逐个读子技能。
		entries, err := os.ReadDir(dir)
		if err != nil {
			out = append(out, PreviewSkill{Path: rel})
			continue
		}
		added := false
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			sub := filepath.Join(dir, e.Name())
			if sk, parseErr := parseSkillDir(sub); parseErr == nil {
				out = append(out, PreviewSkill{Name: sk.Name, Description: sk.Description})
				added = true
			}
		}
		if !added {
			out = append(out, PreviewSkill{Path: rel})
		}
	}
	return out
}

// collectCommands 把清单里的 commands 路径展开成命令名。
//
// commands 的声明形态与 skills 相同：既可能是一个目录（内含 *.md），
// 也可能是单个 .md 文件。原版展示的是命令名（文件名去扩展名），
// 直接显示 `payload/commands` 对用户没有意义。
func collectCommands(root string, declared []string) []string {
	var out []string
	for _, rel := range declared {
		path := filepath.Join(root, filepath.FromSlash(rel))
		stat, err := os.Stat(path)
		if err != nil {
			out = append(out, commandDisplayName(rel))
			continue
		}
		if !stat.IsDir() {
			out = append(out, commandDisplayName(rel))
			continue
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			out = append(out, commandDisplayName(rel))
			continue
		}
		added := false
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
				continue
			}
			out = append(out, commandDisplayName(e.Name()))
			added = true
		}
		if !added {
			out = append(out, commandDisplayName(rel))
		}
	}
	return out
}

// commandDisplayName 从路径取出命令名：`payload/commands/mimosa-scan.md` → `mimosa-scan`。
func commandDisplayName(rel string) string {
	base := filepath.Base(strings.TrimSpace(rel))
	base = strings.TrimSuffix(base, filepath.Ext(base))
	if base == "" || base == "." || base == "/" {
		return strings.TrimSpace(rel)
	}
	return base
}

// parseSkillDir 读取目录下的 SKILL.md（技能目录直接含它，集合目录的子目录才含）。
func parseSkillDir(dir string) (*skills.Skill, error) {
	return skills.ParseSkillFile(filepath.Join(dir, "SKILL.md"))
}

// locateManifestRoot 找到解包目录里真正含清单的那一层。
//
// CDN 的 zip 通常只有一个顶层目录（如 `mimosa/`），source.path 也会指向它；
// 但不同源的形态不一致，这里按「先试 source.path，再试单子目录，最后用根」收敛。
func locateManifestRoot(extractDir, sourcePath string) (string, error) {
	if sub := strings.TrimSpace(sourcePath); sub != "" {
		candidate := filepath.Join(extractDir, filepath.FromSlash(sub))
		if hasManifestAt(candidate) {
			return candidate, nil
		}
	}
	if hasManifestAt(extractDir) {
		return extractDir, nil
	}

	entries, err := os.ReadDir(extractDir)
	if err != nil {
		return "", fmt.Errorf("读取解包目录失败: %w", err)
	}
	// 只有一个顶层子目录时直接进去（最常见形态）。
	if len(entries) == 1 && entries[0].IsDir() {
		candidate := filepath.Join(extractDir, entries[0].Name())
		if hasManifestAt(candidate) {
			return candidate, nil
		}
	}
	// 兜底：逐层找第一个含清单的目录，避免多顶层 zip 直接放弃。
	var found string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		candidate := filepath.Join(extractDir, e.Name())
		if hasManifestAt(candidate) {
			found = candidate
			break
		}
	}
	if found != "" {
		return found, nil
	}
	return "", fmt.Errorf("插件包内没有找到含清单的目录")
}

// hasManifestAt 判断目录是否含任一受支持的清单文件。
func hasManifestAt(dir string) bool {
	stat, err := os.Stat(dir)
	if err != nil || stat.IsDir() == false {
		return false
	}
	for _, name := range []string{
		ManifestPathCoFellow, ManifestPathZCode, ManifestPathClaude, ManifestPathCodex, ManifestPathRoot,
	} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name))); err == nil {
			return true
		}
	}
	// 只有 .mcp.json 的插件也算可预览（至少能列出 MCP 服务）。
	for _, name := range []string{".mcp.json", "mcp.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}
