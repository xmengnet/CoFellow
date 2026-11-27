package skills

import (
	"fmt"
	"gopkg.in/yaml.v3"
	"os"
	"path/filepath"
	"strings"
)

// Skill 表示一个可装载的指令与工作流技能
type Skill struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Path        string            `json:"path"` // SKILL.md 路径
	Dir         string            `json:"dir"`  // 技能所在目录
	Content     string            `json:"content"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	// Enabled 表示当前技能是否参与提示词注入、/ 菜单与 Skill 工具调用。
	// 由 Registry 按持久化的 disabledPaths 在注册/重扫时填写；默认 true。
	Enabled bool `json:"enabled"`
	// Source 是技能的加载来源（项目/用户/插件/内置），由扫描方标注。
	// 空串表示调用方直接注册、没有磁盘来源，按 SourceUnknown 参与优先级比较。
	Source Source `json:"source,omitempty"`
	// PluginName 是技能所属插件名（"pdf"/"documents"…），空串表示用户/工作区直装技能。
	//
	// 由投影层（plugin.Projector）在注册扫描结果时标注，skills 包本身不解析插件清单：
	// 归属是**加载路径**的属性，不是 SKILL.md 的属性——同一份技能被两个插件包含时
	// 归属随目录而变，写进文件正文会互相污染。
	PluginName string `json:"pluginName,omitempty"`
}

// Frontmatter YAML 头信息结构
type Frontmatter struct {
	Name        string            `yaml:"name"`
	Description string            `yaml:"description"`
	Metadata    map[string]string `yaml:"metadata,omitempty"`
}

// ParseSkillFile 解析指定路径的 SKILL.md 文件
func ParseSkillFile(filePath string) (*Skill, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read skill file %s failed: %w", filePath, err)
	}

	raw := string(data)
	dir := filepath.Dir(filePath)
	fallbackName := filepath.Base(dir)

	// 分割 --- frontmatter
	if !strings.HasPrefix(strings.TrimSpace(raw), "---") {
		// 没有 frontmatter，整个文件即正文
		return &Skill{
			Name:        fallbackName,
			Description: fmt.Sprintf("Skill loaded from %s", filepath.Base(dir)),
			Path:        filePath,
			Dir:         dir,
			Content:     strings.TrimSpace(raw),
		}, nil
	}

	parts := strings.SplitN(raw, "---", 3)
	if len(parts) < 3 {
		return &Skill{
			Name:        fallbackName,
			Description: "Custom skill",
			Path:        filePath,
			Dir:         dir,
			Content:     strings.TrimSpace(raw),
		}, nil
	}

	fmText := parts[1]
	bodyText := strings.TrimSpace(parts[2])

	var fm Frontmatter
	if err := yaml.Unmarshal([]byte(fmText), &fm); err != nil {
		return nil, fmt.Errorf("parse skill YAML frontmatter failed: %w", err)
	}

	name := strings.TrimSpace(fm.Name)
	if name == "" {
		name = fallbackName
	}

	return &Skill{
		Name:        name,
		Description: strings.TrimSpace(fm.Description),
		Path:        filePath,
		Dir:         dir,
		Content:     bodyText,
		Metadata:    fm.Metadata,
	}, nil
}
