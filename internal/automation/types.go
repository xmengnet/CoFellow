package automation

import "time"

// AutomationStatus 自动化任务状态
type AutomationStatus string

const (
	StatusActive    AutomationStatus = "active"
	StatusPaused    AutomationStatus = "paused"
	StatusCompleted AutomationStatus = "completed"
	StatusFailed    AutomationStatus = "failed"
)

// Automation 持续调度/自动化任务定义与运行状态
type Automation struct {
	ID              string           `json:"id"`
	Title           string           `json:"title"`
	Prompt          string           `json:"prompt"`
	Recurring       bool             `json:"recurring"`
	DelayMinutes    int              `json:"delay_minutes,omitempty"`
	IntervalMinutes int              `json:"interval_minutes,omitempty"`
	Cron            string           `json:"cron,omitempty"`
	MaxRuns         int              `json:"max_runs,omitempty"`
	RunCount        int              `json:"run_count"`
	NextRun         time.Time        `json:"next_run"`
	LastRun         *time.Time       `json:"last_run,omitempty"`
	LastOutput      string           `json:"last_output,omitempty"`
	LastError       string           `json:"last_error,omitempty"`
	Status          AutomationStatus `json:"status"`
	CreatedAt       time.Time        `json:"created_at"`
	// PermissionMode / WorkspacePath / SessionID 决定 unattended 执行时的权限与上下文归属。
	PermissionMode string `json:"permission_mode,omitempty"`
	WorkspacePath  string `json:"workspace_path,omitempty"`
	// SessionID 是任务**自己的**执行会话（首次执行时创建，之后复用）。
	SessionID string `json:"session_id,omitempty"`
	// OriginSessionID 是**创建该任务的会话**（用户当时正在聊的那个）。
	// 结果默认回投到这里，而不是任务自己的执行会话——
	// 否则用户在对话里建了定时任务，结果却出现在一个陌生的「自动化 · xxx」任务里。
	// 只能由执行期 ctx 捕获，模型无法指定（kernel-ui-decoupling-spec.md §4.1.1）。
	OriginSessionID string `json:"origin_session_id,omitempty"`
	// TimeoutMinutes 单次执行超时；0 表示默认 15 分钟。
	TimeoutMinutes int `json:"timeout_minutes,omitempty"`
}

// Clone 返回任务的独立快照（副本）。
//
// 修复数据竞态（known-issues §2）：Store 之前把活指针交给读方，
// executeTask 在任务协程里直接改字段（LastRun/Status/RunCount/...），
// 与读方（测试轮询 / List 展示 / 调度扫描）并发访问同一对象，-race 稳定报红。
// 快照语义：Store 内部对象只被整体替换（Add/Update），不被原地改写；
// 读方拿到的永远是独立副本，写方在自己的副本上改完再 Update 提交。
func (a *Automation) Clone() *Automation {
	if a == nil {
		return nil
	}
	cp := *a
	if a.LastRun != nil {
		t := *a.LastRun
		cp.LastRun = &t
	}
	return &cp
}

// CreateOptions 创建自动化任务的选项
type CreateOptions struct {
	Title           string `json:"title"`
	Prompt          string `json:"prompt"`
	Recurring       bool   `json:"recurring"`
	DelayMinutes    int    `json:"delay_minutes,omitempty"`
	IntervalMinutes int    `json:"interval_minutes,omitempty"`
	Cron            string `json:"cron,omitempty"`
	MaxRuns         int    `json:"max_runs,omitempty"`
	PermissionMode  string `json:"permission_mode,omitempty"`
	WorkspacePath   string `json:"workspace_path,omitempty"`
	TimeoutMinutes  int    `json:"timeout_minutes,omitempty"`
	// OriginSessionID 由执行期 ctx 填充（不是模型入参），标记「哪个会话创建了它」。
	OriginSessionID string `json:"origin_session_id,omitempty"`
}
