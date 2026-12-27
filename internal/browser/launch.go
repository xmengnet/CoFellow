// Package browser 管理浏览器进程的生命周期与动作。
//
// 分层：本包不知道 HTTP，也不知道窗口，只依赖 chromedp 与配置路径；
// browser 工具（internal/tools/builtin）与 CLI 子命令（cmd/cli）都复用它，
// 避免「工具一套动作、CLI 另一套动作」漂移。
//
// 设计取舍（对齐 agent-browser / Playwright MCP / Chrome DevTools MCP）：
//   - 浏览器生命周期由本包管理，调用方不自己拼 chromium 命令；
//   - 默认 headless + 静音（--mute-audio），需要听声音时显式关闭；
//   - 支持多会话隔离（每个会话独立 user-data-dir）；
//   - 支持连接外部 Chrome（CDP endpoint），也支持暴露 CDP 端口给外部脚本；
//   - 自定义启动参数走白名单，拒绝 --user-data-dir / --remote-debugging-port
//     这类由本包管理的参数，以及 --no-sandbox / --disable-web-security 这类
//     降低安全性的参数。
package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"liyp.cc/cofellow/internal/config"
)

// LaunchOptions 是启动浏览器的参数。
type LaunchOptions struct {
	// Executable 是浏览器可执行文件路径；空串表示自动探测。
	Executable string
	// Headed 为 true 时显示浏览器窗口；默认 headless。
	Headed bool
	// CDPEndpoint 非空时连接现有 Chrome（ws://... 或 http://host:port），
	// 而不是启动新进程。
	CDPEndpoint string
	// TargetID 非空时连接该 CDP target（tab），而不是新建 tab。
	// CLI 子命令用它让后续命令复用 open 打开的页面。
	TargetID string
	// LaunchArgs 是自定义启动参数（白名单校验）。
	LaunchArgs []string
	// MuteAudio 为 true 时加 --mute-audio；默认 true。
	MuteAudio bool
	// ProfileDir 是 user-data-dir；空串表示按会话名生成默认目录。
	ProfileDir string
	// SessionName 是会话名，用于默认 profile 目录与日志标签。
	SessionName string
}

// DefaultLaunchOptions 返回默认启动参数：headless、静音。
func DefaultLaunchOptions() LaunchOptions {
	return LaunchOptions{MuteAudio: true}
}

// allowedLaunchArgPrefixes 是允许的自定义启动参数前缀。
//
// 只放「测试/渲染相关、不改变安全边界」的参数；--user-data-dir、
// --remote-debugging-port、--headless、--mute-audio 由本包管理，
// --no-sandbox、--disable-web-security、--ignore-certificate-errors
// 会降低安全边界，一律拒绝。
var allowedLaunchArgPrefixes = []string{
	"--autoplay-policy=",
	"--use-angle=",
	"--use-gl=",
	"--enable-unsafe-swiftshader",
	"--ignore-gpu-blocklist",
	"--disable-gpu",
	"--window-size=",
	"--force-device-scale-factor=",
	"--lang=",
	"--proxy-server=",
	"--proxy-bypass-list=",
	"--user-agent=",
	"--disable-features=",
	"--enable-features=",
	"--force-color-profile=",
	"--hide-scrollbars",
	"--disable-background-timer-throttling",
	"--disable-renderer-backgrounding",
	"--disable-backgrounding-occluded-windows",
	"--disable-dev-shm-usage",
	"--disable-ipc-flooding-protection",
	"--disable-popup-blocking",
	"--disable-prompt-on-repost",
	"--disable-sync",
	"--metrics-recording-only",
	"--safebrowsing-disable-auto-update",
}

// ValidateLaunchArgs 校验自定义启动参数是否全部在白名单内。
func ValidateLaunchArgs(args []string) error {
	for _, arg := range args {
		arg = strings.TrimSpace(arg)
		if arg == "" {
			continue
		}
		if !isAllowedLaunchArg(arg) {
			return fmt.Errorf("不允许的启动参数 %q；可用参数：%s", arg, strings.Join(allowedLaunchArgPrefixes, ", "))
		}
	}
	return nil
}

func isAllowedLaunchArg(arg string) bool {
	for _, prefix := range allowedLaunchArgPrefixes {
		if arg == prefix || strings.HasPrefix(arg, prefix) {
			return true
		}
	}
	return false
}

// Normalize 规范化启动参数：默认静音、默认会话名、默认 profile 目录。
func (o *LaunchOptions) Normalize() {
	if o.SessionName == "" {
		o.SessionName = "default"
	}
	if o.ProfileDir == "" {
		o.ProfileDir = DefaultProfileDir(o.SessionName)
	}
}

// DefaultProfileDir 返回会话的默认 user-data-dir。
//
// 默认会话沿用历史目录 browser-profile，保持登录态与旧行为兼容；
// 其它会话用 browser-sessions/<name>，彼此隔离。
func DefaultProfileDir(session string) string {
	if session == "" || session == "default" {
		return filepath.Join(config.AppHome(), "browser-profile")
	}
	return filepath.Join(config.AppHome(), "browser-sessions", sanitizeSessionName(session))
}

// sanitizeSessionName 把会话名限制在安全字符集内，避免路径穿越。
func sanitizeSessionName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), ".-")
	if out == "" {
		return "default"
	}
	return out
}

// HasDisplay 报告当前是否有图形环境（Linux 下看 DISPLAY / WAYLAND_DISPLAY）。
func HasDisplay() bool {
	if runtime.GOOS != "linux" {
		return true
	}
	return strings.TrimSpace(os.Getenv("DISPLAY")) != "" ||
		strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != ""
}

// EffectiveHeaded 返回实际是否显示窗口：无图形环境时强制 headless。
func (o LaunchOptions) EffectiveHeaded() bool {
	return o.Headed && HasDisplay()
}
