// Package profiling 提供由环境变量开关的本地 pprof 调试端点。
//
// 为什么需要它：内核/UI 的内存增长（堆目标值抬高、goroutine 泄漏、热路径
// 反复分配）必须靠真实会话的 profile 定位，而发布版不能常驻调试端口。
// 这个包只在 COFELLOW_PPROF 显式设置时启动，默认关闭；并且**只允许回环
// 地址**——pprof 会暴露堆内容、goroutine 栈与命令行，不能因为一个环境变量
// 就把它们放到局域网上。
//
// 用法：
//
//	COFELLOW_PPROF=1 ./cofellow                    # 127.0.0.1:6060
//	COFELLOW_PPROF=127.0.0.1:6060 ./cofellow
//	go tool pprof -http=:8081 http://127.0.0.1:6060/debug/pprof/heap
//
// 采集一段区间（例如跑完一轮长回答）的增量堆：
//
//	curl -o heap.pprof 'http://127.0.0.1:6060/debug/pprof/heap?seconds=30'
package profiling

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	envVar      = "COFELLOW_PPROF"
	defaultAddr = "127.0.0.1:6060"
)

// Server 是一个已启动的 pprof 监听器。Addr 是实际监听地址（端口写 0 时
// 由内核分配），调用方应把它打进日志，用户才能直接复制出 profile URL。
type Server struct {
	Addr string
	srv  *http.Server
}

// StartFromEnv 在 COFELLOW_PPROF 打开时启动 pprof 端点。
//
// 返回值语义：
//   - (nil, nil)：未开启（默认情况）；
//   - (*Server, nil)：已开始监听，调用方负责 Close；
//   - (nil, err)：环境变量写错（非回环地址、端口非法等），调用方应记录
//     日志并继续启动——排障开关不能阻断应用启动。
func StartFromEnv() (*Server, error) {
	addr, enabled, err := addrFromEnv()
	if err != nil || !enabled {
		return nil, err
	}
	return start(addr)
}

// Close 停止监听。nil 接收者是安全的，方便调用方直接 defer。
func (s *Server) Close() error {
	if s == nil || s.srv == nil {
		return nil
	}
	return s.srv.Close()
}

// addrFromEnv 把 COFELLOW_PPROF 解析成监听地址。
//
// 允许的取值：
//   - 空 / 0 / false / off：关闭；
//   - 1 / true / on：127.0.0.1:6060；
//   - host:port：host 必须是回环地址；:port 等价于 127.0.0.1:port。
//
// 返回的 enabled 为 false 时 addr 必须为空，调用方据此区分「没配」与
// 「配错了」。
func addrFromEnv() (string, bool, error) {
	raw := strings.TrimSpace(os.Getenv(envVar))
	switch strings.ToLower(raw) {
	case "", "0", "false", "off":
		return "", false, nil
	case "1", "true", "on":
		return defaultAddr, true, nil
	}

	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		return "", false, fmt.Errorf("%s=%q: 需要 1 或 host:port: %w", envVar, raw, err)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 0 || n > 65535 {
		return "", false, fmt.Errorf("%s=%q: 端口 %q 无效", envVar, raw, port)
	}

	switch host {
	case "":
		// ":6060" 会让 net.Listen 监听所有网卡，必须限定回环。
		host = "127.0.0.1"
	case "localhost":
		host = "127.0.0.1"
	default:
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return "", false, fmt.Errorf("%s=%q: 只允许回环地址（127.0.0.1 或 ::1）", envVar, raw)
		}
	}
	return net.JoinHostPort(host, port), true, nil
}

// start 在 addr 上监听并注册标准 pprof 路由。
//
// 刻意使用独立的 ServeMux，而不是 http.DefaultServeMux：后者可能被应用
// 其它包注册过，混在一起既容易撞路径，也让调试端点的暴露面失控。
func start(addr string) (*Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", addr, err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)

	srv := &http.Server{
		Handler: mux,
		// 只限制读请求头；CPU profile 会持续几十秒，不能设 WriteTimeout。
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("profiling: pprof server stopped: %v", err)
		}
	}()
	return &Server{Addr: ln.Addr().String(), srv: srv}, nil
}
