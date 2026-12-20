# Spec：HTML 预览与 Gen UI / visualize 对齐

> 状态：**Phase A/B/C/D 已实施（2026-12-19 收尾）**：侧栏 HTML 预览、
> `::visualize` 解析与内联展开（单实例 WebView、内容几何测高、240–10000px、
> 收起/切会话销毁）、可视化目录/引导、文件摘要去重、主题注入、设置门控；
> Phase 0 spike 通过。侧栏预览保留为备选入口；移动端/Web 端本期不做。
>
> 内联测高对齐原版 `genUi.ts` 的 `observeContentSize`：测 body 内容几何
> （Range / 子节点边界），不测 `document.documentElement.scrollHeight`——
> 后者包含视口高度，会把 WebView 默认窗口大小反馈成内容高度，越撑越大。
>
> 对照参考（不在本仓库，属原 ZCode TypeScript/Electron 实现）：
> `docs/specs/gen-ui-*.md`、`docs/desktop/zcode-desktop-context.md`、
> `packages/ui/src/gen-ui/`、`packages/desktop/src/main/pluginSandbox/`、
> `packages/desktop/src/renderer/src/plugin-sandbox/genUi.ts`、
> `apps/zcode-cli/packages/visualize-plugin/skills/visualize/SKILL.md`、
> `packages/shared/src/gen-ui/contract.ts`。
>
> 关联：[svg-file-preview-spec.md](svg-file-preview-spec.md)（侧栏「预览 / 源码」的既有模式）、
> [preview-render-backends-spec.md](preview-render-backends-spec.md)（WebView 可用性门控、
> HTML/SVG/浏览器三处设置开关）、
> [ui-reference/05-side-pane.md](ui-reference/05-side-pane.md)。
>
> **2026-12-19 决策**：artifacts 相关（HTML 预览 + `::visualize` 内联）是主线，需完整实现；
> SVG 预览可选 WebView（有 WebView 时默认 WebView，否则纯 Go）；浏览器后端默认 chromedp，
> 有 WebView 时才显示切换开关；所有 WebView 开关只在 `mygo.WebViewAvailable()` 为 true 时显示。

## 1. 背景

CoFellow 目前只能把 `.html` 当源码看：

- `internal/chat/model/preview_refs.go` 已识别 `PreviewHTML`，正文里的 HTML 路径能出预览卡片；
- `internal/ui/preview_cards.go` 点击卡片走 `OpenFileTab`，把 HTML 读进侧栏当源码；
- `internal/ui/tool_artifacts.go` 的 HTML 产物同样走 `OpenFileTab`；
- `internal/ui/side_pane_view.go` 的 `renderFileView` 已为 SVG/图片做了特殊分支，HTML 没有；
- `internal/plugin/effective.go` 明确把 `visualize` 标成「纯 Go 端没有对应渲染宿主」。

原版 ZCode Desktop 的 Gen UI / visualize 是「模型写 HTML 片段 → 沙箱 iframe 渲染」，
配套 `::visualize` 指令解析、会话可视化目录、环境公告、visualize 技能与桌面沙箱。
本 spec 记录原版链路、CoFellow 差距、以及分阶段对齐方案。

## 2. Phase 0 spike 结论（2026-12-19）

用 mygo v0.11.1 写了一个独立 spike（不启动 CoFellow，避免单实例锁）：

- 窗口：`Frameless + Transparent + CornerRadius 10`，与 CoFellow 主窗口同形态；
- WebView：`win.NewWebView` + `ui.WebView(c, view)`，`PageOptions{Untrusted: true}`，
  `ContentRules` 阻断 `^https?://`；
- 页面：`LoadHTML(html, "file://<dir>/")`，含相对 CSS、相对 SVG、内联 JS、外链图片、
  `fetch` 到本地 HTTP server、`window.open`、`window.mygo.window.minimize()`。

结果全部通过：

| 检查 | 结果 |
| --- | --- |
| `mygo.WebViewAvailable()` | true（Linux WebKitGTK 4.1） |
| `NewWebView`（frameless/transparent） | 成功 |
| `LoadHTML` + 相对 CSS | 成功（`rgb(0, 128, 0)`） |
| 相对 SVG | 成功（32px） |
| 内联 JS | 成功 |
| `Untrusted` 桥调用 | `window.mygo` 对象存在，但 `window.mygo.window.minimize()` 被拒绝 |
| `ContentRules` 断网 | `fetch` 失败、外链图片 `naturalWidth=0`、本地 server 收到 0 次请求 |
| `window.open` | 返回 `null` |
| `Page.Eval` 测高 | 成功 |
| `CapturePage` | 成功（PNG，2x DPR） |
| 源码/预览切换 | 页面保留，切回后 `document.title` 不变 |

关键细节：`Untrusted` 不是「`window.mygo` 不存在」，而是「存在但调用被拒绝」。
安全验收要测调用结果，不能测 `typeof window.mygo`。

spike 只证明引擎/API 可用；CoFellow 真实窗口的透明、圆角、侧栏布局与观感仍需用户
重启后确认（agent 不得重启运行中的 CoFellow）。

## 3. 原版 ZCode 的预览链路

### 3.1 模型侧

visualize 技能要求模型：

- 把 HTML **片段**（不要 `<!doctype>`/`<html>`/`<head>`/`<body>`）写到会话可视化目录，
  文件名 `<title>.html`，小写连字符；
- 在最终回复里单独一行输出 `::visualize{"path":"<绝对路径>/<title>.html"}`；
  需要更宽时加 `"mode":"wide"`；可带 `"title"`；
- 不要用 Markdown 链接、代码围栏、Unicode 私用分隔符（历史回复仍兼容后两者）；
- 片段 < 1 MB；不要 `fetch`/XHR/WebSocket；静态资源只允许 CDN 白名单；
- 没有可视化目录时不要输出内联引用，退回普通 HTML 产物。

### 3.2 目录与环境公告

- 输出根：应用数据目录的 `visualizations/`；
- 会话子目录：`<root>/<sha256(workspaceIdentity|workspacePath, sessionId)>`；
- 环境公告里一行：`- Visualization directory for this session: <path>`；
- **不写 system**：system 由 prompt 快照冻结，目录随会话/fork 变化；fork 时写一条
  `# Environment update`，带 `(was <父目录>)`；
- 只有 visualize 插件有效启用且宿主提供输出目录时，才注入目录与
  `### Interactive views` 段；禁用/卸载时整段省略，不发「不可用」替代文案。

### 3.3 指令解析

`projectGenUiReferences(text, completed)`：

- 支持三种写法：
  - `::visualize{"path":"...","title":"...","mode":"wide"}`（新回复标准）；
  - `::visualize{path="..." title="..."}`（历史兼容）；
  - Unicode 私用分隔符包裹的 JSON（历史兼容）；
- 用 `findMarkdownCodeRanges` 排除代码块/行内代码；
- 流式未完成时：未闭合指令前缀保持隐藏，输出 `pending` 状态卡；
- 完成后解析失败：输出 `invalid` 状态卡，不把原文当正文；
- 路径 schema（`genUiPathSchema`）：
  - 绝对路径（`/`、`C:\`、`\\`），无 `..`，无 NUL/CR/LF；
  - 最后一段必须匹配 `^[a-z0-9]+(?:-[a-z0-9]+)*\.html$`；
  - 长度 ≤ 4096；`title` ≤ 250；`mode` 只能是 `wide`；
- HTML 上限 5 MB（`GEN_UI_HTML_MAX_BYTES`）。

### 3.4 渲染

- `GenUiMessageResponse` 把正文拆成 text parts 与 ui parts；每个 ui part 渲染一个
  `GenUiCard`，指令本身从正文消失；
- 内联卡片：
  - 初始高度 240px，跟随内容高度，上限 10,000px；
  - 占满会话正文宽度，不额外限宽；`mode:"wide"` 也是填满正文；
  - 加载/错误/离线/不支持都有状态文案与重试；
  - 悬停显示复制为图片、Tweak、放大；
  - 放大到 Dialog（85vh，`min(1100px, 94vw)`），同一页面实例在 inline/expanded
    锚点之间移动，不重建；
- 内联测高由 guest 负责：`ResizeObserver` + `MutationObserver` + `Range`，
  通过 `ui/notifications/size-changed` 回传；不写 `html.style.height`；
  视口高度等量变化不重复上报，避免 `vh` 无限增高；
- 根滚动条隐藏，滚动交给外层会话；作者组件内部滚动区不受影响。

### 3.5 沙箱

- Electron `WebContentsView` + 自定义 scheme：
  - shell origin `zcode-sandbox://shell-<id>`；
  - plugin origin `zcode-sandbox://plugin-<id>`；
- CSP：`default-src 'none'`；`script-src 'self' 'unsafe-inline' blob: data:`；
  `connect-src 'none'`；`frame-src 'none'`；`object-src 'none'`；
  `form-action 'none'`；`base-uri 'self'`；
- Permissions-Policy：camera/microphone/geolocation/display-capture/payment/usb/
  clipboard-read 默认全拒；
- guest 策略：拒绝所有 popup；导航只允许同 sandbox origin；下载拦截；
  console 转到 main 日志；
- 静态资源白名单：Floating UI、Lucide、D3 等由宿主本地解析，不联网；
- 外链：`ui/open-link`，只允许绝对 `http(s)`，必须真实用户手势；
  `file:`/`javascript:`/`data:`/相对地址/下载都不打开；
- 页面 API：`window.zcode` 只暴露 widget state、follow-up、`openExternal`；
  不暴露 Desktop preload，不放宽导航/新窗口/下载拦截。

### 3.6 主题与状态

- HostContext 下发 `theme`、`styles.variables`、`zcode/genUiStyles`；
- `visualize.css` 把宿主 token 映射成 `--background`/`--foreground`/`--card`/
  `--primary`/`--viz-series-*` 等；`data-theme` 预置在 `<html>`，避免首帧白闪；
- widget state：`modelContent` 进模型，`privateContent` 不进；
  - 单条 ≤ 16 KiB，最多 100 条，上下文 ≤ 64 KiB；
  - 作为 `genUiContext` 输入元数据，不拼进用户正文；
  - 发送时快照，排队输入保留自己的快照；状态变化本身不触发新轮次。

### 3.7 文件摘要与去重

- 完整 `::visualize` 引用按完整路径去重：
  - 不再为同一 HTML 出普通预览卡片；
  - 轮尾文件摘要不统计该 HTML；
  - Windows 分隔符归一化后比较；
- 只对当前轮正文里完整、通过 schema 的引用生效；代码示例/无效/未闭合不生效。

### 3.8 终端与手机

- 终端会话没有内联视图宿主：visualize 插件默认关闭，不注入目录与
  `Interactive views`；
- 手机没有 Gen UI sandbox：继续显示既有 HTML 降级行为，不新增 sandbox/RPC；
- Web 端也没有 Gen UI sandbox；本次不新增。

## 4. CoFellow 差距

| 能力 | 原版 | CoFellow 现状 | 差距 |
| --- | --- | --- | --- |
| HTML 预览卡片 | 有 | 有（`PreviewHTML`） | 点击只开源码 |
| HTML 渲染宿主 | Electron 沙箱 iframe | 无 | 需 mygo WebView |
| `::visualize` 解析 | 三种写法 + 代码区排除 + 完成门槛 | 无 | 需纯数据解析 |
| 会话可视化目录 | 有 | 无 | 需 `VisualizationsDir` |
| 环境公告 | 有 | 无 | 需注入目录 + Interactive views |
| visualize 技能 | 有 | 无（标记不支持） | 需技能/插件 |
| 内联卡片 | 240–10000px、放大、复制、Tweak | 无 | 分阶段 |
| 沙箱 | CSP + 权限 + 导航/弹窗/下载拦截 | 无 | mygo `Untrusted` + ContentRules + CSP |
| 主题投影 | HostContext + visualize.css | 无 | 可选 |
| widget state | 有 | 无 | 可选 |
| 文件摘要去重 | 有 | 无 | Phase 2 |
| 终端 gating | 默认关闭 | 无 | Phase 2 |
| Web/手机 HTML 预览 | 手机降级 | 无 | Phase 3 |

## 5. 对齐方案

### Phase 1：侧栏 HTML 预览（基础，先做）

目标：任何入口打开 `.html` 时默认渲染，可切源码；失败回退源码。

- **先建共享 WebView 宿主**（`internal/ui/webview_host.go`）与
  `PreviewCapabilities{WebViewAvailable bool}`；HTML 预览、SVG 预览、浏览器面板
  共用同一套创建/销毁、安全 handler、主题注入与回退；
- `FileTabData` 增加 `HTMLPreview`/`HTMLSource`（或等价字段）；
- `OpenFileTab` 对 `.html`/`.htm` 默认预览；顶栏加「预览 / 源码」切换；
- `renderFileView` 增加 HTML 分支：
  - 懒创建 `*mygo.WebView`，按 Tab 生命周期保存；切 Tab 只隐藏，关 Tab 才 `Destroy`；
  - `PageOptions{Untrusted: true}` + `ContentRules` 阻断 `^https?://`；
  - `SetPermissionHandler` 全拒；`SetWindowOpenHandler` 拒绝；
  - `OnWillNavigate`：`http(s)` 用户手势走 `mygo.Shell.OpenExternal`，其余阻止；
  - `OnWillDownload` 拒绝；
  - `LoadHTML(content, "file://<dir>/")`，相对资源可加载；
  - `WebViewAvailable()` 为 false、设置关闭或创建失败时回退源码并提示；
- **设置门控**：`WebViewAvailable()` 为 true 时，设置页显示「HTML / 交互视图预览」
  开关（默认开）；为 false 时隐藏开关，HTML 只显示源码；
- 预览卡片、工具产物、Markdown 本地链接自动受益；
- 安全：`Untrusted` 不等于断网，必须 ContentRules；后续可换自定义 scheme
  （`Protocol.Handle` + 根目录限制 + CSP header）。

### Phase 2：`::visualize` 内联（对齐原版）

- `internal/chat/model` 增加纯数据解析：
  - 三种写法、代码区排除、流式未闭合前缀、完成门槛；
  - 路径 schema 对齐原版（绝对路径、小写连字符 `.html`、无 `..`）；
  - 输出 text/ui/pending/invalid parts；
- `config.VisualizationsDir(sessionID)`：
  - `~/.cofellow/artifacts/<sessionID>/visualizations/` 或等价；
  - 环境公告注入 `- Visualization directory for this session: <path>`；
  - 注入 `### Interactive views` 段（仅桌面、WebView 可用且 HTML 预览开启时）；
  - 关闭/不可用时不注入目录与 Interactive views，visualize 技能不出现；
- 桌面内联卡片（已实现）：
  - 卡片默认「展开预览 / 侧栏」；展开后在正文里原地放一个 WebView；
  - 内联 WebView 用 `ScrollToContainer` + 内容几何测高，
    240px 初始 / 10,000px 上限；同一时间只展开一个；
  - 测高 JS 对齐原版 `observeContentSize`：排除 script/style，纯文本用 Range，
    一个根节点用边界+scrollHeight，多个根节点取最下方内容边界；
  - 根滚动条隐藏（`html,body{overflow:hidden}`），滚动交给外层对话；
  - 收起/切会话/进新任务时销毁 WebView，释放约 130MB 的 web 进程；
  - 侧栏预览保留为备选入口（大页面/需要源码切换时）。
- 文件摘要去重：完整引用按完整路径过滤 HTML 卡片与摘要；
- 终端/TUI：不注入 Interactive views，卡片 + 系统浏览器打开；
- 模型引导：每轮注入片段规则、目录、指令格式、内联资源与主题变量要求
  （不单独做插件/技能）。

### Phase 3：Web + 手机

- Web：`<iframe sandbox="allow-scripts" srcdoc>`（不加 `allow-same-origin`）+
  CSP meta + `postMessage` 高度；
- 手机：复用 `react-native-webview`（Mermaid 已有），`source={{html}}`、
  无桥、禁导航/文件访问、CSP meta、高度回传；
- 手机没有 Gen UI sandbox 时保留「桌面端查看」降级。

### Phase 4：可选

- 主题变量投影（`visualize.css` 等价物）；
- `CapturePage` 复制为图片；
- 外链 `Shell.OpenExternal` + 用户手势；
- widget state 回传（`genUiContext` 输入元数据）；
- Tweak 面板。

## 6. 安全模型

- 桌面：`Untrusted: true` + 无 Go 桥 + ContentRules 断网 + CSP meta +
  权限/弹窗/下载/导航 handler；`LoadHTML` 的 `baseURL` 先用 `file://` 目录，
  后续换自定义 scheme 限制根目录；
- Web：`sandbox="allow-scripts"`（不加 `allow-same-origin`）+ CSP meta +
  只回传高度，不暴露父页面；
- 手机：无桥 + CSP meta + 禁导航/文件访问；
- 所有端：HTML 一律当不可信内容；不注入主文档 `dangerouslySetInnerHTML`；
  不绑定 Go 方法；默认不允许网络。

## 7. 验收场景

1. 侧栏打开 `.html`：默认渲染，顶栏可切源码，切回预览页面状态保留。
2. 外链图片/`fetch` 被 ContentRules 阻断；本地 server 收不到请求。
3. `window.mygo.window.*` 调用被拒绝；`window.open` 返回 null。
4. 相对 CSS/SVG 正常加载；`CapturePage` 出图。
5. `WebViewAvailable()` 为 false 时回退源码并提示。
6. `::visualize` 三种写法都能出卡片；代码块里的示例不出卡片；
   流式未闭合显示 pending；无效路径显示 invalid。
7. 完整引用不再出重复 HTML 预览卡片，也不进轮尾文件摘要。
8. 终端会话不注入目录/Interactive views；手机显示降级提示。
9. 真实 CoFellow 窗口（用户重启后）确认透明、圆角、侧栏布局与观感。

## 8. 已拍板（2026-12-19 收尾）

- 交互视图卡片：内联展开（单实例 WebView、内容几何测高、240–10000px）；
  侧栏预览保留为备选入口。
- 可视化目录：`~/.cofellow/artifacts/<sessionID>/visualizations/`。
- 模型侧：每轮注入最小规范，不单独做 visualize 插件/技能。
- SVG 预览：有 WebView 时默认 WebView，否则纯 Go；WebView 可用时纯 Go
  解析失败的 SVG 也允许预览。
- 浏览器：默认 chromedp、面板放右侧 Side Pane、整页截图先不支持、
  `browser_eval` 后续再加；所有 WebView 开关只在
  `mygo.WebViewAvailable()` 为 true 时显示。
- 移动端/Web 端本期不做。

详见 [preview-render-backends-spec.md](preview-render-backends-spec.md) 与
[../kernel/browser-backend-plan.md](../kernel/browser-backend-plan.md)。
