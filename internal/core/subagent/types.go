package subagent

import (
	"sync"
	"time"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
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

// SubagentUsage 是一次子智能体执行的用量汇总（多次续跑累加）。
//
// 字段与 TurnLoop.LastTurnDetail 对齐，只在内存与快照中使用；
// 父模型通过 hand-back 的 <usage> 块看到它（对齐原版 formatAgentUsage）。
type SubagentUsage struct {
	InputTokens  int `json:"inputTokens,omitempty"`
	OutputTokens int `json:"outputTokens,omitempty"`
	TotalTokens  int `json:"totalTokens,omitempty"`
	// ToolCalls 是工具调用次数（原版 tool_uses）。
	ToolCalls  int    `json:"toolUses,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	ProviderID string `json:"providerId,omitempty"`
	ModelID    string `json:"modelId,omitempty"`
}

// IsZero 报告用量是否完全未采集（不渲染 <usage> 块）。
func (u SubagentUsage) IsZero() bool {
	return u.InputTokens == 0 && u.OutputTokens == 0 && u.TotalTokens == 0 &&
		u.ToolCalls == 0 && u.DurationMs == 0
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
	// WorkspacePath / ProjectRoot 是派生时父轮的执行目录与项目根，
	// 续跑（SendMessage）据此重新解析项目专属的规格与技能。
	WorkspacePath string `json:"workspace_path,omitempty"`
	ProjectRoot   string `json:"project_root,omitempty"`
	// NotifyOnComplete 标记本次执行完成后是否回投通知（后台派发为 true）。
	NotifyOnComplete bool `json:"-"`
	// Steps / RecentTools / StreamedText 是事件镜像产生的进度快照，
	// 只用于展示与 TaskOutput，不参与子代理自身的推理。
	Steps        int      `json:"steps,omitempty"`
	RecentTools  []string `json:"recent_tools,omitempty"`
	StreamedText string   `json:"-"`
	// Usage 是跨续跑累加的用量（TaskOutput 与 hand-back 展示）。
	Usage SubagentUsage `json:"usage,omitempty"`

	mu       sync.RWMutex
	doneChan chan struct{}
	// modelSelection 是本次实例解析出的模型身份（规格覆盖或父轮继承）。
	// SendMessage 续跑必须沿用同一个模型：续跑换模型等于中途换了执行者，
	// 历史里的推理与工具结果会在另一个模型上被重新解读。不参与序列化：
	// 冷恢复拿不到它时会退回 ctx 里的父轮模型（见 SendMessage）。
	modelSelection *ModelSelection
	// currentLoop 是本次执行所用的子循环；运行中 SendMessage 据此投递引导。
	// 只在 Status == running 期间非 nil，受 mu 保护，轮次结束时清空。
	currentLoop *loop.TurnLoop
	// lastProgressAt 是最后一次真实进度的时刻（模型步完成 / 工具开始或结束）。
	// 停滞监听按它判断「多久没动了」；轮次启动时重置。
	lastProgressAt time.Time
	// permissionWaiting 表示当前正阻塞在用户审批上。等待用户不是停滞：
	// 监听必须跳过，否则会在用户还没看到弹窗时就催「子代理卡住了」。
	permissionWaiting bool
	// stopInitiator 记录「谁把这次执行停下的」：user（胶囊/App 停止）或 model
	// （TaskStop）。它决定 killed 通知的措辞，也是「该不该回投通知」的依据：
	// 被显式停止必须告诉父模型；应用退出等系统路径不写它，保持静默。
	// 与下面对齐原版 SubagentStopOptions.initiator。
	stopInitiator string
}

// 停止者取值，语义对齐原版 SubagentStopOptions.initiator。
const (
	// StopInitiatorUser 是用户主动停止（活跃胶囊的停止按钮、App 侧停止请求）。
	StopInitiatorUser = "user"
	// StopInitiatorModel 是模型自己调 TaskStop 停止。
	StopInitiatorModel = "model"
)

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

// noteProgress 记录一次真实进度（模型步完成 / 工具开始或结束）。
// 停滞监听据此判断空闲时长，进度发生即重置退避。
func (inst *SubagentInstance) noteProgress() {
	inst.mu.Lock()
	inst.lastProgressAt = time.Now()
	inst.mu.Unlock()
}

// lastProgress 返回最后一次进度的时刻；从未记录时返回创建时间。
func (inst *SubagentInstance) lastProgress() time.Time {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	if inst.lastProgressAt.IsZero() {
		return inst.CreatedAt
	}
	return inst.lastProgressAt
}

// setPermissionWaiting 标记/清除「正在等用户审批」。
func (inst *SubagentInstance) setPermissionWaiting(waiting bool) {
	inst.mu.Lock()
	inst.permissionWaiting = waiting
	if !waiting {
		// 审批结束也算一次进度：用户刚答完，不该立刻被判停滞。
		inst.lastProgressAt = time.Now()
	}
	inst.mu.Unlock()
}

// isPermissionWaiting 报告实例是否阻塞在审批上。
func (inst *SubagentInstance) isPermissionWaiting() bool {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	return inst.permissionWaiting
}

// usageSnapshot 返回用量副本（调用方不持有实例锁）。
func (inst *SubagentInstance) usageSnapshot() SubagentUsage {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	return inst.Usage
}

// addUsage 把一轮的用量累加到实例上。
//
// 续跑会开启新的 TurnLoop，因此每次完成后追加而不是覆盖：
// TaskOutput 与 hand-back 展示的是「这个子代理总共花了多少」。
func (inst *SubagentInstance) addUsage(detail types.TurnUsageRecord) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	u := inst.Usage
	u.InputTokens += detail.InputTokens
	u.OutputTokens += detail.OutputTokens
	u.TotalTokens += detail.TotalTokens
	u.ToolCalls += detail.ToolCalls
	u.DurationMs += detail.DurationMs
	if n := len(detail.Steps); n > 0 {
		last := detail.Steps[n-1]
		if last.ModelID != "" {
			u.ModelID = last.ModelID
		}
		if last.ProviderID != "" {
			u.ProviderID = last.ProviderID
		}
	}
	inst.Usage = u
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
	// WorkspacePath 是派生它的那一轮的执行目录，由 AgentTool 从 ctx 取。
	// 它是**按轮次**而不是管理器全局的：父会话 A 在项目 A 跑、运行时的
	// 全局绑定可能已经切到项目 B，子代理必须跟随父轮而不是最后切换的项目。
	// 同样不从模型输入反序列化，避免模型把写入引到别的目录。
	WorkspacePath string `json:"-"`
	// ProjectRoot 是该轮所属的项目主目录，用来按项目过滤 workspace 作用域的
	// MCP/插件工具（worktree 会话的执行目录不同于项目根）。
	ProjectRoot string `json:"-"`
	// Registry 是父轮的工具注册表快照（含插件/MCP 工具）。子代理以它为
	// baseRegistry 再做 spec 的 allow/deny 过滤，不能退回只有内置工具的全局表。
	Registry *tools.Registry `json:"-"`
	// ParentModel 是发起本轮的那一轮实际使用的模型，由 AgentTool 从 ctx 注入。
	// 规格没有显式模型覆盖时，子代理继承它而不是运行时全局默认——会话可以
	// 早就切到别的模型了，不继承就会把子任务挪到全局模型上执行。
	// 不从模型输入反序列化（json:"-"），避免模型自己指定模型绕过用户配置。
	ParentModel ModelSelection `json:"-"`
	// ParentSink 是父轮次的事件 sink：子代理进度经它镜像到父会话事件流
	// （ACP 的 subagent_update 依赖它）。由 AgentTool 从 ctx 取出，
	// 不从模型输入反序列化。
	ParentSink types.TurnSink `json:"-"`
	// NotifyOnComplete 决定完成后是否向父会话发送通知。
	// 后台派发为 true；SendMessage 续跑为 false（结果已同步返回调用方）。
	NotifyOnComplete bool `json:"-"`
}
