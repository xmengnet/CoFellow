package types

// ContextBreakdown 是最近一次模型请求的输入 token 按来源的拆解。
//
// 为什么放在 types：它既要被 loop 计算，又要随会话 JSON 落盘，还要被 UI 读取。
// 放在 loop 里会让 session 反向依赖 loop；放在 ui 里则无法持久化。
//
// 分类用于「上下文容量」弹层的占比条；Total 优先取供应商返回的 prompt tokens，
// 各分类是估算值，两者之差进 Other。
type ContextBreakdown struct {
	Messages     int `json:"messages,omitempty"`
	SystemTools  int `json:"systemTools,omitempty"`
	MCPTools     int `json:"mcpTools,omitempty"`
	Skills       int `json:"skills,omitempty"`
	SystemPrompt int `json:"systemPrompt,omitempty"`
	Other        int `json:"other,omitempty"`
	Total        int `json:"total,omitempty"`
}

// Sum 返回各类别之和，作为百分比分母。
func (b ContextBreakdown) Sum() int {
	return b.Messages + b.SystemTools + b.MCPTools + b.Skills + b.SystemPrompt + b.Other
}

// IsZero 表示还没有任何可展示的分类数据。
func (b ContextBreakdown) IsZero() bool { return b.Sum() == 0 }
