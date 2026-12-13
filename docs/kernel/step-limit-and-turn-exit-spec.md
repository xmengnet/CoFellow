# 步数软限制与轮次退出原因

> 状态：**已实施**（2026-11-26）
> 对照实现：原版 TypeScript ZCode `apps/zcode-cli/packages/core/src/runtime/` 与
> `apps/zcode-cli/docs/design/v2/loop/model-anomaly-fallbacks.md`
> 适用范围：`internal/core/loop`、`internal/core/context`、`internal/core/subagent`、
> `internal/agent/session`、`internal/ui`

## 0. 结论先行

改造前 CoFellow 把「工具调用轮数」实现成了**硬停止**：单轮内模型往返超过
`budget.maxSteps`（默认 40）就直接抛 `exceeded maximum turn steps (40), possible loop`
并以 `PhaseError` 结束整轮。这与原版的语义**正好相反**。

原版的设计原则（`model-anomaly-fallbacks.md:7` 原文）：

> **ZCode 面向长程任务，tool call 数量不设硬停止条件，也不默认设置 100 次之类的全局上限**。
> 硬停止只用于明确的资源或安全边界，例如用户取消、权限拒绝、工具超时、输出截断、
> 进程终止、provider retry 上限、上下文不可恢复溢出等。

改造后：

| 能力 | 改造前 | 改造后 |
| --- | --- | --- |
| 主循环步数上限 | 硬停（`PhaseError`） | 只提醒一次，轮次继续 |
| 重复工具调用 | 3 次即熔断（`PhaseError`） | 3 次注入警告，轮次继续 |
| 子智能体步数 | 硬停（15/10/8） | 与主循环同一语义 |
| 轮次退出原因 | 不落盘，重开会话看不到 | 落进 `TurnUsageRecord`，重开还原错误卡 |

---

## 1. 原版实现事实（已从源码核对）

| 事实 | 证据 |
| --- | --- |
| 主循环是裸 `while (true)` | `runtime/methods/turn-loop.ts:71` |
| 唯一自然出口是「模型不再要工具」 | `runtime/methods/turn-stop.ts:203/253` → `complete(response, "success")` → `"break"` |
| `maxTurns` 只声明、只透传，**无任何读取点** | `runtime/types.ts:146/163`（声明）、`runtime/methods/subagent.ts:340`（透传，默认 4）、`subagent/runner.ts:1361`（透传） |
| `error_max_turns` / `error_max_tool_calls` 从未被构造 | 只出现在 `turn-state.ts:155-158`、`session.events.ts:706-709` 的联合类型里 |
| 唯一真正的轮数闸门只服务记忆提炼 | `memory/memory-agent-loop.ts:82` `for (; turns < input.maxTurns; turns += 1)` |
| 重复调用：阈值处提醒一次 | `runtime/helpers/model-anomaly.ts:28`（默认 3）→ 注入 system reminder |
| 总 token 预算：固定 15M，靠 `<>` 附件告知剩余 | `context/total-tokens.ts:2`、`runtime/methods/turn-loop.ts:428-445` |
| 压缩 rapid-refill 熔断是**压缩**的闸门，不是轮数 | `runtime/methods/turn-loop-state.ts:25` |

关键结论：**原版没有任何「按步数/轮数结束轮次」的代码路径**。

---

## 2. 步数软提醒

### 2.1 语义

`TurnLoopOptions.MaxSteps` 与 `config.Budget.MaxSteps` 从「硬上限」改为
**「提醒阈值」**：

- 每步 `stepCount++` 后判断 `stepCount > MaxSteps`；
- 超过时往**本轮请求历史**追加一条模型可见提醒，轮次继续；
- 整轮最多提醒一次（`stepLimitNoticed` 闩锁）；
- 阈值配置名与 JSON key 都不变，旧配置无需迁移。

### 2.2 注入位置

定在 `compactHistory` **之后**、`Transition(PhaseAwaitingModelResponse)` **之前**。

理由：
- 放在压缩之前会被本次摘要吸收，模型看不到；
- 放在压缩之后能保证它一定出现在本次请求里；
- reactive compact 重放时会丢掉这条提醒（`history = compacted` 来自
  `lastRequestHistory`，不含提醒）。这是可接受的：reactive 只在模型明确报
  上下文超窗时触发，此时提醒本身也是噪音。

### 2.3 为什么用 `RoleUser` 而不是 `RoleSystem`

- `RoleSystem` 会被 Anthropic 适配器**全量提升**到请求顶层 `system` 字段
  （`internal/model/anthropic.go`），位置语义丢失，且改动 system 前缀会破坏
  prompt cache；
- `RoleUser` + `[System Note: ...]` 文本前缀与既有做法一致
  （`internal/core/context/compact.go` 的裁剪提示）；
- 提醒**不调用 `noteAdded`**，因此不进 transcript，不影响
  `forkTurnUsages`、`Service.Retry`、UI 的 `lastUserMessageIndex` 等所有
  「按 RoleUser 切轮」的逻辑。

稳定文本标记是 `configured step reminder threshold`，测试与未来 UI 过滤都依赖它；
改文案必须同步 `internal/core/loop/step_limit_test.go` 的
`stepLimitReminderMarker` 常量。

### 2.4 子智能体

子智能体共用同一个 `TurnLoop`，自动继承新语义。`SubagentSpec.MaxSteps`
（内置 15/10/8）现在也是提醒阈值。子代理卡的步数文案在超过阈值后不再显示分母
（`internal/ui/subagent_card.go` 的 `subagentStepText`），避免出现
「47/40 步」这种看起来像 bug 的显示。提醒消息带 `Synthetic: true`：
主会话本就不把它写进 transcript；子代理终态落盘也会过滤 synthetic，
避免详情页出现伪造用户气泡、冷恢复时把旧提醒再回放给模型。

### 2.5 保留的硬性出口

不新增，也不移除：

- `ctx` 取消（用户停止）；
- 模型/网络错误、空响应；
- 压缩 rapid-refill 熔断（连续 3 次压缩后立刻又超窗）；
- 自动化任务的 `TimeoutMinutes`；
- 子代理并发上限 `maxLiveInstances = 16`（这是资源边界，不是轮数边界）。

---

## 3. 重复调用改为提醒

`internal/core/context/loop_guard.go` 的 `RecordAndCheck` 返回类型从
`(bool, string)` 改为 `string`：

- 连续相同 `toolName + stableJson(input)` 达到阈值（默认 3）时返回一条提醒文案；
- 同一 streak 只提醒一次（`warnedThisStreak` 闩锁），被别的调用打断后复位；
- **不再转 `PhaseError`**，调用方把提醒暂存到 `pendingReminder`，
  下一个 step 请求前注入。

为什么不再熔断：探索型任务里「重读同一个文件」是正常行为，熔断会把
「模型正在自纠偏」误判成死循环，直接废掉整轮对话。

---

## 4. 退出原因落盘

### 4.1 问题

改造前，一轮的错误信息只活在两条易失通道里：

1. `turn.finished` 事件 payload —— 内存 512 条环形缓冲，重启即失；
2. UI 的 `ChatMessageItem.Error*` —— 纯内存。

重开会话后，`TurnUsageRecord` 只有 `status=error`，UI 水合时拿不到任何文案，
折叠区退化成「已工作 N 秒」。用户报障「模型思考中切了下会话，任务直接断了」
之所以查不到原因，就是这条链路缺了一环。

### 4.2 字段

`internal/core/types/usage.go` 的 `TurnUsageRecord` 增加四个可选字段：

```go
ErrorTitle   string `json:"errorTitle,omitempty"`
ErrorSummary string `json:"errorSummary,omitempty"`
ErrorDetail  string `json:"errorDetail,omitempty"`
Retryable    bool   `json:"retryable,omitempty"`
```

两条存储路径都是整结构体 JSON 往返，**无需 schema 迁移**：

- SQLite：`turn_usages.record_json`（TEXT 列）；
- JSON 模式：会话文件的 `turnUsages` 数组。

### 4.3 写入

`internal/agent/session/errors.go` 新增 `ApplyTurnError(rec, err)`，内部复用
`ClassifyTurnError`，保证落盘文案与 `turn.finished` 事件、错误卡片三处一致。
分类拿不到 Detail（如纯 `context.Canceled`）时退回原始错误文本。

两个写入点：

- `internal/agent/session/executor.go`：`Seat.ExecuteTurn` 构造完 `TurnOutcome`
  后立即填充，确保 `FinishTurnWith` 落盘前已带上原因；
- `internal/agent/automation_runner.go`：定时任务同样处理，并顺带补齐它此前
  只判 `context.Canceled`、不判 `ErrInterrupted` 的不一致（新增导出的
  `session.IsInterruptError`）。

### 4.4 水合

`internal/ui/message_actions.go`：

- 新增 `applyTurnExitReason(item, usage)`：`cancelled` → `Failed + Stopped`，
  `error` → `Failed`；落盘标题优先，缺失时用兜底标题；
- `applyTurnUsagesToMessages` 在 `bind` 里调用它，并改为返回
  `[]*ChatMessageItem`；
- 新增 `appendFailedTurnsForOrphanUsages`：失败轮**没有任何 assistant 消息可绑**
  时（模型首个请求就失败）补一条失败占位消息。否则重开会话只剩一个空气泡，
  错误卡彻底消失——这正是本项要解决的场景，只是换了条路径。

`ChatMessageItem` 增加 `Stopped bool`。折叠标题据此区分：

| 状态 | 折叠标题 |
| --- | --- |
| 运行中 | `工作中 N`（强制展开） |
| `Failed && Stopped` | `已停止`（强制展开） |
| `Failed` | `本轮失败`（强制展开） |
| 正常完成 | `已工作 N` |

用户按了停止键却看到「本轮失败」会以为程序出错，所以必须分开。

---

## 5. 已知缺口（Web 端）

`Session` 直接序列化，新增的 `errorTitle` 等字段会自动出现在
`GET /api/sessions/{id}` 的响应里。但 Web 前端目前**没有任何轮次级错误 UI**：

- `web/src/types/index.ts` 的 `SnapshotResponse.session` 没有 `turnUsages` 字段；
- `web/src/store/useAppStore.ts` 的 `turn.finished` 分支直接丢弃 payload
  （不读 `status` / `errorTitle` / `errorDetail`）；
- `web/src/features/Conversation/model.ts` 完全不消费 `turnUsages`。

即在 Web 端，失败轮仍会退化成普通轮次。补齐属于独立工作项，本次不做半成品。
原生 UI 与 CLI 侧已经可用（CLI 走 `turn.finished` 的 `ErrTitle/ErrDetail`）。

---

## 6. 测试

| 文件 | 覆盖 |
| --- | --- |
| `internal/core/loop/step_limit_test.go` | 超阈值只提醒一次且轮次继续；提醒不进 transcript；重复调用提醒一次；超阈值后 ToolCall/ToolResult 仍闭合 |
| `internal/core/context/compact_test.go` | `LoopGuard` 阈值处提醒、同 streak 不重复、新 streak 重新提醒 |
| `internal/core/loop/turn_recovery_test.go` | 曾经熔断的场景现在正常收口，下一轮不受影响 |
| `internal/core/loop/turn_usage_test.go` | 失败轮仍记录已消耗 token（改用模型错误制造失败，不再靠步数硬停） |
| `internal/agent/session/exit_reason_test.go` | 分类字段写入、nil 错误不改记录、Detail 兜底、真实执行路径落盘 error/cancelled |
| `internal/ui/turn_exit_reason_test.go` | 错误卡还原、`Stopped` 区分、兜底占位消息、匹配到消息时不造占位 |
| `internal/ui/conversation_parts_test.go` | 折叠标题「本轮失败」与「已停止」分离 |
