package subagent

import (
	"sync"
	"time"
	"zcode-go/internal/core/types"
)

// SubagentType 子智能体类型定义
type SubagentType string

const (
	TypeGeneralPurpose SubagentType = "general-purpose"
	TypeExplore        SubagentType = "explore"
	TypeCodeSearch     SubagentType = "code-search"
)

// SubagentStatus 子智能体生命周期状态
type SubagentStatus string

const (
	StatusPending   SubagentStatus = "pending"
	StatusRunning   SubagentStatus = "running"
	StatusCompleted SubagentStatus = "completed"
	StatusFailed    SubagentStatus = "failed"
)

// SubagentSpec 子智能体规格定义 (角色/工具白名单/系统提示词)
type SubagentSpec struct {
	Type         SubagentType `json:"type"`
	Description  string       `json:"description"`
	SystemPrompt string       `json:"system_prompt"`
	AllowedTools []string     `json:"allowed_tools,omitempty"` // 为空表示继承父级所有安全工具
	MaxSteps     int          `json:"max_steps,omitempty"`
}

// SubagentInstance 子智能体运行时实例
type SubagentInstance struct {
	ID          string               `json:"id"`
	Type        SubagentType         `json:"type"`
	Description string               `json:"description"`
	Status      SubagentStatus       `json:"status"`
	Prompt      string               `json:"prompt"`
	FinalReport string               `json:"final_report,omitempty"`
	Error       string               `json:"error,omitempty"`
	History     []types.ModelMessage `json:"history,omitempty"`
	CreatedAt   time.Time            `json:"created_at"`
	FinishedAt  *time.Time           `json:"finished_at,omitempty"`
	// ParentCallID 是派生该实例的父级工具调用 ID（来自 tools.CallIDFromContext）。
	// UI 用它把子代理进度挂到「发送 Agent 那次调用」的工具卡上；为空说明
	// 实例不是经调度器派生的（例如 CLI 直接调用 Manager）。
	ParentCallID string `json:"parent_call_id,omitempty"`
	// Steps / RecentTools / StreamedText 是事件镜像产生的进度快照，
	// 只用于展示与 TaskOutput，不参与子代理自身的推理。
	Steps        int      `json:"steps,omitempty"`
	RecentTools  []string `json:"recent_tools,omitempty"`
	StreamedText string   `json:"-"`

	mu       sync.RWMutex
	doneChan chan struct{}
}

// Done 返回等待子智能体完成的只读通道
func (inst *SubagentInstance) Done() <-chan struct{} {
	return inst.doneChan
}

// GetStatus 获取当前状态
func (inst *SubagentInstance) GetStatus() SubagentStatus {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	return inst.Status
}

// GetReport 获取最终交付报告
func (inst *SubagentInstance) GetReport() (string, string) {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	return inst.FinalReport, inst.Error
}

// SpawnOptions 子智能体启动参数
type SpawnOptions struct {
	Description     string       `json:"description"`
	Prompt          string       `json:"prompt"`
	SubagentType    SubagentType `json:"subagent_type"`
	RunInBackground bool         `json:"run_in_background"`
	// ParentCallID 是派生本实例的父级工具调用 ID，由 AgentTool 从 ctx 读取填入。
	ParentCallID string `json:"-"`
}
