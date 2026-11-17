package ui

import (
	"context"
	"errors"
	"strings"

	"zcode-go/internal/model"
)

// turnErrorInfo 是错误卡片需要的可读信息。
type turnErrorInfo struct {
	Title     string
	Detail    string
	Retryable bool
}

// classifyTurnError 把底层错误翻译成用户能理解的中文提示。
// 只做展示分类，不改变重试逻辑（重试仍由 retryLastTurn 复用原提问）。
func classifyTurnError(err error) turnErrorInfo {
	if err == nil {
		return turnErrorInfo{Title: "本轮执行失败", Retryable: true}
	}

	if errors.Is(err, context.Canceled) {
		return turnErrorInfo{Title: "已停止本轮响应", Detail: "你可以修改问题后重新发送。", Retryable: true}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return turnErrorInfo{Title: "请求超时", Detail: "等待模型响应超时，请重试或换用更快的模型。", Retryable: true}
	}

	var apiErr *model.APIError
	if errors.As(err, &apiErr) {
		detail := compactErrorBody(apiErr.Body)
		switch apiErr.StatusCode {
		case 401, 403:
			return turnErrorInfo{Title: "密钥无效或无权限", Detail: detail, Retryable: false}
		case 404:
			return turnErrorInfo{Title: "模型或接口地址不存在", Detail: detail, Retryable: false}
		case 429:
			return turnErrorInfo{Title: "请求过于频繁", Detail: detail, Retryable: true}
		case 408:
			return turnErrorInfo{Title: "请求超时", Detail: detail, Retryable: true}
		}
		if apiErr.StatusCode >= 500 {
			return turnErrorInfo{Title: "模型服务暂时不可用", Detail: detail, Retryable: true}
		}
		lower := strings.ToLower(apiErr.Body)
		if apiErr.StatusCode == 400 && (strings.Contains(lower, "context") || strings.Contains(lower, "token") ||
			strings.Contains(lower, "length") || strings.Contains(lower, "too long")) {
			return turnErrorInfo{Title: "上下文超出模型限制", Detail: detail, Retryable: true}
		}
		return turnErrorInfo{Title: "本轮执行失败", Detail: detail, Retryable: true}
	}

	var netErr *model.NetworkError
	if errors.As(err, &netErr) {
		return turnErrorInfo{Title: "网络连接失败", Detail: compactErrorBody(err.Error()), Retryable: true}
	}

	detail := compactErrorBody(err.Error())
	return turnErrorInfo{Title: "本轮执行失败", Detail: detail, Retryable: true}
}

// compactErrorBody 压缩错误详情：去掉多余空白并截断，避免撑爆错误卡片。
func compactErrorBody(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Join(strings.Fields(s), " ")
	const limit = 600
	runes := []rune(s)
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return s
}
