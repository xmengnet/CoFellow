package session

// errors.go：轮次错误的可读分类（kernel-ui-decoupling-spec.md §10.1 A 表 #3）。
//
// 原实现长在 internal/ui/chat_errors.go，只服务桌面错误卡片；Bot / CLI / 手机
// 同样需要把底层错误翻译成可读文案，因此下沉为内核公共件。
// 只做展示分类，不改变重试逻辑。

import (
	"context"
	"errors"
	"strings"

	"zcode-go/internal/model"
)

// TurnErrorInfo 是错误展示需要的可读信息。
type TurnErrorInfo struct {
	Title     string
	Detail    string
	Retryable bool
}

// ClassifyTurnError 把底层错误翻译成用户能理解的中文提示。
func ClassifyTurnError(err error) TurnErrorInfo {
	if err == nil {
		return TurnErrorInfo{Title: "本轮执行失败", Retryable: true}
	}

	if errors.Is(err, context.Canceled) {
		return TurnErrorInfo{Title: "已停止本轮响应", Detail: "你可以修改问题后重新发送。", Retryable: true}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return TurnErrorInfo{Title: "请求超时", Detail: "等待模型响应超时，请重试或换用更快的模型。", Retryable: true}
	}

	var apiErr *model.APIError
	if errors.As(err, &apiErr) {
		detail := compactErrorBody(apiErr.Body)
		switch apiErr.StatusCode {
		case 401, 403:
			return TurnErrorInfo{Title: "密钥无效或无权限", Detail: detail, Retryable: false}
		case 404:
			return TurnErrorInfo{Title: "模型或接口地址不存在", Detail: detail, Retryable: false}
		case 429:
			return TurnErrorInfo{Title: "请求过于频繁", Detail: detail, Retryable: true}
		case 408:
			return TurnErrorInfo{Title: "请求超时", Detail: detail, Retryable: true}
		}
		if apiErr.StatusCode >= 500 {
			return TurnErrorInfo{Title: "模型服务暂时不可用", Detail: detail, Retryable: true}
		}
		lower := strings.ToLower(apiErr.Body)
		if apiErr.StatusCode == 400 && (strings.Contains(lower, "context") || strings.Contains(lower, "token") ||
			strings.Contains(lower, "length") || strings.Contains(lower, "too long")) {
			return TurnErrorInfo{Title: "上下文超出模型限制", Detail: detail, Retryable: true}
		}
		return TurnErrorInfo{Title: "本轮执行失败", Detail: detail, Retryable: true}
	}

	var netErr *model.NetworkError
	if errors.As(err, &netErr) {
		return TurnErrorInfo{Title: "网络连接失败", Detail: compactErrorBody(err.Error()), Retryable: true}
	}

	detail := compactErrorBody(err.Error())
	return TurnErrorInfo{Title: "本轮执行失败", Detail: detail, Retryable: true}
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
