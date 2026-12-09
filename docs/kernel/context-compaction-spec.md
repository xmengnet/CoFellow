# Go 版上下文压缩对齐规格（P1-1）

> 状态：**阶段 1–3 已实施**（历史分层 + 模型摘要 + reactive + 对话流提示）
> 对照实现：原版 TypeScript ZCode `apps/zcode-cli/packages/core/src/compact/` 与 `runtime/methods/compact*.ts`
> 适用范围：`apps/zcode-go` 的 TurnLoop、Agent session 持久化、Web/原生 UI 事件投影

## 0. 结论先行

> 2026-12-09 复核：§0 的第一张表是**落地前**的差距记录，保留作为设计依据；当前实现状态见下面第二张表。

落地前 Go 版的“上下文压缩”只有两种**本地裁剪**，没有任何模型参与：

| 能力 | 落地前的 Go | 原版 ZCode |
| --- | --- | --- |
| 清理旧工具输出 | `Microcompact`，**每次每步都会尝试** | `microcompact`，**默认关闭**，需显式开启 |
| 超预算处理 | `EnforceBudget` 直接丢中间消息 | 模型总结成 summary + 保留尾部原文 |
| 自动触发 | 固定预算 `MaxTokens` | `contextWindow - min(maxOutput,21k) - 13k` |
| 模型超窗 400 | 直接报错“上下文超出模型限制” | 压缩一次并重放当前 step |
| 原始历史 | 被压缩后就**被覆盖、永久丢失** | 只改 active chain，原始 transcript 保留 |

因此“借用原版”**不能只加一个摘要函数**；要按下面 §6 的顺序分阶段做，否则会出现“压完更差、还没法回看”的结果。

当前实现状态（2026-12-09）：

| 能力 | Go 现状 | 主要落点 |
| --- | --- | --- |
| 历史模型 | transcript（`Session.Messages`，append-only）+ 模型可见投影（`ProjectActiveContext` + `CompactBoundary`） | `internal/session/projection.go`、`internal/core/context/compact.go` |
| 清理旧工具输出 | `Microcompact`，**默认关闭**，独立阈值 `min(auto*0.9, auto-2000)`、保留最近 5 个工具批次组、省不到 256 token 回滚 | `internal/core/context/microcompact.go` |
| 自动压缩 | 有模型摘要时按阈值自动压缩；无摘要函数时降级为本地裁剪 | `internal/core/loop/loop.go`（`AutoCompactOn` 分支） |
| 模型超窗 400 | 压缩一次并重放当前 step（每 step 一次闩锁，连续 3 次快速回填熔断） | `internal/core/loop/loop.go` |
| 手动 `/compact` | 命令共用同一 `Compact` 核心 | `internal/command/catalog.go`、`internal/agent/service/compact.go` |
| 摘要消息 | `CompactSummary` 标记的系统消息，UI/Web 不当成真实用户气泡 | `types.NewCompactSummaryMessage` |
| 用户可见提示 | `context.compacted` 事件 → 桌面分隔行 / Web SSE 提示行 | `internal/ui`、`web/src` |

---

## 1. 原版真实规则（已从源码确认）

### 1.1 自动压缩阈值

```text
reserve   = min(modelMaxOutputTokens, 21_000)
effective = max(0, contextWindow - reserve)
threshold = max(0, effective - bufferTokens)      // bufferTokens 默认 13_000
触发条件  = tokenCount >= threshold               // 等于阈值也压缩
```

- 不是百分比。`thresholdPercent` 恒为 100，`thresholdPercentOverride` 不参与计算。
- 常用值：200k 窗口 → 166k；128k 窗口且输出 64k → 94k。
- tokenCount 的口径是“provider usage 基线 + 基线之后消息的本地估算”，没有 usage 时才整段估算。
- 本地估算：`ceil(字符数 / 3)`，字符包含 reasoning 文本、工具名和工具入参 JSON。

依据：`apps/zcode-cli/packages/core/src/compact/policy.ts:67`、`:84`、`:103`、`:148`，
`apps/zcode-cli/packages/core/src/runtime/methods/compact.ts:335`，
`apps/zcode-cli/packages/core/src/compact/manual.ts:106`。

### 1.2 每步执行顺序

每个外层 model step、在真正发请求之前，严格按这个顺序：

```text
1) microcompact（若启用）
2) evaluate rapid-refill
3) auto compact（若需要且未被熔断）
4) 请求前公告
5) 组装 provider request
6) 发请求
```

依据：`apps/zcode-cli/packages/core/src/runtime/methods/turn-loop.ts:142`、`:152`、`:190`。

### 1.3 什么时候不压缩

按顺序判断，任一命中就跳过：

1. `compact.enabled === false`
2. 历史不够：少于 2 个 assistant 起始轮次，或没有任何 assistant 消息
3. 连续压缩失败达到 3 次
4. token 低于阈值

前三项是“不该压”，第四项是“不需要压”。**rapid refill 熔断只在已经决定要压之后才检查**，不会误伤低上下文。

依据：`apps/zcode-cli/packages/core/src/compact/policy.ts:126`，
`apps/zcode-cli/packages/core/src/runtime/helpers/compact-selection.ts:148`，
`apps/zcode-cli/packages/core/src/runtime/methods/compact.ts:219`。

### 1.4 压缩区间与保留

- 消息按 **assistant 起始轮次**分组，不是按消息条数、也不是按工具结果条数。
- 同一条 assistant 消息产生的多个工具结果属于同一组，整组要么保留、要么一起被总结，因此不会切断 ToolCall/ToolResult。
- Auto / Reactive 默认保留**最后 1 组**；Manual 保留 0 组（全部总结）。
- 保留下限是“至少 1 组进入摘要”，即最多保留 `groups-1` 组。
- 没有“必须保留最新用户消息”的独立规则：最新用户消息只有在落在最后那一组时才保留。

依据：`apps/zcode-cli/packages/core/src/compact/rounds.ts:1`，
`apps/zcode-cli/packages/core/src/runtime/helpers/compact-selection.ts:31`、`:148`。

### 1.5 摘要请求

- 复用**当前会话模型**，没有单独降级到便宜模型。
- 请求 = 原始 context prefix + 被总结的历史 + 末尾一条 user 消息（压缩指令）。
- 工具目录与主循环保持一致（为了命中 prompt cache），但提示词强令“不要调工具”，且结果阶段一旦出现 tool call **直接判失败**，不执行、不审批。
- 输出上限 `min(模型 maxOutputTokens, 20_000)`；temperature/topP 不显式设置。
- 以隐藏流式发起，只有在内容块尚未提交时才允许降级一次非流式；已提交后禁止重放。

依据：`apps/zcode-cli/packages/core/src/runtime/methods/compact-active.ts:283`、`:421`、`:441`，
`apps/zcode-cli/packages/core/src/runtime/methods/compact-active-helpers.ts:80`、`:104`，
`apps/zcode-cli/packages/core/src/runtime/methods/compact-summary-model-request.ts:74`。

### 1.6 摘要文本格式

模型输出先 `<analysis>...</analysis>` 再 `<summary>...</summary>`；只保留 `<summary>` 内容，并把标签替换成 `Summary:`。
最终给模型的文本还会加固定开头（“本会话从上一段对话继续……”）以及“直接继续，不要确认摘要”的指令。

摘要本身要求覆盖：用户显式请求与约束、关键决策、涉及的文件/符号、遇到的错误与修复、当前进度、待办、下一步；
**用户提出的安全约束必须逐字保留**。

依据：`apps/zcode-cli/packages/core/src/compact/prompt.ts:1`、`:120`、`:148`。

### 1.7 持久化与回放

这是与 Go 现状差别最大的一点：

- 磁盘上**不删除**原始消息。压缩成功后**追加**一组记录：摘要消息 + `compaction` 边界 part + 提醒。
- 摘要消息 `role = user`，语义标记为 `compact_summary`：`uiVisibility: hidden`、`providerVisibility: visible`。
- 同时替换**内存中的 active chain**：`prefix → summary → 保留段 → 恢复提醒`。
- 冷启动/切换会话时，找最后一条有效的 compaction boundary，从边界之后重建 active chain，并按 `preservedSegment.head/tail` 把保留段插回摘要之后。
- 因此 UI 仍能看到全部历史，但模型只看到“摘要 + 保留段”。

依据：`apps/zcode-cli/packages/core/src/runtime/methods/compact-persistence.ts:287`、`:311`、`:366`，
`apps/zcode-cli/packages/core/src/runtime/methods/compact-active.ts:744`，
`apps/zcode-cli/packages/core/src/agent/session-history-hydrator.ts:434`，
`apps/zcode-cli/packages/core/src/agent/compact-session.ts:9`。

### 1.8 模型超窗（reactive）

- 识别超窗有两路：请求抛错，或非工具调用的终态 `finishReason` 命中超窗标记。
- 不限定 HTTP 400；任意状态只要错误码/文案命中即算。
- 触发后**压缩一次并重放当前 step**，不重新追加用户消息、不重跑工具，只重建 provider 投影。
- 每个 model step 最多一次 reactive；再次超窗直接报错。
- `finish_reason = length` / `max_tokens` **不走压缩**，先走“输出续写”，最多 3 次。

依据：`apps/zcode-cli/packages/core/src/runtime/helpers/model-errors.ts:252`，
`apps/zcode-cli/packages/core/src/runtime/methods/turn-model-step.ts:925`、`:950`，
`apps/zcode-cli/packages/core/src/runtime/methods/turn-output-token-continuation.ts:50`。

### 1.9 两套熔断不能合并

| 熔断 | 计数对象 | 阈值 | 何时清零 |
| --- | --- | --- | --- |
| rapid refill | 距上次成功压缩后完成的**工具批次** | 连续 3 次压缩都在不足 3 个工具批次内发生 | 有 3 个完整工具批次后，计数归零 |
| auto 连续失败 | 压缩**失败次数** | 3 次 | auto/reactive 成功、rewind、resume |

rapid refill 命中时抛“超窗 + compact_rapid_refill_breaker”，提示用户分块读大文件或新开会话；它**不做硬截断**。

依据：`apps/zcode-cli/packages/core/src/runtime/methods/turn-loop-state.ts:24`、`:181`，
`apps/zcode-cli/packages/core/src/compact/policy.ts:138`。

### 1.10 手动 `/compact`

与自动压缩共用同一核心函数，差异只有三点：独立 turn、保留 0 组、允许附带自定义摘要指令。压缩失败不会破坏会话。

依据：`apps/zcode-cli/packages/core/src/runtime/methods/compact.ts:46`、`:87`，
`apps/zcode-cli/packages/core/src/runtime/helpers/commands.ts:5`。

### 1.11 工具结果大小上限（独立于压缩）

原版在**工具结果序列化层**就限制大小，不是等压缩时才处理：

- 通用：`100_000` bytes，超限截断并追加 `[Tool output truncated by resultBudget: ...]`
- `Bash`：30,000 bytes（可落 artifact）
- `Read`：256 KiB

依据：`apps/zcode-cli/packages/core/src/tool/executor/result-serialization.ts:25`，
`apps/zcode-cli/packages/core/src/tool/handlers/bash.ts:600`，
`apps/zcode-cli/packages/core/src/tool/handlers/read.ts:603`。

---

## 2. Go 现状（落地前对照结论）

> 2026-12-09 复核：下表是**改造前**的对照记录，保留作为设计依据与回归检查项。
> 表中「影响」列的各条现在基本都已按 §6 的分阶段方案修掉（微压缩默认关 + 独立阈值、
> 按工具批次组保留、transcript/投影分离、reactive 压缩、`CompactSummary` 标记等），
> 具体落点见 §0 的第二张表与 §6 各阶段的「当前进度」说明。

| 位置 | 现状 | 影响 |
| --- | --- | --- |
| `internal/core/context/compact.go:62` | `Microcompact` 只在**总 token 超预算**时清旧工具输出，且**每次都会尝试** | 原版是“默认关闭 + 独立阈值 + 至少省 256 token 才生效” |
| `internal/core/context/compact.go:92` | `KeepRecentToolTurns` 实际按**工具结果条数**截断 | 同一轮并行工具会被拆开，语义与原版“工具批次组”不符 |
| `internal/core/context/compact.go:130` | 只固定保留末尾 4 条消息 | 原版按 assistant 轮次保 1 组；Go 可能留下孤立 tool 结果或丢掉整轮 |
| `internal/core/context/compact.go:146` | 丢中间消息后插入一条 `RoleUser` 提示 | 该提示会被当成真实用户输入渲染，并永久留在历史 |
| `internal/core/loop/loop.go:603` | 每步请求前调用 `EnforceBudget`，**无模型总结** | 长任务只能靠丢历史，信息损失不可逆 |
| `internal/agent/session/finish.go:118` | 压缩后的历史**整体写回** `rec.Messages` | 磁盘原历史被覆盖；切回会话也看不到旧内容 |
| `internal/session/sqlite_store.go:340` | 每次保存 `DELETE FROM messages` 再全量重插 | 没有 append-only，无法像原版那样“保留 transcript + 只截 active chain” |
| `internal/agent/session/errors.go:54` | 400 超窗仅翻译成错误卡片 | 没有“压缩一次再重试” |
| `internal/tools/bash/bash.go:76` | `bytes.Buffer` 全量收集 stdout/stderr | 单条输出无上限，大命令直接吃满窗口 |
| `internal/model/openai.go:460` | `max_tokens` 取静态配置 | 无法按剩余窗口动态收缩，原版正是靠这个减少压缩次数 |

> 历史注记（已过时，保留作为行文溯源）：本段原文曾写「`agent-orchestration-parity-spec.md`
> 已把 P1-1 标为待实施、`PROGRESS.md` 也写明模型总结式压缩仍待实施，本文与之一致，
> 不据此声称已完成」。2026-12-09 复核时两处引用都已更新：P1-1 在 §1 差距表里是**已完成**，
> 压缩文档自身状态是「阶段 1–3 已实施」，本文档据此改为已实施。

---

## 3. 设计决策（针对 Go 现状的取舍）

### 3.1 先补“无损”，再补“有损”

按收益/风险排序：

1. **工具结果上限 + `max_tokens` 预检**：无损，且能避免大多数超窗。
2. **reactive compact**：只在已经超窗时兜底，用户可感知，收益最直接。
3. **自动 summary compact**：替换现在的硬截断，需要新的历史模型。
4. **手动 `/compact`**：复用同一核心，最后接 UI。

### 3.2 历史模型：追加边界，不覆盖原文

Go 的 `Session.Messages` 目前既是“模型上下文”又是“UI 历史”，一个数组承担两种语义，所以只能覆盖。

**现状证据（已确认）**

- `Session.Messages` 是唯一历史字段（`internal/session/session.go:30`），SQLite 也只有一张 `messages` 表（`internal/session/sqlite_store.go:164`）。
- 执行路径直接把它当模型上下文：`submit.go:252` 复制整份 `sess.Messages` 作为 `historyBefore` 交给 `ExecuteTurn`。
- UI 直接把它当展示历史：`message_actions.go:295` 用 `sess.Messages` hydrate 全部气泡。
- 编辑重发/重试/分支按**数组下标**操作同一个数组：`message_actions.go:635`、`:689`、`:725`，`service/session_ops.go:97`，`session.go:181`。
- 搜索索引也读它：`internal/session/search_index.go:109`。

所以一旦压缩写回 `Messages`，就会**同时**改变模型可见上下文和用户可见历史，并且下标会整体偏移，编辑/分支/搜索全部受影响。

建议引入显式区分：

```go
type Session struct {
    Messages        []types.ModelMessage // 完整 transcript（append-only，UI 展示）
    CompactBoundary *CompactBoundary     // 最近一次有效断点
}

type CompactBoundary struct {
    ID                    string
    Summary               string
    SummaryMessageIndex   int
    LastSummarizedIndex   int
    PreservedFromIndex    int
    PreservedToIndex      int
    PreTokens             int
    PostTokens            int
    Trigger               string // auto | reactive | manual
}
```

- 模型请求前的历史由 `ProjectActiveHistory(sess)` 生成：boundary 之后 + 摘要 + 保留段。
- UI/快照默认读 `Messages`，不受压缩影响。
- 迁移时对旧会话做兼容：`CompactBoundary == nil` 时行为与现在完全一致。

### 3.3 三种可选改法

#### 方案 A：单一数组 + 起始下标（最小改动，可先落地）

不改字段结构，只让压缩“从数组头部丢”，并记录被丢弃的条数：

```go
type Session struct {
    Messages         []types.ModelMessage // 仍是唯一数组
    CompactedAway    int                  // 头部已压缩的条数（模型看不到）
    CompactSummaries []string             // 被压缩区间对应的摘要
}
```

- 模型上下文 = `CompactSummaries` + `Messages[CompactedAway:]`。
- UI/搜索/分支/编辑继续读整个 `Messages`。
- 优点：不改存储表、不改 UI 下标语义；风险集中在 `ProjectActiveHistory` 一个函数。
- 缺点：数组会持续增长；被压缩的原文无法从模型侧引用；多次压缩需要合并多段摘要。
- 适合：只想先止血“压完就丢原文”，不追求完整 transcript 语义。

#### 方案 B：transcript + active 双字段（推荐）

```go
type Session struct {
    Messages        []types.ModelMessage // 完整 transcript，append-only，UI/搜索/分支用
    ActiveContext   []types.ModelMessage // 仅模型可见：摘要 + 保留段
    CompactBoundary *CompactBoundary     // 最近一次有效断点
}
```

- 执行路径只读 `ActiveContext`；UI/快照/搜索/分支只读 `Messages`。
- 每次轮次结束：`Messages` 追加本轮新消息；`ActiveContext` 由 `ProjectActiveHistory` 重建。
- 优点：语义清晰，压缩不影响 UI、编辑、分支、搜索；等价于原版行为。
- 缺点：需要迁移存储（多一列 JSON 或独立表），并逐一改执行路径的读取点。
- 适合：真正要对齐原版“压缩后仍可回看旧内容”。

#### 方案 C：完整事件日志（最彻底，成本最高）

把每条消息作为 append-only 事件，`ActiveContext` 是纯投影。等价于原版 `MessageWithParts` + `compactBoundary`。

- 优点：天然支持 rewind、分支、冷恢复、压缩幂等。
- 缺点：要重写 SQLite 表结构、索引、导入迁移；与本轮任务范围不匹配。
- 建议：作为 P2，不在压缩 P1-1 内做。

### 3.4 无论选哪个方案都必须改的点

| 位置 | 现在 | 必须改成 |
| --- | --- | --- |
| `submit.go:252` | `historyBefore` 取完整 `Messages` | 取 `ProjectActiveHistory(sess)` |
| `agent/session/finish.go:118` | 压缩后整体覆盖 `rec.Messages` | 只更新 `ActiveContext`/`CompactedAway`，不动 transcript |
| `ui/message_actions.go:295` | hydrate 用 `sess.Messages` | 继续用 transcript（保持不变） |
| `ui/message_actions.go:626`/`:680`/`:718` | 用 `SourceIndex` 直接索引 `Messages` | 保持索引 transcript；若改用方案 B，需明确“UI 索引只对 transcript 有效” |
| `service/session_ops.go:94` | `TruncateAt` 直接切 `Messages` | 同时重算 `ActiveContext`（截断点之前的压缩必须失效） |
| `session.go:177` | `ForkSession` 按 `Messages` 下标复制 | 复制 transcript 后重建 `ActiveContext`；分支点若跨过压缩边界要显式处理 |
| `search_index.go:109` | 索引完整 `Messages` | 保持不变（搜索应覆盖原始历史） |
| `sqlite_store.go:340` | 每轮 `DELETE` 全量重插 | 方案 B 需新增 `active_context_json` 字段；方案 A 新增 `compacted_away` 计数 |

**不可省略的一条**：`TruncateAt` 和 `ForkSession` 必须让压缩状态失效或重新计算。否则用户编辑一条“压缩前”的消息后，模型上下文里还留着覆盖它的摘要，会出现“摘要说做过、实际没做”的错乱。

### 3.5 不照抄的三处

1. **不照抄“摘要请求带全量工具”**：Go 侧直接传空工具更安全，也省 token；原版带工具是为了缓存前缀，不是语义必需。
2. **不照抄“microcompact 默认关闭”**：Go 现有 microcompact 已上线，建议改成“默认开启 + 独立阈值”，否则会回退现有能力。
3. **不照抄 `thresholdPercentOverride`**：该字段在原版已失效；Go 不要引入。

---

## 4. 目标接口

```go
// internal/core/context/compact.go

type BudgetOptions struct {
    ContextWindow       int // 模型窗口；<=0 时用 MaxTokens 旧语义
    MaxOutputTokens     int // 请求的输出上限
    BufferTokens        int // 默认 13000
    KeepRecentGroups    int // 默认 1（auto/reactive）
    MicrocompactEnabled bool
}

// Decide 只判断，不修改历史。
func Decide(history []types.ModelMessage, opts BudgetOptions) Decision

// Compact 调用模型生成摘要；失败时返回错误，由调用方决定回退。
func Compact(ctx context.Context, history []types.ModelMessage, opts BudgetOptions,
    summarize Summarizer) ([]types.ModelMessage, *CompactBoundary, error)

type Summarizer interface {
    Summarize(ctx context.Context, messages []types.ModelMessage) (string, error)
}
```

关键约束：

- `Compact` 返回的切片**只用于本次请求**，不直接写回 `Session.Messages`。
- 摘要请求必须走 `context.WithValue` 的“静默 ctx”（无 TurnSink），避免摘要文本流进聊天。
- 摘要请求的工具列表为空，且结果里出现 tool call 一律判失败。

---

## 5. 验收场景

### 5.1 单元（`internal/core/context`）

1. 200k 窗口、输出 32k、buffer 13k → 阈值 166k；165,999 不触发，166,000 触发。
2. 128k 窗口、输出 64k → 阈值 94k（验证 21k 封顶，不是 32k）。
3. 少于 2 个 assistant 轮次 → 不压缩。
4. 连续失败 3 次 → 第 4 次直接跳过，不再请求模型。
5. 摘要返回空文本 → 报“生成摘要失败”，不写入任何历史。
6. 摘要返回 tool call → 判失败，且工具不被执行。
7. 并行工具（同一 assistant 发起 3 个 tool call）→ 分组后整组保留或整组总结，不出现悬空 ToolResult。
8. 压缩后历史仍超阈值 → 标记 `willRetrigger`，但本次不丢消息。

### 5.2 集成（`internal/core/loop`）

9. 构造超阈值历史 → 第一次模型请求前发生压缩，请求里的 messages 以摘要开头、保留段结尾。
10. 模型返回 400 `context_length_exceeded` → 压缩一次后重放当前 step 成功（fake model 第二次正常）。
11. 同一 step 连续两次超窗 → 第二次直接报错，不再压缩。
12. `finish_reason = length` → 走续写，不触发压缩。
13. 连续 3 次压缩都发生在不足 3 个工具批次内 → 第 4 次熔断，错误信息含“分块读取/新开会话”提示。

### 5.3 持久化（`internal/agent/session`、`internal/session`）

14. 压缩后重新加载会话：`Messages` 仍含完整旧消息；`ProjectActiveHistory` 只含摘要 + 保留段。
15. 旧会话（无 boundary）加载后行为与改造前一致。
16. 压缩写入失败 → 内存历史不变，下一轮仍可用旧历史。

### 5.4 运行时（桌面/Web）

17. 压缩成功后，聊天流不出现“摘要气泡”；只出现一条分隔提示（可后置）。
18. 压缩进行中可停止；停止后不提交半条摘要。
19. 上下文容量圆环在压缩完成后立即回落。

---

## 6. 分阶段实施

### 阶段 1：无损防线（改动小、可独立合并）

- 工具结果序列化上限：通用 100KB；`bash` 30KB；`read` 保持行数上限。
- 请求前 `max_tokens` 预检：`min(配置值, contextWindow - 估算输入 - 1000)`。
- microcompact 改为独立阈值：`min(autoThreshold*0.9, autoThreshold-2000)`，保留最近 5 个**工具批次组**，节省不足 256 token 则回滚。
- 修正 `KeepRecentToolTurns` 语义：按 assistant 起始的批次组计数。

验收：`internal/tools` 与 `internal/core/context` 单测；不触碰历史模型。

### 阶段 2：reactive compact

- 在 `loop.go` 的 `client.Chat` 错误分支识别超窗（错误码 + 文案）。
- 每个 step 一个 `reactiveAttempted` 闩锁；成功后重建请求重放一次。
- 压缩失败 → 返回原错误，不改现有错误卡片文案。
- 加入 `rapid refill` 计数（按工具批次）。

验收：5.2 的 10–13；需要 fake model 支持“第一次 400、第二次成功”。

### 阶段 3：自动 summary compact

- 引入 `CompactBoundary` 与 `ProjectActiveHistory`。
- 替换 `EnforceBudget` 的“丢中间”分支；保留旧函数作为模型不可用时的降级。
- 摘要 prompt 对齐 §1.6；摘要消息 `Role = User` + 特殊标记，避免被 UI 当真实用户气泡。
- 压缩后 `willRetrigger` 只做标记，不立刻二次压缩。

> 当前进度（2026-11-25）：历史分层（方案 B）已落地——`Session.Messages` 是 append-only
> transcript，`Session.ActiveContext` 是模型可见投影，`CompactBoundary` 按消息 ID 定位。
> TurnLoop 触发预算裁剪时只写边界与投影，不再覆盖 transcript；截断/分支会让压缩失效。
>
> 已接入模型摘要：`internal/agent/summarizer.go` 用当前模型、空工具、无 TurnSink 的静默
> 调用生成摘要；返回 tool call 一律判失败。摘要失败自动回退本地裁剪，不中断用户轮次。
>
> 已接入 reactive：模型报超窗时压缩一次并重放当前 step（每 step 一次闩锁），
> 基于「真正发给模型的完整历史」压缩，预算按 60% 收紧；连续 3 次快速回填触发熔断。
>
> 已接入用户可见提示：`context.compacted` 事件 → 原生 UI 分隔行 / Web SSE 白名单 + 提示行。

> 当前进度（2026-12-09 复核）：阶段 3 与阶段 4 的持久化、UI 部分均已完成。
> `Session.Messages` 只追加不重写（`sqlite_store.go` 保存时按会话整体重插，但内存里的
> transcript 语义是 append-only，压缩只写 `CompactBoundary` 与投影）；手动 `/compact`
> 走 `internal/agent/service/compact.go` 的同一核心；桌面与 Web 都按 `CompactSummary`
> 标记过滤摘要气泡并渲染分隔提示。剩下的差异只有「摘要 prompt 文本细节」这类打磨项。

验收：5.1 + 5.2 + 5.3 全部；需迁移测试。

### 阶段 4：持久化与 UI

- `SessionStore` 改为 append-only 或“transcript + boundary”双写；迁移旧数据。
- 原生 UI 与 Web 快照过滤 `compact_summary` 气泡，渲染分隔提示。
- 手动 `/compact` 命令共用 `Compact`。

验收：5.3 + 5.4；冷启动、切会话、分支/回退各跑一遍。

---

## 7. 风险与不做的事

- **不要**在阶段 1/2 就改 `Session.Messages` 语义：会同时影响分支、编辑重发、搜索索引与 UI 快照。
- **不要**在没有 boundary 的情况下启用 summary compact：压完就丢原文，用户无法回溯。
- **不要**把 rapid refill 与连续失败合并成一个计数器：两者语义不同，合并会误熔断。
- **不要**把 `finish_reason = length` 当成输入超窗：会误压缩一次正常的输出截断。
- **不要**在摘要 prompt 里声称“必须保留全部工具输出”：摘要是有损的，关键内容应走 artifact/transcript 引用。
