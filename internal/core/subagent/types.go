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
	// StatusKilled 是「被显式停止」的终态（用户 TaskStop、停止本轮级联取消）。
	// 与 StatusFailed 分开：失败说明子代理自己跑挂了，被停止说明是调用方主动收手，
	// UI 与父模型对这两者的处理不同（前者该排查，后者是预期行为）。
	StatusKilled SubagentStatus = "killed"
)

// ModelSelection 定义按角色或规格覆盖的模型参数
type ModelSelection struct {
	ProviderID string `json:"providerId,omitempty"`
	ModelID    string `json:"modelId,omitempty"`
	Reasoning  string `json:"reasoning,omitempty"`
}

const (
	ScopeBuiltin   = "built-in"
	ScopeUser      = "user"
	ScopeWorkspace = "workspace"

	SourceBuiltin = "built-in"
	SourceUser    = "user"
	SourcePlugin  = "plugin"
)

// SubagentSpec 子智能体规格定义 (角色/工具白名单/系统提示词)
type SubagentSpec struct {
	ID              string       `json:"id,omitempty"`
	Name            string       `json:"name,omitempty"`
	Type            SubagentType `json:"type"`
	Description     string       `json:"description"`
	SystemPrompt    string       `json:"system_prompt"`
	Color           string       `json:"color,omitempty"`
	AllowedTools    []string     `json:"allowed_tools,omitempty"` // 为空表示继承父级所有安全工具
	DisallowedTools []string     `json:"disallowed_tools,omitempty"`
	// MaxSteps 是子代理的步数提醒阈值，不是硬上限：超过后子代理只收到
	// 一次「该收尾了」的提醒，仍可继续工作（与主循环同一语义）。
	MaxSteps       int             `json:"max_steps,omitempty"`
	InjectAgentsMd *bool           `json:"inject_agents_md,omitempty"` // 默认 true
	ModelSelection *ModelSelection `json:"model_selection,omitempty"`
	Scope          string          `json:"scope,omitempty"`
	Source         string          `json:"source,omitempty"`
	Enabled        bool            `json:"enabled"`
	ReadOnly       bool            `json:"read_only"`
	Path           string          `json:"path,omitempty"`
	Skills         []string        `json:"skills,omitempty"`
	PermissionMode string          `json:"permission_mode,omitempty"`
	// Background 表示该规格派发的实例一律后台运行（frontmatter `background: true`）。
	// 与全局 alwaysBackground 设置的关系是「或」：任一为真即后台。
	Background bool `json:"background,omitempty"`
}

// ShouldInjectAgentsMd 返回是否应该注入工作区 AGENTS.md（默认 true）
func (s *SubagentSpec) ShouldInjectAgentsMd() bool {
	return s.InjectAgentsMd == nil || *s.InjectAgentsMd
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
	// ParentSessionID 是父会话 ID；后台完成通知回投的目标。
	ParentSessionID string `json:"parent_session_id,omitempty"`
	// NotifyOnComplete 标记本次执行完成后是否回投通知（后台派发为 true）。
	NotifyOnComplete bool `json:"-"`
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
	// ParentSessionID 是父会话 ID：后台完成后把 task-notification 送回该会话。
	// 不从模型输入反序列化（json:"-"），避免模型伪造目标会话。
	ParentSessionID string `json:"-"`
	// NotifyOnComplete 决定完成后是否向父会话发送通知。
	// 后台派发为 true；SendMessage 续跑为 false（结果已同步返回调用方）。
	NotifyOnComplete bool `json:"-"`
}
