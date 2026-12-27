package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/browser"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
)

// 浏览器工具（文字优先）。
//
// 设计取舍：
//   - 浏览器生命周期与动作由 internal/browser 管理（chromedp，纯 Go、无 CGO），
//     默认启动独立 profile 的 Chrome/Chromium，不碰用户日常 profile；
//   - 交互以「快照里的编号 ref」为准，不依赖截图/视觉模型；截图只作为
//     产物落盘（给用户看，视觉模型可选回灌）；
//   - 默认 headless + 静音：工具的目标是读页面，不是让用户看/听浏览器。
//     需要看时在「设置 → 行为与工具 → 浏览器工具」打开「显示浏览器窗口」；
//     需要听声音时关闭「静音」；
//   - headless 进程空闲一段时间后自动关闭（约 90MB 内存），下次调用重启；
//     可见窗口不自动关闭——用户可能正在看，窗口凭空消失比多占内存更糟；
//   - 支持多会话（session 参数）：每个会话独立 user-data-dir，cookies/storage
//     不串；默认会话沿用历史 browser-profile；
//   - 支持连接外部 Chrome（cdp_endpoint）与白名单启动参数（launch_args），
//     让 AI 在 H5/Unity 测试场景不需要自己拼 chromium 命令。

// browserIdleTimeout 是 headless 浏览器空闲多久后自动关闭。
// 3 分钟覆盖「一次任务里间隔几分钟的连续调用」，又不会让进程常驻整晚。
const browserIdleTimeout = 3 * time.Minute

// browserManager 是 browser 工具的宿主适配层。
//
// 浏览器生命周期与动作在 internal/browser；本层只负责：
//   - 从 config.json 读取偏好（可执行文件、窗口、后端、静音、启动参数、CDP）；
//   - WebView 后端（桌面端应用内浏览器面板）；
//   - 把工具参数映射到 browser.Session。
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
	// muteAudioProvider 返回是否静音（config.json 的 browser.muteAudio，默认 true）。
	muteAudioProvider func() bool
	// launchArgsProvider 返回自定义启动参数（config.json 的 browser.launchArgs）。
	launchArgsProvider func() []string
	// cdpEndpointProvider 返回连接现有 Chrome 的 CDP endpoint。
	cdpEndpointProvider func() string
	// viewHost 是桌面宿主注入的应用内浏览器面板；nil 表示不可用。
	viewHost tools.BrowserViewHost
	// webview 是 WebView 后端的惰性句柄；与 viewHost 一起注入。
	webview *webviewBackend

	mgr *browser.Manager
}

func newBrowserManager(lifecycle context.Context) *browserManager {
	if lifecycle == nil {
		lifecycle = context.Background()
	}
	m := &browserManager{
		lifecycle: lifecycle,
		mgr:       browser.NewManager(lifecycle),
	}
	m.mgr.SetIdleTimeout(browserIdleTimeout)
	m.mgr.SetExecutableProvider(func() string { return m.configuredExecutable() })
	m.mgr.SetHeadedProvider(func() bool { return m.showWindow() })
	m.mgr.SetMuteAudioProvider(func() bool { return m.muteAudio() })
	m.mgr.SetLaunchArgsProvider(func() []string { return m.launchArgs() })
	m.mgr.SetCDPEndpointProvider(func() string { return m.cdpEndpoint() })
	// 应用退出时关闭浏览器；AfterFunc 不阻塞生命周期。
	// 没有这条绑定，可见窗口与空闲回收前的 headless 进程会在应用退出后残留。
	context.AfterFunc(lifecycle, func() { m.Close() })
	return m
}

// session 返回指定名字的会话；不存在时创建。
func (m *browserManager) session(name string) *browser.Session {
	return m.mgr.Session(name, browser.LaunchOptions{})
}

// Close 关闭所有浏览器会话。
func (m *browserManager) Close() {
	if m == nil || m.mgr == nil {
		return
	}
	m.mgr.Close()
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

// muteAudio 读取 config.json 的 browser.muteAudio；默认静音。
func (m *browserManager) muteAudio() bool {
	if m == nil || m.muteAudioProvider == nil {
		return true
	}
	return m.muteAudioProvider()
}

// launchArgs 读取 config.json 的 browser.launchArgs。
func (m *browserManager) launchArgs() []string {
	if m == nil || m.launchArgsProvider == nil {
		return nil
	}
	return m.launchArgsProvider()
}

// cdpEndpoint 读取 config.json 的 browser.cdpEndpoint。
func (m *browserManager) cdpEndpoint() string {
	if m == nil || m.cdpEndpointProvider == nil {
		return ""
	}
	return strings.TrimSpace(m.cdpEndpointProvider())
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
	return !browser.HasDisplay()
}

// findBrowserExecutable 探测 Chromium 系浏览器（internal/browser 的别名，
// 保留给现有测试与调用方）。
func findBrowserExecutable(configured string) (string, error) {
	return browser.FindExecutable(configured)
}

// browserBrands 是 internal/browser 品牌列表的别名，保留给现有测试。
var browserBrands = browser.BrowserBrands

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

// SetMuteAudioProvider 注入「是否静音」的回调（config.json browser.muteAudio）。
func (t *BrowserTool) SetMuteAudioProvider(fn func() bool) {
	if t == nil || t.Mgr == nil {
		return
	}
	t.Mgr.muteAudioProvider = fn
}

// SetLaunchArgsProvider 注入「自定义启动参数」的回调（config.json browser.launchArgs）。
func (t *BrowserTool) SetLaunchArgsProvider(fn func() []string) {
	if t == nil || t.Mgr == nil {
		return
	}
	t.Mgr.launchArgsProvider = fn
}

// SetCDPEndpointProvider 注入「连接现有 Chrome」的回调（config.json browser.cdpEndpoint）。
func (t *BrowserTool) SetCDPEndpointProvider(fn func() string) {
	if t == nil || t.Mgr == nil {
		return
	}
	t.Mgr.cdpEndpointProvider = fn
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
					"session": map[string]interface{}{
						"type": "string", "description": "浏览器会话名（默认 default）；不同会话的 cookies/storage 隔离。",
					},
				},
				"required": []string{"action", "ref"},
			},
		}
	}
	return tools.ToolMetadata{
		Name:           "browser",
		Description:    "用真实浏览器（默认无窗口、静音）打开网页并读取页面。仅当纯读取够用之外还需要 JavaScript 渲染结果、点击/输入或截图时才使用；只是抓取正文请优先用 web_fetch（更轻量、无浏览器进程）。先用 action=open 打开 URL，再用 action=snapshot 获取带编号 [1] 的可交互元素与页面文本；需要点击/输入时改用 browser_act 工具。页面跳转或重新 snapshot 后编号会变化。截图用 action=screenshot（保存为可见产物，便于用户查看）。测试场景可用 session 隔离会话、launch_args 传白名单启动参数（如 --autoplay-policy=no-user-gesture-required）、cdp_endpoint 连接外部 Chrome。",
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
				"session": map[string]interface{}{
					"type": "string", "description": "浏览器会话名（默认 default）；不同会话的 cookies/storage 隔离。",
				},
				"launch_args": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "自定义启动参数（白名单：--autoplay-policy=、--use-angle=、--use-gl=、--enable-unsafe-swiftshader、--ignore-gpu-blocklist、--disable-gpu、--window-size= 等）。",
				},
				"cdp_endpoint": map[string]interface{}{
					"type": "string", "description": "连接现有 Chrome 的 CDP endpoint（ws://... 或 http://host:port），而不是启动新进程。",
				},
				"headed": map[string]interface{}{
					"type": "boolean", "description": "临时显示浏览器窗口（默认 headless）。",
				},
			},
			"required": []string{"action"},
		},
	}
}

type browserInput struct {
	Action      string   `json:"action"`
	URL         string   `json:"url"`
	Ref         int      `json:"ref"`
	Text        string   `json:"text"`
	Submit      bool     `json:"submit"`
	DY          int      `json:"dy"`
	FullPage    bool     `json:"full_page"`
	Session     string   `json:"session"`
	LaunchArgs  []string `json:"launch_args"`
	CDPEndpoint string   `json:"cdp_endpoint"`
	Headed      bool     `json:"headed"`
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

	// 应用内 WebView 后端：设置开启且宿主可用时优先；不可用则回退 chromedp。
	// WebView 只支持默认会话与默认启动参数（它是应用内面板，不是独立进程）。
	if t.Mgr.useWebView() && in.Session == "" && len(in.LaunchArgs) == 0 && in.CDPEndpoint == "" && !in.Headed {
		if out, err, handled := t.executeWebView(ctx, action, in); handled {
			return out, err
		}
	}

	session, err := t.sessionFor(in)
	if err != nil {
		return "", err
	}
	switch action {
	case "open":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 open，请使用 browser")
		}
		return session.Open(ctx, in.URL)
	case "snapshot":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 snapshot，请使用 browser")
		}
		return session.Snapshot(ctx)
	case "click":
		if !t.act {
			return "", fmt.Errorf("点击请使用 browser_act（browser 只读取页面）")
		}
		return session.Click(ctx, in.Ref)
	case "type":
		if !t.act {
			return "", fmt.Errorf("输入请使用 browser_act（browser 只读取页面）")
		}
		return session.Type(ctx, in.Ref, in.Text, in.Submit)
	case "scroll":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 scroll，请使用 browser")
		}
		return session.Scroll(ctx, in.DY)
	case "screenshot":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 screenshot，请使用 browser")
		}
		return t.screenshot(ctx, session, in.FullPage)
	case "back":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 back，请使用 browser")
		}
		return session.Back(ctx)
	case "close":
		if t.act {
			return "", fmt.Errorf("browser_act 不支持 close，请使用 browser")
		}
		t.Mgr.mgr.CloseSession(session.Name())
		return "浏览器已关闭。", nil
	default:
		return "", fmt.Errorf("unknown browser action %q", in.Action)
	}
}

// sessionFor 按工具参数选择/创建会话。
//
// 参数优先级：工具参数 > config.json > 默认值。会话已存在时保持原启动
// 参数（运行中的页面不能被换掉）；需要换参数时先 close 再 open。
func (t *BrowserTool) sessionFor(in browserInput) (*browser.Session, error) {
	name := strings.TrimSpace(in.Session)
	if name == "" {
		name = "default"
	}
	opts := browser.LaunchOptions{
		SessionName: name,
		Headed:      in.Headed,
		LaunchArgs:  in.LaunchArgs,
		CDPEndpoint: strings.TrimSpace(in.CDPEndpoint),
	}
	if err := browser.ValidateLaunchArgs(opts.LaunchArgs); err != nil {
		return nil, err
	}
	return t.Mgr.mgr.Session(name, opts), nil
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
		return "浏览器已关闭。", nil, true
	default:
		return "", fmt.Errorf("unknown browser action %q", in.Action), true
	}
}

// screenshot 截取当前页面并落盘为产物。
func (t *BrowserTool) screenshot(ctx context.Context, session *browser.Session, fullPage bool) (string, error) {
	data, ext, err := session.Screenshot(ctx, fullPage)
	if err != nil {
		return "", err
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
	if info := session.PageInfo(ctx); info != "" {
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
