# 工具产物与浏览器工具

> 2026-11-30 落地。范围：`Tool.Execute` 产物侧通道、工具卡/侧栏展示、
> 视觉模型图片回灌、文字优先的 `browser` 工具。

## 1. 为什么不做「Tool.Execute 返回多模态」

模型侧对「工具结果带图」的支持并不统一：

- OpenAI Chat Completions 的 `tool` 角色只接受字符串；
- Anthropic `tool_result.content` 支持 text/image 数组；
- OpenAI Responses 的 `function_call_output.output` 支持 text/image/file 数组；
- 大量 OpenAI-compatible 中转更保守，塞图片工具结果会 400。

因此 `Tool.Execute` **继续返回 string**。产图走侧通道，图片回灌走一条
合成的 `user` 消息（三家协议都支持用户消息带图）。

## 2. 产物侧通道

数据流：

```text
Tool.Execute(ctx, input) string
  └─ ctx 里的 tools.ArtifactSink（调度器每次调用新建）
       └─ scheduler.ExecutionResult.Artifacts
            ├─ loop.ToolEvent.Artifacts（实时 UI）
            ├─ types.ToolEndPayload.Artifacts（事件流/SSE）
            └─ types.ModelMessage.Artifacts（RoleTool 消息，随会话落盘）
                 └─ ToolDisplayItem.Artifacts（工具卡缩略图）
```

- 工具实现调用 `tools.AddArtifact(ctx, artifact)`；没有 sink（单测/直接调用）时静默忽略。
- `tools.NewFileArtifact(path, label)` 负责 MIME、大小、图片尺寸。
- 产物默认落在 `config.ArtifactsDir(sessionID)`（`~/.cofellow/artifacts/<sessionID>`）。
- SQLite 新增 `messages.artifacts_json` 与 `messages.synthetic`，旧库自动补列。
- Web/手机端读取：`GET /api/artifacts/{sessionID}/{callID}/{artifactID}`，只允许
  会话产物目录内的普通文件（解析软链后校验），不暴露「按路径读主机文件」。

## 3. UI

- 通用工具卡在摘要行下方渲染产物 chips（收起态也显示）；最多 4 个，其余显示 `+N`。
- 图片：按 `路径+mtime` 缓存缩略图，点击复用现有图片预览弹窗。
- 文本/文档：点击在右侧面板打开；其它类型提示保存路径。
- 历史回填从 `ModelMessage.Artifacts` 恢复，切会话不丢。
- **轮末图片汇总**：只汇总本轮 `browser` 工具产生的截图（按路径去重），固定渲染在
  正文/文件摘要之后、轮尾操作栏之前（3 列网格，最多 6 张，超出提示在工具卡查看）。
  工具卡在「已工作 N 秒」折叠区里默认收起，轮末 gallery 保证截图仍然一眼可见。
  说明：对齐原版 ZCode——原版只在 browser 轮次结束时自动截图放到轮末；`read`
  等普通工具读到的图片留在工具卡里，不再在轮末重复一遍（否则同一张图会在
  工具卡、预览卡片、轮末 gallery 里出现三次）。
- **只在轮次结束后渲染**（2026-12-04 调整）：执行中工具图片会随结算逐张冒出、
  把正文不断顶走，因此 `Done=false` 时不渲染轮末 gallery；运行中要看图可展开
  工具卡，轮次结束再统一汇总。
- **模型直出图片不走轮末汇总**：assistant 消息 `Artifacts` 里的生成图片渲染在
  该轮正文之后（两列、Contain 不裁切、最多 4 张），对齐 LobeHub 的 `imageList`
  位置；两者数据源与语义不同，不混排、不重复。

## 4. 视觉模型图片回灌

- 每次工具结算后，若当前模型支持图片输入（模型配置 `SupportsVision=true`，
  或 `modelcatalog` 声明 `image=true` 兜底），把产物中的图片拼成一条
  `Synthetic=true` 的 user 消息追加到历史。
- 限额：每次最多 2 张、单张 ≤ 6MB；超限只保留工具卡产物，不发给模型。
- `Synthetic` 消息参与模型请求，但 UI 历史回填跳过，不渲染成用户气泡。
- 不用 `tool_result` 图片，避免 provider 兼容矩阵。
- 判定口径收敛在 `TurnLoop.VisionEnabled(opts)`：回灌与工具自身（`read` 需要
  据此决定是否声明「你看不到这张图」）共用同一份结论，避免两处口径漂移。

## 4.1 正文文件预览卡片（对齐原版 AssistantPreviewCards）

**为什么需要**：artifact 侧通道只有两个产生点——浏览器截图与模型直出图片。
其余工具（尤其 bash）产出的文件从来没人登记，于是出现「模型在 bash 里写到
`/tmp` 的截图/日志，正文提到了、文件也真实存在，会话里却看不见」。
原版 ZCode 不依赖工具登记，而是从**回复正文反推路径**出卡片；CoFellow 补齐这一层。

| 环节 | 实现 |
| --- | --- |
| 抽取 | `chat/model/preview_refs.go`（纯函数，不依赖 UI，手机/Web 可复用） |
| 来源 | 四类，按优先级：引号/行内代码 → Markdown 链接 → `file://` → 裸路径；http(s) URL 先整体保护，避免被裸路径规则从 URL 内部误捞 |
| 区间互斥 | 围栏代码块内的路径不产生卡片；行内代码**保留**（正文推荐路径的常见写法，原版同样把反引号当合法定界符） |
| 白名单 | md / html / pdf / 位图（png jpg gif webp bmp svg）/ docx xlsx pptx / csv log txt json。**源码后缀故意不放**——源码在工具卡里已能打开 |
| md/html 额外条件 | 必须属于本轮 `FileChanges`（对齐原版 `requiresFileChanges`），避免正文随口提到仓库 README 就长出卡片 |
| `~/...` | 默认拒绝（原版：shell 展示路径不稳定），仅当宿主显式传 homeDir 才解析 |
| 存在性 | 渲染层同步 `os.Stat`，不存在/是目录/0 字节一律不出卡 |
| 限额 | 候选 15（`maxPreviewReferences`）、可见 10（`previewCardLimit`） |
| 位置 | 助手正文之后、「本轮文件摘要」之前（语义上属于回复内容） |
| 时机 | 只在 `Done` 之后计算一次并缓存进 `ChatMessageItem.previewCards`；运行中不计算（流式正文会让卡片反复增删） |

与原版的有意差异：白名单额外包含位图（png/jpg/gif/webp/bmp），因为 CoFellow
的产物故事以截图为主；**不含 `.svg`**——SVG 通常作为交互视图的源文件出现，
正文里已经有 `::visualize` 卡片，再长一张「相关文件」卡会和交互视图、工具卡
里的图片重复。不做异步 `checkFilesExist` 状态机，改渲染时同步 stat
（最多 10 次，成本可忽略）。

## 4.2 Read 读图（对齐原版 Read 的 image 分支，2026-12-08）

**为什么需要**：此前只有 `browser` 截图会产生产物，用户说「看下
`/tmp/x.png`」时模型完全无从下手——`read` 会把它当文本逐行吐出来。
原版 `Read` 对 png/jpg/gif/webp 走图片分支（`read-image.ts`），这里对齐。

| 环节 | 实现 |
| --- | --- |
| 识别 | `tools.ReadImageMediaType`：按扩展名认 png/jpg/jpeg/gif/webp；其余走文本 |
| 压缩 | `tools.PrepareImageForModel`（`internal/tools/image_prepare.go`） |
| 落盘 | `tools.SaveToolImage` → `~/.cofellow/artifacts/<sessionID>/`，文件名带内容短哈希去重 |
| 回灌 | 登记进 `ArtifactSink`，随后由 §4 的合成 user 消息机制送进模型 |
| 摘要 | tool 结果只返回文字（路径/格式/尺寸/压缩策略），图片本身不进 `tool_result` |

**预算与压缩阶梯**（逐字对齐原版常量与策略）：

- 三条预算同时判定：raw ≤ 3.75MB、base64 ≤ 5MB、token ≤ 25000（按
  「每 8 个 base64 字符 1 token」换算）。实际起作用的通常是最小的 token 预算
  （≈150KB raw）——只看 raw 大小会发出一张必被上游拒绝的图。
- 7 级阶梯：原图透传 → 原尺寸保格式重编码 → 缩到最长边 2000 → JPEG 质量
  80/60/40/20 → 递进缩放 0.75/0.5/0.25 → 激进兜底（最长边 1000→200、质量 20）→
  仍不达标则报错。任何一级命中即停，不做「全部编好再挑」。
- 20MB 输入上限 + 6000 万像素解码上限：后者挡的是解压炸弹
  （几 KB 的 PNG 解出上千亿像素会把进程 OOM）。
- WebP 只解码不转码（`x/image/webp` 没有编码器，与原版 jimp 适配器一致）：
  超预算直接报错并提示先转 PNG/JPEG，不假装压过。
- 带透明通道的图转 JPEG 时合成到白底，否则透明区会变成黑块。
- 压缩过程响应 `ctx` 取消：退出本轮时立即停手，不把剩余档位白跑一遍。

**非视觉模型**：`read` 从 `ctx` 里读模型视觉能力（`tools.ContextWithVision`，
由执行循环每步注入）。模型不能看图时，摘要里必须明确写出「你看不到这张图的
内容」，否则模型会凭一句「已读取图片」编造画面——这比直接报错更危险。

**被拒绝的输入**（对齐原版预检）：

- 二进制后缀黑名单（`.zip` / `.exe` / `.so` / `.wasm` / `.pyc` 等），
  提示改用技能或能读该格式的命令；
- 设备/进程文件（`/dev/zero`、`/dev/urandom`、`/dev/stdin` 等）——读它们没有尽头；
- 文件头含 NUL 字节的无后缀二进制。这条在 Open 之后嗅探，因为扩展名不可信。

## 4.3 MCP 图片内容（对齐原版 image-normalization.ts）

此前 MCP 工具结果里的 `{"type":"image"}` 内容被静默丢弃——客户端只拼
`content[].text`，而图片块根本没有 `text` 字段。现在：

- 解析 `data`（base64 或 data URL）+ `mimeType`，落成产物并登记，
  结果里写一行「MCP 图片已保存为产物：<路径>，宽x高」；
- MIME 以魔数为准：服务端把 PNG 标成 JPEG 是常事，扩展名跟着声明走会让预览解码失败；
- 超过 200KB（`mcpImageInlineBase64Bytes`）额外标注「只保留产物文件」——
  MCP 服务端可能一次返回几十帧截图，单张 5MB 会吃掉整个上下文预算；
- 任何解析/落盘失败都降级成一句说明，不让整个 MCP 调用失败。

## 5. browser 工具

- 基于 `chromedp`（CDP，纯 Go、无 CGO），跟随 Runtime ctx 生命周期。
- 默认使用独立 profile `~/.cofellow/browser-profile`，不碰用户日常 profile。
- **默认 headless（2026-12-07 调整）**：工具的目标是把页面读给模型，不是让用户
  看浏览器；每次调用弹一个最大化窗口会打断工作。优先级：
  1. `COFELLOW_BROWSER_HEADLESS`（临时排障，覆盖一切）；
  2. `config.json` 的 `browser.showWindow`（设置 → 行为与工具 → 浏览器工具，
     缺失字段按 false）；
  3. 无 `DISPLAY` / `WAYLAND_DISPLAY` 的 Linux 环境强制 headless。
- **headless 空闲自动回收**：最后一次调用结束后 3 分钟无活动就关闭进程
  （实测约 90MB），下次调用自动重启。调用进行中（inflight>0）绝不回收；
  可见窗口不自动回收——用户可能正在看，窗口凭空消失比多占内存更糟。
- 浏览器探测优先级：`COFELLOW_BROWSER_EXECUTABLE`（临时排障）→
  `~/.cofellow/config.json` 的 `browser.executable`（手动指定，持久化）→
  品牌探测 **Chrome → Chromium → Edge → Brave**（每个品牌先查 PATH，再查平台常见安装路径）。
- 不下载浏览器：未找到时返回安装提示，用户装好或手填路径即可。
- 两个工具共享同一个浏览器实例：
  - `browser`（只读）：`open` / `snapshot` / `scroll` / `screenshot` / `back` / `close`；
  - `browser_act`（写）：`click` / `type`。
  拆分的目的：Guarded/Build 档位自动放行只读工具，只有真正改变页面的操作
  才弹审批；单工具会让连 `snapshot` 都要求确认。
- 交互是**文字优先**：`snapshot` 给可交互元素打 `[n]` 编号并输出页面文本；
  `browser_act` 的 `click` / `type` 使用编号。导航或重新 snapshot 后编号会变化。
- `screenshot` 落盘为产物：视口截图 PNG，整页截图 JPEG（chromedp 的
  `FullScreenshot` 在 quality<100 时返回 JPEG，扩展名同步）。
- 未安装浏览器时不阻塞启动；模型调用时返回安装提示。
- 用户手动关闭浏览器窗口/进程崩溃后，下一次调用会检测到 tab context 已取消，
  自动丢弃旧句柄并重启；换会话同样生效，不需要重启应用。

## 6. 已知边界

- 单 tab：MVP 不做多 tab 切换；`close` 关闭整个浏览器进程。
- 不含登录态复用：独立 profile，拿不到用户日常 Cookie；需要登录态的站点
  后续走 Chrome 扩展桥。
- 不自动下载浏览器：保持安装包体积；后续可在设置页做「一键下载便携 Chromium」。
- 截图回灌的图片会作为 base64 随会话落盘（受 6MB 上限约束），长会话需要关注体积。

## 7. 模型直出图片（MVP，2026-12-04）

模型在回复里直接产图（而不是通过工具）走同一条产物侧通道：

| 环节 | 实现 |
| --- | --- |
| 能力识别 | `ModelSpec.SupportsImageOutput`（输出模态含 `image`）。来源优先级：用户配置 / 远端 `/models`（`modalities.output` 或 OpenRouter `architecture.output_modalities`）→ `pkg/modelcatalog` 目录 `imageOutput` → 家族规则 |
| Chat Completions | 能力为真时请求体带 `modalities:["image","text"]`，解析 `delta.images[].image_url.url`（data URL），按 URL 去重 |
| Responses | 能力为真时追加宿主工具 `{"type":"image_generation"}`，解析 `image_generation_call.result`（裸 base64）+ `output_format` |
| 落盘 | `tools.SaveGeneratedImage` 只接受 base64 data URL（不发起外网请求，规避 SSRF），单图 ≤ 20MB，写入 `config.ArtifactsDir(sessionID)`；同名文件追加 `-2`、`-3` 后缀，绝不覆盖历史产物 |
| 承载 | 图片挂在 assistant 消息的 `Artifacts`，不进正文、不进 `tool_result`，不参与模型请求转换 |

- 空响应守卫把「只有图片」的回复视为有效产出，不判失败。
- 中途步骤先出图再继续调工具时，图片同样即时落盘挂在当条 assistant 上，不等最终轮。
- 远程 URL 形式的结果 MVP 不下载，只记录告警并跳过。
- **UI 展示已落地**（2026-12-04）：实时轮在收尾时从整轮历史收集 assistant
  图片（多步任务中途出图也不丢），历史回填从 `ModelMessage.Artifacts` 还原，
  渲染在该轮正文之后（`renderGeneratedImages`）。
- **辅助对话与子智能体**：子智能体详情与辅助对话都复用主对话的渲染
  （思考卡/工具卡/正文折叠）；side chat 收尾时按「最后一条 user 之后」
  取回本轮图片，使用同一 `renderGeneratedImages` 渲染。
- **Web 端**：会话快照原样带 `artifacts`；前端按
  `/api/artifacts/{sessionID}/generated/{artifactID}` 取图（`callID` 位置为约定值
  `generated`），渲染在正文之后。设置页模型编辑新增「支持生成图片」开关，
  模型卡显示「图片生成」徽标。
### 7.1 独立图片端点（纯图片模型，2026-12-04）

纯图片模型（gpt-image-1、DALL·E、Imagen 等）没有 Chat Completions/Responses
接口，因此单独走 `POST {baseURL}/images/generations`：

| 环节 | 实现 |
| --- | --- |
| 能力识别 | `ModelSpec.ImageGeneration`（设置页「纯图片模型（独立图片端点）」开关）。未手填时按家族规则兜底：`gpt-image-*` / `chatgpt-image-*` / `dall-e-*`；Imagen 等非 OpenAI 原生端点的模型请手动勾选 |
| 客户端 | `internal/model.ImageClient`：`Chat` 明确报错；`GenerateImages` 发独立请求并解析 `data[].b64_json` |
| 请求体 | `{model, prompt, n:1, response_format?: "b64_json"}`；gpt-image 系列不带 `response_format`（始终返回 b64），DALL·E 显式要 b64 |
| 路由 | 客户端实现 `loop.ImageGenerator` 时，`ExecuteTurn` 跳过记忆召回与工具循环，走 `executeImageTurn`；状态机仍走完整合法链路 |
| 落盘 | 复用 `tools.SaveGeneratedImage` 写入会话产物目录，挂在 assistant 消息 `Artifacts`，与 §7 的 UI/Web/侧栏展示路径完全一致 |

- 响应只给远程 URL 时不下载（与工具产物的 SSRF 取舍一致），本轮报错提示。
- 仍未实现：`/images/edits`（参考图编辑）、`size/quality` 等生成参数的设置 UI，
  以及智谱等异步轮询端点（`/async/...`）。

## 8. 浏览器双后端（2026-12-19）

browser 工具新增应用内 WebView 后端，与现有 chromedp 后端并存：

| 后端 | 形态 | 适用 |
| --- | --- | --- |
| chromedp（默认） | 无窗口/独立窗口、CDP 完整自动化、整页截图 | CLI/Web/远控、headless、整页截图 |
| WebView | 右侧 Side Pane 可见、用户可接管、持久登录 session | 桌面端观察/接管、需要真实渲染 |

- 设置：`browser.backend`（`""`/`chromedp`/`webview`），默认 chromedp；
  设置页「预览与渲染 → 浏览器后端」只在 `mygo.WebViewAvailable()` 为 true 时显示。
- 动作映射：`open`/`snapshot`/`click`/`type`/`scroll`/`screenshot`/`back`/`close`
  与 chromedp 后端一致；`snapshot` 复用同一份 `browserSnapshotJS` 与格式化函数。
- 输入：WebView 没有原生按键注入，`type` 用原生 value setter + `input`/`change`
  事件（覆盖 React 受控输入），contenteditable 用 `execCommand('insertText')`。
- 截图：WebView 只支持视口截图；`full_page=true` 返回明确提示，建议切 chromedp。
- 回退：宿主缺失、`WebViewAvailable()` 为 false 或创建失败时回退 chromedp。
- 内存：一个 WebView 约 130MB RSS；关闭面板/切走 Tab 时销毁，切回按需重建；
  登录态在持久 `browser` session 里，不受重建影响。
- 面板：后退 / 刷新 / 停止 / 在系统浏览器打开 / 关闭；设置页提供
  「清除浏览器数据」（只清 WebView 的持久 session，不影响 chromedp profile）。
- 明确不做：`browser_eval`、多 tab、Playwright 风格 locator、WebView 整页截图、
  移动端/Web 端。
