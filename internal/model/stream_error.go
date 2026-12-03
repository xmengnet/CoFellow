package model

import (
	"fmt"
	"strings"
)

// ProviderStreamError 是 HTTP 200 已开始、由 provider 在 SSE 流内声明的失败。
//
// 它必须和另外两类错误分开：
//   - NetworkError：读流失败/连接重置，属于传输抖动，可以安全重开；
//   - APIError：HTTP 非 2xx，adapter 层已经按状态码处理过。
//
// 流内 error event 是 provider 主动说“这轮不继续了”，默认不可重试。
// 只有错误体明确给出限流/过载/超时这类瞬时语义时才允许恢复；否则
// 把“模型拒绝、内容策略、循环保护”当成断流重试，只会把一次失败放大成
// 十次相同请求。判定刻意 fail-closed：未知的业务错误不猜、不重试。
type ProviderStreamError struct {
	Provider string
	// ErrorType / ErrorCode 是 provider 错误体里的结构化分类（可能为空）。
	ErrorType string
	ErrorCode string
	// Message 是 provider 的原文，保留给错误卡与日志。
	Message string
	// Retryable 只在有明确瞬时证据时为 true。
	Retryable bool
}

func (e *ProviderStreamError) Error() string {
	if e == nil {
		return "model stream returned an error"
	}
	body := strings.TrimSpace(e.Message)
	if body == "" {
		body = "model stream returned an error"
	}
	if typ := strings.TrimSpace(e.ErrorType); typ != "" {
		body += " (type: " + typ + ")"
	}
	if code := strings.TrimSpace(e.ErrorCode); code != "" {
		body += " (code: " + code + ")"
	}
	return fmt.Sprintf("%s api returned error (status 0): %s", e.Provider, body)
}

// StatusCodeValue 让内核继续把流内错误当成 status 0（与 HTTP 错误区分）。
func (e *ProviderStreamError) StatusCodeValue() int { return 0 }

// StreamRecoverable 是内核流恢复的唯一判据。显式返回 false 时，
// 即使错误文本里碰巧出现 timeout 之类的词，也不得再重试。
func (e *ProviderStreamError) StreamRecoverable() bool { return e != nil && e.Retryable }

func (e *ProviderStreamError) StreamRecoveryKind() string {
	if e != nil && e.Retryable {
		return "provider_transient"
	}
	return "provider_business"
}

// Code 让结构化日志按 provider 分类聚合。
func (e *ProviderStreamError) Code() string {
	if e == nil {
		return ""
	}
	if code := strings.TrimSpace(e.ErrorCode); code != "" {
		return code
	}
	if typ := strings.TrimSpace(e.ErrorType); typ != "" {
		return typ
	}
	return "stream_error"
}

// newProviderStreamError 构造流内错误并完成可重试性判定。
func newProviderStreamError(provider, code, typ, message string) *ProviderStreamError {
	return &ProviderStreamError{
		Provider:  provider,
		ErrorType: strings.TrimSpace(typ),
		ErrorCode: strings.TrimSpace(code),
		Message:   strings.TrimSpace(message),
		Retryable: isTransientProviderStreamFailure(code, typ, message),
	}
}

// isTransientProviderStreamFailure 只认“明确的瞬时证据”。
//
// 刻意不把 api_error / server_error / 500 / 502 / 503 / 504 当成可重试：
// 网关与中转经常用同一组结构表达业务停止（循环保护、内容策略、配额），
// 按状态码重试会把确定性失败变成十次无用请求。真正的 HTTP 级 5xx 在
// postStream 里已经按 APIError.Retryable() 处理过；这里只服务“流已经开始
// 之后 provider 又报错”的场景，宁可 fail-closed。
func isTransientProviderStreamFailure(code, typ, message string) bool {
	code = strings.ToLower(strings.TrimSpace(code))
	typ = strings.ToLower(strings.TrimSpace(typ))
	message = strings.ToLower(strings.TrimSpace(message))
	joined := code + " " + typ + " " + message

	// 配额/余额/消费上限是终止态：即使带 429 也不是「稍后再试」。
	for _, token := range []string{
		"insufficient_quota",
		"credit_balance",
		"spend_limit",
		"usage_limit_exceeded",
		"exceeded_current_quota",
		"quota exhausted",
	} {
		if strings.Contains(joined, token) {
			return false
		}
	}

	switch code {
	case "408", "429":
		return true
	}

	for _, token := range []string{
		"rate limit",
		"rate_limit",
		"ratelimit",
		"too many requests",
		"overloaded",
		"temporarily unavailable",
		"server_error",
		"internal server error",
		"service unavailable",
		"timeout",
		"timed out",
		"deadline exceeded",
		"connection reset",
		"econnreset",
		"epipe",
		"etimedout",
		"stream idle",
		"stream stalled",
	} {
		if strings.Contains(joined, token) {
			return true
		}
	}
	return false
}

// providerCodeString 把 SSE error.code 的 any 值收敛成字符串。
// 不同中转可能给数字、字符串或 null；空值不参与日志/判定。
func providerCodeString(code any) string {
	if code == nil {
		return ""
	}
	switch v := code.(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return fmt.Sprintf("%.0f", v)
	case int:
		return fmt.Sprintf("%d", v)
	case int64:
		return fmt.Sprintf("%d", v)
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}
