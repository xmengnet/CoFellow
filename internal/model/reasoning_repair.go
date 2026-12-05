package model

import (
	"errors"
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// isReasoningRejectionError 判断一个 400 是否在说「不要回放 reasoning」。
//
// 借 ZCode 的 repairReasoningHistoryAfterRejection 思路：不同 provider 对
// 历史 reasoning 的接受度不同（有的不认 reasoning_content，有的不认
// thinking/signature），但它们都用 400 表达。这里不按供应商分支，只按错误
// 文本里的窄化关键词判断；命中后剥掉 reasoning 重试一次，失败仍照常展示。
func isReasoningRejectionError(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 400 {
		return false
	}
	lower := strings.ToLower(apiErr.Body)
	for _, token := range []string{
		"reasoning_content",
		"reasoning content",
		"thinking block",
		"redacted_thinking",
		"signature",
		"reasoning is not",
		"reasoning not",
		"unsupported reasoning",
		"reasoning unsupported",
		"thinking is not",
		"thinking not",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

// stripReasoningForRetry 返回一份剥掉全部 assistant reasoning 的副本。
//
// ReasoningOmitted 让 replayReasoning 不再补空字符串：空 reasoning_content
// 和「没有该字段」在部分 provider 上是不同语义。
func stripReasoningForRetry(messages []types.ModelMessage) []types.ModelMessage {
	out := make([]types.ModelMessage, len(messages))
	copy(out, messages)
	for i := range out {
		if out[i].Role == types.RoleAssistant {
			out[i].Reasoning = ""
			out[i].ReasoningOmitted = true
		}
	}
	return out
}
