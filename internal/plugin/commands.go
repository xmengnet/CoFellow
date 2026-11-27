package plugin

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 插件自定义斜杠命令（commands/*.md）的只读投影。
//
// 契约：
//   - 只读：命令来自插件安装目录，不在 CoFellow 侧维护任何副本；
//   - 命名：`/<plugin>:<command>`，避免与用户技能和内置命令重名；
//   - 模板：正文作为提示词，`$ARGUMENTS` 被用户输入的参数替换；
//   - 失败静默：单个 .md 解析失败只跳过该条命令。

// ProjectedCommand 是一个已投影的插件斜杠命令。
type ProjectedCommand struct {
	// Name 是不含前缀的命令名（来自文件名），如 "ralph-loop"。
	Name string
	// FullName 是 `/` 菜单里展示与匹配的完整命令名，如 "ralph-loop:ralph-loop"。
	FullName    string
	Description string
	// ArgumentHint 是参数提示（frontmatter argument-hint）。
	ArgumentHint string
	// Prompt 是正文模板；发送时用参数替换 $ARGUMENTS。
	Prompt string
	// PluginID 是来源插件（"<name>@<marketplace>"）。
	PluginID string
	// Path 是命令文件路径（诊断与「查看」用）。
	Path string
}

// LoadPluginCommands 读取所有已启用插件声明的 commands。
// 只有被投影进运行时的命令才会出现在 `/` 菜单，因此这里与 ProjectAll 共用
// 同一份启用态与 ZCode 强耦合门控。
func LoadPluginCommands(store *Store) []ProjectedCommand {
	return LoadPluginCommandsForWorkspace(store, "")
}

// LoadPluginCommandsForWorkspace 按项目级启停覆盖过滤插件命令。
// workspaceKey 为空时等价于用户视图。
func LoadPluginCommandsForWorkspace(store *Store, workspaceKey string) []ProjectedCommand {
	if store == nil {
		return nil
	}
	var out []ProjectedCommand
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
		out = append(out, loadCommandsFrom(item.ID, item.InstallPath, manifest.Commands)...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].FullName < out[j].FullName })
	return out
}

// loadCommandsFrom 展开清单声明的 commands 路径（目录或单文件）。
func loadCommandsFrom(pluginID, root string, declared []string) []ProjectedCommand {
	var out []ProjectedCommand
	for _, rel := range declared {
		path := filepath.Join(root, filepath.FromSlash(rel))
		stat, err := os.Stat(path)
		if err != nil {
			continue
		}
		if !stat.IsDir() {
			if strings.EqualFold(filepath.Ext(path), ".md") {
				if cmd, ok := parseCommandFile(pluginID, path); ok {
					out = append(out, cmd)
				}
			}
			continue
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
				continue
			}
			if cmd, ok := parseCommandFile(pluginID, filepath.Join(path, e.Name())); ok {
				out = append(out, cmd)
			}
		}
	}
	return out
}

// parseCommandFile 解析单个命令文件：YAML frontmatter（description / argument-hint）+ 正文模板。
func parseCommandFile(pluginID, path string) (ProjectedCommand, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ProjectedCommand{}, false
	}
	content := strings.ReplaceAll(string(data), "\r\n", "\n")
	content = strings.TrimPrefix(content, "\uFEFF")

	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	name = strings.TrimSpace(name)
	if name == "" {
		return ProjectedCommand{}, false
	}

	description, hint, body := splitCommandFrontmatter(content)
	// 命令名前缀用插件名而不是插件 ID：菜单里 "ralph-loop:help" 比
	// "ralph-loop@claude-plugins-official:help" 可读且不妨碍唯一性。
	pluginName := pluginID
	if idx := strings.IndexByte(pluginID, '@'); idx > 0 {
		pluginName = pluginID[:idx]
	}

	return ProjectedCommand{
		Name:         name,
		FullName:     pluginName + ":" + name,
		Description:  description,
		ArgumentHint: hint,
		Prompt:       body,
		PluginID:     pluginID,
		Path:         path,
	}, true
}

// splitCommandFrontmatter 剥离可选的 YAML frontmatter，取出 description / argument-hint。
//
// 只支持这两个键：命令文件里的 allowed-tools / hide-from-slash-command-tool 等
// 是 Claude 生态的扩展语义，CoFellow 不实现它们，读了也不用，宁可不解析。
func splitCommandFrontmatter(content string) (description, argumentHint, body string) {
	if !strings.HasPrefix(content, "---") {
		return "", "", strings.TrimSpace(content)
	}
	rest := content[3:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", "", strings.TrimSpace(content)
	}
	header := rest[:end]
	body = strings.TrimSpace(rest[end+4:])

	for _, line := range strings.Split(header, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "description":
			description = value
		case "argument-hint":
			argumentHint = value
		}
	}
	return description, argumentHint, body
}

// ExpandCommandPrompt 把命令模板展开成发给模型的提示词。
// 没有 $ARGUMENTS 占位符时，参数以一行「Arguments: …」附在正文后，
// 保证用户输入不丢失。
func ExpandCommandPrompt(cmd ProjectedCommand, args string) string {
	args = strings.TrimSpace(args)
	prompt := cmd.Prompt
	if strings.Contains(prompt, "$ARGUMENTS") {
		prompt = strings.ReplaceAll(prompt, "$ARGUMENTS", args)
	} else if args != "" {
		prompt = prompt + "\n\nArguments: " + args
	}
	if prompt == "" {
		prompt = "Run the plugin command " + cmd.FullName + "."
		if args != "" {
			prompt += "\n\nArguments: " + args
		}
	}
	return prompt
}
