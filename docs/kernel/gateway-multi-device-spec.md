# 网关 / 多端 / Bot 接入规范（手机远控 · TG · 飞书）

> 日期：2026-11-19 ｜ 范围：`apps/zcode-go` ｜ 状态：**G1–G3 已落地，G5 做了一半；G4（Bot）与 G6（多节点）未做**（2026-12-09 复核）
>
> 关联：[kernel-ui-decoupling-spec.md](kernel-ui-decoupling-spec.md)（本文的强制前置）、
> [runtime-flow-spec.md](runtime-flow-spec.md)、[agent-orchestration-parity-spec.md](agent-orchestration-parity-spec.md)
>
> 本文只钉决策与边界，不写实现。**动手前提：§2 的四条前置全部落地**，否则会做出第三、第四套
> 轮次编排（这正是内核解耦要解决的问题）。

> **落地进度（2026-12-09 复核，对着 §8 的 G1–G6 表逐行核）**：
>
> | 阶段 | 现状 | 证据 |
> | :--- | :--- | :--- |
> | G1 进程内服务 + WS adapter | ✅ | `internal/agent/service` + `internal/remote` 隧道帧协议 |
> | G2 交互路由 + 快照 | ✅（分页未做） | `Snapshot.PendingInteractions`（permission / question / plan.approval 三域汇总）、`webapi/handlers_interaction.go` 按 `requestId` 作答；快照仍是完整历史，**没有游标分页** |
> | G3 设备配对 + 鉴权 | ✅ | `internal/remotehost/pairing.go` 二维码、`Controller.ApproveDevice` 待准入审批、capability 即凭据（`internal/gateway`） |
> | G4 Bot adapter（TG / 飞书） | 🟡 TG 入站+出站已完成；飞书未做 | `internal/im`：`routekey.go`（确定性会话键，纯函数）、`session_routes` 表持久绑定、`telegram.go` 入站（群聊 @ 闸门 / 内置命令 / 幂等去重先于打断 / `startNow`）、`telegram_out.go` 出站（1.2s 节流 edit、rune 边界分段、审批·提问·方案内联键盘、5 分钟超时按拒绝收口）、`LoopGuard` 宿主级回声闸、token 统一过 `redactErr`。`cmd/app` 与 `cmd/remote` 两宿主已接线，`bots` 段支持热更重启。**未做**：飞书 webhook adapter、附件入站、定时任务主动回推 |
> | G5 独立网关守护进程 | 部分 | `cmd/gateway`（独立二进制）与 `cmd/remote`（无 GUI 宿主）都在；但 §6 要求的 revision + lease 与决策审计 `(deviceID, sessionID, requestID, 决策, 时间)` 仍未实现 |
> | G6 多节点工具转发 | ❌ 未做 | 工具仍在桌面进程内执行 |

---

## 0. 已确认的产品决策（2026-11-19）

| 决策 | 结论 |
| --- | --- |
| 身份键 | **沿用主仓库口径**：`workspaceIdentity?.trim() \|\| workspacePath`，Go 侧新增 `Session.WorkspaceIdentity` 并统一 `workspaceKey()`（见解耦规范 §6.1） |
| 网关形态 | **先做进程内服务层（`AgentService`）**，但接口按「可独立守护进程」设计；后续换 transport 不改业务 |
| 手机端能力 | **只读查看远程数据 + 发消息 + 回答提问 + 审批权限**（不是纯只读） |
| Bot 接入 | Telegram / 飞书 作为**adapter**，与手机同构：命令进、事件出；不另起 Agent |
| 多端协同 | 同一会话可被多端订阅；写操作按 `CommandInbox` 语义串行准入（参考主仓库） |
| **busy 投递策略** | **按 adapter 分开**（2026-11-19 确认）：<br>· 桌面输入框 / 手机远控 = `Queue`（排队，本轮结束后自动续发）<br>· Bot（TG / 飞书）= `StartNow`（聊天式：立即回应，打断当前轮） |
| **会话级授权** | 跟随 seat 生命周期（不落盘、不跨 seat、不跨进程）；关闭会话或重启即失效 |
| **`Snapshot` 范围** | 完整消息历史 + 分页（最近 50 条为首页，更早按游标拉），并携带 `pendingInteractions` |
| **守护进程数据目录** | **与桌面共享同一 `~/.cofellow`**（2026-11-19 确认）。这要求 §6 的 revision + lease 必做，不能靠「单进程假设」 |
| **Bot 会话归属** | **Bot 使用独立会话**，且**允许新建会话**（2026-11-19 确认）；不往用户已有对话里混入 Bot 消息 |
| **异步任务结果归属** | 优先投给**创建该定时任务的会话**（`OriginSessionID`）；缺失时回退到**该 workspace 最近活跃的会话**；两者都没有才新建会话（见 §4.5） |

---

## 1. 为什么 Bot 不会成为第四套实现

主仓库已经有成型的 Bot 外部契约，Go 版应当**对齐命名与语义**，而不是新造：

| 主仓库概念 | 位置 | Go 侧对应 |
| --- | --- | --- |
| `botProviders` = telegram / feishu / lark / weixin / discord / wecom / webhook | `packages/shared/src/bots.ts:28-40` | adapter 的 provider 枚举 |
| `inputOrigin: "desktop" \| "mobile"` | `command.ts`（sendText payload） | `Submission.Origin`（扩展为 `bot:<provider>`） |
| `source: conversationInputSourceSchema` | `command.ts` | `Submission.Source`（结构化来源，随 intent 持久化） |
| `botDeliveryTarget`（只存长期稳定的会话地址） | `bots.ts:34-45` | 定时任务回推目标，**不持久化一次性 message id** |
| `conversationInputSource` / `channelContentParts` | `bots.ts` 顶部 import | 群聊 @ 提及与内容分段 |
| `CommandInbox` 的 `startNow / queue / guide` | `protocol-v4/command.ts` 注释 | `Delivery` 枚举 |
| `clientMode`: `desktop-continuous` vs `web-remote-replayable` | `desktop/src/host/windowHostAttachmentRpcPolicy.ts:86` | **两条链路必须分开实现**（见 §5） |

结论：Bot 只是「另一个 adapter」，它的难点在**鉴权、路由与重放语义**，不在 Agent 逻辑。

---

## 2. 前置条件（缺一不可）

1. **`AgentService` + `SessionSeat` 存在**（解耦规范 §4）：轮次编排、队列、中断、落盘、用量只在 seat 里。
2. **`TurnEvent` 可序列化 + 带 `seq`**（§3）：手机与 Bot 都只消费事件。
3. **交互按 `requestID` 路由**（§4.1）：两端同时审批不串答案。
4. **`workspaceKey` 与 Repo 接口**（§6）：多设备共享同一会话时不会 last-write-wins。

未满足时的临时限制（明确写进代码注释，不做长期兜底）：
每 workspace **同一时刻只允许一个活跃轮次**，其他端只读订阅。

---

## 3. 部署拓扑（三个阶段，接口不变）

### 阶段 A：进程内（桌面自带服务）

```
Desktop UI ── inprochandler ── AgentService
   ▲                              │
   └── 事件（同进程 channel）      └── SessionRepo(FS)
```
手机连接：桌面内嵌 HTTP/WS 监听（默认仅回环 + 配对后开放），或经外部 relay。

### 阶段 B：独立网关守护进程

```
Desktop UI ─┐                 ┌─ SessionSeat A
CLI ────────┼─ gateway(ws) ───┼─ SessionSeat B
Mobile ─────┤                 └─ SessionSeat C
Bot ────────┘                        │
                              WorkspaceRuntime（每 workspaceKey）
                                     └── tools / model / memory
```
网关负责：鉴权、设备→会话绑定、fan-out、seq 快照、限流、审计日志。
**网关不持有业务状态**（队列/快照的权威在 seat），这一点与主仓库
（「外部 relay 与 Main 只做鉴权、配对、心跳、转发及 attachment 调度」）一致。

### 阶段 C：多节点（工具远端执行）

网关保留会话与事件，工具按类别分 local / forwarded：

```go
type RemoteToolProxy struct {
    Kind     string        // "shell" | "fs" | "mcp"
    Endpoint Endpoint      // worker 地址
}
// 实现 tools.Tool：Metadata() 直接返回 worker 声明的 schema；
// Execute(ctx, input) 转发，并把 worker 的超时/取消映射回 ctx。
```

`tools.Tool` 只有两个方法（`tools/tool.go:30-33`），这一层扩展成本最低。
**但必须补一个能力：工具元数据里的 `ReadOnly / Destructive / ConcurrentSafe`
目前由 worker 声明，网关侧不可信**——要按 §6 的风险分类在网关本地再判一次。

---

## 4. 协议（事件与命令）

### 4.1 传输

- 手机：WebSocket（双向），消息体 JSON；粘性会话按 `sessionID` 路由。
- Bot：inbound webhook（飞书）/ long-poll（TG）→ 转成 `Submission`；outbound 订阅 `TurnEvent` 后再格式化。

### 4.2 信封

```jsonc
// 服务端 → 客户端
{ "v": 1, "type": "event", "sessionId": "...", "turnId": "...", "seq": 42,
  "kind": "text.delta", "at": "...", "payload": { "text": "..." } }

// 服务端 → 客户端（补缺口）
{ "v": 1, "type": "snapshot", "sessionId": "...", "turnId": "...", "lastSeq": 42,
  "snapshot": { "status": "running", "parts": [...], "pendingInteractions": [...] } }

// 客户端 → 服务端
{ "v": 1, "type": "command", "id": "c1", "sessionId": "...",
  "kind": "submit", "payload": { "text": "...", "delivery": "queue", "origin": "mobile" } }
{ "v": 1, "type": "command", "id": "c2", "sessionId": "...",
  "kind": "permission.respond", "payload": { "requestId": "req_7", "decision": "allow", "scope": "once" } }
```

**`delivery` 由 adapter 决定，不由客户端随意填**（2026-11-19）：

| 来源 | `delivery` | 效果 |
| --- | --- | --- |
| 桌面输入框 | `queue` | 现状行为：本轮未结束则排队 |
| 手机远控 | `queue` | 网络不稳，不打断；排队最可预期 |
| Bot（TG / 飞书） | `startNow` | 聊天式交互：立即回应 |

服务端**校验来源与 delivery 的匹配**（协议里有 `origin`），不匹配直接拒绝——
避免手机误发 `startNow` 打断桌面正在看的轮次。

规则：

- **每个 command 必须回 ack**（`{type:"ack", id, ok, error}`）；幂等键 = `command.id`
  （手机上重发同一条不能产生两轮）。
- **`startNow` 不是「取消 + 提交」拼出来的**：它在 seat 内是一条原子指令——
  先按 `IdempotencyKey` 去重，再打断（历史闭合 + `interruptNotice` +
  `turn.finished{cancelled}`），最后启动新轮。队列默认保留（`keepQueue`）。
- **`requestId` 是交互的唯一键**：过期/未知一律 `ErrStaleRequest`，不投给「当前等待者」。
- **`seq` 单调**：客户端记录 `lastSeq`，重连带 `sinceSeq`；缺口由 `snapshot` 补齐。
- **事件流可合并**：`text.delta` / `reasoning.delta` 在跨网络时按 16–50ms 合并
  （合并在 adapter，不改 core 事件）。
- **取消**：`kind: "interrupt"`；服务端返回 `turn.finished{status:"cancelled"}`，不是「失败」。
- **打断广播**：`startNow` 打断桌面正在订阅的轮次时，**所有订阅方都收到
  `turn.finished{cancelled}`**，桌面据此提示「已被其他设备打断」，不能静默变成「跑完了」。

### 4.3 快照内容（已定 2026-11-19：B + 分页）

`snapshot` **包含完整消息历史**，按页返回：

```jsonc
{
  "v": 1, "type": "snapshot", "sessionId": "...", "lastSeq": 42,
  "snapshot": {
    "status": "running",           // idle | running | awaitingInteraction
    "turn": { "turnId": "...", "parts": [ ... ] },   // 当前轮的有序 parts（运行中才有）
    "page": {
      "messages": [ ... ],         // 最近 N 条已落盘消息（renderable 投影，见下）
      "nextCursor": "msg_1024",    // 更早历史的游标；无更早则为 null
      "totalKnown": 1874           // 可选：已会话内已知条数（用于「加载更多」提示）
    },
    "pendingInteractions": [ { "requestId": "req_7", "kind": "permission.asked", ... } ]
  }
}
```

规则：

- **分页方向是「倒着拉」**：首屏给最近 N 条（建议 50，按 token 也可），
  更早历史用 `sinceCursor` 继续拉；手机最常看的是「刚才发生了什么」。
- **`pendingInteractions` 必须带上**：手机连上时若正有审批/提问在等待，
  不带上就会出现「屏幕上没有卡片，但 Agent 卡住不动」。
- **投影不是原始 `ModelMessage`**：给客户端的消息是 renderable 形式
  （有序 parts + 工具卡状态），与 UI 的 `hydrateMessagesLocked` 同源。
  协议**不传** `ChatMessageItem` 的 UI 字段（展开态、滚动、编辑态）。
- **分页与 seq 独立**：分页是历史（已落盘、不再变），`seq` 是当前轮增量；
  两者不能混用游标。

`Snapshot` 由 seat 提供（`AgentService.Snapshot(ctx, sessionId, cursor)`），
网关只转发不缓存（不与主仓库「外部 relay 不保存快照」冲突——权威在 seat）。

### 4.5 异步任务与会话归属（已定 2026-11-19）

**现状缺口（必须先修，不是后续优化）**：

- `CronCreate` 工具执行时 ctx 里**没有会话身份**——`internal/tools/call.go` 只有
  `callIDKey`，没有 `sessionKey`；`CreateOptions`（`automation/scheduler.go:63`）也没有会话字段。
- 因此 `sessionForAutomation`（`agent/automation_runner.go:34-52`）只能**一律新建
  「自动化任务」会话**，结果永远不会回到创建它的那段对话里。
- `OffPeakTask`（`automation/offpeak.go:22-31`）连 `WorkspacePath` 都没有，跨工作区时归属不清。

**目标规则（三级回退，按优先级）：**

| 顺序 | 条件 | 结果落到 |
| --- | --- | --- |
| 1 | `Automation.OriginSessionID` 非空且会话仍存在 | **创建该任务的会话** |
| 2 | `OriginSessionID` 为空 / 会话已删除 | **该 workspace 最近活跃的会话**（`UpdatedAt` 最大，且未归档） |
| 3 | 该 workspace 没有任何会话 | 新建会话（现有行为，标题带任务名） |

写入时机与语义：

- 创建任务时由**工具上下文**捕获 `OriginSessionID`：需要新增
  `tools.ContextWithSession(ctx, sessionID)`（与现有 `ContextWithCallID` 同构），
  由 `SessionSeat` 在调度每个工具前注入；`CronCreateTool.Execute` 读它写入 `CreateOptions`。
  **模型不能指定归属会话**（否则模型可把结果写进任意对话）。
- 结果写入方式：**追加一轮 assistant 消息 + 一条 `turn.finished` 事件**，
  不是覆盖 `Automation.LastOutput` 了事。理由：
  - 手机/Bot 订阅的是事件，不是 `automation_last_output` 字段；
  - 用户要在对话里看到「这是定时任务 X 的结果」，来源必须可辨（消息带 `Source` 标记）。
- 若第 1/2 步命中的会话正有轮次在跑：结果按 `Queue` 追加（**不能 `StartNow` 打断用户的对话**）。
- 「最近活跃」判定必须有界：只看**未归档**会话，且按 `UpdatedAt` 而不是创建时间；
  跨 workspace 不比较（同一个 workspace 内没有歧义）。
- `OffPeakTask` 同样补 `OriginSessionID` + `WorkspacePath`，复用同一套三级回退。

**明确不做**：不做「结果广播给所有设备」——结果属于会话，谁在那个会话里就看得到；
Bot 回推是**额外**的 `botDeliveryTarget` 通道（见 §7），两者不冲突。

---

## 5. 两条链路必须分开（不能复用一套语义）

| 链路 | 客户端 | 语义 | 实现要点 |
| --- | --- | --- | --- |
| `desktop-continuous` | 桌面（同进程或局域网） | 连续流、允许丢中间帧但不能丢最终态 | 本地 channel，不合并；断线后以最终态为准 |
| `web-remote-replayable` | 手机 / Bot | **可重放**：任意 `sinceSeq` 都能补齐，最终一致 | 事件环形缓冲 + 快照；服务端为每 session 保留最近 N 条事件 |

反例（必须避免）：把桌面链路直接暴露给手机。桌面链路假设「连接一直在」，
手机网络抖动时会出现「流断了但 UI 以为还在跑」——这正是主仓库把两者分开的原因。

---

## 6. 安全边界

- **设备配对**：一次性 code / QR，绑定 `(deviceID, workspaceKey)`；默认仅回环，
  远程必须显式开启并绑定公钥。
- **审批权限分级**：手机可「查看 + 发消息 + 回答提问」；**审批权限需单独开启**
  （权限审批等价于本地任意命令执行，风险最高）。Bot 默认**只能提问回答，不能审批**，
  除非显式配置「Bot 审批者」并限制到只读类工具。
- **工具风险二次判定**：转发型工具（阶段 C）的 `Metadata()` 来自远端，
  网关必须用本地 `bash` AST 分类器（`internal/tools/bash` + `agent.ToolRiskLevel`）再判。
- **凭据**：模型 Key 只在服务端；客户端不落盘。配置读写走 `CredentialStore`（解耦规范 §6.2）。
- **审计**：审批、提问、提交、中断都记录 `(deviceID, sessionID, requestID, 决策, 时间)`。

---

## 7. Bot adapter 细节（对齐主仓库语义）

| 主题 | 规则 |
| --- | --- |
| 入站映射 | TG/飞书消息 → `Submission{Blocks, DisplayText, Origin:"bot:<provider>", Delivery:"startNow"}`；群聊需 @ 提及才处理（对齐 `channelContentParts`） |
| 会话绑定 | `(provider, botID, providerUserID, chatID[, threadID])` → `sessionID`；绑定表持久化，`botDeliveryTarget` 只存长期稳定地址（**不存 message id / context token**） |
| 出站 | 订阅 `TurnEvent`：`text.delta` 合并后按平台上限分段发送（TG 4096、飞书按卡片）；`turn.finished` 发最终态；`permission.asked` / `question.asked` 发交互卡片 |
| 交互 | 卡片回调带 `requestId` → `RespondPermission` / `RespondQuestions`；超时（建议 5 分钟）后按「拒绝」收尾并回写卡片状态 |
| 附件 | 图片/文件先下载到临时目录再转 `ContentBlock`；大小上限与 `ui/attachments.go` 保持同一组常量（应下沉到 types） |
| 幂等 | 平台重投按 `(provider, messageID)` 去重，并映射成 `Submission.IdempotencyKey`；**去重必须发生在打断之前**，否则平台重投会两次打断正在跑的轮次 |
| 打断 | `startNow` 打断后，出站需给**被中断轮次的其它订阅端**（桌面/手机）留痕：「已被其他设备打断」，不能静默替换成新回答 |
| 限流 | 出站按平台限制排队；入站超过阈值直接回「排队中」而不是丢弃 |
| 定时任务回推 | `Automation` 完成时用 `botDeliveryTarget` 主动推送（对齐 `bots.ts:34-45`） |

**Bot 不新起 Agent、不新起 Local Host**：它只调用与手机完全相同的 `AgentService` 方法。

---

## 8. 实施路线（在解耦 P0–P3 之后）

| 阶段 | 内容 | 依赖 | 验收 |
| --- | | --- | --- |
| G1 | 进程内 `AgentService` + 本机 WS adapter（仅回环） | P0–P1 | 手机（同局域网/隧道）能看流、发消息（`queue`）、中断 |
| G2 | 交互路由（权限/提问按 requestId）+ 快照分页 | P1 | 桌面与手机同时审批不串答案；断线重连无丢帧；首屏最近 50 条 + 加载更多 |
| G3 | 设备配对 + 鉴权 + 审计 + 只读查看 | G1 | 未配对设备无法连接；越权审批被拒 |
| G4 | Bot adapter（TG 先做，飞书后做，`startNow` 投递，独立会话并可新建） | G2 | 群聊 @ 触发轮次；交互卡片回投；平台重投不重复打断；定时任务回推 |
| G5 | 独立网关守护进程（transport 换 WS/gRPC，业务不变；与桌面共享 `~/.cofellow`） | G3 + 解耦 P3（revision/lease） | 桌面关闭后手机仍可连；两端并发写同一会话不丢更新（冲突显式化） |
| G6 | 多节点工具转发 | P2 | 远端 shell 在工作区执行；网关二次风险判定生效 |

**建议先 G1–G2**（成本最低、可验证内核解耦是否真的成立），再决定 G3 之后是守护进程还是
「桌面 + relay」。

---

## 9. 明确不做

- 不为手机另起 Agent / Local Host / 独立会话运行时。
- 不在网关保存任务队列或权威快照（与主仓库一致，权威在 seat）。
- 不让 Bot 持有模型凭据或直接访问文件系统。
- 不把 `desktop-continuous` 语义暴露给手机。
- 不在事件里塞 UI 结构（`ChatMessageItem` / parts 渲染结构不入协议；协议只传内容与状态）。
- **不让 Bot 把消息混进用户已有会话**（Bot 独立会话；用户想看结果就是切到那个会话）。
- **不让模型决定异步任务结果写进哪个会话**（归属由工具 ctx 捕获，模型不可指定）。

---

## 10. 待确认

**已定（2026-11-19，不再反问）**：

- 手机 / 桌面投递 = `queue`；Bot 投递 = `startNow`（聊天式）。
- 会话级授权跟随 seat，不落盘不跨进程；多设备间不同步，各设备各自确认。
- 快照 = 完整历史 + 分页（最近 50 条首屏）+ `pendingInteractions`。
- 守护进程与桌面**共享同一 `~/.cofellow`**（因此 §6 的 revision + lease 是硬性前置）。
- Bot 使用**独立会话**，且**允许新建会话**。
- 异步任务结果**优先回创建它的会话**，其次回该 workspace 最近活跃会话，
  最后才新建（见 §4.5）。

**仍待定**：

1. 定时任务回推：Bot 与手机推送是否都要，还是先做 Bot？（不影响 §4.5 的成果归属）
2. 共享 `~/.cofellow` 下的**凭据处理**：模型 Key 是否要独立成
   `credentials.json`（0600）而不是继续混在 `config.json`？
   现状 `config.go:418` 已注意到 0600，但配置与 Key 同文件，审计与轮换都不方便。
3. 「最近活跃会话」的回退是否需要上限（例如只回退到 7 天内活跃的会话），
   避免隔很久的定时任务突然把结果塞进一个用户早已遗忘的对话？
