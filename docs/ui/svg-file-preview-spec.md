# Spec：Side Pane SVG 文件预览

> 状态：**已实现**（2026-12-09 复核）；**2026-12-19 已实现可选 WebView 后端**
> （见 [preview-render-backends-spec.md](preview-render-backends-spec.md)）
> ｜关联：[ui-reference/05-side-pane.md](ui-reference/05-side-pane.md)
>
> 落地代码：`internal/ui/side_pane_svg.go`（预览/源码切换、聊天正文里的 svg 代码块卡片）、
> `internal/ui/svg_animation.go` + `svg_animated_view.go`（纯 Go 采样的 SMIL / CSS 关键帧动画）。
> 验证：`internal/ui/side_pane_svg_test.go`、`internal/ui/svg_animation_test.go`。
>
> 对照参考（不在本仓库，属原 ZCode TypeScript 实现）：ZCode 仓库的 `docs/ui/preview-pane.md`。

## 1. 背景

Web 版 Preview Pane 对 `.svg` 文件默认展示矢量图，并允许在「预览 / 源码」之间切换。
Go 桌面版改造前把所有文件统一交给 `code.Highlighter`，因此 `.svg` 只能看到 XML 文本；
会话正文的 ` ```svg ` 代码块也缺少矢量预览。

工具卡打开文件时还可能把 `read` 的带行号输出作为正文传入；该文本不是合法 SVG，
不能直接交给解析器。

## 2. 目标

1. 在 Side Pane 的文件 Tab 中，`.svg` 文件默认渲染为矢量图。
2. 顶栏提供「预览 / 源码」切换，源码继续使用现有语法高亮。
3. SVG 解析失败时回退到源码，并显示失败说明，不阻塞文件查看。
4. 工具卡打开 `.svg` 时优先使用磁盘原文，避免行号或摘要破坏解析。
5. 同一文件的 Tab 复用现有 `file:{path}` 去重规则，不新增第二套标签键。
6. 会话正文的 ` ```svg ` 代码块在闭合后渲染为矢量图卡片，支持复制源码；
   流式期间保持源码，解析失败回退默认代码块。
7. 含 SMIL 或 CSS `@keyframes` 的 SVG 在预览中播放动画。默认使用纯 Go
   采样器，不引入 WebView 或 JavaScript 运行时；系统有 WebView 时可选
   WebView 后端（设置开关，默认 WebView），见
   [preview-render-backends-spec.md](preview-render-backends-spec.md)。

## 3. 非目标

- 不实现 PNG/JPEG/WebP 等位图预览；本文件只处理 SVG。
- 不实现缩放、平移、下载、复制为图片。
- 不监听磁盘文件变化；用户重新打开文件时才刷新内容。
- 聊天代码块不提供全屏/下载/源码切换，仅保留预览与复制源码。
- 不把 Markdown 正文里的 `<svg>` 自动转成图片。
- 不实现 `animateMotion`、路径 `d` 形变、滤镜动画、脚本或事件驱动动画；
  这些文档保持首帧，仍可正常静态预览。

## 4. 状态与所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| 文件正文 `Content` | `FileTabData` | 打开文件时的规范文本；有磁盘原文时使用原文 |
| 行数 `LineCount` | `FileTabData` | 由最终采用的正文派生 |
| 解析结果 `SVG` | `FileTabData` | 成功解析的 `*ui.SVG`；nil 表示不能用预览 |
| 解析错误 `SVGError` | `FileTabData` | 供源码模式显示失败原因 |
| 视图模式 `SVGSource` | `FileTabData` | false 预览、true 源码；按 Tab 保存 |

`ChatApp` 只负责打开/复用 Tab；渲染层不重新读取磁盘，也不缓存第二份文件正文。

## 5. 接口

```go
type FileTabData struct {
    Path      string
    Content   string
    LineCount int
    SVG       *ui.SVG
    SVGError  string
    SVGSource bool
}

func (app *ChatApp) OpenFileTab(path, content string)
func (app *ChatApp) renderSVGFileView(c *ui.Context, data *FileTabData)
func (app *ChatApp) svgCodeBlock(c *ui.Context, b *mmd.CodeBlockView)
```

解析结果按「路径 + 正文摘要」进入有界 LRU 缓存；同一文件重复重绘不重复解析，
文件内容变化后使用新摘要重新解析。

## 6. 行为规则

### 6.1 打开与内容优先级

1. 只有扩展名为 `.svg`（大小写不敏感）的文件进入 SVG 分支。
2. 有工作区时，相对路径按工作区根解析；读取失败再尝试调用方路径。
3. 磁盘原文读取成功时覆盖调用方 `content`；`read` 工具的行号、分页摘要不会进入解析器。
4. 磁盘原文读取失败时，才使用调用方传入的内容。
5. 正文为空时保留现有「文件内容为空」提示，并视为解析失败。

### 6.2 预览

- 默认模式为预览，前提是解析成功。
- 预览区使用当前主题背景，四周 24px 留白。
- 图像按容器等比 `Contain`：小图放大、大图缩小，不裁切、不拉伸。
- 主题切换时由 MyGo SVG 引擎重新着色；`currentColor` 与
  `prefers-color-scheme` 跟随当前主题。
- MyGo 原生解析 SVG，不执行脚本，也不加载外部图片，避免把 HTML/XML 注入视图。

### 6.3 源码与降级

- 顶栏有「预览 / 源码」切换；切换只改当前 Tab 的 `SVGSource`。
- 解析失败时强制显示源码，并显示「SVG 解析失败，已回退为源码：...」。
- 解析失败的 Tab 不显示无效的预览切换项，避免出现点不开的假按钮。
- 源码模式保留行号、横向滚动与既有代码字号设置。

### 6.5 动画

- 动画由纯 Go 采样器 `svg_animation.go` 完成：解析 SMIL / CSS `@keyframes`，
  按当前帧时刻在内存 DOM 副本上改写属性，再交给 MyGo 原生 SVG 引擎。
- SMIL 支持 `animate`、`animateTransform`、`animateColor`、`set`；
  `begin`、`dur`、`repeatCount`、`fill` 与 `values`/`from`/`to`/`by` 按 SVG 语义求值。
- CSS 支持 `animation` / `animation-*` 与 `from`/`to`/百分比关键帧；
  插值属性包括 `transform`、`opacity`、`fill`、`stroke`、`stroke-width` 与数值。
- 无限动画按 60fps 上限请求重绘；有限动画播完后停在末帧并停止请求帧。
- 系统开启「减少动态效果」（`ReduceMotion`）时停在首帧。
- 动画采样失败时回退到打开文件时的静态解析结果，不影响预览可用性。
- 不支持的动画类型保持静态首帧；不执行脚本，也不加载外部资源。

### 6.6 聊天代码块

- 只有 fence 语言为 `svg` 的代码块进入该分支；正文里恰好含 `<svg>` 的普通文本不自动识别。
- `b.Open`（流式未闭合）时继续显示默认代码块，避免半截 XML 反复解析与闪烁。
- 闭合后解析成功：卡片标题「SVG 矢量图」、复制源码按钮、按原始尺寸展示；
  超出聊天列宽时等比缩到列宽，最大高度 480px。
- 解析失败：回退 `DefaultCodeBlock`，原文可见，不显示空图卡片。

### 6.4 事件顺序

```text
工具卡 / 文件入口
  → OpenFileTab(path, maybeToolOutput)
    → 解析工作区路径
    → .svg ? 读磁盘原文 : 保留 content
    → ParseSVG(path + content hash)
       ├─ 成功：SVG != nil, SVGSource = false
       └─ 失败：SVG = nil, SVGError = err, SVGSource = true
    → OpenSidePaneTab(file:{path})（已有则替换 Data 并激活）

用户点击「源码」
  → FileTabData.SVGSource = true
  → 下一帧渲染 Code.Highlighter，不重新解析
```

## 7. 验收场景

1. 打开合法 `.svg`：默认出现预览与「预览 / 源码」切换，中心像素呈现 SVG 填充色。
2. 点击「源码」：预览图像消失，出现 `<svg ...>` 源码；再点「预览」恢复。
3. 打开坏 `.svg`：不崩溃，源码可见，并显示解析失败提示。
4. 用带行号的 `read` 输出打开同一路径：仍以磁盘原文解析成功。
5. 同一路径重复打开：Tab 不重复，激活旧 Tab，并替换为最新内容。
6. 普通文本/代码文件行为不变：仍显示语言标签、行数与高亮源码。
7. 会话正文 ` ```svg `：闭合后显示矢量图卡片；流式期间与坏 XML 均保留源码。
8. 动画 SVG：推进时间后预览像素与聊天卡片像素均发生变化；静态 SVG 不持续请求帧。

## 8. 验证

```bash
cd apps/zcode-go
go test ./internal/ui/ -run 'TestSidePaneSVG|TestMarkdownSVG|TestSVGAnimation|TestSVGAnimated|TestDetectCodeLanguage|TestSidePaneFileViewWithLanguageHighlight' -count=1
go build ./internal/ui/... ./cmd/...
```

## 9. 可选 WebView 后端（2026-12-19 已实现）

- 条件：`mygo.WebViewAvailable()` 为 true 且设置 `preview.svgBackend=webview`；
- 默认：有 WebView 时默认 WebView，没有时纯 Go；
- 设置开关只在 WebView 可用时显示；
- 加载：`LoadHTML` 包装文档，内联 SVG 原文；CSP `script-src 'none'`、
  `img-src data:`、`connect-src 'none'`，`ContentRules` 断网；
- 主题：包装文档注入 App 主题的 `color-scheme` 与 `--background`/`--foreground`
  等变量，`currentColor` 跟随主题；
- 动画：SMIL/CSS 动画由 WebView 引擎播放；脚本被 CSP 禁止；
- 覆盖：WebView 可用时，纯 Go 解析失败的 SVG 也允许预览；
- 回退：WebView 创建/加载失败 → 纯 Go 预览（若 `data.SVG != nil`）→ 源码；
- 聊天 ` ```svg ` 代码块本期仍用纯 Go（每块一个 WebView 太重）。

详见 [preview-render-backends-spec.md](preview-render-backends-spec.md) §5。
