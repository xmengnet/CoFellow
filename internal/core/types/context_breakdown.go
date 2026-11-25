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

// Normalize 把分类收敛到真实输入总量。
//
// 分类 token 是字符启发式估算，不是供应商账单：中英混合、JSON 转义与
// 工具结果长度都会让估算偏离真实值。旧实现只要 Total>0 就直接把估算分类
// 原样相减，估算超过 Total 时会留下 messages > total 的矛盾数据，
// UI 百分比仍按分类之和作分母，于是出现「97.9% + 其他小项」但实际
// 上下文才占窗口 5% 的错位。
//
// 契约：Total 是唯一可信总量；分类超出时按比例缩放，差值始终由 Other
// 承担，保证 Sum()==Total。
func (b ContextBreakdown) Normalize() ContextBreakdown {
	if b.Total <= 0 {
		return b
	}
	known := b.Messages + b.SystemTools + b.MCPTools + b.Skills + b.SystemPrompt
	if known <= 0 {
		b.Other = b.Total
		b.Messages = 0
		b.SystemTools = 0
		b.MCPTools = 0
		b.Skills = 0
		b.SystemPrompt = 0
		return b
	}
	if known >= b.Total {
		// 分类估算已经超过真实总量：等比例压到 Total，保留各来源的相对占比。
		// 用整数先算再补差值，避免四舍五入后 Sum 与 Total 再次不一致。
		b.Messages = scaleTokens(b.Messages, b.Total, known)
		b.SystemTools = scaleTokens(b.SystemTools, b.Total, known)
		b.MCPTools = scaleTokens(b.MCPTools, b.Total, known)
		b.Skills = scaleTokens(b.Skills, b.Total, known)
		b.SystemPrompt = scaleTokens(b.SystemPrompt, b.Total, known)
		scaledSum := b.Messages + b.SystemTools + b.MCPTools + b.Skills + b.SystemPrompt
		if scaledSum > b.Total {
			// 每个非零分类至少保留 1 token，极端小分类可能把和顶过 Total。
			// 把超出部分从 Messages 扣回来（它通常是最大项），保持 Sum==Total。
			if excess := scaledSum - b.Total; excess < b.Messages {
				b.Messages -= excess
			} else {
				b.Messages = 0
			}
		} else if scaledSum < b.Total {
			// 整数截断会造成少量差额；补给最大的消息分类，维持 Sum==Total。
			b.Messages += b.Total - scaledSum
		}
		b.Other = 0
	} else {
		b.Other = b.Total - known
	}
	return b
}

func scaleTokens(value, total, known int) int {
	if value <= 0 || total <= 0 || known <= 0 {
		return 0
	}
	scaled := value * total / known
	if scaled < 1 {
		return 1
	}
	return scaled
}
