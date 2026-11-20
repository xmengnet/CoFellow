# 助手消息流式呈现规范（流归属 + 有序 parts + 过程折叠）

> 日期：2026-11-19 ｜ 范围：`apps/zcode-go`（单机版 GUI） ｜ 状态：**P0 + P1 已完成**（P2 待做）
>
> 关联文档：[03-conversation.md](ui-reference/03-conversation.md)（原版会话体规格）、
> [agent-orchestration-parity-spec.md](agent-orchestration-parity-spec.md)、
> [PROGRESS.md](PROGRESS.md)、[known-issues-2026-11-19.md](known-issues-2026-11-19.md)
>
> 本文是「Go 版助手消息呈现追平原版」的唯一实施索引。每完成一项把状态改为 `已完成` 并补验收证据。
> **并行提示**：本文由「消息呈现线」独占；页面显示相关改动见 §7 的车道划分，动手前先看那一节。

---

## 0. 摘要

用户反馈两个现象，根因完全不同：

| 现象 | 根因 | 归属 |
| --- | --- | --- |
| 回复开头出现 `["user-language-chinese.md","zcode-project-workspace.md"]` | 记忆召回选择器的 LLM 输出走了**主对话流通道** | P0 流归属 |
| 工具卡全堆在上面、所有文本挤在下面 | Go 版消息只有三个**无序桶**（`Text`/`Reasoning`/`Tools`），不保留交错顺序 | P1/P2 有序 parts |
| 过程无法收敛，一屏十几张工具卡 | 没有「已工作 N 秒」折叠区 | P1 折叠 |

原版 ZCode 的语义是：**过程（思考/工具/中途旁白）按真实时序排列并折叠成一行「已工作 N 秒」，只有最后一段 assistant 文本常驻展开**。

---

## 1. 问题与证据

### 1.1 内部 LLM 调用污染主对话正文

调用链（全部已核对源码）：

```
submitContent  internal/ui/chat.go:1301-1315   建 assistMsg 并挂 activeAssistMsg（界面开始收正文）
   └─ ExecuteTurnWithContent  internal/core/loop/loop.go:418
        ├─ Retriever.Recall  loop.go:439-444           ← 每轮必跑
        │     └─ selector.Select  internal/memory/recall/model_selector.go:41,62
        │           └─ model.Chat → emitText(无 scope) internal/model/openai.go:66-83
        │                 └─ AppendTextStream → Text += chunk  internal/ui/chat.go:1571-1580
        ├─ 主模型 step 1 ──→ Text += "好，我先建一个测试待办列表…"
        └─ step 2/3/… ─────→ 交错的旁白与工具
```

关键事实：

1. `StreamHandler.emitText/emitReasoning` 只按 ctx 里的 `StreamScope` 分流，**空 scope 一律视为父轮正文**：
   `internal/model/openai.go:50-83`。
2. 召回与提炼复用了**同一个带 handler 的 client**：`internal/agent/runtime.go:326-329`
   （`recall.NewModelSelector(modelClient)`、`extraction.NewModelExtractor(modelClient)`），
   `modelClient` 在 `runtime.go:174-178` 用 `StreamHandler` 构造。
3. 目前只有子代理打了 scope：`internal/core/types/stream_scope.go:16-34`，
   唯一调用点 `internal/core/subagent/manager.go:252,261`。
4. 轮末 `assistMsg.Text` 会被历史整体覆盖（`chat.go:1482-1486` → `message_actions.go:122-134`），
   所以污染在整轮结束后会消失、重开会话也不复现——**只在流式进行中可见**，长轮次（如 sleep 轮询）尤其明显。
5. 提炼器 `extraction/extractor.go:39-46` 用 `context.Background()` 跑在轮末；正常情况 `activeAssistMsg`
   已是 nil 才没暴露。但**排队消息自动续发**（`chat.go:1361-1367`）会在覆盖前把下一轮的
   `activeAssistMsg` 挂上，此时提炼流就会污染下一轮首屏。

### 1.2 三个无序桶丢失交错顺序

```go
// internal/ui/chat.go:48-70
type ChatMessageItem struct {
    Text      string              // 所有步骤的旁白 + 最终答复，拼在一起
    Reasoning string              // 所有步骤的思考，拼在一起
    Tools     []*ToolDisplayItem   // 所有步骤的工具，堆在一起
}
```

渲染顺序写死为三段（`internal/ui/conversation.go:245-276`）：
推理卡 → 所有工具卡 → 全部正文。模型实际输出是 `思考 → 工具 → 文本 → 工具 → 文本 …`，
落进三个桶后先后关系**永久丢失**，且**没有折叠**，于是长得像用户截图：
一屏工具卡，正文全在最后。

历史回填同样丢序：`message_actions.go:23-108` 用 `textParts` 拼接正文、`Tools` 单列。

### 1.3 原版做法（对照）

| 能力 | 原版实现 |
| --- | --- |
| 有序行 | `ConversationRow` 序列（`reasoning`/`toolCall`/`assistantText`/`subagent`…） |
| 折叠边界 | 取最后一条 `assistantText`：之前进折叠区、之后跟随常驻（`conversationTurnWorkSegments.ts:180-200`） |
| 渲染顺序 | `已工作 N 秒` → 折叠区 → 最新正文 → following（`ConversationTurnGroup.tsx:1141-1200`） |
| 展开判定 | `open = 无工时 ‖ 运行中 ‖ defaultOpen ‖ 用户展开`（`ConversationTurnGroup.tsx:1042-1044`） |
| 折叠标题 | `chat.history.workedFor` / `workingFor` / `stopped`（`ConversationTurnGroup.tsx:566-580`） |
| 连续只读聚合 | `groupConsecutiveAssistantSummaries` + `ConsecutiveSummaryGroup`（`conversationAssistantWorkItems.ts:155-180`、`ConversationTurnGroup.tsx:318-370`） |

---

## 2. 目标形态

```
┌ assistant 轮次 ─────────────────────────────────────────────┐
│ 已工作 12 秒  ⌄                         ← 折叠标题（整行可点） │
│ ─────────────────────────────────────────────────────────── │
│   [折叠区，默认收起]                                          │
│     · 思考卡（原 reasoningCard）                              │
│     · TodoWrite 卡                                            │
│     · 中途旁白「先建待办，再并行启动两个子智能体…」            │
│     · TaskOutput 卡 …（按真实时序交错）                        │
│ ─────────────────────────────────────────────────────────── │
│   最终答复（Markdown 常驻，可复制）                            │
│   两路检索报告如下：…                                          │
└─────────────────────────────────────────────────────────────┘
   ↑ 运行中：强制展开，标题显示「工作中 N 秒」
   ↑ 中断/失败：强制展开，标题显示「已停止」
```

### 思考卡标题行的进行中态

`reasoningCardText` 的标题行在**流式中**（`!m.Done`）按以下方式呈现：

| 元素 | 进行中 | 完成后 |
| --- | --- | --- |
| 图标 | `lucide.Brain`，**不旋转** | 同左 |
| 文案 | 「正在思考」，走 `display.TextProps.Shiny` 渐变扫光 | 「思考 · 持续了几秒」，静止 |
| 右侧 | 实时思考摘要（`reasoningTail`，末尾非空行，≤120 字符，单行省略） | 无（`ui.Spacer` 占位） |
| 尾部 | 折叠 chevron | 同左 |

原版依据与取舍：

- **扫光而不是旋转**。原版「渐变扫光」为 `4s linear infinite`
  （`docs/ui-reference/00-design-tokens.md:336`，`styles.css:972`）；
  Lobe 的 `TextProps.Shiny` 实现等价效果（内部 `Loop("shiny", 1.5s)` +
  线性渐变 mask，见 `pkg/display/text.go:39-46,101-110`）。
  用户反馈旋转图标与整体观感不搭，故改为文字扫光。
- **实时摘要在标题行而不是必须展开**。用户希望「后面可以实时输出内容」；
  思考正文持续增长时，用户最关心「此刻在想什么」，因此取**尾部**
  （`reasoningTail`）而非常篇开头。
- 注意：`Shiny` 由 `ui.Loop` 驱动，而 `ui.Tester` 的时钟默认静止
  （`headless.go:596`）。无头断言必须显式 `Advance`，
  见 `internal/ui/reasoning_inline_test.go` 的 `TestStreamingLabelShinyAnimates`。

---

## 3. 设计

### 3.1 P0：流归属改为 fail-closed

**原则：只有被显式标记的父轮 step 调用才能写入界面正文；未标记一律静默。**

不新增客户端实例，不改召回/提炼的构造方式——只在 `client.Chat` 这一个调用点打标：

```
loop.ExecuteTurnWithContent
  ├─ Retriever.Recall(ctx)                 ctx 无标记 → selector 的流被丢弃 ✅
  ├─ client.Chat(WithParentTurn(ctx), …)   ctx 有标记 → 写入 activeAssistMsg ✅
  └─ Extractor.TriggerAsync(history)       background ctx 无标记 → 被丢弃 ✅

subagent.child loop
  └─ client.Chat(WithParentTurn(ctx), …)   ctx 同时有 agentScope + parentTurn
                                            → 优先级判定必须先看 agentScope ⚠️
```

**优先级陷阱（必须遵守）**：子代理的 ctx 是从父轮 ctx 派生的（`subagent/manager.go:252,261`
在父 ctx 上 `WithStreamScope`），因此它同时带着父轮标记。`emitText/emitReasoning`
必须保持「agentScope 优先」的顺序，否则子代理正文会重新灌进主对话：

```go
func (h *StreamHandler) emitText(ctx context.Context, chunk string) {
    if chunk == "" { return }
    // 1. 子代理优先：先判 scope，再判父轮标记。
    if scope := types.StreamScope(ctx); scope != "" { …; return }
    // 2. fail-closed：未标记的内部调用（召回/提炼/连接测试）直接丢弃。
    if !types.IsParentTurn(ctx) { return }
    if h.OnText != nil { h.OnText(chunk) }
}
```

改动点：

| 文件 | 改动 | 量级 |
| --- | --- | --- |
| `internal/core/types/stream_scope.go` | 新增 `WithParentTurn` / `IsParentTurn`（私有 ctx key） | 新函数 ~15 行 |
| `internal/model/openai.go` | `emitText`/`emitReasoning` 增加第 2 步判定 | 2 处各 3 行 |
| `internal/core/loop/loop.go` | `client.Chat(types.WithParentTurn(ctx), …)` | 1 行 |

`anthropic.go` 与 `provider.go` 都经由同一对 helper（`anthropic.go:207-215`、`provider.go:35,68`），
无需单独修改。

**为什么不用「单独构造一个静默 client」**：那样 `SetModel` 热切换（`runtime.go:589-625`）
必须同步更新第二个实例，漏一处就退化成用旧模型跑召回。当前方案把「静默」变成默认值，
新增任何内部调用都自动安全。

### 3.2 P1：有序 parts 模型

新增 `MessagePart`，成为**顺序的唯一真相**；`Text`/`Reasoning`/`Tools`
降级为派生缓存，由唯一同步点维护，这样所有既有读者（复制、历史、快照测试）零改动。

```go
// internal/ui/message_parts.go（新文件）
type PartKind string

const (
    PartReasoning PartKind = "reasoning"
    PartText      PartKind = "text"
    PartTool      PartKind = "tool"
)

type MessagePart struct {
    Kind      PartKind
    Text      string            // reasoning / text
    Tool      *ToolDisplayItem  // tool
    Reasoning *ReasoningItem    // reasoning 独立展示与展开状态
}

type ReasoningItem struct {
    Open      bool          // 用户是否手动展开本段思考
    Streaming bool          // 本段思考是否仍在流式接收中
    StartedAt time.Time     // 开始时间
    Duration  time.Duration // 耗时（完成时结算）
}

// ChatMessageItem 新增字段（chat.go 只加 1 行）：
//   Parts []MessagePart

// rebuildDerived 是 Parts → Text/Reasoning/Tools 的唯一同步点。
// 任何 append 之后必须调用；不得在其他地方写这三个字段。
func rebuildDerived(m *ChatMessageItem)
```

事件 → parts 映射（**这就是交错顺序的来源**）：

| 事件 | 写入规则 |
| --- | --- |
| `AppendReasoningStream(chunk)` | 末尾是 reasoning part → 追加并保持 Streaming；否则结束前序思考 Streaming，新建 reasoning part（默认收起） |
| `AppendTextStream(chunk)` | 结束前序思考 Streaming；末尾是 text part → 追加；否则新建 text part |
| `AppendToolStart(callID,…)` | 结束前序思考 Streaming；新建 tool part（同一 callID 复用原 part） |
| `AppendToolEnd(callID,…)` | 按 callID 定位 tool part，原地结算 |

**思考生命周期与展开状态独立规约**：
1. **独立展开态**：每个 `PartReasoning` 持有独立的 `Reasoning *ReasoningItem` 指针，用户点击展开或收起只修改当前思考片段的 `Reasoning.Open`，同轮内的多个思考卡互不联动、互不干扰。
2. **完成态结算（结束「正在思考」与扫光）**：思考卡处于流式运行中（`streaming == true`）的充分必要条件是 `r.Streaming == true && !m.Done`。一旦收到 `AppendTextStream` 或 `AppendToolStart`，说明模型已进入正文生成或工具执行阶段，前序思考片段的 `Streaming` 立即置为 `false`，文案从「正在思考」切换为「思考 · 持续了 N 秒」，扫光动画与流式尾部摘要立即停止。
3. **旧数据兼容**：当消息缺少 `Parts`（`len(m.Parts) == 0`）走 `renderLegacySegments` 时，无缝回退读写 `m.ReasoningOpen` 与 `!m.Done`。

「末尾不是同类就新建」这一条，正好把 `思考 → 文本 → 工具 → 文本` 的切换点固化成 part 边界。
工具执行**之后**的旁白因此独立成段，不会再被拼进开头那一段。

历史回填（`hydrateMessagesLocked`）按持久化顺序还原：assistant 消息先出 text part
（非空时）再出 tool parts，tool 结果按 `ToolCallID` 回填到对应 tool part——
这与模型历史本身的顺序一致，切走会话再回来也能恢复交错。

### 3.3 P1：折叠渲染

新增 `internal/ui/conversation_parts.go`，不改动既有的 `reasoningCard` / `toolCard` /
`renderMarkdown`，只负责**决定顺序与折叠边界**：

```
idx := 最后一个 text part 的下标
history   = Parts[:idx]      → 折叠区（保持原顺序）
visible   = Parts[idx]       → 常驻正文
following = Parts[idx+1:]    → 正文之后的行（如后台任务通知），常驻
idx == -1                    → 全部进折叠区，无常驻正文
```

**切分不变式（与 [math-rendering-spec.md](math-rendering-spec.md) §7.2 对齐）**：
按 §3.2「末尾是同类就追加」，连续正文必然合并成单个 text part，因此
`following` 只可能含非 text part。若将来允许连续 text part 相邻，必须把
`visible` 改为 `Parts[idx:]`，否则中间那段正文会被挤进折叠区。
`visible` 必须是完整 Markdown 渲染（含数学），不能退化成纯文本行——公式通常正落在这一段。

**折叠区收起时不得构建**：`history` 收起时**不调用 `renderMarkdown`**，沿用
`reasoningCard` 的既有模式（`conversation.go:605` 只在展开时建正文元素）。
原因：含公式的段落未命中缓存时布局成本 34 µs/条，一屏十几条会累积成几百 µs/帧。

**每个 text part 的 `done` 判定**：parts 落地后正文是多个独立 Markdown 视图，各自调用
`renderMarkdown` 时 `done` 必须为「轮次已结束（`m.Done`）**或** 该 part 不是最后一个 text part」。
否则历史段会跟着最后一帧一起走 Reveal，表现为「旧内容重新淡入」。

展开判定：

| 轮次状态 | 标题 | 默认展开 |
| --- | --- | --- |
| 运行中（`!m.Done`） | `工作中 N 秒` | 强制展开 |
| 完成 | `已工作 N 秒` | 收起（用户可点开，状态记在 `m.FoldOpen`） |
| 中断 / 失败 | `已停止` | 强制展开（保留异常上下文） |

工时：`ChatMessageItem` 新增 `TurnStartedAt time.Time`（`submitContent` 里赋值），
结束时用 `time.Since` 冻结为 `TurnDurationMs`。不跨包取 `TurnLoop` 内部计时，
避免与用量统计产生第二份事实。

**接缝只有一处**：`conversation.go:257-270` 的「推理卡 → 工具卡 → 正文」三段，
替换为一次 `app.renderAssistantParts(...)` 调用（约 6 行）。

---

## 4. 状态所有者与接口

| 状态 | 唯一所有者 | 写入入口 | 读者 |
| --- | --- | --- | --- |
| 流归属 | `loop.TurnLoop` | `WithParentTurn`（仅 `client.Chat` 调用点） | `model.StreamHandler` |
| 消息顺序 | `ChatMessageItem.Parts` | `AppendToolStart/End`、`AppendReasoningStream`、`AppendTextStream`、`hydrateMessagesLocked` | 折叠渲染、复制、快照 |
| 派生正文/推理/工具视图 | `rebuildDerived`（唯一同步点） | 同上 | `assistantTurnText`、复制操作、既有测试 |
| 折叠展开态 | `ChatMessageItem.FoldOpen` | 折叠标题点击 | 折叠渲染 |
| 工时 | `TurnStartedAt` / `TurnDurationMs` | `submitContent` / 轮次结束 | 折叠标题 |

不变式：

1. 只有 `ChatMessageItem.Parts` 能表达顺序；不得新增第二个有序结构。
2. `Text`/`Reasoning`/`Tools` 只在 `rebuildDerived` 内被赋值。
3. 历史落盘格式**不变**（仍写 `ModelMessage`），parts 是纯 UI 派生；不新增持久化字段。
4. `AppendToolEnd` 找不到 part 时的补建逻辑保留（原有中断兜底）。

---

## 5. 分阶段实施

### P0 流归属（立即可做，不碰 UI）

1. `stream_scope.go` 新增父轮标记。
2. `openai.go` 的 `emitText`/`emitReasoning` 增加 fail-closed 判定。
3. `loop.go` 单点打标。
4. 新增 `internal/model/stream_scope_test.go`：
   - 无标记 ctx → handler 零调用；
   - 有标记 ctx → handler 收到；
   - 同时有 agentScope + 父轮标记 → 只走 `OnScopedText`，`OnText` 为零。

验收：长轮次对话开头不再出现 `.md` JSON 数组；召回/提炼全程无正文增量。

> **实施顺序约束**（[math-rendering-spec.md](math-rendering-spec.md) §7.2-5）：
> 本节必须**先于或同时于**公式 P0 落地。否则在那串 JSON 污染进正文期间，
> 其中的 `$`、`\`、`_`、`^` 会被数学解析吞掉一部分，让现象看起来更严重。

### P1 有序 parts + 折叠

1. 新建 `internal/ui/message_parts.go`（类型、append 规则、`rebuildDerived`）。
2. 新建 `internal/ui/conversation_parts.go`（折叠渲染 + 展开判定）。
3. 新建 `internal/ui/message_parts_test.go`：
   - 事件序列 `思考→工具→文本→工具→文本` 产生 5 个 part 且顺序正确；
   - 工具后的旁白独立成段，不被并入首段；
   - `rebuildDerived` 后 `Text` 等于各 text part 按序拼接（空行分隔）。
4. 小接缝：`chat.go` 加 `Parts`/`FoldOpen`/`TurnStartedAt` 字段与 `submitContent` 赋值；
   `Append*Stream` 改为经 parts 写入；`message_actions.go` 的 hydrate 改为产出 parts。
5. 最后切换 `conversation.go` 的单处渲染接缝。

验收：一轮多步对话默认显示「已工作 N 秒 + 最终答复」；点开后过程按真实时序展开；
中断轮次强制展开并显示「已停止」。

### P2（可选，与页面显示线协调后再说）

- 连续同类只读工具聚合为摘要行（对应原版 `ConsecutiveSummaryGroup`）。
- 待办卡在过程流中默认隐藏（原版 `messageStreamShowTodos` 开关）。

本阶段**不承诺**排期：它直接改工具卡渲染，与页面显示线重叠最大。

---

## 6. 验证

```bash
cd apps/zcode-go
CGO_ENABLED=0 go build ./...
go test ./internal/model/ ./internal/core/loop/ ./internal/core/types/
go test ./internal/ui/ -run 'Parts|Fold|Hydrate'
go test -race ./internal/ui/ -run 'Parts|Fold'      # 新增并发写入路径
```

- P0 完成后跑一次真实长轮次对话，确认首屏无 `.md` 数组。
- P1 完成后导出折叠态/展开态两张快照（沿用 `conversation_tools_snapshot_test.go` 的导出方式）。
- 跨会话：发一轮 → 切走 → 切回，确认过程仍按原顺序展开。

---

## 7. 并行会话冲突避让

另有会话正在优化**页面显示**（`conversation.go` / `tool_cards.go` / `chat.go` 一带）。
本线的车道划分：

| 文件 | 热度 | 本线动作 | 说明 |
| --- | --- | --- | --- |
| `core/types/stream_scope.go` | 冷 | 新增函数 | 无重叠 |
| `model/openai.go` | 冷 | 2 处小改 | 无重叠 |
| `core/loop/loop.go` | 冷 | 1 行 | 无重叠 |
| `ui/message_parts.go` | 新 | 全部 | 本线独占 |
| `ui/conversation_parts.go` | 新 | 全部 | 本线独占 |
| `ui/*_test.go`（新增） | 新 | 全部 | 本线独占 |
| `ui/chat.go` | **热** | 极小接缝（字段 + 3 个 append 函数 + 1 处赋值） | 动手前 `ls -l --time-style=+%H:%M` |
| `ui/message_actions.go` | 中 | hydrate 一处 | 同上 |
| `ui/conversation.go` | **热** | 单处渲染接缝（~6 行） | **最后做**，见下 |

协调协议：

1. **P0 先独立落地**（三个冷文件），不受页面线影响，可立即提交。
2. **P1 先只写新文件 + 新测试**：新渲染函数用合成 `ChatMessageItem` 直接测，不依赖页面线的改动。
3. 切换 `conversation.go` 接缝前：`git status` 确认该文件无未提交改动 + `ls -l` 看 mtime；
   若有他人在改，等其落定或只做 `Edit`（绝不 `Write` 覆盖）。
4. 不 `gofmt -w` 整个 `internal/ui`，只格式化自己新增的文件。
5. 不改 `docs/ui-shell-handoff.md`、`docs/ui-component-consolidation-spec.md`
   ——那是页面线的交接文档。

---

## 8. 非目标

- 不改造会话持久化格式（`ModelMessage` 保持不变，parts 纯 UI 派生）。
- **历史里存的是正文原文（含 TeX 源码），不是渲染结果**；复制按钮复制的也是原文，
  与公式渲染无关（见 [math-rendering-spec.md](math-rendering-spec.md) §9）。
- 不做原版的虚拟列表 / workSegments 多段（guided user input）语义；单机版一轮一段。
- 不引入 `MessagePart` 到 Desktop/Web 协议层。
- 本次不处理 `known-issues-2026-11-19.md` 里记录的数据竞态（`IsStreaming` 无锁读写），
  除新增测试若触发 `-race` 再单独记一条。

---

## 9. 实施记录（2026-11-19 已完成 P0 + P1）

### 9.1 P0 流归属

> **2026-11-20 已被取代**：`WithParentTurn` 布尔标记已删除，父轮正文改由 ctx 里的
> `types.TurnSink` 承载（见下表与 [kernel-ui-decoupling-spec.md](kernel-ui-decoupling-spec.md) §3/§3.0）。
> 本文 §3.1 描述的 fail-closed 语义与「子代理优先」判定顺序**仍然有效**，
> 只是判据从「有没有父轮标记」换成「ctx 里有没有 sink」。
> 下表保留为 2026-11-19 的历史记录。

| 文件 | 改动 |
| --- | --- |
| `internal/core/types/stream_scope.go` | 新增 `WithParentTurn` / `IsParentTurn`（私有 ctx key） |
| `internal/model/openai.go` | `emitText`/`emitReasoning` 改为 fail-closed，且保持「子代理优先」判定顺序 |
| `internal/core/loop/loop.go` | `client.Chat(types.WithParentTurn(ctx), …)` 单点打标 |
| `internal/model/stream_scope_test.go`（新） | 4 个用例：无标记丢弃 / 有标记接收 / agentScope 优先 / nil 与空增量 |

**既有测试的语义修正**：`internal/model/openai_test.go` 的
`TestClient_StreamingAndToolCallCoalescing` 原本用裸 `context.Background()` 断言
「流式增量会写进 handler」，这在 fail-closed 下已不成立。改为显式
`types.WithParentTurn(...)`——测试断言的是父轮行为，就该用父轮 ctx。

#### 9.1.1 2026-11-20 迁移到 TurnSink

布尔标记只能回答「是不是父轮」，无法表达「这条流属于哪个会话哪一轮」，
也不能多订阅或断线重放。改法：

| 文件 | 改动 |
| --- | --- |
| `internal/core/types/events.go`（新） | `TurnEvent` / `TurnSink` / `SeqSink`（盖章 Seq/TurnID/At）/ `MultiSink` / `WithTurnSink` / `EmitTurnEvent(For)` |
| `internal/core/types/stream_scope.go` | 删除 `WithParentTurn` / `IsParentTurn`；保留 `WithStreamScope`（子代理归属，与轮次归属正交） |
| `internal/core/types/types.go` | 删除全仓未使用的 `SessionEvent`（职责已被 `TurnEvent` 覆盖） |
| `internal/model/openai.go` | `StreamHandler` 只剩 `OnScopedText` / `OnScopedReasoning`；父轮增量改 `EmitTurnEvent(ctx, EventText/EventReasoning, …)` |
| `internal/core/loop/loop.go` | `Chat(ctx, …)` 不再打标；入口发 `turn.started`，`defer` 统一发 `turn.finished`（覆盖全部返回路径） |
| `internal/ui/turn_events.go`（新） | UI adapter：`text.delta` / `reasoning.delta` → 既有渲染动作 |
| `internal/ui/chat.go` | `submitContent` 为每轮装 `SeqSink`；新增 `ModelClientFactory` 与 `IsStreamingSnapshot()` |
| `cmd/cli/main.go` | 每轮装 `SeqSink`，`text.delta` → stdout、`reasoning.delta` → 灰色输出 |
| `internal/agent/automation_runner.go` | **不装 sink**——这使 detached 轮次的正文天然静默 |

验收：`internal/core/types/events_test.go`、`internal/model/stream_scope_test.go`（改写）、
`internal/ui/turn_events_test.go`、`internal/agent/detached_stream_test.go`（定时任务不串台回归）。

### 9.2 P1 有序 parts + 折叠

| 文件 | 改动 |
| --- | --- |
| `internal/ui/message_parts.go`（新） | `MessagePart`/`PartKind`、append 规则、`rebuildDerived`、`lastTextPartIndex` |
| `internal/ui/conversation_parts.go`（新） | 折叠区渲染、`resolveAssistantFold`、按 parts 分发渲染 |
| `internal/ui/chat.go` | 新增 `Parts`/`FoldOpen`/`TurnStartedAt`/`TurnDurationMs` 字段；3 个 append 改走 parts；轮次起止计时 |
| `internal/ui/tool_events.go` | 写入 parts（`upsertToolStart/End`）后调用 `rebuildDerived` |
| `internal/ui/message_actions.go` | `hydrateMessagesLocked` 按持久化顺序产出 parts |
| `internal/ui/conversation.go` | 三段平铺 → 一行 `renderAssistantParts` 调用；`reasoningCard` 拆出 `reasoningCardText` 支持多段 |
| `internal/ui/message_parts_test.go`（新） | 8 个用例（顺序/合并/派生/兜底/幂等/边界） |
| `internal/ui/conversation_parts_test.go`（新） | 8 个用例（收起/运行中/失败/展开/交错顺序/兼容/回归/文案） |

### 9.3 实施中发现并修正的两处设计错误

1. **`isStreaming` 全局参数会污染历史轮次**。
   初版把 `app.IsStreaming` 传进折叠判定，导致「本轮流式期间所有历史消息都显示
   工作中并被强制展开」。运行态只能看 `m.Done`。
   回归用例：`TestFinishedTurnStaysFoldedWhileAnotherIsStreaming`。

2. **`AppendTextStream` 的继续/新段判定必须看追加前的末尾**。
   `appendText` 之后末尾**永远**是 text part，若在之后判断会永远认为「续写」，
   新段落被粘到上一段后面。改为追加前先取 `continues`。

### 9.4 验收结果

```bash
CGO_ENABLED=0 go build ./...                       # 通过
CGO_ENABLED=0 go test ./...                        # 全仓库无失败
CGO_ENABLED=1 go test -race ./internal/ui/ \
    -run 'TestParts|TestFold|TestMath|TestFinishedTurn'   # 通过
CGO_ENABLED=1 go test -race ./internal/model/      # 通过
```

端到端探针（真实 `ui.NewTesterWith` 渲染一帧）确认：
公式渲染成对象元素（`￼` 占位），`export PATH=$PATH:$HOME` 保持字面文本，
折叠区标题与最终正文在同一帧正确共存。
