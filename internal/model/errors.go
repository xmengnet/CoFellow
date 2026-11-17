package model

import (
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
}

func (e *APIError) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 500 {
		body = body[:500] + "…"
	}
	return fmt.Sprintf("%s api returned error (status %d): %s", e.Provider, e.StatusCode, body)
}

// Retryable 判断该状态码是否值得重试：限流、请求超时与服务端错误。
func (e *APIError) Retryable() bool {
	if e == nil {
		return false
	}
	switch e.StatusCode {
	case http.StatusRequestTimeout, http.StatusTooManyRequests,
		http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return e.StatusCode >= 500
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
