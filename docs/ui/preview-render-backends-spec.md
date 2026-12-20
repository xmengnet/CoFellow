# Spec：预览渲染后端与设置开关（HTML artifacts / SVG / 浏览器）

> 状态：**收尾完成（2026-12-19）**：WebView 宿主、HTML 预览、`::visualize`
> 内联展开（单实例 WebView、内容几何测高、240–10000px）、SVG WebView 预览
> （纯 Go 回退）、浏览器 chromedp / WebView 双后端、主题注入与设置门控均已落地。
> 明确不做：`browser_eval`、多 tab、Playwright 风格 locator、WebView 整页截图、
> 移动端/Web 端。
>
> 关联：
> [html-preview-and-gen-ui-spec.md](html-preview-and-gen-ui-spec.md)（Gen UI / visualize 对齐）、
> [svg-file-preview-spec.md](svg-file-preview-spec.md)（现有纯 Go SVG 预览）、
> [../kernel/browser-backend-plan.md](../kernel/browser-backend-plan.md)（浏览器双后端）。

## 1. 目标

1. **HTML artifacts 完全实现**：侧栏 HTML 预览 + 会话内 `::visualize` 内联 +
   会话可视化目录 + 环境公告 + 文件摘要去重；这是本计划的主线。
2. **SVG 预览可选 WebView**：系统有 WebView 时默认用 WebView 渲染 SVG；
   没有时保持现有纯 Go 渲染器。
3. **浏览器后端可选**：默认 chromedp；系统有 WebView 时可在设置里切到
   应用内 WebView（右侧 Side Pane）。
4. **统一门控**：所有 WebView 相关开关只在 `mygo.WebViewAvailable()` 为 true 时
   显示；不可用时隐藏开关，保持现有纯 Go / chromedp 行为，不出现「点了没反应」
   的假选项。

## 2. WebView 可用性探测

- 启动时调用 `mygo.WebViewAvailable()`（可在 `App.Run` 前、任意 goroutine 调用）。
- 结果注入 UI：
  ```go
  // internal/ui
  type PreviewCapabilities struct {
      WebViewAvailable bool
  }
  ```
  由 `cmd/app/main.go` 在创建 `ChatApp` 后设置；测试可注入 false。
- 不可用时：
  - HTML artifacts：只显示源码；不注入 `Interactive views`，不提供 visualize 技能；
  - SVG：纯 Go 渲染器；
  - 浏览器：chromedp；
  - 设置页隐藏三个 WebView 开关。
- 可用时默认值：
  - HTML artifacts：WebView；
  - SVG：WebView；
  - 浏览器：chromedp（用户手动切 WebView）。

## 3. 设置

### 3.1 分组

在「设置 → 行为与工具」新增「预览与渲染」分组（或并入现有「浏览器工具」分组）：

| 行 | 条件 | 默认 | 说明 |
| --- | --- | --- | --- |
| HTML / 交互视图预览 | WebView 可用 | 开 | 关闭后 HTML artifacts 只显示源码，且不向模型宣告 Interactive views |
| SVG 预览 | WebView 可用 | WebView | 关闭后使用纯 Go 渲染器（轻量、无脚本） |
| 浏览器后端 | WebView 可用 | chromedp | chromedp = 无窗口/独立窗口、完整自动化、整页截图、CLI/Web 可用；WebView = 应用内右侧面板、可接管、输入/整页截图能力有限、仅桌面 |

- WebView 不可用时三行都不渲染；不显示「不可用」替代文案（对齐原版
  visualize 插件禁用时整段省略的做法）。
- 每行说明要写清取舍，避免用户以为 WebView 一定更好。

### 3.2 配置

```go
// internal/config
type PreviewConfig struct {
    // HTMLBackend: "" / "webview" / "source"
    HTMLBackend string `json:"htmlBackend,omitempty"`
    // SVGBackend: "" / "webview" / "native"
    SVGBackend string `json:"svgBackend,omitempty"`
}

type BrowserConfig struct {
    Executable string `json:"executable,omitempty"`
    ShowWindow *bool  `json:"showWindow,omitempty"`
    // Backend: "" / "chromedp" / "webview"
    Backend string `json:"backend,omitempty"`
}
```

- 缺失/未知值按默认：HTML=webview（可用时）/source；SVG=webview（可用时）/native；
  browser=chromedp。
- 配置写了 `webview` 但运行时不可用 → 回退 source/native/chromedp，并记一条
  运行日志；设置页不显示该选项。
- 旧配置（没有 `preview` / `browser.backend`）行为不变。

## 4. HTML artifacts（主线）

### 4.1 侧栏预览

- `FileTabData` 增加 `HTMLPreview` / `HTMLSource`（或等价字段）；
- `OpenFileTab` 对 `.html`/`.htm` 默认预览；顶栏「预览 / 源码」切换；
- `renderFileView` 增加 HTML 分支：懒创建 WebView、按 Tab 生命周期销毁；
- `Untrusted: true` + `ContentRules` 阻断 `^https?://` + CSP meta；
- 权限/弹窗/下载/导航 handler 全拒；
- `LoadHTML(content, "file://<dir>/")`，相对资源可加载；
- 失败回退源码；`WebViewAvailable()` 为 false 或设置关闭时直接源码。

### 4.2 会话内 `::visualize`

- `chat/model` 纯数据解析（三种写法、代码区排除、流式未闭合、路径 schema）；
- `config.VisualizationsDir(sessionID)` + 环境公告
  `- Visualization directory for this session: <path>`；
- 环境公告只在「WebView 可用 + HTML 预览开启」时注入 `### Interactive views`；
- 桌面内联卡片：先「卡片 + 打开侧栏」，再评估单实例内联 WebView
  （`ScrollToContainer` + `Page.Eval` 测高，240–10000px，同时只展开一个）；
- 完整引用按完整路径去重 HTML 预览卡片与轮尾文件摘要；
- 终端/TUI 不注入；手机无 sandbox 时显示「桌面端查看」降级。

### 4.3 关闭/不可用时的行为

- 设置关闭或 WebView 不可用：
  - 不注入可视化目录与 `Interactive views`；
  - visualize 技能不出现（或标记不可用）；
  - 历史里的 `::visualize` 引用显示为普通文件卡片/源码，不尝试挂载；
  - 不删除已生成文件。

## 5. SVG 预览

### 5.1 现状

- 纯 Go：`internal/ui/side_pane_svg.go` + `svg_animation.go` + `svg_animated_view.go`；
- 支持静态 SVG、SMIL/CSS 关键帧动画；不执行脚本、不加载外部资源；
- 侧栏「预览 / 源码」切换；聊天 ` ```svg ` 代码块也走纯 Go。

### 5.2 WebView 预览

- 条件：`WebViewAvailable()` 且设置 `SVGBackend=webview`；
- 加载：`LoadHTML` 包装文档，内联 SVG 原文；
- 安全：`Untrusted: true`；CSP `default-src 'none'; script-src 'none';
  style-src 'unsafe-inline'; img-src data:; font-src data:; connect-src 'none'`；
  `ContentRules` 阻断 `^https?://`；
- 布局：`html,body{margin:0;height:100%;display:flex;align-items:center;
  justify-content:center;background:transparent}`，`svg{max-width:100%;
  max-height:100%}`；超出时页面滚动；
- 动画：SMIL/CSS 动画由 WebView 引擎播放；脚本被 CSP 禁止，保持与纯 Go
  一致的「不执行脚本」边界；
- 回退：WebView 创建/加载失败 → 纯 Go 预览（若 `data.SVG != nil`）→ 源码；
- 聊天 ` ```svg ` 代码块：本期仍用纯 Go（每块一个 WebView 太重），后续可评估。

### 5.3 设置

- WebView 可用时显示「SVG 预览」开关，默认 WebView；
- 关闭后走纯 Go；
- WebView 不可用时隐藏开关，纯 Go。

## 6. 浏览器后端

- 面板：右侧 Side Pane（`SidePaneTabBrowser`）；
- 默认：chromedp；
- WebView 可用时设置页显示「浏览器后端」选择；
- 整页截图：WebView 后端先不支持；`full_page=true` 返回明确提示
  （「WebView 后端暂不支持整页截图，请切换 chromedp 或使用视口截图」）；
  后续可加「截图用 chromedp」回退；
- `browser_eval` 工具后续再加；
- 详细动作映射、安全、回退见
  [browser-backend-plan.md](../kernel/browser-backend-plan.md)。

## 7. 共享 WebView 宿主

```text
internal/ui/webview_host.go（新）
  ├─ HTML 预览（Side Pane File Tab）
  ├─ SVG 预览（Side Pane File Tab）
  ├─ Gen UI 内联卡片（Phase B）
  └─ 浏览器面板（Side Pane Browser Tab）
```

共同职责：

- 创建/销毁 `*mygo.WebView`；懒创建、按 Tab 生命周期、切 Tab 只隐藏；
- 安全 profile：
  - HTML artifact：`Untrusted` + ContentRules 断网 + CSP；
  - SVG：`Untrusted` + ContentRules 断网 + CSP `script-src 'none'`；
  - 浏览器：`Untrusted` + 允许 `http(s)` 导航 + 不应用 ContentRules +
    权限/弹窗/下载拒绝；
- 主题注入：`color-scheme` + CSS 变量（可选）；
- 错误/加载状态与回退；
- 截图与产物落盘。

## 8. 分阶段

| Phase | 内容 | 优先级 |
| --- | --- | --- |
| A | WebView 宿主 + `PreviewCapabilities` + 设置门控 + 侧栏 HTML 预览 | 主线 |
| B | `::visualize` 内联 + 可视化目录 + 环境公告 + 文件摘要去重 | 主线 |
| C | SVG WebView 预览 + 设置开关 | 次线 |
| D | 浏览器后端切换（Side Pane、默认 chromedp、整页截图提示） | 次线 |
| E | Web + 手机 HTML 预览 | 后续 |
| F | 可选浏览器对齐（`browser_eval`、多 tab、locator、viewport） | 后续 |

## 9. 验收

1. WebView 可用：设置页出现三个开关；HTML 默认 WebView、SVG 默认 WebView、
   浏览器默认 chromedp。
2. WebView 不可用：三个开关都不出现；HTML 源码、SVG 纯 Go、浏览器 chromedp。
3. 侧栏 HTML：默认渲染、源码切换、断网、回退。
4. SVG：WebView 预览动画正常；关闭开关后纯 Go 预览；WebView 失败回退纯 Go。
5. 浏览器：默认 chromedp 行为不变；切 WebView 后右侧面板打开、动作可用；
   `full_page=true` 返回明确提示。
6. `::visualize`：三种写法、代码区排除、pending/invalid、目录/环境公告、
   文件摘要去重、终端不注入。
7. 现有测试全绿；`CGO_ENABLED=0 go build ./...`、`go vet ./...`、
   `go test ./test/arch/`、`go test -race ./...` 通过。
8. 真实 CoFellow 窗口（用户重启后）确认面板布局、透明/圆角、观感。

## 10. 待拍板

- 「预览与渲染」是独立分组还是并入「浏览器工具」分组（推荐独立分组）；
- HTML 预览开关关闭时，是否仍允许模型写可视化文件（推荐不注入目录，
  避免模型白写）；
- SVG WebView 是否允许外部字体/图片（推荐不允许，保持与纯 Go 一致）；
- 浏览器 WebView 的整页截图是否后续用 chromedp 回退（推荐后续）。
