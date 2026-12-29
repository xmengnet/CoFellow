# ACP 适配层规格（Agent Client Protocol v1）

> 状态：**P0 已落地，P1 进行中**。本文是 CoFellow 作为 ACP **Agent** 被编辑器
> （Zed / JetBrains / neovim 插件等）驱动的唯一权威规格。
>
> 已实现：`internal/acp`（JSON-RPC + 协议类型）、`internal/acp/adapter`（会话/投影/
> 工具卡/权限桥/配置项/历史回放）、`internal/acp/host`（装配）、`cofellow-cli acp`（入口）。
> 全部 P0–P2 项已实现。剩余可选项：`fs/*` / `terminal/*` 委托（当前 Agent 自行执行 IO）。
>
> 协议来源：<https://agentclientprotocol.com/protocol/v1/overview>（v1 稳定版）。
> 本文只记录**实现需要**的部分，不复制整份规范；字段语义以官方 schema 为准。
>
> 相关文档：[kernel-ui-decoupling-spec.md](kernel-ui-decoupling-spec.md)（service 层契约）、
> [step-limit-and-turn-exit-spec.md](step-limit-and-turn-exit-spec.md)（轮次退出原因）、
> [slash-command-catalog.md](slash-command-catalog.md)（命令目录）。

---

## 0. 范围与非目标

### 做

- CoFellow 作为 **ACP Agent**：编辑器启动 `cofellow acp`（桌面端）或
  `cofellow-cli acp`（终端客户端）子进程，通过 stdio 上的 JSON-RPC 2.0
  驱动 CoFellow 的会话、工具、权限、模型。
- **同一二进制 + 子命令**，不单独出 `cofellow-acp`：ACP 生态的主流形态就是
  `<agent> acp`（opencode / gemini --acp / cursor-agent acp / goose acp …），
  少一个产物、少一处版本漂移。独立 adapter 只留给「原 CLI 改不了」的 Agent
  （Claude Code、Codex 等跨语言/闭源场景）。
- **两个入口都提供**：装了桌面端的用户不必再装 CLI；装了 CLI 的用户不必开 GUI。
  两者共用 `internal/acp/host`，行为完全一致。
- 只实现 **ACP v1**（`protocolVersion: 1`）。
- 传输与协议类型**自研**，零新增运行时依赖。

### 不做（明确排除，避免范围蔓延）

| 项 | 原因 |
| --- | --- |
| ACP v2 | 仍是 Draft，破坏面极大（prompt 不再代表回合结束、`tool_call` 变体删除、`fs/*`/`terminal/*` 删除、`session/load` 删除）。架构上留版本分支即可。 |
| ACP **Client** 侧（CoFellow 驱动 Claude Code / Gemini CLI） | 独立能力，另立项目。 |
| `fs/read_text_file` / `fs/write_text_file` / `terminal/*` 委托 | 规范允许 Agent 自行执行 IO；我们已有完整工具链。**不实现**，但要在 `initialize` 里如实声明（不声明即视为不支持）。 |
| HTTP / WebSocket 传输 | 规范只定义了 stdio；其余仍在 RFD。 |
| ACP Registry 上架 | 认证能力已具备（见 §7.5），还差 registry manifest。 |

---

## 1. 协议速查（实现口径）

### 1.0 实施要点：initialize 必须同步执行

读循环默认把每个入站请求丢进独立 goroutine（长任务不能互相阻塞）。
但 `initialize` 是例外：客户端紧接着发来的 `session/new` 依赖协商结果，
异步执行会让它看到「未初始化」并被回 `-32600`。

因此 `acp.Conn` 提供 `HandleSync`，`initialize` 用它注册——在读循环内同步执行。
只适合 O(1) 的短操作；`session/prompt` 这类长任务仍走 `Handle`。

### 1.1 传输

| 约束 | 内容 |
| --- | --- |
| 编码 | JSON-RPC 2.0，UTF-8 |
| 帧 | **NDJSON**：一行一个完整 JSON 对象，行内不得有裸换行 |
| stdout | **独占**：只能写 ACP 帧。任何人类可读输出必须走 stderr |
| stdin | 只读 ACP 帧 |
| 日志 | stderr（`internal/logging` 已只写 stderr，见 `logging.go:343`） |
| 生命周期 | 客户端启动子进程；关闭 stdin 即表示结束，进程应尽快退出 |

> **实现纪律**：进入协议模式后禁止任何 `fmt.Print*` / `os.Stdout` 写入。
> 需要打印诊断信息时用 `logging` 或 `fmt.Fprintf(os.Stderr, ...)`。
>
> `cmd/cli` 里有一个包级捕获 `var stdout io.Writer = os.Stdout`（`color.go`），
> init 时就抓住了当时的 stdout。ACP 子命令把 `os.Stdout` 指向 stderr 后
> **必须调 `rebindStdout()`**，否则任何走 `stdout` 的输出都会污染协议帧。
> 这条由 `TestRebindStdout_FollowsOsStdout` 守住。

### 1.2 方法总表

方向：`C→A` = 客户端调 Agent；`A→C` = Agent 调客户端。

| 方法 | 方向 | 必填参数 | 返回 | 门控（capability） | 阶段 |
| --- | --- | --- | --- | --- | --- |
| `initialize` | C→A | `protocolVersion` | `protocolVersion`、`agentCapabilities`、`agentInfo`、`authMethods` | — | P0 |
| `session/new` | C→A | `cwd`、`mcpServers` | `sessionId`（+`modes`/`configOptions`） | — | P0 |
| `session/prompt` | C→A | `sessionId`、`prompt[]` | `{stopReason}` | — | P0 |
| `session/cancel` | C→A（通知） | `sessionId` | 无 | — | P0 |
| `session/request_permission` | A→C | `sessionId`、`toolCall`、`options[]` | `{outcome}` | — | P0 |
| `session/update` | A→C（通知） | `sessionId`、`update` | 无 | — | P0 |
| `session/load` | C→A | `sessionId`、`cwd`、`mcpServers` | `{}`（**响应前必须回放历史**） | `loadSession` | P1 |
| `session/list` | C→A | 可选 `cwd`、`cursor` | `sessions[]`、`nextCursor` | `sessionCapabilities.list` | P1 |
| `session/set_config_option` | C→A | `sessionId`、`configId`、`value` | 完整 `configOptions` | — | P1 |
| `session/set_mode` | C→A | `sessionId`、`modeId` | `{}` | — | P1（兼容保留） |
| `session/set_title` | C→A | `sessionId`、`title` | `{title}` | `sessionCapabilities.title` | P2 |
| `session/delete` | C→A | `sessionId` | `{}`（幂等） | `sessionCapabilities.delete` | P2 |
| `session/close` | C→A | `sessionId` | `{}`（幂等） | `sessionCapabilities.close` | P2 |
| `session/resume` | C→A | `sessionId`、`cwd`、`mcpServers` | `{}`（**不回放**） | `sessionCapabilities.resume` | P2 |
| `session/options` | C→A | `cwd` | `configOptions` | `sessionCapabilities.options` | P2 |
| `auth/status` | C→A | — | `{state, accounts?}` | `auth.status` | ✅ |
| `authenticate` | C→A | `methodId` | `{}` | 仅 `agent` 类型方法 | ✅（只广告 terminal，故一律拒绝） |
| `logout` | C→A | — | `{}` | `auth.logout` | ✅ |
| `fs/*` / `terminal/*` | A→C | — | — | 客户端能力 | 不做（Agent 自行执行 IO） |
| `elicitation/create` | A→C | `mode`、`message`、`requestedSchema` | `{action, content?}` | `elicitation.form` | P2 ✅ |

### 1.3 `session/update` 变体（我们实际会发的）

| `sessionUpdate` | 关键字段 | 来源事件 | 阶段 |
| --- | --- | --- | --- |
| `agent_message_chunk` | `content{type:"text",text}`、`messageId` | `text.delta` | P0 |
| `agent_thought_chunk` | `content`、`messageId` | `reasoning.delta` | P0 |
| `user_message_chunk` | `content`、`messageId` | 提交时回显 / 历史回放 | P0 |
| `tool_call` | `toolCallId`、`title`、`name`、`kind`、`status`、`locations`、`rawInput`、`content[]`（edit 类带 proposed diff） | `tool.start` | P0 |
| `tool_call_update` | `toolCallId`、`status`、`content[]`、`rawOutput` | `tool.end` | P0 |
| `plan` | `entries[]{content,priority,status}` | `TodoWrite` 结果 | P1 |
| `available_commands_update` | `availableCommands[]{name,description,input{hint}}` | 会话就绪时 | P1 |
| `config_option_update` | `configOptions[]`（全量） | 模型/档位变更 | P1 |
| `current_mode_update` | `currentModeId` | 权限档位变更 | P1 |
| `usage_update` | `used`、`size`、`cost?` | `model.step` / `turn.finished` | P1 |
| `session_info_update` | `title`、`updatedAt` | 标题生成 | P2 |
| `notice` | `severity`、`title`、`description` | 压缩/断流/后台唤醒 | P2 |

> 客户端未声明对应 capability 的变体**不得发送**（`plan`/`notice`/`compaction_*`/
> `subagent_update` 都有门控）。发送前统一过 `clientCaps` 判断。

### 1.3.1 会话模型/档位同步（显示必须等于实际）

ACP 会话的模型与权限档位以**会话记录**为准，但运行时默认用全局 selection。
两条路径必须对齐，否则会出现「编辑器显示模型 A、请求发给模型 B」：

- **每轮起跑前**：`host.newService` 注入 `PrepareRunner`，按会话记录的
  `ProviderID/ModelID/ReasoningLevel` 重建 runner 客户端（模型失效时回落全局
  默认并同步记录），并把 `PermissionMode` 落到运行时。与桌面端
  `app.prepareRunner` 同一口径。
- **setup 响应**：`session/new`、`session/load`、`session/resume` 都返回
  `configOptions`；会话没有显式模型时 `currentValue` 回落到**全局 selection**
  （`DefaultModel`），不能回落到模型列表第一项。
- **`session/load`** 额外把会话记录的 `PermissionMode` 落一次运行时，
  否则 `sessionMode` 先读到的永远是全局档位。

### 1.4 错误码

| code | 含义 | 我们的用法 |
| --- | --- | --- |
| `-32700` | Parse error | 收到非法 JSON 行 |
| `-32600` | Invalid request | `initialize` 之前收到其它请求；请求体缺 `method` |
| `-32601` | Method not found | 未实现的方法；调用了未声明 capability 的方法 |
| `-32602` | Invalid params | 缺必填字段、未知 `sessionId` 之外的参数错误、未知 `configId`/`modeId` |
| `-32603` | Internal error | 内核 panic 兜底、存储故障 |
| `-32800` | Request cancelled | 客户端用 `$/cancel_request` 取消某个请求 |
| `-32000` | Authentication required | 未配置模型/API Key 时 `session/new` 返回 |
| `-32002` | Resource not found | 未知 `sessionId`；**必须**把 `params.sessionId` 复制进 `error.data.sessionId` |

### 1.5 `stopReason`

| 值 | 我们的判定 |
| --- | --- |
| `end_turn` | 正常收尾（`Outcome.Err == nil`） |
| `cancelled` | `Outcome.Interrupted()`（用户 `session/cancel`、桌面停止、会话被删） |
| `max_tokens` | 最后一步 `finish_reason` 为 `length`/`max_tokens`/`max_output_tokens` |
| `max_turn_requests` | 步数上限硬停（当前是软提醒，**暂不会出现**） |
| `refusal` | 模型明确拒答（`finish_reason == "refusal"`） |

> 实现：`StepUsage.FinishReason` 记录每步的供应商结束原因，
> `TurnFinishedPayload.StopReason` 由 loop 从最后一步推导（只给
> `max_tokens`/`refusal` 两个值，其余留空按 `end_turn` 处理）。
> 未知词一律按正常结束——兼容端点会自创取值，把未知词当异常会误报。

---

## 2. 架构

### 2.1 分层

```mermaid
flowchart TD
    Editor["编辑器（Zed 等）"] -- "stdio NDJSON JSON-RPC" --> Entry["cofellow-cli acp"]
    Entry --> Conn["internal/acp<br/>JSON-RPC 连接 + ACP 类型"]
    Conn --> Adapter["internal/acp/adapter<br/>ACP Agent 实现"]
    Adapter --> Svc["internal/agent/service<br/>命令进 / 事件出"]
    Adapter --> Perm["permission.Broker<br/>（ACP 实现）"]
    Svc --> Kernel["core/loop · tools · session"]
    Perm --> Kernel
```

依赖方向（与 `test/arch` 一致）：

- `internal/acp` **只**依赖标准库。它是纯协议层，不知道 CoFellow。
- `internal/acp/adapter` 依赖 `internal/acp` + `internal/agent/service` + `internal/session`。
- `internal/acp/host` 依赖 `internal/agent`（装配 Runtime）+ `internal/acp/adapter`；
  `cmd/cli` 只负责解析参数、保证 stdout 独占，然后调 `host.Run`。
- 三者都**不得**导入 `internal/ui` / `internal/webapi` / `internal/hostnotify`。

### 2.2 包结构

```text
internal/acp/
├── jsonrpc.go        # Request/Response/Notification/Error + 错误码常量
├── conn.go           # 双向连接：读循环、写串行化、请求路由、取消
├── types.go          # ACP v1 协议类型（initialize/session/prompt/update/content）
├── jsonrpc_test.go
├── conn_test.go
└── types_test.go

internal/acp/adapter/
├── agent.go          # 方法分发 + 能力协商 + 生命周期
├── session.go        # ACP 会话 ↔ 内部会话（id 直接复用）
├── project.go        # TurnEvent → session/update 投影
├── tools.go          # 工具名 → kind/title/locations/diff
├── permission.go     # permission.Broker 的 ACP 实现
├── config.go         # configOptions / modes
├── commands.go       # available_commands_update
├── replay.go         # session/load 历史回放
└── *_test.go

internal/acp/host/
├── host.go           # 装配：Runtime + service + adapter + 权限桥，跑连接
├── entry.go          # RunSubcommand：解析参数 + stdout 独占（两个入口共用）
├── login.go          # --login 交互流程
└── *_test.go

cmd/cli/acp.go        # `cofellow-cli acp`：委托 host.RunSubcommand + rebindStdout
cmd/app/acp.go        # `cofellow acp`：委托 host.RunSubcommand（在单实例锁之前分派）
```

### 2.3 与 service 层的接线

```go
rt, _ := agent.NewRuntime(ctx, agent.RuntimeConfig{WorkspacePath: cwd})
svc := service.New(service.Deps{
    Seats:      rt.Seats(),
    Runners:    rt.NewSessionRunner,
    Store:      rt.SessStore,
    Broker:     acpBroker,          // ← ACP 实现，见 §6
    Plans:      rt.PlanControllerFor,
    SetModeFor: rt.SetModeForSession,
    SetModelFor: rt.SetModelForSession,
})
```

一轮对话：

```go
sub := svc.Subscribe(sessionID, 0)      // 事件流
go func() { for ev := range sub.C() { projector.Handle(ev) } }()
done, err := svc.Execute(ctx, service.Submission{
    SessionID:   sessionID,
    Content:     content,
    DisplayText: displayText,
    Channel:     "acp",
})
```

`Execute` 阻塞到本轮结束，正好对应 `session/prompt` 的请求-响应语义。

---

## 3. 会话模型

### 3.1 ACP sessionId 直接复用内部 session ID

**不做映射表。** ACP 的 `sessionId` 对客户端是不透明字符串，我们直接返回内部
`session.Session.ID`（形如 `sess_1798427839364949060`，见 `sqlite_store.go:320`）。

好处：

- `session/load` 直接 `Store.LoadSession(id)`，跨进程恢复零成本；
- `session/list` 直接 `Store.ListSessions()`；
- 不存在「映射表与真实会话不同步」的故障面。

约束：内部 ID 必须全局唯一且稳定——现有实现用纳秒时间戳，满足。

### 3.2 `session/new`

```text
params: { cwd, mcpServers[], additionalDirectories?, systemPrompt?, configOptions? }
result: { sessionId, modes?, configOptions? }
```

处理：

1. `cwd` 必须是绝对路径（规范要求），否则 `-32602`。
2. `Service.CreateSession({WorkspacePath: cwd, Channel: "acp", Title: ""})`。
3. `mcpServers` → 见 §3.4（P2 前先记录并忽略，日志告警）。
4. 返回 `sessionId` + `configOptions`（§7）+ `modes`（兼容）。
5. 会话就绪后异步发 `available_commands_update`（§8）。

### 3.3 `session/load` / `session/resume` / `session/close` / `session/delete`

| 方法 | 处理 |
| --- | --- |
| `load` | `LoadSession(id)` → 校验 `cwd` 与 `WorkspacePath` 一致（不一致以会话记录为准并告警）→ **回放历史**（§9）→ 返回 `{}` |
| `resume` | 同上但不回放 |
| `close` | 先 `Interrupt(id)`，再释放 runner（`Service.DropSession`）；幂等 |
| `delete` | `Store.DeleteSession(id)`；幂等；不存在也返回 `{}` |

### 3.4 `mcpServers`（已实现）

编辑器每次 `session/new` / `session/load` 都会带自己的 MCP 配置。实现方式：

- `Runtime.SetSessionMCPServers(sessionID, map[string]config.MCPServerConfig)` 存一份
  **会话级覆盖层**，`ClearSessionMCPServers` 在 `session/close` / `delete` 时清理。
- `mcpServersForSessionLocked` 返回「全局 + 会话注入」的合并视图：
  - 注入项默认 `Scope: "user"`（客户端明确要求连它，就该在本会话可见）；
  - 默认 `Isolation: "session"`（连接内状态不跨会话）；
  - **同名冲突**时全局项从视图里移除、注入项以 `name@sessionID` 为键加入——
    本会话只看到客户端指定的那个，别的会话仍看到全局定义。
    代价是冲突时工具名带会话后缀（`mcp__fs@sess_x__read`），但只在冲突时出现。
- 连接池 key 已含 `sessionID`（`mcpPoolKey`），天然隔离；`mcpToolBinding` 带上
  `sessionID`，执行时按同一合并视图校验配置（否则注入的 server 会被判「未启用」）。
- 无法使用的条目（stdio 缺 `command`、http/sse 缺 `url`、未知传输）跳过并记日志：
  为一条跑不起来的 server 拒绝整个 `session/new` 会让用户完全用不了。

---

## 4. 事件投影（`TurnEvent` → `session/update`）

### 4.1 投影表

| 事件 | 投影 | 备注 |
| --- | --- | --- |
| `turn.started` | 无 | 只更新内部状态（当前 turnID、messageId 重置） |
| `text.delta` | `agent_message_chunk` | 同一轮内 `messageId` 固定 |
| `reasoning.delta` | `agent_thought_chunk` | 同上，独立 `messageId` |
| `tool.start` | `tool_call`（`status: pending`） | 先建卡，再等权限 |
| `tool.end` | `tool_call_update`（`completed`/`failed` + `content[]`） | 见 §5 |
| `turn.finished` | 无（由 `session/prompt` 响应承载） | 只记录 stopReason |
| `model.step` | `usage_update`（P1） | `used`/`size` 来自 `StepUsage` |
| `context.compacting` | `compaction_update`（有 `session.compaction` 时）或 `notice`（否则） | skipped 不发 |
| `stream.discarded` | `notice`（输出中断，正在重试） | 需 `session.notices` |
| `model.retrying` | `notice`（模型请求重试中） | 需 `session.notices` |
| `permission.asked` | 由 broker 直接发 `session/request_permission` | 不走投影 |
| `question.asked` | `elicitation/create`（表单） | 需 `elicitation.form`；不支持时按「忽略」收口 |
| `plan.approval.asked` | `elicitation/create`（批准/拒绝表单） | 需 `elicitation.form`；不支持时按拒绝收口 |
| `subagent` | `subagent_update`（started→running，finished→idle+stopReason）+ 子会话事件转发 | 需 `subagents`；见 §4.5 |

### 4.2 顺序保证

铁律：**同一个 `toolCallId` 的 `tool_call` 必须先于任何 `tool_call_update`。**

内核侧 `EventToolStart` 在权限检查之前发出（`loop.go:2689` 早于 `:3126`），
所以顺序天然成立。但调度器允许同批工具并发执行，`tool.end` 可能乱序到达——
这没问题（不同 `toolCallId` 互不影响）。

投影器内部维护 `map[callID]bool` 记录「已建卡」，收到 `tool.end` 时若未建卡
（理论上不会发生）则先补一条 `tool_call` 再发 update，避免客户端丢弃孤儿 update。

### 4.3 `messageId` 规则

- 每轮开始生成 `msg_agent_<turnID>` 与 `msg_thought_<turnID>`，整轮复用。
- 用户消息用 `msg_user_<turnStartMessageID>`（`TurnDone.TurnStartMessageID`）。
- 历史回放用 `msg_<messageID>`（内部消息 ID），保证同一会话多次 load 稳定。

### 4.5 子代理（child session）

ACP 规定子代理的消息/思考/工具调用以**普通 `session/update`** 到达，只是
`params.sessionId` 换成子会话 ID。父会话的事件流里没有这些内容，所以适配层
单独订阅子会话：

```text
subagent(started, childSessionID)
  ├─ session/update(parent)  subagent_update{state: running}   ← 宣告，必须先发
  ├─ session/update(child)   session_message{parent → child, prompt}
  └─ Subscribe(childSessionID) → 逐条转发为 session/update(child)
subagent(finished)
  ├─ session/update(parent)  subagent_update{state: idle, stopReason}
  └─ 停止转发
```

顺序是规范硬要求：宣告用的 `subagent_update` 必须先于任何带子会话 ID 的
请求或通知。父→子的任务描述用 `session_message`（规范 SHOULD），
**不能**报成 `user_message_chunk`。

会话关闭/删除时按父会话 ID 停掉全部子会话投影，避免订阅泄漏。

### 4.4 取消竞态

`session/cancel` 之后仍可能有事件在飞。规则：

1. `cancel` 到达 → 记录 `cancelled[turnID] = true` → 调 `Service.Interrupt`。
2. 投影器继续转发事件（规范允许 cancel 后继续发 update），但**不再发新的
   `request_permission`**（直接回 `cancelled`）。
3. `Execute` 返回后，**先**把剩余事件排空（`sub.C()` 读到 `turn.finished` 或超时
   200ms），**再**回 `session/prompt` 响应。规范要求 prompt 响应在所有 update 之后。

---

## 5. 工具卡映射

### 5.1 工具名 → `kind`

| 工具 | kind | title 模板 | locations |
| --- | --- | --- | --- |
| `read` | `read` | `读取 {path}` | `{path}` |
| `write` | `edit` | `写入 {path}` | `{path}` |
| `edit` | `edit` | `编辑 {path}` | `{path}` |
| `diff` | `edit` | `应用补丁 {path}` | `{path}` |
| `bash` | `execute` | `执行 {command 首行，截断 60 字}` | — |
| `glob` | `search` | `查找文件 {pattern}` | — |
| `grep` | `search` | `搜索 {pattern}` | — |
| `TodoWrite` / `TodoRead` | `think` | `更新待办` / `读取待办` | — |
| `ReadSession` | `read` | `读取会话 {sessionId}` | — |
| `web_fetch` | `fetch` | `抓取 {url}` | — |
| `WebSearch` | `fetch` | `搜索网页 {query}` | — |
| `browser` / `browser_act` | `fetch` | `浏览器 {action}` | — |
| `ToolSearch` | `search` | `检索工具 {query}` | — |
| `kb_search` / `kb_read` / `kb_list` | `search` / `read` | `知识库 …` | — |
| `kb_manage` | `edit` | `知识库管理 {action}` | — |
| `EnterPlanMode` / `ExitPlanMode` | `switch_mode` | `进入/退出计划模式` | — |
| `AskUserQuestion` | `other` | `向用户提问` | — |
| `Agent` / `SendMessage` / `TaskOutput` / `TaskStop` | `other` | `子代理 …` | — |
| `Cron*` / `OffPeak*` | `other` | `定时/闲时任务 …` | — |
| `Skill` | `other` | `调用技能 {name}` | — |
| `mcp__<server>__<tool>` | `other` | `{server}: {tool}` | — |
| 未知 | `other` | 工具名 | — |

映射表放 `internal/acp/adapter/tools.go`，**纯函数 + 表驱动测试**。
新增内置工具时若忘记登记，测试 `TestToolKindTable_CoversRegistry` 会失败
（遍历 `tools.Registry.List()` 断言每个名字都有映射）。

### 5.2 `content[]`

| 工具 | content |
| --- | --- |
| `read` | `[{type:"content",content:{type:"text",text:输出}}]`（超过 8KB 截断并注明） |
| `write` / `edit` / `diff` | `[{type:"diff",path,oldText,newText}]`（见 §5.3） |
| `bash` | `[{type:"content",content:{type:"text",text:输出}}]` |
| 其它 | 同上，输出截断到 8KB |

### 5.3 diff 生成

写文件类工具在 `tool.end` 时：

1. 从 `filecheckpoint` 的 `PreImage` 取写前内容（`tools/preimage.go:26`）；
2. 从磁盘读写后内容；
3. `diff.ComputeUnified(oldPath, newPath, oldText, newText, 3)`（`tools/diff/diff.go:42`）
   只用于校验；ACP 要的是**整文件** `oldText`/`newText`，不是 unified patch。

> 注意：ACP 的 diff 块是 `{path, oldText, newText}` 全量文本，客户端自己算差异。
> 所以不需要 `ComputeUnified`，只需要 PreImage + 当前文件内容。
> 文件不存在（新建）时 `oldText` 省略。

### 5.4 `rawInput` / `rawOutput`

- `rawInput`：工具入参原样 JSON（`ToolStartPayload.Input` 是 string，需 `json.RawMessage` 化；
  非法 JSON 时退化为 `{"_raw": "..."}`）。
- `rawOutput`：`ToolEndPayload.Output` 字符串；失败时 `{"error": "..."}`。

---

## 6. 权限桥

### 6.1 内核小改动（P0 前置）

`permission.Request` 增加 `ToolCallID string`，由 `loop.checkPermissions` 填入
（`c.ID` 在调用点可用）。`AskedSnapshot` 同步增加该字段。

理由：ACP 的 `session/request_permission` 必须用 `toolCall.toolCallId` 关联到
已发出的 `tool_call`。现有 `Request` 只有 `ToolName`/`Input`，并行调用时无法
可靠绑定（同名同参的两个调用会串）。

### 6.2 ACP Broker 实现

```go
type Broker struct {
    conn    *acp.Conn
    sessions *Sessions        // sessionID → *SessionState
}

func (b *Broker) AskPermission(ctx context.Context, req permission.Request) (permission.Decision, error) {
    st := b.sessions.Get(req.SessionID)
    if st == nil { return permission.Decision{Kind: permission.Deny, Reason: "unknown session"}, nil }
    if st.Cancelled() { return permission.Decision{Kind: permission.Deny, Reason: "cancelled"}, nil }

    res, err := b.conn.Call(ctx, "session/request_permission", acp.RequestPermissionParams{
        SessionID: st.ACPID,
        ToolCall:  acp.ToolCallUpdate{ToolCallID: req.ToolCallID, Title: ptr(titleOf(req)), Kind: ptr(kindOf(req))},
        Options:   permissionOptions(req),
    })
    ...
}
```

### 6.3 选项映射

| 我们的 `Decision` | ACP `optionId` | `kind` |
| --- | --- | --- |
| `Allow` + `ScopeOnce` | `allow-once` | `allow_once` |
| `Allow` + `ScopeSession` | `allow-always` | `allow_always` |
| `Deny`（用户拒绝） | `reject-once` | `reject_once` |
| `Deny`（本会话始终拒绝） | `reject-always` | `reject_always` |

响应解析：

- `outcome == "selected"` → 按 `optionId` 映射回 `Decision{Kind, Scope}`；
- `outcome == "cancelled"` → `Decision{Kind: Deny, Reason: "cancelled by client"}`；
- 未知 `optionId` → **必须**按拒绝处理（规范：不得把无法识别的 outcome 当批准）。

### 6.4 双份状态权威

ACP 的 `allow_always` 是**客户端侧记忆**（客户端下次可能不再问），我们同时会
`opts.Permission.Remember(req, d)` 写会话级 always-allow（`loop.go:3146`）。

约定：**以我们自己的会话级授权表为权威**。客户端不再问时我们直接放行；
客户端仍问时我们照常弹（幂等，不会重复执行）。两边不一致只会多问一次，不会漏授权。

### 6.5 取消收敛

`session/cancel` 到达时：

1. 标记会话 cancelled；
2. 对所有在飞的 `request_permission` 调用 `conn.Cancel(requestID)`（本地取消，
   不等客户端回包）；
3. `AskPermission` 返回 `Deny{Reason:"cancelled"}`，工具不执行，`tool.end` 发
   `status: failed`（ACP 客户端会把未完成工具标 cancelled，我们发 failed 也兼容）。

---

## 7. 配置项与模式

### 7.1 `configOptions`（首选）

`session/new` 返回、`session/set_config_option` 回写、变更时发 `config_option_update`。

| id | category | type | 取值来源 |
| --- | --- | --- | --- |
| `model` | `model` | `select` | `modelcatalog` + 用户配置的供应商；`value` 用 `providerID/modelID` |
| `thought_level` | `thought_level` | `select` | 当前模型的 reasoning 档位；首项是「默认（跟随模型）」，其余按模型真实声明的档位（`none/low/medium/high/xhigh/max`）。模型不可调档时**不暴露**该项 |
| `mode` | `mode` | `select` | `guarded` / `build` / `edit` / `yolo`（`permission.Mode`） |
| `plan` | `mode` | `boolean` | 计划模式开关。需客户端同时声明 `session.configOptions.boolean` 与 `elicitation.form`——批准走 elicitation 表单，缺任一项都不暴露（否则开了会挂死） |

`set_config_option` 处理：

- `model` → `Service.SetModelFor(sessionID, providerID, modelID, reasoning)`
- `thought_level` → `SetModel(sessionID, provider, model, level)`；空串表示跟随模型默认
- `mode` → `Service.SetModeFor(sessionID, mode)`
- `plan` → `plan.Controller.SetEnabled`
- 返回**完整** `configOptions`（规范要求）

### 7.5 认证

CoFellow 是本地 Agent，没有账号体系。「登录」的实质是把模型凭据写进本机配置，
所以只提供 **terminal** 类型的认证方式：

```json
{
  "id": "cofellow-login",
  "name": "登录 CoFellow",
  "description": "在终端里选择模型供应商并填写 API Key",
  "type": "terminal",
  "args": ["--login"]
}
```

客户端（Zed 等）会另起一个交互进程跑 `cofellow-cli acp --login`，退出码 0 表示成功，
然后重连并重新 `initialize`。规范要求 terminal 方法只在客户端声明
`clientCapabilities.auth.terminal` 时才可广告——没声明时 `authMethods` 为空。

**`--login` 流程**：列供应商（已配置的在前，内置目录补齐在后）→ 选一个 →
填 API Key（`term.ReadPassword` 关回显；本地端点跳过）→ 选模型 → 写配置。
自定义端点走「0) 自定义」，手填 Base URL + 模型 ID。

**`auth/status` 判定**：

| 情况 | state |
| --- | --- |
| 解析不出可用对话模型 | `unauthenticated` |
| 解析出模型、无 API Key、Base URL 是本机 | `not_required`（本地模型） |
| 解析出模型、无 API Key、Base URL 是远程 | `unauthenticated`（请求必然失败） |
| 解析出模型且有 Key | `authenticated`（只表示已配置，不保证有效） |

**闸门**：`session/new` 在 `unauthenticated` 时返回 `-32000`，客户端据此弹登录入口。
不拦的话用户会看到一个「能发消息但永远失败」的会话。

**`logout`**：清掉当前供应商的 API Key 并推 `auth/status_update`。本地模型不受影响。

**`authenticate`**：我们只广告 terminal 方法，而规范明确禁止客户端对 terminal
方法调用 `authenticate`（必须自己跑登录进程），所以这里一律回 `-32602` 并给出
可操作提示。

### 7.2 `modes`（兼容保留）

`modes: {currentModeId, availableModes[]}` 与 `mode` 配置项同源。
规范说 modes 未来会移除，但当前 Zed 仍读它，所以两者都发。

---

## 8. 斜杠命令

数据源：`command.Available(command.Gate{Surface: command.SurfaceACP})`。

新增 `SurfaceACP Surface = "acp"`（`command/catalog.go:66`），并给适合 ACP 的
命令打上该 surface（`/compact`、`/clear`、`/model`、`/mode`、`/plan`、`/stop` 等）。

发送时机：`session/new` 成功后、`session/load` 回放完成后各发一次
`available_commands_update`。

prompt 处理：`prompt` 里第一个 text 块以 `/` 开头且命中命令目录时，**本地执行**
（不发给模型），执行结果作为 `agent_message_chunk` 回显，`stopReason: end_turn`。
未命中则按普通文本发给模型。

---

## 9. 历史回放（`session/load`）

按 transcript 顺序投影：

| 内部消息 | 投影 |
| --- | --- |
| `Role: user`（text） | `user_message_chunk` |
| `Role: user`（image） | `user_message_chunk` + `content{type:"image",data,mimeType}` |
| `Role: assistant`（text） | `agent_message_chunk` |
| `Role: assistant`（reasoning） | `agent_thought_chunk` |
| `Role: assistant`（tool_calls） | `tool_call`（`status: completed`，`rawInput`） |
| `Role: tool` | `tool_call_update`（`completed`/`failed` + `content[]`） |
| `CompactBoundary` | `notice`（P2，需 capability） |

约束：

- 回放**必须**在 `session/load` 响应之前完成（规范 MUST）。
- `notice` 不回放（规范 SHOULD NOT）。
- 回放期间不订阅实时事件（会话此时不应在跑；若在跑，先 `Interrupt`）。

---

## 10. 取消与停止

### 10.1 `session/cancel`

```text
C→A: session/cancel { sessionId }        （通知，无响应）
```

处理：`Service.InterruptWithReason(sessionID, "acp-cancel")`。
`Execute` 返回 `Outcome.Interrupted() == true` → `stopReason: "cancelled"`。

### 10.2 `$/cancel_request`

客户端取消某个**在飞请求**（如 `session/prompt`）。处理：`conn` 层按 `id` 取消
对应 ctx，被取消的请求回 `-32800`。

### 10.3 并发 prompt

规范：一个会话同时只能有一个 `session/prompt`。我们**排队**（`Execute` 内部
`admit` 已实现排队），并在日志里记一条 warn。第二个 prompt 的响应会在第一个
结束后返回——客户端不会这么做，属于防御性行为。

---

## 11. 分阶段实施

### P0 — 能跑通（验收：Zed 里能对话、能改文件、能审批）

| # | 任务 | 文件 | 验收 |
| --- | --- | --- | --- |
| P0-1 ✅ | JSON-RPC 消息类型与错误码 | `internal/acp/jsonrpc.go` | 编解码往返测试；错误码常量齐全 |
| P0-2 ✅ | 双向连接（读循环/写串行/路由/取消） | `internal/acp/conn.go` | 并发请求、通知、取消、对端关闭、非法帧 |
| P0-3 ✅ | ACP v1 类型 | `internal/acp/types.go` | 与官方 schema 样例逐字段对齐 |
| P0-4 ✅ | 内核：`permission.Request.ToolCallID` | `core/permission`、`core/loop` | 现有测试全绿 + 新字段断言 |
| P0-5 ✅ | 会话状态与生命周期 | `adapter/session.go` | new/load/close/delete 幂等 |
| P0-6 ✅ | 事件投影（文本/思考/工具） | `adapter/project.go` | 顺序、messageId、孤儿 update 兜底 |
| P0-7 ✅ | 工具卡映射 | `adapter/tools.go` | 表驱动 + 覆盖注册表断言 |
| P0-8 ✅ | 权限桥 | `adapter/permission.go` | 四种选项、取消、未知 optionId |
| P0-9 ✅ | 方法分发 + 能力协商 | `adapter/agent.go` | initialize 前拒绝、未知方法、错误码 |
| P0-10 ✅ | 入口 | `cmd/cli/acp.go` + `internal/acp/host` | stdout 独占、信号、无模型时 `-32000` |
| P0-11 ✅ | 端到端测试 | `adapter/e2e_test.go` | 假模型 → 完整 prompt 往返 |

### P1 — 好用

| # | 任务 | 验收 |
| --- | --- | --- |
| P1-1 ✅ | diff content（`filecheckpoint.PreImageFor` + 当前文件） | 新建/修改/拿不到 diff 三种场景 |
| P1-2 ✅ | `locations` 提取 | read/write/edit 带 path |
| P1-3 ✅ | `configOptions` + `set_config_option` | 模型/权限档/计划开关三向切换 |
| P1-4 ✅ | `available_commands_update` + 本地命令执行 | `/compact` `/clear` `/stop` `/plan` `/help` 本地执行，不发给模型 |
| P1-5 ✅ | `session/load` 历史回放 | 回放顺序与内容一致 |
| P1-6 ✅ | `usage_update` | used/size 与 `StepUsage` 一致 |
| P1-7 ✅ | `plan` 更新（TodoWrite） | 全量替换语义 |
| P1-8 ✅ | `stopReason` 细分（`StepUsage.FinishReason` + `TurnFinishedPayload.StopReason`） | max_tokens/refusal |

### P2 — 完整

| # | 任务 |
| --- | --- |
| P2-1 | `session/list` / `set_title` / `resume` / `options` |
| P2-2 ✅ | per-session MCP 注入（`SetSessionMCPServers` + 合并视图 + 同名覆盖） |
| P2-3 ✅ | `elicitation/create`（AskUserQuestion → 表单，答案按问题原文回填） |
| P2-4 ✅ | `subagent_update` + 子会话事件转发 + `session_message`（父→子任务描述）：内核把 `SubagentEvent` 镜像进父轮次 sink，适配层订阅子会话并按子会话 ID 转发 |
| P2-5 ✅ | `notice`（压缩/断流/模型重试；需 `session.notices`） |
| P2-6 ✅ | `compaction_update`（有 `session.compaction` 时走结构化时间线，否则退化为 notice） |
| P2-7 ✅ | 认证（terminal 登录 + auth/status + logout）+ Registry 条目生成（`make acp-registry`） |

---

## 12. 测试策略

### 12.1 原则

- **每个测试都要能失败**：断言具体字段/顺序/错误码，不写「调用不 panic」这类空测试。
- **协议层用官方样例**：`internal/acp/types_test.go` 里的 JSON 直接取自规范文档，
  保证字段名与判别值不跑偏。
- **适配层用假模型**：`adapter/e2e_test.go` 注入一个脚本化的 `TurnRunner`，
  不依赖网络，能精确控制事件序列（含并发工具、取消、权限拒绝）。
- **不测实现细节**：断言「客户端看到什么」，不断言内部结构体。

### 12.2 分层

| 层 | 测试 | 关键用例 |
| --- | --- | --- |
| `internal/acp` | 单元 | 帧解析（含超长行、非法 JSON、空行）、并发请求 ID 不串、通知不占 ID、取消在飞请求、对端关闭时所有 pending 返回错误 |
| `internal/acp/adapter` | 单元 | 工具 kind 表覆盖注册表、title 模板、diff 生成、权限选项映射、messageId 稳定性、孤儿 update 兜底 |
| `internal/acp/adapter` | 集成 | initialize→new→prompt→工具→权限→end_turn 全链路；cancel 中途；权限拒绝；未知 sessionId；initialize 前调用 |
| `cmd/cli` | 冒烟 | `acp` 子命令已注册、参数透传、`rebindStdout` 跟随 os.Stdout |
| 手工 | 验收 | Zed 里打开项目、对话、改文件、审批、取消、重开会话 |

### 12.3 门禁

```bash
CGO_ENABLED=0 go build ./...
go vet ./...
go test ./test/arch/ -v
CGO_ENABLED=1 go test -race ./internal/acp/... ./cmd/cli/
# 全量：internal/ui 单包 -race 实测约 26 分钟（1302 个测试），
# 默认 10m 超时必然误报，必须显式放宽。
CGO_ENABLED=1 go test -race -timeout 2400s ./...
```

---

## 13. 风险与坑

| 风险 | 应对 |
| --- | --- |
| stdout 被污染 | 协议模式禁止直接写 stdout；`rebindStdout` 让 CLI 的包级 writer 跟着走 |
| 单实例锁冲突 | ACP 是独立二进制，不碰 `cmd/app` 的锁 |
| 权限双份状态 | 以内部会话级授权表为权威（§6.4） |
| 取消后事件在飞 | 按 turnID 过滤 + 排空后再响应（§4.4） |
| 后台唤醒轮次无 prompt | 发 `notice`（P2）或静默；不得凭空发 `agent_message_chunk` |
| 工具并发导致 update 乱序 | 按 `toolCallId` 独立，投影器兜底补建卡 |
| 会话被桌面端同时打开 | 允许（同一 SQLite 会话），但两边同时跑会互相打断；文档标注为已知限制 |
| 大输出撑爆客户端 | content 截断 8KB，`rawOutput` 保留完整（客户端自行决定） |

---

## 13.5 上架 ACP Registry

```bash
make acp-registry      # → dist/acp-registry/{agent.json, icon.svg, cofellow-cli-<platform>.tar.gz}
```

脚本交叉编译 6 个平台（linux/darwin/windows × amd64/arm64），每个平台打一份
**只含 `cofellow-cli`** 的归档并算 sha256，最后生成 `agent.json`
（`cmd: "./cofellow-cli"` + `args: ["acp"]`）。

为什么单独打包：注册表按平台下载归档、解出 `cmd` 指向的可执行文件。整包
（`cofellow-bin-*.tar.gz`）里塞了五个二进制，为装一个 ACP 入口下 100MB
既浪费带宽，也让 sha256 失去「校验这一个文件」的意义。

提交方式：把 `agent.json` 与 `icon.svg` 放进
[agentclientprotocol/registry](https://github.com/agentclientprotocol/registry)
的 `cofellow/` 目录，提 PR。CI 会校验 schema、图标规则，并实际跑一次
`initialize` 确认 `authMethods` 非空（认证能力已具备，见 §7.5）。

图标规则（`packaging/acp-registry/manifest_test.go` 守着）：16x16、只用
`currentColor`、不得写死颜色。

## 14. 使用

### 14.1 三步开始

```bash
# 1) 构建（桌面端用户跳过这步，直接用 /opt/cofellow/cofellow）
make cli

# 2) 首次登录：选供应商 → 填 API Key → 选模型
./dist/cofellow-cli acp --login

# 3) 在编辑器里登记启动命令（见 14.4）
```

登录会写进 `~/.cofellow/config.json`，与桌面端共用同一份配置——在桌面端
配过模型的话，这一步可以跳过。

### 14.2 两个入口怎么选

| 入口 | 适用 | 说明 |
| --- | --- | --- |
| `cofellow acp` | 装了桌面端 | 不必再装 CLI；在单实例锁之前分派，不初始化 GUI |
| `cofellow-cli acp` | 装了 CLI | 20MB，通常在 PATH 上；Registry 条目打包的就是它 |

两者共用 `internal/acp/host`，行为完全一致。ACP 是「每个编辑器窗口一个子进程」，
所以两个入口都不会抢 GUI 的单实例锁。

### 14.3 登录

`acp --login` 是 ACP 的 **terminal 认证方式**：编辑器发现未登录时会另起一个
交互进程跑它，退出码 0 表示成功，然后重连并重新 `initialize`。

```
CoFellow 登录
==============
当前状态：未配置模型

可用供应商：
  1) Z.ai  https://api.z.ai/api/anthropic
  2) 智谱 BigModel  https://open.bigmodel.cn/api/paas/v4
  3) DeepSeek  https://api.deepseek.com/v1
  ...
  15) Ollama (本地)  http://localhost:11434/v1
  0) 自定义（手填 Base URL）
选择供应商 [1-15]: 3
API Key: ********

可用模型：
  1) deepseek-chat
  2) deepseek-reasoner
选择模型 [1-2]: 1

✅ 已保存：DeepSeek / deepseek-chat
```

- API Key 输入不回显（`term.ReadPassword`）。
- 本地端点（localhost / 127.0.0.1）跳过 Key。
- 自定义端点选 `0`，手填 Base URL + 模型 ID。

也可以在桌面端「设置 → 模型」里配，效果相同。

### 14.4 编辑器配置

**Zed**（`~/.config/zed/settings.json`）：

```json
{
  "agent_servers": {
    "CoFellow": {
      "command": "/绝对路径/dist/cofellow-cli",
      "args": ["acp"]
    }
  }
}
```

桌面端用户把 `command` 换成 `/opt/cofellow/cofellow` 即可。

Zed 会把项目根目录作为子进程的 cwd 启动，所以不需要 `--cwd`。
需要固定工作目录时写 `"args": ["acp", "--cwd", "/path/to/project"]`。

**其他客户端**：任何支持 ACP 的客户端都只需要「可执行文件 + 参数」这一对，
填 `cofellow-cli` + `acp` 即可。

### 14.5 日常使用

| 你想做的事 | 在编辑器里怎么操作 |
| --- | --- |
| 对话 | 直接在 Agent 面板输入；正文流式输出，思考过程单独一栏 |
| 看它改了什么 | 工具卡会显示「编辑 xxx.go」，写文件类工具带 **diff 视图** |
| 审批危险操作 | 弹四个选项：允许一次 / 本会话始终允许 / 拒绝 / 本会话始终拒绝 |
| 中途停止 | 点停止按钮；`stopReason` 返回 `cancelled`，已收到的正文保留 |
| 用斜杠命令 | 输入 `/` 看菜单：`/compact` `/clear` `/stop` `/plan` `/help` |
| 看子代理在干什么 | 子代理会以独立会话出现，正文与工具卡按子会话 ID 转发 |
| 知道刚才为什么卡了一下 | 压缩/断流/重试会发 `notice` 提示 |
| 接着上次聊 | 重开编辑器后 `session/list` 能列出之前的会话，`session/load` 回放历史 |
| 换模型/权限档 | 会话配置项里切换，立即生效 |

### 14.6 排错

先看 **stderr**：`cofellow-cli acp` 的诊断日志全在那里（编辑器一般会把它
收进自己的 agent 日志，Zed 是命令面板搜 `zed: open log`）。

| 现象 | 原因与处理 |
| --- | --- |
| 客户端直接解析失败 | stdout 被污染。`acp` 子命令已把 `os.Stdout` 指向 stderr；新增代码不要绕过 |
| 会话建不起来，报 `-32000` | 没配置模型。跑 `acp --login`，或在桌面端配好 |
| 看不到工具卡 | 检查 `tool.start` 事件是否到达（stderr 有诊断日志） |
| 审批卡不弹 | 确认 `rt.SetPermissionBroker(agent.Broker())` 在 `Serve` 之前调用 |
| 会话列表为空 | `session/list` 读 `~/.cofellow/db.sqlite`，与桌面端共用 |
| 子代理只有状态没有正文 | 客户端需声明 `subagents` 能力；未声明时只发 `subagent_update` |
| 压缩提示不出现 | 客户端需声明 `session.notices`；声明了 `session.compaction` 则走结构化时间线 |

### 14.7 已知限制

- **`fs/*` / `terminal/*` 委托未实现**：Agent 用自己的工具链读写文件、跑命令，
  不借用编辑器的文件系统与终端。规范允许这样做，但编辑器里的「打开文件」
  跳转不会自动生效。
- **子代理不能在编辑器里单独打开**：ACP 没有「打开某个会话」的方法，
  子代理以嵌套块的形式展示。
- **会话级 MCP 同名冲突**：与全局配置同名时，注入项在内部加会话后缀，
  工具名会变成 `mcp__fs@sess_x__read`（只在冲突时出现）。
- **TUI 与 ACP 是两条独立路径**：`cofellow-cli` 不带参数进的是全屏 TUI，
  带 `acp` 走的是协议层，两者不共享渲染代码。ACP 路径一行 TUI 代码都不执行，
  所以 TUI 的渲染问题不会影响编辑器里的使用。
- **桌面侧栏默认不显示编辑器会话**：ACP 创建的会话带 `origin=acp`，
  桌面侧栏默认过滤掉（编辑器每开一个线程就建一条会话，混进任务列表会
  变成噪音）。设置 → 行为与工具 → 「在任务列表显示编辑器会话」可打开，
  打开后能跨端继续同一个对话。`session/list` 不受影响，编辑器侧照常可见。
- **`session/list` 不分页**：`nextCursor` 恒为空，一次返回全部会话。
  实测 400+ 会话一次返回约 100KB，客户端无压力；上万会话再补游标。
- **引用角标以「来源列表」呈现**：ACP 没有角标概念，正文已经流式发完，
  只能在 `turn.finished` 时补一段「参考来源」列表（同 URL 去重）。
  桌面端的正文内上标在编辑器里没有对应物。

> 已修（2026-12-28）：后台唤醒轮次不可见（改为**常驻投影器**，每会话一个，
> 覆盖用户 prompt / 排队续发 / 后台唤醒三类轮次）、`session/load` 回放压缩
> 边界（在它覆盖的第一条消息之前发 `compaction_update`）。

## 15. 附录：字段速查

### `initialize`

```json
// 请求
{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":true,"writeTextFile":true},"terminal":true},"clientInfo":{"name":"zed","version":"0.x"}}
// 响应
{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"embeddedContext":true},"mcpCapabilities":{"http":true},"sessionCapabilities":{"list":{},"delete":{},"resume":{},"close":{},"title":{}}},"agentInfo":{"name":"cofellow","title":"CoFellow","version":"x.y.z"},"authMethods":[]}
```

### `tool_call` / `tool_call_update`

```json
{"sessionUpdate":"tool_call","toolCallId":"call_1","title":"读取 main.go","name":"read","kind":"read","status":"in_progress","locations":[{"path":"/p/main.go"}],"rawInput":{"path":"main.go"}}
{"sessionUpdate":"tool_call_update","toolCallId":"call_1","status":"completed","content":[{"type":"content","content":{"type":"text","text":"..."}}],"rawOutput":"..."}
{"sessionUpdate":"tool_call_update","toolCallId":"call_2","status":"completed","content":[{"type":"diff","path":"/p/a.go","oldText":"...","newText":"..."}]}
```

状态流转：`pending`（等待审批）→ `in_progress`（开始执行）→ `completed` / `failed`。

- 内核的 `tool.start` 在权限检查**之后**发出，所以它天然是「开始执行」信号：
  需要审批的调用由权限桥先建 `pending` 卡，`tool.start` 再推进到 `in_progress`；
  自动放行的调用直接建 `in_progress` 卡。
- 写文件类工具（`write` / `edit`）在**建卡时**就带 proposed `diff` 内容块
  （`PreviewDiff` 用「入参 + 当前文件」推导），编辑器据此在执行前展示改动。

### `session/request_permission`

```json
// 请求
{"sessionId":"sess_1","toolCall":{"toolCallId":"call_1","title":"执行 rm -rf build","kind":"execute","rawInput":{"command":"rm -rf build"},"content":[{"type":"content","content":{"type":"text","text":"rm -rf build"}}]},"options":[{"optionId":"allow-once","name":"允许一次","kind":"allow_once"},{"optionId":"allow-always","name":"本会话始终允许","kind":"allow_always"},{"optionId":"reject-once","name":"拒绝","kind":"reject_once"}]}
// 响应
{"outcome":{"outcome":"selected","optionId":"allow-once"}}
{"outcome":{"outcome":"cancelled"}}
```

审批请求的 `toolCall` 必须能独立描述操作：`kind` + `locations` + `content`
（edit 类给 diff、execute 类给完整命令）+ `rawInput`。只给 `title` 时编辑器
只能弹一个看不到命令/diff 的泛化对话框。

### `plan`

```json
{"sessionUpdate":"plan","entries":[{"content":"读取配置","priority":"high","status":"completed"},{"content":"改代码","priority":"medium","status":"in_progress"}]}
```

### `available_commands_update`

```json
{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact","description":"压缩上下文","input":{"hint":"可选：压缩指令"}}]}
```

### `configOptions`

```json
[{"id":"model","name":"模型","category":"model","type":"select","currentValue":"openai/gpt-5","options":[{"value":"openai/gpt-5","name":"GPT-5"}]},
 {"id":"mode","name":"权限档位","category":"mode","type":"select","currentValue":"guarded","options":[{"value":"guarded","name":"Guarded"},{"value":"build","name":"Build"}]}]
```
