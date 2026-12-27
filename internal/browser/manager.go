package browser

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Manager 管理多个浏览器会话的生命周期。
//
// 会话按名字隔离：每个会话一个浏览器进程（或 CDP 连接）与独立
// user-data-dir。默认会话沿用历史 browser-profile，其它会话用
// browser-sessions/<name>。
type Manager struct {
	lifecycle context.Context

	mu       sync.Mutex
	sessions map[string]*Session

	// 以下 provider 每次启动时读取，用户改配置后下一次调用即生效。
	executableProvider  func() string
	headedProvider      func() bool
	muteAudioProvider   func() bool
	launchArgsProvider  func() []string
	cdpEndpointProvider func() string
	idleTimeout         time.Duration
}

// NewManager 创建会话管理器；浏览器在第一次动作时惰性启动。
func NewManager(lifecycle context.Context) *Manager {
	if lifecycle == nil {
		lifecycle = context.Background()
	}
	return &Manager{
		lifecycle:   lifecycle,
		sessions:    make(map[string]*Session),
		idleTimeout: 3 * time.Minute,
	}
}

// SetExecutableProvider 注入「读取浏览器路径」的回调。
func (m *Manager) SetExecutableProvider(fn func() string) { m.executableProvider = fn }

// SetHeadedProvider 注入「是否显示窗口」的回调。
func (m *Manager) SetHeadedProvider(fn func() bool) { m.headedProvider = fn }

// SetMuteAudioProvider 注入「是否静音」的回调。
func (m *Manager) SetMuteAudioProvider(fn func() bool) { m.muteAudioProvider = fn }

// SetLaunchArgsProvider 注入「自定义启动参数」的回调。
func (m *Manager) SetLaunchArgsProvider(fn func() []string) { m.launchArgsProvider = fn }

// SetCDPEndpointProvider 注入「连接现有 Chrome」的回调。
func (m *Manager) SetCDPEndpointProvider(fn func() string) { m.cdpEndpointProvider = fn }

// SetIdleTimeout 设置空闲回收时长；<=0 表示不回收。
func (m *Manager) SetIdleTimeout(d time.Duration) { m.idleTimeout = d }

// Session 返回指定名字的会话；不存在时创建。
//
// opts 只在创建时生效；已存在的会话保持原启动参数（改配置后需要
// CloseSession 再重新创建，避免运行中的页面被换掉）。
func (m *Manager) Session(name string, opts LaunchOptions) *Session {
	if name == "" {
		name = "default"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[name]; ok {
		return s
	}
	if opts.SessionName == "" {
		opts.SessionName = name
	}
	if opts.Executable == "" && m.executableProvider != nil {
		opts.Executable = m.executableProvider()
	}
	if !opts.Headed && m.headedProvider != nil {
		opts.Headed = m.headedProvider()
	}
	if m.muteAudioProvider != nil {
		opts.MuteAudio = m.muteAudioProvider()
	} else {
		// 没有 provider 时默认静音：headless 播放音频用户无法手动静音。
		opts.MuteAudio = true
	}
	if len(opts.LaunchArgs) == 0 && m.launchArgsProvider != nil {
		opts.LaunchArgs = m.launchArgsProvider()
	}
	if opts.CDPEndpoint == "" && m.cdpEndpointProvider != nil {
		opts.CDPEndpoint = m.cdpEndpointProvider()
	}
	s := NewSession(name, opts)
	s.SetIdleTimeout(m.idleTimeout)
	s.SetOnIdle(func(n string) {
		m.mu.Lock()
		if cur, ok := m.sessions[n]; ok && cur == s {
			delete(m.sessions, n)
		}
		m.mu.Unlock()
	})
	m.sessions[name] = s
	return s
}

// Get 返回已存在的会话；不存在返回 nil。
func (m *Manager) Get(name string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[name]
}

// List 返回所有会话名。
func (m *Manager) List() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.sessions))
	for name := range m.sessions {
		out = append(out, name)
	}
	return out
}

// CloseSession 关闭并移除指定会话。
func (m *Manager) CloseSession(name string) {
	m.mu.Lock()
	s := m.sessions[name]
	delete(m.sessions, name)
	m.mu.Unlock()
	if s != nil {
		s.Close()
	}
}

// Close 关闭所有会话。
func (m *Manager) Close() {
	m.mu.Lock()
	sessions := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.sessions = make(map[string]*Session)
	m.mu.Unlock()
	for _, s := range sessions {
		s.Close()
	}
}

// BrowserBrand 是一个浏览器品牌的候选：PATH 里的命令名（按优先级）
// 与该平台的常见绝对安装路径。
type BrowserBrand struct {
	Names    []string
	Absolute []string
}

// BrowserBrands 返回按优先级排列的品牌列表。
//
// 抽成包级变量是给测试留的缝：测试要验证「Chrome 优先于 Chromium」，
// 就得先把宿主机上真实装的浏览器摘掉。
var BrowserBrands = func() []BrowserBrand {
	return []BrowserBrand{
		{
			Names:    []string{"google-chrome", "google-chrome-stable"},
			Absolute: chromeInstallPaths(),
		},
		{
			Names:    []string{"chromium", "chromium-browser"},
			Absolute: chromiumInstallPaths(),
		},
		{
			Names:    []string{"microsoft-edge", "microsoft-edge-stable"},
			Absolute: edgeInstallPaths(),
		},
		{
			Names:    []string{"brave-browser"},
			Absolute: braveInstallPaths(),
		},
	}
}

// FindExecutable 探测 Chromium 系浏览器。
//
// 顺序固定为 Chrome → Chromium → Edge → Brave：同一台机器装了多个时，
// 优先用 Chrome；每个品牌先查 PATH，再查该平台的常见安装路径。
// configured 是 config.json 的 browser.executable；环境变量
// COFELLOW_BROWSER_EXECUTABLE 优先级最高，便于临时排障。
func FindExecutable(configured string) (string, error) {
	if explicit := strings.TrimSpace(os.Getenv("COFELLOW_BROWSER_EXECUTABLE")); explicit != "" {
		if stat, err := os.Stat(explicit); err == nil && !stat.IsDir() {
			return explicit, nil
		}
		return "", fmt.Errorf("COFELLOW_BROWSER_EXECUTABLE 指向的文件不存在：%s", explicit)
	}
	if explicit := strings.TrimSpace(configured); explicit != "" {
		if stat, err := os.Stat(explicit); err == nil && !stat.IsDir() {
			return explicit, nil
		}
		return "", fmt.Errorf("config.json 的 browser.executable 指向的文件不存在：%s", explicit)
	}

	for _, brand := range BrowserBrands() {
		for _, name := range brand.Names {
			if path, err := exec.LookPath(name); err == nil {
				return path, nil
			}
		}
		for _, path := range brand.Absolute {
			if stat, err := os.Stat(path); err == nil && !stat.IsDir() {
				return path, nil
			}
		}
	}

	return "", fmt.Errorf("未找到 Chrome/Chromium/Edge。请安装任一 Chromium 系浏览器，或用 COFELLOW_BROWSER_EXECUTABLE 指定可执行文件路径")
}

// chromeInstallPaths 返回当前平台 Chrome 的常见安装路径。
func chromeInstallPaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary",
		}
	case "windows":
		return windowsInstallPaths("Google", "Chrome", "Application", "chrome.exe")
	default:
		return []string{"/opt/google/chrome/chrome"}
	}
}

func chromiumInstallPaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Applications/Chromium.app/Contents/MacOS/Chromium"}
	case "windows":
		return windowsInstallPaths("Chromium", "Application", "chrome.exe")
	default:
		return []string{"/usr/lib/chromium/chromium", "/snap/bin/chromium"}
	}
}

func edgeInstallPaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"}
	case "windows":
		return windowsInstallPaths("Microsoft", "Edge", "Application", "msedge.exe")
	default:
		return []string{"/opt/microsoft/msedge/msedge"}
	}
}

func braveInstallPaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser"}
	case "windows":
		return windowsInstallPaths("BraveSoftware", "Brave-Browser", "Application", "brave.exe")
	default:
		return []string{"/opt/brave.com/brave/brave"}
	}
}

// windowsInstallPaths 在 PROGRAMFILES / PROGRAMFILES(X86) / LOCALAPPDATA 下拼安装路径。
func windowsInstallPaths(parts ...string) []string {
	var out []string
	for _, env := range []string{"PROGRAMFILES", "PROGRAMFILES(X86)", "LOCALAPPDATA"} {
		base := os.Getenv(env)
		if base == "" {
			continue
		}
		segments := append([]string{base}, parts...)
		out = append(out, filepath.Join(segments...))
	}
	return out
}
