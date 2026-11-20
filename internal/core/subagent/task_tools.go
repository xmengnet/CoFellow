package subagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"zcode-go/internal/tools"
)

// 本文件提供 parity spec §10.2 的 TaskOutput / TaskStop：
//
// 没有这两个工具时，父 Agent 派发后台子代理后只能等；用户侧也没有办法
// 单独停掉某个跑偏的子代理（只能停整轮）。两者都只操作 Manager 的实例表，
// 不阻塞等待——TaskOutput 是「看一眼现在到哪了」，不是「等它结束」。

// TaskOutputTool 读取子智能体的当前状态与最近输出（不阻塞）。
type TaskOutputTool struct {
	manager *Manager
}

// NewTaskOutputTool 创建 TaskOutput 工具。
func NewTaskOutputTool(manager *Manager) *TaskOutputTool {
	return &TaskOutputTool{manager: manager}
}

// Metadata 声明只读：读实例快照没有副作用，可以和别的只读调用并发。
func (t *TaskOutputTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "TaskOutput",
		Category:     "多智能体",
		DisplayTitle: "TaskOutput",
		Icon:         "file-text",
		Description:  "查看子智能体或后台任务的当前状态、步数与最近输出（不阻塞等待）。用 agent_id 指定目标；省略时列出全部实例。",
		ReadOnly:     true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"agent_id": map[string]interface{}{
					"type":        "string",
					"description": "目标子智能体 ID（如 agent_xxxx）。省略则列出全部实例摘要。",
				},
			},
		},
	}
}

// Execute 读取快照并格式化。
func (t *TaskOutputTool) Execute(_ context.Context, rawInput json.RawMessage) (string, error) {
	var input struct {
		AgentID string `json:"agent_id"`
	}
	if len(rawInput) > 0 {
		if err := json.Unmarshal(rawInput, &input); err != nil {
			return "", fmt.Errorf("invalid TaskOutput input: %w", err)
		}
	}

	if id := strings.TrimSpace(input.AgentID); id != "" {
		inst, ok := t.manager.Get(id)
		if !ok {
			return "", fmt.Errorf("subagent %q not found", id)
		}
		return formatSnapshot(inst.Snapshot()), nil
	}

	list := t.manager.List()
	if len(list) == 0 {
		return "No subagent instances.", nil
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Subagent instances (%d):\n", len(list)))
	for _, inst := range list {
		snap := inst.Snapshot()
		sb.WriteString(fmt.Sprintf("- [%s] %s | %s | steps %d | %s\n",
			snap.ID, snap.Type, snap.Status, snap.Steps, snap.Description))
	}
	return sb.String(), nil
}

// formatSnapshot 把实例快照渲染成模型可读的文本。
// 已完成给最终报告；运行中给最近工具与流式尾部，让父 Agent 能判断要不要继续等。
func formatSnapshot(snap InstanceSnapshot) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Subagent [%s]\n", snap.ID))
	sb.WriteString(fmt.Sprintf("Type: %s\n", snap.Type))
	sb.WriteString(fmt.Sprintf("Description: %s\n", snap.Description))
	sb.WriteString(fmt.Sprintf("Status: %s\n", snap.Status))
	sb.WriteString(fmt.Sprintf("Steps: %d\n", snap.Steps))
	if len(snap.RecentTools) > 0 {
		sb.WriteString(fmt.Sprintf("Recent tools: %s\n", strings.Join(snap.RecentTools, ", ")))
	}
	if snap.CreatedAt != "" {
		sb.WriteString(fmt.Sprintf("Created: %s\n", snap.CreatedAt))
	}
	if snap.FinishedAt != "" {
		sb.WriteString(fmt.Sprintf("Finished: %s\n", snap.FinishedAt))
	}
	if snap.Error != "" {
		sb.WriteString(fmt.Sprintf("Error: %s\n", snap.Error))
	}
	if snap.FinalReport != "" {
		sb.WriteString("\n=== Final Report ===\n")
		sb.WriteString(snap.FinalReport)
		sb.WriteString("\n")
	} else if snap.RecentText != "" {
		sb.WriteString("\n=== Recent Output ===\n")
		sb.WriteString(snap.RecentText)
		sb.WriteString("\n")
	}
	return sb.String()
}

// TaskStopTool 取消一个正在运行的子智能体。
type TaskStopTool struct {
	manager *Manager
}

// NewTaskStopTool 创建 TaskStop 工具。
func NewTaskStopTool(manager *Manager) *TaskStopTool {
	return &TaskStopTool{manager: manager}
}

// Metadata 声明非只读：它改变实例状态，必须与其它写操作串行。
func (t *TaskStopTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "TaskStop",
		Category:     "多智能体",
		DisplayTitle: "TaskStop",
		Icon:         "circle-stop",
		Description:  "停止指定的子智能体（取消其执行 ctx，状态置为 failed，原因 stopped by user）。仅对运行中的实例有效。",
		ReadOnly:     false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"agent_id": map[string]interface{}{
					"type":        "string",
					"description": "要停止的子智能体 ID",
				},
			},
			"required": []string{"agent_id"},
		},
	}
}

// Execute 取消实例并把状态写为 failed。
func (t *TaskStopTool) Execute(_ context.Context, rawInput json.RawMessage) (string, error) {
	var input struct {
		AgentID string `json:"agent_id"`
	}
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid TaskStop input: %w", err)
	}
	id := strings.TrimSpace(input.AgentID)
	if id == "" {
		return "", fmt.Errorf("'agent_id' cannot be empty")
	}

	inst, ok := t.manager.Get(id)
	if !ok {
		return "", fmt.Errorf("subagent %q not found", id)
	}

	if !t.manager.Cancel(id) {
		// 不在运行：已完成/已失败，或同步执行（同步执行期间父轮自己就在阻塞，无法从这里停）。
		return fmt.Sprintf("Subagent [%s] is not running (status: %s); nothing to stop.", id, inst.GetStatus()), nil
	}

	// 先取消 ctx，再写状态：状态是终态标记，必须与已发生的取消一致。
	// 真正的状态收敛由 runInstance 在循环退出后完成；这里先写成 failed，
	// 是为了让同一轮里的 TaskOutput 立刻读到「已停止」而不是还停在 running。
	inst.markStopped("stopped by user")
	return fmt.Sprintf("Subagent [%s] stopped by user.", id), nil
}

// markStopped 标记实例被用户停止。
func (inst *SubagentInstance) markStopped(reason string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.Status == StatusCompleted || inst.Status == StatusFailed {
		return
	}
	inst.Status = StatusFailed
	if inst.Error == "" {
		inst.Error = reason
	}
}
