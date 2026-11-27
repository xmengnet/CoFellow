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
		body = body[:500] + "…"
	}
	return fmt.Sprintf("%s api returned error (status %d): %s", e.Provider, e.StatusCode, body)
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
//   - 429：供应商明确要求降速，自动重试只会加重限流，直接停手交给用户。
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
		http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return e.StatusCode >= 500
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
