// Command gateway 是 CoFellow 手机远控的中继服务端。
//
// 部署在你自己的服务器上（域名 cofellow-gateway.your-domain.example），前面挂 Nginx 做 TLS。
// 它把手机的请求转给桌面，但**自身不持有任何桌面状态**——桌面是 capability 的
// 唯一权威，网关只持有内存副本；网关重启后靠桌面重连后的 register 帧恢复。
//
// 网关**不需要任何预置凭据**：任何桌面都可以连上来并声明自己的 capability，
// 网关按 capability 路由。安全模型见 internal/gateway/auth.go。
//
// 用法：
//
//	cofellow-gateway -addr 127.0.0.1:5745
//
// 只监听回环是默认且推荐的做法：对外暴露由 Nginx 承担，
// 网关自己不做 TLS 也不做限流（那些是反代层的职责）。
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/gateway"
	"liyp.cc/cofellow/internal/logging"
)

// DefaultAddr 是网关的默认监听地址。
//
// 选 127.0.0.1:5745 而不是 0.0.0.0 的理由：网关自己不做 TLS，
// 直接暴露到公网会让 capability 明文传输；必须由 Nginx 终止 TLS 后回环转发。
// 端口 5745 与 CoFellow web 的 5735 相邻，便于记忆且不与它冲突。
const DefaultAddr = "127.0.0.1:5745"

func main() {
	addrFlag := flag.String("addr", defaultAddr(), "监听地址 (默认 127.0.0.1:5745，仅回环)")
	flag.Parse()

	// 网关由 systemd 管理时 stderr 进 journald；再落一份按天 JSONL，
	// 便于「上周手机连不上」这类跨天问题回查。文件默认在运行用户
	// 的 ~/.cofellow/logs（可用 COFELLOW_HOME / COFELLOW_LOG_DIR 覆盖）。
	closeLog := logging.Init(logging.Options{Dir: filepath.Join(config.AppHome(), "logs")})
	defer closeLog()
	// 标准库 log 同时写文件与 stderr：journald 的既有用法保持不变。
	log.SetOutput(io.MultiWriter(logging.StdLogWriter(), os.Stderr))
	logging.New("gateway").Info("gateway.started", "Gateway starting", logging.Fields{
		Context: map[string]any{"addr": *addrFlag},
	})

	srv := gateway.NewServer()

	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	// 超时策略：WriteTimeout 必须为 0 或足够大——网关承载 SSE 长连接，
	// 设成普通值会在「Agent 思考超过 N 秒」时把流掐断。
	// ReadHeaderTimeout 则要有，防慢速攻击（Slowloris）。
	httpServer := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       0, // SSE 与长请求体：交给 handler 自己限
		WriteTimeout:      0, // SSE：同上
		IdleTimeout:       90 * time.Second,
	}

	ln, err := net.Listen("tcp", *addrFlag)
	if err != nil {
		log.Fatalf("❌ 监听 %s 失败: %v", *addrFlag, err)
	}

	fmt.Printf("🚀 CoFellow Gateway 已就绪: http://%s\n", ln.Addr())
	fmt.Printf("   健康检查: http://%s/healthz\n", ln.Addr())
	fmt.Printf("   ⚠️  请由 Nginx 终止 TLS 后转发到此地址（网关自身不加密）\n")

	// 信号处理：优雅关闭，给在途请求 10 秒收尾。
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	serveErr := make(chan error, 1)
	go func() {
		if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			serveErr <- err
		}
	}()

	select {
	case err := <-serveErr:
		log.Fatalf("❌ 服务异常终止: %v", err)
	case <-sigChan:
		fmt.Println("\n👋 正在优雅关闭...")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(ctx); err != nil {
			log.Printf("⚠️ 关闭超时: %v", err)
		} else {
			fmt.Println("✅ 已安全停止")
		}
	}
}

// defaultAddr 支持用环境变量覆盖监听地址（便于容器化部署）。
func defaultAddr() string {
	if v := os.Getenv("COFELLOW_GATEWAY_ADDR"); v != "" {
		return v
	}
	return DefaultAddr
}
