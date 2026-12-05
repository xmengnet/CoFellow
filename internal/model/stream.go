package model

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/logging"
)

// modelLog 记录 HTTP 层的重试与最终失败。模型响应本身由 core.loop 结算；
// 这里补的是「重试了几次、被什么状态码挡回」——最终成功时上层日志看不到
// 中间失败，而 429/5xx 的排查恰恰依赖尝试级的证据。
var modelLog = logging.New("adapters.model")

// streamRetryBase 首次退避时长，之后指数递增（对齐原版 2s）。
//
// 是 var 而不是 const，只为让同包测试把它缩短到毫秒级：
// 走真实路径的重试测试若等 2s×指数，单个用例就要十几秒，全量测试会被拖垮。
// 生产代码从不写它（grep 可验证），因此不存在并发改写风险。
var streamRetryBase = 2 * time.Second

const (
	// streamMaxAttempts 单次模型请求的最大尝试次数（含首次）。
	//
	// 对齐原版 ZCode（adapters/src/model/retry-policy.ts 的 DEFAULT_MAX_RETRIES = 10，
	// maxAttempts = 11）：中转渠道的瞬时抖动（502/EOF/上游重置）比直连密集得多，
	// 3 次的总预算只有 1.2 秒退避，扛不住一次像样的抖动，整轮直接失败。
	// 这里只覆盖「尚未开始读流」阶段；流中途断线由 core 的 stream recovery 负责。
	streamMaxAttempts = 11
	// streamRetryCap 单次退避上限（对齐原版 maxDelayMs = 60s）：
	// 既避免 Retry-After 过大时卡死用户，也约束指数增长。
	streamRetryCap = 60 * time.Second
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
				wait := streamRetryDelay(attempt, netErr)
				modelLog.Log(logging.LevelWarn, "model.http.retry", "Retrying model request after network error", netErr, logging.Fields{
					Status:  "waiting",
					Context: map[string]any{"provider": provider, "attempt": attempt + 1, "maxAttempts": streamMaxAttempts, "retryInMs": wait.Milliseconds()},
				})
				emitRetrying(ctx, provider, types.RetryingPayload{
					Kind:        "adapter_retry",
					Attempt:     attempt + 1,
					MaxAttempts: streamMaxAttempts - 1,
					WaitMs:      wait.Milliseconds(),
					Reason:      "network_error",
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
			wait := streamRetryDelay(attempt, apiErr)
			modelLog.Log(logging.LevelWarn, "model.http.retry", "Retrying model request after HTTP error", apiErr, logging.Fields{
				Status: "waiting",
				Context: map[string]any{
					"provider":    provider,
					"statusCode":  resp.StatusCode,
					"attempt":     attempt + 1,
					"maxAttempts": streamMaxAttempts,
					"retryInMs":   wait.Milliseconds(),
					"bodyBytes":   len(body),
				},
			})
			emitRetrying(ctx, provider, types.RetryingPayload{
				Kind:        "adapter_retry",
				Attempt:     attempt + 1,
				MaxAttempts: streamMaxAttempts - 1,
				WaitMs:      wait.Milliseconds(),
				Reason:      httpReason(resp.StatusCode),
				StatusCode:  resp.StatusCode,
			})
		}
		lastErr = apiErr
	}
	return nil, lastErr
}

// streamRetryDelay 计算第 attempt 次失败后到下一次尝试的退避。
// attempt 是已经失败的尝试序号（0 表示首次失败）。
//
// 带正向抖动（对齐原版 retry-policy.ts 的 jitter: true）：
// 同一时刻被限流/被同一台上游拒绝的一批请求拿到的是同一个等待，
// 不加抖动会在同一毫秒一起醒来、再一起撞上去。抖动只往**后**加 0~20%，
// 不会缩短供应商要求的 Retry-After 冷却。
func streamRetryDelay(attempt int, lastErr error) time.Duration {
	delay := streamRetryBase << attempt
	var apiErr *APIError
	if errors.As(lastErr, &apiErr) && apiErr.RetryAfter > 0 {
		delay = apiErr.RetryAfter
	}
	if delay > streamRetryCap {
		delay = streamRetryCap
	}
	return delay + retryJitter(delay)
}

// retryJitter 返回 [0, 20%*delay) 的正向抖动。
// maxJitter 与上限同量级（原版是 5s 绝对上限），避免超长退避被抖出一分钟以上的随机差。
func retryJitter(delay time.Duration) time.Duration {
	if delay <= 0 {
		return 0
	}
	spread := delay / 5
	const maxJitter = 5 * time.Second
	if spread > maxJitter {
		spread = maxJitter
	}
	if spread <= 0 {
		return 0
	}
	return time.Duration(rand.Int63n(int64(spread)))
}

// networkRetryable 判断连接层错误是否值得重试。
// context 取消/超时不重试（那是用户动作或上层预算），其余连接错误按可恢复处理。
func networkRetryable(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return true
}

// streamIdleTimeout 是「已经收到响应头之后，多久没有收到新字节就判定流已卡死」。
//
// 对齐原版 DEFAULT_MODEL_STREAM_IDLE_TIMEOUT_MS = 600_000
// （contracts/src/config/index.ts:284）。
//
// 为什么必须有它：TCP 与网关都不会主动告诉你流已经死了。半开连接、被中间设备
// 静默丢弃、上游进程挂住，这三种情况下 ReadString 会一直阻塞，而调用方 ctx
// 往往没有任何超时（长任务可能跑几十分钟）。用户看到的就是「界面一直转圈、
// 日志里什么都没有」。这个看门狗把「无限等待」变成「一次可恢复的断流」。
//
// 取值比正文总时长大得多，是因为慢推理是真的会安静很久（深度思考型模型
// 先算几分钟再吐字），判太紧会把正常轮次反复掐断。
const streamIdleTimeout = 600 * time.Second

// idleWatchdog 是流读取的空闲看门狗。
//
// 工作方式有个容易搞错的前提：**必须用 WatchCtx 构造 HTTP 请求**。
// go 的 http 正文读取只认「构造请求时那个 ctx」，读到一半再去取消别的 ctx
// 没有任何作用——ReadString 会一直阻塞在那里。所以流程是：
//  1. WatchCtx(ctx) 拿一个可取消的子 ctx，用它发起请求；
//  2. 收到 200 之后再 Arm() 启动计时（响应头阶段由 ResponseHeaderTimeout 兜底，
//     归 adapter 的重试管，不该算成「流空闲」）；
//  3. 每读到一行 Touch() 重置计时；
//  4. 超时即 cancel 子 ctx，阻塞中的读取立刻返回错误；
//  5. 结束时 Close() 释放计时器与子 ctx。
type idleWatchdog struct {
	cancel context.CancelFunc
	timer  *time.Timer
	// timedOut 用于把「看门狗触发」与「调用方自己取消 ctx」区分开：
	// 两者都表现为读取返回 ctx.Canceled，但语义完全不同——前者可恢复，
	// 后者是用户动作，绝不能重试。
	timedOut atomic.Bool
	timeout  time.Duration
	once     sync.Once
}

// WatchCtx 派生一个可被看门狗取消的子 ctx，必须用它构造 HTTP 请求。
// 返回的 *idleWatchdog 在 timeout<=0 时是 no-op。
func newIdleWatchdog(ctx context.Context, timeout time.Duration) (context.Context, *idleWatchdog) {
	if timeout <= 0 {
		return ctx, &idleWatchdog{}
	}
	watchCtx, cancel := context.WithCancel(ctx)
	return watchCtx, &idleWatchdog{cancel: cancel, timeout: timeout}
}

// Arm 在收到响应头之后启动空闲计时。
func (w *idleWatchdog) Arm() {
	if w == nil || w.cancel == nil || w.timeout <= 0 {
		return
	}
	w.timer = time.AfterFunc(w.timeout, func() {
		w.timedOut.Store(true)
		w.cancel()
	})
}

// touch 重置空闲计时。读到任何一行（包括空行与注释行）都算「流还活着」。
func (w *idleWatchdog) touch() {
	if w == nil || w.timer == nil {
		return
	}
	w.timer.Reset(w.timeout)
}

// Close 停止看门狗并释放子 ctx。对 nil 与重复调用安全。
func (w *idleWatchdog) Close() {
	if w == nil {
		return
	}
	w.once.Do(func() {
		if w.timer != nil {
			w.timer.Stop()
		}
		if w.cancel != nil {
			w.cancel()
		}
	})
}

// TimedOut 报告这次读取结束是否由空闲超时触发。
func (w *idleWatchdog) TimedOut() bool {
	return w != nil && w.timedOut.Load()
}

// classifyStreamReadError 把读取失败的原始错误翻译成可区分的两类：
//   - 空闲超时：交给内核按「断流」恢复（可重开）
//   - 其余：原样返回，由上层按既有策略处理
//
// 必须区分，因为看门狗是靠 cancel 子 ctx 打断读取的，错误文本与用户主动
// 停止完全一样（context canceled）。不分开就会把「用户按了停止」误判成断流、
// 再自动重开一次——那是最坏的用户体验。
func classifyStreamReadError(readErr error, watchdog *idleWatchdog) error {
	if watchdog != nil && watchdog.TimedOut() {
		return &StreamIdleTimeoutError{Timeout: watchdog.timeout, Cause: readErr}
	}
	return readErr
}

// StreamIdleTimeoutError 表示流在超时时长内没有任何新数据。
//
// 单独一个类型而不是复用 NetworkError：UI 要能显示「等待过久」而不是
// 「网络连接失败」，运维也要能从日志一眼区分「对端断开」与「对端不动了」。
type StreamIdleTimeoutError struct {
	Timeout time.Duration
	// Cause 是打断读取的底层错误（看门狗是靠取消子 ctx 打断的，
	// 所以通常就是 context.Canceled）。只供日志诊断，**刻意不参与错误链**。
	Cause error
}

func (e *StreamIdleTimeoutError) Error() string {
	return fmt.Sprintf("model stream idle for more than %s", e.Timeout)
}

// StreamRecoverable 声明这是一次可重开的断流。
//
// 用结构化接口而不是让内核做类型断言：loop 是 model 的调用方，反向 import 会成环。
func (e *StreamIdleTimeoutError) StreamRecoverable() bool { return true }

// StreamRecoveryKind 让日志/事件能区分「流卡住」与「对端断开」。
func (e *StreamIdleTimeoutError) StreamRecoveryKind() string { return "stream_idle_timeout" }

// 刻意**不实现** Unwrap()：Cause 是 context.Canceled（看门狗取消子 ctx 的结果），
// 一旦暴露进错误链，上层任何一句 errors.Is(err, context.Canceled) 都会把
// 「流卡死」误判成「用户取消」，从而拒绝重开——这正是我们要避免的情形。
// 需要根因时读 Cause 字段。

// emitRetrying 把「即将重试」广播给界面。
//
// 必须带 scope 守卫：子智能体与内部辅助调用（记忆召回/提炼）复用同一个 client 与
// 同一个 ctx 链，若无条件发事件，子代理的重试会显示成父会话在重试。
// 这跟 emitText / emitReasoning 的判定顺序一致：先看 scope，再看有没有 sink。
func emitRetrying(ctx context.Context, provider string, p types.RetryingPayload) {
	if types.StreamScope(ctx) != "" {
		return
	}
	if types.TurnSinkFrom(ctx) == nil {
		return
	}
	types.EmitTurnEvent(ctx, types.EventRetrying, p)
}

// httpReason 把状态码映射成可检索的失败类别。
func httpReason(status int) string {
	switch status {
	case http.StatusTooManyRequests:
		return "http_429_rate_limited"
	case http.StatusRequestTimeout:
		return "http_408_timeout"
	}
	if status >= 500 {
		return "http_5xx"
	}
	return "http_error"
}
