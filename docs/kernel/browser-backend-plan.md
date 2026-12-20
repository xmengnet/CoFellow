# Spec：浏览器后端切换与 Gen UI 对齐计划

> 状态：**收尾完成（2026-12-19）**：Gen UI / HTML 预览 / SVG WebView、
> 浏览器 chromedp / WebView 双后端、Side Pane 面板（后退/刷新/停止/系统浏览器/
> 关闭）、清除浏览器数据与设置开关均已落地。Phase 0 spike 已通过（见
> [html-preview-and-gen-ui-spec.md](../ui/html-preview-and-gen-ui-spec.md) §2）。
> 明确不做：`browser_eval`、多 tab、Playwright 风格 locator、WebView 整页截图、
> 移动端/Web 端。
>
> 关联：
> [tool-artifacts-and-browser-spec.md](tool-artifacts-and-browser-spec.md)（现有 browser 工具）、
> [html-preview-and-gen-ui-spec.md](../ui/html-preview-and-gen-ui-spec.md)（Gen UI / visualize 对齐）。
>
> 对照参考（不在本仓库，属原 ZCode TypeScript/Electron 实现）：
> `apps/zcode-cli/packages/browser-use-plugin/`（`docs/overview.md`、`docs/visibility.md`、
> `docs/tab-claiming-iab.md`、`docs/safety.md`、`docs/screenshot.md`、`docs/viewport.md`）、
> `packages/desktop/src/main/browserView/`（IAB guest、Playwright 执行器、截图、录制）。

## 1. 目标

1. **对齐原版 Gen UI / visualize**：按 `html-preview-and-gen-ui-spec.md` 的 Phase 1–4
   推进，桌面用 mygo WebView，Web 用 sandbox iframe，手机用 react-native-webview。
2. **浏览器工具后端可切换**：保留现有 chromedp 实现，新增 mygo WebView 实现；
   在「设置 → 行为与工具 → 浏览器工具」加一个后端选择，下一次工具调用生效。
3. **共享 WebView 基础设施**：HTML 预览、Gen UI 内联、浏览器面板共用同一套
   WebView 生命周期、安全策略与主题注入，避免三套实现漂移。

## 2. 非目标

- 不在本期复刻原版 Browser Use 的完整 Playwright API（tabs、locator、viewport、
  recording、extension 桥）；先做单 tab、ref 快照、基础动作。
- 不把 WebView 后端做成 headless：它必须有桌面窗口；CLI/Web/远控继续用 chromedp。
- 不引入 CGO、Chromium 嵌入或新的第三方浏览器引擎。
- 不改变 `browser` / `browser_act` 的工具名、动作枚举与权限分级。

## 3. 现状

### 3.1 CoFellow 现有 browser 工具（chromedp）

- 文件：`internal/tools/builtin/browser.go`（889 行）。
- 引擎：`chromedp`（CDP，纯 Go、无 CGO），独立 profile
  `~/.cofellow/browser-profile`。
- 工具拆分：
  - `browser`（只读）：`open` / `snapshot` / `scroll` / `screenshot` / `back` / `close`；
  - `browser_act`（写入）：`click` / `type`。
- 交互：`snapshot` 给可交互元素打 `data-cofellow-ref` 编号，输出 `[n]` 大纲 +
  页面文本；`click` / `type` 用编号。
- 截图：视口 PNG；整页 JPEG（`chromedp.FullScreenshot`）。
- 生命周期：默认 headless；`browser.showWindow` 打开可见窗口；headless 空闲
  3 分钟回收；可见窗口不自动关闭。
- 配置：`BrowserConfig{Executable, ShowWindow}`（`internal/config/config.go`）。
- 已知边界（现有 spec §6）：单 tab、无登录态复用、不自动下载浏览器。

### 3.2 原版 ZCode Browser Use

- 插件：`browser-use-plugin`，提供 `node_repl` MCP server + `control-browser` /
  `web-gui-tester` 技能；模型通过 `agent.browsers` JS API 操作。
- 三种后端：
  - `iab`：桌面内嵌 Electron `<webview>`，默认后端；自动打开右侧浏览器面板；
  - `extension`：用户自己的 Chrome/Edge，通过 ZCode Browser Bridge 扩展；
  - `cdp`：CLI 显式 opt-in 的托管 headless Chromium。
- IAB 能力：多 tab、Playwright 风格 locator、`domSnapshot`（AI/ARIA 树）、
  `goto`/`back`/`forward`/`reload`/`close`、`screenshot({fullPage, clip})`、
  `setViewportSize`、用户 tab 认领、下载、录制、可见性控制。
- 安全：页面内容不可信；快照文本只用于定位；`evaluate` 可能改变页面状态；
  截图只在需要视觉证据时使用。
- 可见性：创建 IAB tab 自动打开并激活右侧面板；正常工作时保持可见；
  可用 `capabilities.get("visibility").set(false|true)` 隐藏/显示。

### 3.3 原版 Gen UI / visualize

见 `html-preview-and-gen-ui-spec.md` §3：模型写 HTML 片段到会话可视化目录，
输出 `::visualize{"path":"..."}`；桌面沙箱 iframe 内联渲染（240–10000px、
放大、复制、Tweak）；环境公告注入目录；终端默认关闭；手机无 sandbox。

## 4. 差距

| 能力 | 原版 | CoFellow 现状 | 计划 |
| --- | --- | --- | --- |
| 应用内可见浏览器 | IAB（Electron webview） | 无（chromedp 只能弹独立窗口） | WebView 后端 |
| 浏览器后端选择 | iab / extension / cdp | 只有 chromedp | `browser.backend` |
| 多 tab | 有 | 单 tab | 后续 |
| Playwright locator / domSnapshot | 有 | ref 快照 | 后续 |
| 整页截图 | 有 | 有（chromedp） | WebView 先视口，整页后续 |
| 用户接管/认领 tab | 有 | 无 | WebView 单 tab 可交互 |
| 登录态复用 | extension 桥 | 独立 profile | 后续 |
| Gen UI 内联 | 有 | 无 | Phase 1–4 |
| HTML 预览 | 有 | 源码 | Phase 1 |

## 5. 设计

### 5.1 共享 WebView 基础设施

三处使用同一套底层能力：

```text
internal/ui/webview_host.go（新）
  ├─ HTML 预览（Side Pane File Tab）
  ├─ Gen UI 内联卡片（Phase 3）
  └─ 浏览器面板（Side Pane Browser Tab）
```

共同职责：

- 创建/销毁 `*mygo.WebView`（懒创建、按 Tab 生命周期、切 Tab 只隐藏）；
- 安全策略：`Untrusted`、权限/弹窗/下载/导航 handler、CSP/ContentRules 按场景选择；
- 主题注入：`color-scheme` + CSS 变量（可选）；
- 错误/加载状态与回退；
- 截图与产物落盘。

### 5.2 浏览器后端接口

```go
// internal/tools/builtin/browser_backend.go（新）
type browserBackend interface {
    Open(ctx context.Context, url string) (string, error)
    Snapshot(ctx context.Context) (string, error)
    Click(ctx context.Context, ref int) (string, error)
    Type(ctx context.Context, ref int, text string, submit bool) (string, error)
    Scroll(ctx context.Context, dy int) (string, error)
    Screenshot(ctx context.Context, fullPage bool) (string, error)
    Back(ctx context.Context) (string, error)
    Close(ctx context.Context) error
}
```

- `chromedpBackend`：包装现有 `browserManager` 与 `open/snapshot/click/...` 方法，
  行为不变。
- `webviewBackend`：包装 `BrowserViewHandle`，用 `Page.Eval` / `CapturePage` /
  `Page.GoBack` 实现同一组动作。
- `BrowserTool` 持有 `backendProvider func() browserBackend`；`browser` 与
  `browser_act` 共享同一个 backend 实例（与现在共享 `Mgr` 一致）。
- 后端按调用读取（与 `showWindowProvider` 同模式），设置改动下一次调用生效。

### 5.3 WebView 后端宿主

```go
// internal/tools/builtin/browser_view.go（新，接口在 tools 层）
type BrowserViewHost interface {
    // EnsureBrowserView 打开/聚焦应用内浏览器面板，返回可操作句柄。
    EnsureBrowserView(ctx context.Context) (BrowserViewHandle, error)
}

type BrowserViewHandle interface {
    LoadURL(url string) error
    Eval(js string) (any, error)
    CapturePage() ([]byte, error)
    GoBack()
    Destroy()
    // 可选：URL() / Title() / OnDidFinishLoad / OnDidFailLoad
}
```

- 桌面实现：`internal/ui` 的 `ChatApp`（新增 `SidePaneTabBrowser` 与
  `BrowserTabData`），用 `win.NewWebView` 创建，放在右侧面板。
- 注入：`agent.RuntimeConfig` 增加 `BrowserViewHost`（或 `Runtime.SetBrowserViewHost`），
  由 `cmd/app/main.go` 在窗口创建后注入；CLI/Web/远控为 nil。
- 宿主为 nil、`mygo.WebViewAvailable()` 为 false 或创建失败时，WebView 后端
  回退 chromedp，并在工具输出里注明「已回退」。

### 5.4 动作映射

| 动作 | chromedp（现有） | WebView（新） |
| --- | --- | --- |
| `open` | `Navigate` + `WaitReady("body")` | `Page.LoadURL` + 等 `OnDidFinishLoad`/`OnDOMReady`（超时 120s） |
| `snapshot` | `Evaluate(browserSnapshotJS)` | `Page.Eval(browserSnapshotJS)` |
| `click` | `chromedp.Click(CSS ref)` | `Page.Eval`：`scrollIntoView` + `click()` |
| `type` | `Focus` + `Clear` + `SendKeys` | `Page.Eval`：native setter + `input`/`change`；contenteditable 用 `execCommand('insertText')`；submit 用 `form.requestSubmit()` 或 Enter 事件 |
| `scroll` | `window.scrollBy` | `window.scrollBy` |
| `screenshot` | 视口 PNG / 整页 JPEG | `CapturePage`（视口 PNG）；整页先不支持，返回明确提示；后续可加 chromedp 回退 |
| `back` | `NavigateBack` | `Page.GoBack` |
| `close` | 关闭进程 | `Destroy` + 关闭面板 Tab |

`browserSnapshotJS` 直接复用：它只依赖 DOM，不依赖 CDP。

### 5.5 浏览器面板

- 新 `SidePaneTabKind`：`SidePaneTabBrowser`，`BrowserTabData` 持有
  `*mygo.WebView`、URL、标题、加载状态。
- 顶栏：后退 / 前进 / 刷新 / URL / 关闭；页面区域放 `ui.WebView`。
- 首次工具调用自动打开并激活面板（对齐原版 IAB「创建 tab 自动打开右侧面板」）。
- 用户可直接点击/输入；下一次 `snapshot` 重新编号，旧 ref 失效。
- 关闭面板 Tab 时 `Destroy` WebView；工具 `close` 也关闭面板。
- 面板可见时显示「Agent 正在控制」提示与停止/关闭入口。

### 5.6 配置与设置

```go
type BrowserConfig struct {
    Executable string `json:"executable,omitempty"`
    ShowWindow *bool  `json:"showWindow,omitempty"`
    // Backend 是 browser 工具的后端："" / "chromedp" / "webview"。
    // 缺失或未知值按 "chromedp"（保持旧行为）。
    Backend string `json:"backend,omitempty"`
}
```

- `BackendValue()`：`"webview"` 返回 `"webview"`，其余返回 `"chromedp"`。
- 设置页「浏览器工具」：
  - 「浏览器后端」：内置浏览器（chromedp）/ 应用内 WebView；
    **只有 `mygo.WebViewAvailable()` 为 true 时才显示这一行**；不可用时隐藏，
    固定走 chromedp；
  - 「显示浏览器窗口」：仅 chromedp 生效；选 WebView 时置灰并说明
    「WebView 始终在右侧面板中显示」；
  - 说明文案：chromedp = 无窗口/独立窗口、完整自动化、整页截图、CLI/Web 可用；
    WebView = 应用内可见、可接管、输入/整页截图能力有限、仅桌面。
- 旧配置（没有 `backend`）保持 chromedp，不改变现有行为。
- 配置写了 `webview` 但运行时不可用 → 回退 chromedp，工具输出注明原因。

### 5.7 安全

- 浏览器页面按不可信处理：`PageOptions{Untrusted: true}`，禁 Go 桥、权限、
  弹窗、下载、跨源导航；`OnWillNavigate` 只放行 `http(s)`。
- 专用 `mygo.NewSession("browser")` 保存 Cookie/Storage，与 App 前端会话隔离；
  后续可加「清除浏览器数据」。
- `SetPermissionHandler` 默认全拒（camera/mic/geo/clipboard）；
  `SetWindowOpenHandler` 拒绝；`OnWillDownload` 拒绝并提示模型。
- **不**对浏览器页面应用 ContentRules（浏览器需要网络）；ContentRules 只用于
  HTML 预览/Gen UI 的断网场景。
- 面板显示「Agent 正在控制」；用户可随时关闭面板或停止轮次。

### 5.8 回退与错误

- WebView 后端不可用（CLI/Web/远控、`WebViewAvailable()` false、宿主 nil、
  创建失败）→ 回退 chromedp，工具输出注明原因。
- WebView 页面加载失败 → 返回 `OnDidFailLoad` 的错误，提示重新 `open`。
- 用户关闭面板 → 下一次调用重新创建；旧 ref 失效，提示重新 `snapshot`。
- 整页截图在 WebView 后端暂不支持 → 返回明确提示，建议切换 chromedp 或
  使用视口截图。

## 6. 分阶段计划

### Phase 0：spike（已完成）

mygo WebView 在 frameless/transparent 窗口、`LoadHTML`、`Untrusted`、
ContentRules、`Eval`、`CapturePage`、源码/预览切换全部通过。

### Phase 1：Gen UI 基础——侧栏 HTML 预览

- `FileTabData` 加 `HTMLPreview`/`HTMLSource`；`OpenFileTab` 对 `.html` 默认预览；
- `renderFileView` 加 HTML 分支；懒创建 WebView、按 Tab 生命周期销毁；
- `Untrusted` + ContentRules 断网 + 权限/弹窗/下载/导航 handler；
- 失败回退源码；`WebViewAvailable()` 检查；
- 预览卡片、工具产物、Markdown 本地链接自动受益。

### Phase 2：浏览器后端抽象 + WebView 后端（单 tab）

- 抽出 `browserBackend` 接口，现有 chromedp 行为不变；
- 新增 `BrowserViewHost` / `BrowserViewHandle` 与 `SidePaneTabBrowser`；
- 实现 `webviewBackend` 的 8 个动作；
- 配置 `browser.backend` + 设置页选择 + 旧配置兼容；
- 回退逻辑与安全策略；
- 测试：后端选择、动作映射、回退、安全 handler、现有 chromedp 回归。

### Phase 3：Gen UI `::visualize` 内联

- `chat/model` 纯数据解析（三种写法、代码区排除、流式未闭合、路径 schema）；
- `config.VisualizationsDir` + 环境公告 + `Interactive views`；
- 桌面内联卡片：先「卡片 + 打开侧栏」，再评估单实例内联 WebView
  （`ScrollToContainer` + `Page.Eval` 测高，240–10000px，同时只展开一个）；
- 文件摘要去重；终端不注入；最小 visualize 技能。

### Phase 4：Web + 手机

- Web：`<iframe sandbox="allow-scripts" srcdoc>` + CSP + 高度 postMessage；
- 手机：`react-native-webview` + CSP + 高度回传；
- 手机无 Gen UI sandbox 时保留「桌面端查看」降级。

### Phase 5：可选浏览器对齐

- `browser_eval` 工具（页面 JS 执行；按只读/写入分级，页面内容不可信）；
- 多 tab、Playwright 风格 locator/domSnapshot、viewport 控制；
- 整页截图（chromedp 回退或隐藏大视口）；
- 下载/弹窗/权限的用户手势策略；
- 用户 tab 认领、登录态复用（extension 桥）；
- 录制（WebM）。

## 7. 验收

1. 设置页切换后端并重启/下一次调用生效；旧配置仍走 chromedp。
2. WebView 后端：`open` 打开页面并自动显示右侧面板；`snapshot` 出 ref；
   `click`/`type`/`scroll`/`back` 生效；`screenshot` 落盘为产物；`close` 关闭面板。
3. 用户手动点击/输入后，下一次 `snapshot` 重新编号；旧 ref 报错并提示重新快照。
4. WebView 后端不可用时回退 chromedp，工具输出注明原因。
5. 安全：`window.mygo.window.*` 调用被拒绝；`window.open`/下载/权限被拒绝；
   `file:`/`javascript:` 导航被阻止；Cookie 与 App 前端会话隔离。
6. Gen UI Phase 1：侧栏 HTML 预览渲染、源码切换、断网、回退。
7. 现有 chromedp 测试全绿；`CGO_ENABLED=0 go build ./...`、`go vet ./...`、
   `go test ./test/arch/`、`go test -race ./...` 通过。
8. 真实 CoFellow 窗口（用户重启后）确认面板布局、透明/圆角、观感。

## 8. 已拍板（2026-12-19）

- 浏览器面板放右侧 Side Pane（对齐原版 IAB）；
- 默认 chromedp，用户手动切 WebView；
- WebView 后端整页截图先不支持，返回明确提示；后续可加 chromedp 回退；
- `browser_eval` 后续再加，先保持工具面不变；
- 浏览器后端开关只在 `mygo.WebViewAvailable()` 为 true 时显示；
- artifacts（HTML 预览 + `::visualize` 内联）是主线，需完整实现；
- SVG 预览可选 WebView（有 WebView 时默认 WebView，否则纯 Go），
  开关同样只在 WebView 可用时显示。

详见 [preview-render-backends-spec.md](../ui/preview-render-backends-spec.md)。
