package automation

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// AutomationCreateLimit 单个本地任务索引允许保留的定时任务定义总数（全状态合计）。
	AutomationCreateLimit = 20
	// AutomationCreateLimitErrorCode 供各入口识别的稳定上限错误码。
	AutomationCreateLimitErrorCode = "AUTOMATION_CREATE_LIMIT_REACHED"

	// DefaultMisfireGrace 循环任务错过触发窗口的宽限期，超出后记 skipped 不补跑。
	DefaultMisfireGrace = 5 * time.Minute
	// DefaultClaimStale 认领锁过期回收阈值（持有者异常退出后允许接管）。
	DefaultClaimStale = 10 * time.Minute
	// DispatchMaxAttempts 派发瞬时失败的最大重试次数。
	DispatchMaxAttempts = 5
	// DispatchRetryBase 派发失败退避基数。
	DispatchRetryBase = 30 * time.Second
	// DispatchRetryCap 派发失败退避上限。
	DispatchRetryCap = 15 * time.Minute
	// DefaultExecutionTimeout 单次任务默认超时时间。
	DefaultExecutionTimeout = 15 * time.Minute
	// DefaultMaxConcurrentRuns 定时调度默认并发上限。
	DefaultMaxConcurrentRuns = 2
	// MaxSessionInterval 自定义间隔规则允许的最大间隔值（1..200）。
	MaxSessionInterval = 200
	// MaxRelativeDelayMinutes 相对延迟允许的最大分钟数（一年）。
	MaxRelativeDelayMinutes = 525600
	// MaxOffPeakQueueActive 闲时队列允许保留的最大非终态任务数，防止批量打爆进程。
	MaxOffPeakQueueActive = 100
)

var (
	// ErrAutomationCreateLimit 创建数量达到 20 条全局上限。
	ErrAutomationCreateLimit = fmt.Errorf("[%s] 最多只能保留 %d 个定时任务，请先删除不需要的任务后再试",
		AutomationCreateLimitErrorCode, AutomationCreateLimit)
	// ErrStaleOneShotSchedule 一次性日历任务目标时间刚过去且超出补跑宽限。
	ErrStaleOneShotSchedule = errors.New("stale one-shot schedule")
	// ErrAutomationNotFound 指定自动化任务不存在（或不属于当前工作区）。
	ErrAutomationNotFound = errors.New("automation not found")
	// ErrInvalidLifecycle 非法生命周期流转（如对终态任务做 toggle/pause）。
	ErrInvalidLifecycle = errors.New("invalid lifecycle transition")
	// ErrAutomationRunning 任务正在执行中（single-flight 冲突）。
	ErrAutomationRunning = errors.New("automation is already running")
	// ErrBoundSessionConflict 当前会话已绑定自动化任务，禁止再创建。
	ErrBoundSessionConflict = errors.New("session is already bound to a scheduled automation")
	// ErrRecursionDenied 执行轮禁止调用自动化写工具。
	ErrRecursionDenied = errors.New("mutation tool is not allowed during automation execution turn")
)

// AutomationStatus 自动化任务生命周期状态。
type AutomationStatus string

const (
	StatusActive    AutomationStatus = "active"
	StatusPaused    AutomationStatus = "paused"
	StatusCompleted AutomationStatus = "completed"
	StatusFailed    AutomationStatus = "failed"
)

// DispatchStatus 单条任务当前的派发状态（诊断与退避用）。
type DispatchStatus string

const (
	DispatchIdle       DispatchStatus = "idle"
	DispatchClaimed    DispatchStatus = "claimed"
	DispatchDispatched DispatchStatus = "dispatched"
	DispatchFailed     DispatchStatus = "failed_to_dispatch"
)

// RunTrigger 触发来源。
type RunTrigger string

const (
	TriggerSchedule RunTrigger = "schedule"
	TriggerManual   RunTrigger = "manual"
)

// RunDispatchStatus 单次 run 的派发状态。
type RunDispatchStatus string

const (
	RunDispatchClaimed    RunDispatchStatus = "claimed"
	RunDispatchDispatched RunDispatchStatus = "dispatched"
	RunDispatchFailed     RunDispatchStatus = "failed_to_dispatch"
	RunDispatchSkipped    RunDispatchStatus = "skipped"
)

// RunOutcome 单次 run 的真实执行终态。
type RunOutcome string

const (
	OutcomeRunning   RunOutcome = "running"
	OutcomeSucceeded RunOutcome = "succeeded"
	OutcomeFailed    RunOutcome = "failed"
	OutcomeStopped   RunOutcome = "stopped"
)

// ScheduleUnit 结构化调度规则周期单位。
type ScheduleUnit string

const (
	UnitMinute  ScheduleUnit = "minute"
	UnitHourly  ScheduleUnit = "hourly"
	UnitDaily   ScheduleUnit = "daily"
	UnitWeekly  ScheduleUnit = "weekly"
	UnitMonthly ScheduleUnit = "monthly"
	UnitYearly  ScheduleUnit = "yearly"
)

// ScheduleRule 结构化重复调度规则；存在时作为计算下次触发时间的权威来源。
type ScheduleRule struct {
	Unit        ScheduleUnit `json:"unit"`
	Interval    int          `json:"interval"`
	Hour        int          `json:"hour"`
	Minute      int          `json:"minute"`
	AnchorAt    int64        `json:"anchor_at"` // Unix 毫秒时间戳
	Weekdays    []int        `json:"weekdays,omitempty"`
	MonthDays   []int        `json:"month_days,omitempty"`
	Months      []int        `json:"months,omitempty"`
	MonthlyMode string       `json:"monthly_mode,omitempty"` // "date" | "weekday"
}

// Clone 返回 ScheduleRule 的深拷贝。
func (r *ScheduleRule) Clone() *ScheduleRule {
	if r == nil {
		return nil
	}
	cp := *r
	if r.Weekdays != nil {
		cp.Weekdays = append([]int(nil), r.Weekdays...)
	}
	if r.MonthDays != nil {
		cp.MonthDays = append([]int(nil), r.MonthDays...)
	}
	if r.Months != nil {
		cp.Months = append([]int(nil), r.Months...)
	}
	return &cp
}

// ModelSelection 固化的模型与思考档位快照。
type ModelSelection struct {
	ProviderID     string `json:"provider_id,omitempty"`
	ModelID        string `json:"model_id,omitempty"`
	ReasoningLevel string `json:"reasoning_level,omitempty"`
}

// Clone 返回 ModelSelection 的独立副本。
func (m *ModelSelection) Clone() *ModelSelection {
	if m == nil {
		return nil
	}
	cp := *m
	return &cp
}

// IsValid 判断模型选择是否有效（providerId 与 modelId 均非空）。
func (m *ModelSelection) IsValid() bool {
	return m != nil && strings.TrimSpace(m.ProviderID) != "" && strings.TrimSpace(m.ModelID) != ""
}

// 执行归属：决定结果写进哪个会话。
//
//   - session：复用创建任务的会话（原行为，正常项目对话内创建）；
//   - project：在任务所属项目里新建/复用专属执行会话。助手主会话不能作为
//     工作任务的执行现场，所有「活儿」都走这个 scope；
//   - assistant：复用助手主会话，只用于助手自己的提醒/日程。
const (
	ExecutionScopeSession   = "session"
	ExecutionScopeProject   = "project"
	ExecutionScopeAssistant = "assistant"
)

// 内置任务模板。模板任务不依赖模型自己写 prompt，执行器按模板走受控流程。
const (
	// TemplateMemoryMaintenance 是「整理项目记忆」：读取项目最近会话，经
	// MemoryExtractor 提炼后写入项目记忆库，不碰 db.sqlite，也不手改记忆文件。
	TemplateMemoryMaintenance = "memory-maintenance"
)

// NormalizeExecutionScope 收敛执行归属；旧数据空值按 session 处理。
func NormalizeExecutionScope(scope string) string {
	switch strings.TrimSpace(scope) {
	case ExecutionScopeProject:
		return ExecutionScopeProject
	case ExecutionScopeAssistant:
		return ExecutionScopeAssistant
	default:
		return ExecutionScopeSession
	}
}

// NormalizeTemplate 收敛内置模板名；未知模板返回空串。
func NormalizeTemplate(name string) string {
	switch strings.TrimSpace(name) {
	case TemplateMemoryMaintenance:
		return TemplateMemoryMaintenance
	default:
		return ""
	}
}

// TemplatePrompt 返回模板任务的固定指令。模板执行器不依赖这段文本，但
// Automation.Prompt 仍需要一个可读的占位，供列表/编辑页展示与旧客户端兼容。
func TemplatePrompt(template string) string {
	switch NormalizeTemplate(template) {
	case TemplateMemoryMaintenance:
		return "整理本项目长期记忆：读取最近会话，提炼值得长期保留的事实，合并重复与过期条目。"
	default:
		return ""
	}
}

// Automation 持续调度/自动化任务定义、调度状态与运行摘要。
type Automation struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
	// ExecutionScope 决定结果写回哪个会话；空值/ session 是旧行为。
	ExecutionScope string `json:"execution_scope,omitempty"`
	// Template 是内置任务模板；非空时由执行器按模板运行，Prompt 仅作展示。
	Template          string           `json:"template,omitempty"`
	Recurring         bool             `json:"recurring"`
	DelayMinutes      int              `json:"delay_minutes,omitempty"`
	IntervalMinutes   int              `json:"interval_minutes,omitempty"`
	Cron              string           `json:"cron,omitempty"`
	ScheduleRule      *ScheduleRule    `json:"schedule_rule,omitempty"`
	MaxRuns           int              `json:"max_runs,omitempty"`
	EndAt             *time.Time       `json:"end_at,omitempty"`
	RunCount          int              `json:"run_count"`
	ScheduledRunCount int              `json:"scheduled_run_count"`
	Enabled           bool             `json:"enabled"`
	Status            AutomationStatus `json:"status"`
	NextRun           time.Time        `json:"next_run"`
	LastRun           *time.Time       `json:"last_run,omitempty"`
	Running           bool             `json:"running"`
	ClaimedAt         *time.Time       `json:"claimed_at,omitempty"`
	DispatchStatus    DispatchStatus   `json:"dispatch_status,omitempty"`
	DispatchAttempts  int              `json:"dispatch_attempts,omitempty"`
	RetryAt           *time.Time       `json:"retry_at,omitempty"`
	LastOutput        string           `json:"last_output,omitempty"`
	LastError         string           `json:"last_error,omitempty"`
	PermissionMode    string           `json:"permission_mode,omitempty"`
	ModelSelection    *ModelSelection  `json:"model_selection,omitempty"`
	WorkspacePath     string           `json:"workspace_path,omitempty"`
	ProjectID         string           `json:"project_id,omitempty"`
	SessionID         string           `json:"session_id,omitempty"`
	OriginSessionID   string           `json:"origin_session_id,omitempty"`
	TimeoutMinutes    int              `json:"timeout_minutes,omitempty"`
	CreatedAt         time.Time        `json:"created_at"`
	UpdatedAt         time.Time        `json:"updated_at"`
}

// Clone 返回任务的独立快照（深拷贝指针与切片字段）。
func (a *Automation) Clone() *Automation {
	if a == nil {
		return nil
	}
	cp := *a
	if a.LastRun != nil {
		t := *a.LastRun
		cp.LastRun = &t
	}
	if a.EndAt != nil {
		t := *a.EndAt
		cp.EndAt = &t
	}
	if a.ClaimedAt != nil {
		t := *a.ClaimedAt
		cp.ClaimedAt = &t
	}
	if a.RetryAt != nil {
		t := *a.RetryAt
		cp.RetryAt = &t
	}
	cp.ScheduleRule = a.ScheduleRule.Clone()
	cp.ModelSelection = a.ModelSelection.Clone()
	return &cp
}

// AutomationRun 单次触发的幂等台账与执行历史记录。
type AutomationRun struct {
	RunID          string            `json:"run_id"`
	AutomationID   string            `json:"automation_id"`
	WorkspacePath  string            `json:"workspace_path,omitempty"`
	ScheduledAt    *time.Time        `json:"scheduled_at,omitempty"`
	Trigger        RunTrigger        `json:"trigger"`
	ModelSelection *ModelSelection   `json:"model_selection,omitempty"`
	DispatchStatus RunDispatchStatus `json:"dispatch_status"`
	Outcome        RunOutcome        `json:"outcome,omitempty"`
	SessionID      string            `json:"session_id,omitempty"`
	Output         string            `json:"output,omitempty"`
	Error          string            `json:"error,omitempty"`
	Attempts       int               `json:"attempts"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

// Clone 返回运行记录的独立快照。
func (r *AutomationRun) Clone() *AutomationRun {
	if r == nil {
		return nil
	}
	cp := *r
	if r.ScheduledAt != nil {
		t := *r.ScheduledAt
		cp.ScheduledAt = &t
	}
	cp.ModelSelection = r.ModelSelection.Clone()
	return &cp
}

// CreateOptions 创建自动化任务的领域入参（PermissionMode / OriginSessionID / WorkspacePath / ModelSelection 均由宿主注入）。
type CreateOptions struct {
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
	// ExecutionScope 由宿主按目标选择；模型不能通过工具入参直接指定 assistant。
	ExecutionScope string `json:"execution_scope,omitempty"`
	// Template 是内置任务模板名；非空时 Prompt 会被模板固定指令覆盖。
	Template        string          `json:"template,omitempty"`
	Recurring       bool            `json:"recurring"`
	DelayMinutes    int             `json:"delay_minutes,omitempty"`
	IntervalMinutes int             `json:"interval_minutes,omitempty"`
	Cron            string          `json:"cron,omitempty"`
	IntervalUnit    ScheduleUnit    `json:"interval_unit,omitempty"`
	Interval        int             `json:"interval,omitempty"`
	ScheduleRule    *ScheduleRule   `json:"schedule_rule,omitempty"`
	MaxRuns         int             `json:"max_runs,omitempty"`
	EndAt           *time.Time      `json:"end_at,omitempty"`
	PermissionMode  string          `json:"permission_mode,omitempty"`
	ModelSelection  *ModelSelection `json:"model_selection,omitempty"`
	WorkspacePath   string          `json:"workspace_path,omitempty"`
	ProjectID       string          `json:"project_id,omitempty"`
	TimeoutMinutes  int             `json:"timeout_minutes,omitempty"`
	OriginSessionID string          `json:"origin_session_id,omitempty"`
}

// UpdateOptions 编辑自动化任务定义的可选变更集。
type UpdateOptions struct {
	Title  *string
	Prompt *string
	Cron   *string
	// DelayMinutes 把任务改为「从现在起 N 分钟后执行一次」。
	// 与 Cron / IntervalUnit / ScheduleRule 互斥：一次性语义是确定目标时刻，
	// 不能和周期规则共存。
	DelayMinutes        *int
	IntervalUnit        *ScheduleUnit
	Interval            *int
	ScheduleRule        *ScheduleRule
	ClearScheduleRule   bool
	Recurring           *bool
	MaxRuns             *int
	ClearMaxRuns        bool
	EndAt               *time.Time
	ClearEndAt          bool
	PermissionMode      *string
	ModelSelection      *ModelSelection
	ClearModelSelection bool
	// ProjectID / WorkspacePath 重新绑定任务归属。
	//
	// 绑定项目时 WorkspacePath 必须是该项目根的解析结果（由宿主传入），
	// 两者因此总是一起变更，不会出现「项目是 A、工作区是 B」。
	// 改归属会让已绑定的执行会话失效（它属于旧工作区），Store 会清空 SessionID，
	// 下次执行按新工作区重建会话。
	ProjectID     *string
	WorkspacePath *string
	// ExecutionScope 允许把任务从「跟随会话」改为「项目专属」或反之。
	// 为空表示不变；改项目归属时宿主会一起提交。
	ExecutionScope *string
	TimeoutMinutes *int
}
