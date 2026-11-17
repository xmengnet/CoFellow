package subagent

import (
	"context"
	"encoding/json"
	"fmt"
	"zcode-go/internal/tools"
)

// AgentTool 允许父 Agent 派发子智能体执行复杂子任务
type AgentTool struct {
	manager *Manager
}

// NewAgentTool 创建 Agent 工具
func NewAgentTool(manager *Manager) *AgentTool {
	return &AgentTool{manager: manager}
}

func (t *AgentTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:        "Agent",
		Description: "启动专门的子智能体在隔离上下文中执行复杂的多步探索或研发任务，返回精简提炼的成果总结，杜绝主上下文膨胀。",
		ReadOnly:    false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"description": map[string]interface{}{
					"type":        "string",
					"description": "任务的简短概述 (3-5个词)",
				},
				"prompt": map[string]interface{}{
					"type":        "string",
					"description": "子智能体需要执行的完整详细任务提示词",
				},
				"subagent_type": map[string]interface{}{
					"type":        "string",
					"description": "子智能体角色类型: 'general-purpose' (通用), 'explore' (只读探索), 'code-search' (代码搜索)",
				},
				"run_in_background": map[string]interface{}{
					"type":        "boolean",
					"description": "是否在后台异步运行。若为 true，立即返回 Agent 实例 ID",
				},
			},
			"required": []string{"description", "prompt"},
		},
	}
}

func (t *AgentTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var opts SpawnOptions
	if err := json.Unmarshal(rawInput, &opts); err != nil {
		return "", fmt.Errorf("invalid Agent input: %w", err)
	}
	if opts.Prompt == "" {
		return "", fmt.Errorf("prompt cannot be empty")
	}

	inst, err := t.manager.Spawn(ctx, opts)
	if err != nil {
		return "", fmt.Errorf("failed to spawn subagent: %w", err)
	}

	if opts.RunInBackground {
		return fmt.Sprintf("Subagent [%s] (%s) launched in background.\nUse SendMessage with agent ID %q to inspect status or interact.", inst.ID, inst.Type, inst.ID), nil
	}

	report, subErr := inst.GetReport()
	if subErr != "" {
		return fmt.Sprintf("[Subagent Error: %s]\nPartial output: %s", subErr, report), nil
	}

	return fmt.Sprintf("=== Subagent [%s] Report ===\n%s", inst.ID, report), nil
}

// SendMessageTool 向已启动的子智能体发送消息进行追加交互
type SendMessageTool struct {
	manager *Manager
}

// NewSendMessageTool 创建 SendMessage 工具
func NewSendMessageTool(manager *Manager) *SendMessageTool {
	return &SendMessageTool{manager: manager}
}

func (t *SendMessageTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:        "SendMessage",
		Description: "向指定 ID 的子智能体发送消息，继续对话或追问结果。",
		ReadOnly:    false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"to": map[string]interface{}{
					"type":        "string",
					"description": "接收消息的目标子智能体 ID (如 agent_xxxx)",
				},
				"message": map[string]interface{}{
					"type":        "string",
					"description": "要发送的具体文本消息",
				},
				"summary": map[string]interface{}{
					"type":        "string",
					"description": "单行简述 (可选)",
				},
			},
			"required": []string{"to", "message"},
		},
	}
}

type SendMessageInput struct {
	To      string `json:"to"`
	Message string `json:"message"`
	Summary string `json:"summary,omitempty"`
}

func (t *SendMessageTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input SendMessageInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid SendMessage input: %w", err)
	}
	if input.To == "" {
		return "", fmt.Errorf("'to' subagent ID cannot be empty")
	}
	if input.Message == "" {
		return "", fmt.Errorf("message cannot be empty")
	}

	resp, err := t.manager.SendMessage(ctx, input.To, input.Message)
	if err != nil {
		return "", fmt.Errorf("failed to send message to subagent %s: %w", input.To, err)
	}

	return fmt.Sprintf("=== Subagent [%s] Reply ===\n%s", input.To, resp), nil
}
