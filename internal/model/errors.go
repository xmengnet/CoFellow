package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// APIError 表示供应商返回的非 2xx 响应。
// UI 依赖 StatusCode 做可读错误分类，因此不要把状态码吞进字符串。
type APIError struct {
	Provider   string
	StatusCode int
	Body       string
	RetryAfter time.Duration
	// ErrorType / ErrorCode 是从错误体里解析出的供应商分类
	// （如 invalid_request_error / context_length_exceeded）。
	// 错误体形状各家不同，解析不到时留空；日志靠 Code() 至少能带上 HTTP 状态。
	ErrorType string
	ErrorCode string
}

func (e *APIError) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 500 {
		body = truncateUTF8Prefix(body, 500) + "…"
	}
	return fmt.Sprintf("%s api returned error (status %d): %s", e.Provider, e.StatusCode, body)
}

// StatusCodeValue 实现内部状态码访问器，让内核层在**不 import 本包**的前提下
// 判断「这是 HTTP 级失败还是流内错误」。
//
// 为什么需要解耦：loop 是 model 的调用方（model 依赖 loop 的 ModelStepResponse），
// 反向 import 会成环。用结构化接口（有 StatusCodeValue 的错误）替代类型断言，
// 内核只看「状态码是几」，不需要知道 APIError 的实现细节。
func (e *APIError) StatusCodeValue() int {
	if e == nil {
		return 0
	}
	return e.StatusCode
}

// Code 让结构化日志的 error.code 带上可聚合的分类：
// 优先错误体里的 code/type，其次 HTTP 状态（http_400）。
// 日志的 newErrorInfo 通过这个接口取值，因此各协议客户端不必各写一套。
func (e *APIError) Code() string {
	if e == nil {
		return ""
	}
	if e.ErrorCode != "" {
		return e.ErrorCode
	}
	if e.ErrorType != "" {
		return e.ErrorType
	}
	if e.StatusCode > 0 {
		return "http_" + strconv.Itoa(e.StatusCode)
	}
	return ""
}

// newAPIError 构造 APIError 并顺带解析错误体分类。
// 各协议客户端（OpenAI / Responses / Anthropic）与 HTTP 层共用，
// 避免某条路径忘了填 ErrorType/ErrorCode，日志里就只能看到状态码。
func newAPIError(provider string, statusCode int, body string, retryAfter time.Duration) *APIError {
	e := &APIError{
		Provider:   provider,
		StatusCode: statusCode,
		Body:       body,
		RetryAfter: retryAfter,
	}
	e.ErrorType, e.ErrorCode = parseAPIErrorBody([]byte(body))
	return e
}

// parseAPIErrorBody 从错误体提取供应商分类。兼容常见形状：
//
//	{"error":{"type":"invalid_request_error","code":"context_length_exceeded"}}
//	{"type":"error","error":{"type":"rate_limit_error"}}
//	{"error":"plain text"}                  → 无分类
//	{"code":400,"message":"..."}            → code 可能是数字
//
// 解析失败不是错误：错误体常常是纯文本或网关自造的 JSON。
func parseAPIErrorBody(body []byte) (typ, code string) {
	var payload map[string]any
	if len(body) == 0 || json.Unmarshal(body, &payload) != nil {
		return "", ""
	}
	if nested, ok := payload["error"].(map[string]any); ok {
		return stringField(nested["type"]), codeField(nested["code"])
	}
	return stringField(payload["type"]), codeField(payload["code"])
}

func stringField(value any) string {
	if s, ok := value.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func codeField(value any) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		// 有些网关把错误码写成数字；整数化后再转字符串。
		return strconv.FormatInt(int64(v), 10)
	}
	return ""
}

// Retryable 判断该状态码是否值得在读取流之前自动重试。
//
// 与上层展示用的「可重试」不是一回事（那个只决定是否给用户一个重试按钮）：
//   - 429：**可重试**（对齐原版 failure-classifier.ts:198）。
//     供应商要求降速，但它同时会给出 Retry-After；按该时长等待是唯一正确的
//     响应方式，直接失败只是把限流转成「整轮白跑」。改造前这里返回 false，
//     中转渠道一次并发限流就能打断几分钟的长任务。
//     例外是配额/套餐类终止码（见 isTerminalRateLimit），它们不是「稍后再试」，
//     重试到天亮也不会成功，必须立刻交给用户。
//   - 408 与 5xx：典型瞬时故障，按指数退避重试。
//   - 400 不在这里处理：网关会把上游瞬时故障包成 400，这类值得再试一次，
//     但同一个状态码也涵盖 stream_options 不兼容等确定性参数错（需要换请求体，
//     见 openai.go 的兜底）。因此 400 的重试由调用方在看清错误体后决定，
//     无差别重发会抢跑掉那些需要换 body 的分支。
func (e *APIError) Retryable() bool {
	if e == nil {
		return false
	}
	switch e.StatusCode {
	case http.StatusRequestTimeout,
		http.StatusTooManyRequests,
		http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return !isTerminalRateLimit(e)
	}
	return e.StatusCode >= 500
}

// terminalRateLimitCodes 是「限流语义但不可恢复」的供应商终止码与错误码。
//
// 对齐原版 failure-provider-business-codes.ts 的 TERMINAL_RATE_LIMIT_MAPPING：
// 配额耗尽、套餐用尽、组织/项目级别的消费上限都不属于「稍后重试」，
// 它们要用户充值或改套餐。把这类当成普通 429 重试，会连撞 10 次、白等几分钟，
// 最后仍然失败，用户看到的还只是一句含糊的「请求过于频繁」。
var terminalRateLimitCodes = []string{
	// OpenAI 系
	"insufficient_quota",
	"credit_balance_exhausted",
	"organization_spend_limit_exceeded",
	"project_spend_limit_exceeded",
	"organization_usage_limit_exceeded",
	"exceeded_current_quota_error",
	// 智谱 / BigModel 系
	"2056", "20097",
	// DeepSeek / 其他中转
	"1316", "1317", "1318", "1319", "1320", "1321",
}

// isTerminalRateLimit 判断一个 429 是否属于「重试也没用」的配额类终止。
//
// 判定读结构化字段（ErrorCode / ErrorType）与响应体文本两条路径：
// 不同中转把同一个终止码放在不同位置，只认一个会漏。
// 只看 429：同样的 code 出现在别的状态码下语义不同（例如超窗也复用 1316 系列）。
func isTerminalRateLimit(e *APIError) bool {
	if e == nil || e.StatusCode != http.StatusTooManyRequests {
		return false
	}
	candidates := []string{e.ErrorCode, e.ErrorType}
	for _, c := range candidates {
		c = strings.TrimSpace(strings.ToLower(c))
		if c == "" {
			continue
		}
		for _, terminal := range terminalRateLimitCodes {
			if c == terminal {
				return true
			}
		}
	}
	// 响应体兜底：部分中转不回结构化字段，只在 message 里带原文。
	// 刻意不匹配裸 "quota"：它在中转文案里出现得太随意（"quota exceeded, retry later"
	// 恰恰是可恢复的并发限流），误判会把该等的限流转成直接失败。
	lower := strings.ToLower(e.Body)
	for _, key := range []string{
		"insufficient_quota",
		"credit_balance",
		"spend_limit",
		"usage_limit_exceeded",
		"exceeded_current_quota",
	} {
		if strings.Contains(lower, key) {
			return true
		}
	}
	return false
}

// retryableBadRequest 判断一个 400 是否值得原样重发。
//
// 400 是个混合桶：既有真正的请求参数错（模型名、字段类型、上下文/输出超限），
// 也有网关/中转把上游瞬时故障包成一句笼统的
// 「The request could not be completed.」——后者再发一次往往就成功。
//
// 实测（magpie 网关 + opendesign 上游，2026-11-26）：temperature 越界这种
// 确定性参数错，返回的正是同一句笼统文案，错误体里没有任何可判别的字段。
// 也就是说错误体无法区分这两类，keyword 猜测只会把确定性失败也重试、
// 或者反过来漏掉真正的瞬时故障。因此这里不分内容，统一只重试一次：
// 瞬时故障能救回，确定性失败最多多等一轮退避，结果仍把原始响应体交回用户。
//
// 唯一不重试的是限流类 400：有些中转把限流塞进 400，这时重发只会加重限流，
// 与 429 的处置保持一致（交给用户决定何时再试）。
func retryableBadRequest(apiErr *APIError) bool {
	if apiErr == nil || apiErr.StatusCode != http.StatusBadRequest {
		return false
	}
	lower := strings.ToLower(apiErr.Body)
	for _, hint := range []string{"rate limit", "rate_limit", "too many requests", "quota", "concurrency"} {
		if strings.Contains(lower, hint) {
			return false
		}
	}
	return true
}

// NetworkError 表示连接、握手或读取响应期间的网络层失败。
type NetworkError struct {
	Provider string
	Op       string
	Err      error
}

func (e *NetworkError) Error() string {
	return fmt.Sprintf("%s %s failed: %v", e.Provider, e.Op, e.Err)
}

func (e *NetworkError) Unwrap() error { return e.Err }

// StreamRecoverable 声明网络层失败属于可重开的断流。
// 用户主动取消/调用方超时的 context.Canceled 会在内核侧先被拦下，
// 不会因为这里返回 true 而被误恢复。
func (e *NetworkError) StreamRecoverable() bool { return true }

func (e *NetworkError) StreamRecoveryKind() string { return "network_error" }

// Timeout 判断是否超时（供 UI 区分“网络失败”和“等待过久”）。
func (e *NetworkError) Timeout() bool {
	var ne net.Error
	return errors.As(e.Err, &ne) && ne.Timeout()
}

// parseRetryAfter 解析 Retry-After：秒数或 HTTP 日期，失败返回 0。
func parseRetryAfter(raw string) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// limitedReadAll 读取错误响应体，避免异常服务端返回超大内容。
func limitedReadAll(r io.Reader) []byte {
	body, _ := io.ReadAll(io.LimitReader(r, 64*1024))
	return body
}
