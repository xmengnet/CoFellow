# 01 · 会话（Chat Conversation）

> 状态：本次实施（2026-11-22）。
>
> 范围：会话头部、消息流、用户消息、助手消息、思考、工具调用、消息操作、欢迎页、审批停靠区，以及输入卡的“表面层”（宽度、圆角、边框、阴影、工具栏布局）。
>
> 不在本文件：完整输入区菜单（模型双列、权限模式、附件、技能、快捷键）见 `02-composer.md`；侧栏见 `03-sidebar.md`；Markdown 深层规则见 `04-markdown.md`。

## 1. 产品规则

会话区要像一张安静的工作台，而不是一组悬浮卡片。

- 用户和助手的内容是主角；头像、名称、时间、工具状态都是配角。
- 助手正文不套卡片；用户消息只用一个中性气泡区分角色。
- 思考、工具调用默认收成一行；只有用户主动展开时才出现详情。
- 消息操作默认隐藏，hover/focus 才出现；移动端常驻但降低对比。
- 等待审批时，输入框让位给审批面板；不要让用户在阻塞态继续发送。
- 所有颜色只表达状态；正常内容一律中性色。

## 2. 状态所有权与数据流

唯一所有者：`web/src/store/useAppStore.ts`。

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| `activeSnapshot` | `useAppStore` | 服务端权威快照：会话、消息、待处理交互 |
| `streamingMessage` | `useAppStore` | 当前轮次的流式覆盖层，只在 `turn.started` 到 `turn.finished` 之间存在 |
| `isGenerating` | `useAppStore` | 轮次运行状态 |
| `pendingInteractions` | `activeSnapshot.pendingInteractions` | 审批/提问/计划待处理项 |
| `composerDraft` | `useAppStore` | 欢迎页建议填入输入框的草稿；输入框消费后清空 |
| `theme` | `useAppStore` | 唯一主题状态；CSS 只读 `data-theme` |

派生规则：

```text
activeSnapshot.session.messages ─┐
                                 ├─ buildTurns() ─→ Turn{ blocks[] } ─→ MessageItem
streamingMessage ────────────────┘
```

`buildTurns()` 是纯函数，放在 `web/src/features/Conversation/model.ts`，不持有状态、不发请求。

### 2.1 事件顺序

```text
turn.started      → streamingMessage = 空块
reasoning.delta   → 追加 reasoning block
text.delta        → 追加/续写 text block
tool.start        → 追加 tool block（running）
tool.end          → 更新对应 tool block（success/error + 输出 + 耗时）
turn.finished     → 结束流式覆盖层，activeSnapshot 继续作为权威数据
```

当前已知缺口（不在前端假装修复）：

1. **历史思考不落盘**：`types.ModelMessage` 没有 `reasoning` 字段，刷新后思考消失。需要 Go 侧把 reasoning 写入内容块或独立字段。
2. **工具状态/耗时不完整**：快照 `toolCalls` 只有 `id/name/input`；`role: tool` 只有文本。需要快照暴露 `state/error/durationMs`。
3. **任意顺序不保真**：当前快照没有有序 blocks，前端只能按“assistant 文本 → toolCalls → tool 结果”的确定性顺序重建；无法还原“文本 → 工具 → 文本 → 工具”的任意交错。Go 侧落有序块后，`buildTurns()` 改为直接消费 blocks。

前端不伪造这些数据；缺什么就少显示什么。

## 3. 整体结构

```text
Conversation root（flex column，bg-layout）
├─ Header 44px（标题 + 工作区，无回合数/无项目徽标）
├─ Scroll wrap（flex 1，position relative）
│  ├─ Scroll viewport（overflow-y auto）
│  │  └─ Column 960px（padding 24px 16px 32px）
│  │     ├─ Welcome（无消息时，底部对齐）
│  │     └─ Turn × N
│  │        ├─ UserMessage
│  │        └─ AssistantMessage
│  └─ JumpToBottom（不在底部时出现）
├─ InteractionDock（有待处理交互时，替代输入卡）
└─ Composer（无待处理交互时，960px 同轴）
```

### 3.1 宽度与对齐

| 项目 | 值 |
| --- | --- |
| 消息列 | `width: min(960px, 100%)`，`margin: 0 auto` |
| 左右内边距 | 16px |
| 输入卡 | 与消息列同宽、同左右边界 |
| 消息间距 | 24px（不同 turn）；同一 turn 内块间距 8px |
| 移动端 | 消息列 `100%`，左右 12px；用户气泡最大 90% |

## 4. 会话头部

| 项目 | 规格 |
| --- | --- |
| 高度 | 48px（`--header-height`，与侧栏共用；LobeHub 原版 44） |
| 背景 | `--color-bg-layout` |
| 下边框 | 1px `--color-border-secondary`（窄屏实心栏；宽屏后续可改浮动） |
| 内层 | 960px 居中，左右 16px |
| 标题 | 14px / 500 / `--color-text`，单行省略 |
| 工作区 | 12px / `--color-text-tertiary`，`FolderGit2` 12px，最多显示末两段路径 |
| 右侧 | 只放必要动作；本次不放回合数、项目徽标、路径胶囊 |

删除项：`{turns.length} 回合`、项目彩色徽标、等宽路径胶囊、52px 白色横条。

## 5. 用户消息

```text
                                           ┌────────────────────────┐
                                           │ 用户文本 / 图片         │
                                           └────────────────────────┘
                                              [编辑] [复制]  ← hover
```

| 项目 | 规格 |
| --- | --- |
| 对齐 | 右对齐 |
| 气泡最大宽度 | `min(640px, 82%)`；移动端 90% |
| 气泡内边距 | 8px 12px |
| 圆角 | 12px，四角一致 |
| 背景 | `--color-fill-tertiary` |
| 边框/阴影 | 无 |
| 文字 | 14px / 1.5714，`white-space: pre-wrap` |
| 图片 | 最大 240×240，圆角 8px，间距 8px |
| 操作 | 复制、编辑重发；`IconButton` 24px；默认透明，hover/focus 出现 |

禁止：蓝色气泡、蓝色描边、16px 圆角、右上角切角、常驻文字操作条、上方分割线。

编辑态：

- 气泡变成 `--color-bg-elevated` + 1px `--color-fill` + 8px 圆角输入卡；
- 文本域 14px，行数 2–8，Enter 保存并重发，Esc 取消；
- 底部 12px tertiary 提示“保存后将截断此条之后的历史并重新发送”；
- 右侧按钮：取消（text）、截断并重发（primary，sm）。

## 6. 助手消息

```text
[avatar 28] CoFellow        14:32        ← header，时间 hover 才显示
                                          
已深度思考 ›                              ← reasoning，一行，无边框
                                          
正文 Markdown（无卡片、无边框、无阴影）
                                          
✓ 查阅  safety.go  /home/.../bash/  1.2s › ← tool，一行
                                          
[复制]                                    ← hover 才出现
```

| 项目 | 规格 |
| --- | --- |
| 行间距 | header 与 body 8px；body 内块 8px |
| 头像 | 28px 方形，产品图标，圆角 8px |
| 名称 | 14px / 500 |
| 时间 | 12px / tertiary；默认透明，hover/focus 显示 |
| 正文 | 14px / 1.5714；无背景、无边框、无阴影 |
| 操作 | 复制；`IconButton` 24px；默认透明，hover/focus 出现 |
| 流式占位 | 无块时显示“正在思考…” 12px tertiary，不使用呼吸灯 |

禁止：`Assistant` 灰色徽标、蓝底机器人头像、白卡片、卡片阴影、左上切角、常驻“复制”文字按钮、正文上方分割线。

## 7. 思考（Reasoning）

| 项目 | 规格 |
| --- | --- |
| 容器 | `padding: 4px 0`，无背景、无边框、无圆角 |
| 标题 | 14px（或 12px）secondary；左侧 14px 图标；右侧 12px chevron |
| 文案 | 流式：“正在思考…”；结束：“已深度思考” |
| 展开内容 | 12px / 1.6 / secondary；最大高度 320px；内部滚动 |
| 默认状态 | 流式自动展开；结束自动收起 |
| 交互 | 整行可点击；Enter/Space 可切换 |

删除项：边框、磨砂背景、字符数、常驻展开、`BrainCircuit` 大图标、`2px` 描边。

## 8. 工具调用（Tool Call）

### 8.1 摘要行

```text
[✓ 14] 查阅  [safety.go]  /home/.../bash/        1.2s  ›
```

| 项目 | 规格 |
| --- | --- |
| 行高 | 32px（内容 24 + 上下 4） |
| 内边距 | 4px 6px；为对齐正文，左侧可 `margin-left: -6px` |
| 圆角 | 6px（仅 hover/展开时出现弱填充） |
| 背景 | 默认透明；hover `--color-fill-tertiary`；展开 `--color-fill-quaternary` |
| 状态图标 | 14px：running `Loader2`（info）、success `Check`（success）、error `AlertTriangle`（error） |
| 工具标题 | 14px `--color-text`；人类可读，不是原始 `apiName` |
| 参数 chip | 12px mono，`--color-fill-tertiary`，4px 圆角，最多 1 个参数，值截断 50 字符 |
| 路径 | 12px tertiary，显示目录，可省略 |
| 耗时 | 12px tertiary，tabular-nums；有则显示 |
| 展开图标 | 12px tertiary；不可展开的工具不显示 |

### 8.2 标题映射

| 工具 | 标题 | 主参数 |
| --- | --- | --- |
| `bash` | 执行命令 | `command` |
| `read` / `read_file` | 查阅 | `file_path` / `path` |
| `write` / `write_file` | 写入文件 | `file_path` / `path` |
| `edit` / `edit_file` | 编辑文件 | `file_path` / `path` |
| `glob` | 查找文件 | `pattern` |
| `grep` / `search` | 搜索内容 | `query` / `pattern` |
| `webfetch` / `web_fetch` / `fetch` | 读取网页 | `url` |
| `web_search` | 联网搜索 | `query` |
| `task` | 子任务 | `description` / `prompt` |
| `todo_write` / `todowrite` | 更新任务 | — |
| `exit_plan_mode` | 提交计划 | — |
| `ask_user_question` | 提问 | — |
| 未知 | 原始名称（去掉下划线） | 第一个参数 |

原始 `apiName` 只作为次级信息（展开详情或 tooltip），不作为主标题。

### 8.3 展开策略

| 工具 | 可展开 | 说明 |
| --- | --- | --- |
| `read` / `search` / `glob` / `grep` / `webfetch` / `web_search` | 否 | 只显示摘要，避免大输出刷屏 |
| `bash` | 是 | 展开命令与输出 |
| `write` / `edit` | 是 | 展开输入与输出；diff 后续接右侧审查面板 |
| 其他 | 是 | 展开输入/输出 |

展开详情：

- 背景 `--color-bg-container-secondary`，圆角 8px，无边框；
- 内边距 12px；字体 12px mono；最大高度 280px；内部滚动；
- 输入/输出各一段，标签 12px tertiary，不使用大写英文；
- 输出右上角提供复制按钮；
- 错误输出使用 `--color-error`，不加红色边框。

## 9. 消息操作

| 角色 | 操作 |
| --- | --- |
| 用户 | 复制、编辑重发 |
| 助手 | 复制正文 |

规则：

- 24px `IconButton`，图标 14–16px，gap 4；
- 默认 `opacity: 0`；`.message:hover`、`.message:focus-within`、移动端常驻；
- 不加上边框、不加文字标签（`title`/`aria-label` 提供说明）；
- 复制成功 1.5s 内切换为 `Check`，不弹 Toast。

## 10. 欢迎页

```text
                                   [64 产品图标]
                                   CoFellow
                                   有什么要一起做的？

                    [梳理当前代码库] [排查一个报错] [实现一个改动] [写个脚本]
```

| 项目 | 规格 |
| --- | --- |
| 对齐 | 底部对齐：容器 `min-height: 100%`，内容 `justify-content: flex-end` |
| 下方留白 | 16px（移动端 12px） |
| 头像 | 64px 方形，产品图标，圆角 12px |
| 标题 | 24px / 600 |
| 说明 | 14px / secondary；最多两行 |
| 建议问题 | pill，12px/14px，padding 8px 12px，圆角 999px，`--color-fill-tertiary`，hover `--color-fill-secondary` |
| 点击行为 | 填入输入框并聚焦，不直接发送 |

删除项：居中大图标、4 张 QuickPromptCard、能力清单文案、emoji。

## 11. 审批停靠区（Interaction Dock）

位置：消息滚动区下方、输入卡位置；有待处理交互时**隐藏输入卡**。

| 项目 | 规格 |
| --- | --- |
| 容器 | 960px 同轴；`--color-bg-elevated`；1px `--color-fill`；12px 圆角；`--shadow-composer` |
| 内边距 | 12px 14px |
| 最大高度 | `min(50vh, 480px)`，内部滚动 |
| 标题 | 14px / 500；副标题 12px tertiary |
| 图标 | 18px，放在 28px 弱填充方块内；permission 用 warning，question 用 info，plan 用 success |
| 正文 | 命令/JSON 用 12px mono，`--color-bg-container-secondary`，8px 圆角，最大 160px 滚动 |
| 按钮 | 右对齐：拒绝（text/default）、允许一次（default）、本会话允许（primary） |
| 风险 | 只在图标/小徽标用 warning/error，不用红黄描边包整卡 |

三种类型：

1. **Permission**：标题“需要你的确认”；显示工具标题、风险、命令；按钮“拒绝 / 允许一次 / 本会话允许”。
2. **Question**：标题“需要你的确认”；问题 14px；选项 pill；自定义输入 12px；提交按钮 primary。
3. **Plan**：标题“计划待确认”；计划 Markdown 区域；按钮“提出修改意见 / 批准执行”。

## 12. 输入卡表面（本次只做表面层）

| 项目 | 规格 |
| --- | --- |
| 宽度 | 与消息列同宽 960px，左右 16px |
| 外壳 | `--color-bg-elevated`；1px `--color-fill`；12px 圆角；`--shadow-composer` |
| 内边距 | 8px 12px 6px |
| 编辑器 | 14px / 1.5714；最小 40px；最大 220px |
| 工具栏 | 无上边框；高 32px；控件 28px；gap 4 |
| 模型触发器 | 12px secondary 文本按钮；hover `--color-fill-tertiary`；不做常驻彩色胶囊 |
| 发送 | 32×32；8px 圆角；primary 单色；禁用透明 + border-secondary |
| 停止 | 32×32；8px 圆角；`--color-fill-secondary`，不用红色 |

完整菜单、权限模式、附件、技能、快捷键在 `02-composer.md` 定义；本次只保证表面、触发器、发送/停止、模型菜单可关闭与推理档位不丢。

## 13. 响应式

| 断点 | 规则 |
| --- | --- |
| ≥1200 | 消息列 960；工作区路径完整显示 |
| 768–1199 | 消息列 100% - 32；工作区路径显示末一段 |
| <768 | 左右 12px；用户气泡 90%；头部隐藏工作区；操作常驻 |

不使用固定 `100vw` 宽度；使用 `100%` 和 `min()`，避免滚动条挤压。

## 14. 可访问性

- 所有图标按钮有 `aria-label` 和 `title`。
- 思考/工具摘要行是 `<button>`，支持 Enter/Space。
- 展开区域用 `aria-expanded`。
- `:focus-visible` 2px `--color-primary`，offset 2px。
- 流式内容使用 `aria-live="polite"`（只对最后一条助手消息）。
- 尊重 `prefers-reduced-motion`：取消 spinner 以外的动效。

## 15. 验收场景

1. 打开有历史的会话：助手消息无卡片；用户气泡中性；思考/工具收成行。
2. 发送一条消息：用户消息立即出现；助手流式时思考展开；正文结束后思考收起。
3. 工具执行：running 显示 spinner；结束显示对勾/警告 + 耗时（有数据时）。
4. hover 助手消息：复制按钮出现；移出消失。
5. 点击用户消息“编辑重发”：进入编辑态；Enter 截断重发；Esc 取消。
6. 空会话：欢迎页底部对齐；点击建议问题只填入输入框。
7. 收到权限请求：输入框消失；审批面板出现在原位置；处理完恢复输入框。
8. 向上滚动：不被强制拉到底部；出现“回到底部”。
9. 切换深浅色：无白字白底、无蓝黑底、无发光。
10. 1440/1024/390 三档截图：列宽、气泡、工具行、审批面板不溢出。

## 16. 实施清单

| 文件 | 动作 |
| --- | --- |
| `web/src/ui/tokens.css` | 新增语义 token、布局 token、阴影 |
| `web/src/ui/base.css` | 新增 reset、focus、滚动条、Markdown 基础、语法高亮 |
| `web/src/ui/primitives/*` | 复用 `IconButton`；新增 `ProductAvatar` |
| `web/src/ui/markdown/*` | 新增 `Markdown` / `CodeBlock` |
| `web/src/features/Conversation/model.ts` | 新增 `buildTurns()` 与块类型 |
| `web/src/features/Conversation/MessageItem.tsx` | 新增用户/助手消息 |
| `web/src/features/Conversation/ReasoningBlock.tsx` | 新增单行思考 |
| `web/src/features/Conversation/ToolCallRow.tsx` | 新增单行工具 |
| `web/src/features/Conversation/Welcome.tsx` | 新增底部对齐欢迎页 |
| `web/src/features/Conversation/useAutoScroll.ts` | 新增接近底部才跟随 |
| `web/src/features/Conversation/index.tsx` | 重写会话布局与头部 |
| `web/src/features/Interactions/index.tsx` | 重写为审批停靠区 |
| `web/src/features/ChatInput/index.tsx` | 重写输入卡表面、模型触发器、发送/停止 |
| `web/src/store/useAppStore.ts` | 新增 `composerDraft`；主题默认跟随系统 |
| `web/src/components/MarkdownView.tsx` | 改为新 Markdown 的兼容包装 |
| `web/src/features/Conversation/index.tsx`（侧栏已并入主布局） | 替换 emoji logo、去蓝色激活态、去假状态灯 |
| `web/src/features/Settings/index.tsx`、`Automations/index.tsx` | 主色按钮改用 `--color-primary-foreground` |

## 17. 后续数据契约（Go 侧）

1. `types.ModelMessage` 增加 reasoning 持久化（内容块 `reasoning` 或独立字段），快照返回。
2. `toolCalls` 或独立 `toolParts` 返回 `state`、`error`、`durationMs`。
3. 助手消息返回有序 blocks（复用现有 `ContentBlock.blockIndex`），前端 `buildTurns()` 改为直接消费。
4. `turn.finished` 后前端以快照为准；避免“本地追加 + 快照替换”两条写入路径。
