# 会话正文 LaTeX 公式渲染规范（untie + MyGo 适配）

> 日期：2026-11-19 ｜ 范围：`apps/zcode-go`（单机版 GUI） ｜ 状态：**P0 + P1 已完成**（P2 待做）
>
> 关联文档：[message-stream-rendering-spec.md](message-stream-rendering-spec.md)（消息呈现线）、
> [03-conversation.md](ui-reference/03-conversation.md)、[PROGRESS.md](../status/PROGRESS.md)

> **实现位置（2026-12 复核）**：公式排版的落地代码在 `internal/chat/view/math.go`
> （接入纯 Go TeX 排版器 `untie`）与 `internal/chat/view/mathguard.go`（单美元消毒）；
> 本文中后段「新建 `internal/ui/markdown_math*.go`」是当时的实施计划，最终按上述位置实现，
> `internal/typst` 未采用。选型对比与消毒判据仍然有效。
>
> 本文的结论全部来自 2026-11-19 的真实编译与渲染探针（临时工程，已清理，未改动仓库），
> 不是文档推测。每条关键结论后面标了验证方式。

---

## 0. 摘要

**现状**：会话正文的 Markdown 只装了主题与 `WrapCode`，没有装数学回调，
所以公式以原始 TeX 显示（实测见 §1）。Web/Desktop 端有完整 KaTeX 链路，
仅 Go 客户端缺失。

**方案**：引入 [`caelyreth/untie`](https://github.com/caelyreth/untie)（纯 Go TeX/Typst 排版器，
MIT OR Apache-2.0）及其 `contrib/mygo` 适配器，把公式渲染成 MyGo 原生元素。
字体用 `//go:embed` 打进二进制，不依赖系统字体。

**改动的形状**：所有接线落在 `internal/ui/markdown_render.go` 一个文件里，
**不碰** `conversation.go`、`chat.go` 的渲染结构，因此与并行的「消息呈现线」
（[message-stream-rendering-spec.md](message-stream-rendering-spec.md)）车道不重叠。
对那份文档的补充与修正见 §7。

---

## 1. 现状与证据

### 1.1 实测：公式现在显示成什么

用 `ui.NewTesterWith(app.View, …)` 渲染三条消息（`$E=mc^2$`、`\(a+b\)`、`$$…$$`），
从 `tt.Texts()` 取样：

| 输入 | 实际显示 |
| --- | --- |
| `$E=mc^2$` | `$E=mc^2$`（连 `$` 都保留） |
| `\(a+b\)` | `a+b`（分隔符被吞，退化成普通文本） |
| `$$\int_0^1 x^2 dx$$` | `\int_0^1 x^2 dx`（等宽灰色 + 横向滚动） |

### 1.2 原因链

1. [markdown_render.go](../../internal/ui/markdown_render.go) 的
   `markdownOptions` 只设了 `Theme` 与 `WrapCode`。
2. MyGo 的解析器本来认得数学：`parser.Default` 已含 `ExtMath`
   （`mygo/ui/markdown/parser/document.go:51`），但**渲染层回调为 nil 时直接吐 TeX**：
   - 块级：`mygo/ui/markdown/view.go:500` 的 `ScrollHorizontal` + 等宽灰字
   - 行内：`mygo/ui/markdown/spans.go:381` 退化为 muted code 文本
3. 单美元 `$…$` 需要 `ExtDollarMath`，`Default` 不含，所以 `$E=mc^2$` 连 `$` 都留着。
4. MyGo 只提供 `Options.Math` / `Options.InlineMath` 两个**钩子**，
   全仓库（含 `lobe-mygo`）没有任何 TeX 排版实现，唯一实现在 `math_test.go` 的假 recorder。

### 1.3 对照 Web/Desktop

`packages/ui` 依赖 `katex@^0.16.45` + `@streamdown/math`，
`message.tsx:415` 显式开了 `singleDollarTextMath: true`，
E2E 直接断言 `.katex` / `.katex-display` 节点数。Go 版要与它对齐。

---

## 2. 选型与实测结果

### 2.1 为什么是 untie

| 维度 | 结论 | 证据 |
| --- | --- | --- |
| 纯 Go | `CGO_ENABLED=0` 编译通过，无浏览器/DOM/GPU/系统字体 | 探针 `CGO_ENABLED=0 go build ./...` |
| MyGo 绑定 | 官方子模块 `contrib/mygo`，包名 `untiemygo`，提供 `InlineMath` / `Math` / `BindMarkdown` / `DisplayMathWidth` | 模块 cache 内 `contrib/mygo@v0.5.0` |
| 与 mygo v0.10.0 兼容 | 适配器 go.mod 写 v0.7.4，实际用本地 replace 指向 v0.10.0 **编译与渲染全部通过** | 探针工程实测 |
| 版本身份 | `v0.5.0` 为当前最新（`go list -m -versions`） | — |
| 许可 | `MIT OR Apache-2.0`，字体需宿主自行承担许可 | `README.md` / `docs/fonts.md` |

### 2.2 性能实测（AMD Ryzen 7 8745HS，Linux）

| 项 | 结果 | 说明 |
| --- | --- | --- |
| `InlineMath` 缓存命中 | **145 ns/op**，2 allocs | 同一公式重复帧几乎零成本 |
| 未命中（新公式） | **34 µs/op**，174 allocs | 公式多、折叠区全建时会累积 |
| 字体读取 + `LoadFontSet` | **16.5 ms**（Noto）/ 19.5 ms（DejaVu） | 必须启动加载一次，不能每帧 |
| `untie.NewRenderer`（字体已在内存） | **12 µs** | 允许按字号变化重建 |
| 并发渲染 | `-race` 通过（32 并发同公式） | 渲染器可跨协程共享 |

> 结论：字体只在启动加载一次；渲染器按「正文字号」记忆重建（12 µs 可接受），
> 缓存条目 128 足够。

### 2.3 体积实测（真实 app 二进制，含 cmd/app 全部依赖）

**2026-11-19 实施后复测（修正原估计）**：原文档估计「合计 +1.42 MB（+4.11%）」**严重偏低**。
按 `git archive HEAD` 取基线、同机同 Go 版本（`go1.27.4-X:nodwarf5`）对比实测：

| 项 | 剥离后（`-s -w`） |
| --- | --- |
| 基线 `app` | 21.85 MB |
| 接入 untie 后 | 28.59 MB |
| **增量** | **+6.73 MB（+30.8%）** |

未剥离二进制的 section 级分解（`size -A` 对比，可解释约 +5.4 MB）：

| section | 增量 | 成因 |
| --- | --- | --- |
| `.text` | +2.42 MB | untie 排版/解析代码（含 Typst 方言与 MathML writer） |
| `.gopclntab` | +1.48 MB | 随代码量线性增长，不是数据 |
| `.go.type` | +0.42 MB | 类型元数据 |
| `.rodata` | +0.18 MB | 符号表数据（`mathdata.texSymbols` 等） |
| 字体 embed | +0.94 MB | `assets.MathFontTTF`（968 KB） |

依赖副作用（已验证 `go build ./...` 通过）：
`golang.org/x/image 0.46.0 → 0.47.0`、`golang.org/x/sys 0.48.0 → 0.49.0`、
新增 `github.com/go-typeset/bidi v0.3.1`。`go-text/typesetting` 保持 `v0.3.5`
（但 untie 实际使用了它的 harfbuzz 排版路径，符号量从 0.04 MB 涨到 0.96 MB）。

> **结论**：体积代价是原估计的 4.7 倍。若这个增量不可接受，可考虑的收敛方向：
> 只用 `contrib/mygo` 而不引入 Typst 方言（`Dialect: untie.TeX` 已如此，但包级
> `internal/typst` 仍会被链接）、或换更精简的排版实现。当前**已接受**该代价。

---

## 3. 字体：内嵌，不依赖系统

**是的，发行版必须内嵌字体。** 三个理由：

1. **跨平台确定性**：Untie 不做系统字体发现（`docs/fonts.md`：*"does not discover fonts"*）。
   Linux/Windows/macOS 各自的数学字体不同，不内嵌就无法保证观感一致。
   Untie 输出「确定」的前提正是宿主提供字节。
2. **体积可控**：数学字体 1 MB 以内，用 `//go:embed` 打进二进制，
   不新增运行时文件依赖（本项目已有 `assets/assets.go` 的 embed 先例）。
3. **许可可追溯**：字形需要随附 OFL 1.1 声明，内嵌时放进仓库 `LICENSES/` 更清晰。

### 3.1 字体决策

| 字体 | 体积 | 状态 | 建议 |
| --- | --- | --- | --- |
| **NotoSansMath** | 968 KB | 系统已有，实测渲染正常 | **P0 默认**（零下载风险） |
| NewCMMath（Book） | 约 1 MB | 需外网下载 | P2 观感升级：更接近 KaTeX/LaTeX 默认衬线 |
| DejaVuMathTeXGyre | 564 KB | 系统已有，实测可用 | 备选（字形偏窄） |

Untie 官方推荐 `NewCMMath-Book.otf`；本方案先用 NotoSansMath 落地，
换字体只需替换 `assets/fonts/` 下的一个文件 + 一行路径，不影响任何代码结构。

**注意**：`untie` 的 `testdata/upstream/fonts/*` 是**测试数据、不随库链接**，
不能拿来当发行字体（`ATTRIBUTION.md` 明确声明）。

### 3.2 嵌入位置

```
apps/zcode-go/assets/fonts/NotoSansMath-Regular.ttf   ← 新增（968 KB）
apps/zcode-go/assets/assets.go                       ← 加 //go:embed fonts/*.ttf
apps/zcode-go/LICENSES/NotoSansMath-OFL-1.1.txt      ← 新增（OFL 1.1 声明）
```

Noto 字体为 **SIL OFL 1.1**，允许嵌入与再分发，要求保留版权与许可声明，
且**不得单独售卖字体文件**。仓库内附一份文本即可满足。

### 3.3 中文字形（重要限制）

公式里出现中文（`\text{中文说明}`）时，数学字体没有 CJK 字形，
实测会画**红色空框占位**：

| 配置 | `\text{中文说明}` | `a + \text{其中} b` |
| --- | --- | --- |
| 仅数学字体 | diags=4（全 missing glyph） | diags=2 |
| 加 CJK fallback | **diags=0，正常显示** | diags=0 |

但 CJK 字体无法内嵌（SourceHanSansCN 8.1 MB、NotoSansCJK TTC 18 MB），
**P0 不接 fallback**，理由是：

- 数学公式里出现长中文本身少见；模型通常把中文说明放在正文而不是 `\text{}`。
- 宁可显示占位框，也不为这一条把安装包撑大 8–18 MB。

**P2 可选**：运行时按平台读系统 CJK 字体作为 `Fallbacks`
（Linux: fontconfig 路径列表；Windows: `C:\Windows\Fonts\msyh.ttc`；
macOS: `/System/Library/Fonts/PingFang.ttc`），失败即跳过。
这是纯 Go 的 `os.DirFS` + `fontsource.ReadFace`，不需要 cgo。

---

## 4. 集成设计

### 4.1 唯一接线点

所有改动集中在 `internal/ui/markdown_render.go`：

```go
// markdownOptions 增加数学回调；宽度从现有 conversationWidth 取，不新增参数。
func (app *ChatApp) markdownOptions(c *ui.Context) *mmd.Options {
	// …既有 Theme / WrapCode 保持不变…
	return &mmd.Options{
		Theme:    th,
		WrapCode: false,

		// 必须显式赋值：MyGo 约定 Extensions==0 才代表 Default，
		// 而任何 |= 操作都会得到非零值并把表格/脚注/提醒块一起关掉（见 §5.1）。
		Extensions: parser.Default | parser.ExtDollarMath,

		InlineMath: app.mathInlineMath,        // 字号由所在文本决定
		Math:       app.mathDisplayMath,       // 宽度由消息列决定
	}
}
```

对应的调用点 `conversation.go:272` 与 `settings_appearance.go:213`
**一行都不用改**——它们已经调用 `app.markdownOptions(c)` / `app.renderMarkdown`。

### 4.2 渲染器生命周期（字号跟随外观设置）

`untiemygo.New` 的 `BaseSize` / `DisplaySize` 在构造时固定，而外观设置
（`app.chatFontSize()`）可变。实测 `NewRenderer` 只要 12 µs，
因此按字号记忆重建：

```go
// mathRendererFor 返回与正文字号匹配的适配器；字号变化才重建（12 µs）。
// 返回值可跨协程共享（-race 验证通过）。
func (app *ChatApp) mathRendererFor(bodySize float32) *untiemygo.Renderer
```

- `BaseSize = bodySize`，`DisplaySize = bodySize * 1.5`
- `CacheEntries = 128`
- `Draw: untiemygo.DrawOptions{Padding: 4, Align: render.AlignStart}`（见 §4.3）
- 字体字节只在包初始化时 `LoadFontSet` 一次（16.5 ms），复用 `*untie.FontSet`

`InlineMath` 由 MyGo 传入上下文文本字号，天然跟随；只有块级需要用重建来跟随。

### 4.3 块级公式：宽度感知，不整体缩小

`BindMarkdown` 装的是 `DisplayMath`，行为是**整体等比缩小**。实测长公式在 360px 列里
会被压成难以辨认的一行：

| 方式 | 360px 列下的表现 |
| --- | --- |
| `BindMarkdown`（`DisplayMath`） | 公式整体缩到约 6 px 高，不可读 |
| `DisplayMathWidth`（按宽度换行） | 自动折成 3 行，字号正常 |

折行后的对齐方式实测对比（640px 列，同一个长公式）：

| `DrawOptions.Align` | 实际观感 |
| --- | --- |
| `render.AlignCenter` | 每行居中，行宽参差时视觉上断裂 |
| **`render.AlignStart`** | **左对齐，续行与首行同一左边界，可读性明显更好** |

→ **块级公式统一用 `AlignStart`**（与 Web 端 KaTeX 的默认 `text-align: left` 一致）。
注意 `Math` 回调若同时用于 `DisplayMathWidth` 路径，两个 `Align` 要一致，
否则测量与绘制会错位。

因此**不用 `BindMarkdown`**，自己写 `Math` 回调走宽度感知路径：

```go
func (app *ChatApp) mathDisplayMath(c *ui.Context, src string) {
	body := app.chatFontSize()
	r := app.mathRendererFor(body)
	w := app.conversationWidth(c)   // chat.go:755，已扣侧栏与右侧面板
	pad := float32(4)
	style := untie.Style{Size: body * 1.5, MaxWidth: w - 2*pad, Align: render.AlignStart}
	res, err := r.Render(context.Background(), src, untie.Display, style)
	if err != nil || res == nil || res.Box == nil {
		// 失败降级：可选中的源文本（与原版 KaTeX 报错一致：不隐藏输入）
		ui.Text(c, src).FontSize(body).TextColor(c.Theme().Danger)
		return
	}
	h := res.Box.Bounds().Height + 2*pad
	draw := untiemygo.DrawOptions{
		Padding: pad, Align: render.AlignStart, Scale: untiemygo.ScaleNatural,
	}
	ui.Box(c).Width(w).Height(h).Role(ui.RoleImage).
		Label(src).Value(src).   // 无障碍：标签用语义化 Alt 更佳，见 §4.5
		Draw(func(p *ui.Painter, rect ui.Rect) {
			_ = untiemygo.DrawBox(p, res.Box, rect, draw)
		})
}
```

> **注意 `Draw.Scale` 有两个不同用途**（实测易混）：
> - `fontsource`/`untiemygo` 里的 `Draw.Scale` 是 `DrawOptions` 字段，默认 `ScaleFit`；
> - `render.Transform.Scale` 是绘制变换，`DisplayMathWidth` 内部才设 `ScaleNatural`。
>
> 走自写 `Math` 回调时，必须自己把 `DrawOptions.Scale` 设为 `ScaleNatural`，
> 否则换行后的多行框会被二次整体缩放，宽度感知就失去意义。

### 4.4 行内公式

```go
func (app *ChatApp) mathInlineMath(tex string, size float32) (mmd.InlineObject, bool) {
	return app.mathRendererFor(app.chatFontSize()).InlineMath(tex, size)
}
```

适配器返回的 `InlineObject` 已包含基线相对 `Width/Height/Depth`，
直接满足 MyGo 的 `Options.InlineMath` 契约（实测基线对齐正确）。

### 4.5 颜色与主题

适配器默认通过 `ThemePaintResolver` 取 `painter.Theme()`，
映射为 `RoleError→Danger`、`RolePlaceholder→TextMuted`、其它 `→Text`。
实测明暗两套主题都正确（浅色黑字、深色白字），**不需要额外传色**。

若要与 Lobe 令牌精确一致（例如正文用 `tk.Text` 而非 ui.Theme.Text），
可传自己的 `PaintResolver`；P0 先用默认，视觉差异可忽略。

无障碍：适配器已生成语义化 `Alt.Speech`（实测 `integral from 0 to 1 x squared …`）。
如需中文朗读可传 `LocalizeLabel`；P0 沿用英文标签。

### 4.6 流式与 Reveal

- **块级**：`markdown.Stream` 每帧重新解析，公式未闭合时 Untie 走恢复路径
  （实测 `\sum_{k=1` 渲染出部分符号、`\frac{a}{` 渲染出上分子+分数线，不崩）。
- **行内**：`InlineMath` 对残缺 TeX 同样返回可绘制对象（实测 `\frac{a}{` ok=true）。
- **风险**：Reveal 按词逐字揭示，可能让 `$$…$$` 在中途被截断而闪出占位框。
  P0 先按现状接入，在 §6 用快照逐帧验证；若可见闪烁，把 `Reveal.Unit`
  对「含块级公式的消息」改为 `AtOnce`（局部策略，不动全局默认）。

---

## 5. 必须避开的四个坑

### 5.1 `Extensions` 零值语义 —— 会静默关掉整张表格

MyGo 约定 `Options.Extensions == 0` 表示 `Default`（`view.go:306-310`）；
`BindMarkdown` 内部是 `options.Extensions |= ExtMath | ExtDollarMath`。实测：

| 调用方式 | 最终 Extensions | 表格 | 任务列表 | 脚注 | 提醒块 |
| --- | --- | --- | --- | --- | --- |
| 空 Options + `BindMarkdown` | **96** | ❌ | ❌ | ❌ | ❌ |
| `Extensions = parser.Default` + `BindMarkdown` | 1023 | ✅ | ✅ | ✅ | ✅ |

**结论**：永远先显式赋 `parser.Default`（本方案直接不用 `BindMarkdown`，见 §4.1）。

### 5.2 单美元公式误判 —— 编程助手的真实痛点

`ExtDollarMath` 有一条宽松启发式（`inline.go:598`：`$` 后是空格或数字才算货币）。
实测误判：

| 正文 | 解析结果 |
| --- | --- |
| `export PATH=$PATH:$HOME/bin` | **公式 `PATH:`** ⚠️ |
| `$PATH:$HOME/bin` | **公式 `PATH:`** ⚠️ |
| `路径 $x/y$ 不是数学` | 公式 `x/y` |
| `awk '{print $1, $2}'` | 安全（`$` 后是数字） |
| 代码块 / 行内代码内 | 安全（不解析） |

Web 端早就踩过这个坑，`packages/ui/src/components/ai-elements/message.tsx:574-640`
有完整消毒：`isLikelySingleDollarMath`（要求内容是「紧凑无空白 + 含 TeX 命令/数学符号/单个标识符」）
+ 把不像公式的 `$` 前置转义为 `\$`。实测 MyGo 侧 `\$` 能正确还原成字面 `$`：

```
输入：路径 \$PATH:\$HOME/bin  →  文本："路径 $PATH:$HOME/bin"，无公式
```

**方案**：把 Web 的消毒逻辑移植成 Go 纯函数（新文件 `internal/ui/markdown_math_guard.go`），
在 `renderMarkdown` 交给解析器**之前**处理；只在含 `$` 的段落做，代码块/行内代码跳过。
移植时保留 Web 的三条判据（`texCommandPattern`、`likelyMathSyntaxPattern`、
`simpleMathIdentifierPattern`）与紧凑货币区间规则，行数约 80。

> 不做这一步，`$PATH` 类文本会在编程对话里随机变成红色公式。

### 5.3 块级公式必须给自己设宽度

`Math` 回调拿到的是 `uelement` 上下文，没有「剩余宽度」查询 API。
若按自然宽度绘制，长公式会撑破消息列（`conversation.go` 的定宽 Column 会裁切）。
用 `app.conversationWidth(c)`（`chat.go:755`）取值，
它是纯函数 `conversationContentWidthOf` 的封装，与消息列完全同源。

### 5.4 `MdOptions` 是死字段（顺带清理）

`chat.go:429` 写了 `app.MdOptions.Reveal = &markdown.Reveal{Unit: markdown.ByWord}`，
但 `markdownOptions()` 返回的是**新构造**的 `&mmd.Options{}`，从未读 `MdOptions`。
全仓库 `MdOptions` 只有这两处（1 写 + 0 读）。

真实行为：`WrapCode=false` 且 `Reveal=nil` → 走 `DefaultReveal{}`，其 `Unit` 默认也是
`ByWord`，所以**结果巧合一致**，但这是死代码。

本次改动顺手二选一（建议前者，改动更小且能真正控制 Reveal）：
- 在 `markdownOptions` 里返回 `Reveal: &mmd.Reveal{Unit: mmd.ByWord}` 并删除 `MdOptions` 字段；或
- 保留字段，把 `markdownOptions` 改成从 `app.MdOptions` 复制主题之外的配置。

---

## 6. 分阶段实施

### P0 — 接线可跑（约 1 天）

1. `go get github.com/caelyreth/untie@v0.5.0 github.com/caelyreth/untie/contrib/mygo@v0.5.0`
   （会顺带升级 `x/image`/`x/sys`，已在克隆工程验证 `go build ./...` 通过）
2. 放置字体与许可：`assets/fonts/NotoSansMath-Regular.ttf`、`LICENSES/`
3. `assets/assets.go` 加 `//go:embed fonts/NotoSansMath-Regular.ttf`
4. 新文件 `internal/ui/markdown_math.go`：
   - `initMathFont()`（`sync.Once` 加载）
   - `mathRendererFor(bodySize)`（记忆重建 + 全局 mutex）
   - `mathDisplayMath` / `mathInlineMath`（§4.3 / §4.4）
5. 改 `markdown_render.go` 的 `markdownOptions`：加 `Extensions` 与两个回调
6. 新增测试 `internal/ui/markdown_math_test.go`：
   - 行内 `$x^2$`、块级 `$$\int…$$`、`\(…\)` 均不残留分隔符
   - 表格 / 任务列表 / 提醒块与公式共存（防 §5.1 回归）
   - 字号从 14 改到 22 后，块级公式实际尺寸随之变化（防“字号不跟随”）
   - 尖括号/转义等边界不 panic

**验收**：真实对话里发一条带行内与块级公式的消息，截图确认排版正确且明暗都跟色。

### P1 — 美元消毒（约半天，可与 P0 同批）

1. 新文件 `internal/ui/markdown_math_guard.go`：移植 Web 的
   `isLikelySingleDollarMath` + `normalizeSingleDollarMath`（含代码围栏/行内代码跳过）
2. 单测覆盖 §5.2 表格里全部用例，尤其 `export PATH=$PATH:$HOME/bin` **必须保持文本**
3. 在 `renderMarkdown` 的入口调用（当前 DOM 只有这一个正文渲染入口，
   `conversation.go:272` 与 `settings_appearance.go:213` 分别经由
   `renderMarkdown` 与 `markdownOptions` 到达，无需另加钩子）

**验收**：在编程对话里贴一段 shell 脚本，`$PATH`/`$HOME`/`$?` 全部原样显示。

### P2 — 可选增强

- 系统 CJK 字体作为运行时 fallback（§3.3）
- 换成 NewCMMath 提升观感
- `Clipboard: untiemygo.ClipboardOptions{Enabled: true}` 让公式右键可「复制 TeX 源码」
- 超长公式的 `StreamingMath` 过渡动画（单机版非必需）

---

## 7. 与 message-stream-rendering-spec.md 的关系

### 7.1 车道不冲突

| 文件 | 本文动作 | 消息呈现线动作 | 冲突 |
| --- | --- | --- | --- |
| `ui/markdown_render.go` | 全部接线 | 无 | 无 |
| `ui/markdown_math.go`（新） | 全部 | 无 | 无 |
| `ui/markdown_math_guard.go`（新） | 全部 | 无 | 无 |
| `ui/conversation.go` | **不改** | 单处渲染接缝（~6 行） | 无 |
| `ui/chat.go` | 仅 `MdOptions` 一个字段（可选） | 字段 + 3 个 append + 1 处赋值 | 极小，见 §7.3 |
| `ui/tool_events.go` | 不改 | 无 | 无 |

两个改动可以**同时开工**，唯一需要协调的是 `chat.go`（它本身已被列为热文件）。

### 7.2 对该文档的六条修正建议

1. **§0/§2 折叠区「默认收起」需要升级为「收起时不构建」**
   现有 `reasoningCard` 只在 `m.ReasoningOpen` 为真时才建正文元素（`conversation.go:605`），
   这是好模式。折叠区加入公式后，若仍每帧构建全部历史元素，
   未命中的公式布局是 **34 µs/条**，一屏十几条就是一帧几百 µs。
   建议在 §3.3 明确写成不变式：**折叠区收起时不得调用 `renderMarkdown`**。

2. **§3.3 的 `visible` / `following` 划分需要补一条不变式**
   原文按「最后一个 text part」切分，逻辑本身是对的（§3.2 规定
   「末尾是同类就追加」，所以连续正文会合并成一个 part，
   `Parts[idx+1:]` 只可能含 tool part）。但原文没有说明这一点，
   后续实现者很容易把相邻正文拆成多个 text part，届时 `following`
   里就会出现正文，折叠边界随之错乱。
   建议补一句：**`visible = Parts[idx]`，`following = Parts[idx+1:]`，
   且后者按不变式只能含非 text part**；若将来允许连续 text part，
   必须改为 `visible = Parts[idx:]`。
   另需注意：公式通常落在最后这段正文里，因此 `visible` 必须支持完整 Markdown
   （含数学），不能退化成纯文本行。

3. **§3.2 需要补一条「按 part 渲染」的 `done` 判定**
   parts 落地后正文不再是一个 `m.Text`，而是多个独立 Markdown 视图。
   每个 text part 调用 `renderMarkdown` 时 `done` 必须满足：
   **仅当轮次已结束（`m.Done`）或该 part 不是最后一个 text part 时为 true**。
   否则历史段会跟着最后一帧一起走 Reveal，出现「旧内容重新淡入」。

4. **§5 P1 第 3 步的测试清单漏了一条**
   原文只测 `思考→工具→文本→工具→文本` 的 part 顺序。
   parts 还会影响 Reveal 状态：每个 Markdown 视图的状态由
   `ui.Local(root, stateKey{}, …)` 按元素身份挂载（`mygo/ui/markdown/view.go:304`）。
   切走会话再切回时元素会重建，Reveal 状态归零。
   **建议补用例**：历史消息（`done=true`）切回时不得重新淡入。

5. **§1.1 的污染现象与本文改动的关系要说清楚**
   首屏那串 `["user-language-chinese.md", …]` 是内部 LLM 的 JSON 输出，
   走的是父轮正文通道。P0 fail-closed 落地后该文本不再进正文，
   风险自然消失；**但在 P0 落地前，正文里任何含 `$`、`\`、`_`、`^` 的
   JSON 片段都会被本文的数学解析吞掉一部分**，让现象看起来更严重。
   → **建议呈现线 P0 先于或同时于本文 P0 落地**；若必须单独立项，
   本文 P0 上线前先在真实长轮次里确认首屏无此类文本。

6. **§8 非目标缺一条**
   原文说「不改造会话持久化格式」。本文同样不改 `ModelMessage`：
   公式是渲染层行为，源码原样存盘，复制按钮仍复制原始 TeX。
   建议在双方文档里都写明「历史里存的是 TeX 源码，不是渲染结果」。

### 7.3 `chat.go` 的唯一交叉点

若采纳 §5.4 的清理（删除 `MdOptions` 字段），需要动 `chat.go` 两处：
字段声明（109 行）与赋值（429 行）。**消息呈现线也在改这个文件**，
按对方文档 §7 的协议执行：动手前 `ls -l --time-style=+%H:%M` 看 mtime，
只用 `Edit`，绝不 `Write` 覆盖。若对方正在改，**本次跳过 §5.4**，
保留死字段不影响功能。

---

## 8. 验证

```bash
cd apps/zcode-go
CGO_ENABLED=0 go build ./...                      # 必须过：验证 x/image、x/sys 升级无回归
go vet ./internal/ui/
go test ./internal/ui/ -run 'Math|Markdown'       # 新增数学用例
go test -race ./internal/ui/ -run 'Math'          # 渲染器跨协程复用
go test -count=1 ./...                            # 全量（对比 HEAD 记录既有失败，不得误报）
```

人工验收（必须做，测试覆盖不了观感）：

1. 发一轮含 `$E=mc^2$`、`$$\int_0^1 x^2\,dx=\frac{1}{3}$$`、矩阵、`\sum` 的回复 →
   截图确认排版正确、无残留 `$`、无占位框。
2. 切浅色主题再看一遍（公式颜色必须跟随）。
3. 外观设置把正文字号从 14 拖到 22，块级公式必须同步变大。
4. 窄窗口（< 900 px）下超长公式必须折行而不是缩成一条线，且续行左对齐。
5. 贴一段 shell 脚本（含 `$PATH`、`$?`、`${HOME}`）→ 全部原样显示。
6. 流式逐帧观察公式从残缺到完整，确认无红框闪烁。
7. 复制按钮复制出的仍是原始 Markdown（含 TeX 源码）。

---

## 9. 非目标

- 不改 `ModelMessage` 持久化格式；公式是渲染层行为，存盘仍是 TeX 源码。
- 不引入 Typst 方言（`Dialect` 保持 `untie.TeX`）。
- 不做公式编辑器（点击定位源码/光标编辑）。
- 不改 Web/Desktop 的 KaTeX 链路。
- 不内嵌 CJK 字体（见 §3.3，P2 可选用系统字体兜底）。
- 不追求与 KaTeX 逐像素一致；区块宽度、断行算法允许有差异。

---

## 10. 许可与致谢

- **untie**：`MIT OR Apache-2.0`，Copyright 2026 Yu (Caelyreth)。
  Go 模块声明已含 SPDX，无需额外处理；若发行包附第三方声明，需列出。
- **NotoSansMath**：SIL OFL 1.1。需在 `LICENSES/` 保留版权与许可全文，
  且不得单独售卖字体文件。
- 该库的测试数据（`testdata/upstream/**`）不随二进制分发，与本项目无关。

---

## 11. 实施记录（2026-11-19 已完成 P0 + P1）

### 11.1 落地文件

| 文件 | 改动 |
| --- | --- |
| `go.mod` / `go.sum` | `untie v0.5.0` + `contrib/mygo v0.5.0`；`x/image→0.47.0`、`x/sys→0.49.0`、新增 `go-typeset/bidi` |
| `assets/fonts/NotoSansMath-Regular.ttf`（新） | 968 KB，SIL OFL 1.1 |
| `LICENSES/NotoSansMath-OFL-1.1.txt`（新） | OFL 1.1 全文 + Noto Project Authors 版权头 |
| `assets/assets.go` | `//go:embed fonts/NotoSansMath-Regular.ttf` → `MathFontTTF` |
| `internal/ui/markdown_math.go`（新） | 字体单例、按字号记忆的渲染器缓存、`mathInlineMath`/`mathDisplayMath`、失败降级 |
| `internal/ui/markdown_math_guard.go`（新） | 单美元消毒（移植 Web 端五条正则判据 + 围栏/行内代码跳过） |
| `internal/ui/markdown_render.go` | `Extensions`、`InlineMath`、`Math` 三个字段；入口调用消毒器 |
| `internal/ui/markdown_math_test.go`（新） | 4 个用例（行内/块级/GFM 共存/回调已接） |
| `internal/ui/markdown_math_guard_test.go`（新） | 11 个用例（shell 变量/真公式/围栏/行内码/货币区间/未闭合/转义） |

### 11.2 与原方案的偏差

**块级公式改用 `DisplayMathWidth`，没有手写 `Box+Draw`**。
原文 §4.3 给的是手工实现（自己算 `MaxWidth`、自己设 `ScaleNatural`、自己画）。
核对适配器源码后发现 `DisplayMathWidth` 内部**已经完整实现**了这套逻辑：

- `renderer.go:381-395`：`style.MaxWidth = width - 2*padding`、`style.Align = r.draw.Align`
- `renderer.go:399-410`：`draw.Scale = ScaleNatural`（正是原文 §4.3 警告的坑）
- 失败时返回 `fallbackElement(...)`（可选中源码 + Danger 色）

复用它比自己重写更不容易踩「测量与绘制错位」。`mathDisplayMath` 因此只有
「取宽度 + 调一个方法」两行有效逻辑。

### 11.3 消毒器的实际语义（与 Web 一致，曾误判）

初版测试以为消毒器会把 `$PATH:$HOME` 的**两个** `$` 都转义，实际只转义**成对中的第一个**。
剩下的孤立 `$` 没有闭合符，Markdown 本来就按字面渲染，不需要也转义。
这不是 bug——与 `normalizeSingleDollarMathInText` 的逐字符推进完全等价。
测试改为同时验证「中间形态」与「渲染结果无 `\$` 残留」。

### 11.4 验收结果

```bash
CGO_ENABLED=0 go build ./...                    # 通过
CGO_ENABLED=0 go test ./...                     # 全仓库无失败
CGO_ENABLED=1 go test -race ./internal/ui/ -run 'TestMath'   # 通过（渲染器跨协程）
```

端到端探针（真实渲染一帧，读 `tt.Texts()`）：

| 输入 | 结果 |
| --- | --- |
| `质能方程 $E=mc^2$` | `"质能方程 ￼，积分是"` — 公式变成对象，无 `$` 残留 |
| `$$\int_0^1 x^2 dx$$` | 同上，块级渲染为对象 |
| `` `export PATH=$PATH:$HOME` `` | `"export PATH=$PATH:$HOME 不受影响。"` — 字面保留 |

### 11.5 体积（修正 §2.3）

实测 **+6.73 MB（+30.8%）**，不是原估计的 +1.42 MB。详见 §2.3 的修正说明。
