package automation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"zcode-go/internal/tools"
)

// CronCreateTool 创建自动化任务工具
type CronCreateTool struct {
	scheduler *Scheduler
}

// NewCronCreateTool 创建 CronCreate 工具
func NewCronCreateTool(sched *Scheduler) *CronCreateTool {
	return &CronCreateTool{scheduler: sched}
}

func (t *CronCreateTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "CronCreate",
		Category:     "计划自动化",
		DisplayTitle: "CronCreate",
		Icon:         "clock",
		Description:  "创建持久化调度任务或延迟自动化任务。支持相对延迟 (delay_minutes) 或周期重复 (interval_minutes)。应用重启或跨会话依然保持生效。",
		ReadOnly:     false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"title": map[string]interface{}{
					"type":        "string",
					"description": "任务的清晰名称，尽量保留用户原始时间表达 (如 '每20分钟构建检查')",
				},
				"prompt": map[string]interface{}{
					"type":        "string",
					"description": "到期触发时完整需要执行的 Agent 指令与任务要求",
				},
				"recurring": map[string]interface{}{
					"type":        "boolean",
					"description": "是否为周期性重复任务，默认 false (单次运行)",
				},
				"delay_minutes": map[string]interface{}{
					"type":        "integer",
					"description": "从现在起延迟 N 分钟后触发 (相对延迟)",
				},
				"interval_minutes": map[string]interface{}{
					"type":        "integer",
					"description": "重复周期 (每 N 分钟触发一次)",
				},
				"cron": map[string]interface{}{
					"type":        "string",
					"description": "标准五段式 Cron 表达式 (可选)",
				},
				"max_runs": map[string]interface{}{
					"type":        "integer",
					"description": "最大运行次数 (非循环任务默认为 1)",
				},
				"permission_mode": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"yolo", "guarded", "build", "edit"},
					"description": "无人值守执行时的权限模式。默认 guarded：危险命令会被拒绝；需要自动写文件/执行命令时显式传 yolo。",
				},
				"timeout_minutes": map[string]interface{}{
					"type":        "integer",
					"description": "单次执行超时分钟数，默认 15",
				},
			},
			"required": []string{"title", "prompt"},
		},
	}
}

func (t *CronCreateTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var opts CreateOptions
	if err := json.Unmarshal(rawInput, &opts); err != nil {
		return "", fmt.Errorf("invalid CronCreate input: %w", err)
	}

	// 归属由执行期 ctx 捕获，**不接受模型入参**：否则模型可以把结果写进任意对话
	// （kernel-ui-decoupling-spec.md §4.1.1）。模型即使伪造 originSessionId 字段
	// 也无效——CreateOptions 里没有该字段，json 解码时会被丢弃。
	opts.OriginSessionID = tools.SessionFromContext(ctx)

	auto, err := t.scheduler.CreateAutomation(opts)
	if err != nil {
		return "", fmt.Errorf("failed to create automation: %w", err)
	}

	schedDesc := "one-shot"
	if auto.Recurring {
		schedDesc = fmt.Sprintf("every %d min", auto.IntervalMinutes)
	} else if auto.DelayMinutes > 0 {
		schedDesc = fmt.Sprintf("in %d min", auto.DelayMinutes)
	}

	return fmt.Sprintf("Successfully scheduled automation [%s] %q (%s).\nNext run: %s",
		auto.ID, auto.Title, schedDesc, auto.NextRun.Format(time.RFC3339)), nil
}

// CronListTool 列出所有计划任务
type CronListTool struct {
	scheduler *Scheduler
}

// NewCronListTool 创建 CronList 工具
func NewCronListTool(sched *Scheduler) *CronListTool {
	return &CronListTool{scheduler: sched}
}

func (t *CronListTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "CronList",
		Category:       "计划自动化",
		DisplayTitle:   "CronList",
		Icon:           "calendar-days",
		Description:    "列出当前工作空间中所有已持久化的自动化调度任务及运行状态。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
	}
}

func (t *CronListTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	list := t.scheduler.Store().List()
	if len(list) == 0 {
		return "No automations scheduled in workspace.", nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Active Automations (%d):\n", len(list)))
	for _, a := range list {
		recurStr := "one-shot"
		if a.Recurring {
			recurStr = fmt.Sprintf("recurring (%dm)", a.IntervalMinutes)
		}
		sb.WriteString(fmt.Sprintf("- [%s] %q | Type: %s | Status: %s | Runs: %d | Next: %s\n",
			a.ID, a.Title, recurStr, a.Status, a.RunCount, a.NextRun.Format("2006-01-02 15:04:05")))
	}

	return strings.TrimRight(sb.String(), "\n"), nil
}

// CronDeleteTool 删除指定的计划任务
type CronDeleteTool struct {
	scheduler *Scheduler
}

// NewCronDeleteTool 创建 CronDelete 工具
func NewCronDeleteTool(sched *Scheduler) *CronDeleteTool {
	return &CronDeleteTool{scheduler: sched}
}

func (t *CronDeleteTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "CronDelete",
		Category:     "计划自动化",
		DisplayTitle: "CronDelete",
		Icon:         "calendar-x-2",
		Description:  "根据 Automation ID 删除指定的计划任务。",
		ReadOnly:     false,
		Destructive:  true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"id": map[string]interface{}{
					"type":        "string",
					"description": "待删除的 Automation ID (例如 'auto_xxxx')",
				},
			},
			"required": []string{"id"},
		},
	}
}

type CronDeleteInput struct {
	ID string `json:"id"`
}

func (t *CronDeleteTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input CronDeleteInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid CronDelete input: %w", err)
	}
	if input.ID == "" {
		return "", fmt.Errorf("id cannot be empty")
	}

	if err := t.scheduler.Store().Delete(input.ID); err != nil {
		return "", err
	}
	return fmt.Sprintf("Automation [%s] deleted successfully.", input.ID), nil
}
