package types

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// 本文件定义「一次 Agent 轮次的可序列化事件契约」（kernel-ui-decoupling-spec.md §3）。
//
// 为什么需要：改造前「这条流属于哪个执行者」靠 ctx 里一个布尔标记
// （WithParentTurn）判定，而父轮与内部辅助调用（记忆召回/提炼）共用同一个
// 模型客户端实例。布尔标记只能回答「是不是父轮」，无法支撑多订阅者、断线重放
// 与远程 adapter——手机/Bot 接进来时每条链路都得再抄一套回调。
//
// 现在改为「事件 + sink」：发射方只说明发生了什么（Kind + Payload），
// 归属（SessionID）、顺序（Seq）、时间（At）由 sink 盖章。
// 详见 SeqSink 的注释：TurnID 由 TurnLoop 生成，调用方在此之前无法知道它。

// EventKind 事件类型。命名用 "域.动作" 形式，便于日志检索与未来的网络协议演进。
type EventKind string

const (
	// EventTurnStarted 一轮开始：payload 为 TurnStartedPayload。
	EventTurnStarted EventKind = "turn.started"
	// EventText 父轮正文增量：payload 为 DeltaPayload。
	EventText EventKind = "text.delta"
	// EventReasoning 父轮思考增量：payload 为 DeltaPayload。
	EventReasoning EventKind = "reasoning.delta"
	// EventToolStart 一次工具调用开始执行：payload 为 ToolStartPayload。
	EventToolStart EventKind = "tool.start"
	// EventToolEnd 一次工具调用结算：payload 为 ToolEndPayload。
	EventToolEnd EventKind = "tool.end"
	// EventTurnFinished 一轮结束：payload 为 TurnFinishedPayload。
	EventTurnFinished EventKind = "turn.finished"
	// EventContextCompacted 本轮发生过上下文压缩：payload 为 ContextCompactedPayload。
	// 用户必须能在对话流里看到「这里压缩过」，否则历史突然变短会被当成丢数据。
	EventContextCompacted EventKind = "context.compacted"
	// EventContextCompacting 压缩生命周期（started/retrying/skipped/completed/failed）：
	// payload 为 ContextCompactingPayload。
	//
	// 与 EventContextCompacted 并存：后者是「压缩已完成」的兼容事件，前者补齐
	// started/completed 时间线语义，让 UI 在摘要模型调用期间
	// 就能显示「正在压缩」，而不是等几分钟后只弹一条结果。
	EventContextCompacting EventKind = "context.compacting"
	// EventMicrocompactBoundary 微压缩清除了旧工具输出：payload 为
	// MicrocompactBoundaryPayload。与 context.compacted 分开：微压缩是无损拓扑、
	// 只清正文的轻量操作，UI 可以只做弱提示或不提示。
	EventMicrocompactBoundary EventKind = "microcompact.boundary"
	// EventMemoryRecalled 本轮召回了项目记忆：payload 为 MemoryRecalledPayload。
	EventMemoryRecalled EventKind = "memory.recalled"
	// EventProviderToolStart 服务端内置工具开始执行：payload 为 ProviderToolPayload。
	//
	// 单独成事件而不复用 EventToolStart，是因为它有两个本质差异：
	//   - 由模型客户端在**流式过程中**发出（此时正文还没开始），而不是 loop 在
	//     响应解析完之后发。DeepSeek 的 call_started/call_completed 事件确实早于
	//     delta.content，按它上报，工具卡才会出现在正文之前；
	//   - 客户端不执行任何操作，没有耗时、不需要审批，loop 只需据它建一张卡。
	EventProviderToolStart EventKind = "provider.tool.start"
	// EventCitations 一步模型调用返回了正文引用角标：payload 为 CitationsPayload。
	// 与正文增量分开：角标在整步结束后才完整，且需要按区间插入到已有正文里。
	EventCitations EventKind = "citations"
	// EventModelStep 一次模型调用结束：payload 为 StepUsage。
	// 供调用轨迹在整轮结算前展示逐次 IN/OUT、模型与耗时；其他消费者可忽略。
	EventModelStep EventKind = "model.step"
	// EventStreamDiscarded 本步已收到的半截助手输出被丢弃，即将重开流。
	// payload 为 StreamDiscardedPayload。
	//
	// 为什么必须让 UI 知道：正文/思考增量在流式阶段就已写进正在生成的那一行，
	// 断流后从安全锚点重发请求，新流的输出会从头开始——不先撕掉旧的半截，
	// 界面就会出现「断掉的前半段 + 重来的完整内容」拼在一起。
	EventStreamDiscarded EventKind = "stream.discarded"
	// EventModelAnomalyWarning 模型输出出现异常但本轮继续：重复循环被丢弃重发、
	// 相同调用拿到相同结果被提醒。payload 为 ModelAnomalyWarningPayload。
	//
	// 它只供观测（日志、调用轨迹、线上统计），不改变正文与工具结果；
	// 不认识该事件的客户端应直接忽略，不能因此中断流。
	EventModelAnomalyWarning EventKind = "model.anomaly_warning"
	// EventRetrying 模型请求进入重试等待（含 adapter 层的 HTTP 重试与内核的
	// 断流恢复）。payload 为 RetryingPayload。
	//
	// 为什么必须有：429/5xx 的退避按原版对齐后最长可等 60s，界面上如果只写
	// 「思考中...」，用户看到的是「卡住了」而不是「在等上游」。
	// 原版对这两种情况分别显示「正在重试模型流...」与「正在恢复中断的模型流...」
	// （i18n/locales/zh-CN.ts:281/283）。
	EventRetrying EventKind = "model.retrying"

	// 以下三种属于交互请求，契约先定，P1 的 SessionSeat 里才真正发出。
	// 现在定义常量与 payload，是为了让 adapter 侧可以先把订阅逻辑写好，
	// 而不必等内核改动完再改一轮协议。
	EventPermissionAsked   EventKind = "permission.asked"
	EventQuestionAsked     EventKind = "question.asked"
	EventPlanApprovalAsked EventKind = "plan.approval.asked"
	// 三种交互请求的收口事件（与上面的 asked 一一对应）。
	//
	// 为什么必须有：asked 只说明「有一张卡在等」，结算原本只走嵌入式宿主的
	// 本地回调（permission.RequestBroker.SetOnSettled / plan.Controller 的 notify），
	// 这些回调不进事件流。于是 PC 答复后，手机/Web 永远收不到「这单已经结束」，
	// 归约只能「加」不能「减」，卡片挂着不走；重放整轮时旧的 asked 还会被
	// 当成新请求塞回去。settled 与 asked 留在同一 (sessionId, turnId) 事件环里，
	// 重放按 seq 顺序抵消，旧卡片不会再复活。
	EventPermissionSettled   EventKind = "permission.settled"
	EventQuestionSettled     EventKind = "question.settled"
	EventPlanApprovalSettled EventKind = "plan.approval.settled"
	// EventSubagent 子代理执行过程事件（步数/最近工具/正文/终态）。
	EventSubagent EventKind = "subagent"

	// EventSessionViewed 表示某个端（目前是桌面）此刻正在真实查看某会话。
	//
	// 为什么需要：手机端的完成/等待提醒只知道自己是否在前台看这个会话，
	// 不知道 PC 是否已经看过。PC 上刚看完结果，手机照样弹「任务完成」，
	// 用户收到的是纯噪音。桌面在「人真的在电脑前且正在看该会话」时广播这条
	// 事件（At 即查看时刻），手机据此撤销该会话的提醒并抑制后续推送。
	//
	// 它不属于任何一轮的序号序列（Seq 恒为 0），只走跨会话关注流，
	// 不进会话事件环——否则会污染 (turnId, seq) 的重放语义。
	EventSessionViewed EventKind = "session.viewed"
)

// TurnEvent 一轮执行的可序列化事件。
//
// 全部字段都是纯数据：Payload 必须是能 JSON 往返的结构体，
// 不允许塞函数、channel 或指向内部状态的指针——手机与 Bot adapter 要能原样转发。
type TurnEvent struct {
	// SessionID 由 adapter 构造 sink 时写入；core 层不知道会话概念。
	SessionID string `json:"sessionId,omitempty"`
	// TurnID 由 TurnLoop 生成并被 sink 盖章（见 SeqSink）。
	TurnID string `json:"turnId,omitempty"`
	// Seq 在同一 (SessionID, TurnID) 内从 1 单调递增，供订阅方去重与断点续订。
	Seq  uint64    `json:"seq"`
	At   time.Time `json:"at"`
	Kind EventKind `json:"kind"`
	// Payload 是 Kind 对应结构体的 JSON。缺省表示该事件无负载。
	Payload json.RawMessage `json:"payload,omitempty"`
}

// TurnStartedPayload 一轮开始的上下文。adapter 用它初始化渲染状态（模型胶囊等）。
//
// 规范原文还列了 PlanMode / Input blocks：P0 阶段 TurnLoop 拿不到计划模式
// （plan.Controller 由 Runtime 持有，loop 只看到 permission.Checker），
// 而输入内容 adapter 自己就知道。这两项等 P1 的 SessionSeat 统一提供后再加，
// 现在留空字段等于给 adapter 一个永远为 false 的信号，比没有更糟。
type TurnStartedPayload struct {
	ModelID    string `json:"modelId,omitempty"`
	ProviderID string `json:"providerId,omitempty"`
}

// DeltaPayload 流式增量。Reasoning 与 Text 共用同一结构，靠 Kind 区分通道。
type DeltaPayload struct {
	Text string `json:"text"`
}

// ProviderToolPayload 一个服务端内置工具的调用（由上游执行）。
//
// Output 在结束时才填；区间与来源见 Call 的结构化字段。
type ProviderToolPayload struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Input  string `json:"input,omitempty"`
	Output string `json:"output,omitempty"`
	Done   bool   `json:"done"`
}

// CitationsPayload 一步模型调用返回的引用角标。
//
// 区间相对该步的正文；adapter 把它们挂到当前这一段的末尾正文上。
type CitationsPayload struct {
	Step      int        `json:"step"`
	Citations []Citation `json:"citations"`
}

// RetryingPayload 模型请求进入重试等待的上下文。
type RetryingPayload struct {
	// Kind 重试类型：adapter_retry（尚未读到流）| stream_recovery（流中途恢复）。
	Kind string `json:"kind"`
	// Attempt / MaxAttempts 本次重试序号与预算（从 1 开始计）。
	Attempt     int `json:"attempt"`
	MaxAttempts int `json:"maxAttempts"`
	// WaitMs 计划等待时长（退避或 Retry-After）。0 表示立即重试。
	WaitMs int64 `json:"waitMs,omitempty"`
	// Reason 失败类别，如 http_429 / read_stream_failed / stream_idle_timeout。
	Reason string `json:"reason,omitempty"`
	// StatusCode 供应商 HTTP 状态码；0 表示流内错误或连接层失败。
	StatusCode int `json:"statusCode,omitempty"`
}

// StreamDiscardedPayload 一次流中途断线后丢弃未提交输出的记录。
//
// 语义边界：只丢弃**尚未提交**的助手尾巴（本轮还没有对应的 ToolResult、
// 也没有被写进会话历史的那部分）。已提交的工具结果与更早的完整轮次不受影响，
// 因此请求历史不需要回滚——重发同一个请求即可，这正是安全锚点。
type StreamDiscardedPayload struct {
	// Step 当前 step 序号（从 1 开始），与 model.step 同一口径。
	Step int `json:"step"`
	// Attempt 这是本步的第几次恢复（从 1 开始）。
	Attempt int `json:"attempt"`
	// MaxAttempts 本步恢复预算。
	MaxAttempts int `json:"maxAttempts"`
	// DiscardedTextChars / DiscardedReasoningChars 被丢弃的字符数，便于排查误判。
	DiscardedTextChars      int `json:"discardedTextChars"`
	DiscardedReasoningChars int `json:"discardedReasoningChars"`
	// Reason 触发恢复的失败类别（如 read_stream_failed / stream_idle_timeout）。
	Reason string `json:"reason,omitempty"`
}

// ModelAnomalyWarningPayload 模型输出异常的观测记录。
//
// 对齐原版 ZCode model-anomaly-fallbacks.md 的 ModelAnomalyWarning：
// category=repetition_loop 表示本次回复已丢弃重发；category=repeated_tool_result
// 表示「相同调用拿到相同结果」的提醒已注入（warningInjected 区分是否真的写进
// 上下文——每轮提醒条数有预算，超出预算仍发事件但不再注入）。
type ModelAnomalyWarningPayload struct {
	// Category 异常类别：repetition_loop / repeated_tool_result。
	Category string `json:"category"`
	// Severity 目前固定 warning。
	Severity string `json:"severity"`
	// ObservedCount 观察到的次数/重发序号（从 1 开始）。
	ObservedCount int `json:"observedCount,omitempty"`
	// Threshold 触发提醒的阈值（重复结果提醒使用）。
	Threshold int `json:"threshold,omitempty"`
	// ToolCallID / ToolName 相关的工具调用（重复工具类异常使用）。
	ToolCallID string `json:"toolCallId,omitempty"`
	ToolName   string `json:"toolName,omitempty"`
	// WarningInjected 是否真的向模型注入了提醒（repetition_loop 恒为 false）。
	WarningInjected bool `json:"warningInjected"`
}

// ToolStartPayload 工具开始执行。
type ToolStartPayload struct {
	Step   int    `json:"step"`
	CallID string `json:"callId"`
	Name   string `json:"name"`
	Input  string `json:"input,omitempty"`
}

// ToolEndPayload 工具结算。Output 与 Err 在失败时同时存在（模型看到的是 Output）。
type ToolEndPayload struct {
	Step       int            `json:"step"`
	CallID     string         `json:"callId"`
	Name       string         `json:"name"`
	Output     string         `json:"output,omitempty"`
	Err        string         `json:"error,omitempty"`
	Artifacts  []ToolArtifact `json:"artifacts,omitempty"`
	DurationMs int64          `json:"durationMs,omitempty"`
}

// TurnFinishedPayload 一轮终结。
//
// Status 与 usage.TurnUsageStatus 取值一致（completed / error / cancelled），
// 但用 string 而非直接引用，避免 events 契约与统计域耦合。
// ErrTitle / ErrDetail / Retryable 是分类后的错误展示信息（由 ErrorClassifier 注入），
// 远端 adapter 不必各自实现一套错误文案（§10.1 A 表 #3）。
type TurnFinishedPayload struct {
	Status    string           `json:"status"`
	Breakdown ContextBreakdown `json:"breakdown,omitempty"`
	Usage     TokenUsage       `json:"usage,omitempty"`
	// StopReason 是轮次结束原因（max_tokens / refusal），空串表示正常结束。
	//
	// 协议适配层（ACP 的 stopReason）需要它区分「说完」与「被截断/拒答」；
	// 内核只给这两个值，其余由适配层按 end_turn 处理。
	StopReason string `json:"stopReason,omitempty"`
	ErrMessage string `json:"errorMessage,omitempty"`
	ErrTitle   string `json:"errorTitle,omitempty"`
	ErrDetail  string `json:"errorDetail,omitempty"`
	Retryable  bool   `json:"retryable,omitempty"`
}

// ContextCompactedPayload 一次上下文压缩的可见摘要。
//
// 只暴露展示与诊断需要的最小事实：触发方式、压缩前后估算 token。
// 摘要正文本身不发给 UI——它是模型上下文，不是用户消息（原版同样 hidden）。
type ContextCompactedPayload struct {
	Trigger    string `json:"trigger"` // auto | reactive | manual | local
	PreTokens  int    `json:"preTokens,omitempty"`
	PostTokens int    `json:"postTokens,omitempty"`
}

// ContextCompactingStatus 压缩生命周期状态。
type ContextCompactingStatus string

const (
	ContextCompactingStarted     ContextCompactingStatus = "started"
	ContextCompactingRetrying    ContextCompactingStatus = "retrying"
	ContextCompactingSkipped     ContextCompactingStatus = "skipped"
	ContextCompactingCompleted   ContextCompactingStatus = "completed"
	ContextCompactingFailed      ContextCompactingStatus = "failed"
	ContextCompactingInterrupted ContextCompactingStatus = "interrupted"
)

// ContextCompactingPayload 一次压缩的生命周期事件（context.compacting）。
//
// 压缩时间线负载：UI 用 started 显示「正在压缩」，
// completed/failed 替换成结果或错误；operationId 让同一操作的多条事件
// 能原地替换，而不是在对话流里堆出多条分隔行。
type ContextCompactingPayload struct {
	OperationID string                  `json:"operationId"`
	Status      ContextCompactingStatus `json:"status"`
	// Trigger 取 auto | reactive | manual。
	Trigger string `json:"trigger"`
	// Phase 取 pre_request | mid_turn | reactive | standalone_turn。
	Phase string `json:"phase,omitempty"`
	// Reason 取 context_limit | provider_overflow | user_requested。
	Reason string `json:"reason,omitempty"`
	// PreTokens/PostTokens 是压缩前后的估算（与 ContextCompactedPayload 同口径）。
	PreTokens  int `json:"preTokens,omitempty"`
	PostTokens int `json:"postTokens,omitempty"`
	// Attempt/MaxAttempts 用于自动压缩重试。
	Attempt     int `json:"attempt,omitempty"`
	MaxAttempts int `json:"maxAttempts,omitempty"`
	// BoundaryID/SummaryMessageID/TailStartMessageID 是压缩结果的稳定锚点。
	BoundaryID         string `json:"boundaryId,omitempty"`
	SummaryMessageID   string `json:"summaryMessageId,omitempty"`
	TailStartMessageID string `json:"tailStartMessageId,omitempty"`
	// StartedAt/EndedAt 是毫秒时间戳，UI 用来显示压缩耗时。
	StartedAt int64 `json:"startedAt,omitempty"`
	EndedAt   int64 `json:"endedAt,omitempty"`
	// Error 只在 failed/interrupted 时填。
	Error string `json:"error,omitempty"`
}

// MicrocompactBoundaryPayload 一次微压缩的可见摘要。
//
// 只暴露压缩前后估算：微压缩清的是旧工具输出正文，拓扑与工具调用闭合不变。
type MicrocompactBoundaryPayload struct {
	PreTokens  int `json:"preTokens,omitempty"`
	PostTokens int `json:"postTokens,omitempty"`
}

// RecalledMemoryItem 单条被召回的记忆摘要，供 UI 渲染「已参考 N 条记忆」过程行。
type RecalledMemoryItem struct {
	Filename    string `json:"filename"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Type        string `json:"type,omitempty"`
}

// MemoryRecalledPayload 本轮召回的记忆列表（memory.recalled）。
type MemoryRecalledPayload struct {
	Items []RecalledMemoryItem `json:"items"`
}

// PermissionAskedPayload 一次工具审批请求（permission.asked）。
//
// 与 question.asked / plan.approval.asked 同属「交互请求」事件族：
// 事件告知所有订阅者「有一张卡在等」，回答必须携带 RequestID 走
// AgentService.Respond*（或 UI 的 SubmitPermissionByID），绝不按「当前显示」猜。
type PermissionAskedPayload struct {
	RequestID string `json:"requestId"`
	SessionID string `json:"sessionId,omitempty"`
	ToolName  string `json:"toolName"`
	// ToolCallID 是模型本次工具调用的 ID：协议适配层（ACP）用它把审批卡
	// 与已上报的工具卡绑定。为空表示调用方未提供。
	ToolCallID string `json:"toolCallId,omitempty"`
	// Risk 与 permission.Risk 取值一致（destructive / dangerous / normal）。
	// 用 string 而非直接引用，保持契约层不反向依赖 permission 包。
	Risk   string `json:"risk,omitempty"`
	Reason string `json:"reason,omitempty"`
	Input  string `json:"input,omitempty"`
}

// SubagentEventPayload 是子代理执行过程事件（subagent）的负载。
//
// 为什么要有它：子代理的进度原本只发到**子会话**的事件流，父会话看不到，
// 协议适配层（ACP 的 subagent_update）也就无法告诉用户「子代理在跑/跑完了」。
// 这里把子代理事件镜像到父轮次的事件流，Seq 由父轮次的 sink 盖章。
type SubagentEventPayload struct {
	AgentID string `json:"agentId"`
	// ChildSessionID 是子代理落盘的子会话 ID（空表示未落盘）。
	ChildSessionID string `json:"childSessionId,omitempty"`
	ParentCallID   string `json:"parentCallId,omitempty"`
	Subagent       string `json:"subagent,omitempty"`
	Description    string `json:"description,omitempty"`
	// Kind 取 started / text / tool_start / tool_end / finished。
	Kind string `json:"kind"`
	// Prompt 是父会话交给子代理的任务描述（只在 started 时有值）。
	// 协议适配层用它发 parent → child 的 session_message。
	Prompt string `json:"prompt,omitempty"`
	Step   int    `json:"step,omitempty"`
	// MaxSteps 是步数提醒阈值（不是硬上限）。
	MaxSteps int    `json:"maxSteps,omitempty"`
	Text     string `json:"text,omitempty"`
	Tool     string `json:"tool,omitempty"`
	Input    string `json:"input,omitempty"`
	Output   string `json:"output,omitempty"`
	Err      string `json:"err,omitempty"`
	// Status 只在 finished 时有值（completed / failed / killed）。
	Status string `json:"status,omitempty"`
}

// QuestionOptionPayload 提问候选项（镜像 plan.QuestionOption）。
type QuestionOptionPayload struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// QuestionPayload 一道澄清题（镜像 plan.Question）。
type QuestionPayload struct {
	Header      string                  `json:"header,omitempty"`
	Question    string                  `json:"question"`
	Options     []QuestionOptionPayload `json:"options,omitempty"`
	MultiSelect bool                    `json:"multiSelect,omitempty"`
}

// QuestionAskedPayload 一次澄清提问（question.asked），整批问题共享同一 RequestID。
type QuestionAskedPayload struct {
	RequestID string            `json:"requestId"`
	SessionID string            `json:"sessionId,omitempty"`
	Questions []QuestionPayload `json:"questions"`
	// AutoResolveAt 是自动继续的绝对时间（Unix 毫秒）；0 表示本次提问不计时。
	// 桌面/手机用它显示「N 分钟内未作答将自动继续」，不靠客户端本地推算窗口。
	AutoResolveAt int64 `json:"autoResolveAt,omitempty"`
}

// AllowedPromptPayload 方案申请的授权项（镜像 plan.AllowedPrompt）。
type AllowedPromptPayload struct {
	Tool   string `json:"tool"`
	Prompt string `json:"prompt"`
}

// PlanApprovalAskedPayload 方案已提交、等待审批（plan.approval.asked）。
type PlanApprovalAskedPayload struct {
	RequestID      string                 `json:"requestId"`
	SessionID      string                 `json:"sessionId,omitempty"`
	Plan           string                 `json:"plan"`
	AllowedPrompts []AllowedPromptPayload `json:"allowedPrompts,omitempty"`
}

// settleOutcome 说明交互请求的结局（settled 事件的 outcome 取值）。
//
// 为什么不像 Risk 那样用 string 常量列表定义：这些值只进事件契约，
// 由内核直接给字面量，消费方按同一组字符串判定即可。
const (
	// SettleOutcomeAnswered 用户明确作答（批准/驳回/提交答案）。
	SettleOutcomeAnswered = "answered"
	// SettleOutcomeDeclined 用户主动忽略（原版 decline）：看过问题但不回答。
	SettleOutcomeDeclined = "declined"
	// SettleOutcomeAuto 超时自动继续（提问窗口到点，空答案收口）。
	SettleOutcomeAuto = "auto"
	// SettleOutcomeCancelled 请求被取消（停止轮次 / 会话回收 / 离开计划模式）。
	SettleOutcomeCancelled = "cancelled"
)

// InteractionSettledPayload 三类交互请求（permission / question / plan.approval）
// 收口事件的公共负载。
//
// 一个结构覆盖三种事件：RequestID 是唯一的对账键，Kind 只用于断言与日志。
// 客户端据此把 pending 里同 RequestID 的卡片移除——不靠「当前显示」猜。
type InteractionSettledPayload struct {
	RequestID string `json:"requestId"`
	SessionID string `json:"sessionId,omitempty"`
	// Outcome 取值见 SettleOutcome* 常量：answered / declined / auto / cancelled。
	Outcome string `json:"outcome,omitempty"`
	// Reason 人类可读补充（例如驳回原因、取消来源），可空。
	Reason string `json:"reason,omitempty"`
}

// TurnSink 一轮事件的目的地。
//
// 实现必须是并发安全的：工具批次可能并发执行，多个 goroutine 会同时 Emit。
// 回调内禁止阻塞——事件只用于广播与渲染，不参与调度（runtime-flow-spec.md §1）。
type TurnSink interface {
	Emit(TurnEvent)
}

// turnSinkKey 是 sink 的私有 context 键。
type turnSinkKey struct{}

// WithTurnSink 把 sink 放进 ctx。模型层与 TurnLoop 只从 ctx 读它，
// 因此「谁收到正文」由 ctx 决定，不再有进程级回调或布尔全局态。
func WithTurnSink(ctx context.Context, sink TurnSink) context.Context {
	if ctx == nil || sink == nil {
		return ctx
	}
	return context.WithValue(ctx, turnSinkKey{}, sink)
}

// WithoutTurnSink 显式剥离 sink，让本次模型调用不产生任何对外事件。
//
// 用途：压缩摘要这类内部辅助调用。只把 ctx 置空不够——
// 调用方传进来的 ctx 往往已经挂了 sink，模型层会照常把摘要当正文播出去。
func WithoutTurnSink(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return context.WithValue(ctx, turnSinkKey{}, nil)
}

// TurnSinkFrom 读取 sink；nil 表示这次调用不产生任何对外事件（内部辅助调用）。
//
// fail-closed 语义保留：没有 sink 的调用一律静默。
// 判定依据从「有没有打父轮标记」变成「有没有 sink」，但结论一致——
// 记忆召回选择器、记忆提炼器、连接测试复用的 client 都没有 sink，
// 它们的输出不会污染任何界面。
func TurnSinkFrom(ctx context.Context) TurnSink {
	if ctx == nil {
		return nil
	}
	sink, _ := ctx.Value(turnSinkKey{}).(TurnSink)
	return sink
}

// EmitTurnEvent 是发射事件的便捷入口：从 ctx 取 sink，没有就丢弃。
//
// 序列化失败时退化为「只带 Kind 的事件」而不是 panic：事件是旁路能力，
// 不能让一处 payload 编码问题打断正在执行的轮次。
func EmitTurnEvent(ctx context.Context, kind EventKind, payload any) {
	EmitTurnEventFor(ctx, "", kind, payload)
}

// EmitTurnEventFor 与 EmitTurnEvent 相同，但显式带上轮次身份。
//
// 轮次生命周期事件（turn.started / turn.finished）必须带 TurnID：
// sink 靠它识别「换轮了」，Seq 才会归零。正文增量事件不带，它天然属于当前轮。
func EmitTurnEventFor(ctx context.Context, turnID string, kind EventKind, payload any) {
	sink := TurnSinkFrom(ctx)
	if sink == nil {
		return
	}
	ev := TurnEvent{TurnID: turnID, Kind: kind}
	if payload != nil {
		if raw, err := json.Marshal(payload); err == nil {
			ev.Payload = raw
		}
	}
	sink.Emit(ev)
}

// SeqSink 是 TurnSink 的默认实现：补 SessionID、盖章 Seq 与 At。
//
// 为什么盖章在 sink 而不是发射方（kernel-ui-decoupling-spec.md §3.0）：
//   - TurnID 由 TurnLoop 在轮次入口生成（loop.resetUsage），调用方在
//     ExecuteTurn 返回之前根本拿不到它；
//   - Seq 必须按 (SessionID, TurnID) 单调，只有持有轮次视角的一端才能分配。
//
// 因此发射方只给 Kind + Payload，其余三项由这里补齐。
// 并发安全：内部互斥保护 seq 与 turnID（工具批次会并发 Emit）。
type SeqSink struct {
	// SessionID 由 adapter 在构造时写入，cone 层不感知会话概念。
	SessionID string
	// Next 是下游消费者。为 nil 时本 sink 只做盖章（可用于测试）。
	Next TurnSink
	// OnEvent 是函数式下游，等价于 Next，二选一即可。
	OnEvent func(TurnEvent)

	mu     sync.Mutex
	turnID string
	seq    uint64
}

// Emit 补齐归属字段后转发。TurnID 变化视为新轮次，Seq 从 1 重新开始。
func (s *SeqSink) Emit(ev TurnEvent) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if ev.SessionID == "" {
		ev.SessionID = s.SessionID
	}
	// TurnID 非空且与当前轮不同 → 新轮次，序号归零。
	// 空 TurnID 沿用当前轮：正文增量事件天然不带轮次身份，它属于正在跑的那一轮。
	if ev.TurnID != "" && ev.TurnID != s.turnID {
		s.turnID = ev.TurnID
		s.seq = 0
	}
	if ev.TurnID == "" {
		ev.TurnID = s.turnID
	}
	s.seq++
	ev.Seq = s.seq
	s.mu.Unlock()

	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	if s.OnEvent != nil {
		s.OnEvent(ev)
	}
	if s.Next != nil {
		s.Next.Emit(ev)
	}
}

// LastSeq 返回当前轮已发出的最大序号，供快照/重连对齐。
func (s *SeqSink) LastSeq() uint64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

// MultiSink 把事件扇出给多个订阅者。
//
// 单个 sink panic 被 recover 并丢弃，不影响其它订阅者：
// 事件是旁路能力，一条渲染链路的 bug 不能让另一个 adapter 也失去事件。
// 串行扇出（不并发）：保持各订阅者看到的顺序一致。
type MultiSink []TurnSink

// Emit 依次转发。
func (m MultiSink) Emit(ev TurnEvent) {
	for _, sink := range m {
		if sink == nil {
			continue
		}
		func() {
			defer func() {
				// 一个订阅者 panic 不能中断整条链路。
				_ = recover()
			}()
			sink.Emit(ev)
		}()
	}
}

// DecodePayload 把事件负载解到 out，用于 adapter 侧渲染。
// 空负载与 nil out 都返回 nil：无负载事件是合法的（例如未来的心跳）。
func (ev TurnEvent) DecodePayload(out any) error {
	if out == nil || len(ev.Payload) == 0 {
		return nil
	}
	if err := json.Unmarshal(ev.Payload, out); err != nil {
		return fmt.Errorf("decode %s payload: %w", ev.Kind, err)
	}
	return nil
}
