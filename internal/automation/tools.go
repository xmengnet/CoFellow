package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"zcode-go/internal/tools"
)

// ToolContextProviders 由宿主（Runtime / Service）注入，用于安全捕获创建期的会话权限、模型和工作区上下文，
// 避免模型通过工具参数伪造权限档位或结果归属。
type ToolContextProviders struct {
	DefaultWorkspace     func() string
	PermissionForSession func(sessionID, workspacePath string) string
	ModelForSession      func(sessionID, workspacePath string) *ModelSelection
}

// CronCreateTool 创建持久化调度任务或延迟自动化任务（按工作区隔离、上下文捕获权限与会话归属）。
type CronCreateTool struct {
	scheduler      *Scheduler
	workspacePath  string
	contextCapture *ToolContextProviders
}

// NewCronCreateTool 创建 CronCreate 工具。
func NewCronCreateTool(sched *Scheduler, providers ...*ToolContextProviders) *CronCreateTool {
	var cap *ToolContextProviders
	if len(providers) > 0 {
		cap = providers[0]
	}
	return &CronCreateTool{scheduler: sched, contextCapture: cap}
}

// CloneWithRoot 实现 tools.WorkspaceCloner，使工具快照绑定本轮工作区。
func (t *CronCreateTool) CloneWithRoot(root string) any {
	cp := *t
	cp.workspacePath = NormalizeWorkspacePath(root)
	return &cp
}

func (t *CronCreateTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "CronCreate",
		Category:     "计划自动化",
		DisplayTitle: "CronCreate",
		Icon:         "clock",
		Description:  "创建持久化调度任务或延迟自动化任务。支持 5 段 cron、相对延迟 (delay_minutes) 与自定义间隔 (interval_unit + interval)。应用重启依然保持生效。",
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
				"cron": map[string]interface{}{
					"type":        "string",
					"description": "本地时区标准 5 段 cron 表达式: minute hour day-of-month month day-of-week。仅用于绝对时间点或日历周期；相对延迟请省略并使用 delay_minutes。",
				},
				"delay_minutes": map[string]interface{}{
					"type":        "integer",
					"description": "相对延迟分钟数（如 '8分钟后' 传 8）。宿主基于真实时钟计算一次性目标时刻；不要同时传 cron。",
				},
				"interval_unit": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"minute", "hourly", "daily", "weekly", "monthly", "yearly"},
					"description": "自定义循环间隔单位，必须与 interval (1..200) 配对使用。",
				},
				"interval": map[string]interface{}{
					"type":        "integer",
					"description": "自定义循环间隔整数 (1..200)，必须与 interval_unit 配对使用。",
				},
				"recurring": map[string]interface{}{
					"type":        "boolean",
					"description": "是否为周期性重复任务，默认 true（若设置了 delay_minutes 则固定为 false 单次运行）。",
				},
				"max_runs": map[string]interface{}{
					"type":        "integer",
					"description": "最大定时触发次数（仅用于 recurring=false 有限次任务，单次默认为 1）。",
				},
				"timeout_minutes": map[string]interface{}{
					"type":        "integer",
					"description": "单次执行超时分钟数，默认 15。",
				},
			},
			"required":             []string{"title", "prompt"},
			"additionalProperties": false,
		},
	}
}

// CronCreateInput 模型可见入参契约（禁止模型传 permission_mode / origin_session_id）。
type CronCreateInput struct {
	Title          string       `json:"title"`
	Prompt         string       `json:"prompt"`
	Cron           string       `json:"cron,omitempty"`
	DelayMinutes   int          `json:"delay_minutes,omitempty"`
	IntervalUnit   ScheduleUnit `json:"interval_unit,omitempty"`
	Interval       int          `json:"interval,omitempty"`
	Recurring      *bool        `json:"recurring,omitempty"`
	MaxRuns        int          `json:"max_runs,omitempty"`
	TimeoutMinutes int          `json:"timeout_minutes,omitempty"`
}

func (t *CronCreateTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	// 1. 执行轮兜底防递归拦截（即使 provider 未尊重隐藏列表）。
	if tools.AutomationIDFromContext(ctx) != "" {
		return "", fmt.Errorf("%w: CronCreate is not allowed while running a scheduled automation", ErrRecursionDenied)
	}

	// 2. 拒绝模型试图传 permission_mode 提权。
	if err := rejectForbiddenModelFields(rawInput); err != nil {
		return "", err
	}

	var in CronCreateInput
	if err := json.Unmarshal(rawInput, &in); err != nil {
		return "", fmt.Errorf("invalid CronCreate input: %w", err)
	}

	sessionID := tools.SessionFromContext(ctx)
	ws := t.workspacePath
	permMode := ""
	var modelSel *ModelSelection
	if t.contextCapture != nil {
		if ws == "" && t.contextCapture.DefaultWorkspace != nil {
			ws = t.contextCapture.DefaultWorkspace()
		}
		if t.contextCapture.PermissionForSession != nil {
			permMode = t.contextCapture.PermissionForSession(sessionID, ws)
		}
		if t.contextCapture.ModelForSession != nil {
			modelSel = t.contextCapture.ModelForSession(sessionID, ws)
		}
	}

	// 3. 已绑定某定时任务的会话内，普通用户轮也不允许再创建新定时任务（fail-closed）。
	if sessionID != "" && t.scheduler != nil && t.scheduler.Store() != nil {
		bound, err := t.scheduler.Store().HasSessionBinding(ws, sessionID)
		if err != nil {
			return "", fmt.Errorf("failed to verify session automation binding: %w", err)
		}
		if bound {
			return "", fmt.Errorf("%w: start a new chat to create another scheduled automation", ErrBoundSessionConflict)
		}
	}

	recurring := true
	if in.DelayMinutes > 0 {
		if in.Recurring != nil && *in.Recurring {
			return "", fmt.Errorf("delay_minutes cannot combine with recurring=true")
		}
		recurring = false
	} else if in.Recurring != nil {
		recurring = *in.Recurring
	}

	opts := CreateOptions{
		Title:           in.Title,
		Prompt:          in.Prompt,
		Recurring:       recurring,
		DelayMinutes:    in.DelayMinutes,
		Cron:            in.Cron,
		IntervalUnit:    in.IntervalUnit,
		Interval:        in.Interval,
		MaxRuns:         in.MaxRuns,
		TimeoutMinutes:  in.TimeoutMinutes,
		PermissionMode:  permMode,
		ModelSelection:  modelSel,
		WorkspacePath:   ws,
		OriginSessionID: sessionID,
	}

	auto, err := t.scheduler.CreateAutomation(opts)
	if err != nil {
		if errors.Is(err, ErrAutomationCreateLimit) {
			return "", fmt.Errorf("%w: %v", tools.ErrLockTurnTools, err)
		}
		return "", fmt.Errorf("failed to create automation: %w", err)
	}

	return fmt.Sprintf("Successfully scheduled automation [%s] %q (%s).\nNext run: %s",
		auto.ID, auto.Title, DescribeSchedule(auto), auto.NextRun.Format(time.RFC3339)), nil
}

// CronListTool 列出当前工作空间中的计划任务。
type CronListTool struct {
	scheduler     *Scheduler
	workspacePath string
}

// NewCronListTool 创建 CronList 工具。
func NewCronListTool(sched *Scheduler) *CronListTool {
	return &CronListTool{scheduler: sched}
}

// CloneWithRoot 实现 tools.WorkspaceCloner。
func (t *CronListTool) CloneWithRoot(root string) any {
	cp := *t
	cp.workspacePath = NormalizeWorkspacePath(root)
	return &cp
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
	list := t.scheduler.Store().ListByWorkspace(t.workspacePath)
	if len(list) == 0 {
		return "No automations scheduled in workspace.", nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Active Automations (%d):\n", len(list)))
	for _, a := range list {
		nextStr := "—"
		if !a.NextRun.IsZero() {
			nextStr = a.NextRun.Format("2006-01-02 15:04:05")
		}
		sb.WriteString(fmt.Sprintf("- [%s] %q | Schedule: %s | Status: %s | Runs: %d | Next: %s\n",
			a.ID, a.Title, DescribeSchedule(a), a.Status, a.RunCount, nextStr))
	}
	return strings.TrimRight(sb.String(), "\n"), nil
}

// CronUpdateTool 修改当前工作空间内已有定时任务的定义。
type CronUpdateTool struct {
	scheduler     *Scheduler
	workspacePath string
}

// NewCronUpdateTool 创建 CronUpdate 工具。
func NewCronUpdateTool(sched *Scheduler) *CronUpdateTool {
	return &CronUpdateTool{scheduler: sched}
}

// CloneWithRoot 实现 tools.WorkspaceCloner。
func (t *CronUpdateTool) CloneWithRoot(root string) any {
	cp := *t
	cp.workspacePath = NormalizeWorkspacePath(root)
	return &cp
}

func (t *CronUpdateTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "CronUpdate",
		Category:     "计划自动化",
		DisplayTitle: "CronUpdate",
		Icon:         "calendar-cog",
		Description:  "修改当前工作空间中已有定时任务的标题、指令、cron 或周期规则（保留原有 id 与运行历史）。",
		ReadOnly:     false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"id": map[string]interface{}{
					"type":        "string",
					"description": "待更新的 Automation ID",
				},
				"title": map[string]interface{}{
					"type":        "string",
					"description": "新标题",
				},
				"prompt": map[string]interface{}{
					"type":        "string",
					"description": "新执行指令",
				},
				"cron": map[string]interface{}{
					"type":        "string",
					"description": "新的 5 段本地时区 cron 表达式",
				},
				"interval_unit": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"minute", "hourly", "daily", "weekly", "monthly", "yearly"},
					"description": "自定义循环间隔单位，必须与 interval 配对。",
				},
				"interval": map[string]interface{}{
					"type":        "integer",
					"description": "自定义循环间隔 (1..200)",
				},
				"recurring": map[string]interface{}{
					"type":        "boolean",
					"description": "是否无限循环",
				},
				"max_runs": map[string]interface{}{
					"type":        "integer",
					"description": "有限次任务的最大运行次数",
				},
			},
			"required":             []string{"id"},
			"additionalProperties": false,
		},
	}
}

// CronUpdateInput CronUpdate 工具入参。
type CronUpdateInput struct {
	ID           string        `json:"id"`
	Title        *string       `json:"title,omitempty"`
	Prompt       *string       `json:"prompt,omitempty"`
	Cron         *string       `json:"cron,omitempty"`
	IntervalUnit *ScheduleUnit `json:"interval_unit,omitempty"`
	Interval     *int          `json:"interval,omitempty"`
	Recurring    *bool         `json:"recurring,omitempty"`
	MaxRuns      *int          `json:"max_runs,omitempty"`
}

func (t *CronUpdateTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	if tools.AutomationIDFromContext(ctx) != "" {
		return "", fmt.Errorf("%w: CronUpdate is not allowed while running a scheduled automation", ErrRecursionDenied)
	}
	if err := rejectForbiddenModelFields(rawInput); err != nil {
		return "", err
	}
	var in CronUpdateInput
	if err := json.Unmarshal(rawInput, &in); err != nil {
		return "", fmt.Errorf("invalid CronUpdate input: %w", err)
	}
	if strings.TrimSpace(in.ID) == "" {
		return "", fmt.Errorf("id cannot be empty")
	}

	opts := UpdateOptions{
		Title:        in.Title,
		Prompt:       in.Prompt,
		Cron:         in.Cron,
		IntervalUnit: in.IntervalUnit,
		Interval:     in.Interval,
		Recurring:    in.Recurring,
		MaxRuns:      in.MaxRuns,
	}
	updated, err := t.scheduler.Store().UpdateDefinition(in.ID, t.workspacePath, opts, time.Now())
	if err != nil {
		return "", err
	}
	t.scheduler.Wake()
	nextStr := "—"
	if !updated.NextRun.IsZero() {
		nextStr = updated.NextRun.Format(time.RFC3339)
	}
	return fmt.Sprintf("Updated automation [%s] %q (%s).\nNext run: %s",
		updated.ID, updated.Title, DescribeSchedule(updated), nextStr), nil
}

// CronDeleteTool 删除当前工作空间内指定的计划任务。
type CronDeleteTool struct {
	scheduler     *Scheduler
	workspacePath string
}

// NewCronDeleteTool 创建 CronDelete 工具。
func NewCronDeleteTool(sched *Scheduler) *CronDeleteTool {
	return &CronDeleteTool{scheduler: sched}
}

// CloneWithRoot 实现 tools.WorkspaceCloner。
func (t *CronDeleteTool) CloneWithRoot(root string) any {
	cp := *t
	cp.workspacePath = NormalizeWorkspacePath(root)
	return &cp
}

func (t *CronDeleteTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "CronDelete",
		Category:     "计划自动化",
		DisplayTitle: "CronDelete",
		Icon:         "calendar-x-2",
		Description:  "根据 Automation ID 删除当前工作空间中指定的计划任务。",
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
	if tools.AutomationIDFromContext(ctx) != "" {
		return "", fmt.Errorf("%w: CronDelete is not allowed while running a scheduled automation", ErrRecursionDenied)
	}
	var input CronDeleteInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid CronDelete input: %w", err)
	}
	if strings.TrimSpace(input.ID) == "" {
		return "", fmt.Errorf("id cannot be empty")
	}

	if err := t.scheduler.Store().DeleteInWorkspace(input.ID, t.workspacePath); err != nil {
		return "", err
	}
	return fmt.Sprintf("Automation [%s] deleted successfully.", input.ID), nil
}

// CronPauseSelfTool 仅对定时执行轮开放的自暂停工具：无任何模型可控参数，目标 ID 严格来自执行期 ctx。
type CronPauseSelfTool struct {
	scheduler     *Scheduler
	workspacePath string
}

// NewCronPauseSelfTool 创建 CronPauseSelf 工具。
func NewCronPauseSelfTool(sched *Scheduler) *CronPauseSelfTool {
	return &CronPauseSelfTool{scheduler: sched}
}

// CloneWithRoot 实现 tools.WorkspaceCloner。
func (t *CronPauseSelfTool) CloneWithRoot(root string) any {
	cp := *t
	cp.workspacePath = NormalizeWorkspacePath(root)
	return &cp
}

func (t *CronPauseSelfTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "CronPauseSelf",
		Category:     "计划自动化",
		DisplayTitle: "CronPauseSelf",
		Icon:         "pause-circle",
		Description:  "仅在定时任务执行轮中可用：当任务指令里的停止条件满足时调用，暂停触发本轮的自动化任务。",
		ReadOnly:     false,
		Parameters: map[string]interface{}{
			"type":                 "object",
			"properties":           map[string]interface{}{},
			"additionalProperties": false,
		},
	}
}

func (t *CronPauseSelfTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	autoID := tools.AutomationIDFromContext(ctx)
	if autoID == "" {
		return "", fmt.Errorf("CronPauseSelf can only be called during a scheduled automation execution turn")
	}
	// 不允许模型传入目标 id 或任何额外字段。
	trimmed := strings.TrimSpace(string(rawInput))
	if trimmed != "" && trimmed != "{}" && trimmed != "null" {
		var extra map[string]json.RawMessage
		if err := json.Unmarshal(rawInput, &extra); err != nil || len(extra) > 0 {
			return "", fmt.Errorf("CronPauseSelf takes no arguments")
		}
	}

	paused, err := t.scheduler.Store().PauseActive(autoID, t.workspacePath, time.Now())
	if err != nil {
		return "", err
	}
	if !paused {
		return fmt.Sprintf("Automation [%s] is already paused or finished.", autoID), nil
	}
	return fmt.Sprintf("Automation [%s] has been paused.", autoID), nil
}

func rejectForbiddenModelFields(rawInput json.RawMessage) error {
	if len(rawInput) == 0 {
		return nil
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(rawInput, &rawMap); err != nil {
		return nil
	}
	for _, forbidden := range []string{"permission_mode", "permissionMode"} {
		if _, ok := rawMap[forbidden]; ok {
			return fmt.Errorf("%s cannot be specified by the model; permission is inherited from host context", forbidden)
		}
	}
	return nil
}
