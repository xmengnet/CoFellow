package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/webapi"
)

const (
	colorReset  = "\033[0m"
	colorBold   = "\033[1m"
	colorDim    = "\033[2m"
	colorCyan   = "\033[36m"
	colorGreen  = "\033[32m"
	colorYellow = "\033[33m"
)

func defaultPort() int {
	if pStr := os.Getenv("COFELLOW_PORT"); pStr != "" {
		if p, err := strconv.Atoi(pStr); err == nil && p > 0 {
			return p
		}
	}
	if pStr := os.Getenv("PORT"); pStr != "" {
		if p, err := strconv.Atoi(pStr); err == nil && p > 0 {
			return p
		}
	}
	return webapi.DefaultPort
}

func main() {
	portFlag := flag.Int("port", defaultPort(), "Web 服务监听端口 (默认 5735)")
	hostFlag := flag.String("host", "127.0.0.1",
		"Web 服务监听地址 (默认 127.0.0.1)。监听非回环地址需要鉴权，本二进制不支持——"+
			"需要局域网访问请用桌面端的「局域网访问」开关（它自带 capability 校验）")
	wsFlag := flag.String("workspace", ".", "工作区目录路径 (默认当前目录)")
	staticFlag := flag.String("static-dir", "", "外部前端构建产物目录 (可选，为空时使用内嵌前端)")
	openFlag := flag.Bool("open", true, "启动后自动在默认浏览器中打开页面")
	flag.Parse()

	// 内核结算日志落到 ~/.cofellow/logs；终端仍保留原有的彩色启动输出，
	// 标准库 log 不重定向（web 端通常在前台跑，stderr 有人看）。
	closeLog := logging.Init(logging.Options{Dir: filepath.Join(config.AppHome(), "logs")})
	defer closeLog()
	// 标准库 log 同时落文件与 stderr：前台运行时行为不变，事后还能回查。
	log.SetOutput(io.MultiWriter(logging.StdLogWriter(), os.Stderr))
	logging.New("web").Info("server.started", "Web server starting", logging.Fields{
		Context: map[string]any{
			"host":      *hostFlag,
			"port":      *portFlag,
			"workspace": *wsFlag,
		},
	})

	fmt.Printf("%s%s==================================================%s\n", colorBold, colorCyan, colorReset)
	fmt.Printf("%s🌐 %s Web Server - AI Coding Partner%s\n", colorBold, config.AppName, colorReset)
	fmt.Printf("   Pure Go Native | Port: %d | CGO_ENABLED=0\n", *portFlag)
	fmt.Printf("%s==================================================%s\n", colorCyan, colorReset)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	server, err := webapi.NewServer(ctx, webapi.ServerConfig{
		Host:          *hostFlag,
		Port:          *portFlag,
		WorkspacePath: *wsFlag,
		StaticDir:     *staticFlag,
	})
	if err != nil {
		log.Fatalf("❌ 启动失败: %v", err)
	}

	webURL := fmt.Sprintf("http://%s:%d", *hostFlag, *portFlag)
	fmt.Printf("%s[Config]%s AppHome: %s\n", colorDim, colorReset, config.AppHome())
	fmt.Printf("🚀 Web 服务已就绪: %s%s%s%s\n", colorBold, colorGreen, webURL, colorReset)
	fmt.Printf("📂 工作区: %s%s%s\n", colorBold, *wsFlag, colorReset)
	fmt.Printf("%s--------------------------------------------------%s\n", colorDim, colorReset)

	// 捕获系统退出信号
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	// 启动 HTTP 服务
	go func() {
		if err := server.Start(); err != nil && err.Error() != "http: Server closed" {
			log.Fatalf("❌ 服务异常终止: %v", err)
		}
	}()

	// 自动在系统默认浏览器中打开 Web 页面
	if *openFlag {
		go func() {
			time.Sleep(200 * time.Millisecond)
			openBrowser(webURL)
		}()
	}

	// 阻塞等待退出信号
	<-sigChan
	fmt.Printf("\n%s👋 正在优雅关闭 Web 服务...%s\n", colorYellow, colorReset)

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()

	if err := server.Stop(shutdownCtx); err != nil {
		log.Printf("⚠️ 关闭超时或发生错误: %v", err)
	} else {
		fmt.Printf("%s✅ Web 服务已安全停止，再见！%s\n", colorGreen, colorReset)
	}
}

// openBrowser 调用操作系统命令打开浏览器
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "linux":
		// 如果无显示器环境（如纯 SSH），忽略
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return
		}
		cmd = exec.Command("xdg-open", url)
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		return
	}
	_ = cmd.Start()
}
