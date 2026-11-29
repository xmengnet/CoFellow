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
- **轮末图片汇总**：本轮所有工具产生的图片按路径去重后，固定渲染在正文/文件摘要
  之后、轮尾操作栏之前（3 列网格，最多 6 张，超出提示在工具卡查看）。工具卡在
  「已工作 N 秒」折叠区里默认收起，轮末 gallery 保证截图仍然一眼可见。
  说明：原版 ZCode 只在 browser 轮次结束时自动截一张图放到轮末，普通工具图片仍
  留在工具卡里；CoFellow 按需求把本轮所有工具图片都汇总到底部，范围更全。

## 4. 视觉模型图片回灌

- 每次工具结算后，若当前模型支持图片输入（模型配置 `SupportsVision=true`，
  或 `modelcatalog` 声明 `image=true` 兜底），把产物中的图片拼成一条
  `Synthetic=true` 的 user 消息追加到历史。
- 限额：每次最多 2 张、单张 ≤ 6MB；超限只保留工具卡产物，不发给模型。
- `Synthetic` 消息参与模型请求，但 UI 历史回填跳过，不渲染成用户气泡。
- 不用 `tool_result` 图片，避免 provider 兼容矩阵。

## 5. browser 工具

- 基于 `chromedp`（CDP，纯 Go、无 CGO），跟随 Runtime ctx 生命周期。
- 默认使用独立 profile `~/.cofellow/browser-profile`，不碰用户日常 profile；
  有图形环境时开可见窗口（用户可接管），无 DISPLAY 或
  `COFELLOW_BROWSER_HEADLESS=1` 时 headless。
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
