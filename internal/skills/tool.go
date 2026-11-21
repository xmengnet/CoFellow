package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"zcode-go/internal/tools"
)

// SkillTool 允许模型或用户显式调用技能，将技能指令动态注入至对话上下文
type SkillTool struct {
	registry *Registry
}

// NewSkillTool 创建 Skill 工具
func NewSkillTool(reg *Registry) *SkillTool {
	return &SkillTool{registry: reg}
}

// SetRegistry 热替换技能注册表：切换工作区后需要重新扫描该项目的技能目录。
func (t *SkillTool) SetRegistry(reg *Registry) {
	t.registry = reg
}

func (t *SkillTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "Skill",
		Category:     "流程调度",
		DisplayTitle: "Skill",
		Icon:         "sparkles",
		Description:  "显式装载并执行专门技能（Skill），将预定义的规范、操作步骤与工作流指令载入当前推理轮次。",
		ReadOnly:     true,
		Destructive:  false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"skill": map[string]interface{}{
					"type":        "string",
					"description": "要调用的技能名称 (必须来自可用的 skills 列表)",
				},
				"args": map[string]interface{}{
					"type":        "string",
					"description": "可选参数或传递给技能的上下文目标",
				},
			},
			"required": []string{"skill"},
		},
	}
}

type SkillInput struct {
	Skill string `json:"skill"`
	Args  string `json:"args,omitempty"`
}

func (t *SkillTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input SkillInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid Skill input: %w", err)
	}

	skillName := strings.TrimSpace(input.Skill)
	if skillName == "" {
		return "", fmt.Errorf("skill name cannot be empty")
	}

	sk, exists := t.registry.Get(skillName)
	if !exists {
		available := make([]string, 0)
		for _, s := range t.registry.List() {
			available = append(available, s.Name)
		}
		return "", fmt.Errorf("skill %q not found. Available skills: [%s]", skillName, strings.Join(available, ", "))
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("<skill-instructions name=%q path=%q>\n", sk.Name, sk.Path))
	if input.Args != "" {
		sb.WriteString(fmt.Sprintf("Arguments: %s\n\n", input.Args))
	}
	sb.WriteString(sk.Content)
	sb.WriteString("\n</skill-instructions>")

	return sb.String(), nil
}
