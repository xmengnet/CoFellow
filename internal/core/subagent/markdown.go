package subagent

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	namePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,50}$`)

	reservedNames = map[string]bool{
		"general-purpose": true,
		"explore":         true,
		"code-search":     true,
	}
)

// IsReservedAgentName 判断是否为系统保留的内置子智能体名称
func IsReservedAgentName(name string) bool {
	return reservedNames[strings.ToLower(strings.TrimSpace(name))]
}

// ValidateAgentName 校验子智能体名称合法性
func ValidateAgentName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return fmt.Errorf("agent name cannot be empty")
	}
	if len(trimmed) < 2 || len(trimmed) > 50 {
		return fmt.Errorf("agent name must be between 2 and 50 characters: %q", trimmed)
	}
	if !namePattern.MatchString(trimmed) {
		return fmt.Errorf("agent name contains invalid characters (only letters, numbers, _, - allowed): %q", trimmed)
	}
	if IsReservedAgentName(trimmed) {
		return fmt.Errorf("agent name %q is reserved for built-in subagents", trimmed)
	}
	return nil
}

// CreateAgentStateId 生成全局唯一的状态 ID (对齐原版 createAgentStateId)
func CreateAgentStateId(source, scope, name string) string {
	return fmt.Sprintf("%s:%s:%s", source, scope, strings.ToLower(strings.TrimSpace(name)))
}

type subagentFrontmatter struct {
	Name            string   `yaml:"name"`
	Description     string   `yaml:"description"`
	Color           string   `yaml:"color,omitempty"`
	Model           string   `yaml:"model,omitempty"`
	ThoughtLevel    string   `yaml:"thoughtLevel,omitempty"`
	Tools           []string `yaml:"tools,omitempty"`
	DisallowedTools []string `yaml:"disallowedTools,omitempty"`
	Skills          []string `yaml:"skills,omitempty"`
	PermissionMode  string   `yaml:"permissionMode,omitempty"`
	MaxTurns        *int     `yaml:"maxTurns,omitempty"`
	Background      *bool    `yaml:"background,omitempty"`
	InjectAgentsMd  *bool    `yaml:"injectAgentsMd,omitempty"`
}

// ParseSubagentMarkdown 解析 Markdown 文件（包含 YAML Frontmatter 与提示词正文）
func ParseSubagentMarkdown(content, filePath, scope string) (*SubagentSpec, error) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.TrimPrefix(normalized, "\uFEFF")

	if !strings.HasPrefix(normalized, "---") {
		return nil, fmt.Errorf("subagent markdown must start with frontmatter (---): %s", filePath)
	}

	parts := strings.SplitN(normalized[3:], "\n---", 2)
	if len(parts) < 2 {
		return nil, fmt.Errorf("subagent markdown frontmatter missing closing delimiter (---): %s", filePath)
	}

	var fm subagentFrontmatter
	if err := yaml.Unmarshal([]byte(parts[0]), &fm); err != nil {
		return nil, fmt.Errorf("failed to parse frontmatter yaml: %w", err)
	}

	name := strings.TrimSpace(fm.Name)
	if name == "" {
		return nil, fmt.Errorf("agent frontmatter missing required field 'name'")
	}
	desc := strings.TrimSpace(fm.Description)
	if desc == "" {
		return nil, fmt.Errorf("agent frontmatter missing required field 'description'")
	}

	body := strings.TrimSpace(parts[1])

	source := SourceUser
	if scope == ScopeBuiltin {
		source = SourceBuiltin
	}

	maxSteps := defaultSubagentMaxSteps
	if fm.MaxTurns != nil && *fm.MaxTurns > 0 {
		maxSteps = *fm.MaxTurns
	}

	var modelSel *ModelSelection
	if fm.Model != "" || fm.ThoughtLevel != "" {
		modelSel = &ModelSelection{
			Reasoning: fm.ThoughtLevel,
		}
		// 如果是 provider/model 格式，例如 openai/gpt-4o
		if idx := strings.Index(fm.Model, "/"); idx != -1 {
			modelSel.ProviderID = fm.Model[:idx]
			modelSel.ModelID = fm.Model[idx+1:]
		} else {
			modelSel.ModelID = fm.Model
		}
	}

	spec := &SubagentSpec{
		ID:              CreateAgentStateId(source, scope, name),
		Name:            name,
		Type:            SubagentType(strings.ToLower(name)),
		Description:     desc,
		SystemPrompt:    body,
		Color:           fm.Color,
		AllowedTools:    fm.Tools,
		DisallowedTools: fm.DisallowedTools,
		MaxSteps:        maxSteps,
		InjectAgentsMd:  fm.InjectAgentsMd,
		ModelSelection:  modelSel,
		Scope:           scope,
		Source:          source,
		Enabled:         true,
		ReadOnly:        scope == ScopeBuiltin,
		Path:            filePath,
		Skills:          fm.Skills,
		PermissionMode:  fm.PermissionMode,
	}

	// background 是「该角色一律后台」的角色级设置；nil 表示未声明，保持前台默认。
	if fm.Background != nil {
		spec.Background = *fm.Background
	}

	return spec, nil
}

// SerializeSubagentMarkdown 将 SubagentSpec 序列化为规范的 Markdown 文本
func SerializeSubagentMarkdown(spec SubagentSpec) ([]byte, error) {
	fm := subagentFrontmatter{
		Name:            spec.Name,
		Description:     spec.Description,
		Color:           spec.Color,
		Tools:           spec.AllowedTools,
		DisallowedTools: spec.DisallowedTools,
		Skills:          spec.Skills,
		PermissionMode:  spec.PermissionMode,
		InjectAgentsMd:  spec.InjectAgentsMd,
	}

	if spec.Background {
		background := true
		fm.Background = &background
	}

	if spec.MaxSteps > 0 {
		steps := spec.MaxSteps
		fm.MaxTurns = &steps
	}

	if spec.ModelSelection != nil {
		if spec.ModelSelection.ProviderID != "" && spec.ModelSelection.ModelID != "" {
			fm.Model = fmt.Sprintf("%s/%s", spec.ModelSelection.ProviderID, spec.ModelSelection.ModelID)
		} else if spec.ModelSelection.ModelID != "" {
			fm.Model = spec.ModelSelection.ModelID
		}
		fm.ThoughtLevel = spec.ModelSelection.Reasoning
	}

	var buf bytes.Buffer
	buf.WriteString("---\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(fm); err != nil {
		return nil, err
	}
	buf.WriteString("---\n\n")
	buf.WriteString(strings.TrimSpace(spec.SystemPrompt))
	buf.WriteString("\n")

	return buf.Bytes(), nil
}
