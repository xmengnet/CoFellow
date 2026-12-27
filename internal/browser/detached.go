package browser

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// DetachedSession 是一个由 CLI 子命令启动的持久化浏览器。
//
// 与进程内 Session 的区别：浏览器进程独立于 CLI 命令存活，后续命令
// 通过 CDP endpoint 连接它。这样 `cofellow-cli browser open` 与
// `cofellow-cli browser snapshot` 之间页面状态不丢。
type DetachedSession struct {
	Name     string    `json:"name"`
	Endpoint string    `json:"endpoint"`
	PID      int       `json:"pid"`
	TargetID string    `json:"targetId,omitempty"`
	URL      string    `json:"url,omitempty"`
	LastUsed time.Time `json:"lastUsed"`
	Headed   bool      `json:"headed,omitempty"`
	Muted    bool      `json:"muted"`
}

// SessionsDir 返回 detached 会话文件目录。
func SessionsDir() string {
	return filepath.Join(config.AppHome(), "browser-sessions")
}

// sessionFile 返回会话文件路径。
func sessionFile(name string) string {
	return filepath.Join(SessionsDir(), sanitizeSessionName(name)+".json")
}

// LaunchDetached 启动一个 detached chromium 进程并返回 CDP endpoint。
//
// 启动参数与进程内 Session 一致：默认 headless + 静音，支持自定义
// 白名单参数；--remote-debugging-port=0 让 Chrome 自己选端口，再从
// user-data-dir/DevToolsActivePort 读回来。
func LaunchDetached(opts LaunchOptions) (*DetachedSession, error) {
	if strings.TrimSpace(opts.CDPEndpoint) != "" {
		// 连接外部 Chrome 不该启动新进程；调用方应直接用 ConnectDetached。
		return nil, fmt.Errorf("LaunchDetached 不支持 CDPEndpoint；连接外部 Chrome 请用 ConnectDetached")
	}
	opts.Normalize()
	// CLI 的 detached 会话用独立 profile：browser 工具可能正在用
	// browser-profile，Chrome 不允许两个进程共享同一个 user-data-dir。
	if opts.ProfileDir == "" || opts.ProfileDir == DefaultProfileDir(opts.SessionName) {
		opts.ProfileDir = filepath.Join(SessionsDir(), sanitizeSessionName(opts.SessionName), "profile")
	}
	if err := ValidateLaunchArgs(opts.LaunchArgs); err != nil {
		return nil, err
	}
	execPath, err := FindExecutable(opts.Executable)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(opts.ProfileDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建浏览器 profile 目录失败：%w", err)
	}
	// 清掉上一次残留的 DevToolsActivePort，避免读到旧端口。
	portFile := filepath.Join(opts.ProfileDir, "DevToolsActivePort")
	_ = os.Remove(portFile)

	args := []string{
		"--remote-debugging-port=0",
		"--user-data-dir=" + opts.ProfileDir,
		"--no-first-run",
		"--no-default-browser-check",
	}
	if !opts.EffectiveHeaded() {
		args = append(args, "--headless=new")
	}
	if opts.MuteAudio {
		args = append(args, "--mute-audio")
	}
	for _, arg := range opts.LaunchArgs {
		arg = strings.TrimSpace(arg)
		if arg != "" {
			args = append(args, arg)
		}
	}
	args = append(args, "about:blank")

	cmd := exec.Command(execPath, args...)
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.Stdin = nil
	detachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动浏览器失败（%s）：%w", execPath, err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()

	endpoint, err := waitForDevToolsEndpoint(portFile, 15*time.Second)
	if err != nil {
		_ = killProcess(pid)
		return nil, err
	}
	s := &DetachedSession{
		Name:     opts.SessionName,
		Endpoint: endpoint,
		PID:      pid,
		LastUsed: time.Now(),
		Headed:   opts.EffectiveHeaded(),
		Muted:    opts.MuteAudio,
	}
	if err := SaveSession(s); err != nil {
		_ = killProcess(pid)
		return nil, err
	}
	return s, nil
}

// waitForDevToolsEndpoint 轮询 DevToolsActivePort，拼出 CDP endpoint。
//
// 文件格式：第一行端口，第二行 browser websocket path
// （/devtools/browser/<id>）。拼成 ws://127.0.0.1:<port><path>。
func waitForDevToolsEndpoint(portFile string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for {
		data, err := os.ReadFile(portFile)
		if err == nil {
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(lines) >= 2 {
				port := strings.TrimSpace(lines[0])
				path := strings.TrimSpace(lines[1])
				if port != "" && path != "" {
					return "ws://127.0.0.1:" + port + path, nil
				}
			}
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("等待浏览器 DevTools 端口超时（%s）", portFile)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// ConnectDetached 连接一个已存在的 detached 浏览器。
func ConnectDetached(s *DetachedSession) *Session {
	return NewSession(s.Name, LaunchOptions{
		CDPEndpoint: s.Endpoint,
		TargetID:    s.TargetID,
		SessionName: s.Name,
		MuteAudio:   s.Muted,
	})
}

// SaveSession 保存会话文件。
func SaveSession(s *DetachedSession) error {
	if err := os.MkdirAll(SessionsDir(), 0o755); err != nil {
		return fmt.Errorf("创建会话目录失败：%w", err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	// 原子写入：watchdog 与 CLI 命令可能并发读写会话文件，
	// 直接 WriteFile 在崩溃时会留下半截 JSON。
	path := sessionFile(s.Name)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadSession 读取会话文件。
func LoadSession(name string) (*DetachedSession, error) {
	data, err := os.ReadFile(sessionFile(name))
	if err != nil {
		return nil, fmt.Errorf("会话 %q 不存在（先执行 browser open）：%w", name, err)
	}
	var s DetachedSession
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("解析会话文件失败：%w", err)
	}
	return &s, nil
}

// ListSessions 列出所有 detached 会话。
func ListSessions() ([]*DetachedSession, error) {
	entries, err := os.ReadDir(SessionsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []*DetachedSession
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".json")
		s, err := LoadSession(name)
		if err != nil {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

// RemoveSession 删除会话文件。
func RemoveSession(name string) error {
	err := os.Remove(sessionFile(name))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// TouchSession 更新会话的最后使用时间。
func TouchSession(s *DetachedSession) {
	s.LastUsed = time.Now()
	_ = SaveSession(s)
}

// CloseDetached 关闭 detached 浏览器进程并删除会话文件。
func CloseDetached(s *DetachedSession) error {
	if s.PID > 0 {
		_ = killProcess(s.PID)
	}
	return RemoveSession(s.Name)
}

// StartWatchdog 启动一个后台 watchdog 进程，空闲超时后关闭会话。
//
// CLI 命令执行完就退出，进程内 goroutine 无法跨命令存活；因此 open 之后
// 拉起一个 detached 的 `browser watchdog` 子进程，定期检查 LastUsed。
// watchdog 发现会话文件消失（用户 close）或进程已退出时自行结束。
func StartWatchdog(session string, idleTimeout time.Duration) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "browser", "watchdog", session, idleTimeout.String())
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.Stdin = nil
	detachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// Watchdog 循环检查会话空闲时间，超时后关闭浏览器并删除会话文件。
func Watchdog(session string, idleTimeout time.Duration) {
	if idleTimeout <= 0 {
		idleTimeout = 3 * time.Minute
	}
	interval := 30 * time.Second
	if idleTimeout < interval {
		interval = idleTimeout / 2
	}
	for {
		s, err := LoadSession(session)
		if err != nil {
			// 会话已被 close 或删除：watchdog 自行结束。
			return
		}
		if s.PID > 0 && !ProcessAlive(s.PID) {
			_ = RemoveSession(session)
			return
		}
		if time.Since(s.LastUsed) > idleTimeout {
			_ = CloseDetached(s)
			return
		}
		time.Sleep(interval)
	}
}

// ProcessAlive 报告进程是否还活着。
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return processAlive(proc)
}
