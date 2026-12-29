package acp

import "encoding/json"

// 本文件是 ACP v1 的协议类型。字段名与判别值严格照官方 schema，
// 不要「顺手改名」——客户端按这些字符串匹配。
//
// 设计取舍：session/update 的各个变体用**独立结构体**而不是一个
// 带全部可选字段的大结构体。原因是 `content` 在消息块里是单个
// ContentBlock、在 tool_call 里是数组，同一个 JSON 键两种形状，
// 塞进一个结构体只能退化成 json.RawMessage，丢掉类型安全。

// ProtocolVersion 是我们实现的 ACP 主版本。
const ProtocolVersion = 1

// ---------------------------------------------------------------------------
// initialize
// ---------------------------------------------------------------------------

// Implementation 是客户端/Agent 的自我描述。
type Implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

// FSCapabilities 声明客户端是否提供文件读写方法。
type FSCapabilities struct {
	ReadTextFile  bool `json:"readTextFile,omitempty"`
	WriteTextFile bool `json:"writeTextFile,omitempty"`
}

// AuthCapabilities 声明客户端能否在终端里跑 Agent 的登录流程。
type AuthCapabilities struct {
	Terminal bool `json:"terminal,omitempty"`
}

// ElicitationCapabilities 声明客户端支持的 elicitation 模式。
type ElicitationCapabilities struct {
	Form *struct{} `json:"form,omitempty"`
	URL  *struct{} `json:"url,omitempty"`
}

// ClientConfigOptionsCapabilities 声明客户端支持的配置项形态。
//
// boolean 形态必须显式声明后才可下发（规范要求），否则客户端可能不认识。
type ClientConfigOptionsCapabilities struct {
	Boolean *struct{} `json:"boolean,omitempty"`
}

// ClientSessionCapabilities 是客户端侧的会话能力（notices/compaction 等）。
type ClientSessionCapabilities struct {
	Notices       *struct{}                        `json:"notices,omitempty"`
	Compaction    *struct{}                        `json:"compaction,omitempty"`
	ConfigOptions *ClientConfigOptionsCapabilities `json:"configOptions,omitempty"`
}

// ClientCapabilities 是 initialize 请求里的客户端能力。
//
// 规范要求：**未声明即视为不支持**。所以所有能力都用指针/布尔，
// 缺省就是 false。
type ClientCapabilities struct {
	FS          *FSCapabilities            `json:"fs,omitempty"`
	Terminal    bool                       `json:"terminal,omitempty"`
	Auth        *AuthCapabilities          `json:"auth,omitempty"`
	Elicitation *ElicitationCapabilities   `json:"elicitation,omitempty"`
	Plan        *struct{}                  `json:"plan,omitempty"`
	Subagents   *struct{}                  `json:"subagents,omitempty"`
	Session     *ClientSessionCapabilities `json:"session,omitempty"`
}

// InitializeRequest 是 initialize 请求参数。
type InitializeRequest struct {
	ProtocolVersion    int                `json:"protocolVersion"`
	ClientCapabilities ClientCapabilities `json:"clientCapabilities"`
	ClientInfo         *Implementation    `json:"clientInfo,omitempty"`
}

// PromptCapabilities 声明 Agent 能接收哪些 prompt 内容块。
type PromptCapabilities struct {
	Image           bool `json:"image,omitempty"`
	Audio           bool `json:"audio,omitempty"`
	EmbeddedContext bool `json:"embeddedContext,omitempty"`
}

// MCPCapabilities 声明 Agent 支持哪些 MCP 传输。
type MCPCapabilities struct {
	HTTP bool `json:"http,omitempty"`
	SSE  bool `json:"sse,omitempty"`
}

// AgentSessionCapabilities 声明 Agent 支持的会话生命周期方法。
//
// 用 *struct{} 表示「支持」：规范里这些能力是空对象，省略/null 表示不支持。
type AgentSessionCapabilities struct {
	List                  *struct{} `json:"list,omitempty"`
	Delete                *struct{} `json:"delete,omitempty"`
	Resume                *struct{} `json:"resume,omitempty"`
	Close                 *struct{} `json:"close,omitempty"`
	Title                 *struct{} `json:"title,omitempty"`
	AdditionalDirectories *struct{} `json:"additionalDirectories,omitempty"`
	SystemPrompt          *struct{} `json:"systemPrompt,omitempty"`
	Options               *struct{} `json:"options,omitempty"`
}

// AgentAuthCapabilities 声明认证相关能力。
type AgentAuthCapabilities struct {
	Logout *struct{} `json:"logout,omitempty"`
	Status *struct{} `json:"status,omitempty"`
}

// AgentCapabilities 是 initialize 响应里的 Agent 能力。
type AgentCapabilities struct {
	LoadSession         bool                      `json:"loadSession,omitempty"`
	PromptCapabilities  *PromptCapabilities       `json:"promptCapabilities,omitempty"`
	MCPCapabilities     *MCPCapabilities          `json:"mcpCapabilities,omitempty"`
	SessionCapabilities *AgentSessionCapabilities `json:"sessionCapabilities,omitempty"`
	Auth                *AgentAuthCapabilities    `json:"auth,omitempty"`
}

// AuthMethod 是 Agent 广告的认证方式。
type AuthMethod struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Type        string   `json:"type,omitempty"` // 缺省 = "agent"
	Args        []string `json:"args,omitempty"`
	Env         []EnvVar `json:"env,omitempty"`
}

// InitializeResponse 是 initialize 响应。
type InitializeResponse struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentCapabilities AgentCapabilities `json:"agentCapabilities"`
	AgentInfo         *Implementation   `json:"agentInfo,omitempty"`
	AuthMethods       []AuthMethod      `json:"authMethods"`
}

// ---------------------------------------------------------------------------
// 内容块
// ---------------------------------------------------------------------------

// 内容块类型判别值。
const (
	ContentText         = "text"
	ContentImage        = "image"
	ContentAudio        = "audio"
	ContentResource     = "resource"
	ContentResourceLink = "resource_link"
)

// ContentBlock 是 prompt 与消息块的内容单元。
//
// 只实现我们真正会收发的类型：text / image / resource_link / resource。
// audio 声明为不支持（initialize 里不广告），收到时按 text 兜底或忽略。
type ContentBlock struct {
	Type     string            `json:"type"`
	Text     string            `json:"text,omitempty"`
	Data     string            `json:"data,omitempty"` // base64
	MIMEType string            `json:"mimeType,omitempty"`
	URI      string            `json:"uri,omitempty"`
	Name     string            `json:"name,omitempty"`
	Title    string            `json:"title,omitempty"`
	Desc     string            `json:"description,omitempty"`
	Size     *int64            `json:"size,omitempty"`
	Resource *EmbeddedResource `json:"resource,omitempty"`
}

// EmbeddedResource 是 resource 内容块里的内嵌资源。
type EmbeddedResource struct {
	URI      string `json:"uri"`
	Text     string `json:"text,omitempty"`
	Blob     string `json:"blob,omitempty"`
	MIMEType string `json:"mimeType,omitempty"`
}

// TextBlock 构造一个文本内容块。
func TextBlock(text string) ContentBlock {
	return ContentBlock{Type: ContentText, Text: text}
}

// ---------------------------------------------------------------------------
// 会话创建 / 加载
// ---------------------------------------------------------------------------

// EnvVar 是 MCP server 的环境变量。
type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// HTTPHeader 是 MCP server 的请求头。
type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MCPServer 是客户端要求 Agent 连接的 MCP server。
type MCPServer struct {
	Type    string       `json:"type,omitempty"` // "" / "stdio" / "http" / "sse"
	Name    string       `json:"name"`
	Command string       `json:"command,omitempty"`
	Args    []string     `json:"args,omitempty"`
	Env     []EnvVar     `json:"env,omitempty"`
	URL     string       `json:"url,omitempty"`
	Headers []HTTPHeader `json:"headers,omitempty"`
}

// SystemPrompt 是客户端追加/覆盖的系统提示词。
type SystemPrompt struct {
	Mode    string         `json:"mode"` // "append" | "override"
	Content []ContentBlock `json:"content"`
}

// SessionNewRequest 是 session/new 请求参数。
type SessionNewRequest struct {
	Cwd                   string         `json:"cwd"`
	MCPServers            []MCPServer    `json:"mcpServers"`
	AdditionalDirectories []string       `json:"additionalDirectories,omitempty"`
	SystemPrompt          *SystemPrompt  `json:"systemPrompt,omitempty"`
	ConfigOptions         []ConfigOption `json:"configOptions,omitempty"`
}

// SessionLoadRequest 是 session/load 与 session/resume 的请求参数。
type SessionLoadRequest struct {
	SessionID             string         `json:"sessionId"`
	Cwd                   string         `json:"cwd"`
	MCPServers            []MCPServer    `json:"mcpServers"`
	AdditionalDirectories []string       `json:"additionalDirectories,omitempty"`
	SystemPrompt          *SystemPrompt  `json:"systemPrompt,omitempty"`
	ConfigOptions         []ConfigOption `json:"configOptions,omitempty"`
}

// SessionNewResponse 是 session/new 响应。
type SessionNewResponse struct {
	SessionID     string            `json:"sessionId"`
	Modes         *SessionModeState `json:"modes,omitempty"`
	ConfigOptions []ConfigOption    `json:"configOptions,omitempty"`
}

// SessionLoadResponse 是 session/load 与 session/resume 的响应。
//
// 规范要求 setup 响应返回会话**实际生效**的 configOptions（客户端据此
// 校正自己发来的初始值），所以不能只回空对象：否则加载的会话在编辑器里
// 显示的是默认模型/档位，实际跑的却是会话记录里的另一套。
type SessionLoadResponse struct {
	Modes         *SessionModeState `json:"modes,omitempty"`
	ConfigOptions []ConfigOption    `json:"configOptions,omitempty"`
}

// SessionIDParams 是只带 sessionId 的请求参数（close/delete/cancel 等）。
type SessionIDParams struct {
	SessionID string `json:"sessionId"`
}

// ---------------------------------------------------------------------------
// 模式与配置项
// ---------------------------------------------------------------------------

// SessionMode 是一个可选的会话模式。
type SessionMode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// SessionModeState 是当前模式与可选模式集合。
type SessionModeState struct {
	CurrentModeID  string        `json:"currentModeId"`
	AvailableModes []SessionMode `json:"availableModes"`
}

// 配置项类别。规范只用于 UX 提示，客户端必须容忍未知值。
const (
	CategoryMode         = "mode"
	CategoryModel        = "model"
	CategoryModelConfig  = "model_config"
	CategorySpeed        = "speed"
	CategoryThoughtLevel = "thought_level"
)

// 配置项类型。
const (
	ConfigTypeSelect  = "select"
	ConfigTypeBoolean = "boolean"
)

// ConfigOptionValue 是 select 的一个候选值。
type ConfigOptionValue struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ConfigOption 是一个会话级配置项。
//
// CurrentValue 用 any：select 是 string，boolean 是 bool。
type ConfigOption struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Description  string              `json:"description,omitempty"`
	Category     string              `json:"category,omitempty"`
	Type         string              `json:"type,omitempty"`
	CurrentValue any                 `json:"currentValue"`
	Options      []ConfigOptionValue `json:"options,omitempty"`
}

// SetConfigOptionRequest 是 session/set_config_option 请求参数。
type SetConfigOptionRequest struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     any    `json:"value"`
	Type      string `json:"type,omitempty"`
}

// SetConfigOptionResponse 返回**完整**配置项集合（规范要求）。
type SetConfigOptionResponse struct {
	ConfigOptions []ConfigOption `json:"configOptions"`
}

// SetModeRequest 是 session/set_mode 请求参数（v1 兼容保留）。
type SetModeRequest struct {
	SessionID string `json:"sessionId"`
	ModeID    string `json:"modeId"`
}

// SetTitleRequest 是 session/set_title 请求参数。
type SetTitleRequest struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title"`
}

// SetTitleResponse 返回规范化后的标题。
type SetTitleResponse struct {
	Title string `json:"title"`
}

// ---------------------------------------------------------------------------
// 会话列表
// ---------------------------------------------------------------------------

// SessionListRequest 是 session/list 请求参数。
type SessionListRequest struct {
	Cwd    string `json:"cwd,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

// SessionInfo 是会话列表里的一项。
type SessionInfo struct {
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd,omitempty"`
	Title     string `json:"title,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// SessionListResponse 是 session/list 响应。
type SessionListResponse struct {
	Sessions   []SessionInfo `json:"sessions"`
	NextCursor string        `json:"nextCursor,omitempty"`
}

// ---------------------------------------------------------------------------
// prompt / cancel
// ---------------------------------------------------------------------------

// SessionPromptRequest 是 session/prompt 请求参数。
type SessionPromptRequest struct {
	SessionID string         `json:"sessionId"`
	Prompt    []ContentBlock `json:"prompt"`
}

// StopReason 是 prompt 结束原因。
type StopReason string

const (
	StopEndTurn     StopReason = "end_turn"
	StopMaxTokens   StopReason = "max_tokens"
	StopMaxTurnReqs StopReason = "max_turn_requests"
	StopRefusal     StopReason = "refusal"
	StopCancelled   StopReason = "cancelled"
)

// SessionPromptResponse 是 session/prompt 响应。
type SessionPromptResponse struct {
	StopReason StopReason `json:"stopReason"`
}

// ---------------------------------------------------------------------------
// session/update
// ---------------------------------------------------------------------------

// session/update 的变体判别值。
const (
	UpdateUserMessageChunk    = "user_message_chunk"
	UpdateAgentMessageChunk   = "agent_message_chunk"
	UpdateAgentThoughtChunk   = "agent_thought_chunk"
	UpdateToolCall            = "tool_call"
	UpdateToolCallUpdate      = "tool_call_update"
	UpdatePlan                = "plan"
	UpdateAvailableCommands   = "available_commands_update"
	UpdateCurrentMode         = "current_mode_update"
	UpdateConfigOption        = "config_option_update"
	UpdateSessionInfo         = "session_info_update"
	UpdateUsage               = "usage_update"
	UpdateNotice              = "notice"
	UpdateCompaction          = "compaction_update"
	UpdateSubagent            = "subagent_update"
	UpdateSessionMessage      = "session_message"
	UpdateSessionMessageChunk = "session_message_chunk"
)

// SessionUpdateParams 是 session/update 通知参数。
//
// Update 用 any：每个变体是独立结构体，各自带 sessionUpdate 判别字段。
type SessionUpdateParams struct {
	SessionID string `json:"sessionId"`
	Update    any    `json:"update"`
}

// MessageChunkUpdate 是 user/agent/thought 三种消息块。
type MessageChunkUpdate struct {
	SessionUpdate string       `json:"sessionUpdate"`
	MessageID     string       `json:"messageId,omitempty"`
	Content       ContentBlock `json:"content"`
}

// NewMessageChunk 构造消息块更新。
func NewMessageChunk(kind, messageID string, content ContentBlock) MessageChunkUpdate {
	return MessageChunkUpdate{SessionUpdate: kind, MessageID: messageID, Content: content}
}

// 工具调用类别。
const (
	ToolKindRead       = "read"
	ToolKindEdit       = "edit"
	ToolKindDelete     = "delete"
	ToolKindMove       = "move"
	ToolKindSearch     = "search"
	ToolKindExecute    = "execute"
	ToolKindThink      = "think"
	ToolKindFetch      = "fetch"
	ToolKindSwitchMode = "switch_mode"
	ToolKindOther      = "other"
)

// 工具调用状态。
const (
	ToolStatusPending    = "pending"
	ToolStatusInProgress = "in_progress"
	ToolStatusCompleted  = "completed"
	ToolStatusFailed     = "failed"
)

// 工具调用内容类型。
const (
	ToolContentContent  = "content"
	ToolContentDiff     = "diff"
	ToolContentTerminal = "terminal"
	ToolContentSession  = "session"
)

// ToolCallLocation 是工具影响的文件位置（1-based 行号）。
type ToolCallLocation struct {
	Path string `json:"path"`
	Line *int   `json:"line,omitempty"`
}

// ToolCallContent 是工具产出的内容块。
//
// OldText 用 *string：新建文件时省略（null 与省略等价），
// 空文件时是空串——两者语义不同，不能用 string 的零值糊过去。
type ToolCallContent struct {
	Type       string        `json:"type"`
	Content    *ContentBlock `json:"content,omitempty"`
	Path       string        `json:"path,omitempty"`
	OldText    *string       `json:"oldText,omitempty"`
	NewText    string        `json:"newText,omitempty"`
	TerminalID string        `json:"terminalId,omitempty"`
	SessionID  string        `json:"sessionId,omitempty"`
}

// TextToolContent 构造一个文本工具内容块。
func TextToolContent(text string) ToolCallContent {
	return ToolCallContent{Type: ToolContentContent, Content: &ContentBlock{Type: ContentText, Text: text}}
}

// DiffToolContent 构造一个 diff 工具内容块。oldText 为 nil 表示新建文件。
func DiffToolContent(path string, oldText *string, newText string) ToolCallContent {
	return ToolCallContent{Type: ToolContentDiff, Path: path, OldText: oldText, NewText: newText}
}

// ToolCallUpdate 同时用于 `tool_call`（创建）与 `tool_call_update`（增量）。
//
// 创建时 Title 必填；增量时除 ToolCallID 外全部可选。
// 用指针区分「未提供」与「零值」：增量里省略 status 表示不变，
// 而不是「改成空字符串」。
type ToolCallUpdate struct {
	SessionUpdate string             `json:"sessionUpdate"`
	ToolCallID    string             `json:"toolCallId"`
	Title         *string            `json:"title,omitempty"`
	Name          *string            `json:"name,omitempty"`
	Kind          *string            `json:"kind,omitempty"`
	Status        *string            `json:"status,omitempty"`
	Content       []ToolCallContent  `json:"content,omitempty"`
	Locations     []ToolCallLocation `json:"locations,omitempty"`
	RawInput      json.RawMessage    `json:"rawInput,omitempty"`
	RawOutput     json.RawMessage    `json:"rawOutput,omitempty"`
}

// NewToolCall 构造 tool_call（创建）更新。
func NewToolCall(id, title, name, kind, status string) ToolCallUpdate {
	return ToolCallUpdate{
		SessionUpdate: UpdateToolCall,
		ToolCallID:    id,
		Title:         &title,
		Name:          &name,
		Kind:          &kind,
		Status:        &status,
	}
}

// NewToolCallUpdate 构造 tool_call_update（增量）更新。
func NewToolCallUpdate(id, status string) ToolCallUpdate {
	return ToolCallUpdate{
		SessionUpdate: UpdateToolCallUpdate,
		ToolCallID:    id,
		Status:        &status,
	}
}

// PlanEntry 是计划里的一条。
type PlanEntry struct {
	Content  string `json:"content"`
	Priority string `json:"priority"` // high | medium | low
	Status   string `json:"status"`   // pending | in_progress | completed
}

// 计划条目优先级。
const (
	PlanPriorityHigh   = "high"
	PlanPriorityMedium = "medium"
	PlanPriorityLow    = "low"
)

// 计划条目状态。
const (
	PlanStatusPending    = "pending"
	PlanStatusInProgress = "in_progress"
	PlanStatusCompleted  = "completed"
)

// PlanUpdate 是全量替换的计划更新。
type PlanUpdate struct {
	SessionUpdate string      `json:"sessionUpdate"`
	Entries       []PlanEntry `json:"entries"`
}

// NewPlanUpdate 构造计划更新。
func NewPlanUpdate(entries []PlanEntry) PlanUpdate {
	return PlanUpdate{SessionUpdate: UpdatePlan, Entries: entries}
}

// AvailableCommandInput 是命令的参数提示。
type AvailableCommandInput struct {
	Hint string `json:"hint"`
}

// AvailableCommand 是一条可用的斜杠命令。
type AvailableCommand struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Input       *AvailableCommandInput `json:"input,omitempty"`
}

// AvailableCommandsUpdate 是命令列表更新。
type AvailableCommandsUpdate struct {
	SessionUpdate     string             `json:"sessionUpdate"`
	AvailableCommands []AvailableCommand `json:"availableCommands"`
}

// NewAvailableCommandsUpdate 构造命令列表更新。
func NewAvailableCommandsUpdate(cmds []AvailableCommand) AvailableCommandsUpdate {
	return AvailableCommandsUpdate{SessionUpdate: UpdateAvailableCommands, AvailableCommands: cmds}
}

// CurrentModeUpdate 是当前模式变更。
type CurrentModeUpdate struct {
	SessionUpdate string `json:"sessionUpdate"`
	CurrentModeID string `json:"currentModeId"`
}

// NewCurrentModeUpdate 构造模式变更更新。
func NewCurrentModeUpdate(modeID string) CurrentModeUpdate {
	return CurrentModeUpdate{SessionUpdate: UpdateCurrentMode, CurrentModeID: modeID}
}

// ConfigOptionUpdate 是配置项变更（全量）。
type ConfigOptionUpdate struct {
	SessionUpdate string         `json:"sessionUpdate"`
	ConfigOptions []ConfigOption `json:"configOptions"`
}

// NewConfigOptionUpdate 构造配置项更新。
func NewConfigOptionUpdate(opts []ConfigOption) ConfigOptionUpdate {
	return ConfigOptionUpdate{SessionUpdate: UpdateConfigOption, ConfigOptions: opts}
}

// SessionInfoUpdate 是会话元数据变更。
type SessionInfoUpdate struct {
	SessionUpdate string  `json:"sessionUpdate"`
	Title         *string `json:"title,omitempty"`
	UpdatedAt     *string `json:"updatedAt,omitempty"`
}

// NewSessionInfoUpdate 构造会话元数据更新。
func NewSessionInfoUpdate(title string) SessionInfoUpdate {
	return SessionInfoUpdate{SessionUpdate: UpdateSessionInfo, Title: &title}
}

// UsageUpdate 是上下文用量与累计成本。
type UsageUpdate struct {
	SessionUpdate string     `json:"sessionUpdate"`
	Used          uint64     `json:"used"`
	Size          uint64     `json:"size"`
	Cost          *UsageCost `json:"cost,omitempty"`
}

// UsageCost 是累计成本。
type UsageCost struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

// NewUsageUpdate 构造用量更新。
func NewUsageUpdate(used, size uint64) UsageUpdate {
	return UsageUpdate{SessionUpdate: UpdateUsage, Used: used, Size: size}
}

// 通知严重级别。
const (
	NoticeInfo    = "info"
	NoticeWarning = "warning"
	NoticeError   = "error"
)

// NoticeUpdate 是一条面向用户的临时提示（不进历史）。
type NoticeUpdate struct {
	SessionUpdate string `json:"sessionUpdate"`
	Severity      string `json:"severity"`
	Title         string `json:"title"`
	Description   string `json:"description,omitempty"`
}

// NewNotice 构造提示更新。
func NewNotice(severity, title, description string) NoticeUpdate {
	return NoticeUpdate{SessionUpdate: UpdateNotice, Severity: severity, Title: title, Description: description}
}

// ---------------------------------------------------------------------------
// session/request_permission
// ---------------------------------------------------------------------------

// 权限选项类别。
const (
	PermAllowOnce    = "allow_once"
	PermAllowAlways  = "allow_always"
	PermRejectOnce   = "reject_once"
	PermRejectAlways = "reject_always"
)

// PermissionOption 是给用户的一个选项。
type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

// RequestPermissionParams 是 Agent 发给客户端的权限请求。
type RequestPermissionParams struct {
	SessionID string             `json:"sessionId"`
	ToolCall  ToolCallUpdate     `json:"toolCall"`
	Options   []PermissionOption `json:"options"`
}

// PermissionOutcome 是用户的选择结果。
type PermissionOutcome struct {
	Outcome  string `json:"outcome"` // "selected" | "cancelled"
	OptionID string `json:"optionId,omitempty"`
}

// 权限结果判别值。
const (
	OutcomeSelected  = "selected"
	OutcomeCancelled = "cancelled"
)

// RequestPermissionResponse 是权限请求的响应。
type RequestPermissionResponse struct {
	Outcome PermissionOutcome `json:"outcome"`
}

// ─────────────────────────────────────────────────────────────
// elicitation/create（Agent → Client）
// ─────────────────────────────────────────────────────────────

// elicitation 模式。
const (
	ElicitationModeForm = "form"
	ElicitationModeURL  = "url"
)

// elicitation 结果动作。
const (
	ElicitationAccept  = "accept"
	ElicitationDecline = "decline"
	ElicitationCancel  = "cancel"
)

// ElicitationRequest 是 Agent 发给客户端的表单请求。
//
// RequestedSchema 是 JSON Schema（type=object + properties），客户端据此渲染表单。
type ElicitationRequest struct {
	Mode            string         `json:"mode"`
	Message         string         `json:"message"`
	RequestedSchema map[string]any `json:"requestedSchema,omitempty"`
	SessionID       string         `json:"sessionId,omitempty"`
	ToolCallID      string         `json:"toolCallId,omitempty"`
}

// ElicitationResponse 是用户填表的结果。
//
// Content 的键与 RequestedSchema.properties 的键一致；值可能是字符串、
// 布尔、数字或字符串数组（多选）。
type ElicitationResponse struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// ─────────────────────────────────────────────────────────────
// compaction_update（需客户端 session.compaction 能力）
// ─────────────────────────────────────────────────────────────

// 压缩状态。
const (
	CompactionInProgress = "in_progress"
	CompactionCompleted  = "completed"
	CompactionFailed     = "failed"
	CompactionCancelled  = "cancelled"
)

// CompactionUpdate 是一次上下文压缩的生命周期更新。
//
// Summary 留空：摘要正文是模型上下文，不是用户消息（与桌面端口径一致），
// 客户端只需要知道「这里压缩过、压了多少」。
type CompactionUpdate struct {
	SessionUpdate string `json:"sessionUpdate"`
	CompactionID  string `json:"compactionId"`
	Status        string `json:"status"`
	Summary       string `json:"summary,omitempty"`
	Error         string `json:"error,omitempty"`
}

// NewCompactionUpdate 构造压缩更新。
func NewCompactionUpdate(id, status string) CompactionUpdate {
	return CompactionUpdate{SessionUpdate: UpdateCompaction, CompactionID: id, Status: status}
}

// ─────────────────────────────────────────────────────────────
// subagent_update（需客户端 subagents 能力）
// ─────────────────────────────────────────────────────────────

// 子代理状态。
const (
	SubagentRunning        = "running"
	SubagentIdle           = "idle"
	SubagentRequiresAction = "requires_action"
	SubagentUnknown        = "unknown"
)

// SubagentState 是子代理的当前状态。
type SubagentState struct {
	Status string `json:"status"`
	// StopReason 只在 idle 时有意义（end_turn / cancelled / error）。
	StopReason string `json:"stopReason,omitempty"`
}

// SubagentUpdate 宣告一个子代理会话或更新它的状态。
//
// SessionID 是子代理自己的会话 ID（ACP 里代表这个子代理）。
type SubagentUpdate struct {
	SessionUpdate string         `json:"sessionUpdate"`
	SessionID     string         `json:"sessionId"`
	Title         string         `json:"title,omitempty"`
	Description   string         `json:"description,omitempty"`
	Cwd           string         `json:"cwd,omitempty"`
	State         *SubagentState `json:"state,omitempty"`
}

// NewSubagentUpdate 构造子代理更新。
func NewSubagentUpdate(sessionID, title, description, status, stopReason string) SubagentUpdate {
	return SubagentUpdate{
		SessionUpdate: UpdateSubagent,
		SessionID:     sessionID,
		Title:         title,
		Description:   description,
		State:         &SubagentState{Status: status, StopReason: stopReason},
	}
}

// ─────────────────────────────────────────────────────────────
// 认证（authenticate / logout / auth/status）
// ─────────────────────────────────────────────────────────────

// 认证状态。
const (
	AuthAuthenticated   = "authenticated"
	AuthUnauthenticated = "unauthenticated"
	AuthNotRequired     = "not_required"
	AuthUnknown         = "unknown"
)

// 认证方式类型。
const (
	AuthTypeAgent    = "agent"
	AuthTypeTerminal = "terminal"
)

// AuthAccount 是 Agent 已配置的账号（只用于展示）。
type AuthAccount struct {
	Label        string `json:"label"`
	Active       bool   `json:"active,omitempty"`
	Email        string `json:"email,omitempty"`
	Organization string `json:"organization,omitempty"`
}

// AuthStatusResponse 是 auth/status 的响应。
type AuthStatusResponse struct {
	State    string        `json:"state"`
	Accounts []AuthAccount `json:"accounts,omitempty"`
}

// AuthStatusUpdate 是 auth/status_update 通知的负载。
type AuthStatusUpdate struct {
	State    string        `json:"state"`
	Accounts []AuthAccount `json:"accounts,omitempty"`
}

// AuthenticateRequest 是 authenticate 请求参数。
type AuthenticateRequest struct {
	MethodID string `json:"methodId"`
}

// ─────────────────────────────────────────────────────────────
// session_message / session_message_chunk（需客户端 subagents 能力）
// ─────────────────────────────────────────────────────────────

// SessionMessageUpdate 创建或更新一条「发给另一个会话」的消息。
//
// 外层 params.sessionId 决定写进哪个会话的 transcript；sender/recipient
// 说明这条消息在两端各是谁。Content 是整段替换（省略表示不变）。
type SessionMessageUpdate struct {
	SessionUpdate      string         `json:"sessionUpdate"`
	MessageID          string         `json:"messageId"`
	SenderSessionID    string         `json:"senderSessionId,omitempty"`
	RecipientSessionID string         `json:"recipientSessionId,omitempty"`
	SenderMessageID    string         `json:"senderMessageId,omitempty"`
	RecipientMessageID string         `json:"recipientMessageId,omitempty"`
	Content            []ContentBlock `json:"content,omitempty"`
}

// NewSessionMessage 构造一条会话间消息。
func NewSessionMessage(messageID, sender, recipient string, content []ContentBlock) SessionMessageUpdate {
	return SessionMessageUpdate{
		SessionUpdate:      UpdateSessionMessage,
		MessageID:          messageID,
		SenderSessionID:    sender,
		RecipientSessionID: recipient,
		Content:            content,
	}
}

// SessionMessageChunkUpdate 向会话间消息追加一段内容。
type SessionMessageChunkUpdate struct {
	SessionUpdate string       `json:"sessionUpdate"`
	MessageID     string       `json:"messageId"`
	Content       ContentBlock `json:"content"`
}

// NewSessionMessageChunk 构造一条追加块。
func NewSessionMessageChunk(messageID string, content ContentBlock) SessionMessageChunkUpdate {
	return SessionMessageChunkUpdate{
		SessionUpdate: UpdateSessionMessageChunk,
		MessageID:     messageID,
		Content:       content,
	}
}
