# 聊天可用性规范（P1）

> 范围：`apps/zcode-go` 桌面端与会话内核。本文描述 P1「聊天可用性」的规则、状态所有者、事件顺序与验收场景；P0（未配置拦截、权限门禁、Selection 解析、思考档位下发）不在本文范围。

## 1. 目标

把「能发一条消息」提升到「可以持续使用」：

1. 用户消息可以携带图片与文本文件上下文；
2. 模型流式回复期间仍可继续输入，输入按会话排队；
3. 失败以可读错误卡片呈现，并可一键重试；
4. 展示真实的上下文占用与 token 用量；
5. 流式期间切换模型/项目不再阻塞 UI；
6. 网络层对限流/服务端错误可恢复，长流式不被固定总超时截断。

## 2. 状态所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| 输入草稿、待发送附件、发送队列 | `ui.ChatApp` | 纯 UI 意图，按会话 key 隔离；不写入会话历史 |
| 本轮用量、上下文估算 | `ui.ChatApp` + `loop.TurnLoop` | TurnLoop 统计，ChatApp 在轮次结束后读取并落到 `Session.TurnUsages`（逐轮明细经 `SessionStore.RecordTurnUsage` 追加，同时累加 `Session.Usage`） |
| 模型客户端、预算、最大步数 | `loop.TurnLoop` | `agent.Runtime` 负责解析配置并热更新 |
| 会话历史与用量总计 | `session.Session` | 磁盘唯一事实源；`SaveSession` 原子写入 |
| 供应商/模型选择 | `config.AppConfig` | 既有规则不变 |

关键约束：

- 附件与队列只属于「当前工作区/会话」，切换会话时按 `currentDraftKeyLocked()` 暂存/恢复。
- 发送动作是唯一把 UI 状态转成 `types.ModelMessage` 的入口，避免出现两条写入路径。
- 一次轮次只允许一个协程执行；`TurnLoop` 用 `turnMu` 串行化，但模型/选项读取不得占用该锁。

## 3. 附件与上下文

### 3.1 来源

- Composer 的「+」菜单：选择文件（多选）、粘贴剪贴板图片、清空附件。
- **输入框 Ctrl+V**：剪贴板里是图片时直接收成待发送附件，且不往正文插入任何文本。
  截图工具常会同时放文本与图片，此时以文本为准（尊重用户的文本意图）。
- 拖拽：拖到 Composer 卡片即加入待发送附件。
- `@path`：发送时读取工作区文件并转为附件块。

实现要点：粘贴走输入框的 `OnPaste` 钩子而不是全局快捷键。mygo 的 `OnPaste` 对
「剪贴板只有图片」的情况给出的 `text` 是**空串**，所以必须先按空串判断、再主动读
剪贴板图片数据；返回值 `true` 表示接管这次粘贴（不插入文本），`false` 交给输入框
按默认行为粘贴。

### 3.1.1 历史图片的点击预览

用户气泡里的图片缩略图是**可点击**的：点击打开预览弹窗，按窗口可用空间等比缩放
（上限为视口 80%，小图不放大以免模糊），下方显示文件名与大小。

- 关闭路径：点击遮罩、按 Esc（由 `ui.DialogBase` 提供）。
- 非图片附件不渲染预览入口，避免出现点不开的假按钮。
- 预览状态存附件指针（`ChatApp.PreviewImage`）而非 bitmap，弹窗每帧复用同一份
  惰性解码结果。

### 3.2 限制

| 类型 | 规则 |
| --- | --- |
| 图片 | png/jpeg/gif/webp；单文件 ≤ 8MB；以 data URL 存储 |
| 文本 | 扩展名白名单或非二进制；单文件 ≤ 256KB；内联正文 |
| 其它二进制 | 不内联，仅保留路径说明 |
| 总数 | ≤ 10 个；总字节 ≤ 20MB |

超限或路径越出工作区时忽略该项，并保留原始文本提及。

### 3.3 序列化

用户消息使用 `ModelMessageContent{IsText:false, Blocks:[...]}`：

- 文本提示：`BlockText`
- 图片：`BlockImage{MediaType, DataURL}`
- 文本文件：`BlockFile{Name, MediaType:"text/plain", URI, Text}`
- 二进制文件：`BlockFile{Name, URI}`，序列化为一行路径提示

Provider 映射：

- OpenAI：`content` 为字符串（纯文本）或 `[{type:text},{type:image_url}]` 数组；文本文件渲染为 `<file name="...">正文</file>`。
- Anthropic：`text` / `image(source.base64)` 块，同样内联文本文件。
- 恢复历史时由 `hydrateMessagesLocked` 反向还原为用户气泡的附件 chip/缩略图。

## 4. 流式输入队列

1. `submitPrompt` 时若 `IsStreaming == true`：展开附件后入队，清空输入与当前会话草稿，不创建占位消息。
2. 本轮结束（成功、失败或被停止）后：
   - 若当前仍停留在该轮所属会话，自动取出队首继续发送；
   - 若已切走，队列保留；回到该会话时自动续发。
3. 队列按会话 key 存储，切换会话时只展示当前会话的队列。
4. 队列项可单独删除；停止当前轮不会清空队列。

## 5. 错误与重试

`ChatMessageItem` 使用 `Failed/ErrorTitle/ErrorDetail/ErrorRetryable` 表达失败，不再把原始错误写进 Markdown 正文。

分类规则：

| 条件 | 标题 | 可重试 |
| --- | --- | --- |
| 401/403 | 密钥无效或无权限 | 否 |
| 404 | 模型或接口地址不存在 | 否 |
| 429 | 请求过于频繁 | 是 |
| 5xx / 408 | 服务端暂时不可用 | 是 |
| 超时/网络错误 | 网络连接失败 | 是 |
| 400 且含 context/token | 上下文超出模型限制 | 是（重试前建议精简） |
| 其它 | 本轮执行失败 | 是 |

重试复用 `retryLastTurn`：截断到最后一条用户消息并重新提交，附件与文本一并恢复。

## 6. 用量与上下文

- OpenAI 请求携带 `stream_options.include_usage`；若供应商以 400 拒绝该字段，自动去掉后重发一次。
- Anthropic 从 `message_start` 读输入、`message_delta` 读输出。
- TurnLoop 累计每步 usage，提供 `LastTurnUsage()` 与 `LastPromptTokens()`；ChatApp 在轮次结束后累加到 `Session.Usage` 并保存。
- 逐轮明细（起止时间、逐步模型归属、工具调用统计）经 `SessionStore.RecordTurnUsage` 落入 `Session.TurnUsages`，
  供设置页使用统计聚合；采集与验收见 [usage-stats-spec.md](usage-stats-spec.md)。
- 上下文指示器使用 `lastPromptTokens / model.contextWindow`；未知窗口时回退 `Budget.MaxContextTokens`。
- 弹层按「消息 / 系统工具 / MCP 工具 / 其他 / 技能 / 系统提示词」展示分类占比，并显示「平均缓存命中率」。
  分类由 TurnLoop 在每次请求后按实际历史、系统提示词、工具 schema 估算；`Total` 优先取供应商 usage，
  差额归入「其他」。没有真实请求数据时全部归入「消息」。
- 切换会话时若无精确值，用 `EstimateTokens(history)` 初始化。
- 设置页「使用统计」汇总所有会话的 prompt/completion/total tokens。

## 7. 模型/项目切换

- `TurnLoop` 的模型与选项由独立 `stateMu` 保护，`Chat` 与工具执行期间不持锁。
- 模型在每个 step 前读取，流式中切换从下一步生效；工作区/记忆/技能在下一轮生效。
- `Runtime.UpdateModelConfig` 负责同时更新：TurnLoop 模型、记忆 Retriever/Extractor、上下文预算、最大步数。
- 聊天页与设置页切模型会先本地热替换 TurnLoop 客户端（保证无宿主/测试环境立即生效），再通知 Runtime 同步记忆与预算。
- 模型胶囊默认显示「模型名 + 思考档位」；点击后打开同一面板：
  - 顶部是推理强度（大号档位、当前模型、可点击轨道、重置）；
  - 下方是启用供应商的启用模型平铺列表，行首为厂商图标（无图标用厂商名），行尾为思考档位；
  - 未配置的厂商仍展示但带警告标记，点击进入设置；「管理模型」进入供应商设置。

## 7.1 输入辅助（`/` 与 `@`）

- 输入 `/` 或 `@` 时，在输入卡内部、输入框上方显示内联面板（不使用 overlay：mygo 浮层锚定 TextArea/卡片时会出现“布局存在但未绘制”）。最多展示 6 条，继续输入用于过滤。
- `/` 内置命令：`/new`、`/model`、`/settings`、`/skills`、`/stop`；其余名称按 `SkillCatalog` 匹配技能。
- 选择候选只插入文本；发送时 `/skill args` 按 CLI 相同模板展开为技能指令，纯命令直接执行、不创建会话。
- `@` 文件候选来自工作区遍历（跳过依赖/隐藏目录，3 秒缓存）；发送时读取文本/图片为附件块，越界或超限静默降级为纯文本提及。
- 键盘：Up/Down 移动，Enter/Tab 选中，Esc 关闭；Shift+Enter 仍换行。

## 8. 网络策略

- HTTP 客户端不设总超时；使用 `ResponseHeaderTimeout` 90s，整体时长由调用方 context 控制。
- 429/5xx/408/网络错误最多重试 3 次，指数退避并尊重 `Retry-After`（上限 5s）。
- 仅在尚未读取响应体时重试；已开始流式后不重试。
- 400 且响应体提到 `stream_options` 时，去掉该字段重发一次。

## 9. 验收场景

1. 选择一张图片 + 一个文本文件发送：用户气泡显示缩略图与文件 chip；刷新会话后仍可见；请求体包含 image 与 file 文本块。
2. 拖拽文件到 Composer：出现在附件行，可移除。
3. 流式中按 Enter：消息进入队列 chip；本轮结束后自动发送下一条；切走再切回仍会续发。
4. 模型返回 429：错误卡片显示「请求过于频繁」与重试按钮；点击后重新执行。
5. 模型返回 401：错误卡片提示检查密钥，不显示重试。
6. 上下文圆环显示真实 `已用/窗口`，无 window 时显示预算值。
7. 流式中切换模型：UI 不冻结，下一步请求使用新模型。
8. 输入 `/` 显示命令与技能；选择技能发送后按技能模板展开；`@` 显示工作区文件并可插入。
9. `go build ./...`、`go vet ./...`、`go test ./...` 全部通过。

## 10. 非目标

- 视频、资源链接、音频输入；
- 附件上传到远端对象存储；
- P0 四项；
- 权限确认与工具审批。
