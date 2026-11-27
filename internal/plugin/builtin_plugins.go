package plugin

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// 本文件把随二进制分发的「内置插件」解包到 Store 目录并登记到 EffectivePlugins。
//
// 为什么用插件而不是单独塞技能目录：原版 ZCode 把「使用指南」做成只含纯 skills
// 的插件；CoFellow 沿用同一模型——插件是安装/启停单位，技能是插件的能力组件。
// 这样设置页的「内置」组、技能页的插件分组与启停语义完全一致。

//go:embed all:builtin/cofellow-guide all:builtin/cofellow-search all:builtin/cofellow-plugin-creator all:builtin/cofellow-skill-creator
var builtinPluginFS embed.FS

type builtinPluginDef struct {
	Name      string
	Version   string
	SourceDir string
}

// builtinPluginDefs 是随二进制分发的内置插件清单。
//
// 新增内置插件时：把源文件放到 internal/plugin/builtin/<name>/，
// 在 plugin.json 里写 name/version，并在这里登记（版本号必须与 manifest 一致）。
var builtinPluginDefs = []builtinPluginDef{
	{Name: "cofellow-guide", Version: "0.1.0", SourceDir: "builtin/cofellow-guide"},
	{Name: "cofellow-search", Version: "0.1.0", SourceDir: "builtin/cofellow-search"},
	{Name: "cofellow-plugin-creator", Version: "0.1.0", SourceDir: "builtin/cofellow-plugin-creator"},
	{Name: "cofellow-skill-creator", Version: "0.1.0", SourceDir: "builtin/cofellow-skill-creator"},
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
	return nil
}
