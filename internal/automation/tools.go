package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/tools"
)

// ProjectTarget 是宿主解析出的项目目标：项目身份、物理根目录，以及该项目
// 默认的执行权限与模型。模型只能给 project_path，不能直接给权限/模型。
type ProjectTarget struct {
	ID             string
	Path           string
	PermissionMode string
	Model          *ModelSelection
}

// ToolContextProviders 由宿主（Runtime / Service）注入，用于安全捕获创建期的会话权限、模型和工作区上下文，
// 避免模型通过工具参数伪造权限档位或结果归属。
type ToolContextProviders struct {
	DefaultWorkspace     func() string
	PermissionForSession func(sessionID, workspacePath string) string
	ModelForSession      func(sessionID, workspacePath string) *ModelSelection

	// IsAssistantSession 报告某个会话是否是助手主会话（控制面，不是执行现场）。
	IsAssistantSession func(sessionID string) bool
	// ResolveProjectPath / ResolveProjectID 把项目目录或 ID 解析成宿主登记的项目；
	// 路径不存在或未登记时返回 false，工具会拒绝创建而不是落到「不归属项目」。
	ResolveProjectPath func(path string) (*ProjectTarget, bool)
	ResolveProjectID   func(projectID string) (*ProjectTarget, bool)
	// ProjectIDForSession 在无法按路径解析时，用会话已有的项目归属兜底
	// （worktree 会话的 workspace 是 worktree，不是项目根）。
	ProjectIDForSession func(sessionID string) string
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
		Description: "创建持久化调度任务或延迟自动化任务。属于某个项目的活儿必须传 project_path，" +
			"任务会在该项目里新建专属执行会话，结果不会写进当前助手对话。只有关于助手自己的提醒/日程才用 " +
			"scope=assistant。prompt 只写目标、约束与验收标准，禁止写应用数据库路径、SQL 或记忆目录。" +
			"整理项目记忆请使用 template=memory-maintenance，不要自己写 sqlite/文件操作。",
		ReadOnly: false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"title": map[string]interface{}{
					"type":        "string",
					"description": "任务的清晰名称，尽量保留用户原始时间表达 (如 '每20分钟构建检查')",
				},
				"prompt": map[string]interface{}{
					"type": "string",
					"description": "到期触发时要完成的业务目标、约束与验收标准。跨项目工作必须同时传 project_path；" +
						"不要写数据库路径、SQL、记忆目录哈希等实现细节。使用 template 时可省略。",
				},
				"project_path": map[string]interface{}{
					"type": "string",
					"description": "任务所属项目的已登记根目录（必须是宿主已注册的绝对路径）。" +
						"属于某个项目的工作必须传；只有助手自己的提醒才省略并配 scope=assistant。",
				},
				"scope": map[string]interface{}{
					"type": "string",
					"enum": []string{"session", "project", "assistant"},
					"description": "执行归属：project 在目标项目新建专属任务；assistant 只用于助手自己的提醒，" +
						"在助手主会话执行；session 跟随当前会话。助手会话里创建任务时必须显式二选一。",
				},
				"template": map[string]interface{}{
					"type":        "string",
					"enum":        []string{TemplateMemoryMaintenance},
					"description": "内置任务模板。memory-maintenance 会读取项目最近会话并通过记忆子系统整理项目记忆；使用模板时仍需传 project_path。",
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
			"required":             []string{"title"},
			"additionalProperties": false,
		},
	}
}

// CronCreateInput 模型可见入参契约（禁止模型传 permission_mode / origin_session_id）。
type CronCreateInput struct {
	Title          string       `json:"title"`
	Prompt         string       `json:"prompt,omitempty"`
	ProjectPath    string       `json:"project_path,omitempty"`
	Scope          string       `json:"scope,omitempty"`
	Template       string       `json:"template,omitempty"`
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

	template := NormalizeTemplate(in.Template)
	if strings.TrimSpace(in.Template) != "" && template == "" {
		return "", fmt.Errorf("unknown automation template %q", in.Template)
	}

	sessionID := tools.SessionFromContext(ctx)
	ws := t.workspacePath
	if ws == "" && t.contextCapture != nil && t.contextCapture.DefaultWorkspace != nil {
		ws = t.contextCapture.DefaultWorkspace()
	}
	ws = NormalizeWorkspacePath(ws)

	projectPath := strings.TrimSpace(in.ProjectPath)
	var target *ProjectTarget
	var projectID string
	if projectPath != "" {
		if t.contextCapture == nil || t.contextCapture.ResolveProjectPath == nil {
			return "", fmt.Errorf("project_path is not supported by this host")
		}
		resolved, ok := t.contextCapture.ResolveProjectPath(projectPath)
		if !ok || resolved == nil || strings.TrimSpace(resolved.ID) == "" {
			return "", fmt.Errorf("project_path %q is not a registered project; choose an existing project", projectPath)
		}
		target = resolved
		projectID = strings.TrimSpace(resolved.ID)
		if strings.TrimSpace(resolved.Path) != "" {
			ws = NormalizeWorkspacePath(resolved.Path)
		} else {
			ws = NormalizeWorkspacePath(projectPath)
		}
	} else {
		// 没传 project_path 时仍尽量把当前工作区登记的项目写进任务，
		// 这样 UI 不会显示「不归属项目」；但权限/模型仍按当前会话取。
		if t.contextCapture != nil && t.contextCapture.ResolveProjectPath != nil && ws != "" {
			if resolved, ok := t.contextCapture.ResolveProjectPath(ws); ok && resolved != nil {
				target = resolved
				projectID = strings.TrimSpace(resolved.ID)
			}
		}
		if projectID == "" && sessionID != "" && t.contextCapture != nil && t.contextCapture.ProjectIDForSession != nil {
			if id := strings.TrimSpace(t.contextCapture.ProjectIDForSession(sessionID)); id != "" {
				projectID = id
				if t.contextCapture.ResolveProjectID != nil {
					target, _ = t.contextCapture.ResolveProjectID(id)
				}
			}
		}
	}

	isAssistant := sessionID != "" && t.contextCapture != nil &&
		t.contextCapture.IsAssistantSession != nil && t.contextCapture.IsAssistantSession(sessionID)

	requestedScope := strings.TrimSpace(in.Scope)
	if requestedScope != "" {
		switch requestedScope {
		case ExecutionScopeSession, ExecutionScopeProject, ExecutionScopeAssistant:
		default:
			return "", fmt.Errorf("invalid scope %q (want session, project or assistant)", requestedScope)
		}
	}

	scope := ExecutionScopeSession
	switch {
	case template != "":
		if projectPath == "" {
			return "", fmt.Errorf("template %q requires an explicit project_path", template)
		}
		if projectID == "" || target == nil {
			return "", fmt.Errorf("template %q requires project_path of a registered project", template)
		}
		if requestedScope != "" && requestedScope != ExecutionScopeProject {
			return "", fmt.Errorf("template %q must use scope=project", template)
		}
		scope = ExecutionScopeProject
	case projectPath != "":
		if requestedScope == ExecutionScopeAssistant {
			return "", fmt.Errorf("scope=assistant cannot combine with project_path")
		}
		scope = ExecutionScopeProject
	case isAssistant:
		if requestedScope != ExecutionScopeAssistant {
			return "", fmt.Errorf("assistant sessions must pass project_path for project work, " +
				"or scope=assistant for a personal reminder; refusing to create an unattributed background task")
		}
		scope = ExecutionScopeAssistant
	default:
		if requestedScope == ExecutionScopeAssistant {
			return "", fmt.Errorf("scope=assistant is only valid inside an assistant session")
		}
		if requestedScope == ExecutionScopeProject {
			return "", fmt.Errorf("scope=project requires project_path")
		}
		scope = ExecutionScopeSession
	}

	// 3. 会话绑定守卫：只有「回当前会话」的任务才需要检查；
	// 项目任务有自己的专属执行会话，不会被已有绑定串味。
	if scope != ExecutionScopeProject && sessionID != "" && t.scheduler != nil && t.scheduler.Store() != nil {
		bound, err := t.scheduler.Store().HasSessionBinding(ws, sessionID)
		if err != nil {
			return "", fmt.Errorf("failed to verify session automation binding: %w", err)
		}
		if bound {
			return "", fmt.Errorf("%w: start a new chat to create another scheduled automation", ErrBoundSessionConflict)
		}
	}

	permMode := ""
	var modelSel *ModelSelection
	if scope == ExecutionScopeProject {
		// 项目任务用目标项目的默认档位/模型；绝不能继承助手会话的 yolo。
		if target != nil {
			permMode = strings.TrimSpace(target.PermissionMode)
			modelSel = target.Model.Clone()
		}
		if permMode == "" && t.contextCapture != nil && t.contextCapture.PermissionForSession != nil {
			permMode = t.contextCapture.PermissionForSession("", ws)
		}
	} else if t.contextCapture != nil {
		if t.contextCapture.PermissionForSession != nil {
			permMode = t.contextCapture.PermissionForSession(sessionID, ws)
		}
		if t.contextCapture.ModelForSession != nil {
			modelSel = t.contextCapture.ModelForSession(sessionID, ws)
		}
	}

	if template == "" {
		if strings.TrimSpace(in.Prompt) == "" {
			return "", fmt.Errorf("prompt cannot be empty unless template is set")
		}
		if err := rejectInternalPathPrompt(in.Prompt); err != nil {
			return "", err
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
		ExecutionScope:  scope,
		Template:        template,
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
		ProjectID:       projectID,
		OriginSessionID: sessionID,
	}

	auto, err := t.scheduler.CreateAutomation(opts)
	if err != nil {
		if errors.Is(err, ErrAutomationCreateLimit) {
			return "", fmt.Errorf("%w: %v", tools.ErrLockTurnTools, err)
		}
		return "", fmt.Errorf("failed to create automation: %w", err)
	}

	targetLabel := "当前会话"
	if projectID != "" {
		targetLabel = projectID
		if target != nil && strings.TrimSpace(target.Path) != "" {
			targetLabel += " (" + target.Path + ")"
		}
	}
	if scope == ExecutionScopeProject {
		targetLabel += " · 专属执行任务"
	} else if scope == ExecutionScopeAssistant {
		targetLabel = "助手主会话"
	}
	return fmt.Sprintf("Successfully scheduled automation [%s] %q (%s).\nTarget: %s\nNext run: %s",
		auto.ID, auto.Title, DescribeSchedule(auto), targetLabel, auto.NextRun.Format(time.RFC3339)), nil
}

// rejectInternalPathPrompt 拦住「让后台模型直接操作应用内部数据库/记忆目录」
// 的提示词。这不是通用安全边界，而是把常见错误指回受控入口：项目记忆整理
// 用 template=memory-maintenance，普通项目工作用项目工具。
func rejectInternalPathPrompt(prompt string) error {
	lower := strings.ToLower(prompt)
	for _, needle := range []string{
		".cofellow/db.sqlite",
		".cofellow\\db.sqlite",
		"cofellow/db.sqlite",
		"cofellow\\db.sqlite",
		"memories/projects/",
		"memories\\projects\\",
	} {
		if strings.Contains(lower, needle) {
			return fmt.Errorf("automation prompt must not access app internal storage directly (%q); "+
				"use template=%s for project memory maintenance, or a project-scoped tool", needle, TemplateMemoryMaintenance)
		}
	}
	return nil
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
		Description:    "列出当前工作空间中的自动化任务，以及本会话创建的跨项目任务（只读）；项目任务会显示 Project。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
	}
}

func (t *CronListTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	byID := make(map[string]*Automation)
	add := func(list []*Automation) {
		for _, a := range list {
			if a != nil {
				byID[a.ID] = a
			}
		}
	}
	add(t.scheduler.Store().ListByWorkspace(t.workspacePath))
	// 助手创建跨项目任务后，工作区过滤会让它看不见自己的任务；
	// 把「本会话创建」的任务补进来，只读展示，不扩大写权限。
	add(t.scheduler.Store().ListByOriginSession(tools.SessionFromContext(ctx)))
	if len(byID) == 0 {
		return "No automations scheduled in workspace.", nil
	}
	list := make([]*Automation, 0, len(byID))
	for _, a := range byID {
		list = append(list, a)
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].CreatedAt.Before(list[j].CreatedAt) })

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Active Automations (%d):\n", len(list)))
	for _, a := range list {
		nextStr := "—"
		if !a.NextRun.IsZero() {
			nextStr = a.NextRun.Format("2006-01-02 15:04:05")
		}
		project := strings.TrimSpace(a.ProjectID)
		if project == "" {
			project = "unassigned"
		}
		sb.WriteString(fmt.Sprintf("- [%s] %q | Project: %s | Schedule: %s | Status: %s | Runs: %d | Next: %s\n",
			a.ID, a.Title, project, DescribeSchedule(a), a.Status, a.RunCount, nextStr))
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
	if in.Prompt != nil {
		if err := rejectInternalPathPrompt(*in.Prompt); err != nil {
			return "", err
		}
		if existing, ok := t.scheduler.Store().Get(in.ID); ok && existing.Template != "" {
			return "", fmt.Errorf("template tasks do not accept prompt updates; change the schedule or recreate the task")
		}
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
