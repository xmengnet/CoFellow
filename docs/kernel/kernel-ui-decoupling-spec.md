# 内核与 UI 解耦规范（SessionSeat + 流归属 + 可序列化事件）

> 日期：2026-11-19 ｜ 范围：当时的 `apps/zcode-go`（即现在的仓库根）
>
> **落地状态（2026-12 复核）**：本文的 P0–P2 结论已全部落地——多会话 SessionSeat
> （`internal/agent/session/seat.go`）、AgentService 统一请求表（`internal/agent/service`）、
> 工具每轮快照与多端 adapter（桌面 / `webapi` / CLI）都在线上。**P3 的身份键 + revision +
> lease 没有按本文实施**：多设备改由 `internal/gateway` + `internal/remotehost` 的
> capability 隧道承担。下文保留作为设计溯源，具体行为以当前代码为准。
>
> 关联：[runtime-flow-spec.md](runtime-flow-spec.md)（工具事件 / 交互提问 / 工作区三条主链的现状）、
> [message-stream-rendering-spec.md](../ui/message-stream-rendering-spec.md)（UI 侧 parts 呈现）、
> [agent-orchestration-parity-spec.md](agent-orchestration-parity-spec.md)（P1-3 steering / P1-2 Hooks 的预留位）、
> [gateway-multi-device-spec.md](gateway-multi-device-spec.md)（本文是它的前置条件）
>
> **本文是「内核先与 UI 分离」的唯一实施索引。** 每完成一个阶段把状态改为「已完成」并补验收证据。
> 涉及行为的改动先改本文再改实现。当前基线：`go build ./...`、`go vet ./...` 通过，
> `internal/core/*`、`internal/agent`、`internal/model`、`internal/plugin`、`internal/memory/*`、
> `internal/automation` 测试全绿（2026-11-19）。

---

## 0. 结论与设计目标

`internal/core/*` 本身是干净的：不依赖 UI、不依赖存储，`ModelClient` / `MemoryRetriever` /
`MemoryExtractor` 是接口，`Tool` 只有 `Metadata() + Execute(ctx, json.RawMessage)`。
**但「一次 Agent 轮次」的所有权在 `ui.ChatApp` 里**，CLI 与自动化各写了一套，
三者语义已经开始漂移（下一个 §1 逐条给证据）。

所以本期**不是**「把 UI 代码搬进 core」，而是重新定义四个所有者：

| # | 所有者 | 归属 | 唯一职责 |
| --- | --- | --- | --- |
| **O1** | `WorkspaceRuntime` | `internal/agent` | 一个工作区的共享资源：工具注册中心、记忆库、技能、插件投影、MCP 池、模型客户端工厂。**只读共享，不承载会话状态** |
| **O2** | `SessionSeat` | `internal/agent`（新文件/子包） | 一个会话（= `(workspaceKey, sessionID)`）的轮次编排：准入、队列、取消、落盘、用量、交互路由。**唯一写者** |
| **O3** | `TurnEvent` 流 | `internal/core/types` | 可序列化、带 `seq` 的唯一事件契约；每轮一个 sink，可多订阅者、可中断续订 |
| **O4** | Adapter | `internal/ui`、`cmd/*`、以后的网关/Bot | 只做「命令进 → 事件出」：渲染事件、把用户动作翻成 Service 调用。**不含任何编排语义** |

四条不变量（后续所有实现按它验收）：

1. **一个会话的全部可变状态挂在一个 SessionSeat 上**；不存在「进程当前工作区」这种全局切换。
2. **流归属由 `ctx` 里的 sink 决定**；不存在进程级回调、也不存在 `WithParentTurn` 这种布尔全局态。
3. **事件带单调 `seq`，可以从任意 `seq` 之后继续订阅**；本地 adapter 与远程 adapter 用同一份契约。
4. **一个会话同一时刻只有一个写者（seat 自身）**；UI 不再串行化轮次，也不再直接写会话。

> 收益：TG / 飞书 / 手机全部变成「第三个 adapter」，内核零改动
> （见 [gateway-multi-device-spec.md](gateway-multi-device-spec.md) §7）。

---

## 1. 现状证据（为什么必须现在做，而不是「后续小问题」）

| # | 问题 | 证据 | 后果 |
| --- | --- | --- | --- |
| 1 | 轮次编排在 UI 里 | `ui/chat.go:1262 submitContent` → `:1425 ExecuteTurnWithContent`；取消/队列/落盘/用量在 `:1370-1475`；中断标记 `:1594` | CLI（`cmd/cli/main.go:243`）与自动化（`agent/automation_runner.go:98`）各写一套；接 Bot 就是第四套 |
| 2 | 工作区是进程级可变状态 | `agent/runtime.go:519 SetWorkspace` 一次重绑 6 个工具根 + 提示词 + 记忆 + 技能 + 插件投影 | 多会话并行时没有「会话级工作区」；并发切换互相踩 |
| 3 | 流归属靠布尔标记 + 进程级回调 | `core/loop/loop.go:504 WithParentTurn`；`model/openai.go:63/81` 先判 scope 再判父轮；`agent/runtime.go:163-180` 一组 `StreamCallbacks` | 定时/闲时任务复用同一 `ModelClient`，正文会串进当前对话（`automation_runner.go:98`） |
| 4 | 审批/提问是进程级单槽 | `permission.Service.sessionAllow`（`permission.go:140`，键只到工具+参数，无会话维度）；`plan.Controller` 单个 `pendingQuestions/answerCh/approvalCh`（`controller.go:19-27`） | 两端同时审批会串答案；「本会话始终允许」会泄漏到别的会话 |
| 5 | 事件不可序列化、订阅单槽 | `types.SessionEvent` 定义于 `types.go:208` 但**全仓无人使用**；`subagent.Manager.observer` 单槽（`events.go:52`，后注册覆盖前者） | 断线无 seq、无快照、无重放；手机重连只能重读整份会话 |
| 6 | 存储无接口、无跨进程仲裁 | `session.saveLocked` 读-改-写 + temp/rename，只有进程内 mutex（`session.go:261`）；`OffPeakQueue` 纯内存（`offpeak.go:39-47`）；`Scheduler.runningTasks` 纯内存 | 桌面 + 网关并存 = last-write-wins；进程重启丢排队任务 |

补充两个**已经可观测**的衍生缺陷（正好是「流归属没做对」的最小案例）：

- **定时任务正文串台**：`executeDetachedTurn` 复用 `r.ModelClient`，父轮标记由 loop 统一打，
  于是 detached 轮的流式正文会进入共享 `StreamHandler`，被 `ChatApp.AppendTextStream` 追加到
  `activeAssistMsg`（`ui/chat.go:1623`）。
- **`-race` 已知项**：`ChatApp.IsStreaming` 无锁读写（见 `known-issues-2026-11-19.md` §1），
  根因就是「执行协程直接改 UI 字段」，P1 搬迁时一并消除。

---

## 2. 目标结构

```
cmd/app ─┐                        internal/ui  ── 只订阅 TurnEvent、发 Command
cmd/cli ─┼── AgentService ──────── internal/agent/session (SessionSeat)
Bot/手机 ─┘   (命令准入+事件扇出)          │
                                          ├── WorkspaceRuntime（每 workspaceKey 一个）
                                          │     ├── tools.Registry（不可变快照，每轮 Rebind 出新副本）
                                          │     ├── memory.Store / skills.Registry
                                          │     └── plugin.Projector / MCPPool（按 spec 键共享）
                                          │
                                          └── core/loop.TurnLoop（每 seat 一个实例，持有 turnMu）
                                                └── 模型请求带上 StreamSink(ctx)
```

依赖方向（单向，禁止回边）：

```
cmd/* , internal/ui  →  internal/agent  →  internal/core/*      （允许）
internal/core/*      →  internal/ui / internal/agent           （禁止）
internal/core/*      →  internal/session / internal/memory/store （禁止，只允许接口）
```

`core/loop` 目前已经满足后两条；`core/types` 不引入存储是硬约束（事件编解码要能进网络）。

---

## 3. O3：TurnEvent 契约（第一阶段就做，成本最低、收益最大）

放在 `internal/core/types/events.go`（**替换**现在未使用的 `SessionEvent`）。
事件必须是**纯数据 + 可 JSON 往返**，不含函数、不含指针。

```go
// TurnEvent 一轮执行的可序列化事件。seq 在同一 (sessionID, turnID) 内单调递增，
// 从 1 开始；订阅方按 seq 去重/断点续订，缺口在重连时用 turn/snapshot 补齐。
type TurnEvent struct {
    SessionID string    `json:"sessionId"`
    TurnID    string    `json:"turnId"`
    Seq       uint64    `json:"seq"`
    At        time.Time `json:"at"`
    Kind      EventKind `json:"kind"`
    Payload   json.RawMessage `json:"payload,omitempty"`
}

type EventKind string

const (
    EventTurnStarted   EventKind = "turn.started"    // payload: TurnStartedPayload{Input blocks, ModelID, PlanMode, Mode}
    EventStepStarted   EventKind = "step.started"    // payload: StepStartedPayload{Step}
    EventReasoning     EventKind = "reasoning.delta"// payload: DeltaPayload{Text}
    EventText          EventKind = "text.delta"     // payload: DeltaPayload{Text}
    EventToolStart     EventKind = "tool.start"     // payload: ToolStartPayload{Step, CallID, Name, Input}
    EventToolEnd       EventKind = "tool.end"       // payload: ToolEndPayload{..., Output, Err, DurationMs}
    EventPermissionAsked EventKind = "permission.asked" // payload: PermissionAskedPayload{RequestID, ToolName, Risk, Input, Reason}
    EventQuestionAsked EventKind = "question.asked" // payload: QuestionAskedPayload{RequestID, Questions}
    EventPlanApprovalAsked EventKind = "plan.approval.asked"
    // 收口事件：与上面三个 asked 一一对应，按 RequestID 撤卡。
    // 与 asked 同处一条 (sessionId, turnId) 事件环 → 重放时自然抵消。
    EventPermissionSettled   EventKind = "permission.settled"   // payload: InteractionSettledPayload{RequestID, SessionID, Outcome, Reason}
    EventQuestionSettled     EventKind = "question.settled"
    EventPlanApprovalSettled EventKind = "plan.approval.settled"
    EventSubagent      EventKind = "subagent"       // payload: 现有 subagent.SubagentEvent 的结构镜像
    EventTurnFinished  EventKind = "turn.finished"  // payload: TurnFinishedPayload{Status, ErrTitle/Detail/Retryable, Usage, Breakdown}
)

// TurnSink 是一轮事件的目的地。实现必须是并发安全的（执行协程多步写入）。
type TurnSink interface {
    Emit(TurnEvent)
}
```

### 3.0 盖章归属：谁填 TurnID / Seq / At（P0 定稿）

**发射方只负责 `Kind` + `Payload`，`TurnID` / `Seq` / `At` 由 sink 盖章。**

理由（代码证据）：`turnID` 在 `loop.resetUsage()` 里生成（`loop.go:297`），
调用方在 `ExecuteTurn` 返回前拿不到它；而规范要求「seq 在同一 (sessionID, turnID) 内单调」，
所以 seq 不可能由发射方提供。同时 `SessionID` 属于 adapter 视角（模型层与 core/loop 都不该知道），
只能由 adapter 在自己构造 sink 时写入。

`SeqSink` 是这条规则的默认实现（`internal/core/types/events.go`），三条行为：

1. 收到 `TurnID` 非空的事件时更新「当前轮」；`TurnID` 发生变化 → `Seq` 归零。
2. `TurnID` 为空的事件沿用当前轮，`Seq` 递增。
3. `At` 恒由 sink 打时间戳（零值才填），保证同一 sink 的时序单调。

adapter 只写 `SessionID`（`SeqSink{SessionID: "sess_x"}`），不关心轮次切换。
`MultiSink` 逐个串行扇出，单个 sink panic 被 recover 且不影响其它 sink。

**P0 范围边界（D2）**：事件契约一次定义完整（含 `tool.start` / `tool.end`），
但 **P0 只让「正文 / 思考 / 轮次生命周期」走 sink**；工具事件继续走
`TurnLoopOptions.OnToolStart/OnToolEnd`，到 P1 `SessionSeat` 落地时再收编。

理由：串台缺陷全部出在正文流上（`automation_runner.go:98` 复用同一 client 的流式正文）；
工具事件没有归属歧义（每个 `TurnLoop` 实例自带 `opts`），现在搬迁只会扩大 P0 的改动面，
让「UI 行为不变」这条验收失去护栏意义。

规则：

- **`TurnSink` 从 `ctx` 传入**（`types.WithTurnSink(ctx, sink)`），`TurnLoop` 在每步读一次
  `types.TurnSinkFrom(ctx)`；**删除 `WithParentTurn` / `IsParentTurn`**。
  父轮不再靠布尔标记，子代理靠 `ctx` 里已有的 `StreamScope`，两者天然不冲突。
- 记忆召回、记忆提炼、模型选择器等**内部辅助调用不传 sink** → 输出天然丢弃，
  沿用现在「fail-closed」的语义，只是判定依据从布尔改成 nil sink。
- **多订阅**：`MultiSink` 内部 fan-out；UI、日志、网关各接一个，互不影响。
  `subagent.Manager.SetObserver` 改为 `AddSink` 列表（或由 `SessionSeat` 统一扇出）。
- **seq 与快照**：`SessionSeat` 维护 `(turnID, lastSeq)`；重连时 adapter 先取
  `turn/snapshot`（当前 parts 快照 + `lastSeq`），再订阅增量。本地 adapter 可以直接全量重放内存事件环。
- 事件**只广播、不参与调度**（沿用 `runtime-flow-spec.md` §1 的约束），回调里禁止阻塞。

### 3.1 第一阶段验收

- `internal/core/types/events_test.go`：JSON 往返（含 RawMessage payload 稳定性）、seq 单调、缺 payload 不 panic。
- `internal/core/loop/` 既有 `tool_events_test.go` 全部改为经 sink 断言，顺序/数量/错误标记不变。
- 新增 `internal/agent/stream_scope_test.go`：**detached 轮次（定时任务）的 sink 与交互轮次互不串台**
  （回归现在「正文串进当前对话」的缺陷）。
- UI 行为不变：`ui/tool_events_test.go`、`ui/tool_events_integration_test.go` 保持通过（adapter 先内部桥接）。

### 3.2 P0 验收记录（2026-11-20 已完成）

| 交付物 | 位置 |
| --- | --- |
| `TurnEvent` / `TurnSink` / `SeqSink` / `MultiSink` / ctx 助手 | `internal/core/types/events.go`（新） |
| UI adapter（事件 → 渲染动作） | `internal/ui/turn_events.go`（新） |
| CLI adapter（事件 → 终端输出） | `cmd/cli/main.go` 的 `runTurn` |
| UI 每轮装 sink；`ModelClientFactory`；`IsStreamingSnapshot()` | `internal/ui/chat.go` |
| 子代理事件改多订阅（`AddSink` + 取消函数，单 panic 隔离） | `internal/core/subagent/{events,manager}.go` |
| 删除 `WithParentTurn` / `IsParentTurn` / `SessionEvent` | `internal/core/types/` |

已验证：

```bash
go build ./...          # 通过
go vet ./...            # 通过
go test ./internal/core/... ./internal/model/ ./internal/agent/   # 全绿
go test ./internal/ui/                                            # 全绿
go test -race ./internal/core/types/ ./internal/core/subagent/ ./internal/model/  # 全绿
go test -race ./internal/agent/ -run TestDetachedTurnDoesNotLeakIntoInteractiveSink  # 通过
```

**已知既有竞态（非本次引入）**：`internal/agent` 的 `TestRuntime_AutomationRunnerExecutes`
（`automation/scheduler.go` ↔ `skills.ParseSkillFile`，见 `known-issues-2026-11-19.md` §2）、
`internal/ui` 的 `TestInlineEditSaveWithoutChangesStillRegenerates` 与
`TestUsagePageRendersSnapshot`（`composer.go` / `usage_view.go`）。三条均在干净 HEAD
（99c2ab3d）的独立 worktree 上复现，结论以 HEAD 为准。

顺带修掉的两处 `IsStreaming` 裸读（`known-issues §1`）：`View` 改为帧首带锁快照，
并新增 `IsStreamingSnapshot()` 供跨 goroutine 调用方（测试轮询、诊断）使用。

**尚未做（P1 范围）**：`SessionSeat` / `AgentService`、工具事件收编进 sink、
`subagent` 事件并入 `TurnEvent`、`permission.asked` / `question.asked` 真正发出。

### 3.3 运行态归属（2026-11-20，P1 的前置切片）

问题：`ChatApp.IsStreaming` 原本是一个**不带身份的 bool**。它只能回答
「有没有轮次在跑」，不能回答「哪个会话在跑」。三个可观测后果：

| 症状 | 触发条件 |
| --- | --- |
| 新会话的消息不可内联编辑/重试/分支 | 用户在 A 会话发起轮次后切到 B |
| 输入框显示停止按钮而非发送按钮 | 同上（`composer.go` 按全局 bool 分支） |
| 侧栏无法表达「哪条任务在跑」 | 全局只有「有东西在跑」这一个事实 |

改法（`internal/ui/chat.go`）：

- **`RunningSessionID` 是唯一事实**：轮次属于哪个会话由它记录，与 `CancelTurn` 同生命周期。
- **`IsStreaming` 降级为派生快照**，只由 `syncStreamingFlagsLocked()` 从
  `RunningSessionID` 与 `CurrentSession` 重算，不参与任何写入。
- 三个写入 API：`setRunningTurnLocked(sessionID, cancel)`、
  `clearRunningTurnLocked(sessionID)`（**只有归属者能清**，防止迟到的 defer
  抹掉别的会话的新轮次）、`syncStreamingFlagsLocked()`。
- 所有 UI 判定（编辑/重试/分支/停止按钮/队列 busy/工作区重绑）统一改为
  `isStreamingLocked()`，语义是「当前显示的会话是否在跑」。
- 侧栏 `renderTaskItemRow` 用 `isSessionRunningLocked(s.ID)` 渲染 `ui.Spinner`，
  与该任务的未读点互斥（正在跑的任务用户必然正在看，蓝点只会干扰）。

`StopCurrentTurn` 同步调整：只对当前会话生效，且**只发取消信号、不立即清归属**——
执行协程的 defer 才走完整收尾（落盘半轮、追加中断标记、清 `activeAssistMsg`、续发队首）。
提前清掉归属会让界面在落盘完成前就显示「可编辑」。

验收：`internal/ui/running_state_follow_test.go`（切走不继承运行态 / 切回恢复 /
迟到收尾不清新轮次 / 侧栏 spinner 按会话渲染）。

> 这一层是 P1 `SessionSeat` 的前置切片：seat 落地后 `RunningSessionID`
> 会变成「哪些 seat 处于 running」的查询，侧栏渲染逻辑不变。

---

## 4. O2：SessionSeat（第二阶段，核心搬迁）

目标：`ChatApp` 里所有与「轮次」有关的语义下沉到 `internal/agent/session`，
UI 变成薄 adapter。**搬迁清单是穷举的**，按文件列出：

| 现在位置 | 搬到 | 说明 |
| --- | --- | --- |
| `ui/chat.go:1262 submitContent` 的编排部分 | `seat.Submit(content, opts)` | 草稿态建会话、历史追加、占位消息、启动执行、结束结算 |
| `ui/chat.go:1370-1475`（defer、落盘顺序、用量、中断） | `seat` | 落盘顺序（先 SaveSession 再 RecordTurnUsage）是既有不变量，原样搬（`chat.go:1428` 注释） |
| `ui/chat.go:1594 interruptNotice` | `seat`（`types` 常量） | 中断标记属于编排语义，不属于呈现 |
| `ui/chat.go:1596 StopCurrentTurn` | `seat.Interrupt()` | `CancelTurn` 不再由 UI 持有 |
| `ui/composer_queue.go` 全部 | `seat.Queue` | 队列键从 `currentDraftKeyLocked` 改为 `sessionID`；UI 只保留「草稿」这一纯 UI 概念 |
| `ui/message_actions.go:25 hydrateMessagesLocked` | **保留在 UI** | 它是「历史 → 渲染项」的投影，纯呈现 |
| `ui/message_actions.go commitMessageEdit / retryLastTurn` | 截断语义 → `seat.TruncateAt(index)`；其余留 UI | UI 不能直接改 `CurrentSession.Messages`（现状 `:289/:336`） |
| `ui/workspace_binding.go rebindWorkspaceLocked` | 删除 | 工作区由 seat 构造时绑定；不存在会话中途切换 |
| `ui/chat_errors.go classifyTurnError` | `internal/agent/session`（或 shared） | 纯函数，只依赖 `model` 包；Bot 也要用同一套文案分类 |
| `ui/attachments.go contentWithAttachments / attachmentsFromContent` | `internal/core/types`（内容层） | **纯逻辑部分**；`loadAttachment` 里 `ui.Bitmap` 缩略图留在 UI |
| `ui/project_execution.go` 的项目偏好 | 保留 UI | 项目偏好是 UI 侧配置，seat 只接收解析后的 `TurnOptions` |

### 4.1 Seat 接口（提议，实施前先评审）

```go
// AgentService 是适配层的唯一入口。所有方法并发安全。
type AgentService interface {
    // Submit 提交一条用户输入。返回 turnID；busy 时按 policy 排队或拒绝。
    Submit(ctx context.Context, sessionID string, in Submission) (turnID string, err error)
    Interrupt(ctx context.Context, sessionID string) error
    // Retry 复用最后一条用户输入重新执行（不改历史语义，由 seat 截断）。
    Retry(ctx context.Context, sessionID string) (turnID string, err error)
    // RespondPermission / RespondQuestions / RespondPlanApproval 按 requestID 路由，
    // 未知/过期的 requestID 返回 ErrStaleRequest，绝不投递给「当前」的等待者。
    RespondPermission(ctx context.Context, sessionID, requestID string, d permission.Decision) error
    RespondQuestions(ctx context.Context, sessionID, requestID string, answers map[string]string) error
    // Subscribe 从 fromSeq 之后订阅事件；fromSeq=0 表示「只要新事件」。
    Subscribe(ctx context.Context, sessionID string, fromSeq uint64) (<-chan types.TurnEvent, error)
    Snapshot(ctx context.Context, sessionID string) (Snapshot, error)
}

type Submission struct {
    Blocks      types.ModelMessageContent
    DisplayText string          // 用于历史/标题/回显，可为空（纯附件）
    Origin      string          // "desktop" | "cli" | "mobile" | "bot:telegram" ...
    Delivery    Delivery        // Queue | StartNow（busy 语义，对齐主仓库 inputRouting）
    // IdempotencyKey 由 adapter 提供：同一 key 重复提交只产生一轮。
    // 手机重发、Bot 平台重投都靠它去重，seat 保证返回同一个 turnID。
    IdempotencyKey string
    Model          *config.Selection
    PlanEnabled    bool
    PermissionMode string
}

type Delivery string

const (
    // DeliveryQueue 是本轮未结束时排队，结束后自动续发（现状 UI 行为）。
    DeliveryQueue Delivery = "queue"
    // DeliveryStartNow 是打断当前轮并立即开始新轮（对齐主仓库 startNow）。
    DeliveryStartNow Delivery = "startNow"
)
```

**`Delivery` 是 adapter 策略，不是全局开关**（2026-11-19 已确认）：

| Adapter | 默认 Delivery | 理由 |
| --- | --- | --- |
| 桌面输入框 | `Queue` | 现状行为不变，用户点「停止」才中断 |
| 手机远控 | `Queue` | 网络不稳，打断会让用户丢半轮；排队最可预期 |
| Bot（TG / 飞书） | `StartNow` | 聊天式交互：用户再发一条就是「接着说」，期望立刻得到回应 |

`StartNow` 的语义（必须显式定义，不能靠「取消再提交」拼出来）：

1. 若当前轮在跑：发 `interrupt` 语义（追加 `interruptNotice`、历史闭合、`turn.finished{status:"cancelled"}`），
   **不是错误终态**。
2. 再启动新一轮。**队列默认保留**（`keepQueue`）；首版不做 `clearQueueAndSend`，
   因为 Bot 场景队列通常为空。
3. `IdempotencyKey` 必须在**打断之前**去重：平台重投同一条消息不能把正在跑的轮次打断两次。

风险（写进实现注释，不靠兜底掩盖）：**若 Bot 与桌面绑定同一会话，`StartNow` 会打断桌面正在看的轮次。**
首版做法是 Bot 绑定表默认只指向 Bot 自己创建的会话；要绑定到桌面会话时必须显式配置，
并在事件里让所有订阅方看到 `cancelled` 终态（桌面端据此提示「已被其他设备打断」）。

要点：

- **准入策略是 seat 的职责**，不是 UI 的 `IsStreaming` 判断。busy 行为对齐主仓库
  `CommandInbox` 的 `startNow / queue / guide`；本期只做 `queue` + `startNow`，
  `guide`（运行中 steering）留给 parity spec P1-3。
- **交互一律按 `requestID` 路由**：`permission.asked` / `question.asked` 事件带
  `RequestID`，回答必须带回同一个 ID。这把 `permission.Broker` 从「进程单槽」升级为
  「seat 内的请求表」，`plan.Controller` 的 `pendingQuestions/answerCh/approvalCh` 改成
  `map[requestID]chan`（或整体并入 seat）。
- **`permission.Service` 的会话级授权按 seat 隔离**：`sessionAllow` 不再是 Service 实例级
  map，而是每个 seat 一份。现在「本会话始终允许」（`permission.go:140/297`）在桌面同进程
  多会话下已经会相互泄漏。
- **会话级授权的生命周期跟随 seat（已确认 A 方案，2026-11-19）**：
  - 授权表存在 seat 内，**不写盘、不跨 seat、不跨进程**；
  - 会话关闭 / seat 回收 / 应用重启 → 授权全部失效；
  - 语义收敛为「**本次会话本次运行**」，而不是现在的「本次进程」；
  - 与配置里的 `permission.allow/ask/deny` 规则（长期、跨会话）保持两条互不回退的通道：
    配置规则是「用户预设」，seat 授权是「用户刚刚点击的一次性放宽」。
  - 实现注意：`permission.Service` 可以保留为**规则判定器**（无状态部分），
    把 `sessionAllow` / `grantedTools`（方案批准后的授权）搬到 seat。
    `GrantTools` 的 `allowed_prompts` 同样是会话级，一起搬。
- **`TurnLoop` 每 seat 一个实例**：它已经有 `turnMu`（`loop.go:105-130`），
  天然承担「一会话一轮」；不要共用一个 loop 再靠外部锁。
- **`WorkspaceRuntime` 每 workspaceKey 一个**：`SetWorkspace` 不再改既有对象，
  改为「按 key 取或新建」。工具根用**每轮快照**（见 §5）。

### 4.1.1 会话归属必须由内核承载（不是 adapter 自己记账）

已定产品规则（2026-11-19）：**Bot 用独立会话、且可新建会话**；**异步任务结果回创建它的会话**。
这两条要求内核暴露「会话归属」概念，adapter 不能自己维护映射表了事：

1. **`.SessionID` 必须进入工具执行 ctx**：新增
   `tools.ContextWithSession(ctx, sessionID)`（与现有 `ContextWithCallID` 同构，
   见 `tools/call.go:28-45`），由 `SessionSeat` 在调度每个工具前注入。
   现状 `CronCreate` 完全拿不到会话身份，是「结果永远回不到原对话」的根因
   （见 gateway §4.5）。
2. **`CronCreate` / `OffPeakCreate` 写入 `OriginSessionID`**（`CreateOptions` 加字段，
   `automation/scheduler.go:63` / `automation/offpeak.go` 的 `OffPeakTask` 加字段）；
   **模型不能指定该值**，只能由 ctx 捕获，否则模型可把结果写进任意对话。
3. **`AgentService` 暴露会话创建**：
   ```go
   CreateSession(ctx context.Context, req CreateSessionRequest) (*session.Session, error)
   // CreateSessionRequest 至少含 WorkspaceIdentity/WorkspacePath、Title、Origin、ProjectID/GroupID
   ```
   Bot 的「新会话」与手机的「新任务」都走这里，**不各自调 `SessionStore`**。
4. **结果回投规则由 seat 实现**（不在 adapter）：`OriginSessionID` 优先 →
   该 workspace 最近活跃会话 → 新建会话；命中正在跑的会话时按 `Queue` 追加，
   **不能用 `StartNow` 打断用户对话**。

### 4.2 第二阶段验收

- `internal/agent/session/` 新单测：准入串行（并发 Submit 只有一个开跑，其余排队）、
  **`StartNow` 打断语义**（半轮保留 + `interruptNotice` + `turn.finished{cancelled}`，
  **不是** `failed`）、**`IdempotencyKey` 去重**（同一 key 重投只产生一个 `turnID`、
  且不会两次打断当前轮）、中断后历史闭合（悬空 ToolCall 不留给模型）、
  落盘顺序（先 SaveSession 再 RecordTurnUsage）、`requestID` 过期拒绝。
- **会话级授权隔离**：`internal/agent/session/` 测试「一个 seat 的 always-allow 不影响另一个 seat」；
  `permission` 包测试「`Check` 无状态部分（规则/档位/Plan 闸门）不受 sessionAllow 搬迁影响」。
- **任务归属**（§4.1.1）：`tools.ContextWithSession` 注入/读取测试；
  `CronCreate` 在 seat 内创建任务后，`Automation.OriginSessionID` == 当前会话；
  **模型入参里带 `sessionId` 时不生效**（防止模型指定归属）；
  三级回退：创建会话存在 → 回该会话；已删除 → 该 workspace 最近活跃；
  都没有 → 新建。命中正在跑的会话时按 `Queue` 追加，不打断。
- `cmd/cli` 改用 `AgentService`，删除 `cmd/cli/main.go` 里自写的轮次代码；
  CLI 审批改为「回答 requestID」（现在 `cmd/cli/main.go` 用 `approvalResolver` 直接驳回）。
- `ui` 侧：`submitContent` 只剩「组装 Submission + 订阅事件 → 渲染」；
  `-race` 已知项消失（不再有协程直接写 UI 字段）。
- **行为回归**：`ui/p1_chat_test.go`、`ui/tool_events_*.go`、`ui/interrupt_persist_test.go`、
  `internal/agent/automation_runner_test.go` 全绿。

---

## 5. O1：WorkspaceRuntime 与工具绑定（第三阶段）

现状：`ReadTool{Root}`、`BashTool{WorkDir}` 都是可变字段，靠 `SetWorkspaceRoot`
（`tools/paths.go:13 WorkspaceAware`）在进程内切换。这使「同一工具实例被两个会话共享」时
必然互相踩。

方案（从简到繁，选 A）：

- **A（推荐）**：保留工具构造时的 `Root` 为**不可变**；`WorkspaceRuntime` 持有
  `tools.Registry` 的「工厂」，每轮 `Registry.For(workspaceRoot)` 产出一个只含
  rebind 后工具实例的**只读快照**（浅拷贝 map + 替换 WorkspaceAware 工具）。
  `TurnLoop` 每轮取一次快照（它已经 `optionsSnapshot()`，同一模式）。
  代价：每轮多一次 map 拷贝（20 余个工具，可忽略）。
- B：工具入参里带 workspace（`Execute` 已收 `json.RawMessage`，但要改所有工具，且
  模型可见的 schema 会变），不推荐。

同时：

- `PluginProjector.WorkspaceDir` 目前是可写字段（`runtime.go:571`）；改为构造参数，
  投影按 `(workspaceKey, pluginID, server, configHash)` 缓存（`configHash` 已含工作目录，
  见 `plugin/mcp_pool.go:509-510`），池共享不变。
- 记忆库按 `workspaceKey` 取（现在按 `store.ComputeProjectHash(workspacePath)`）；
  **身份键换成主仓库口径**（§6），否则同一物理路径的本地/远程 workspace 会共用一个记忆库。

### 5.1 第三阶段验收

- 并发两个不同工作区的 seat 跑同一批工具：断言 read/write 落在各自根（`-race`）。
- `internal/agent/workspace_test.go` 改造：不再测「SetWorkspace 重绑」，改测「两个 seat 并存互不影响」。
- 插件投影缓存：同一插件在两个工作区 = 两个 MCP 进程登记、各自 cwd 正确。

---

## 6. 第四阶段：身份键与存储接口（网关的前置）

### 6.1 身份键（沿用主仓库口径）

主仓库规则：**身份 key = `workspaceIdentity?.trim() || workspacePath`**。
Go 版目前 `session.Session` 只有 `WorkspacePath`（`session.go:17-21`），没有 identity 字段。

本期改动（**只增不改旧 JSON**）：

```go
type Session struct {
    ...
    // WorkspaceIdentity 是身份隔离键（如 "ssh:host:/path"），空表示本地路径身份。
    // 去重/绑定/缓存/队列/记忆桶一律用 workspaceKey()，不用 WorkspacePath。
    WorkspaceIdentity string `json:"workspaceIdentity,omitempty"`
}

// workspaceKey 是唯一身份键：identity 非空用它，否则回退路径。
func workspaceKey(identity, path string) string { ... }
```

适用范围（与主仓库一致，逐项落到代码）：

| 用途 | 现在用的键 | 改为 |
| --- | --- | --- |
| 会话去重/绑定 | 无（UI 按 `WorkspacePath` 匹配） | `workspaceKey` |
| 记忆库分桶 | `ComputeProjectHash(workspacePath)` | `ComputeProjectHash(workspaceKey)`（旧桶保留只读兼容） |
| 插件投影缓存 | 路径（含在 `configHash`） | `workspaceKey` |
| 队列/seat 键 | `currentDraftKeyLocked`（UI 内） | `sessionID` |
| 请求关联（权限/提问） | 无 | `(sessionID, requestID)` |

**兼容**：旧会话没有 identity → `workspaceKey` 回退路径，行为与现在一致；
迁移不重写历史 JSON，只在读入时归一。

### 6.2 存储接口

```go
type SessionRepo interface {
    Load(ctx context.Context, id string) (*session.Session, error)
    Save(ctx context.Context, s *session.Session) (revision uint64, err error)
    List(ctx context.Context) ([]session.SessionMeta, error)
    // RecordUsage 原子追加（现在是读-改-写，见 session.go:239-261）
    RecordUsage(ctx context.Context, id string, rec types.TurnUsageRecord) error
}

type MemoryRepo  interface { ... }
type ConfigStore interface { Load() (*config.AppConfig, error); Save(*config.AppConfig) error }
type CredentialStore interface { ... } // API Key 与配置分离，便于网关侧集中托管
```

规则：

- **`config.AppHome()` 从全局 var 变为注入项**（现在 `env.go:17-46` 是进程级单例）。
  构造期注入 `RuntimePaths{AppHome, SessionsDir, MemoryDir, PluginsDir}`，
  测试继续用 `SetCustomAppHome`（保留兼容）。
- 会话加 `Revision`；`Save` 带 `expectedRevision`，不匹配返回 `ErrConflict`。
  桌面与网关同存时，冲突必须显式（不能 last-write-wins）。
- `OffPeakQueue` 与 `Scheduler.runningTasks` 落盘（现在纯内存），并区分
  「排队中」与「运行中」两种恢复语义。

### 6.2.1 为什么 revision + lease 是硬性前置（已定 2026-11-19）

产品决策：**网关守护进程与桌面共享同一 `~/.cofellow`**（见
[gateway-multi-device-spec.md](gateway-multi-device-spec.md) §0）。因此下面三条不再有「可选」余地：

| 需求 | 现状证据 | 必须改成 |
| --- | --- | --- |
| **跨进程写互斥** | `session.saveLocked` 只有进程内 `sync.RWMutex`（`session.go:261`），temp+rename 只保证不写坏文件，**不保证不丢更新** | 会话级 lease（`<sessionID>.lease`，含 pid/时间/心跳）+ 过期回收；拿不到 lease 的写入方必须失败而不是排队等 |
| **冲突显式化** | 无 `Revision` 字段，`Save` 全量覆盖 | `Revision` 单调递增；`Save(expectedRevision)` 不匹配 → `ErrConflict`，由 adapter 决定「重载重提」 |
| **配置并发写** | `config.SaveConfig` 是「读盘 → 改 → temp+rename」（`config.go:420-468`），两端同时保存会互相覆盖（模型 Key 与外观都可能丢） | 同一模式：`config.revision` + 写前校验；或单写者（桌面 UI 与网关都经 `AgentService` 改配置） |

**进程模型结论**：共享目录下**同一会话只允许一个活跃 seat**（lease 持有者）。
其它进程要操作同一会话，只能通过持有 lease 的进程（即网关或桌面之一）转发命令。
这是「不引入分布式一致性」前提下唯一安全的选择，也和主仓库
「每个窗口一个 window-scoped Local Host」的边界一致。

### 6.2.2 凭据分离（待定，见 gateway §10）

`config.json` 现在同时存放模型 Key 与 UI 偏好（`config.go:290-306`）。共享目录下建议拆出
`credentials.json`（0600，仅服务端读写），理由：审计、轮换、以及在网关托管时
避免把 Key 交给客户端侧配置同步。此项**待确认后再动**，不在 P3 内实施。

### 6.3 验收

- `session` 包：并发 Save 冲突、旧 JSON（无 identity/无 revision）可读、`RecordUsage` 原子。
- `config` 包：注入的 paths 与 `SetCustomAppHome` 行为一致。
- `agent`：两个 seat 同 workspaceKey 不同 sessionID 互不影响；同 sessionID 双 seat 被拒绝（lease）。
- **跨进程**：两个进程（模拟桌面 + 网关）交替写同一会话，断言「不丢更新 + 冲突可见」
  （用 `go test` 起两个子进程或同一测试内两个独立 Store 实例模拟）。
- **lease 过期**：持有者崩溃（不释放）后，第二个进程能在 TTL 后接管，且不会读到半写状态。

---

## 7. 实施顺序与依赖（不要并行抢同一文件）

| 阶段 | 内容 | 依赖 | 可并行度 | 预估 |
| --- | --- | --- | --- | --- |
| **P0** | `TurnEvent` + `TurnSink`（§3）；删除 `WithParentTurn`；修 detached 串台 | 无 | 单线（改 `core/types`、`core/loop`、`model`） | 1–2 天 |
| **P1** | `SessionSeat` + `AgentService`（§4）；CLI/UI adapter 化 | P0 | UI 与 CLI 可两人并行，但 seat 单线先落地 | 4–6 天 |
| **P2** | `WorkspaceRuntime` + 工具快照 + 插件投影（§5） | P1 | 与 P3 可部分并行 | 2–3 天 |
| **P3** | 身份键 + Repo 接口 + revision + lease（§6） | P1 | 与 P2 并行（改 `session`/`config`，避开 `agent`） | 4–5 天 |
| **P4** | 网关 / Bot adapter（不在本文范围） | P0–P3 | 见 [gateway-multi-device-spec.md](gateway-multi-device-spec.md) | — |

**车道划分**（避免与既有并行会话冲突）：

- P0 独占：`internal/core/types`、`internal/core/loop`、`internal/model`、`internal/core/subagent/events.go`。
- P1 独占：`internal/agent`（新增 `session/`）、`internal/ui/chat.go`、`internal/ui/composer_queue.go`、`cmd/cli`。
  **P1 还要动**：`internal/tools/call.go`（加 `ContextWithSession`）、`internal/automation/{scheduler,offpeak,tools}.go`
  （`OriginSessionID`）——这两处与 P2 的 `internal/tools/*` 有交叉，**必须先声明车道**：
  P1 只加「会话键与字段」，P2 只加「工作区快照」，两者不同文件、不同 symbol。
- P2 独占：`internal/tools/{bash,builtin,search}`、`internal/plugin/*`、`internal/agent/runtime.go`。
- P3 独占：`internal/session`、`internal/config`、`internal/memory/store`。

> **重要**：P1 的 `OriginSessionID` 落地依赖 P3 的 `Revision` 才能保证跨进程安全，
> 但**可以先做进程内版本**（`OriginSessionID` 字段 + 三级回退），跨进程 lease 在 P3 补齐。
> 顺序上不是硬依赖，只是「跨进程共享」这个能力要等 P3。

`internal/ui` 其余 60 余个文件在 P1 期间尽量不动（除接缝三处：`submitContent`、事件订阅、审批/提问回答）。

---

## 8. 明确不做的事

- **不**把 `ChatMessageItem` / parts 渲染搬进 core：它是呈现投影，留在 UI（§4 表格明确保留）。
- **不**在 core 里引入 `internal/session` 依赖：存储只经 Repo 接口。
- **不**为兼容而保留 `WithParentTurn`；P0 直接删除并改所有调用点（当前只有 `loop.go:504` 一处）。
- **不**用超时/重试掩盖同步问题（`AGENTS.md` 明确禁止）；冲突与过期请求一律显式报错。
- **不**改 `PROGRESS.md` 与并行会话正在编辑的文件；本文只做规范与状态登记。

---

## 9. 风险与待确认

| 风险 | 说明 | 缓解 |
| --- | --- | --- |
| 事件粒度 | 逐 token 事件在网络上开销大（手机/TG） | 协议层做合并（16–50ms 一批）；本机 adapter 不合并。合并逻辑放 adapter，不放 core |
| seq 与并发 | 多步工具并发时事件乱序 | `Emit` 在 sink 实现内串行化并分配 seq；core 不保证跨 goroutine 顺序，由 seat 统一入口 |
| 历史投影兼容 | `hydrateMessagesLocked` 依赖持久化形态（正文/toolCalls 同条消息） | P1 不改持久化形态，只改写入者；投影保持 |
| Reasoning 未落盘 | 现在只在内存（`ui/chat.go` Parts），历史里没有 `BlockReasoning` | 属于 `agent-orchestration-parity-spec.md` 已知缺口，本文不引入；若网关要重放思考，需先补持久化 |
| 项目偏好与全局配置 | 项目级 execution 在 UI（`project_execution.go`） | 保持 UI 侧解析，seat 只收 `TurnOptions`，避免把产品偏好塞进内核 |

待确认（需用户拍板后再动代码）：

1. ~~`Delivery` 首版范围~~ — **已定（2026-11-19）**：桌面与手机 `Queue`，Bot `StartNow`；
   `guide`（运行中 steering）留给 parity spec P1-3。
2. ~~会话级授权生命周期~~ — **已定（2026-11-19）**：跟随 seat（A 方案），不落盘、不跨进程。
3. ~~`Snapshot` 范围~~ — **已定（2026-11-19）**：完整消息历史 + 分页（B 方案），
   见 [gateway-multi-device-spec.md](gateway-multi-device-spec.md) §4.3。
4. **待定**：`StartNow` 打断时，队列默认保留（`keepQueue`）是否够用？
   若 Bot 要给用户「清空队列重新开始」的入口，再补 `clearQueueAndSend`。
5. **待定**：Bot 绑定到「非 Bot 创建的会话」时，是否允许 `StartNow` 打断桌面轮次？
   当前建议默认禁止，需显式配置开启。

**已定（2026-11-19）**：

- 「异步任务结果归属」：回创建它的会话 → 该 workspace 最近活跃会话 → 新建（见 §4.1.1）。
- 「Bot 会话」：独立会话 + 允许新建；结果不混入用户已有对话。
- 「共享 `~/.cofellow`」：跨进程 revision + lease 是硬性前置（见 §6.2.1）。

---

## 10. 2026-11-21 转向：接口开放、前端零业务（K1–K4）

> 目标（用户拍板）：**内核自洽、接口开放，CLI / Bot / 手机等任何前端只做「渲染事件 + 翻译输入」，
> 不各自实现轮次编排、审批路由、落盘、错误分类。** GUI 体验优化不在本节范围。
> 当前基线：`go build ./...`、`go vet ./...` 通过，`go test ./internal/...` 全绿（2026-11-21，HEAD 31816763）。

### 10.1 残留业务逻辑下沉清单（A 表，K2 内完成）

| # | 现在位置 | 下沉到 | 说明 |
| --- | --- | --- | --- |
| 1 | `ui/composer_queue.go` 队列 + `chat.go` 轮末自动续发 | `AgentService.Submit` 准入 | 内容块进内核；`ui.Bitmap` 缩略图留 UI 按 submission id 映射 |
| 2 | `ui/message_actions.go` 编辑截断与重试直写 `CurrentSession.Messages` | `seat.TruncateAt` + `AgentService.Retry` | §4 明令「UI 不能直写 Messages」 |
| 3 | `ui/chat_errors.go:classifyTurnError` | `internal/agent/session` | 错误文案与 retryable 判定 Bot/CLI 也要用 |
| 4 | `ui/chat.go:ensureSessionForSubmitContent` 标题派生 | `AgentService.CreateSession` | 标题规则进内核，各端命名一致 |
| 5 | `ui/chat.go:interruptNotice`（死代码，与 `session/finish.go` 双定义） | 删除，用内核常量 | 卫生清理 |
| 6 | `ui/attachments.go:contentWithAttachments/attachmentsFromContent` | `core/types`（纯逻辑） | `loadAttachment` 缩略图留 UI |
| 7 | 子代理事件走 `StreamCallbacks.OnSubagentEvent` 旁路 | 并入 `TurnEvent{EventSubagent}` | kind 定义了无人发射；adapter 只留一个订阅口 |

**不**下沉（呈现投影，各端自绘）：`hydrateMessagesLocked` / `ChatMessageItem` / parts 渲染、主题、布局。

### 10.2 K1：交互事件 + 请求表下沉（✅ 已完成 2026-11-21）

现状：requestID 请求表长在 `ChatApp.PendingPermissions`，`permission.asked` /
`question.asked` / `plan.approval.asked` 三个事件定义了却零发射，跨端答复无从谈起。

改法（**搬运既有 UI 实现，不重写语义**）：

1. `permission.RequestBroker`（`internal/core/permission/broker.go`）实现 `permission.Broker`：
   登记请求表（RequestID + FIFO 多卡）→ 发 `permission.asked` 事件（ctx sink）→
   `OnAsked` 回调通知宿主展示 → 阻塞等 `RespondPermission(id)` 或 ctx 取消。
2. `plan.Controller`：`AskQuestions` / `AwaitApproval` 入口盖 RequestID、发
   `question.asked` / `plan.approval.asked` 事件；`SubmitAnswersByID` / `ApprovePlanByID` /
   `RejectPlanByID` 按 ID 答复，过期/不匹配拒绝。
3. UI 的 `AskPermission` 变为委托（测试契约不变）：展示态由 `OnAsked` 回调建，
   `SubmitPermissionByID` 转调 `RespondPermission` + UI 自己的「拒绝并停止」取消。
   远端 adapter 只依赖事件 + `Respond*`，**不实现 Broker**。

双通道说明：`OnAsked` 是嵌入式 UI 的本地快路径（无 sink 的直调/测试场景也出卡）；
事件是远端订阅通道。展示态按 RequestID 键控，双通道幂等。

**补充（2026-12-01 跨端结算）**：`OnSettled` 与 plan 的 notify 只服务嵌入式宿主，
不进事件流，于是 PC 答复后手机/Web 收不到「这单结束了」，卡片只能加不能减。现在
`permission.asked / question.asked / plan.approval.asked` 各有配套的
`*.settled`（payload `InteractionSettledPayload{RequestID, SessionID, Outcome, Reason}`），
在**等待函数退出处**统一发（`AskPermission` / `AskQuestionsOutcome` / `AwaitApproval`
的 defer，天然覆盖作答 / 忽略 / 超时自动继续 / ctx 取消 / 离开计划模式），
与 asked 同处一条事件环，重放按 seq 抵消。resolver 同步路径不发 asked，也不发 settled。
settled **不是** notable 事件（`isNotable` 与 `notify.Decide` 都不放行），
`notify.Notifier.HandleEvent` 只拿它撤掉对应通知。

**实施记录**：`internal/core/permission/broker.go`（RequestBroker）、
`internal/core/types/{events.go,request_id.go}`（三个 asked 负载 + `NewRequestID`）、
`internal/core/plan/controller.go`（请求 ID + 事件 + by-ID 答复）、
`internal/ui/permission_prompt.go`（委托 + 展示投影）、main/cmd-app 接线换 `chatApp.Requests`。
验收：`internal/core/permission/broker_test.go` 六条（事件发射/按 ID 答/过期拒绝/多卡
FIFO/ctx 取消清理/无 sink 不 panic）、`internal/core/plan/request_id_test.go` 三条
（提问路由/批准路由/驳回路由）；`go test ./internal/ui/` 零断言改动全绿
（仅 `session_execution_parity_test.go` 的展示态构造改为走真实内核请求表，断言更强）。

### 10.3 K2：AgentService + 事件订阅（✅ 核心已完成 2026-11-21）

`internal/agent/service` 已落地（`service.go` / `submit.go` / `events.go` /
`session_ops.go` / `derive.go` / `helpers.go`）：

- **提交编排**：`Submit`（异步，Queue 排队自动续发 / StartNow 打断后续跑 /
  `IdempotencyKey` 重投去重）与 `Execute`（同步等结果）；队列项经 seat 的 `Ref`
  映射回提交记录（不按内容猜）；收尾（落盘/用量/中断标记）统一走 `seat.ExecuteTurn`。
- **事件订阅**：每会话 512 条事件环 + `Subscribe(fromSeq)` 断点续订（新轮 seq
  归零不被旧 fromSeq 误滤）+ `Snapshot`（消息历史 + pendingInteractions + lastTurnId/lastSeq）。
- **交互**：`RespondPermission/RespondQuestions/RespondPlanApproval` 按 requestID 路由。
- **会话**：`CreateSession`（标题派生）/ `Retry`（截断重放）/ `Interrupt` /
  `SetSessionMode` / `SetSessionModel`。
- **下沉完成**：错误分类 `agent/session.ClassifyTurnError`（UI 委托）+
  `TurnLoopOptions.ErrorClassifier` 注入 + `TurnFinishedPayload` 增 `ErrTitle/
  ErrDetail/Retryable`（远端不自写文案）；标题派生 `service.DeriveTitle`（UI 委托）；
  `interruptNotice` UI 死副本已删（内核 `session.InterruptNotice` 唯一）。

**A 表偏离（已定，有依据）**：
- **#6 附件转换不迁**：`ContentBlock` 已是各端公共内容格式，Bot/手机直接构造块即可；
  UI 的 Attachment⇄Block 转换含缩略图，属呈现投影，留 UI。
- **#7 子代理事件暂不并入 TurnEvent**：`subagent.Manager.AddSink` 本就是内核公共
  多订阅口，任何前端可直接订阅；并入统一事件流（按 ParentCallID 归属会话）等
  网关需要跨流有序重放时再做。

**K2.5（✅ 已完成 2026-11-21）**：UI 的 `submitContent` 已切到 `service.Submit`：
准入排队、协程调度、落盘收尾全部在内核，UI 只做展示定稿
（`service_adapters.go` 的 OnStarted/OnFinished/OnEvent/PrepareRunner 四钩子）。
展示数据经 `Submission.ClientRef` 关联（附件缩略图/消息项）；排队展示行起跑时
按 ClientRef 移除；编辑/重试截断走 `service.TruncateAt`（内核拥有截断语义）。

实施中修复的四个缺陷（均有测试/验证依据）：
1. **取消登记窗口**：cancel 原在执行协程里登记，Submit 返回后立即 Stop 会落空
   （多步轮次挂死）——改为起跑前同步 `seat.SetCancel`；
2. **续发 ctx**：排队续发沿用上一轮即将 cancel 的 ctx，续发轮瞬间取消——改用独立 ctx；
3. **seat 状态泄漏**：runner 缺失等早返回不经 FinishTurnWith，seat 卡 running
   阻塞续发——runTurn 显式 `seat.FinishTurn`；
4. **历史视图分叉**：UI 收尾把会话视图覆盖成不含中断标记的 `Outcome.History`
   （store 的 LoadSession 曾返回缓存活指针，中断标记从会话里「消失」）——
   `TurnDone.HistoryAfter`（收尾定稿历史）+ `Session.Clone` 快照语义。

顺带修复：`go saveSidebarState` 无锁读活 map 的数据竞态（`saveSidebarStateAsync`
goroutine 内锁内取快照——提前拍快照会被过期状态覆盖，两种都要不得）。

**遗留（既有竞态族，非本次引入，HEAD 同红）**：usage 扫描与 composer 内联编辑的
`-race` 红（spec §3.2 已记录），独立治理。

### 10.4 K3：CLI headless 验收（✅ 已完成 2026-11-21）

`cmd/cli` 已删自写编排，完全走 `service`：`runTurn` = `Submit/Execute` + 事件订阅渲染；
三个交互事件在终端按 RequestID 应答（`svc.Respond*`），stdin 归事件协程独占
（与 REPL 共用一个 reader，不抢字节）。无交互审批策略：stdin 非终端一律 Deny
（显式拒绝，绝不静默放行）；`ZCODE_CLI_ALLOW_TOOLS` 逗号名单为脚本模式预批白名单
（会话级 ScopeSession 放行）。CLI 是「任何前端零编排」契约的第一个实证。

### 10.5 K4：身份键 + 存储仲裁（待做，用户已确认可缓）

`workspaceKey` / `Session.WorkspaceIdentity`（旧 JSON 零值兼容）、`SetWorkspace` 不改共享
基础实例、记忆分桶换 key、revision + 会话 lease（§6.2.1 的硬前置）。

### 10.6 车道与顺序

K1→K2→K3 关键路径已完成；K4 独立。**剩余**：K2.5 UI 切 service.Submit；
K4 在网关/守护进程立项前完成即可。**非目标**：bot/传输层（K5）、GUI 体验、
破坏性持久化变更。
