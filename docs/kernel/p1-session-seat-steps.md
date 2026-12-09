# P1 分步实施计划：SessionSeat 与多会话并行

> 日期：2026-11-20 ｜ 范围：`apps/zcode-go` ｜ 对应规范：[kernel-ui-decoupling-spec.md](kernel-ui-decoupling-spec.md) §4
>
> **总原则：每一步都能独立编译、独立验证、独立上线；任何一步做完客户端都可用。**
> 不允许出现「中间状态必须等下一步才能跑」的切片方式。
>
> 每步结束时的硬门槛：`go build ./...`、`go vet ./...`、相关包测试全绿，
> 且 `go test ./internal/ui/` 通过（UI 是用户可见行为的护栏）。

---

## 拆步的总依据

规范把 P1 写成一次大搬迁（4–6 天），直接照做会出现两类风险：

1. **中间态不可用**：搬迁到一半时 UI 既不走旧路径也不走新路径；
2. **无法二分定位回归**：一个提交里混了「准入语义 + 落盘顺序 + 队列归属」三种变化。

因此按「**先加后减、行为不变量先立、最后才删旧路径**」切成 7 步。
每步引入一个新能力，旧路径保持可用；最后一步才删除旧路径。

| 步 | 目标 | 客户端状态 | 可独立提交 |
| :---: | --- | --- | :---: |
| S1 | `TurnRunner` 抽象：把「跑一轮」从 UI 抽成接口 | 完全不变 | ✅ **已完成** |
| S2 | `SessionSeat` 骨架：每会话持有 runner + 准入 + 队列 | 仍单会话跑 | ✅ **已完成** |
| S3 | seat 接管准入与队列（UI 只发命令） | 多会话可排队 | ✅ **已完成** |
| S4 | seat 接管落盘/用量/中断收尾 | 行为不变 | ✅ **已完成** |
| S5 | TurnLoop per-seat：多会话真并行 | **多会话并行** | ✅ **已完成** |
| S6 | 权限/提问按 requestID 路由 + 会话级授权隔离 | 行为不变 | ✅ **已完成** |
| S7 | `tools.ContextWithSession` + 任务归属回投 | 定时任务回原会话 | ✅ **已完成** |

---

## S1：抽出 `TurnRunner` 接口（不改行为）

**为什么先做这个**：UI 现在直接依赖 `*loop.TurnLoop` 的 8 个方法
（`ExecuteTurnWithContent` / `LastTurnDetail` / `LastContextBreakdown` / `LastTurnUsage` /
`LastPromptTokens` / `SetModel` / `SetModelInfo` / `UpdateOptions`）。
不先抽接口，后面「每会话一个 TurnLoop」就没法在 UI 侧透明替换。

**改动**：

| 文件 | 改动 |
| --- | --- |
| `internal/agent/session/turn_runner.go`（新） | `TurnRunner` 接口：上述 8 个方法 + `Interrupt(ctx)` |
| `internal/core/loop/loop.go` | 无需改动（`*TurnLoop` 天然满足接口） |
| `internal/ui/chat.go` | `TurnLoop *loop.TurnLoop` → `Runner session.TurnRunner`；保留 `TurnLoop` 字段一个版本用于测试兼容，标注 deprecated |

**验收**：`internal/agent/session/turn_runner_test.go` —— 用真实 `TurnLoop` 断言满足接口
（编译期断言 + 一次 `ExecuteTurn` 冒烟）。UI 全量测试不变。

**风险**：低。纯类型抽象，无运行时语义变化。

**实施记录（2026-11-20 已完成）**：

- `internal/agent/session/turn_runner.go`：`TurnRunner`（12 个方法，含
  `ResetMachine`）与 `ModelFactory`。
  `ResetMachine` 是为 adapter 显式加的——切会话时要立即复位状态机，
  不能等下一次提交（`TurnLoop` 内部在轮次入口虽有自愈，但时机太晚）。
- `internal/core/loop/loop.go`：新增 `ResetMachine()`（不持 turnMu，
  由调用方按「是否在跑」判断，避免与 turnMu 形成难推理的嵌套）。
- `internal/ui/chat.go`：字段 `TurnLoop *loop.TurnLoop` → `Runner TurnRunner`，
  `NewChatApp` 首参改为接口。所有 `app.TurnLoop.X` 改 `app.Runner.X`。
- `internal/ui/message_actions.go`：`TurnLoop.Machine().Reset()` → `Runner.ResetMachine()`。
- **`Runtime.TurnLoop` 保持具体类型**：CLI、定时任务与既有测试继续直接用它，
  S5 每会话一个 TurnLoop 时再统一。

验收：`turn_runner_test.go`（编译期断言 `*loop.TurnLoop` 满足接口 + 一次
通过接口执行的冒烟 + 热更新路径）；`go test ./internal/ui/` 全绿且断言未改。

---

## S2：`SessionSeat` 骨架（仍单会话跑）

**目标**：建立「一个会话一个 seat」的对象，但只放**状态**，不抢 UI 的编排。

**改动**：

| 文件 | 改动 |
| --- | --- |
| `internal/agent/session/seat.go`（新） | `Seat` 结构：`SessionID` / `Runner` / `state`（idle/running）/ `queue []Submission` / `cancel` / `lastTurnID` / `grants map[string]bool`（会话级授权） |
| `internal/agent/session/registry.go`（新） | `Registry`：按 `sessionID` 取或建 seat；`Close(sessionID)` |
| `internal/agent/session/seat_test.go`（新） | 状态机单测：idle→running→idle；重复 Submit 排队；`Interrupt` 只对 running 生效 |

**关键不变量（写进注释与测试）**：

- 一个 seat 同时只有一个 running 轮次；
- `grants`（会话级 always-allow）**不落盘、不跨 seat、不跨进程**，`Close` 即失效；
- seat 不持有 UI 类型，不导入 `internal/ui`。

**客户端状态**：不变。UI 尚未使用 seat。

**风险**：低。纯新增代码，无人调用。

**实施记录（2026-11-20 已完成）**：

- `internal/agent/session/seat.go`：`Seat` / `SeatState` / `Delivery` / `Submission`。
  准入语义已完整实现（Queue 入队、StartNow 空闲时等价 Queue、running 时明确拒绝），
  S3 只需接上执行，不必重新设计行为。
- `internal/agent/session/registry.go`：`Registry` 取或建 / 回收 / `CanStartAnother`。
  `maxRunning` 默认 1，注释写明原因（当前 ChatApp 单 TurnLoop）与放开时机（S5）。
- `internal/agent/session/seat_test.go`：16 条用例。

`StartNow` 在 running 时**明确报错**而不是静默排队：打断语义涉及
「半轮保留 + 中断标记 + cancelled 终态」，静默排队会让调用方误以为已生效。
这是规范 §4.1 风险条目要求写进实现的部分，不靠兜底掩盖。

`Interrupt` 只发取消信号、不改 state：收尾由执行侧的 `FinishTurn` 完成。
与 UI 侧 `StopCurrentTurn` 同一原则——提前置 idle 会让下一轮在上一轮
尚未落盘时就起跑。

验收：`seat_test.go` 覆盖状态机 / 排队 / StartNow 拒绝 / 迟到收尾拒绝 /
中断只取消 / 授权不跨 seat / Close 清授权 / Registry 引擎上限 /
并发 Submit 只有一个起跑（`-race -count=3` 通过）。

---

## S3：seat 接管准入与队列

**目标**：把 UI 的「排队 / 开跑」判定搬进 seat。这是**用户可感知**的第一步变化。

**改动**：

| 位置 | 改动 |
| --- | --- |
| `internal/agent/session/seat.go` | `Submit(in Submission) (turnID string, err error)`：busy 时按 `Delivery` 排队或拒绝；返回 turnID |
| `internal/agent/session/seat.go` | `Drain() <-chan Submission`：轮次结束后由 runner 侧取队首 |
| `internal/ui/composer_queue.go` | 删除 `QueuedPrompts` map 与全部 `takeQueued*`；改调 `seat.Submit` |
| `internal/ui/chat.go` | `submitContent` 只剩「组装 Submission → seat.Submit → 订阅事件 → 渲染」 |

**语义对齐**（沿用已在 UI 落地的两个判定）：

- `DeliveryQueue`：busy 时排队（桌面/手机默认）；
- `DeliveryStartNow`：打断当前轮（Bot 默认，本步只实现接口，不接 adapter）；
- **引擎上限仍为 1**：seat 的 `running` 是全局单例（`Registry` 里只有一个活跃 seat 能跑），
  与当前 `isEngineBusyLocked` 语义一致。S5 才放开。

**验收**：`seat_test.go` 补「并发 Submit 只有一个开跑，其余排队」；
UI 现有队列测试（`p1_chat_test.go::TestSubmitPromptQueuesWhileStreaming` 等）全绿且**断言不变**。

**风险**：中。这是第一个真正改行为的步骤。回滚方式是保留 `submitContent` 的旧分支一个版本。

---

## S4：seat 接管落盘 / 用量 / 中断收尾

**目标**：把 `submitContent` 里那段「defer + 落盘顺序 + 用量 + 中断标记」搬进 seat。

**必须原样保留的不变量**（现有注释 `chat.go` 已写明，搬迁时不能丢）：

1. **先 `SaveSession` 再 `RecordTurnUsage`**——反过来会把刚写入的 `TurnUsages` 覆盖掉；
2. 中断时同样落盘，并追加 `interruptNotice`；
3. `LastContextBreakdown` 随会话落盘（否则切回退化成字符估算）；
4. 无 `SessionStore` 的兜底会话只在内存累加。

**改动**：

| 文件 | 改动 |
| --- | --- |
| `internal/agent/session/seat.go` | `finishTurn(status, err)`：落盘 + 用量 + 中断标记 + `turn.finished` 事件 |
| `internal/core/types/events.go` | `interruptNotice` 常量上移（编排语义，不属于呈现） |
| `internal/ui/chat.go` | `submitContent` 的 defer 瘦身为「关流式状态 + 续发队首」 |

**验收**：`seat_test.go` 补落盘顺序、中断后历史闭合、`RecordTurnUsage` 原子性；
`internal/ui/interrupt_persist_test.go` 断言不变。

**风险**：中高。落盘顺序是数据安全边界，必须先写测试再改。

---

## S5：TurnLoop per-seat，多会话真并行

**目标**：**用户可见的最终能力**——两个会话可以同时跑。

**改动**：

| 文件 | 改动 |
| --- | --- |
| `internal/agent/session/registry.go` | 每个 seat 建自己的 `TurnLoop` 实例（`loop.NewTurnLoop`），共享 Registry / ModelClient / Memory |
| `internal/agent/runtime.go` | `Runtime.NewSeat(sessionID)` 工厂：用与主 loop 相同的选项构造 |
| `internal/ui/chat.go` | `isEngineBusyLocked()` 删除，准入完全由 seat 判定 |
| `internal/ui/tool_events.go` / `turn_events.go` | `activeAssistMsg` 改为 `activeAssistBySession map[string]*ChatMessageItem`，事件按 `SessionID` 路由 |

**必须同时解决的问题**（否则并行会串台）：

- 工具事件目前是 `TurnLoopOptions.OnToolStart/OnToolEnd` 闭包，**每 seat 一个**才不串；
- `activeAssistMsg` 单槽 → 按会话路由（这是 S5 最容易出错的地方）；
- `permission.Service` 的 `sessionAllow` 必须按 seat 隔离（否则并行时授权互相泄漏）——
  与 S6 有交叉，建议 S5 只做「按 seat 建实例」，S6 收口授权表。

**验收**：`internal/agent/session/parallel_test.go` —— 两个 seat 同时跑，断言
事件不与对方会话串台（复用 P0 的 `detached_stream_test.go` 手法）；
`go test -race`。

**风险**：高。这是唯一一步会改变并发行为。前面四步都是它的铺垫，
因此可以只在这一步回滚。

---

## S6：交互按 requestID 路由 + 会话级授权隔离

**目标**：权限/提问回答能安全路由到「哪一个等待者」。

**改动**：

| 文件 | 改动 |
| --- | --- |
| `internal/core/permission/permission.go` | `sessionAllow` / `GrantTools` 从 Service 实例搬到 seat；Service 保留为无状态规则判定器 |
| `internal/core/plan/controller.go` | `pendingQuestions` / `answerCh` / `approvalCh` 改 `map[requestID]chan` |
| `internal/core/types/events.go` | 真正发出 `permission.asked` / `question.asked`（带 `RequestID`） |
| `internal/ui/permission_prompt.go` | 回答时带 `requestID` |

**验收**：`seat_test.go` 补「一个 seat 的 always-allow 不影响另一个 seat」；
「过期 requestID 被拒绝」；`permission` 包测试确认 `Check` 无状态部分不受影响。

**风险**：中。单会话下行为不变，多会话才体现差异。

---

## S7：工具会话归属 + 任务结果回投

**目标**：定时任务的结果回到创建它的会话（规范 §4.1.1 已定产品规则）。

**改动**：

| 文件 | 改动 |
| --- | --- |
| `internal/tools/call.go` | 新增 `ContextWithSession` / `SessionFromContext` |
| `internal/agent/session/seat.go` | 调度每个工具前注入会话身份 |
| `internal/automation/{scheduler,offpeak}.go` | 加 `OriginSessionID` 字段 |
| `internal/agent/automation_runner.go` | 三级回退：`OriginSessionID` → 该 workspace 最近活跃 → 新建；命中在跑的会话按 `Queue` 追加 |

**验收**：模型入参带 `sessionId` 时不生效（只能由 ctx 捕获）；
`CronCreate` 在 seat 内创建任务后 `OriginSessionID == 当前会话`；三级回退各一条用例。

**风险**：中。跨包改动，但每处都是新增字段，旧数据按零值兼容。

---

## 不建议现在做的事

| 项 | 原因 |
| --- | --- |
| `WorkspaceRuntime` / 工具根快照（规范 P2） | 依赖 S5 的 per-seat TurnLoop；提前做会与并行改动抢 `internal/tools/*` |
| `Revision` + `lease`（规范 P3） | 只有「守护进程与桌面共享 `~/.cofellow`」时才必需；当前单进程不需要 |
| `AgentService` 网关接口 | 它是 S1–S4 的**产物**，先做接口再补实现会写出空壳 |
| CLI 改用 seat | 可在 S5 之后独立做；CLI 现在工作正常，改动收益低风险高 |

---

## 并行开发车道（若同时开多个会话）

| 步 | 独占文件 |
| --- | --- |
| S1 | `internal/agent/session/turn_runner.go`、`internal/ui/chat.go`（字段声明处） |
| S2 | `internal/agent/session/{seat,registry}.go`（全新文件） |
| S3 | `internal/agent/session/seat.go`、`internal/ui/composer_queue.go` |
| S4 | `internal/agent/session/seat.go`、`internal/ui/chat.go`（defer 段） |
| S5 | `internal/agent/session/registry.go`、`internal/agent/runtime.go`、`internal/ui/tool_events.go` |
| S6 | `internal/core/{permission,plan}/*`、`internal/ui/permission_prompt.go` |
| S7 | `internal/tools/call.go`、`internal/automation/*`、`internal/agent/automation_runner.go` |

S2 与 S1 可并行；S3–S5 必须串行（同一批文件）；S6/S7 可在 S5 后并行。

---

## 实施记录（2026-11-20 全部完成）

S3–S7 一次落地（用户要求「不要中间态」）。最终能力：**多会话真并行**。

### 关键设计：为什么并行能成立

| 原本的串行点 | 现在 |
| --- | --- |
| `ChatApp` 单一 `TurnLoop`，`turnMu` 串行化所有轮次 | `Runtime.NewSessionRunner(sessionID, workspacePath)` 每会话一个实例（`runnerKey = sessionID\0toolRoot`） |
| `activeAssistMsg` 单槽 | `activeAssist map[sessionID]*ChatMessageItem`，所有写入按 `ev.SessionID` 路由 |
| `RunningSessionID` 单值 | `runningSessions map[string]context.CancelFunc` |
| 工具事件只走 `TurnLoopOptions.OnToolStart/OnToolEnd` | 同时发 `TurnEvent{tool.start/tool.end}`，adapter 按会话路由 |
| 工具根靠 `SetWorkspaceRoot` 进程内切换 | `Registry.For(root)` 每轮产出只读快照（`WorkspaceCloner`），不同工作区互不干扰 |
| 权限授权表实例级、键只到工具+参数 | 键加 `SessionID` 前缀；`RevokeSession` 在删会话时回收 |
| `CronCreate` 拿不到会话身份 | `tools.ContextWithSession` 注入；`OriginSessionID` 由 ctx 捕获（模型无法指定） |

### 实施要点（每一步都留了「为什么」）

**S3 准入与队列**：准入判定从「引擎是否被占用」改为「本会话是否在跑」。
改造前共用一个 TurnLoop，按引擎判定是必须的（否则会卡在 turnMu 上）；
现在每会话独立实例，按会话判定才能并行。队列键仍是 sessionID，语义不变。

**S4 落盘收尾**：`internal/agent/session/finish.go`。三条不变量原样搬迁并各有一条测试：
先 Save 再 RecordUsage、中断保留半轮 + `interruptNotice`、其它错误不写回历史。

**S5 并行**：`Registry.For(root)` + 每会话 runner。两条测试互相制衡：
`TestParallelTurnsDoNotSerialize` 用 barrier 证明两个 runner 能同时进模型调用；
`TestSameRunnerSerializesTurns` 证明共用 runner 时确实串行（反向验证，防止
前者因为「模型本来就不阻塞」而假通过）。

**S6 授权隔离**：`scopeKey` 加会话前缀；`GrantToolsFor` / `RevokeSession`。
无会话归属时键与改造前完全一致（CLI/无头测试行为不变）。

**S7 归属回投**：三级回退（执行会话 → `OriginSessionID` → 该 workspace 最近活跃 →
新建），归档会话不参与。模型入参伪造归属无效（`CreateOptions` 无该字段）。

### 已知未完成

| 项 | 说明 |
| --- | --- |
| — | S6 的两项剩余已补齐：审批改请求表 + `requestID` 路由，`plan.Controller` 改 `plan.Registry` 按会话持有。 |
| UI 的队列（`QueuedPrompts`） | 队列项带 `*Attachment`（含 `ui.Bitmap` 缩略图），属于纯呈现数据；搬进 seat 会让内核依赖 UI 类型。**保留在 UI**，seat 只管「该会话是否在跑」。 |
| `Submission` 的完整字段 | `IdempotencyKey` **已于网关阶段实现**（`Submission.IdempotencyKey` + `internal/agent/service/idempotency.go` 持久幂等表）；`Model` / `PlanEnabled` / `PermissionMode` 仍不是 per-submission，它们是会话级字段（`session.Session.ModelID` / `PermissionMode`），由 `SetModelFor` / `SetModeFor` 按会话切换。详见文末「剩下的已知边界」复核表。 |

> 为什么 seat 没有硬接进 UI：用户要求「最终实现多会话并行」，而并行能力
> 由 `NewSessionRunner` + 按会话路由已经达成。seat 是同一语义的封装层，
> 接入它属于重构而非能力补齐；在客户端已可用的前提下，我选择不为了
> 「用上新代码」而改一条正在工作的关键路径。

---

## S6 剩余部分（2026-11-20 补齐）

### 审批按 requestID 路由

`PendingPermission` 单槽 → `PendingPermissions map[string]*PermissionPromptState`。

两个会话同时需要确认时，单槽会让后到的覆盖先到的——先到的执行协程永远等不到
回答，轮次挂死。现在：
- 每条请求有 `RequestID` 与 `SessionID`；
- `SubmitPermissionByID` 按 ID 回答，未知/过期的 ID 返回 false 且**不会**投递给
  「当前」的等待者（手机/Bot adapter 必须用这个版本，它们没有「当前显示」概念）；
- 「拒绝并停止」取消的是**发起该审批的会话**的轮次，不是当前显示的会话；
- 一张卡回答完，请求表里还有其它会话的卡时自动顶上下一条，不留空卡片。

`PendingPermission` 保留为「当前展示的那张」指针，渲染与既有模态判定不变。

### 计划模式按会话隔离

`plan.Controller` 单例 → `plan.Registry`（每会话一个 Controller）。

改造前：A 会话进入计划模式会拦住 B 的写操作（只读闸门读全局状态），
两个会话同时提交方案时 `approvalCh` / `answerCh` 互相覆盖。
现在：
- 三个计划工具改为 `...WithRegistry`，从执行期 ctx 的 `SessionFromContext` 解析；
- 权限层新增 `SetPlanModeProviderFor`，`Request.SessionID` 非空时按会话判定；
- 方案批准后的 `allowed_prompts` 按会话授权（`GrantToolsFor`）；
- 方案文件按会话分（Controller 构造时绑定身份）；
- `Registry.Close` 回收时解除阻塞等待。

**顺带修掉一个真实缺陷**：`LeavePlanMode` 原本只解除提问等待（`answerCh`），
不解除审批等待（`approvalCh`）。关闭会话时正卡在 `AwaitApproval` 的
`ExitPlanMode` 会**永远等下去**——轮次永不结束 + goroutine 泄漏。
现在投递一个「未批准 + 说明来源」的结果，调用方走正常驳回路径。

验收：
- `internal/ui/permission_route_test.go` 三条（两条审批各归各位 / 过期 ID 拒绝 /
  取消只回收自己的）
- `internal/core/plan/registry_test.go` 四条（计划模式隔离 / 并发审批独立 /
  回收解除阻塞 / 身份绑定）
- `internal/core/permission/session_isolation_test.go` 四条（授权不跨会话）

---

## 收尾（2026-11-20）

### 运行态收敛到 Seat：单一所有者

改造后 `ChatApp.Seats`（`agent/session.Registry`）是运行态的**唯一事实**：
- `isSessionRunningLocked` → 查 `seat.State()`
- `setRunningTurnLocked` → `seat.Submit` + `seat.SetCancel`
- `clearRunningTurnLocked` → `seat.FinishTurn`
- `cancelForSessionLocked` → `seat.CancelFunc()`

UI 不再自己维护 `runningSessions` map。这消除了「同一语义两套状态」的架构债，
也顺带让「迟到的 defer 不能清掉新轮次」这条不变量由 seat 的 `turnID` 校验负责，
UI 侧不用再写一遍。

**队列仍留在 UI**：队列项带 `*Attachment`（含 `ui.Bitmap` 缩略图），是纯呈现数据。
搬进 seat 会让内核依赖 UI 类型，违反依赖方向。

### CLI 收尾改走 seat

CLI 原本自己写了一套收尾，缺两个已修复的行为：
1. **中断时半轮输出丢失**——只在 `err == nil` 时保存历史，用户 Ctrl+C 后切回来看到的是旧内容；
2. **从不记录逐轮用量**——`RecordTurnUsage` 没被调用，CLI 的统计长期偏低。

现在 CLI 用 `seat.FinishTurnWith` + `StoreRepo`，与 UI 走同一条收尾路径。

新增 `internal/agent/session/adapter.go`：`StoreRepo` 把 `*session.SessionStore`
适配成 seat 的 `SessionRepo`。它**只覆盖 seat 拥有的字段**（历史 / 用量 / 上下文分类），
标题、项目归属、归档标记属于 UI 的事实，不能被执行协程写回旧值
（`TestStoreRepoPreservesUIOwnedFields` 守住这条）。

### 端到端验证

`internal/ui/e2e_parallel_test.go`：两个会话通过真实 `ChatApp.SubmitPrompt` 同时提交，
用 barrier 模型判定两者**都进入了模型调用**。这是「多会话真并行」在 UI 层的直接证据
（而非只在内核层成立）。

### 顺带修复

`anonymousTurnKey` 曾被写成字符串字面量而不是常量引用（上一轮引入），
导致无会话身份的轮次（草稿态提交、无头测试）永远被判定为「未运行」。
`e2e_parallel_test.go` 与既有 UI 测试覆盖这条路径。

---

## 用户实测报障后的修复（2026-11-20）

用户反馈三个症状，定位到两个真实缺陷（第三个由前两个引起）。

### 1. 切走再切回，正在跑的会话内容消失

**根因**：`activateSessionLocked` → `hydrateMessagesLocked` 会**全量重建** `app.Messages`
（从磁盘历史投影），而正在执行的那一轮的 assistant 消息**不在磁盘历史里**
（历史只在轮次结束时写回）。于是：

- 用户切回来看到的是「上一轮结束时」的历史，正在输出的内容不见了；
- `activeAssist[sessionID]` 仍指向那个已被丢弃的对象，后续增量继续写进去——
  有输出但看不见。

**修复**：hydrate 之后把活跃消息接回列表尾部。

### 2. 切到别的会话会让正在跑的会话用错工作区

**根因**：`rebindWorkspaceLocked` 用 `isStreamingLocked()`（当前显示的会话是否在跑）
判断「执行中不重绑」。从正在跑的 A 切到空闲的 B 时该判断为 false，
于是调了 `Runtime.SetWorkspace(B)`——它改的是 **Runtime 级共享的工具根**，
A 后续的读写就落到 B 的目录。

**修复**：改用 `isEngineBusyLocked()`（任意会话是否在跑）。不重绑不会让新会话
用错工作区：它第一次提交轮次时 `ensureSessionForSubmitContent` 会再调用一次。

顺带解决了第二个副作用：`SetWorkspace` 会重扫技能目录、重建插件投影与记忆库，
而这些在 UI 线程（持 `app.mu`）上执行——之前每次切会话都可能卡住界面。

### 3. 每次提交都在 UI 线程上构造 runner

**根因**：`NewSessionRunner` 要做提示词组装、`filepath.Abs`、构造 `TurnLoop`，
而它在 UI 线程上**同步**执行（`submitContent` 里、`app.mu` 已解锁但在渲染路径上）。

**修复**：移到执行协程里。工作区路径在起协程前定格（执行期间用户可能切会话，
本轮仍属于原会话的工作区）。

### 回归测试

`internal/ui/concurrent_session_test.go`：
- 切走再切回，运行中的消息仍在列表（不被 orphan）
- 停止在多步轮次中生效，且半轮内容 + 中断标记落盘
- 两个会话同时跑并各自完成
- 有会话在跑时不触发工作区重绑，引擎空闲后恢复重绑
- 并发写入不同会话安全（`-race`）

### 已知未修

**两个会话同时执行工具时的工具根**：每轮用 `Registry.For(root)` 取快照，
但 `Runtime.SetWorkspace` 仍会改「共享基础实例」的根（供下次快照使用）。
如果 A 在跑时 B 被允许重绑（现在已禁止），A 的**下一轮**会用错根。
当前用「引擎忙时不重绑」规避，更彻底的方案是让 `SetWorkspace` 只更新
「每个工作区的根映射」而不改基础实例——留待网关阶段（多工作区并发是硬需求时再做）。

---

## 第二轮实测报障：停止死锁与热更新失效（2026-11-20）

用户报：两个任务都在跑，来回切换后都没回答、加载动画也没了、也停不下来。

### 1. `StopCurrentTurn` 在持锁时调用 cancel（停止失效的根因）

```go
app.mu.Lock()
defer app.mu.Unlock()
...
cancel()   // ← 这里
```

`cancel()` 会立刻结束执行协程的 ctx，它的 defer 通过 `Dispatcher` 回到 UI 线程
并取 `app.mu`：

- **Dispatcher 同步实现**（测试、无头）→ 立刻死锁，停止永久卡住；
- **Dispatcher 异步实现**（`postMain`）→ 不死锁，但回调堆积在队列里，
  界面表现为「点了停止没反应」，后续切换也因为锁被长时间占用而失去响应。

两种表现用户都报了。修复：取 cancel 后**先解锁再调用**。

回归：`TestStopCurrentTurnDoesNotDeadlockWithSyncDispatcher`（同步 Dispatcher 下
3 秒内必须返回）、`TestLongTurnsSurviveRepeatedSwitching`（两个长轮次、来回切四次、
都在跑都有输出、都能停）。

### 2. 六处热更新只作用于主 TurnLoop（没有回答/答非所问的根因之一）

`syncSessionRunners` 定义了却**从未被调用**。多会话用的是 `NewSessionRunner`
创建的独立实例，它们的提示词、记忆库、模型、权限档位全部停留在创建时刻：

| 热更新 | 不同步的后果 |
| --- | --- |
| `ReloadUserInstructions` | 多会话永远用旧提示词 |
| `SetWorkspace` → WorkspacePath | 系统提示词的 Working Directory 是旧目录 |
| 技能重扫 → SkillsPrompt | 技能清单不更新 |
| `UpdateModelConfig` | 多会话仍在用切换前的模型 |
| `rebindMemoryClients` | 项目 B 的会话召回项目 A 的记忆（答非所问） |
| `SetPermissionBroker` | 新会话的审批策略不生效 |

这类遗漏之所以隐蔽：主实例永远正确，只有多会话路径错，而既有测试都在单会话下跑。
因此 `TurnRunner` 增加了 `HasMemory()` / `ModelIdentity()` 两个**诊断用**访问器——
让测试能直接问 runner「你跟上了吗」，而不是只验证主实例。

### 3. 每次提交都在 UI 线程构造 runner

`NewSessionRunner` 要做提示词组装、`filepath.Abs`、构造 `TurnLoop`，而它在
`submitContent` 里同步执行。已移进执行协程；工作区路径在起协程前定格。

---

## 最终状态（2026-11-20）

**P1 全部完成，多会话并行已实测可用。**

实测确认的行为（用户亲自验证 + 自动化回归）：
- 两个会话可以同时执行轮次，各自持续输出；
- 来回切换不影响任何一个的运行态与流式内容；
- 停止按钮对「当前显示的会话」生效，另一个会话继续跑；
- 侧栏对正在跑的会话显示 spinner。

### 提交序列

```
fee086db fix(liyp.cc/cofellow/ui): 修复 StopCurrentTurn 持锁调用 cancel 导致的停止失效
d65f3b52 fix(liyp.cc/cofellow/agent): 热更新广播到每会话 runner
973cffd8 fix(liyp.cc/cofellow/ui): 修复切会话丢内容、误重绑工作区与 UI 线程构造 runner
d95de639 fix(liyp.cc/cofellow/cli): 收尾改走 seat，修复中断丢半轮与用量缺失
1bfa072d refactor(liyp.cc/cofellow/ui): 运行态收敛到 Seat，UI 只做投影
09e68ebe feat(liyp.cc/cofellow/session): seat 存储适配层与取消函数访问器
9a21640a feat(zcode-go): 审批按 requestID 路由，计划模式按会话隔离
65d404df feat(liyp.cc/cofellow/ui): 按会话路由流式增量与工具事件
ba0f9aa5 feat(liyp.cc/cofellow/agent): 每会话 TurnRunner 与定时任务结果回投
101784b6 feat(liyp.cc/cofellow/core): 每轮工具快照、工具事件进 TurnEvent、会话级授权隔离
51529544 feat(liyp.cc/cofellow/session): seat 接管轮次落盘收尾
052bad1f feat(liyp.cc/cofellow/tools): 工作区快照隔离与会话身份透传
2c943d56 feat(liyp.cc/cofellow/session): 新增 SessionSeat 骨架与 Registry
1c50bb46 refactor(zcode-go): 抽出 TurnRunner 接口
```

### 剩下的已知边界（明确不做）

> **2026-12-09 复核**：下表的四行有三行已变化——`IdempotencyKey` 已实现（`Submission.IdempotencyKey`
> + `internal/agent/service/idempotency.go` 持久幂等表），`AgentService` 的远端入口也已由
> `internal/webapi` + `internal/remotehost` 承担，CLI 改走 `service.Execute(Submission{Channel:"cli"})`。
> 保留原表并逐行标注现状，便于对照当时判断。

| 项 | 当时的现状 | 2026-12-09 现状 | 何时需要 |
| --- | --- | --- | --- |
| `SetWorkspace` 仍改共享基础实例的工具根 | 用「引擎忙时不重绑」规避；多工作区**同时**运行时，后切的那次重绑会影响下次快照 | 未变：`Runtime.SetWorkspaceFor` 仍是共享实例重绑 + 忙时跳过 | 网关/多窗口共享同进程时 |
| `Submission` 的 `Model` / `PermissionMode` / `IdempotencyKey` | 未实现 | `IdempotencyKey` **已实现**；`Model` / `PermissionMode` 仍**不是** per-submission——它们是会话级字段（`session.Session.ModelID` / `PermissionMode`），由 `SetModelFor` / `SetModeFor` 在会话粒度切换 | 同一会话内要按端临时换模型/档位时 |
| `AgentService` 网关接口 | 未实现 | **已实现**：`internal/webapi`（HTTP）+ `internal/remotehost`（隧道）+ `internal/gateway`（独立守护进程）三层 adapter 都只组装 `Submission` 并消费事件 | — |
| CLI 执行循环仍直接调 `rt.TurnLoop` | 收尾已统一走 seat | **已改**：`cmd/cli/main.go` 组装 `service.New(...)` 后走 `svc.Execute` / `svc.Submit`，与桌面、Web 同一编排入口 | CLI 需要并发多会话时 |

### 一条经验

这次多会话并行连续踩了四个坑（孤儿指针、误重绑、停止死锁、热更新漏广播），
共同点都是**单会话路径正确、多会话路径错**，而既有测试全部在单会话下跑。

因此后续凡是触及「每会话状态」的改动，回归测试必须包含：
1. 两个会话**同时**在跑；
2. 期间执行切换 / 停止 / 配变更；
3. 断言两边都仍正确（而不只是断言不 panic）。

已按这个标准补齐：`concurrent_session_test.go`、`long_turn_test.go`、
`runner_sync_test.go`、`e2e_parallel_test.go`。
