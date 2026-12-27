package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/browser"
	"liyp.cc/cofellow/internal/config"
)

// browser 子命令：让 AI 用 bash 调用持久化浏览器，而不是自己拼 chromium 命令。
//
// 架构：open 启动一个 detached chromium（默认 headless + 静音），把 CDP
// endpoint 写进 ~/.cofellow/browser-sessions/<name>.json；后续命令读取
// endpoint 连接它，页面状态不丢。close 关闭进程并删除会话文件。
//
// 与 browser 工具的关系：两者共用 internal/browser 的启动参数、动作与
// 静音策略；工具走进程内会话，CLI 走 detached 会话。

// browserUsage 是 browser 子命令的帮助文本。
const browserUsage = `用法:
  cofellow-cli browser open <url> [选项]
  cofellow-cli browser snapshot [--session <name>]
  cofellow-cli browser click <ref> [--session <name>]
  cofellow-cli browser type <ref> <text> [--session <name>] [--submit]
  cofellow-cli browser scroll <dy> [--session <name>]
  cofellow-cli browser back [--session <name>]
  cofellow-cli browser screenshot [--session <name>] [--full]
  cofellow-cli browser close [--session <name>]
  cofellow-cli browser status [--session <name>]
  cofellow-cli browser list

选项:
  --session <name>       会话名（默认 default）；不同会话的 cookies/storage 隔离
  --headed               显示浏览器窗口（默认 headless）
  --cdp <port|url>       连接现有 Chrome（端口或 ws:// / http:// 地址）
  --launch-arg <arg>     自定义启动参数（白名单，可重复）
  --no-mute-audio        关闭静音（默认静音）
  --full                 screenshot 时截整页
  --submit               type 后按回车提交

示例:
  cofellow-cli browser open https://example.com
  cofellow-cli browser open https://game.example.com --launch-arg --autoplay-policy=no-user-gesture-required
  cofellow-cli browser snapshot
  cofellow-cli browser click 3
  cofellow-cli browser screenshot --full
  cofellow-cli browser close
`

// browserOptions 是 browser 子命令的解析结果。
type browserOptions struct {
	Session     string
	Headed      bool
	CDP         string
	LaunchArgs  []string
	NoMuteAudio bool
	Full        bool
	Submit      bool
	Positional  []string
}

// parseBrowserOptions 解析 browser 子命令参数。
func parseBrowserOptions(args []string) (*browserOptions, error) {
	opts := &browserOptions{Session: "default"}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--session":
			i++
			if i >= len(args) {
				return nil, fmt.Errorf("--session 需要值")
			}
			opts.Session = args[i]
		case strings.HasPrefix(arg, "--session="):
			opts.Session = strings.TrimPrefix(arg, "--session=")
		case arg == "--headed":
			opts.Headed = true
		case arg == "--cdp":
			i++
			if i >= len(args) {
				return nil, fmt.Errorf("--cdp 需要值")
			}
			opts.CDP = args[i]
		case strings.HasPrefix(arg, "--cdp="):
			opts.CDP = strings.TrimPrefix(arg, "--cdp=")
		case arg == "--launch-arg":
			i++
			if i >= len(args) {
				return nil, fmt.Errorf("--launch-arg 需要值")
			}
			opts.LaunchArgs = append(opts.LaunchArgs, args[i])
		case strings.HasPrefix(arg, "--launch-arg="):
			opts.LaunchArgs = append(opts.LaunchArgs, strings.TrimPrefix(arg, "--launch-arg="))
		case arg == "--no-mute-audio":
			opts.NoMuteAudio = true
		case arg == "--full":
			opts.Full = true
		case arg == "--submit":
			opts.Submit = true
		case arg == "-h" || arg == "--help":
			return nil, nil
		case strings.HasPrefix(arg, "-"):
			return nil, fmt.Errorf("未知选项 %q", arg)
		default:
			opts.Positional = append(opts.Positional, arg)
		}
	}
	return opts, nil
}

// runBrowserSubcommand 执行 browser 子命令并返回退出码。
func runBrowserSubcommand(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, browserUsage)
		return 2
	}
	action := args[0]
	if action == "-h" || action == "--help" || action == "help" {
		fmt.Print(browserUsage)
		return 0
	}
	opts, err := parseBrowserOptions(args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "browser: %v\n", err)
		return 2
	}
	if opts == nil {
		fmt.Print(browserUsage)
		return 0
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	switch action {
	case "open":
		return runBrowserOpen(ctx, opts)
	case "snapshot", "click", "type", "scroll", "back", "screenshot":
		return runBrowserAction(ctx, action, opts)
	case "close":
		return runBrowserClose(opts)
	case "status":
		return runBrowserStatus(opts)
	case "list":
		return runBrowserList()
	case "watchdog":
		// 内部动作：open 之后拉起的后台空闲回收进程，不在 help 里列出。
		return runBrowserWatchdog(opts)
	default:
		fmt.Fprintf(os.Stderr, "browser: 未知动作 %q（用 browser --help 查看用法）\n", action)
		return 2
	}
}

// runBrowserOpen 启动 detached 浏览器并打开 URL。
func runBrowserOpen(ctx context.Context, opts *browserOptions) int {
	if len(opts.Positional) == 0 {
		fmt.Fprintln(os.Stderr, "browser open: 需要 url")
		return 2
	}
	url := opts.Positional[0]
	launch := browser.LaunchOptions{
		SessionName: opts.Session,
		Headed:      opts.Headed,
		LaunchArgs:  opts.LaunchArgs,
		MuteAudio:   !opts.NoMuteAudio,
	}
	if opts.CDP != "" {
		launch.CDPEndpoint = normalizeCDP(opts.CDP)
	}
	if err := browser.ValidateLaunchArgs(launch.LaunchArgs); err != nil {
		fmt.Fprintf(os.Stderr, "browser open: %v\n", err)
		return 2
	}

	// 已有会话：先关掉旧进程，避免同一会话两个浏览器。
	if old, err := browser.LoadSession(opts.Session); err == nil {
		_ = browser.CloseDetached(old)
	}

	var s *browser.DetachedSession
	if launch.CDPEndpoint != "" {
		// 连接外部 Chrome：不启动新进程，PID 记为 0（存活由 CDP 连接判断）。
		s = &browser.DetachedSession{
			Name:     opts.Session,
			Endpoint: launch.CDPEndpoint,
			LastUsed: time.Now(),
			Muted:    launch.MuteAudio,
		}
	} else {
		var err error
		s, err = browser.LaunchDetached(launch)
		if err != nil {
			fmt.Fprintf(os.Stderr, "browser open: %v\n", err)
			return 1
		}
	}
	session := browser.ConnectDetached(s)
	defer session.Close()
	out, err := session.Open(ctx, url)
	if err != nil {
		fmt.Fprintf(os.Stderr, "browser open: %v\n", err)
		return 1
	}
	s.URL = url
	s.TargetID = session.TargetID()
	browser.TouchSession(s)
	// 拉起后台 watchdog：CLI 命令退出后浏览器仍存活，空闲超时必须自动关闭。
	// 启动失败只警告，不影响本次 open（用户仍可手动 close）。
	if err := browser.StartWatchdog(opts.Session, browserIdleTimeout); err != nil {
		fmt.Fprintf(os.Stderr, "browser open: 警告：空闲回收 watchdog 启动失败（需手动 close）：%v\n", err)
	}
	fmt.Println(out)
	return 0
}

// browserIdleTimeout 是 CLI detached 会话的空闲回收时长（与 browser 工具一致）。
const browserIdleTimeout = 3 * time.Minute

// runBrowserWatchdog 是 open 之后拉起的后台空闲回收进程。
func runBrowserWatchdog(opts *browserOptions) int {
	session, timeout := watchdogTarget(opts)
	browser.Watchdog(session, timeout)
	return 0
}

// watchdogTarget 解析 watchdog 子命令的会话名与空闲时长。
//
// StartWatchdog 以 `browser watchdog <session> <timeout>` 拉起本进程，
// 两个值都是位置参数；不能读 opts.Session（它只由 --session 设置，默认 default），
// 否则命名会话的 watchdog 会去盯 default，命名会话永远不会被回收。
func watchdogTarget(opts *browserOptions) (string, time.Duration) {
	session := opts.Session
	timeout := browserIdleTimeout
	if len(opts.Positional) > 0 {
		session = opts.Positional[0]
	}
	if len(opts.Positional) > 1 {
		if d, err := time.ParseDuration(opts.Positional[1]); err == nil {
			timeout = d
		}
	}
	return session, timeout
}

// runBrowserAction 在已有会话上执行动作。
func runBrowserAction(ctx context.Context, action string, opts *browserOptions) int {
	s, err := browser.LoadSession(opts.Session)
	if err != nil {
		fmt.Fprintf(os.Stderr, "browser %s: %v\n", action, err)
		return 1
	}
	if s.PID > 0 && !browser.ProcessAlive(s.PID) {
		_ = browser.RemoveSession(opts.Session)
		fmt.Fprintf(os.Stderr, "browser %s: 会话 %q 的浏览器进程已退出（重新 open）\n", action, opts.Session)
		return 1
	}
	session := browser.ConnectDetached(s)
	defer session.Close()

	var out string
	switch action {
	case "snapshot":
		out, err = session.Snapshot(ctx)
	case "click":
		if len(opts.Positional) == 0 {
			fmt.Fprintln(os.Stderr, "browser click: 需要 ref")
			return 2
		}
		ref, convErr := strconv.Atoi(opts.Positional[0])
		if convErr != nil {
			fmt.Fprintf(os.Stderr, "browser click: ref 必须是数字：%v\n", convErr)
			return 2
		}
		out, err = session.Click(ctx, ref)
	case "type":
		if len(opts.Positional) < 2 {
			fmt.Fprintln(os.Stderr, "browser type: 需要 ref 与 text")
			return 2
		}
		ref, convErr := strconv.Atoi(opts.Positional[0])
		if convErr != nil {
			fmt.Fprintf(os.Stderr, "browser type: ref 必须是数字：%v\n", convErr)
			return 2
		}
		out, err = session.Type(ctx, ref, opts.Positional[1], opts.Submit)
	case "scroll":
		dy := 600
		if len(opts.Positional) > 0 {
			if v, convErr := strconv.Atoi(opts.Positional[0]); convErr == nil {
				dy = v
			}
		}
		out, err = session.Scroll(ctx, dy)
	case "back":
		out, err = session.Back(ctx)
	case "screenshot":
		var data []byte
		var ext string
		data, ext, err = session.Screenshot(ctx, opts.Full)
		if err == nil {
			// 保存到数据目录而不是当前工作区：CLI 常在用户仓库里跑，
			// 往 cwd 写 browser-*.png 会污染 git status。
			dir := filepath.Join(config.AppHome(), "artifacts", "browser-cli")
			if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
				fmt.Fprintf(os.Stderr, "browser screenshot: 创建目录失败：%v\n", mkErr)
				return 1
			}
			path := filepath.Join(dir, fmt.Sprintf("browser-%s%s", time.Now().Format("20060102-150405.000"), ext))
			if writeErr := os.WriteFile(path, data, 0o644); writeErr != nil {
				fmt.Fprintf(os.Stderr, "browser screenshot: 保存失败：%v\n", writeErr)
				return 1
			}
			out = fmt.Sprintf("截图已保存：%s（%d KB）", path, len(data)/1024)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "browser %s: %v\n", action, err)
		return 1
	}
	browser.TouchSession(s)
	fmt.Println(out)
	return 0
}

// runBrowserClose 关闭会话。
func runBrowserClose(opts *browserOptions) int {
	s, err := browser.LoadSession(opts.Session)
	if err != nil {
		fmt.Fprintf(os.Stderr, "browser close: %v\n", err)
		return 1
	}
	if err := browser.CloseDetached(s); err != nil {
		fmt.Fprintf(os.Stderr, "browser close: %v\n", err)
		return 1
	}
	fmt.Printf("会话 %q 已关闭。\n", opts.Session)
	return 0
}

// runBrowserStatus 查看会话状态。
func runBrowserStatus(opts *browserOptions) int {
	s, err := browser.LoadSession(opts.Session)
	if err != nil {
		fmt.Fprintf(os.Stderr, "browser status: %v\n", err)
		return 1
	}
	fmt.Printf("会话: %s\n", s.Name)
	fmt.Printf("进程: %d（%s）\n", s.PID, sessionAliveLabel(s))
	fmt.Printf("endpoint: %s\n", s.Endpoint)
	if s.URL != "" {
		fmt.Printf("URL: %s\n", s.URL)
	}
	fmt.Printf("静音: %v\n", s.Muted)
	fmt.Printf("最后使用: %s\n", s.LastUsed.Format("2006-01-02 15:04:05"))
	return 0
}

// runBrowserList 列出所有会话。
func runBrowserList() int {
	sessions, err := browser.ListSessions()
	if err != nil {
		fmt.Fprintf(os.Stderr, "browser list: %v\n", err)
		return 1
	}
	if len(sessions) == 0 {
		fmt.Println("没有浏览器会话。")
		return 0
	}
	for _, s := range sessions {
		fmt.Printf("%-16s pid=%-8d %s %s\n", s.Name, s.PID, sessionAliveLabel(s), s.URL)
	}
	return 0
}

func aliveLabel(alive bool) string {
	if alive {
		return "运行中"
	}
	return "已退出"
}

// sessionAliveLabel 对 PID=0 的外部 Chrome 显示「外部 Chrome」。
func sessionAliveLabel(s *browser.DetachedSession) string {
	if s.PID <= 0 {
		return "外部 Chrome"
	}
	return aliveLabel(browser.ProcessAlive(s.PID))
}

// normalizeCDP 把端口号补成 http://127.0.0.1:<port>。
func normalizeCDP(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "ws://") || strings.HasPrefix(v, "wss://") ||
		strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
		return v
	}
	return "http://127.0.0.1:" + v
}
