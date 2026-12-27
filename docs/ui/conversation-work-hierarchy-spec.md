# 对话过程三级折叠规范（对齐原版 ZCode 4.0）

> 状态：**已实施**（2026-12-02 三端接线；2026-12-09 复核更新）。§2 的「现状」小节是落地前
> 的对照记录，当前实现见 §2 各端小节的「实施后」段落。
> 对照基准：原版 ZCode 4.0（`/home/user/VSCode/ZCode`，2026-12 版本）。
> 影响面：桌面 Go 自绘（`internal/ui`）、Web（`web/src/features/Conversation`）、
> 手机（`mobile/app/chat/[id].tsx`）。

---

## 0. 结论

原版 4.0 把「一轮对话的过程」从**两级**改成了**三级**：

```text
已工作 57 分 14 秒 ⌄                 ← 轮级：整轮过程收纳
  ├─ 思考 持续了几秒                  ← 单条：思考行（可展开看正文）
  ├─ 三个问题我并行排查一下。          ← 中途旁白（正文，不折叠）
  ├─ 已执行 Check repo layout         ← 单条：工具摘要行（可展开看命令/输出）
  ├─ Explore Find desktop image…      ← 子智能体行（分组边界，独立成行）
  ├─ 已执行 35 命令 ⌄                 ← 分组级：连续同类工具合并
  │    ├─ 已执行 Find mygo drop API
  │    ├─ 思考 持续了几秒
  │    ├─ 已执行 Read composer image test patterns
  │    └─ …（组内可滚动）
  └─ 已执行 Grep existing file:// handling
```

CoFellow 三端目前都停留在原版**旧版**的两级结构（「已工作 N 秒」+ 内部平铺），
其中手机端差距最大：工具是完整卡片、思考全文常驻、没有分组统计，35 条命令
要滚十几屏才能看完。

**关键判断：分组是纯展示层派生，不需要改内核协议。** 原版的分组函数
`groupConsecutiveAssistantSummaries` 就是 UI 侧纯函数，输入是已有序的行列表。
CoFellow 三端都已有有序 parts/blocks，可以直接在展示层补这一层。

---

## 1. 原版 4.0 的三级结构

### 1.1 轮级：「已工作 N」

代码锚点：

| 职责 | 位置 |
| --- | --- |
| 折叠头组件 | `packages/ui/src/v4/ConversationTurnGroup.tsx` → `AssistantHistoryStatus`（约 544–640 行） |
| 文案 | `chat.history.workedFor` = `已工作 {duration}`；运行中 `chat.history.workingFor`；中断 `chat.history.stopped` |
| 工时格式化 | `packages/ui/src/v4/conversationWorkDuration.ts` → `formatConversationWorkDuration`（最多两段，如「57 分 14 秒」） |
| 默认展开 | `conversationTurnWorkSegments.ts` → `assistantHistoryDefaultOpen` |

行为规则：

1. **运行中不显示折叠头**：`shouldShowHistoryStatus = !turnRunning && workStatus.state !== "running"`，
   运行中只显示 `ChatLoading`，过程内容强制展开（`open = turnRunning || …`）。
2. **完成态默认收起**：只有三种情况默认展开——
   - 异常终态（`completedInterrupted` / `failed`）强制展开，保留中断/失败上下文；
   - 最后一轮仍在运行；
   - 整轮只有一段工作且没有最终正文（否则用户看不到任何内容）。
3. **工时来源**：`header.activeMs` 优先，其次 `endedAt - startedAt`，运行中才用
   `nowMs - startedAt`；历史轮次不能吃当前时钟，否则「已工作」会随时间增长。
4. **多工作段**：一次 turn 内用户插话（guide）会切成多个工作段，每段各自一个
   「已工作 N」头；段边界由 CLI 下发的 `header.workSegments` 裁决，UI 不自行推断。
5. **后台唤醒独立轮次**：子代理/后台任务完成后在父会话空闲时触发的唤醒，
   拥有独立的轮次边界与「已工作 N」折叠段：
   - CoFellow 落盘的唤醒消息显式带 `Synthetic=true, WakeTurn=true`（SQLite `wake_turn` 列），
     绝不与轮内注入的后台通知（`Synthetic=true, WakeTurn=false`）混淆；
   - 实时路径与 `hydrateMessages` 都以它为新轮边界：先 `flush()` 收尾上一轮并冻结工时，
     再插入 `RoleSystem` 提示行（「子智能体任务完成，继续处理结果」，不渲染用户气泡），
     后续 assistant 聚合成独立的下一轮，`turnStartedAt` 取唤醒消息自身的 `CreatedAt`；
   - 该轮 `TurnDurationMs` 只算唤醒后的工时，不继承上一轮用户提问时间，也不把等待后台任务的
     间隔计入工时；上一轮的正文、折叠段和工时保持冻结不变。
6. **CoFellow `TurnDurationMs` 落盘一致性**：实时收尾（`onSubmissionFinished`）优先取
   `done.Outcome.Detail.DurationMs`（与 `turn_usages.durationMs` 同源）冻结到消息上；
   `applyTurnUsagesToMessages` 绑定时按每轮自身起点（`TurnStartedAt`）划定时间窗口，
   `RoleSystem` 提示行切断上一轮 `lastUser` 继承；`turnElapsed()` 只在 `!m.Done` 时吃当前时钟。

### 1.2 分组级：「已执行 N 命令」

代码锚点：

| 职责 | 位置 |
| --- | --- |
| 分组派生 | `packages/ui/src/v4/conversationAssistantWorkItems.ts` → `groupConsecutiveAssistantSummaries` |
| 统计文案 | 同文件 → `formatAssistantSummaryStatistics` |
| 组头图标 | 同文件 → `getAssistantSummaryIconItem` |
| 组组件 | `packages/ui/src/ToolCallBlocks/ToolSummaryRow.tsx` → `ConsecutiveSummaryGroup` |
| 渲染接入 | `ConversationTurnGroup.tsx` → `ConversationAssistantWorkContent`（约 280–370 行） |

**分组条件**（连续才合并，遇到边界立即断开）：

- 参与合并：`reasoning` 行 + 可归类工具行（`explore` / `run` / `change` / `session`）。
- 边界（不参与合并，独立成行）：正文、子智能体（`agentToolCall`）、
  Workflow 工具、未归类工具、`pendingApproval` 工具。
- 组内少于 2 项时不渲染组头，直接渲染单条。

**工具分类**（`resolveAssistantSummaryToolCategory`）：

| 类别 | 判定 | 组头文案（完成态） |
| --- | --- | --- |
| `explore` | `file-read` / `search` / `web-fetch` / `explore` family | 已探索 N 项 |
| `run` | `shell` / `node-repl` / CUA 工具 | 已执行 N 命令 |
| `change` | `file-write` family | 已修改 N 个文件（按去重路径计数） |
| `session` | 会话工具（TodoWrite 等） | 计入 `run` 计数 |
| `null` | Workflow、子智能体、未归类 | 不参与分组 |

**组头文案**：按 `explore`、`run`、`change`、`unresolved` 顺序拼接非零项，
分隔符 `chat.summaryGroup.separator`（中文「，」）；全为零（只有思考）时显示
`chat.summaryGroup.reasoning` =「思考」。

**组头图标**：从组内工具行选一个代表图标，优先级
CUA（0）> node-repl（1）> change（2）> run（3）> explore（4）。

**组内布局**：

- 左侧导线：`before:border-l`，与组头文字对齐；
- 最大高度：`max-h-[calc(16lh+30*var(--spacing))]`，超出后组内滚动；
- 组内思考行隐藏自己的导线与缩进，避免双层边界；
- 组头在收起时显示统计，展开后仍显示统计（不是「收起时显示摘要」）。

**运行中的组头**：整轮尾组仍在运行时，组头用扫光动画 + 最后一条活动项的
实时摘要（`QueuedSummaryContent`），结构闭合后切换为统计文案。

### 1.3 单条级：「已执行 <标题>」

代码锚点：

| 职责 | 位置 |
| --- | --- |
| 单行摘要外壳 | `packages/ui/src/ToolCallBlocks/ToolSummaryRow.tsx` → `ToolSummaryRow` |
| 执行类工具 | `packages/ui/src/ToolCallBlocks/renderers/execute.tsx` |
| 思考行 | `packages/ui/src/components/ai-elements/reasoning.tsx`（约 320–350 行） |

**工具摘要行结构**（单行，不是卡片）：

```text
[图标] 已执行  Check repo layout                    [chevron]
        ↑kindLabel ↑primaryText（description/title）
```

- `kindLabel`：`chat.toolCall.execute.ran` =「已执行」/「执行中」/「执行失败」；
- `primaryText`：工具标题（`description` 优先，其次 `title`/`kind`）；
- `secondaryText`：命令/路径/查询等参数摘要，展开后隐藏（避免与详情重复）；
- 展开后显示详情卡片：命令 + 输出（`ExecuteCommand` + `ExecuteOutput`）；
- 无 `description` 的旧调用回退为「已执行 + 命令原文」。

**思考行结构**：

```text
[图标] 思考  持续了几秒                              [chevron]
```

- 文案：`chat.reasoning.thought` =「思考」+ `chat.reasoning.durationFewSeconds`
  =「持续了几秒」/ `chat.reasoning.durationSeconds` =「持续了 {seconds} 秒」；
- 运行中未展开时显示「正在思考」扫光；
- 展开后显示思考正文。

### 1.4 运行中 vs 完成态

| 状态 | 轮级 | 分组级 | 单条级 |
| --- | --- | --- | --- |
| 运行中 | 不显示「已工作」头，只显示 ChatLoading | 尾组扫光 + 实时摘要 | 平铺，工具行显示「执行中」 |
| 完成 | 「已工作 N」可折叠，默认收起 | 统计文案，可展开 | 「已执行」摘要行，可展开详情 |
| 中断/失败 | 「已停止」/「本轮失败」，强制展开 | 统计文案 | 保留失败状态 |

---

## 2. CoFellow 三端现状

### 2.1 桌面（Go 自绘）

代码锚点：

| 职责 | 位置 |
| --- | --- |
| 过程折叠 | `internal/ui/conversation_parts.go` → `renderAssistantParts` / `renderFoldedSection` |
| 折叠标题 | 同文件 → `resolveAssistantFold`（「工作中 N 秒」/「已工作 N 秒」/「已停止」/「本轮失败」） |
| 单条渲染 | 同文件 → `renderPart`（思考卡 / 工具卡 / 旁白） |
| 工具卡 | `internal/ui/tool_cards.go`（Bash 卡、搜索卡、查阅卡等） |

现状：

- **两级**：「已工作 N 秒」折叠区 + 内部平铺；没有「已执行 N 命令」分组。
- **工具卡是完整卡片**：Bash 卡已有「已执行 + description」摘要行（`terminalActionLabel`），
  但搜索卡、查阅卡、通用工具卡仍是带图标/标题/状态的完整行，不是统一的单行摘要。
- **思考卡**：「思考 · 持续了 N 秒」折叠卡，与单条级接近。
- **运行中**：平铺 + 底部「工作中 N 秒」实时行。
- **折叠收起时不构建内部元素**（spec §3.3 硬要求），这一点必须保留。

### 2.2 Web

代码锚点：`web/src/features/Conversation/MessageItem.tsx` → `AssistantMessage`。

现状：

- **完成态**：思考块（`ReasoningBlock`）常驻在折叠区**外**；工具折叠为
  「调用了 N 个工具 (duration)」一行，展开后平铺 `ToolCallRow`。
- **流式态**：全部平铺 + `WorkingStatusRow`。
- **单条工具行**：`ToolCallRow` 已是单行摘要（状态图标 + 动作词 + 参数 + 时长 + chevron），
  展开看输入/输出——这一点最接近原版单条级。
- **缺**：分组级；思考行没有收进折叠区；折叠头文案与桌面/手机不一致。

### 2.3 手机

代码锚点：`mobile/app/chat/[id].tsx` → `AssistantRow`（约 2830–2920 行）、
`ReasoningBlock`（约 3035 行）、`ToolCard`（约 3159 行）。

现状：

- **两级**：「已工作 N 秒」折叠头 + 内部平铺。
- **思考**：`ReasoningBlock` 显示「思考过程」标题 + **全文常驻**，没有折叠。
- **工具**：`ToolCard` 是完整卡片（圆角 10、边框、背景、工具名 + 状态 + chevron），
  Bash 用 `BashCard`；展开看输入/输出。
- **无分组**：35 条命令 = 35 张卡片。
- **折叠头**：只有「已工作 N 秒」，没有中间层。

### 2.4 实施后状态（2026-12-09 复核）

上文 §2.1–2.3 是落地前的对照记录，保留作为差异依据。当前桌面与手机已实现分组级，
Web 仍只有单条级（分组级未做）：

| 端 | 分组派生 | 渲染入口 |
| --- | --- | --- |
| 桌面 | `groupWorkParts` / `renderWorkGroup`（纯函数 + 组状态 `WorkGroupOpen`） | `internal/ui/conversation_parts.go` |
| 手机 | `mobile/src/chat/work-groups.ts`（`buildWorkItems`/`formatGroupStatistics`） | `mobile/app/chat/[id].tsx` 三级结构渲染 |
| Web | 单条 `ToolCallRow` 已是单行摘要；分组级仍缺，折叠头文案与桌面/手机未统一 | `web/src/features/Conversation/MessageItem.tsx` |

三端共同的分组规则（§5.1）已落到桌面的 `groupWorkParts` 与手机的 `work-groups.ts`，
两者同构：连续 thinking + 可归类工具合并，正文/子智能体/未归类工具是硬边界，
连续可合并项少于 2 条时退化为单条。

---

## 3. 差异对照

| 维度 | 原版 4.0 | 桌面 Go | Web | 手机 |
| --- | --- | --- | --- | --- |
| 轮级折叠头 | 已工作 N（运行中不显示） | 已工作 N（运行中显示「工作中 N 秒」） | 调用了 N 个工具 (duration) | 已工作 N（运行中显示「工作中 N 秒」） |
| 分组级 | 已执行 N 命令 / 已探索 N 项 / 已修改 N 个文件 | 无 | 无 | 无 |
| 单条工具行 | 单行摘要 + 展开详情 | Bash 有摘要行，其余完整卡片 | 单行摘要 + 展开详情 | 完整卡片 |
| 思考行 | 思考 持续了几秒（可展开） | 思考 · 持续了 N 秒（可展开） | 深度思考 (N 字) 常驻折叠外 | 思考过程 + 全文常驻 |
| 组内滚动 | 有（16lh 上限） | 无 | 无 | 无 |
| 分组边界 | 正文/子智能体/未归类工具断开 | — | — | — |
| 运行中 | 平铺 + ChatLoading | 平铺 + 工作中 N 秒 | 平铺 + WorkingStatusRow | 平铺 + 工作中 N 秒 |
| 完成态默认 | 收起（异常终态强制展开） | 收起（异常终态不强制展开） | 收起 | 收起 |

---

## 4. 手机端为什么体验最差

1. **信息密度低**：`ToolCard` 是完整卡片（边框 + 背景 + 工具名 + 状态），
   一屏只能放 2–3 张；35 条命令要滚十几屏。
2. **没有分组统计**：用户无法一眼看出「这轮到底做了什么」，只能逐张卡片扫。
3. **思考全文常驻**：`ReasoningBlock` 直接铺开思考正文，长思考会占满屏幕，
   把真正的工具执行结果推到很远。
4. **没有单行摘要**：工具名 + 参数不在同一行，扫读成本高；原版是
   「已执行 + 一句话标题」的单行。
5. **折叠头无层级**：展开后是长列表，没有「已执行 N 命令」中间层可以逐组展开。
6. **组内无滚动上限**：长组展开后整页被撑长，回到顶部/底部成本高。

---

## 5. 修改方案

### 5.1 共同的分组派生规则（三端同构）

先定义一份与平台无关的规则，三端各自实现（Go / TS），逻辑保持一致：

```text
输入：一轮内按真实到达顺序排列的 parts（reasoning / text / tool / subagent）
输出：渲染项列表，每项是 single 或 group

遍历 parts：
  - text（中途旁白）→ 边界，single
  - subagent / Agent 工具 → 边界，single
  - 未归类工具 / pendingApproval → 边界，single
  - reasoning → 可合并项
  - 可归类工具（explore/run/change/session）→ 可合并项
  - 连续的可合并项累积成 group；遇到边界立即断开
  - group 内少于 2 项 → 退化为 single
```

**CoFellow 工具分类映射**（工具名是 snake_case）：

| 类别 | CoFellow 工具名 |
| --- | --- |
| `explore` | `read` / `read_file` / `glob` / `grep` / `search` / `web_fetch` / `WebSearch` / `web_search` / `list_files` |
| `run` | `bash` / `terminal` / `node_repl` / CUA 工具 |
| `change` | `write` / `write_file` / `edit` / `edit_file` / `apply_patch` |
| `session` | `TodoWrite` / `todo_write`（计入 run 计数） |
| 边界 | `Agent` / `Task` / `subagent` / `EnterPlanMode` / `ExitPlanMode` / `AskUserQuestion` / Workflow 工具 |

**组头文案**（中文，与桌面现有文案风格一致）：

- 只有思考：「思考」
- 有执行：`已执行 N 命令`（run + session 计数）
- 有探索：`已探索 N 项`
- 有修改：`已修改 N 个文件`（按去重路径）
- 混合：按「探索、执行、修改」顺序用「，」拼接

**单条摘要行**（三端统一结构）：

```text
[图标] 已执行  <标题>                    [chevron]
```

- 标题优先级：`description` > `title` > 命令/路径/查询摘要；
- 展开后显示详情（命令 + 输出 / 文件 diff / 搜索结果）；
- 思考行：「思考 持续了几秒」/「思考 持续了 N 秒」，展开看正文。

### 5.2 P0：手机端（收益最大，先做）

文件：`mobile/app/chat/[id].tsx`、`mobile/src/chat/history.ts`。

1. **新增纯函数 `groupWorkParts(parts)`**（放 `mobile/src/chat/history.ts` 或新文件
   `mobile/src/chat/workGroups.ts`），按 5.1 规则把 `RowPart[]` 折叠成
   `WorkRenderItem[]`（single / group）。纯函数 + 单测，渲染层不各算一遍。
2. **组头组件 `WorkGroup`**：
   - 单行：图标 + 统计文案 + chevron；
   - 展开后：左侧导线 + 组内单行摘要列表；
   - 组内最大高度（约 16 行）+ 内部滚动，避免撑长整页。
3. **单条工具行改为摘要行**：
   - 新增 `ToolSummaryRow`（单行：图标 + 「已执行」+ 标题 + chevron）；
   - 点击展开详情（复用现有 `ToolCard` 的详情部分，或把 `ToolCard` 拆成
     `ToolSummaryRow` + `ToolDetail`）；
   - Bash 保留 `BashCard` 的详情，但收起态用摘要行。
4. **思考行改为单行**：
   - `ReasoningBlock` 改为「思考 持续了几秒」+ chevron，展开看正文；
   - 运行中未展开时显示「正在思考」。
5. **折叠头保持**：「已工作 N 秒」不变；运行中仍默认展开。
6. **性能**：组内不要嵌套 `FlatList`/`VirtualizedList`；组内项数量有限
   （单组通常 < 50），用普通 `View` + `ScrollView` 即可。

验收：35 命令轮次，收起态一屏内看到「已工作」「已执行 35 命令」两级；
展开组后单行摘要可扫读；单条展开看输出；思考默认收起。

### 5.3 P1：桌面端

文件：`internal/ui/conversation_parts.go`、`internal/ui/tool_cards.go`。

1. **新增 Go 纯函数 `groupWorkParts`**（建议放 `internal/ui/work_groups.go`），
   输入 `[]MessagePart`，输出 `[]WorkRenderItem`；配 `_test.go` 覆盖：
   - 连续工具合并；
   - 正文/子智能体/未归类工具断开；
   - 单条退化；
   - 统计计数（run/explore/change 去重）。
2. **`renderFoldedSection` 内部按组渲染**：
   - 组头：图标 + 统计 + chevron，可点击展开/收起；
   - 组内：左侧导线 + 单行摘要；组内滚动用现有 `ui.Scroll`；
   - 收起时**不构建**组内元素（保持 spec §3.3 硬要求）。
3. **统一工具卡为摘要行 + 展开详情**：
   - Bash 已有摘要行，保留；
   - 搜索卡、查阅卡、通用工具卡改为单行摘要（「已执行/已探索/已修改 + 标题」），
     展开后显示原有详情；
   - 注意：`tool-output-and-diff-review-spec.md` 里的 Diff 审查卡是特例，
     保持完整卡片，不参与摘要化。
4. **思考卡**：保持现有「思考 · 持续了 N 秒」折叠卡，与单条级一致。

验收：桌面端 35 命令轮次，收起态看到「已工作」「已执行 35 命令」；
展开组后单行摘要；单条展开看输出；折叠收起时无内部元素构建（性能回归测试）。

### 5.4 P2：Web 端

文件：`web/src/features/Conversation/MessageItem.tsx`、`ToolCallRow.tsx`。

1. **完成态**：思考块收进折叠区（不再常驻折叠外）；折叠区内部改为分组结构，
   组头文案与桌面/手机一致。
2. **流式态**：保持平铺 + `WorkingStatusRow`，但工具行用单行摘要（已有）。
3. **分组纯函数**：与手机端同构（TS），可考虑抽到 `web/src/lib/workGroups.ts`
   与 `mobile/src/chat/workGroups.ts` 两份同构实现；暂不引入跨工程共享包。
4. **折叠头文案**：从「调用了 N 个工具 (duration)」改为「已工作 N」，
   与桌面/手机统一。

验收：Web 端完成态看到「已工作 N」+「已执行 N 命令」；思考默认收起；
单条展开看输入/输出。

---

## 6. 数据与协议前提

**不需要改内核协议。** 分组所需信息三端都已有：

| 信息 | 桌面 | Web | 手机 |
| --- | --- | --- | --- |
| 有序 parts | `ChatMessageItem.Parts` | `turn.blocks` | `row.parts` |
| 工具名 | `ToolDisplayItem.ToolName` | `ToolStepItem.name` | `ToolView.name` |
| 工具输入 | `ToolDisplayItem.Input` | `ToolStepItem.input` | `ToolView.input` |
| 工具状态 | `ToolDisplayItem.State` | `ToolStepItem.status` | `ToolView.status` |
| 工时 | `TurnDurationMs` | `turn.durationMs` | `row.durationMs` |
| 思考时长 | `ReasoningItem` 已有 | `block` 无时长（需补） | `RowPart` 无时长（需补） |

**唯一需要补的数据**：思考行的「持续了几秒」。

- 桌面：`ReasoningItem` 已有流式状态，可记录开始/结束时间；
- Web / 手机：`RowPart` 的 reasoning 片段目前只有 `text`，需要补
  `startedAt` / `endedAt`（或 `durationMs`）。这是**展示层字段**，由前端在
  流式事件到达时记录即可，不需要内核改协议；历史消息没有时长时回退为
  「思考」不带时长（原版也是 `duration === undefined` 时只显示「思考」）。

---

## 7. 验收标准

### 7.1 手机端（P0）

- [ ] 35 命令轮次，收起态一屏内看到「已工作 N」+「已执行 35 命令」；
- [ ] 展开组后，每条命令是单行摘要（图标 + 已执行 + 标题），可扫读；
- [ ] 单条命令展开后能看到命令与输出；
- [ ] 思考默认收起为「思考 持续了几秒」，展开看正文；
- [ ] 组内超过约 16 行时内部滚动，不撑长整页；
- [ ] 运行中仍平铺 + 「工作中 N 秒」，不显示分组统计（或显示扫光组头）。

### 7.2 桌面端（P1）

- [ ] 同上；
- [ ] 折叠区收起时不构建内部元素（性能回归测试）；
- [ ] Diff 审查卡保持完整卡片，不被摘要化；
- [ ] 子智能体行独立成行，不被并入工具组。

### 7.3 Web 端（P2）

- [ ] 完成态思考收进折叠区；
- [ ] 折叠头文案与桌面/手机统一为「已工作 N」；
- [ ] 分组结构与两端一致。

---

## 8. 风险与注意事项

1. **分组边界必须与真实顺序一致**：正文、子智能体、未归类工具是硬边界；
   不能为了「好看」把子智能体塞进工具组，否则用户会误以为它是普通命令。
2. **组内滚动不能截断滚动链**：原版注释明确「contain 会截断短内容和长内容
   边缘的滚动链」，CoFellow 桌面端用 `ui.Scroll` 时注意同样问题。
3. **折叠收起时不得构建内部元素**：桌面端 spec §3.3 的硬要求，分组后同样适用；
   手机端 RN 的 `ScrollView` 在收起时不要挂载。
4. **思考时长是展示层字段**：不要为了它改内核协议；历史消息缺时长时降级为
   「思考」不带时长。
5. **三端文案必须一致**：建议把「已执行 N 命令」「已探索 N 项」「已修改 N 个文件」
   「思考 持续了几秒」写成常量/文案表，避免三端各写一套。
6. **不要动 Diff 审查卡**：`tool-output-and-diff-review-spec.md` 定义的 Diff 卡
   是完整卡片，属于「产出物」而非「过程」，不参与摘要化。
7. **运行中不显示统计**：原版运行中的组头是扫光 + 实时摘要，不是「已执行 N」；
   统计只在结构闭合后出现，避免数字频繁跳动。

---

## 9. 原版代码索引（对照用）

| 主题 | 原版路径 |
| --- | --- |
| 轮级折叠头 | `packages/ui/src/v4/ConversationTurnGroup.tsx` → `AssistantHistoryStatus` |
| 工作段派生 | `packages/ui/src/v4/conversationTurnWorkSegments.ts` |
| 渲染单元 | `packages/ui/src/v4/conversationTurnRenderUnits.ts` |
| 分组派生 | `packages/ui/src/v4/conversationAssistantWorkItems.ts` |
| 组组件 | `packages/ui/src/ToolCallBlocks/ToolSummaryRow.tsx` → `ConsecutiveSummaryGroup` |
| 单条摘要 | `packages/ui/src/ToolCallBlocks/ToolSummaryRow.tsx` → `ToolSummaryRow` |
| 执行类工具 | `packages/ui/src/ToolCallBlocks/renderers/execute.tsx` |
| 思考行 | `packages/ui/src/components/ai-elements/reasoning.tsx` |
| 工时格式化 | `packages/ui/src/v4/conversationWorkDuration.ts` |
| 中文文案 | `packages/ui/src/i18n/locales/zh-CN.ts`（`chat.history.*` / `chat.summaryGroup.*` / `chat.reasoning.*` / `chat.toolCall.*`） |

---

## 10. 桌面端视觉语法（行骨架）

三级结构（轮 → 组 → 单条）的**视觉**规则集中在一个文件里：
`internal/ui/work_row.go`。新增工具卡时复用这些助手，不要各写一套 Padding。

| 层级 | 字号 / 字重 | 颜色 | 容器 |
| --- | --- | --- | --- |
| 轮级「已工作 N」 | 正文同号 / Strong | `Text` | 整行可点，箭头紧跟文字 |
| 组级「已探索 N 项」 | 正文同号 / Strong | `Text` + 分类色图标 | 胶囊：`FillTertiary`，hover `FillSecondary` |
| 单条工具 / 思考 | 正文同号 / Regular | 标题 `TextSecondary`，动作词 `TextTertiary` | hover `FillTertiary`，120ms `AnimateColor` |

**字号口径（2026-12-27）**：三级过程文本一律用 `app.workFontSize()`
（= 会话正文 `chatFontSize`，默认 14px），与正文同号；层级靠颜色、
字重与胶囊表达，**不再逐级缩小字号**（改造前 13/12/11 一路缩下去，和 14px 正文并排
显得又小又碎）。目录、计数、徽标、预览提示等次要元数据用 `app.workMetaFontSize()`
（正文 -2，不低于 `Caption`）。

固定规则：

1. **行高 28、左右内边距 6、圆角 6**：`workRow` 统一给出，避免行首漂移。
2. **右侧状态槽固定 56px**（`workTrailing`）：对勾 / 箭头 / 计数落在同一竖线。
3. **状态用图标不用徽标**：完成 `Check`（弱色）、运行 `LoaderCircle`（旋转）、
   失败 `X`（错误色）；每行一个绿色「完成」Tag 会把过程流变成满屏色块。
4. **导线分两级，但同类只画一条**：折叠区左边 `BorderStartWidth(1)` + `FillSecondary`；
   组内单独画时间轴左槽（见规则 6），不再叠加第二条竖线。
5. **深色主题不要用 `BorderSecondary` 画导线**（`#1A1A1A` 对 `#0D0D0D` 约 1.1:1，
   等于没画）；导线用 `FillSecondary`，次要文字最低用 `TextTertiary`，
   不要用 `TextQuaternary` 配 11px。
6. **组内时间轴左槽固定 16px**（`workRailBox`）：竖线 + 6px 节点，
   末行竖线止于节点中心（`last=true`）；导线画在行容器上而不是卡片里，
   这样展开思考正文时导线能随行高连续。
7. **展开/收起用 200ms 裁高动画**：触发器用 `workRowAnimated` 拿 0→1 进度，
   箭头转 `90*progress`，面板用 `collapsiblePanel`（复刻 mygo
   `CollapsibleBase.Panel`：`ClipY().Height(progress*inner.Bounds().H)`）。
   不要用 `ui.CollapsibleBase`——它不导出 `Panel` / `Progress`，套不进自定义行骨架。
8. **路径先收目录再让文件名完整**：`compactDirPath` 只留末两级目录，
   文件名 `Shrink(0)` 不参与压缩。
9. **展开正文用 `workBody` 挂钩**：终端块、差异块等展开内容包在
   `workBody` 里（左侧 2px `FillSecondary` 导线 + 12px 间距），让正文
   在视觉上属于上面的过程行，而不是凭空插入的浮卡。
10. **颜色只表达状态，不解读内容**：终端输出不再按 `error` / `warn` /
    `FAIL` 等关键词逐行上色（grep 到的源码行会被误染），整块颜色只由
    `tool.State` 决定（失败 `ErrorText`，其余 `TextSecondary`）。
11. **终端块分三区**：顶栏（`终端输出` + 复制）、命令回显（`FillTertiary`
    底色、`$` 提示符、不做 shell 语法高亮）、输出（单块等宽 `Text`，
    横向滚动，`MaxHeight 320`）。命令与输出不要再共用一个滚动区。
12. **差异卡内隐藏文件头**：摘要行已给出文件名，卡内用
    `DiffViewWith(..., DiffViewOptions{HideFileHeaders: true})`；
    侧栏全文差异仍用默认 `DiffView`。行号槽只保留单列（删除行显示旧行号）。

视觉快照：`TestWorkFlowSnapshot` 导出深色 / 悬停 / 展开中 / 展开完成 / 浅色 / 窄窗
六张 PNG 到 `/tmp`；`TestExportExpandedTerminalAndDiffSnapshot` 导出组内展开的
终端块与差异块。改完行骨架后跑一次人工核对（项目不做 golden image 对比）。
