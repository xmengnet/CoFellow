package service

// helpers.go：事件负载镜像与 JSON 小工具。
// core/types 的契约结构不依赖 core/plan / core/permission，
// 这里做「领域结构 → 事件契约」的镜像转换。

import (
	"encoding/json"

	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
)

// riskToken 把 permission.Risk 映射为事件契约字符串（Risk 是 int 枚举）。
func riskToken(r permission.Risk) string {
	switch r {
	case permission.RiskDestructive:
		return "destructive"
	case permission.RiskDangerous:
		return "dangerous"
	default:
		return "normal"
	}
}

// marshalJSON 序列化 payload；失败返回 nil（事件是旁路，不让编码问题打断轮次）。
func marshalJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return raw
}

// questionPayloads 把提问镜像成事件契约结构。
func questionPayloads(questions []plan.Question) []types.QuestionPayload {
	out := make([]types.QuestionPayload, 0, len(questions))
	for _, q := range questions {
		p := types.QuestionPayload{
			Header:      q.Header,
			Question:    q.Question,
			MultiSelect: q.MultiSelect,
		}
		for _, o := range q.Options {
			p.Options = append(p.Options, types.QuestionOptionPayload{
				Label:       o.Label,
				Description: o.Description,
			})
		}
		out = append(out, p)
	}
	return out
}

// allowedPromptPayloads 把授权申请镜像成事件契约结构。
func allowedPromptPayloads(allowed []plan.AllowedPrompt) []types.AllowedPromptPayload {
	if len(allowed) == 0 {
		return nil
	}
	out := make([]types.AllowedPromptPayload, 0, len(allowed))
	for _, a := range allowed {
		out = append(out, types.AllowedPromptPayload{Tool: a.Tool, Prompt: a.Prompt})
	}
	return out
}
