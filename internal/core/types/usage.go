package types

import "time"

// 本文件定义「使用统计」的逐轮明细记录。
//
// 背景：改造前只有会话级 TokenUsage 累计（Session.Usage），没有时间、模型与工具维度，
// 因而无法做按日热力图、按模型的用量占比或 7d/30d 区间统计。
// 记录粒度定为「一轮 = 一次用户输入触发的完整 Agent 循环」：
//   - 轮次级放结算汇总与工具明细；
//   - 模型归属放步骤级，因为一轮内允许流式中切模型，token 必须归到当时生效的模型。
//
// 兼容：Session.TurnUsages 是新增可选字段，旧会话 JSON 缺该字段时按空处理。

// TurnUsageStatus 轮次结算状态。
type TurnUsageStatus string

const (
	// TurnUsageCompleted 轮次正常结束。
	TurnUsageCompleted TurnUsageStatus = "completed"
	// TurnUsageError 轮次失败；失败前消耗的 token 同样要计入统计。
	TurnUsageError TurnUsageStatus = "error"
	// TurnUsageCancelled 用户取消。
	TurnUsageCancelled TurnUsageStatus = "cancelled"
)

// TurnUsageRecord 一轮的用量事实，随会话 JSON 落盘。
type TurnUsageRecord struct {
	TurnID      string          `json:"turnId"`
	StartedAt   time.Time       `json:"startedAt"`
	CompletedAt time.Time       `json:"completedAt"`
	Status      TurnUsageStatus `json:"status"`
	DurationMs  int64           `json:"durationMs"`
	// TTFTMs 是首字时间：本轮第一次模型请求从发出到收到第一个正文/思考增量
	// 的耗时。该请求没有可见输出（例如只返回工具调用）时为 0，界面不渲染。
	// omitempty 让旧记录与未采集的轮次保持原样，无需迁移。
	TTFTMs int64       `json:"ttftMs,omitempty"`
	Steps  []StepUsage `json:"steps,omitempty"`

	InputTokens  int `json:"inputTokens,omitempty"`
	OutputTokens int `json:"outputTokens,omitempty"`
	CachedTokens int `json:"cachedTokens,omitempty"`
	// CacheWriteTokens 是整轮写入缓存的输入之和（Anthropic cache_creation）；
	// 它不是命中，不能进入缓存命中率的分子。
	CacheWriteTokens int `json:"cacheWriteTokens,omitempty"`
	TotalTokens      int `json:"totalTokens,omitempty"`
	// ContextTokens 是最后一步真正发送的输入 token，也就是当前上下文水位。
	// InputTokens 是整轮多次调用的累加，不能直接当上下文占用。
	ContextTokens int `json:"contextTokens,omitempty"`

	ToolCalls  int            `json:"toolCalls,omitempty"`
	ToolErrors int            `json:"toolErrors,omitempty"`
	Tools      []ToolCallStat `json:"tools,omitempty"`

	// 退出原因：只有 Status 为 error / cancelled 时才填。
	//
	// 为什么必须落盘：错误以前只活在 turn.finished 事件的内存环形缓冲
	// 和 UI 的 ChatMessageItem.Error* 里，重开会话后折叠区只剩「已工作 N 秒」，
	// 用户完全看不出为什么停。字段全部 omitempty，旧记录缺键按零值处理，
	// SQLite 的 turn_usages.record_json 与 JSON 模式会话文件都无需迁移。
	ErrorTitle   string `json:"errorTitle,omitempty"`
	ErrorSummary string `json:"errorSummary,omitempty"`
	ErrorDetail  string `json:"errorDetail,omitempty"`
	Retryable    bool   `json:"retryable,omitempty"`
	// InterruptReason 是取消来源的可读标记（如 "desktop-stop-button"、"mobile-stop"、
	// "automation-timeout"）。为什么必须落盘：所有取消路径最终都表现为 ctx 被取消，
	// 事后只有一句 "turn interrupted by user"，无法区分是用户点停止、手机端操作、
	// 自动化超时还是会话回收——排查「没打断却被中断」类问题时无据可查。
	// omitempty 让成功轮次与旧记录保持原样，无需迁移。
	InterruptReason string `json:"interruptReason,omitempty"`

	// Estimated 表示至少一步没有拿到供应商 usage，token 由字符估算补齐。
	// 聚合页据此标注「含估算值」，避免把估算当成账单数据。
	Estimated bool `json:"estimated,omitempty"`
}

// StepUsage 一次模型调用的用量与归属。
type StepUsage struct {
	StartedAt  time.Time `json:"startedAt"`
	DurationMs int64     `json:"durationMs"`
	// TTFTMs 是本次模型请求的首字耗时（请求发出 → 第一个正文/思考增量）。
	// 没有可见增量时为 0：只出工具调用的步骤不伪造这个数字。
	TTFTMs       int64  `json:"ttftMs,omitempty"`
	ProviderID   string `json:"providerId,omitempty"`
	ModelID      string `json:"modelId,omitempty"`
	InputTokens  int    `json:"inputTokens,omitempty"`
	OutputTokens int    `json:"outputTokens,omitempty"`
	// CachedTokens 命中缓存的输入 token（OpenAI 的 cached_tokens /
	// DeepSeek 的 prompt_cache_hit_tokens / Anthropic 的 cache_read）。
	CachedTokens int `json:"cachedTokens,omitempty"`
	// CacheWriteTokens 写入缓存的输入 token（Anthropic cache_creation）；
	// 与命中分开，避免把「刚写缓存」误报成「缓存命中」。
	CacheWriteTokens int `json:"cacheWriteTokens,omitempty"`
	// ContextTokens 等于 InputTokens：单步请求的输入就是本次上下文占用。
	ContextTokens int `json:"contextTokens,omitempty"`
	TotalTokens   int `json:"totalTokens,omitempty"`
	// ToolCallCount 是这一步响应里请求的工具数量。
	ToolCallCount int `json:"toolCallCount,omitempty"`
	// FinishReason 是供应商给的结束原因（stop / length / max_tokens / refusal…）。
	//
	// 存在的理由：轮次终态要区分「正常说完」与「被截断/拒答」，
	// 而 finish_reason 只在单步响应里，不落到步骤上就丢了。
	FinishReason string `json:"finishReason,omitempty"`
	// Estimated 表示该步 token 来自估算而非供应商 usage。
	Estimated bool `json:"estimated,omitempty"`
	// Breakdown 是该步输入的分类占用（系统提示词/工具/技能/消息…）。
	//
	// 为什么放在步骤上：上下文容量面板改为「每步实时更新」后，UI 在
	// model.step 事件里就能拿到与该步同源的分类拆解，不必等 turn.finished。
	// omitempty 保证旧记录与未采集时保持原样，落盘与协议均向后兼容。
	Breakdown *ContextBreakdown `json:"breakdown,omitempty"`
}

// ToolCallStat 单次工具调用的结算。
type ToolCallStat struct {
	Name       string `json:"name"`
	Failed     bool   `json:"failed,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
}

// Totals 汇总一轮内所有步骤的 token 用量。
// TotalTokens 优先取各步之和；供应商只给 prompt/completion 时由 Normalize 补齐。
func (r TurnUsageRecord) Totals() TokenUsage {
	return TokenUsage{
		PromptTokens:     r.InputTokens,
		CompletionTokens: r.OutputTokens,
		TotalTokens:      r.TotalTokens,
		CachedTokens:     r.CachedTokens,
		CacheWriteTokens: r.CacheWriteTokens,
	}.Normalize()
}
