package plugin

import (
	"embed"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// BuiltinMarketplaceID 是随二进制分发的 CoFellow 官方市场。
//
// 市场 ID 固定为 cofellow-builtin 而不是另起新名字：内置插件的运行时 ID 一直
// 是 "<name>@cofellow-builtin"（见 EffectivePlugins），用户可能已经存过启停
// 记录；沿用同一个 ID，商店条目与历史启用态才指向同一个插件。
const BuiltinMarketplaceID = "cofellow-builtin"

// 本文件把随二进制分发的「内置插件」解包到 Store 目录并登记到 EffectivePlugins。
//
// 为什么用插件而不是单独塞技能目录：原版 ZCode 把「使用指南」做成只含纯 skills
// 的插件；CoFellow 沿用同一模型——插件是安装/启停单位，技能是插件的能力组件。
// 这样设置页的「内置」组、技能页的插件分组与启停语义完全一致。

//go:embed all:builtin/cofellow-guide all:builtin/cofellow-git all:builtin/cofellow-review all:builtin/cofellow-project-doctor all:builtin/cofellow-search all:builtin/cofellow-plugin-creator all:builtin/cofellow-skill-creator
var builtinPluginFS embed.FS

type builtinPluginDef struct {
	Name      string
	Version   string
	SourceDir string
	// DisplayName / Category / Components 是市场条目的展示元数据。
	// 它们不属于插件清单（插件本身不知道自己被摆在商店哪一栏），
	// 因此放在这里随二进制一起维护。
	DisplayName string
	Category    string
	Components  []string
	// Tags 是商店搜索/展示用的关键词：用户常按「能干什么」找插件，
	// 名称与描述里未必出现那个词（例如用「提交」找不到 Git 插件）。
	Tags []string
}

// builtinPluginDefs 是随二进制分发的内置插件清单。
//
// 新增内置插件时：把源文件放到 internal/plugin/builtin/<name>/，
// 在 plugin.json 里写 name/version，并在这里登记（版本号必须与 manifest 一致）。
var builtinPluginDefs = []builtinPluginDef{
	{Name: "cofellow-guide", Version: "0.1.0", SourceDir: "builtin/cofellow-guide",
		DisplayName: "CoFellow 使用指南", Category: "utilities", Components: []string{"skill"},
		Tags: []string{"docs", "guide", "diagnostics", "mcp", "hooks"}},
	{Name: "cofellow-git", Version: "0.1.1", SourceDir: "builtin/cofellow-git",
		DisplayName: "CoFellow Git 工作流", Category: "developer-tools", Components: []string{"skill"},
		Tags: []string{"git", "commit", "branch", "worktree", "rollback"}},
	{Name: "cofellow-review", Version: "0.1.1", SourceDir: "builtin/cofellow-review",
		DisplayName: "CoFellow 代码审查", Category: "developer-tools", Components: []string{"skill"},
		Tags: []string{"review", "code-quality", "concurrency", "tests"}},
	{Name: "cofellow-project-doctor", Version: "0.1.1", SourceDir: "builtin/cofellow-project-doctor",
		DisplayName: "CoFellow 项目体检", Category: "developer-tools", Components: []string{"skill"},
		Tags: []string{"health-check", "build", "tests", "toolchain"}},
	{Name: "cofellow-search", Version: "0.1.0", SourceDir: "builtin/cofellow-search",
		DisplayName: "CoFellow 联网搜索", Category: "utilities", Components: []string{"skill"},
		Tags: []string{"search", "web", "news", "docs"}},
	{Name: "cofellow-plugin-creator", Version: "0.1.0", SourceDir: "builtin/cofellow-plugin-creator",
		DisplayName: "CoFellow 插件生成器", Category: "developer-tools", Components: []string{"skill"},
		Tags: []string{"plugin", "scaffold", "marketplace"}},
	{Name: "cofellow-skill-creator", Version: "0.1.0", SourceDir: "builtin/cofellow-skill-creator",
		DisplayName: "CoFellow 技能生成器", Category: "developer-tools", Components: []string{"skill"},
		Tags: []string{"skill", "workflow", "prompt"}},
}

// BuiltinPlugin 是已解包的内置插件。
type BuiltinPlugin struct {
	Name    string
	Version string
	Dir     string
}

var (
	builtinMu    sync.Mutex
	builtinReady = map[string]bool{}
)

// builtinPlugins 返回当前 Store 可用的内置插件（首次调用时解包）。
//
// 解包目录放在 Store 的 baseDir 下而不是 AppHome：测试用临时 Store 时
// 不会污染真实 ~/.cofellow，多个 Store 也互不影响。
func (s *Store) builtinPlugins() []BuiltinPlugin {
	if s == nil || s.baseDir == "" {
		return nil
	}
	destRoot := filepath.Join(s.baseDir, "builtin")

	builtinMu.Lock()
	defer builtinMu.Unlock()
	if !builtinReady[destRoot] {
		if err := extractBuiltinPlugins(destRoot); err != nil {
			return nil
		}
		builtinReady[destRoot] = true
	}

	out := make([]BuiltinPlugin, 0, len(builtinPluginDefs))
	for _, def := range builtinPluginDefs {
		out = append(out, BuiltinPlugin{
			Name:    def.Name,
			Version: def.Version,
			Dir:     filepath.Join(destRoot, def.Name, def.Version),
		})
	}
	return out
}

func extractBuiltinPlugins(destRoot string) error {
	for _, def := range builtinPluginDefs {
		dest := filepath.Join(destRoot, def.Name, def.Version)

		// 每个进程首次使用时整体重建：内置技能会随二进制更新，
		// 用版本号做“已解包”标记会在改了内容但没升版本时读到旧文件。
		_ = os.RemoveAll(filepath.Join(destRoot, def.Name))
		if err := os.MkdirAll(dest, 0o755); err != nil {
			return err
		}

		sub, err := fs.Sub(builtinPluginFS, def.SourceDir)
		if err != nil {
			return err
		}
		err = fs.WalkDir(sub, ".", func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			target := filepath.Join(dest, filepath.FromSlash(path))
			if entry.IsDir() {
				return os.MkdirAll(target, 0o755)
			}
			data, err := fs.ReadFile(sub, path)
			if err != nil {
				return err
			}
			return os.WriteFile(target, data, 0o644)
		})
		if err != nil {
			return err
		}
	}
	// 市场目录与插件一起落盘：它是内置插件的「货架」，
	// 商店刷新（directory 源）直接读这份文件，不需要联网。
	return writeBuiltinMarketplace(destRoot)
}

// buildBuiltinMarketplace 生成 CoFellow 官方市场目录。
//
// 条目用 filesystem + cachePath 指向解包后的绝对路径，与 ZCode 目录里
// 内置插件的形态一致：安装/启停/投影都走已有的 EffectivePlugins 链路。
func buildBuiltinMarketplace(destRoot string) *MarketplaceManifest {
	entries := make([]MarketplaceEntry, 0, len(builtinPluginDefs))
	for _, def := range builtinPluginDefs {
		dir := filepath.Join(destRoot, def.Name, def.Version)
		description := ""
		if manifest, err := LoadManifestFromDir(dir); err == nil && manifest != nil {
			description = manifest.Description
		}
		// 图标是商店展示元数据（和 displayName/category 同类），不属于插件能力，
		// 因此内嵌在二进制里而不是塞进插件包：往包里加文件会改变 zip 的
		// SHA256 却不动版本号，已安装用户既拿不到「有更新」，又与目录登记的
		// 哈希不一致。
		icon := BuiltinIconRef(def.Name)
		entries = append(entries, MarketplaceEntry{
			Name:           def.Name,
			Version:        def.Version,
			Description:    description,
			DisplayName:    def.DisplayName,
			Category:       def.Category,
			Icon:           icon,
			ComponentTypes: def.Components,
			Tags:           append([]string(nil), def.Tags...),
			CachePath:      dir,
			Source:         &MarketplaceSource{Type: SourceTypeFile},
			PublisherType:  "official",
			Listing: &StoreListing{
				DisplayName:    def.DisplayName,
				Icon:           icon,
				Category:       def.Category,
				ComponentTypes: def.Components,
			},
		})
	}
	return &MarketplaceManifest{
		Name:        BuiltinMarketplaceID,
		Description: "随 CoFellow 分发、开箱即用的官方插件",
		Plugins:     entries,
	}
}

func writeBuiltinMarketplace(destRoot string) error {
	data, err := json.MarshalIndent(buildBuiltinMarketplace(destRoot), "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(filepath.Join(destRoot, "marketplace.json"), data)
}
