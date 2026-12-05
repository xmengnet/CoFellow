package webapi

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"time"

	"liyp.cc/cofellow/internal/logging"
)

var httpLog = logging.New("webapi")

// logMiddleware 记录每个 HTTP 请求的最终状态与耗时。
//
// 级别按结果分流：2xx/3xx 只进 debug（静态资源与 SSE 太频繁），
// 4xx 进 warn，5xx 进 error。默认 info 下留下的正好是该看的失败请求。
// 不记录 query 与请求体：query 可能带一次性参数，正文归业务自己负责。
func (s *Server) logMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)

		status := rec.status
		if status == 0 {
			// handler 没写状态也没写正文：net/http 会按 200 收尾。
			status = http.StatusOK
		}
		level := logging.LevelDebug
		state := "completed"
		switch {
		case status >= 500:
			level = logging.LevelError
			state = "failed"
		case status >= 400:
			level = logging.LevelWarn
			state = "failed"
		}
		httpLog.Log(level, "http.request", "HTTP request completed", nil, logging.Fields{
			Status:   state,
			Duration: time.Since(start),
			Context: map[string]any{
				"method": r.Method,
				"path":   r.URL.Path,
				"status": status,
				"bytes":  rec.bytes,
			},
		})
	})
}

// statusRecorder 捕获状态码与字节数，同时把 Flush/Hijack 透传下去：
// SSE 依赖 Flusher，终端 WebSocket 升级依赖 Hijacker，包装层必须保持
// 这两个能力，否则会从「多一条日志」变成「流式与终端全挂」。
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := r.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("webapi: underlying ResponseWriter does not support hijacking")
}

// Unwrap 让 http.ResponseController 能拿到底层 writer。
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}
