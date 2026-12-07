package command

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// 自定义斜杠命令（commands/*.md）的发现与解析。
//
// 与原版 ZCode 的 command-center-custom 对齐：文件名（去掉 .md）即命令名，
// YAML frontmatter 提供 description 与 argument-hint，正文作为提示词模板，
// 发送时用 `$ARGUMENTS` 替换用户参数（没有占位符就附在正文后）。
//
// 与插件命令的区别：
//   - 自定义命令属于用户/工作区，名字不加前缀，可以直接 /review；
//   - 插件命令必然带 `<plugin>:` 前缀，两者不会重名。
//
// 优先级与原版一致：项目级 > 用户级；同名时高优先级的定义胜出。
// 内置目录里的名字是保留字，自定义命令不得覆盖（避免把 /new 变成提示词）。

// Custom 是一条从磁盘发现的自定义命令。
type Custom struct {
	Name         string
	Description  string
	ArgumentHint string
	// Prompt 是正文模板；`$ARGUMENTS` 为占位符。
	Prompt string
	// Path 是命令文件路径（诊断与「查看」用）。
	Path string
	// Source 是加载来源（project / user），由发现方标注。
	Source string
}

// 自定义命令来源标签，供 UI 分组与诊断使用。
const (
	SourceProject = "project"
	SourceUser    = "user"
)

// 自定义命令的目录名，与技能目录（skills/）并列。
const commandsDirName = "commands"

// CustomDirs 返回按优先级排列的自定义命令目录：项目级在前，用户级在后。
//
// executionDir 是当前执行目录，projectRoot 是项目主目录（worktree 与源仓库
// 不同时两者不同）。appHome 是 ~/.cofellow。
func CustomDirs(executionDir, projectRoot, appHome string) []SourceDir {
	executionDir = strings.TrimSpace(executionDir)
	projectRoot = strings.TrimSpace(projectRoot)
	if projectRoot == "" {
		projectRoot = executionDir
	}

	seen := make(map[string]bool, 3)
	var out []SourceDir
	add := func(dir, source string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			abs = dir
		}
		key := filepath.Clean(abs)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, SourceDir{Path: key, Source: source})
	}

	// 项目级优先：执行目录（可能是 worktree）先于项目主目录。
	if executionDir != "" {
		add(filepath.Join(executionDir, ".cofellow", commandsDirName), SourceProject)
	}
	if projectRoot != "" && filepath.Clean(projectRoot) != filepath.Clean(executionDir) {
		add(filepath.Join(projectRoot, ".cofellow", commandsDirName), SourceProject)
	}
	if appHome != "" {
		add(filepath.Join(appHome, commandsDirName), SourceUser)
	}
	return out
}

// SourceDir 是一个待扫描的自定义命令目录及其来源标签。
type SourceDir struct {
	Path   string
	Source string
}

// LoadCustom 扫描给定目录，返回去重后的自定义命令，按名字排序。
//
// 同名时先扫到的胜出（CustomDirs 已把项目级排在用户级之前）。
// 单个文件解析失败只跳过该条，不影响其余命令——磁盘上的半成品文件
// 不应该让整个 `/` 菜单消失。
func LoadCustom(dirs []SourceDir) []Custom {
	byName := make(map[string]Custom)
	for _, dir := range dirs {
		for _, cmd := range loadFromDir(dir) {
			if _, exists := byName[cmd.Name]; exists {
				continue
			}
			byName[cmd.Name] = cmd
		}
	}
	out := make([]Custom, 0, len(byName))
	for _, cmd := range byName {
		out = append(out, cmd)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func loadFromDir(dir SourceDir) []Custom {
	entries, err := os.ReadDir(dir.Path)
	if err != nil {
		return nil
	}
	var out []Custom
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".md") {
			continue
		}
		cmd, ok := parseCustomFile(filepath.Join(dir.Path, e.Name()), dir.Source)
		if !ok {
			continue
		}
		if _, builtin := Lookup(cmd.Name); builtin {
			// 内置命令是保留字：自定义文件占用 /new 之类的名字会让
			// 本地动作被当成提示词，静默改变产品语义，直接忽略。
			continue
		}
		out = append(out, cmd)
	}
	return out
}

// customFrontmatter 是自定义命令支持的前缀字段。
//
// 只认这两个键。allowed-tools / model / skills 等是其他工具生态的扩展语义，
// CoFellow 没有对应的执行语义，读了也不用（与插件命令保持一致）。
type customFrontmatter struct {
	Description  string `yaml:"description"`
	ArgumentHint string `yaml:"argument-hint"`
}

// parseCustomFile 解析单个命令文件：YAML frontmatter + 正文模板。
func parseCustomFile(path, source string) (Custom, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Custom{}, false
	}
	content := strings.ReplaceAll(string(data), "\r\n", "\n")
	content = strings.TrimPrefix(content, "\uFEFF")

	name := strings.TrimSpace(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	if name == "" {
		return Custom{}, false
	}

	fm, body := splitCustomFrontmatter(content)
	description := strings.TrimSpace(fm.Description)
	if description == "" {
		// 与技能一致：没有 description 时取正文第一行非空文本，
		// 保证补全列表里不会出现一条空说明。
		description = firstNonEmptyLine(body)
	}
	return Custom{
		Name:         name,
		Description:  description,
		ArgumentHint: strings.TrimSpace(fm.ArgumentHint),
		Prompt:       body,
		Path:         path,
		Source:       source,
	}, true
}

// splitCustomFrontmatter 剥离可选的 YAML frontmatter。
//
// 解析失败时把整份内容当作正文：一个 YAML 语法错误不该让命令凭空消失，
// 用户在 `/` 菜单里看得到、点得动，才知道要去修文件。
func splitCustomFrontmatter(content string) (customFrontmatter, string) {
	if !strings.HasPrefix(content, "---") {
		return customFrontmatter{}, strings.TrimSpace(content)
	}
	rest := content[3:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return customFrontmatter{}, strings.TrimSpace(content)
	}
	header := rest[:end]
	body := strings.TrimSpace(rest[end+4:])

	var fm customFrontmatter
	if err := yaml.Unmarshal([]byte(header), &fm); err != nil {
		return customFrontmatter{}, strings.TrimSpace(content)
	}
	return fm, body
}

func firstNonEmptyLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// ExpandCustom 把自定义命令模板展开成发给模型的提示词。
//
// 展开规则与插件命令一致（internal/plugin.ExpandCommandPrompt）：
// 有 `$ARGUMENTS` 就原文替换，否则把参数以「Arguments: …」附在正文后。
func ExpandCustom(cmd Custom, args string) string {
	args = strings.TrimSpace(args)
	prompt := strings.TrimSpace(cmd.Prompt)
	// 先判空：空正文若先拼上 "Arguments: …" 就不再为空，
	// 兜底提示永远不会触发，模型会收到一句只有参数的悬空指令。
	if prompt == "" {
		prompt = "Run the command /" + cmd.Name + "."
		if args != "" {
			prompt += "\n\nArguments: " + args
		}
		return prompt
	}
	if strings.Contains(prompt, "$ARGUMENTS") {
		prompt = strings.ReplaceAll(prompt, "$ARGUMENTS", args)
	} else if args != "" {
		prompt = prompt + "\n\nArguments: " + args
	}
	return prompt
}
