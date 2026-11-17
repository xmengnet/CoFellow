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
	SessionID      string `json:"session_id,omitempty"`
	// TimeoutMinutes 单次执行超时；0 表示默认 15 分钟。
	TimeoutMinutes int `json:"timeout_minutes,omitempty"`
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
}
