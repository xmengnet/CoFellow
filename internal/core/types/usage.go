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
	Steps       []StepUsage     `json:"steps,omitempty"`

	InputTokens  int `json:"inputTokens,omitempty"`
	OutputTokens int `json:"outputTokens,omitempty"`
	CachedTokens int `json:"cachedTokens,omitempty"`
	TotalTokens  int `json:"totalTokens,omitempty"`

	ToolCalls  int            `json:"toolCalls,omitempty"`
	ToolErrors int            `json:"toolErrors,omitempty"`
	Tools      []ToolCallStat `json:"tools,omitempty"`

	// Estimated 表示至少一步没有拿到供应商 usage，token 由字符估算补齐。
	// 聚合页据此标注「含估算值」，避免把估算当成账单数据。
	Estimated bool `json:"estimated,omitempty"`
}

// StepUsage 一次模型调用的用量与归属。
type StepUsage struct {
	StartedAt    time.Time `json:"startedAt"`
	DurationMs   int64     `json:"durationMs"`
	ProviderID   string    `json:"providerId,omitempty"`
	ModelID      string    `json:"modelId,omitempty"`
	InputTokens  int       `json:"inputTokens,omitempty"`
	OutputTokens int       `json:"outputTokens,omitempty"`
	// CachedTokens 命中缓存的输入 token（OpenAI 的 cached_tokens / Anthropic 的 cache_read）。
	CachedTokens int `json:"cachedTokens,omitempty"`
	TotalTokens  int `json:"totalTokens,omitempty"`
	// ToolCallCount 是这一步响应里请求的工具数量。
	ToolCallCount int `json:"toolCallCount,omitempty"`
	// Estimated 表示该步 token 来自估算而非供应商 usage。
	Estimated bool `json:"estimated,omitempty"`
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
	}.Normalize()
}
