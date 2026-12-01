package model

import (
	"context"
	"errors"
	"net/http"
	"time"

	"zcode-go/internal/logging"
)

// modelLog 记录 HTTP 层的重试与最终失败。模型响应本身由 core.loop 结算；
// 这里补的是「重试了几次、被什么状态码挡回」——最终成功时上层日志看不到
// 中间失败，而 429/5xx 的排查恰恰依赖尝试级的证据。
var modelLog = logging.New("adapters.model")

const (
	// streamMaxAttempts 单次模型请求的最大尝试次数（含首次）。
	streamMaxAttempts = 3
	// streamRetryBase 首次退避时长，之后指数递增。
	streamRetryBase = 400 * time.Millisecond
	// streamRetryCap 单次退避上限，避免 Retry-After 过大时卡死用户。
	streamRetryCap = 5 * time.Second
	// defaultHeaderTimeout 等待响应头的上限；流式正文总时长交给调用方 context。
	defaultHeaderTimeout = 90 * time.Second
)

// newStreamHTTPClient 构造流式 HTTP 客户端。
// 刻意不设置 http.Client.Timeout：它会覆盖整个响应体读取，长推理/长工具输出会被硬截断。
// 连接与响应头用 Transport.ResponseHeaderTimeout 兜底，正文时长由调用方 ctx 控制。
func newStreamHTTPClient(headerTimeout time.Duration) *http.Client {
	if headerTimeout <= 0 {
		headerTimeout = defaultHeaderTimeout
	}
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			ResponseHeaderTimeout: headerTimeout,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          16,
			IdleConnTimeout:       90 * time.Second,
		},
	}
}

// postStream 发送流式请求，并在“尚未开始读流”阶段对可恢复错误做有限退避重试。
// build 每次调用都必须返回新的 *http.Request；调用方可复用同一个请求体字节切片。
func postStream(ctx context.Context, client *http.Client, provider string, build func() (*http.Request, error)) (*http.Response, error) {
	var lastErr error
	for attempt := 0; attempt < streamMaxAttempts; attempt++ {
		if attempt > 0 {
			delay := streamRetryDelay(attempt, lastErr)
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}

		req, err := build()
		if err != nil {
			return nil, err
		}

		resp, err := client.Do(req)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			netErr := &NetworkError{Provider: provider, Op: "request", Err: err}
			lastErr = netErr
			if !networkRetryable(err) {
				return nil, netErr
			}
			if attempt+1 < streamMaxAttempts {
				modelLog.Log(logging.LevelWarn, "model.http.retry", "Retrying model request after network error", netErr, logging.Fields{
					Status:  "waiting",
					Context: map[string]any{"provider": provider, "attempt": attempt + 1, "maxAttempts": streamMaxAttempts, "retryInMs": streamRetryDelay(attempt, netErr).Milliseconds()},
				})
			}
			continue
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp, nil
		}

		body := limitedReadAll(resp.Body)
		_ = resp.Body.Close()
		apiErr := newAPIError(provider, resp.StatusCode, string(body), parseRetryAfter(resp.Header.Get("Retry-After")))
		if !apiErr.Retryable() {
			return nil, apiErr
		}
		if attempt+1 < streamMaxAttempts {
			modelLog.Log(logging.LevelWarn, "model.http.retry", "Retrying model request after HTTP error", apiErr, logging.Fields{
				Status: "waiting",
				Context: map[string]any{
					"provider":    provider,
					"statusCode":  resp.StatusCode,
					"attempt":     attempt + 1,
					"maxAttempts": streamMaxAttempts,
					"retryInMs":   streamRetryDelay(attempt, apiErr).Milliseconds(),
					"bodyBytes":   len(body),
				},
			})
		}
		lastErr = apiErr
	}
	return nil, lastErr
}

// streamRetryDelay 计算第 attempt 次失败后到下一次尝试的退避。
// attempt 是已经失败的尝试序号（0 表示首次失败）。
func streamRetryDelay(attempt int, lastErr error) time.Duration {
	delay := streamRetryBase << attempt
	var apiErr *APIError
	if errors.As(lastErr, &apiErr) && apiErr.RetryAfter > 0 {
		delay = apiErr.RetryAfter
	}
	if delay > streamRetryCap {
		delay = streamRetryCap
	}
	return delay
}

// networkRetryable 判断连接层错误是否值得重试。
// context 取消/超时不重试（那是用户动作或上层预算），其余连接错误按可恢复处理。
func networkRetryable(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return true
}
