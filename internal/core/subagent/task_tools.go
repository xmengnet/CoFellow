package subagent

import (
	"context"
	"encoding/json"
	"fmt"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/bash"
	"strings"
	"time"
)

// taskOutputTailBytes 是 TaskOutput 读取后台 bash 输出文件的尾部上限。
// 与面板一致取 8 KiB：看一眼最近发生了什么，完整内容用 Read 打开文件。
const taskOutputTailBytes = 8 * 1024

// 本文件提供 parity spec §10.2 的 TaskOutput / TaskStop：
//
// 没有这两个工具时，父 Agent 派发后台子代理后只能等；用户侧也没有办法
// 单独停掉某个跑偏的子代理（只能停整轮）。两者都只操作 Manager 的实例表，
// 不阻塞等待——TaskOutput 是「看一眼现在到哪了」，不是「等它结束」。

// TaskOutputTool 读取子智能体或后台 bash 任务的当前状态与最近输出（不阻塞）。
type TaskOutputTool struct {
	manager *Manager
	// bg 为 nil 时只支持子智能体（无头/未装配后台执行的宿主）。
	bg *bash.BackgroundManager
}

// NewTaskOutputTool 创建 TaskOutput 工具。
func NewTaskOutputTool(manager *Manager, bg *bash.BackgroundManager) *TaskOutputTool {
	return &TaskOutputTool{manager: manager, bg: bg}
}

// Metadata 声明只读：读实例快照没有副作用，可以和别的只读调用并发。
func (t *TaskOutputTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "TaskOutput",
		Category:     "多智能体",
		DisplayTitle: "TaskOutput",
		Icon:         "file-text",
		Description:  "查看子智能体或后台 bash 任务的当前状态与最近输出（不阻塞等待）。用 agent_id 或 task_id 指定目标；都省略时列出全部实例。",
		ReadOnly:     true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"agent_id": map[string]interface{}{
					"type":        "string",
					"description": "目标子智能体 ID（如 agent_xxxx）。省略则列出全部实例摘要。",
				},
				"task_id": map[string]interface{}{
					"type":        "string",
					"description": "后台 bash 任务 ID（如 bg_xxxx / fg_xxxx，来自 Bash 的启动或转后台结果）。",
				},
			},
		},
	}
}

// Execute 读取快照并格式化。
func (t *TaskOutputTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input struct {
		AgentID string `json:"agent_id"`
		TaskID  string `json:"task_id"`
	}
	if len(rawInput) > 0 {
		if err := json.Unmarshal(rawInput, &input); err != nil {
			return "", fmt.Errorf("invalid TaskOutput input: %w", err)
		}
	}

	if id := strings.TrimSpace(input.TaskID); id != "" {
		return t.formatBackgroundTask(id)
	}

	if id := strings.TrimSpace(input.AgentID); id != "" {
		inst, ok := t.manager.Get(id)
		if !ok {
			return "", fmt.Errorf("subagent %q not found", id)
		}
		return formatSnapshot(inst.Snapshot()), nil
	}

	list := t.manager.List()
	bgTasks := t.backgroundTasks(ctx)
	if len(list) == 0 && len(bgTasks) == 0 {
		return "No subagent instances or background tasks.", nil
	}
	var sb strings.Builder
	if len(list) > 0 {
		sb.WriteString(fmt.Sprintf("Subagent instances (%d):\n", len(list)))
		for _, inst := range list {
			snap := inst.Snapshot()
			sb.WriteString(fmt.Sprintf("- [%s] %s | %s | steps %d | %s\n",
				snap.ID, snap.Type, snap.Status, snap.Steps, snap.Description))
		}
	}
	if len(bgTasks) > 0 {
		sb.WriteString(fmt.Sprintf("Background bash tasks (%d):\n", len(bgTasks)))
		for _, snap := range bgTasks {
			sb.WriteString(fmt.Sprintf("- [%s] %s | %s\n",
				snap.ID, backgroundTaskStatus(snap), truncateTaskLabel(snap.Command)))
		}
	}
	return sb.String(), nil
}

// formatBackgroundTask 渲染一条后台 bash 任务：状态、命令与输出尾部。
func (t *TaskOutputTool) formatBackgroundTask(id string) (string, error) {
	if t.bg == nil {
		return "", fmt.Errorf("background tasks are not available")
	}
	snap, ok := t.bg.SnapshotByID(id)
	if !ok {
		return "", fmt.Errorf("background task %q not found", id)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Background task [%s]\n", snap.ID))
	sb.WriteString(fmt.Sprintf("Command: %s\n", snap.Command))
	if snap.Description != "" {
		sb.WriteString(fmt.Sprintf("Description: %s\n", snap.Description))
	}
	sb.WriteString(fmt.Sprintf("Status: %s\n", backgroundTaskStatus(snap)))
	if !snap.Running && !snap.FinishedAt.IsZero() {
		sb.WriteString(fmt.Sprintf("Duration: %s\n", snap.FinishedAt.Sub(snap.StartedAt).Round(time.Second)))
	}
	sb.WriteString(fmt.Sprintf("Output file: %s\n", snap.OutputPath))

	output, truncated, err := t.bg.ReadOutput(id, taskOutputTailBytes)
	if err != nil {
		sb.WriteString(fmt.Sprintf("\n=== Output unavailable ===\n%v\n", err))
		return sb.String(), nil
	}
	if strings.TrimSpace(output) == "" {
		sb.WriteString("\n=== Output ===\n(no output yet)\n")
		return sb.String(), nil
	}
	header := "=== Output (tail) ==="
	if truncated {
		header = fmt.Sprintf("=== Output (last %d bytes; earlier output omitted) ===", taskOutputTailBytes)
	}
	sb.WriteString("\n" + header + "\n")
	sb.WriteString(output)
	if !strings.HasSuffix(output, "\n") {
		sb.WriteString("\n")
	}
	return sb.String(), nil
}

// backgroundTasks 列出当前会话的后台 bash 任务（列表模式用）。
func (t *TaskOutputTool) backgroundTasks(ctx context.Context) []bash.BackgroundTaskSnapshot {
	if t.bg == nil {
		return nil
	}
	return t.bg.Snapshot(tools.SessionFromContext(ctx))
}

// backgroundTaskStatus 把快照折成模型可读的状态词。
func backgroundTaskStatus(snap bash.BackgroundTaskSnapshot) string {
	switch {
	case snap.Running:
		return "running"
	case snap.Canceled:
		return "cancelled"
	case snap.ExitCode != 0:
		return fmt.Sprintf("failed (exit code %d)", snap.ExitCode)
	default:
		return "completed"
	}
}

// truncateTaskLabel 截短命令，避免列表行过长。
func truncateTaskLabel(command string) string {
	const max = 120
	runes := []rune(command)
	if len(runes) <= max {
		return command
	}
	return string(runes[:max]) + "…"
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
	// 最后活动时间与用量是「它是不是卡住了 / 花了多少」的第一手信号。
	if snap.LastActivity != "" {
		sb.WriteString(fmt.Sprintf("Last activity: %s ago\n", snap.LastActivity))
	}
	if snap.WaitingForPermission {
		sb.WriteString("Waiting for: user permission\n")
	}
	if !snap.Usage.IsZero() {
		sb.WriteString(fmt.Sprintf("Usage: %d tokens (in %d / out %d), %d tool uses, %dms\n",
			snap.Usage.TotalTokens, snap.Usage.InputTokens, snap.Usage.OutputTokens,
			snap.Usage.ToolCalls, snap.Usage.DurationMs))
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

// TaskStopTool 取消一个正在运行的子智能体或后台 bash 任务。
type TaskStopTool struct {
	manager *Manager
	bg      *bash.BackgroundManager
}

// NewTaskStopTool 创建 TaskStop 工具。
func NewTaskStopTool(manager *Manager, bg *bash.BackgroundManager) *TaskStopTool {
	return &TaskStopTool{manager: manager, bg: bg}
}

// Metadata 声明非只读：它改变实例状态，必须与其它写操作串行。
func (t *TaskStopTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "TaskStop",
		Category:     "多智能体",
		DisplayTitle: "TaskStop",
		Icon:         "circle-stop",
		Description:  "停止指定的子智能体（agent_id，状态置为 killed）或后台 bash 任务（task_id）。仅对运行中的实例有效。",
		ReadOnly:     false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"agent_id": map[string]interface{}{
					"type":        "string",
					"description": "要停止的子智能体 ID",
				},
				"task_id": map[string]interface{}{
					"type":        "string",
					"description": "要停止的后台 bash 任务 ID（如 bg_xxxx / fg_xxxx）",
				},
			},
		},
	}
}

// Execute 取消实例并把状态写为 killed；task_id 指向后台 bash 任务时终止其进程树。
func (t *TaskStopTool) Execute(_ context.Context, rawInput json.RawMessage) (string, error) {
	var input struct {
		AgentID string `json:"agent_id"`
		TaskID  string `json:"task_id"`
	}
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid TaskStop input: %w", err)
	}
	if taskID := strings.TrimSpace(input.TaskID); taskID != "" {
		return t.stopBackgroundTask(taskID)
	}
	id := strings.TrimSpace(input.AgentID)
	if id == "" {
		return "", fmt.Errorf("'agent_id' or 'task_id' is required")
	}

	inst, ok := t.manager.Get(id)
	if !ok {
		return "", fmt.Errorf("subagent %q not found", id)
	}

	if !t.manager.CancelBy(id, StopInitiatorModel) {
		// 不在运行：已完成/已失败，或同步执行（同步执行期间父轮自己就在阻塞，无法从这里停）。
		return fmt.Sprintf("Subagent [%s] is not running (status: %s); nothing to stop.", id, inst.GetStatus()), nil
	}

	// Manager.CancelBy 在断开 ctx 之前已写入 killed 终态与停止者标记：保证执行协程
	// 退出时不会把「主动停止」误判成 failed，killed 通知也能说清「是模型自己停的」。
	// 措辞对齐原版 TaskStop 的成功输出。
	return fmt.Sprintf("Successfully stopped task: %s", id), nil
}

// stopBackgroundTask 终止一条后台 bash 任务；已结束的任务按幂等处理。
func (t *TaskStopTool) stopBackgroundTask(id string) (string, error) {
	if t.bg == nil {
		return "", fmt.Errorf("background tasks are not available")
	}
	snap, ok := t.bg.SnapshotByID(id)
	if !ok {
		return "", fmt.Errorf("background task %q not found", id)
	}
	if !snap.Running {
		return fmt.Sprintf("Background task [%s] is not running (%s); nothing to stop.", id, backgroundTaskStatus(snap)), nil
	}
	if err := t.bg.Stop(id); err != nil {
		return "", err
	}
	return fmt.Sprintf("Background task [%s] stopped.", id), nil
}

// markStopped 标记实例被显式停止。
//
// initiator 记录是谁停的（user / model，见 StopInitiator*）：killed 通知的
// 措辞与「要不要回投」都靠它区分。空串表示系统路径（如应用退出级联取消），
// 既不改措辞也不回投通知。
func (inst *SubagentInstance) markStopped(reason, initiator string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.Status == StatusCompleted || inst.Status == StatusFailed || inst.Status == StatusKilled {
		return
	}
	inst.Status = StatusKilled
	inst.stopInitiator = initiator
	if inst.Error == "" {
		inst.Error = reason
	}
}

// stopReasonText 生成实例 Error 里的原因文案（UI 与子会话说明行会读到）。
func stopReasonText(initiator string) string {
	switch initiator {
	case StopInitiatorModel:
		return "stopped by model"
	case StopInitiatorUser:
		return "stopped by user"
	default:
		return "stopped"
	}
}

// StopInitiator 返回停止者（user / model）；未被显式停止时为空串。
func (inst *SubagentInstance) StopInitiator() string {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	return inst.stopInitiator
}
