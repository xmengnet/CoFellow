package types

// ContextBreakdown 是最近一次模型请求的输入 token 按来源的拆解。
//
// 为什么放在 types：它既要被 loop 计算，又要随会话 JSON 落盘，还要被 UI 读取。
// 放在 loop 里会让 session 反向依赖 loop；放在 ui 里则无法持久化。
//
// 分类口径对齐原版 ZCode 的圆环分段条（apps/zcode-cli 的
// context-composition classifier）：只列**已识别来源**，占比按已识别来源之和
// 收敛到供应商真实 prompt tokens。没有「残差类」——供应商账单与字符估算之间
// 的差是估算误差（分词器差异、图片、模板开销），不是某类内容。
//
// MetaUserContext 对应原版 meta_user_context：每轮注入的合成注记
// （项目指令/技能清单/日期/记忆召回等尾部公告、子代理清单、hook 上下文、
// 引用会话、后台任务通知、工具产物回灌）。
type ContextBreakdown struct {
	Messages        int `json:"messages,omitempty"`
	SystemTools     int `json:"systemTools,omitempty"`
	MCPTools        int `json:"mcpTools,omitempty"`
	Skills          int `json:"skills,omitempty"`
	SystemPrompt    int `json:"systemPrompt,omitempty"`
	MetaUserContext int `json:"metaUserContext,omitempty"`
	// Other 是旧版本的残差类（Total - 已知分类）。
	//
	// 已废弃：旧实现把估算误差、回放的 reasoning、图片一起塞进它，用户看到
	// 「其他 20.6%」根本无法判断是谁在吃上下文。保留字段只为读旧会话数据，
	// Normalize 会把它的分量按比例分摊回各来源，之后恒为 0。
	Other int `json:"other,omitempty"`
	Total int `json:"total,omitempty"`
}

// Sum 返回各类别之和，作为百分比分母。
func (b ContextBreakdown) Sum() int {
	return b.Messages + b.SystemTools + b.MCPTools + b.Skills + b.SystemPrompt + b.MetaUserContext + b.Other
}

// IsZero 表示还没有任何可展示的分类数据。
func (b ContextBreakdown) IsZero() bool { return b.Sum() == 0 }

// Normalize 把已识别来源等比收敛到真实输入总量。
//
// 分类 token 是字符启发式估算，不是供应商账单：中英混合、JSON 转义与
// 工具结果长度都会让估算偏离真实值。Total 是唯一可信总量，所以：
//   - 估算超过 Total：等比压回，保留各来源的相对占比（旧故障：messages 52 万
//     对 total 5.5 万，UI 分母取分类之和，于是「97.9% + 其他小项」但真实占用只有 5%）。
//   - 估算小于 Total：等比放大，而不是把差额记成「其他」。原版 ZCode 的分段条
//     同样只按已识别来源出占比，差额属于估算误差，不该变成用户看不懂的类别。
//
// 契约：Total>0 时 Sum()==Total，Other 恒为 0。
func (b ContextBreakdown) Normalize() ContextBreakdown {
	if b.Total <= 0 {
		return b
	}
	// 旧数据的残差不算来源：它的分量会被下面的等比放大吸收。
	b.Other = 0
	known := b.Messages + b.SystemTools + b.MCPTools + b.Skills + b.SystemPrompt + b.MetaUserContext
	if known <= 0 {
		return b
	}
	if known == b.Total {
		return b
	}

	b.Messages = scaleTokens(b.Messages, b.Total, known)
	b.SystemTools = scaleTokens(b.SystemTools, b.Total, known)
	b.MCPTools = scaleTokens(b.MCPTools, b.Total, known)
	b.Skills = scaleTokens(b.Skills, b.Total, known)
	b.SystemPrompt = scaleTokens(b.SystemPrompt, b.Total, known)
	b.MetaUserContext = scaleTokens(b.MetaUserContext, b.Total, known)

	// 整数截断与「每个非零分类至少 1 token」会让和偏离 Total，
	// 差额补给最大的来源，保证 Sum()==Total。
	scaledSum := b.Messages + b.SystemTools + b.MCPTools + b.Skills + b.SystemPrompt + b.MetaUserContext
	switch {
	case scaledSum > b.Total:
		excess := scaledSum - b.Total
		if excess < b.Messages {
			b.Messages -= excess
			break
		}
		excess -= b.Messages
		b.Messages = 0
		// Messages 不够扣时继续从剩余来源里从大到小扣，直到总和回到 Total。
		for _, field := range []*int{&b.MetaUserContext, &b.Skills, &b.SystemTools, &b.MCPTools, &b.SystemPrompt} {
			if excess <= 0 {
				break
			}
			take := min(*field, excess)
			*field -= take
			excess -= take
		}
	case scaledSum < b.Total:
		b.Messages += b.Total - scaledSum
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
