package adapter

import (
	"context"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/types"
)

// handleQuestionAsked 把内核的澄清提问（AskUserQuestion）转成 ACP 的
// elicitation/create 表单请求。
//
// 为什么用 elicitation 而不是自己造一条消息：ACP 里只有 elicitation 能让
// Agent 向用户要结构化输入并拿到回包；发一条普通消息用户没法「回答」。
//
// 客户端没声明 elicitation.form 时什么都不做：内核的提问窗口会按超时
// 自动收口，比在这里假装问过更诚实。
func (a *Agent) handleQuestionAsked(st *sessionState, p types.QuestionAskedPayload) {
	if len(p.Questions) == 0 {
		return
	}
	if !a.supportsElicitation() {
		// 客户端没有 elicitation 能力：没有别的办法把问题交给用户。
		// 直接忽略这批提问，让模型带着「用户未回答」继续——比让整轮
		// 挂到内核超时（默认可能永不触发）好得多。
		a.logf("acp: 会话 %s 有澄清提问，但客户端未声明 elicitation.form，按忽略处理", st.id)
		if a.cfg.Service != nil {
			_ = a.cfg.Service.DeclineQuestions(st.id, p.RequestID)
		}
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.trackElicitation(p.RequestID, cancel)

	go func() {
		defer a.untrackElicitation(p.RequestID)
		defer cancel()

		params := acp.ElicitationRequest{
			Mode:            acp.ElicitationModeForm,
			Message:         elicitationMessage(p.Questions),
			RequestedSchema: elicitationSchema(p.Questions),
			SessionID:       st.id,
		}
		var resp acp.ElicitationResponse
		if rerr := a.conn.CallInto(ctx, "elicitation/create", params, &resp); rerr != nil {
			// 客户端断开、请求被取消（内核已超时收口）、或没实现该方法：
			// 都不再补答，让内核按自己的路径收尾。
			a.logf("acp: 会话 %s 的 elicitation 未完成：%s", st.id, rerr.Message)
			return
		}

		switch resp.Action {
		case acp.ElicitationAccept:
			answers := make(map[string]string, len(resp.Content))
			for k, v := range resp.Content {
				answers[k] = stringifyAnswer(v)
			}
			if a.cfg.Service != nil {
				if err := a.cfg.Service.RespondQuestions(st.id, p.RequestID, answers); err != nil {
					a.logf("acp: 提交澄清答案失败（会话 %s）：%v", st.id, err)
				}
			}
		case acp.ElicitationDecline, acp.ElicitationCancel:
			if a.cfg.Service != nil {
				if err := a.cfg.Service.DeclineQuestions(st.id, p.RequestID); err != nil {
					a.logf("acp: 忽略澄清提问失败（会话 %s）：%v", st.id, err)
				}
			}
		}
	}()
}

// handleQuestionSettled 在内核收口提问时取消还在等的 elicitation 请求。
//
// 不取消的话客户端会一直挂着一张已经无效的表单，用户填完也提交不进去。
func (a *Agent) handleQuestionSettled(p types.InteractionSettledPayload) {
	a.cancelElicitation(p.RequestID)
}

func (a *Agent) supportsElicitation() bool {
	return a.supports(func(c acp.ClientCapabilities) bool {
		return c.Elicitation != nil && c.Elicitation.Form != nil
	})
}

// elicitationMessage 是表单顶部的说明文字。
func elicitationMessage(questions []types.QuestionPayload) string {
	if len(questions) == 1 {
		return questions[0].Question
	}
	var b strings.Builder
	b.WriteString("请回答以下问题：")
	for _, q := range questions {
		b.WriteString("\n- " + q.Question)
	}
	return b.String()
}

// elicitationSchema 把问题列表转成 JSON Schema。
//
// 属性名直接用问题原文：内核的答案表就是按问题原文做键的
// （plan.Controller 的 answers[q.Question]），这样回包不用再建映射。
func elicitationSchema(questions []types.QuestionPayload) map[string]any {
	props := make(map[string]any, len(questions))
	required := make([]string, 0, len(questions))

	for _, q := range questions {
		key := q.Question
		if key == "" {
			continue
		}
		prop := map[string]any{"title": key}
		if q.Header != "" {
			prop["description"] = q.Header
		}

		if len(q.Options) == 0 {
			// 没有候选项：自由文本。
			prop["type"] = "string"
		} else {
			labels := make([]string, 0, len(q.Options))
			for _, o := range q.Options {
				if o.Label == "" {
					continue
				}
				labels = append(labels, o.Label)
			}
			if q.MultiSelect {
				prop["type"] = "array"
				prop["items"] = map[string]any{"type": "string", "enum": labels}
			} else {
				prop["type"] = "string"
				prop["enum"] = labels
			}
		}

		props[key] = prop
		required = append(required, key)
	}

	return map[string]any{
		"type":       "object",
		"properties": props,
		"required":   required,
	}
}

// stringifyAnswer 把 elicitation 回包的值转成内核要的字符串。
//
// 多选是数组：用「, 」连接，与桌面端多选答案的展示口径一致。
func stringifyAnswer(v any) string {
	switch val := v.(type) {
	case nil:
		return ""
	case string:
		return val
	case []any:
		parts := make([]string, 0, len(val))
		for _, item := range val {
			if s := stringifyAnswer(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	case []string:
		return strings.Join(val, ", ")
	case bool:
		if val {
			return "是"
		}
		return "否"
	default:
		return fmt.Sprint(val)
	}
}

// handlePlanApprovalAsked 把方案审批映射成 elicitation 表单。
//
// ACP 没有「方案审批」概念，但 elicitation 正好能表达「给用户看一段内容、
// 让他选批准/拒绝」。不处理的话：计划模式一开，模型提交方案后内核会一直
// 等批准，而客户端永远收不到请求——整轮挂死。
func (a *Agent) handlePlanApprovalAsked(st *sessionState, p types.PlanApprovalAskedPayload) {
	if !a.supportsElicitation() {
		// 客户端不支持表单：没法让用户批准。按拒绝收口，让模型带着
		// 「方案未批准」继续，而不是挂死等一个永远不会来的批准。
		a.logf("acp: 会话 %s 有方案待审批，但客户端未声明 elicitation.form，按拒绝处理", st.id)
		if a.cfg.Service != nil {
			_ = a.cfg.Service.DeclinePlanApproval(st.id, p.RequestID)
		}
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.trackElicitation(p.RequestID, cancel)

	go func() {
		defer a.untrackElicitation(p.RequestID)
		defer cancel()

		params := acp.ElicitationRequest{
			Mode:    acp.ElicitationModeForm,
			Message: "方案已提交，批准后开始执行：\n\n" + p.Plan,
			RequestedSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					planDecisionKey: map[string]any{
						"type": "string",
						"enum": []string{planApprove, planReject},
					},
				},
				"required": []string{planDecisionKey},
			},
			SessionID: st.id,
		}
		var resp acp.ElicitationResponse
		if rerr := a.conn.CallInto(ctx, "elicitation/create", params, &resp); rerr != nil {
			a.logf("acp: 会话 %s 的方案审批未完成：%s", st.id, rerr.Message)
			return
		}
		if a.cfg.Service == nil {
			return
		}
		approved := resp.Action == acp.ElicitationAccept &&
			stringifyAnswer(resp.Content[planDecisionKey]) == planApprove
		if err := a.cfg.Service.RespondPlanApproval(st.id, p.RequestID, approved, "acp"); err != nil {
			a.logf("acp: 提交方案审批失败（会话 %s）：%v", st.id, err)
		}
	}()
}

// 方案审批表单的字段名与取值。
const (
	planDecisionKey = "决定"
	planApprove     = "批准"
	planReject      = "拒绝"
)
