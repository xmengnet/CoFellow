package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/chromedp/chromedp"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
)

// 浏览器工具（文字优先）。
//
// 设计取舍：
//   - 用 chromedp（CDP，纯 Go、无 CGO），默认启动独立 profile 的
//     Chrome/Chromium，不碰用户日常 profile；
//   - 交互以「快照里的编号 ref」为准，不依赖截图/视觉模型；截图只作为
//     产物落盘（给用户看，视觉模型可选回灌）；
//   - 默认 headless：工具的目标是读页面，不是让用户看浏览器窗口。
//     需要看时在「设置 → 行为与工具 → 浏览器工具」打开「显示浏览器窗口」；
//   - headless 进程空闲一段时间后自动关闭（约 90MB 内存），下次调用重启；
//     可见窗口不自动关闭——用户可能正在看，窗口凭空消失比多占内存更糟。

// browserIdleTimeout 是 headless 浏览器空闲多久后自动关闭。
// 3 分钟覆盖「一次任务里间隔几分钟的连续调用」，又不会让进程常驻整晚。
const browserIdleTimeout = 3 * time.Minute

// 单次动作的时间预算（对齐原版 ZCode：普通动作 30s、导航 120s）。
//
// 为什么必须有：chromedp 的元素等待（Click 的 NodeVisible、WaitReady 等）
// 用「每 retryInterval 轮询一次，直到条件满足或 ctx 取消」实现——条件永不
// 满足时会无限轮询。没有预算时，一次点错 ref 的 click 会永久挂住，用户点
// 「停止」只取消了轮次 ctx，对动作毫无作用（用户看到的就是「停止没反应」）。
const (
	browserActionTimeout   = 30 * time.Second
	browserNavigateTimeout = 120 * time.Second
)

// actionContext 为一个浏览器动作派生「绑定调用方 ctx + 有单次预算」的上下文。
//
// 关键点：所有 chromedp 动作都必须跑在这个上下文上，而不是长期存活的 tab
// 上下文。tab 是跟随应用生命周期的，把动作直接绑在 tab 上会让「停止本轮」
// （取消轮次 ctx）完全失效：动作照样每 5ms 轮询下去，主/辅两个对话都卡死。
//
// 用「从 tab 派生」而不是「取消 tab 本身」：前者只中断这一次动作，共享的
// 浏览器进程与其它 tab 都不受影响；后者会关掉整个浏览器。
func actionContext(caller, tab context.Context, budget time.Duration) (context.Context, context.CancelFunc) {
	actCtx, cancel := context.WithTimeout(tab, budget)
	var stop func() bool
	if caller != nil && caller.Done() != nil {
		// 调用方（轮次）一取消，立刻中断正在轮询的动作。
		stop = context.AfterFunc(caller, cancel)
	}
	return actCtx, func() {
		if stop != nil {
			stop()
		}
		cancel()
	}
}

// actionErrReason 把行动作被取消的原因翻译成可读文案。
//
// 两种取消来源必须区分开，否则用户与模型都会误判：
//   - 调用方 ctx（用户按了停止）→ 明确说「已停止」，而不是让模型以为页面出错去重试；
//   - 动作自身的单次预算到（元素一直没出现）→ 说「页面没有响应」，引导重新 snapshot。
func actionErrReason(caller context.Context, err error) error {
	if caller != nil && caller.Err() != nil {
		// caller 被取消：原因来自停止按钮 / 会话回收，不是动作超时。
		return fmt.Errorf("已停止（用户中断）：%w", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("页面在该动作的时间预算内没有响应（元素可能一直未出现）；请重新 snapshot 后再操作：%w", err)
	}
	return err
}

type browserManager struct {
	lifecycle context.Context
	// executableProvider 返回用户在 config.json 里手动指定的浏览器路径；
	// 为空时走环境变量与自动探测。放在 provider 里而不是构造期快照，
	// 用户改完配置无需重启浏览器工具。
	executableProvider func() string
	// showWindowProvider 返回是否弹出可见窗口（config.json 的 browser.showWindow）。
	// 与可执行文件路径同理：每次启动时读取，改配置后下一次调用即生效。
	showWindowProvider func() bool
	// backendProvider 返回 browser 工具的后端（chromedp / webview）。
	// 每次调用读取，设置改动下一次调用即生效。
	backendProvider func() string
	// viewHost 是桌面宿主注入的应用内浏览器面板；nil 表示不可用。
	viewHost tools.BrowserViewHost
	// webview 是 WebView 后端的惰性句柄；与 viewHost 一起注入。
	webview *webviewBackend

	mu          sync.Mutex
	allocCtx    context.Context
	allocCancel context.CancelFunc
	tabCtx      context.Context
	tabCancel   context.CancelFunc
	execPath    string
	headless    bool
	// idleTimeout 与 idleTimer 实现空闲回收；测试可改小超时。
	// inflight 是正在执行的工具调用数：>0 时绝不能回收，否则会把
	// 正在查页面的调用打断。
	idleTimeout time.Duration
	idleTimer   *time.Timer
	inflight    int
}

func newBrowserManager(lifecycle context.Context) *browserManager {
	if lifecycle == nil {
		lifecycle = context.Background()
	}
	return &browserManager{lifecycle: lifecycle, idleTimeout: browserIdleTimeout}
}

// ensure 惰性启动浏览器与首个 tab。
//
// 浏览器进程可能被用户手动关闭（或崩溃）：此时 tab context 会被取消，
// 但 manager 仍持有旧句柄。必须先检查 ctx 是否还活着，失效就丢弃重启，
// 否则换会话/下一次调用会直接拿到死 context，报
// "browser process exited: context canceled"。
func (m *browserManager) ensure() (context.Context, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tabCtx != nil {
		if m.tabCtx.Err() == nil {
			// 复用中的进程不该再被空闲计时器回收。
			m.stopIdleLocked()
			return m.tabCtx, nil
		}
		// 进程已退出：取消函数是幂等的，清空句柄后重新启动。
		m.stopIdleLocked()
		tabCancel, allocCancel := m.detachLocked()
		if tabCancel != nil {
			tabCancel()
		}
		if allocCancel != nil {
			allocCancel()
		}
	}

	execPath, err := findBrowserExecutable(m.configuredExecutable())
	if err != nil {
		return nil, err
	}
	headless := browserHeadless(m.showWindow())

	launch := func(useHeadless bool) (context.Context, context.CancelFunc, context.CancelFunc, error) {
		opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
		opts = append(opts,
			chromedp.ExecPath(execPath),
			chromedp.UserDataDir(filepath.Join(config.AppHome(), "browser-profile")),
			chromedp.Flag("headless", useHeadless),
			chromedp.Flag("mute-audio", true),
		)
		if !useHeadless {
			opts = append(opts, chromedp.VisibleWindow)
		}
		allocCtx, allocCancel := chromedp.NewExecAllocator(m.lifecycle, opts...)
		tabCtx, tabCancel := chromedp.NewContext(allocCtx)
		if _, err := chromedp.Run(tabCtx, chromedp.Evaluate[int]("1")); err != nil {
			tabCancel()
			allocCancel()
			return nil, nil, nil, err
		}
		return tabCtx, tabCancel, allocCancel, nil
	}

	tabCtx, tabCancel, allocCancel, err := launch(headless)
	if err != nil && !headless {
		// 图形环境不可用（Wayland/X11 缺少兼容层等）时退回 headless：
		// 用户看不到窗口，但工具仍然可用，比直接失败好。
		tabCtx, tabCancel, allocCancel, err = launch(true)
		if err == nil {
			headless = true
		}
	}
	if err != nil {
		return nil, fmt.Errorf("启动浏览器失败（%s）：%w", execPath, err)
	}

	m.allocCancel = allocCancel
	m.tabCtx = tabCtx
	m.tabCancel = tabCancel
	m.execPath = execPath
	m.headless = headless

	// 应用退出时关闭浏览器；AfterFunc 不阻塞生命周期。
	context.AfterFunc(m.lifecycle, func() { m.Close() })
	return tabCtx, nil
}

// detachLocked 清空当前浏览器句柄并返回取消函数（调用方需持有 m.mu）。
func (m *browserManager) detachLocked() (tabCancel, allocCancel context.CancelFunc) {
	tabCancel = m.tabCancel
	allocCancel = m.allocCancel
	m.tabCtx = nil
	m.tabCancel = nil
	m.allocCancel = nil
	m.allocCtx = nil
	return tabCancel, allocCancel
}

// Close 关闭当前浏览器进程与全部 tab。
func (m *browserManager) Close() {
	m.mu.Lock()
	m.stopIdleLocked()
	tabCancel, allocCancel := m.detachLocked()
	m.mu.Unlock()
	if tabCancel != nil {
		tabCancel()
	}
	if allocCancel != nil {
		allocCancel()
	}
}

// beginCall / endCall 包裹一次工具调用，让空闲回收知道「此刻有人在用」。
//
// 为什么不用 ensure() 返回值判断：一次动作会多次调用 ensure()（open 打开后
// 立刻 snapshot），中间没有天然的空闲边界；只有整个 Execute 结束才算空闲起点。
func (m *browserManager) beginCall() {
	m.mu.Lock()
	m.inflight++
	m.stopIdleLocked()
	m.mu.Unlock()
}

func (m *browserManager) endCall() {
	m.mu.Lock()
	if m.inflight > 0 {
		m.inflight--
	}
	if m.inflight == 0 {
		m.scheduleIdleLocked()
	}
	m.mu.Unlock()
}

// scheduleIdleLocked 为 headless 浏览器排一个空闲回收计时器（调用方需持有 m.mu）。
//
// 只回收 headless：可见窗口是用户能看见、可能正在接管的东西，
// 计时器关掉它会让窗口在眼前凭空消失，比多占 90MB 更让人困惑。
func (m *browserManager) scheduleIdleLocked() {
	if m.tabCtx == nil || !m.headless || m.idleTimeout <= 0 {
		return
	}
	timeout := m.idleTimeout
	m.stopIdleLocked()
	m.idleTimer = time.AfterFunc(timeout, func() { m.closeIfIdle() })
}

// stopIdleLocked 停止空闲计时器（调用方需持有 m.mu）。
func (m *browserManager) stopIdleLocked() {
	if m.idleTimer != nil {
		m.idleTimer.Stop()
		m.idleTimer = nil
	}
}

// closeIfIdle 在计时器到期且确认仍无调用时关闭浏览器。
//
// 与 plugin/mcp_pool.go 的 closeIfIdle 同一模式：计时器与真正的 Close
// 之间可能插进来一次 beginCall，必须重新校验才能避免打断调用。
func (m *browserManager) closeIfIdle() {
	m.mu.Lock()
	if m.tabCtx == nil || !m.headless || m.inflight > 0 {
		m.idleTimer = nil
		m.mu.Unlock()
		return
	}
	m.idleTimer = nil
	tabCancel, allocCancel := m.detachLocked()
	m.mu.Unlock()
	if tabCancel != nil {
		tabCancel()
	}
	if allocCancel != nil {
		allocCancel()
	}
}

// configuredExecutable 读取 config.json 里手动指定的浏览器路径。
func (m *browserManager) configuredExecutable() string {
	if m == nil || m.executableProvider == nil {
		return ""
	}
	return strings.TrimSpace(m.executableProvider())
}

// showWindow 读取 config.json 的 browser.showWindow；默认不弹窗。
func (m *browserManager) showWindow() bool {
	if m == nil || m.showWindowProvider == nil {
		return false
	}
	return m.showWindowProvider()
}

// browserBrand 是一个浏览器品牌的候选：PATH 里的命令名（按优先级）
// 与该平台的常见绝对安装路径。
type browserBrand struct {
	names    []string
	absolute []string
}

// browserBrands 返回按优先级排列的品牌列表。
//
// 抽成包级变量是给测试留的缝：测试要验证「Chrome 优先于 Chromium」，
// 就得先把宿主机上真实装的浏览器摘掉。GitHub 的 ubuntu runner 预装
// Google Chrome（/opt/google/chrome + /usr/bin/google-chrome），
// 不屏蔽它，这条断言在 CI 上永远只能测到「真 Chrome 还在」。
var browserBrands = func() []browserBrand {
	return []browserBrand{
		{
			names:    []string{"google-chrome", "google-chrome-stable"},
			absolute: chromeInstallPaths(),
		},
		{
			names:    []string{"chromium", "chromium-browser"},
			absolute: chromiumInstallPaths(),
		},
		{
			names:    []string{"microsoft-edge", "microsoft-edge-stable"},
			absolute: edgeInstallPaths(),
		},
		{
			names:    []string{"brave-browser"},
			absolute: braveInstallPaths(),
		},
	}
}

// findBrowserExecutable 探测 Chromium 系浏览器。
//
// 顺序固定为 Chrome → Chromium → Edge → Brave：同一台机器装了多个时，
// 优先用 Chrome；每个品牌先查 PATH，再查该平台的常见安装路径。
// configured 是 config.json 的 browser.executable；环境变量
// COFELLOW_BROWSER_EXECUTABLE 优先级最高，便于临时排障。
func findBrowserExecutable(configured string) (string, error) {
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

	for _, brand := range browserBrands() {
		for _, name := range brand.names {
			if path, err := exec.LookPath(name); err == nil {
				return path, nil
			}
		}
		for _, path := range brand.absolute {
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

// browserHeadless 决定是否显示浏览器窗口。
//
// 优先级：
//  1. COFELLOW_BROWSER_HEADLESS（临时排障用，覆盖一切）；
//  2. showWindow=false（默认）：headless，不弹窗、不抢焦点；
//  3. showWindow=true 且无图形环境：仍然 headless（开窗必然失败）。
//
// 默认 headless 是 2026-12-07 的需求：浏览器工具是给模型读页面用的，
// 每次调用都弹一个最大化窗口会打断用户。需要看页面时改设置打开窗口。
func browserHeadless(showWindow bool) bool {
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("COFELLOW_BROWSER_HEADLESS"))); v != "" {
		return v == "1" || v == "true" || v == "yes"
	}
	if !showWindow {
		return true
	}
	if runtime.GOOS == "linux" && strings.TrimSpace(os.Getenv("DISPLAY")) == "" && strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) == "" {
		return true
	}
	return false
}

// BrowserTool 是文字优先的浏览器自动化工具。
//
// 拆成两个工具实例共用同一个浏览器：`browser` 只做读取（open/snapshot/
// scroll/screenshot/back/close），`browser_act` 才做点击/输入。这样
// Guarded/Build 档位会自动放行读取类动作，只有真正改变页面的操作才弹审批；
// 单工具方案会让每一步（连 snapshot）都要求确认。
type BrowserTool struct {
	Mgr *browserManager
	act bool
}

// NewBrowserTool 创建只读的浏览器工具（跟随应用生命周期）。
func NewBrowserTool(lifecycle context.Context) *BrowserTool {
	return &BrowserTool{Mgr: newBrowserManager(lifecycle)}
}

// NewBrowserActTool 创建写入类浏览器工具，共享同一个浏览器实例。
func NewBrowserActTool(mgr *browserManager) *BrowserTool {
	return &BrowserTool{Mgr: mgr, act: true}
}

// SetExecutableProvider 注入「读取 config.json 浏览器路径」的回调。
func (t *BrowserTool) SetExecutableProvider(fn func() string) {
	if t == nil || t.Mgr == nil {
		return
	}
	t.Mgr.executableProvider = fn
}

// SetShowWindowProvider 注入「是否弹出可见窗口」的回调（config.json browser.showWindow）。
// 与可执行文件路径一样每次启动时读取：用户在设置里打开/关闭后，
// 下一次拉起浏览器即生效，不需要重启应用。
func (t *BrowserTool) SetShowWindowProvider(fn func() bool) {
	if t == nil || t.Mgr == nil {
		return
	}
	t.Mgr.showWindowProvider = fn
}

// SetBackendProvider 注入「读取 config.json 浏览器后端」的回调。
// 每次调用读取，设置改动下一次调用即生效。
func (t *BrowserTool) SetBackendProvider(fn func() string) {
	if t == nil || t.Mgr == nil {
		return
	}
	t.Mgr.backendProvider = fn
}

// SetBrowserViewHost 注入桌面宿主的应用内浏览器面板。
// 宿主为 nil 时 WebView 后端不可用，工具回退 chromedp。
func (t *BrowserTool) SetBrowserViewHost(host tools.BrowserViewHost) {
	if t == nil || t.Mgr == nil {
		return
	}
	t.Mgr.viewHost = host
	if host == nil {
		t.Mgr.webview = nil
		return
	}
	t.Mgr.webview = newWebViewBackend(host)
}

// useWebView 报告本次调用是否应走应用内 WebView 后端。
func (m *browserManager) useWebView() bool {
	if m == nil || m.viewHost == nil || m.webview == nil || m.backendProvider == nil {
		return false
	}
	return m.backendProvider() == config.BrowserBackendWebView
}

func (t *BrowserTool) Metadata() tools.ToolMetadata {
	if t.act {
		return tools.ToolMetadata{
			Name:           "browser_act",
			Description:    "在已打开的网页上执行改变页面的操作：click 点击、type 输入。ref 必须来自最近一次 browser action=snapshot 的编号；页面跳转或重新 snapshot 后编号会变化。提交表单或点击按钮前先确认这是用户要做的操作。",
			Category:       "网络检索",
			DisplayTitle:   "浏览器操作",
			Icon:           "mouse-pointer-click",
			ReadOnly:       false,
			Destructive:    false,
			ConcurrentSafe: false,
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"action": map[string]interface{}{
						"type":        "string",
						"enum":        []string{"click", "type"},
						"description": "click 或 type。",
					},
					"ref": map[string]interface{}{
						"type": "integer", "description": "snapshot 返回的元素编号。",
					},
					"text": map[string]interface{}{
						"type": "string", "description": "action=type 时要输入的文本。",
					},
					"submit": map[string]interface{}{
						"type": "boolean", "description": "action=type 时输入后是否按回车提交。",
					},
				},
				"required": []string{"action", "ref"},
			},
		}
	}
	return tools.ToolMetadata{
		Name:           "browser",
		Description:    "用真实浏览器（默认无窗口）打开网页并读取页面。仅当纯读取够用之外还需要 JavaScript 渲染结果、点击/输入或截图时才使用；只是抓取正文请优先用 web_fetch（更轻量、无浏览器进程）。先用 action=open 打开 URL，再用 action=snapshot 获取带编号 [1] 的可交互元素与页面文本；需要点击/输入时改用 browser_act 工具。页面跳转或重新 snapshot 后编号会变化。截图用 action=screenshot（保存为可见产物，便于用户查看）。",
		Category:       "网络检索",
		DisplayTitle:   "浏览器",
		Icon:           "globe",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"action": map[string]interface{}{
					"type":        "string",
					"enum":        []string{"open", "snapshot", "scroll", "screenshot", "back", "close"},
					"description": "要执行的动作；首次使用先 open。",
				},
				"url": map[string]interface{}{
					"type": "string", "description": "action=open 时的目标地址（http/https）。",
				},
				"dy": map[string]interface{}{
					"type": "integer", "description": "action=scroll 时的纵向滚动像素（正数向下）。",
				},
				"full_page": map[string]interface{}{
					"type": "boolean", "description": "action=screenshot 时是否截整页。",
				},
			},
			"required": []string{"action"},
		},
	}
}

type browserInput struct {
	Action   string `json:"action"`
	URL      string `json:"url"`
	Ref      int    `json:"ref"`
	Text     string `json:"text"`
	Submit   bool   `json:"submit"`
	DY       int    `json:"dy"`
	FullPage bool   `json:"full_page"`
}

func (t *BrowserTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var in browserInput
	if err := json.Unmarshal(rawInput, &in); err != nil {
		return "", fmt.Errorf("invalid browser input: %w", err)
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		return "", fmt.Errorf("action is required")
	}
	if t.Mgr == nil {
		t.Mgr = newBrowserManager(ctx)
	}
	// 整个动作算一次「在用」：动作内部会多次 ensure()（open 之后立刻 snapshot），
	// 空闲回收只应在整个 Execute 返回之后才开始计时。
	t.Mgr.beginCall()
	defer t.Mgr.endCall()

	// 应用内 WebView 后端：设置开启且宿主可用时优先；不可用则回退 chromedp。
	if t.Mgr.useWebView() {
		if out, err, handled := t.executeWebView(ctx, action, in); handled {
			return out, err
		}
	}

	switch action {
	case "open":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 open，请使用 browser")
		}
		return t.open(ctx, in.URL)
	case "snapshot":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 snapshot，请使用 browser")
		}
		return t.snapshot(ctx)
	case "click":
		if !t.act {
			return "", fmt.Errorf("点击请使用 browser_act（browser 只读取页面）")
		}
		return t.click(ctx, in.Ref)
	case "type":
		if !t.act {
			return "", fmt.Errorf("输入请使用 browser_act（browser 只读取页面）")
		}
		return t.typeText(ctx, in.Ref, in.Text, in.Submit)
	case "scroll":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 scroll，请使用 browser")
		}
		return t.scroll(ctx, in.DY)
	case "screenshot":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 screenshot，请使用 browser")
		}
		return t.screenshot(ctx, in.FullPage)
	case "back":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 back，请使用 browser")
		}
		return t.back(ctx)
	case "close":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 close，请使用 browser")
		}
		t.Mgr.Close()
		return "浏览器已关闭。", nil
	default:
		return "", fmt.Errorf("unknown browser action %q", in.Action)
	}
}

// executeWebView 把动作分发给应用内 WebView 后端。
//
// handled=false 表示后端不可用（宿主缺失/创建失败），调用方回退 chromedp；
// 动作本身的失败返回 handled=true + error，不再回退（避免同一动作执行两遍）。
func (t *BrowserTool) executeWebView(ctx context.Context, action string, in browserInput) (string, error, bool) {
	backend := t.Mgr.webview
	if backend == nil {
		return "", nil, false
	}
	unavailable := func(err error) (string, error, bool) {
		if errors.Is(err, errWebViewBackendUnavailable) {
			return "", nil, false
		}
		return "", err, true
	}
	switch action {
	case "open":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 open，请使用 browser"), true
		}
		out, err := backend.open(ctx, in.URL)
		if err != nil {
			return unavailable(err)
		}
		return out, nil, true
	case "snapshot":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 snapshot，请使用 browser"), true
		}
		out, err := backend.snapshot(ctx)
		if err != nil {
			return unavailable(err)
		}
		return out, nil, true
	case "click":
		if !t.act {
			return "", fmt.Errorf("点击请使用 browser_act（browser 只读取页面）"), true
		}
		out, err := backend.click(ctx, in.Ref)
		if err != nil {
			return unavailable(err)
		}
		return out, nil, true
	case "type":
		if !t.act {
			return "", fmt.Errorf("输入请使用 browser_act（browser 只读取页面）"), true
		}
		out, err := backend.typeText(ctx, in.Ref, in.Text, in.Submit)
		if err != nil {
			return unavailable(err)
		}
		return out, nil, true
	case "scroll":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 scroll，请使用 browser"), true
		}
		out, err := backend.scroll(ctx, in.DY)
		if err != nil {
			return unavailable(err)
		}
		return out, nil, true
	case "screenshot":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 screenshot，请使用 browser"), true
		}
		out, err := backend.screenshot(ctx, in.FullPage)
		if err != nil {
			return unavailable(err)
		}
		return out, nil, true
	case "back":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 back，请使用 browser"), true
		}
		out, err := backend.back(ctx)
		if err != nil {
			return unavailable(err)
		}
		return out, nil, true
	case "close":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 close，请使用 browser"), true
		}
		_ = backend.close(ctx)
		// 上一次调用可能走过 chromedp，一并关掉，避免遗留进程。
		t.Mgr.Close()
		return "浏览器已关闭。", nil, true
	default:
		return "", fmt.Errorf("unknown browser action %q", in.Action), true
	}
}

func (t *BrowserTool) open(ctx context.Context, rawURL string) (string, error) {
	target := strings.TrimSpace(rawURL)
	if target == "" {
		return "", fmt.Errorf("action=open 需要 url")
	}
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		return "", fmt.Errorf("只支持 http/https 地址（拒绝 %q）", target)
	}
	tab, err := t.Mgr.ensure()
	if err != nil {
		return "", err
	}
	actCtx, cancel := actionContext(ctx, tab, browserNavigateTimeout)
	defer cancel()
	if err := chromedp.Do(actCtx, chromedp.Navigate(target), chromedp.WaitReady("body"), chromedp.Sleep(200*time.Millisecond)); err != nil {
		return "", fmt.Errorf("打开页面失败：%w", actionErrReason(ctx, err))
	}
	return t.snapshot(ctx)
}

func (t *BrowserTool) snapshot(ctx context.Context) (string, error) {
	tab, err := t.Mgr.ensure()
	if err != nil {
		return "", err
	}
	actCtx, cancel := actionContext(ctx, tab, browserActionTimeout)
	defer cancel()
	raw, err := chromedp.Run(actCtx, chromedp.Evaluate[string](browserSnapshotJS))
	if err != nil {
		return "", fmt.Errorf("读取页面失败：%w", actionErrReason(ctx, err))
	}
	return formatBrowserSnapshot(raw)
}

// formatBrowserSnapshot 把 browserSnapshotJS 的 JSON 输出格式化成模型可读文本。
// chromedp 与 WebView 两个后端共用，避免两套格式漂移。
func formatBrowserSnapshot(raw string) (string, error) {
	var snap struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Outline string `json:"outline"`
		Text    string `json:"text"`
	}
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return "", fmt.Errorf("解析页面快照失败：%w", err)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "URL: %s\nTitle: %s\n\n", snap.URL, snap.Title)
	if strings.TrimSpace(snap.Outline) != "" {
		sb.WriteString("可交互元素（click/type 用方括号里的编号）：\n")
		sb.WriteString(snap.Outline)
		sb.WriteString("\n\n")
	}
	if strings.TrimSpace(snap.Text) != "" {
		sb.WriteString("页面文本：\n")
		sb.WriteString(snap.Text)
	}
	return clampBrowserOutput(sb.String()), nil
}

func (t *BrowserTool) click(ctx context.Context, ref int) (string, error) {
	if ref <= 0 {
		return "", fmt.Errorf("action=click 需要 snapshot 返回的 ref")
	}
	tab, err := t.Mgr.ensure()
	if err != nil {
		return "", err
	}
	selector := fmt.Sprintf(`[data-cofellow-ref="%d"]`, ref)
	actCtx, cancel := actionContext(ctx, tab, browserActionTimeout)
	defer cancel()
	if err := chromedp.Do(actCtx,
		chromedp.Click(chromedp.CSS(selector)),
		chromedp.Sleep(300*time.Millisecond),
	); err != nil {
		return "", fmt.Errorf("点击 ref=%d 失败（页面可能已变化，请重新 snapshot）：%w", ref, actionErrReason(ctx, err))
	}
	return t.snapshot(ctx)
}

func (t *BrowserTool) typeText(ctx context.Context, ref int, text string, submit bool) (string, error) {
	if ref <= 0 {
		return "", fmt.Errorf("action=type 需要 snapshot 返回的 ref")
	}
	tab, err := t.Mgr.ensure()
	if err != nil {
		return "", err
	}
	selector := chromedp.CSS(fmt.Sprintf(`[data-cofellow-ref="%d"]`, ref))
	actCtx, cancel := actionContext(ctx, tab, browserActionTimeout)
	defer cancel()
	if err := chromedp.Do(actCtx,
		chromedp.Focus(selector),
		chromedp.Clear(selector),
		chromedp.SendKeys(selector, text),
	); err != nil {
		return "", fmt.Errorf("输入 ref=%d 失败（页面可能已变化，请重新 snapshot）：%w", ref, actionErrReason(ctx, err))
	}
	if submit {
		if err := chromedp.Do(actCtx, chromedp.KeyEvent("\r"), chromedp.Sleep(400*time.Millisecond)); err != nil {
			return "", fmt.Errorf("提交失败：%w", actionErrReason(ctx, err))
		}
	}
	return t.snapshot(ctx)
}

func (t *BrowserTool) scroll(ctx context.Context, dy int) (string, error) {
	if dy == 0 {
		dy = 600
	}
	tab, err := t.Mgr.ensure()
	if err != nil {
		return "", err
	}
	script := fmt.Sprintf("window.scrollBy(0, %d); true", dy)
	actCtx, cancel := actionContext(ctx, tab, browserActionTimeout)
	defer cancel()
	if _, err := chromedp.Run(actCtx, chromedp.Evaluate[bool](script)); err != nil {
		return "", fmt.Errorf("滚动失败：%w", actionErrReason(ctx, err))
	}
	return t.snapshot(ctx)
}

func (t *BrowserTool) screenshot(ctx context.Context, fullPage bool) (string, error) {
	tab, err := t.Mgr.ensure()
	if err != nil {
		return "", err
	}
	var data []byte
	ext := ".png"
	actCtx, cancel := actionContext(ctx, tab, browserActionTimeout)
	if fullPage {
		// FullScreenshot 在 quality<100 时返回 JPEG，扩展名必须跟着变，
		// 否则 MIME 探测会把它当 PNG，预览与回灌都会失败。
		data, err = chromedp.Run(actCtx, chromedp.FullScreenshot(90))
		ext = ".jpg"
	} else {
		data, err = chromedp.Run(actCtx, chromedp.CaptureScreenshot())
	}
	cancel()
	if err != nil {
		return "", fmt.Errorf("截图失败：%w", actionErrReason(ctx, err))
	}

	sessionID := tools.SessionFromContext(ctx)
	dir := config.ArtifactsDir(sessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建产物目录失败：%w", err)
	}
	name := fmt.Sprintf("browser-%s%s", time.Now().Format("20060102-150405.000"), ext)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("保存截图失败：%w", err)
	}

	label := "浏览器截图"
	if info := browserPageInfo(ctx, tab); info != "" {
		label = "浏览器截图 · " + info
	}
	artifact, err := tools.NewFileArtifact(path, label)
	if err == nil {
		tools.AddArtifact(ctx, artifact)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "截图已保存：%s（%d KB）", path, len(data)/1024)
	if label != "" {
		fmt.Fprintf(&sb, "\n页面：%s", label)
	}
	return sb.String(), nil
}

func (t *BrowserTool) back(ctx context.Context) (string, error) {
	tab, err := t.Mgr.ensure()
	if err != nil {
		return "", err
	}
	actCtx, cancel := actionContext(ctx, tab, browserActionTimeout)
	defer cancel()
	if err := chromedp.Do(actCtx, chromedp.NavigateBack(), chromedp.Sleep(300*time.Millisecond)); err != nil {
		return "", fmt.Errorf("后退失败：%w", actionErrReason(ctx, err))
	}
	return t.snapshot(ctx)
}

// browserPageInfo 读取当前页面的短标题，用于截图产物的标签。
//
// 同样绑定调用方 ctx 并带短预算：页面卡死时不能让「取个标题」把整个截图动作
// 拖到恢复出厂；读不到就退回无标题，不影响已保存的截图。
func browserPageInfo(caller, tab context.Context) string {
	actCtx, cancel := actionContext(caller, tab, 5*time.Second)
	defer cancel()
	raw, err := chromedp.Run(actCtx, chromedp.Evaluate[string](`JSON.stringify({t:document.title,u:location.href})`))
	if err != nil {
		return ""
	}
	var info struct {
		Title string `json:"t"`
		URL   string `json:"u"`
	}
	if json.Unmarshal([]byte(raw), &info) != nil {
		return ""
	}
	title := strings.TrimSpace(info.Title)
	if title == "" {
		title = info.URL
	}
	return clampOneLine(title, 80)
}

func clampOneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "…"
}

func clampBrowserOutput(s string) string {
	const max = 12000
	if len(s) <= max {
		return s
	}
	end := max
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "\n…（输出过长已截断；可用 scroll 或更精确的 snapshot 继续）"
}

// browserSnapshotJS 给可交互元素打上 data-cofellow-ref 编号并输出页面文本。
// 编号是临时的：每次 snapshot 重新分配，页面导航后旧编号失效。
const browserSnapshotJS = `(() => {
  const maxOutlines = 120;
  const maxText = 6000;
  const visible = (el) => {
    const style = getComputedStyle(el);
    if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') return false;
    const r = el.getBoundingClientRect();
    return r.width > 0 && r.height > 0;
  };
  const clean = (s, max) => (s || '').replace(/\s+/g, ' ').trim().slice(0, max);
  const selector = 'a,button,input,textarea,select,[role="button"],[role="link"],[role="textbox"],[role="checkbox"],[role="menuitem"],[contenteditable="true"],summary';
  const nodes = Array.from(document.querySelectorAll(selector));
  let ref = 0;
  const lines = [];
  for (const el of nodes) {
    if (lines.length >= maxOutlines) break;
    if (!visible(el)) continue;
    ref += 1;
    el.setAttribute('data-cofellow-ref', String(ref));
    const tag = el.tagName.toLowerCase();
    const type = el.getAttribute('type');
    const name = clean(
      el.getAttribute('aria-label') || el.getAttribute('placeholder') || el.getAttribute('name') ||
      el.innerText || (el.value !== undefined ? el.value : '') || el.getAttribute('title') || '', 100);
    const href = tag === 'a' ? el.getAttribute('href') || '' : '';
    let line = '[' + ref + '] <' + tag + (type ? ' type=' + type : '') + '>' + (name ? ' ' + name : '');
    if (href) line += ' -> ' + clean(href, 100);
    if (el.disabled) line += ' (disabled)';
    lines.push(line);
  }
  const text = clean(document.body ? document.body.innerText : '', maxText);
  return JSON.stringify({ title: document.title || '', url: location.href || '', outline: lines.join('\n'), text });
})()`
