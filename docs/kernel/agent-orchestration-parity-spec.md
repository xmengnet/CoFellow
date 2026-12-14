# Agent 编排能力对齐规范（对照原版 ZCode）

> 日期：2026-11-18 ｜ 范围：`apps/zcode-go`（单机版） ｜ 状态：**大部分已完成**（2026-12-09 复核，见 §1 差距表）
>
> 关联文档：[runtime-flow-spec.md](runtime-flow-spec.md)（工具事件 / 提问 / 工作区绑定）、
> [ui-shell-spec.md](../ui/ui-shell-spec.md)、[settings-spec.md](../config/settings-spec.md)、[AGENTS.md](../../AGENTS.md)
>
> 本文是「Go 版 Agent 编排层追平原版 ZCode」的总索引；自动化子系统已单独拆出到
> [automation-parity-spec.md](automation-parity-spec.md)。每完成一项，把状态从
> `待实施` 改为 `已完成` 并补上验收证据；未完成前不要修改对应行为。

---

## 0. 结论与范围

### 0.1 当前结论

Go 版主链（多步模型推理 → 工具调度 → 结果回填 → 收口）已可运行：`CGO_ENABLED=0 go build ./...`
通过，`internal/core/...`、`internal/agent`、`internal/tools/...` 单测通过。

但原版 ZCode 编排层中真正定义 Agent 行为的五个子系统仍缺失或只有壳：

1. 权限审批链没有进入执行层（`PermissionMode` 只存在于 UI）；
2. Plan mode 不拦截写操作，`ExitPlanMode` 不阻塞审批；
3. 定时 / 闲时任务的 runner 为 `nil`，创建后永远不会执行 Agent；
4. 没有模型总结式自动压缩，长会话只能硬截断；
5. 没有 Hooks、没有运行中 steering、中断不落盘。

所以「核心 Agent 编排」不能算完全实现。本文按影响排序给出可执行的设计与验收场景。

### 0.2 范围

- 只做 Go 单机版：Desktop（mygo）与 CLI 共享同一套 `internal/agent`。
- 不涉及：手机远控、Desktop Host 协议、外部 relay、云同步、多端事件投影。
- 原版的 `CommandInbox`（协议层幂等 admission）在单机版没有对应物，不实现；
  但「busy 输入排队 + plan 提问阻塞」的语义要保留。

### 0.3 状态图例

| 状态 | 含义 |
| --- | --- |
| 待实施 | 设计已定，尚未改代码 |
| 实施中 | 有分支/PR，未合入 |
| 已完成 | 代码 + 验收测试均已合入 |
| 待决策 | 需要产品/用户拍板才能继续 |

---

## 1. 差距总索引

优先级定义：P0 = 当前行为会误导用户或造成数据/安全问题；P1 = 与原版核心体验差距；
P2 = 能力补齐与工程质量。

| ID | 优先级 | 能力 | 当前实现 | 目标 | 依赖 | 状态 |
| --- | :---: | --- | --- | --- | --- | :---: |
| P0-1 | P0 | 权限审批执行层 | 内核 + UI Broker + Desktop + CLI 审批器全部接线 | 模式 + 规则 + 阻塞审批 + deny 结果闭环 | 无 | 已完成 |
| P0-2 | P0 | Plan mode 执行约束 | 阻塞审批/落盘/授权 + 只读闸门随 Broker 生效；CLI 亦处理 `plan.approval.asked` | 只读闸门 + Exit 阻塞审批 + 授权继承 | P0-1 | 已完成 |
| P0-3 | P0 | 错误后状态机恢复 | 轮次入口自愈 / 合法回边 | 轮次入口自愈 / 合法回边 | 无 | 已完成 |
| P0-4 | P0 | 自动化 / 闲时真正执行 | SQLite 权威存储、owner 租约、5 段 cron、run 台账、misfire、退避、并发上限、工作区/权限快照全部落地；仅 Web 管理页交互待补（见 [automation-parity-spec.md](automation-parity-spec.md) A19） | 完成 §5.0 之外的 P0/P1 语义并为每个入口接线 | P0-1 | 已完成（Web UI 待补） |
| P1-1 | P1 | 模型总结式压缩 | 历史分层 + 模型摘要 + reactive compact + `/compact` + `context.compacted` 提示均已落地；详见 [context-compaction-spec.md](context-compaction-spec.md) | 自动 compact + reactive compact + 工具结果预算 | 无 | 已完成 |
| P1-2 | P1 | Hooks | `internal/core/hooks` 六事件（SessionStart / UserPromptSubmit / PreToolUse / PostToolUse / PostToolUseFailure / Stop）+ Runner + deny 决策 | 4 类事件 + Runner + 决策 | P0-1 | 已完成 |
| P1-3 | P1 | 运行中 steering | `TurnLoop.Steer` 在步边界插入当前轮；`Service.Steer` 接线桌面与子代理 | 文本边界插入当前轮 | 无 | 已完成 |
| P1-4 | P1 | 中断落盘与闭合 | 内核补齐 + UI 落盘/中断标记均已完成 | 补齐 ToolResult + 中断标记 + 落盘 | P0-3 | 已完成 |
| P1-5 | P1 | 子代理治理 | 并发分类 + 事件镜像 + 子代理卡/侧栏 + TaskOutput/TaskStop + 实例上限 + steer 队列已完成 | 并发分类、可取消、事件镜像、TaskOutput | P1-4 | 已完成 |
| P2-1 | P2 | 工具集补齐 | TodoWrite/TodoRead/TaskOutput/TaskStop/WebFetch/WebSearch/后台 bash/ToolSearch/read 图片均已补齐 | 分批补齐 + 元数据正确 | 无 | 已完成 |
| P2-2 | P2 | 读改写不变式 | 已做：read 去重 stub、mtime/size 指纹、路径解析；**未做**：write 前强制读 | write 前置读 + mtime + 去重 stub | P2-1 | 部分完成 |
| P2-3 | P2 | 会话恢复 / 推理持久化 | `ModelMessage.Reasoning` 落盘并水合还原 | reasoning 落盘 + 恢复 | 无 | 已完成 |
| P2-4 | P2 | 事件溯源 | `SessionEvent` 仍未作 reducer 来源 | 决策：实现事件日志或修订铁律 | 待决策 | 待决策 |
| P2-5 | P2 | 模型客户端韧性 | 重试已对齐（`streamMaxAttempts=11` + 429/5xx 退避 + 推理修复重试）；**未做** `length` 续写与 fallback | 对齐重试 + `length` 续写 | 无 | 部分完成 |
| P2-6 | P2 | MCP 动态刷新 | `RefreshMCPToolsAsync` 在回合边界刷新；设置页可增删改 MCP 服务器 | 回合边界刷新 + UI 编辑 | P2-1 | 已完成 |

> 2026-12-09 复核：上表状态按仓库代码逐项核对后更新。真正尚未完成的只有
> P2-4（事件溯源待决策）、P2-2 的 write 前置读、P2-5 的 `length` 续写，
> 以及 P0-4 的 Web 管理页交互。

---

## 2. P0-1 权限审批执行层（实施中 2026-11-19：UI Broker 已接线）

### 2.0 当前实施进度（2026-11-18 / 更新 2026-11-19）

已完成：

- `internal/core/permission`：`Mode` / `Rule` / `Request` / `Decision` / `Checker` / `Broker` / `Service`，
  5 种模式矩阵、deny > ask > allow、Plan 闸门、会话 always-allow、`RequiresUserInteraction`；
- `internal/config`：`PermissionConfig` 持久化字段 + `Normalize`，默认 `guarded`；
- `internal/tools`：`ToolMetadata.RequiresUserInteraction`；
- `internal/core/loop`：`TurnLoopOptions.Permission/PermissionBroker`，工具执行前预检，
  `SchedulingTools → AwaitingPermission → ExecutingTools`；拒绝调用不执行但照常生成 ToolResult，
  顺序与数量闭合；无 Broker 时 Ask 降级为 Deny；
- `internal/agent`：`Runtime.Permission`、`SetPermissionBroker`、`SetPermissionMode`，
  `toolRiskLevel` 用 bash AST 分级；
- 测试：`internal/core/permission/permission_test.go`、`internal/core/loop/permission_test.go`、
  `internal/config/permission_config_test.go`、`internal/agent/permission_wiring_test.go`。

待完成（依赖 UI 会话收尾，避免与 `chat.go`/`composer.go` 并行冲突）：

1. ~~`internal/ui`：审批卡 + `ChatApp` 实现 `permission.Broker`，`cmd/app/main.go` 调 `SetPermissionBroker`~~ → **2026-11-19 已完成**，见 2.6；
2. ~~UI 模式选择器从「只改 `app.PermissionMode`」改为调 `Runtime.SetPermissionMode`，启动时从配置回填~~ → **已完成**（`chat.go` → `OnPermissionModeChanged` → `main.go` → `Runtime.SetPermissionMode`，启动由 `syncPermissionModeFromConfig` 回填）；
3. CLI 交互审批器（`cmd/cli`）：未接线，单机 v1 保持「无 Broker → Ask 降级 Deny」，危险命令会被拒绝并在 ToolResult 写明原因；
4. 审批卡四个动作与 `Scope` 对齐：`允许一次`(ScopeOnce) / `本会话始终允许`(ScopeSession) / `拒绝` / `拒绝并停止本轮`（后者同时取消本轮 ctx）。

### 2.0.1 2026-11-19 接线细节（新增）

- 新增 `internal/ui/permission_prompt.go`：`ChatApp` 实现 `permission.Broker`——
  `AskPermission(ctx, req)` 把请求放进 `app.PermissionPrompt`，经 `dispatchUI` 重绘后阻塞在
  自身的应答 channel；`SubmitPermission` 投递决策；ctx 取消返回 `ctx.Err()`
  （loop 侧据此把整批补齐为失败结果，见 `fillInterruptedResults`）。
- 审批 UI 是**模态弹窗**（`app.renderPermissionModal`），挂在 `chat.go` 的弹窗列表末位，
  避免与提问卡/计划卡在输入框上方抢位置；弹窗展示工具名、风险等级、输入摘要与命中原因。
- 线程模型：`AskPermission` 来自 Agent 执行协程，所有 UI 状态写入都必须经 `dispatchUI` 切回 UI 线程；
  `SubmitPermission` 跑在 UI 线程，只做 channel 投递 + 清空 pending。
- `cmd/app/main.go` 在 `NewChatApp` 之后调用 `rt.SetPermissionBroker(chatApp)`，
  这是权限层进入执行链的唯一开关（此前缺失，导致档位/Plan 闸门全部空转）。
- **已知边界**：子智能体的 child loop 仍未传 `Permission`（见 P1-5），
  即子代理不受档位约束；自动化任务用 `detachedPermission`（无 Broker，Ask → Deny）。

### 2.1 问题证据

- `PermissionMode` 只在 UI / 设置草稿 / offpeak 元数据里出现：
  `internal/ui/chat.go`（字段与默认 `yolo`）、`internal/ui/composer.go`、`internal/ui/settings.go`。
- `loop` 与 `scheduler` 不读模式；`ScheduleTools → ExecutingTools` 直接跳转
  （`internal/core/loop/loop.go`，`machine.PhaseAwaitingPermission` 定义了但不可达）。
- `bash` 的 `AnalyzeCommandSafety` 只处理 `SafetyStrictDeny`，`SafetyNeedConfirm` 被忽略
  （`internal/tools/bash/bash.go`）。
- `config.AppConfig` 没有权限字段，模式不持久化；重启回到 UI 默认值。
- 原版语义：`plan|build|edit|yolo|guarded`，Plan 闸门优先于 YOLO；Guarded 对危险命令单次确认；
  规则来源含 config allow/deny、项目持久规则、会话 always-allow、PreToolUse hook。

### 2.2 目标语义（单机版）

| 模式 | 只读工具 | 副作用工具 | 危险命令（bash 判定） | 说明 |
| --- | --- | --- | --- | --- |
| `yolo` | allow | allow | allow | 完全访问 |
| `guarded` | allow | allow | **ask** | 默认推荐，危险命令单次确认 |
| `build` | allow | **ask** | ask | 变更前确认 |
| `edit` | allow | 文件写工具 allow，其它副作用 ask | ask | 仅编辑文件免确认 |
| `plan` | allow | **deny** | **deny**（只读诊断命令可白名单） | 会话处于 Plan 时强制 |

规则优先级（从高到低）：

1. 硬禁用：`disallowedTools` / `bash` 的 `SafetyStrictDeny` / 用户规则 `deny`；
2. Plan 闸门：非只读 → deny；只读 → allow；`bash` 只读白名单 → allow，其余 deny；
3. 会话 always-allow（本 Runtime 生命周期内）；
4. 用户规则 `ask` / `allow`（项目级 > 用户级，v1 只做用户级）；
5. 模式策略（上表）；
6. 工具元数据 `requiresUserInteraction`（v1 新增字段）→ ask。

任何 `ask` 都必须能拿到用户真实决策；没有 broker 时**不得**默认 allow，
应返回 deny（自动化/无头场景），并在结果里写明原因。

### 2.3 状态所有者与接口

新增 `internal/core/permission` 包，不依赖 UI：

```go
package permission

type Mode string

const (
    ModeYolo    Mode = "yolo"
    ModeGuarded Mode = "guarded"
    ModeBuild   Mode = "build"
    ModeEdit    Mode = "edit"
    ModePlan    Mode = "plan"
)

type Kind string

const (
    Allow Kind = "allow"
    Ask   Kind = "ask"
    Deny  Kind = "deny"
)

type Request struct {
    SessionID string
    ToolName  string
    Input     json.RawMessage
    Meta      tools.ToolMetadata
    Risk      Risk // Normal / Dangerous / Destructive
    PlanMode  bool
}

type Decision struct {
    Kind         Kind
    Reason       string          // UI 展示与模型可读的拒绝原因
    UpdatedInput json.RawMessage // v1 保留，PreToolUse hook 使用
}

// Checker 是执行层唯一读到的权限判定入口。
type Checker interface {
    Check(ctx context.Context, req Request) (Decision, error)
}

// Broker 负责把 Ask 变成真实用户决策；UI 实现，CLI 返回 deny 或终端问答。
type Broker interface {
    AskPermission(ctx context.Context, req Request) (Decision, error)
}
```

所有权：

| 状态 | 所有者 | 写入入口 |
| --- | --- | --- |
| 当前模式 | `agent.Runtime` | `Runtime.SetPermissionMode(Mode)`；持久化到 `AppConfig.Permission.Mode` |
| 规则 | `permission.Service` | 读 `AppConfig.Permission`；会话 always-allow 只写内存 |
| 待审批请求 | `ui.ChatApp`（Broker 实现） | `RequestApproval` 入 channel；`SubmitPermission` 应答 |
| 审批结果 | `permission.Service` | 返回给 loop，不落会话 |

配置结构（`internal/config/config.go`）：

```go
type PermissionRule struct {
    Tool    string `json:"tool"`              // 工具名或 "*"
    Pattern string `json:"pattern,omitempty"` // bash 命令前缀 / 路径 glob
    Action  string `json:"action"`            // allow | ask | deny
}

type PermissionConfig struct {
    Mode            string           `json:"mode,omitempty"` // 空 = guarded
    Allow           []PermissionRule `json:"allow,omitempty"`
    Ask             []PermissionRule `json:"ask,omitempty"`
    Deny            []PermissionRule `json:"deny,omitempty"`
    DisallowedTools []string         `json:"disallowedTools,omitempty"`
}
```

`AppConfig` 增加 `Permission PermissionConfig`。旧配置没有该字段时默认 `guarded`。
UI 的模式切换（`composer.go` / `shell_view.go`）从「只改 `app.PermissionMode`」改为
「调 `Runtime.SetPermissionMode`，成功后刷新 UI 字段」，保证唯一写入路径。

### 2.4 执行链改造

`tools.ToolMetadata` 增加：

```go
RequiresUserInteraction bool `json:"requiresUserInteraction,omitempty"`
```

`loop.TurnLoopOptions` 增加：

```go
Permission permission.Checker // nil = 不做权限判定（测试/子代理收紧前）
```

`loop.ExecuteTurnWithContent` 在进入 `PhaseExecutingTools` 之前：

```
模型返回 ToolCalls
  → 逐条 permission.Check（按模型返回顺序）
      ├─ Allow → 加入执行批次
      ├─ Ask   → 状态机进 PhaseAwaitingPermission，Broker 阻塞
      │            ├─ 用户 Allow → 加入执行批次
      │            └─ 用户 Deny  → 生成 ToolResult(Error="用户拒绝: <reason>")
      └─ Deny  → 生成 ToolResult(Error="权限拒绝: <reason>")
  → 仅对允许的调用广播 OnToolStart
  → scheduler.ExecuteCalls(允许的调用)
  → 按原顺序合并结果（拒绝项也要有结果，铁律 2）
  → OnToolEnd 逐条结算（拒绝项标记失败）
```

约束：

- **只读批次也要过 Check**：Plan 模式需要拦截；`yolo` 下是纯函数开销。
- `Ask` 必须在模型调用之外阻塞，不能占用 `turnMu`? 由于同一 Runtime 单轮串行，
  阻塞在轮内是可接受的；UI 的 `StopCurrentTurn` 取消 ctx 必须解除阻塞。
- 多个 Ask 串行处理，UI 一次只显示一个审批卡；全部处理完再统一执行。
- 审批卡显示：工具名、输入摘要、风险等级、命中的规则、四个按钮：
  `允许一次` / `本会话始终允许` / `拒绝` / `拒绝并停止本轮`。
- `Always allow` 写入 `Service` 的内存 ruleset，按 `tool + pattern` 记录；
  切工作区/会话不清空（单机 v1），重启丢失。
- 没有 Broker 且判定为 Ask → 转 Deny，原因写 "no interactive approver"。
  这保证 Cron/子代理/CLI 无头模式不会静默放行。

### 2.5 bash 风险分级

`bash.AnalyzeCommandSafety` 的结果映射：

| SafetyLevel | Request.Risk | 模式影响 |
| --- | --- | --- |
| `SafetyReadOnlySafe` | Normal | guarded/build/edit 均 allow |
| `SafetyNeedConfirm` | Dangerous | guarded/build/edit 均 ask |
| `SafetyStrictDeny` | Destructive | 一律 deny（不经 Broker） |

注意：`SafetyNeedConfirm` 包含「无法静态解析」与「git 子命令有副作用」，都要走 ask。
`SafetyReadOnlySafe` 只放行白名单命令（ls/cat/grep/rg/find/…），
不要因为命令不含重定向就判安全。

### 2.6 UI / CLI 接线

UI：

- `ChatApp` 增加 `PendingPermission *PermissionPrompt`、`SelectedPermission` 等字段；
- 新增 `internal/ui/permission_prompt.go`：审批卡（复用 `components.QuestionCard` 样式），
  放在输入框上方，优先级高于提问卡；
- `cmd/app/main.go` 构造 `Runtime` 后调用 `rt.SetPermissionBroker(app)`；
- `StopCurrentTurn` 取消 ctx 时，Broker 的 `AskPermission` 返回 `ctx.Err()`，
  卡片消失，工具记为「用户停止」。

CLI：

- `cmd/cli` 默认 mode 从参数/配置读取；交互模式在终端打印选项并读取 stdin；
- 非交互（`--yolo` 等）显式传入；未指定时 `guarded` + 危险命令拒绝并说明如何放行。

### 2.7 验收场景

单测（`internal/core/permission`）：

1. 5 种模式 × 只读/写/危险三类工具 → 决策矩阵与 2.2 表一致；
2. `disallowedTools` 优先于 yolo；
3. Plan 模式拦截 `write`/`bash`（非白名单），放行 `read`/`grep`；
4. Ask 无 Broker → Deny，reason 可读；
5. Broker 返回 Allow/Deny → 决策正确；ctx 取消 → 返回错误且不执行；
6. 同一工具 `Always allow` 后第二次不再 Ask；
7. 规则 `deny > ask > allow`。

集成（`internal/core/loop`）：

8. 模型一次返回 3 个调用，其中 1 个被拒：历史中仍有 3 条 ToolResult，顺序与 ToolCall 一致；
9. `PhaseAwaitingPermission` 可达且审批后回到 `ExecutingTools`；
10. 审批 deny 后本轮继续（模型能看到拒绝原因），不会直接结束。

E2E（`test/e2e`）：

11. `guarded` 下写文件弹出审批；拒绝后文件未变化，模型收到拒绝原因；
12. `plan` 下模型调用 `write` 被 deny，调用 `read` 成功。

---

## 3. P0-2 Plan mode 执行约束（核心已完成，只读闸门待 Broker）

### 3.0 当前实施进度（2026-11-18）

已完成：

- `ExitPlanMode` 改为真正阻塞：`Controller.AwaitApproval(ctx)` + `approvalCh`；
  `ApprovePlan` / `RejectPlan` 写入通道并唤醒；
- 驳回不是工具失败：返回驳回原因，`ReturnToPlanning` 把状态回 `InPlanMode`，模型可修改后重提；
- ctx 取消解除阻塞并回到 `InPlanMode`，不会卡在「无人等待的待审」；
- 方案先落盘再等待：审批前写 `plan-<session>.pending.md`（可追溯），
  批准后才写正式 `plan-<session>.md`；有项目身份时落
  `<project>/.cofellow/plans/`（目录自带 `.gitignore`，按项目归档、随项目清理），
  CLI/无项目身份回退 `~/.cofellow/plans/`（文件名清洗，防路径穿越）；
- 压缩后回注 `plan_file_reference`：auto / manual / reactive 三条摘要压缩路径
  都在摘要之后、保留段之前插入已批准方案正文（对齐原版
  `runtime/helpers/plan-file-continuity.ts`），并持久化进 `CompactBoundary`，
  冷恢复重建投影时一并恢复；
- `allowed_prompts` 在批准后转成权限层会话授权（`permission.Service.GrantTools`）；
- `ExitPlanMode` 标记 `RequiresUserInteraction`；
- CLI 注入 `approvalResolver` 自动驳回，避免同步 REPL 死锁；
- 测试：`internal/core/plan/approval_test.go`（阻塞/驳回/取消/授权/落盘/待审快照）、
  `internal/core/loop/post_compact_plan_test.go`（回注/待审隔离/兜底/去重）、
  `internal/session/projection_test.go` 与 `internal/agent/session/finish_test.go`
  （边界持久化与冷恢复投影）。

待完成：

1. Plan 只读闸门依赖 P0-1 的 Broker 接线；接线前权限层未挂载，写操作仍不会被拦截；
2. UI 在驳回时收集原因（当前 Reject 传固定文案），并把 `Runtime.SetActiveSessionIDProvider`
   接到当前会话；
3. 方案授权目前按工具名放行（`GrantTools`），尚未细分到命令/路径。

### 3.1 问题证据

- `plan.Controller.EnterPlanMode` 只改状态（`internal/core/plan/controller.go`）。
- `ExitPlanModeTool.Execute` 立即返回 "Pending User Review"，不阻塞（`internal/core/plan/tools.go`）。
- UI 的 Approve/Reject 只改状态（`internal/ui/chat.go`），不影响执行。

### 3.2 目标

1. 进入 Plan：当前会话进入只读探索；写入类工具在权限层被 deny（P0-1 的 Plan 闸门）。
2. `ExitPlanMode`：先落盘 plan 文件，再阻塞等待用户审批；
   - 批准 → 返回「批准 + 授权的 allowed_prompts」给模型，会话离开 Plan，按授权继续；
   - 驳回 → 返回驳回原因给模型，会话回到 `InPlanMode`，可继续修改方案。
3. 审批结果进入会话权限：`allowed_prompts` 转成一次性/会话级 allow 规则，
   有效期到本轮结束或会话结束（v1：本轮结束）。
4. Plan 文件路径：有项目身份时 `<project>/.cofellow/plans/plan-<sessionID>.md`，
   否则 `~/.cofellow/plans/plan-<sessionID>.md`；同项目多会话共用一个目录、
   各写各的文件，同会话重写覆盖。目录级 `.gitignore` 默认不入库。

### 3.3 接口改造

`Controller` 增加：

```go
// AwaitApproval 阻塞等待 ApprovePlan / RejectPlan / ctx 取消。
func (c *Controller) AwaitApproval(ctx context.Context) (Approval, error)

type Approval struct {
    Approved bool
    Reason   string
    Grants   []AllowedPrompt
}
```

`ApprovePlan` / `RejectPlan` 改为「设置状态 + 向 decisionCh 投递结果」；
`ExitPlanMode` 只负责校验与置 `PendingReview`，不返回最终态。

`ExitPlanModeTool.Execute` 改为：

```go
if err := ctrl.ExitPlanMode(plan, allowed); err != nil { return "", err }
if err := writePlanFile(sessionID, plan); err != nil { return "", err }
approval, err := ctrl.AwaitApproval(ctx)
if err != nil { return "", err }
if !approval.Approved { ... 返回驳回原因，状态回 InPlanMode ... }
return "Plan approved. Proceed with implementation...", nil
```

`exitPlanMode` 工具元数据增加 `RequiresUserInteraction: true`，并让调度器把它当作
必须串行、不可并发的调用。

### 3.4 UI

- PlanCard 只在 `pending_review` 渲染（对齐原版 pendingInteraction 生命周期），
  不再用 `IsInPlanMode()`；计划正文继续由「查看计划」侧栏承载；
- Plan 审批与 AskUserQuestion 不能同时出现：Plan 优先，提问卡排队；
- 交互对齐原版 ElicitationDialog：批准选项 + 反馈输入行 + 忽略/提交；
  - 提交无反馈 = 批准；
  - 提交有反馈 = 驳回并携带 reason，模型在同一轮修订；
  - 忽略 / Esc = decline，工具结果闭合后本轮停止（`tools.ErrStopTurn`）；
- 审批通过后，输入框的模式从 `plan` 自动切回进入 Plan 前的模式。

### 3.5 验收

1. `plan` 会话中 `write` 被拒，`read` 正常（权限层测试）；
2. `ExitPlanMode` 阻塞到用户点击；批准后本轮继续且写操作按 grants 放行；
3. 驳回后模型收到原因且状态回到 `InPlanMode`；
4. ctx 取消解除阻塞，不泄漏 goroutine；
5. plan 文件落盘内容与提交内容一致。

---

## 4. P0-3 错误后状态机恢复（已完成 2026-11-18）

### 4.1 根因

- `loop` 所有错误路径：`Transition(PhaseError)` 后返回；
- `machine` 中 `PhaseError` 只允许转 `Idle`；
- `ui.submitContent` 不调用 `Machine().Reset()`，Reset 只在切会话/编辑/重试时发生。

结果：网络错误、LoopGuard 熔断、用户 Esc 取消后，用户直接输入新消息 →
`ExecuteTurnWithContent` 第一步 `Transition(PhaseProcessingInput)` 返回
`invalid turn phase transition from "error" to "processing_input"`。

### 4.2 修复方案（已采用 A）

**A. 轮次入口自愈（已实现）**：`ExecuteTurnWithContent` 开头：

```go
if l.machine.Phase() == machine.PhaseError || l.machine.Phase() == machine.PhaseCompleting {
    l.machine.Reset()
}
```

理由：状态机的所有者是 `TurnLoop`，入口自愈不依赖 UI 记得 Reset；对外语义不变。
`Completing` 正常路径已经回 Idle，但异常中断可能停在 Completing，一并兜底。

**B. 允许 `Error → ProcessingInput` 回边**：改动小，但会削弱「错误后必须显式复位」的约束，
未采用。

实现位置：`internal/core/loop/loop.go`（`ExecuteTurnWithContent` 入口，带中文根因注释）。

### 4.3 验收

1. 第一轮模型返回错误（fake client），第二轮正常输入 → 成功，`Machine().Phase()==Idle`；
2. 第一轮 ctx 取消，第二轮正常 → 成功；
3. LoopGuard 熔断后，第二轮正常 → 成功；
4. 连续两轮错误 → 第三轮仍可成功（不能累积脏状态）。

验收证据：`internal/core/loop/turn_recovery_test.go`
（`TestTurnLoop_RecoversAfterModelError / _CanceledTurn / _RepeatedErrors / _LoopGuardTrip`），
`CGO_ENABLED=0 go test ./internal/core/loop/` 通过。

---

## 5. P0-4 自动化 / 闲时任务真正执行（骨架已完成，调度语义未完成）

### 5.0 当前实施进度（2026-11-18 / 2026-11-25 复查修正）

已完成：

- `automation.Scheduler` 支持 `SetRunner`；`CheckAndRunDue` / `Trigger` 改为异步执行，
  `runningTasks` 防重入，重复触发返回明确错误；
- `Stop` 先取消 `runCtx` 再等待 `taskWG`，正在执行的任务不会让进程退出挂起；
- 无 runner 时不再伪造成功，而是明确落到失败分支；装配完成后再启动调度器仍是待补边界；
- `Automation` / `CreateOptions` 增加 `PermissionMode`、`WorkspacePath`、`SessionID`、
  `TimeoutMinutes`；单次执行默认 15 分钟超时；
- `Runtime` 在构造完成后注入 `runAutomationTask`，使用**独立 TurnLoop**（不抢 UI 的 `turnMu`）；
- 每个 Automation 绑定自己的会话（首次执行创建并回写 `SessionID`），执行后落盘；
- `Runtime.RunNextOffPeak` 提供测试/手动入口，执行结果写回 `OffPeakTask`；UI/Web 尚未接线，
  也没有自动消费；
- `CronCreate` 工具 schema 暴露 `permission_mode` / `timeout_minutes`；`permission_mode` 是
  后续要移除的模型可写入口，不能作为目标设计；
- 测试：`internal/automation/scheduler_runner_test.go`（无 runner / 异步防重入 / Stop 取消）、
  `internal/agent/automation_runner_test.go`（Cron 真执行 + 会话落盘、OffPeak 消费）。

但以下语义仍**未完成**，不能把本节视作自动化功能完成：

1. 每个 Runtime 都会 `Scheduler.Start`，同一数据目录可能重复执行；调度 owner 未收口；
2. Store 以内存 map 为权威，SQLite/JSON 双写可失败且互相覆盖；没有 run 台账和认领条件；
3. `Cron` 字段只保存不计算，所有频率退化为分钟 interval；
4. 重启后没有 missed window，过期任务会立即补跑；一次性任务也不会在错过目标时终态；
5. `Recurring=true` 忽略 `MaxRuns`；`Recurring=false` 且 `MaxRuns>1` 时不会推进 `NextRun`；
6. 执行使用 Runtime 当前工作区，而不是任务的 `WorkspacePath`；
7. 绑定到已归档旧会话时仍可继续写入；归档不会暂停绑定任务；Web API 可直接伪造
   `origin_session_id`，把结果写进任意会话；
8. 执行轮仍可 `CronCreate`，形成递归定时任务；`CronCreate`/`OffPeakCreate` 还允许模型
   指定 `permission_mode=yolo`；
9. 闲时队列不落盘、无自动消费、无 workspace/model/timeout，只有测试调用 `RunNextOffPeak`，
   且空权限默认 `yolo`；
10. UI/Web/CLI 入口语义分叉，缺少 Update、运行历史、失败重跑、执行通知。

完整差距、目标模型与分阶段方案见 [automation-parity-spec.md](automation-parity-spec.md)。

### 5.1 问题证据

- `internal/agent/runtime.go`：`autoSched.Start(ctx)` 在 `SetRunner(runtime.runAutomationTask)`
  之前执行；启动窗口内到期的任务会走 nil runner 并落到失败分支，装配顺序造成的误判不能被
  当成真实业务失败。
- `internal/automation/store.go`：以内存 map 为权威并同时写 SQLite/JSON；没有 run 台账、
  认领条件或跨进程互斥，不能作为多入口调度 owner。
- `internal/automation/scheduler.go`：`Cron` 不参与计算，`Recurring=true` 忽略 `MaxRuns`，
  过期任务无 missed window。
- `internal/automation/offpeak.go`：`RunNext` 仅测试调用；UI 只 Enqueue/List/Cancel。

### 5.2 目标

1. Cron 到期 / 手动 Trigger 真的执行一轮 Agent，结果写入 `LastOutput` / `LastError`。
2. 闲时队列有明确的消费入口（手动 + 空闲自动），执行结果可查。
3. 执行不再阻塞调度心跳；同一任务不并发；`Close` 能取消所有运行。

### 5.3 设计

> 以下为 2026-11-18 的历史草案，只用于理解当时的实现路径；其中“每个 Runtime 自己 Start、
> 内存 running map、OffPeak 继续内存态”已被 2026-11-25 复查否决。当前目标模型以
> [automation-parity-spec.md](automation-parity-spec.md) §4 为准。

**TaskRunner 注入**：

```go
// automation
func (s *Scheduler) SetRunner(r TaskRunner)
func (s *Scheduler) SetMaxConcurrent(n int) // 默认 1
```

`Runtime.NewRuntime` 在构造完 `TurnLoop` 后注入：

```go
autoSched.SetRunner(func(ctx context.Context, a *automation.Automation) (string, error) {
    return r.runAutomationTurn(ctx, a)
})
```

**独立执行循环**：不要让 Cron 与 UI 共用 `TurnLoop.turnMu`，否则定时任务会阻塞用户输入，
或反过来被长时间用户轮次阻塞。为每次自动化执行构造 detached loop：

```go
func (r *Runtime) newDetachedLoop() *loop.TurnLoop {
    return loop.NewTurnLoop(r.Registry, r.ModelClient, loop.TurnLoopOptions{
        MaxSteps:      r.maxSteps(),
        BudgetOpts:    r.budget(),
        WorkspacePath: r.workspacePath,
        SkillsPrompt:  r.SkillReg.FormatSkillsPrompt(),
        Permission:    r.PermissionCheckerFor(ModeFromAutomation),
        // 不带 UI callbacks
    })
}
```

**会话归属**：每个 Automation 持久化一个 `SessionID`（旧任务为空则创建）：

- 标题：`自动化 · <Title>`；
- 首次执行前 `CreateSessionWithProject(workspace, title, "", "")`；
- 每次执行 `LoadSession` → `ExecuteTurn(prompt, sess.Messages)` → `SaveSession`；
- 结果取最后一条 assistant 文本，截断到 64KB 写入 `LastOutput`。

**并发与超时**：

- `CheckAndRunDue` 改为：筛出 due 任务 → 每个任务 `go s.runOne(ctx, a)`；
- `running map[string]struct{}` 防重入；同一任务正在运行则跳过本次触发并记录；
- 单任务超时默认 15 分钟（可配），超时取消并写 `LastError = "timeout"`；
- `Stop` 等待所有运行中的任务退出（`WaitGroup`），再保存 store。

**数据模型**（`internal/automation/types.go`）：

```go
type Automation struct {
    // 现有字段...
    PermissionMode string `json:"permission_mode,omitempty"`
    WorkspacePath  string `json:"workspace_path,omitempty"`
    SessionID      string `json:"session_id,omitempty"`
    TimeoutMinutes int    `json:"timeout_minutes,omitempty"`
}
```

`CreateOptions` 同步增加；工作区与权限模式由宿主（UI/会话上下文）注入，`CronCreate` 不得
继续接受模型自填的 `permission_mode`。

**OffPeak 消费**：

- `Runtime.RunNextOffPeak(ctx)`：调 `queue.RunNext`，runner 内部用 detached loop + 新会话
  （标题 `闲时 · <Title>`），结果写回 task；
- 触发方式 v1：
  1. 看板「运行下一个」按钮；
  2. 每轮 UI 对话结束后，如果队列非空且 `!IsStreaming`，自动消费一个（延迟 1s 防抖）；
- 队列持久化：内存态只是当前实现，不是目标；至少迁移到 `~/.cofellow/offpeak` 的事务存储，
  并在重启时恢复中断任务。是否与 `automations` 同库由 owner 方案统一决定。

### 5.4 事件顺序

```
ticker(5s) → CheckAndRunDue
  → 遍历 due / !running
  → go runOne:
       mark running
       load/create session
       loop.ExecuteTurn (detached, permission)
       save session
       LastOutput/LastError, RunCount, NextRun
       unmark running
       notify UI (RefreshFromAgent)
```

失败要区分“派发失败”和“业务执行失败”：派发失败按退避重试并在上限后按一次性/循环收口；
业务执行失败则按运行结果记录，不能让调度器每 5s 重复跑同一任务。

### 5.5 验收

1. 创建 1 分钟后触发的一次性任务，注入 fake model → 到期后 `RunCount=1`、
   `Status=completed`、`LastOutput` 含回复、会话文件存在；
2. 任务执行中再次到期 / 手动 Trigger → 不重入，记录跳过原因；
3. runner 返回错误 → `LastError` 有值，`Status=failed`，不阻塞 ticker；
4. `Runtime.Close` 时正在运行的任务被取消，进程退出不挂起；
5. OffPeak `RunNext` 后状态 `completed` 且输出可读；
6. UI 的「立即运行」不再出现 "no runner attached"。

---

## 6. P1-1 上下文压缩

### 6.1 问题证据

`internal/core/context/compact.go`：

- `Microcompact` 仅把旧工具结果替换成 marker；
- `EnforceBudget` 仍超预算则保留头尾、丢中间并插入提示；
- 无模型总结、无 reactive compact、无工具结果大小上限。

风险：长任务丢关键上下文；或触发模型 400（当前只能提示用户重试）。

### 6.2 目标

1. 自动 compact：估算超过阈值时，用当前模型总结中段历史，保留系统提示与最近交互；
2. reactive compact：模型返回 context 超限错误时，压缩一次并重试当前 step（每 step 最多一次）；
3. 工具结果预算：单条结果超过 100KB 截断并附提示；后续可落 artifact 文件；
4. 手动 `/compact`（CLI/UI）走同一压缩函数。

### 6.3 接口

```go
// core/context
type Summarizer interface {
    Summarize(ctx context.Context, messages []types.ModelMessage) (string, error)
}

type Compactor struct {
    Summarizer Summarizer
    Budget     BudgetOptions
}

// 返回压缩后的历史；保证：
// - 保留 history[0] 的 system（若有）
// - 保留最近 KeepRecentTurns 轮完整消息
// - 不产生悬空 ToolResult / ToolCall
// - 摘要以 system message 形式插入（带固定 marker，便于幂等判断）
func (c *Compactor) Compact(ctx context.Context, history []types.ModelMessage) ([]types.ModelMessage, bool, error)
```

`Summarizer` 由 `agent.Runtime` 用当前 `ModelClient` 实现：

```go
type modelSummarizer struct{ client loop.ModelClient }
func (s modelSummarizer) Summarize(ctx, msgs) (string, error) {
    // 构造独立请求：无 tools、system=摘要指令、user=待压缩历史
}
```

`TurnLoopOptions` 增加 `Compactor *context.Compactor`；`loop` 在每步
`EnforceBudget` 之后调用 `Compact`。压缩失败 → 回退到 `EnforceBudget` 并继续，
不能因压缩失败中断用户轮次。

### 6.4 摘要格式

固定结构，便于后续 prompt 稳定命中缓存：

```
## Conversation Summary
- Goal: ...
- User constraints / decisions: ...
- Files and symbols touched: ...
- Completed work: ...
- Remaining work / open questions: ...
- Important tool outputs (verbatim excerpts): ...
```

要求：

- 摘要消息 role=`system`，独立于原始 system prompt，追加在其后；
- 摘要内容包含「哪些消息被压缩」的时间范围，便于调试；
- 压缩后再次触发时，先合并旧摘要再总结，不要叠加多段摘要。

### 6.5 reactive compact

`model.APIError` 400 且 body 命中 `context|token|length|too long` 时：

1. 标记本 step `compacted=true`；
2. 调 `Compact`（target 为预算的 60%）；
3. 重新请求同一 step，不追加 assistant 消息；
4. 再次失败 → 返回原错误（UI 现有「上下文超出模型限制」提示保留）。

### 6.6 工具结果预算

在 `scheduler.runSingleTask` 返回后：

```go
const MaxToolOutputBytes = 100 * 1024
```

- 超限：保留头部 60KB + 尾部 30KB，中间插入
  `\n\n[... truncated N bytes; full output omitted ...]\n\n`；
- v1 不做 artifact；P2 再落 `~/.cofellow/artifacts/<session>/<callID>.txt` 并在结果里给路径；
- 截断发生在广播 `OnToolEnd` 之前，UI 看到的就是模型看到的。

### 6.7 验收

1. 构造超预算历史 → `Compact` 后 token 下降、system 与最近轮保留、工具调用闭合；
2. 摘要请求失败 → 回退 `EnforceBudget`，轮次继续；
3. 400 context 错误 → 压缩一次并重试成功（fake model 第二次返回正常）；
4. 连续两次压缩后历史中只有一段摘要；
5. 110KB 工具输出 → 结果 ≤100KB 且含截断标记；
6. 压缩后 `read` 的文件状态、Edit 前置读 tracker 不被清空（压缩不动 tracker）。

---

## 7. P1-2 Hooks

### 7.1 范围（v1）

只做用户级 hooks（`~/.cofellow/hooks.json`），不做 workspace hooks 的信任审批。
事件：`SessionStart`、`UserPromptSubmit`、`PreToolUse`、`PostToolUse`、`PostToolUseFailure`、`Stop`。

### 7.2 配置

```json
{
  "hooks": {
    "PreToolUse": [
      {"matcher": "bash|write", "command": "~/.cofellow/hooks/guard.sh", "timeoutSec": 10}
    ],
    "PostToolUse": [
      {"matcher": "edit", "command": "gofmt -w \"$ZCODE_FILE\"", "timeoutSec": 30}
    ]
  }
}
```

Runner 约定：

- stdin：JSON 事件对象（`event`, `sessionId`, `toolName`, `toolInput`, `toolOutput`, `cwd`）；
- stdout：可选的 JSON 决策：
  `{"decision":"allow|ask|deny","reason":"...","updatedInput":{...},"additionalContext":"..."}`；
- 退出码非 0 且无 JSON → 视为 `deny`（PreToolUse）或记录 warning（PostToolUse）；
- 超时按 deny 处理，并写日志；
- 环境变量注入 `ZCODE_TOOL_NAME` / `ZCODE_SESSION_ID` / `ZCODE_CWD`。

### 7.3 接入点

| 事件 | 触发位置 | 结果处理 |
| --- | --- | --- |
| SessionStart | `loop.ExecuteTurnWithContent` 装配 system 后（每轮首次） | `additionalContext` 追加到 system |
| UserPromptSubmit | 追加用户消息后、模型请求前 | `deny` → 本轮直接返回拒绝文本；`additionalContext` 作为 system note |
| PreToolUse | permission.Check 之后、执行之前 | `deny` → 生成拒绝 ToolResult；`updatedInput` → 重新走 permission.Check 一次 |
| PostToolUse | 工具成功结算后 | `additionalContext` 追加到 ToolResult 文本尾部 |
| PostToolUseFailure | 工具失败结算后 | 同上；可改写错误提示 |
| Stop | 模型 text-only，即将收口前 | `decision=continue` 且 reason 非空 → 追加 user 消息继续，最多 3 次 |

注意：PreToolUse 的 `updatedInput` 必须重新做权限判定，不能绕过 P0-1。
Hook 不允许把 deny 改成 allow（只能收紧）；用户显式规则仍优先。

### 7.4 验收

1. PreToolUse 返回 deny → 工具不执行，历史有拒绝结果；
2. updatedInput 改动命令 → 权限层按新命令重新判定（危险命令仍 ask/deny）；
3. PostToolUse 失败/超时不影响工具结果；
4. Stop 返回 continue 两次后第三次仍拒绝 → 最多续 3 次后收口；
5. hook 不存在 / 不可执行 → 记录 warning，不阻塞轮次（fail-open）；
6. hook 配置文件损坏 → 启动日志告警，按无 hook 运行。

---

## 8. P1-3 运行中 steering

### 8.1 现状

流式中提交的消息进入 `QueuedPrompts`，本轮结束后才发送（`internal/ui/composer_queue.go`）。

### 8.2 目标

用户可以在不中止当前轮的前提下，把补充指令插入当前轮，模型在下一个文本边界看到它。

### 8.3 设计

`TurnLoop` 增加：

```go
func (l *TurnLoop) Steer(content types.ModelMessageContent) error
```

内部 `steerMu` + `pendingGuides []types.ModelMessageContent`。插入点：

1. 每次工具批次结果写回历史后、下一次模型请求前；
2. 模型返回 text-only 且存在 pending guide 时：不结束轮次，追加 assistant 文本 +
   `RoleUser` guide，继续循环；
3. 轮次结束/出错时清空 pending。

顺序：FIFO；同一时间多条的合并为一条 user 消息（用 `\n\n` 连接），避免连续 user 消息。

UI：

- 排队项增加「插入当前轮次」按钮，调用 `app.TurnLoop.Steer` 并从队列移除；
- 流式中直接回车仍默认排队（保持现有行为，避免误触）；
- 插入成功状态提示「已插入当前轮次」。

约束：

- 已被模型消费的 guide 不能撤回；
- guide 输入也走权限？不涉及工具，只作为用户消息；
- `StopCurrentTurn` 后 guide 丢弃。

### 8.4 验收

1. 模型第一步调用工具，第二步前插入 guide → 第二次请求历史含该 guide；
2. 模型 text-only 收口时插入 guide → 本轮继续，模型能看到；
3. 轮次结束后 pending 清空，下一轮不会重复注入；
4. 多条 guide 保序。

---

## 9. P1-4 中断闭合与落盘

### 9.0 当前实施进度（2026-11-19）

已完成（内核 + UI）：

- `loop.ErrInterrupted` + `interruptErr(ctxErr)`：取消同时保留 `context.Canceled`
  （双 `%w`），既能让 UI 判断「用户停止」，也不破坏既有 `errors.Is` 判断；
- `scheduler.ExecuteCalls`：任何中断路径都为**未结算**的调用补齐
  `Output = "[interrupted by user]"`；并发批次结束后再检查一次 `ctx.Err()`
  （旧实现只查批次入口，批次内被打断会返回 nil error，把中断当正常结束）；
- `loop` 在 `schedErr` 分支先写 ToolResult 再返回错误；`appendToolBatch` 对
  「结果切片短于调用列表」兜底为中断结果，保证 ToolCall/ToolResult 数量闭合；
  已结算但输出为空的调用写中性占位 `(no output)`，**不得**复用中断文案
  （静默命令是成功的，写成中断会让用户看到没发生的打断，见 2026-12-04 修复）；
- `chat.go`：`errors.Is(err, loop.ErrInterrupted)` 时写回 `newHistory`、追加
  `[Request interrupted by user]` 标记，并把已收到的半轮正文留在屏上（不清空）。

验收：

- `internal/tools/scheduler/interrupt_test.go`（`-race`、`-count=3`）；
- `internal/ui/interrupt_persist_test.go`：已验证「移除落盘分支后立即失败」，
  测试真实有效。

遗留（未在本轮处理，属既有问题）：`View()` 无锁读 `app.IsStreaming`
（`chat.go` 第 469 行）与执行协程 defer 写入该字段并发；
HEAD 上同样存在，不是本次改动引入。

### 9.1 已验证问题

1. `scheduler.ExecuteCalls` 在批次开始处遇到 `ctx.Done()` 直接 `return results, ctx.Err()`，
   后续调用对应的 `ExecutionResult` 只有零值；`loop` 在 `schedErr` 分支只广播
   `OnToolEnd`，**不写 ToolResult**；
2. `chat.go` 错误分支不保存历史，取消后的部分输出全部丢失；
3. `StopCurrentTurn` 在 goroutine 退出前把 `IsStreaming=false`。

### 9.2 修复

**统一错误类型**（`internal/core/loop`）：

```go
var ErrInterrupted = errors.New("turn interrupted by user")
```

ctx 取消路径返回 `fmt.Errorf("%w: %v", ErrInterrupted, ctx.Err())`；
其他错误保持原样。

**调度器结果闭合**：

- `ExecuteCalls` 遇到 ctx 取消时，为**剩余所有调用**填 `ExecutionResult`：
  `Output = "[interrupted by user]"`，`Error = ctx.Err()`；
- `loop` 无论 `schedErr` 是否为 nil，都为每个 ToolCall 追加一条 ToolResult，
  再返回错误；广播 `OnToolEnd` 一一对应。

**UI 落盘**：

- 错误分支如果 `errors.Is(err, loop.ErrInterrupted)`：
  - `sessionAtStart.Messages = newHistory`；
  - 追加一条 `RoleUser` 文本 `[Request interrupted by user]`；
  - 保存会话；
  - 助手消息标记为「已停止」而不是失败卡（不显示重试按钮之外的错误详情）。
- 其他错误保持不落盘（避免半截协议历史）。

**停止语义**：

- `StopCurrentTurn` 只调用 cancel + 设置 `StatusMessage="Stopping..."`，不直接清 `IsStreaming`；
- `IsStreaming` 由执行 goroutine 的 defer 清空；
- 输入框在 `IsStreaming` 期间提交 → 入队（现有行为）。

### 9.3 验收

1. 工具执行中取消 → 每个 ToolCall 都有 ToolResult，历史可安全序列化；
2. UI 取消后会话 JSON 含部分历史与中断标记，重新打开可见；
3. 取消后立刻发新消息 → 不卡在 turnMu（旧轮已返回）；
4. `StopCurrentTurn` 后 `IsStreaming` 在 goroutine 退出时才变 false（用测试断言时序）；
5. 非取消类错误不落盘半截历史。

---

## 10. P1-5 子代理治理

### 10.1 现状问题

- `Agent` 元数据 `ReadOnly:false` → 调度器串行，多个子代理不能并行；
- 后台 `context.Background()`，不可取消；
- 子代理执行过程不镜像到父 UI；
- 子代理与父级共用同一个 `ModelClient` 实例，其 `StreamHandler.OnText` 直连父界面，
  子代理正文会混进主对话的 assistant 文本（流式污染）；
- `SendMessage` 在 Running 时直接报 busy；
- 无 `TaskOutput` / `TaskStop`，无实例清理上限。

### 10.2 设计

**并发分类**：在 `tools` 增加可选接口（已实现于 `internal/tools/call.go`），调度器优先读取：

```go
type CallClassifier interface {
    ClassifyCall(input json.RawMessage) (readOnly, concurrentSafe bool)
}
```

`AgentTool` 实现：

- `subagent_type == "explore" | "code-search"` → `true, true`；
- `general-purpose`（可能写文件）→ `false, false`；
- `run_in_background=true` → 视为 `true, true`（父轮只负责启动）。

**调用 ID 透传**：调度器在分发每个任务前把 `ToolCall.ID` 放进 ctx
（`tools.ContextWithCallID`）。子代理据此把实例关联回「是哪一次 Agent 调用派生的」，
UI 才能在工具卡进入 Running 的瞬间挂上子代理进度。注意这不与流归属冲突：
调用 ID 描述「谁派生了我」，流归属描述「我的 token 该发给谁」。

**流归属**：父轮次与子代理共用同一个 `ModelClient`，其 `StreamHandler.OnText`
直连主界面。子代理执行时必须标记归属，否则它的每个 token 都会被追加到父界面
的 assistant 正文（表现为主对话凭空冒出子代理内容）。实现：

- `types.WithStreamScope(ctx, agentID)` / `types.StreamScope(ctx)`；
- `StreamHandler.emitText/emitReasoning` 按 scope 分派到
  `OnScopedText/OnScopedReasoning`（为 nil 时丢弃，**不回退**到 `OnText`）；
- 最终报告仍通过工具输出回到父上下文，不依赖流回调。

**生命周期**：

- `Manager` 持有 `baseCtx` / `cancel` / `wg` / `instances`；
- `Spawn` 的后台协程使用 `context.WithCancel(baseCtx)`，实例保存 cancel；
- `Close()`：cancel 所有实例并等待；
- `Runtime.Close()` 调用 `SubagentMgr.Close()`；
- 实例上限默认 16，超出拒绝并提示 `TaskStop` 清理；完成实例保留最近 50 个。

**事件镜像**：

- child loop 增加 `OnText(agentID, chunk)` / `OnToolStart/End(agentID, ev)` 回调；
- `Manager` 暴露 `SetObserver(func(SubagentEvent))`；
- UI 在消息流里渲染一张子代理卡（状态、步数、最近工具、最终报告），
  默认折叠，不把子代理全文灌进父上下文。

**SendMessage**：

- Running 时把消息放入 child loop 的 steer 队列（复用 P1-3），返回「已插入」；
- 已完成后调用 `SendMessage` 会加载 child 历史并新开一轮（现状）。
- `TaskOutput(agent_id)`：返回当前状态 + 最近输出 + 最终报告，不阻塞；
- `TaskStop(agent_id)`：cancel 实例，状态 `killed`，错误 `stopped by model`
  （停止者记在实例上，killed 通知据此写 `was stopped by CoFellow`；用户在活跃
  胶囊里点停止则记 `user`，通知写 `was stopped by user`，两者都要回投父会话）。

**工具元数据**：`Agent` 保持 `RequiresUserInteraction:false`；子代理内部工具的权限由
child loop 的 Checker 决定；v1 子代理继承父模式，但只能收紧不能放宽（explore 固定只读）。

### 10.3 验收

1. 一次返回 2 个 explore Agent → 并行执行（耗时 < 串行）；
2. general-purpose Agent 与 write 同批 → 串行且顺序正确；
3. 后台 Agent 可被 `TaskStop` 取消，`Runtime.Close` 不泄漏 goroutine；
4. 子代理执行中父 UI 能收到工具事件与状态；
5. Running 时 `SendMessage` 返回已插入，模型在下一个边界看到；
6. 实例超过上限被拒绝，完成后可清理；
7. 子代理流式输出不进入父对话正文（只出现在子代理卡里）。

### 10.4 展示规格（子代理卡）

**一张卡，两种来源**：`Agent` 工具卡与子代理执行其实是一件事，UI 不能再出两张卡。

| 元素 | 内容 | 来源 |
| --- | --- | --- |
| 图标 | `lucide.Bot()`；运行中换成 `LoaderCircle` | 状态 |
| 标题 | `description`（模型给的 3–5 词任务名）；为空回退 `Agent` | 工具入参 |
| 类型徽标 | `general-purpose` / `explore` / `code-search` | 工具入参 |
| 状态徽标 | `Pending` / `Running` / `Success` / `Failed` | 工具事件 + 子代理事件 |
| 步数 | `2/15` 形式（分母是提醒阈值，不是硬上限；超过后只显示已跑步数），右侧弱色；仅在 Running 态出现 | 子代理事件 `Step` / `MaxSteps` |
| 最近工具 | 一行 `read internal/ui/chat.go` 弱色等宽，仅 Running 态 | 子代理工具事件 |
| 展开后 | 「任务」提示词摘要 + 「最近活动」滚动列表 + 「最终报告」 | 实例快照 |

**折叠语义**：默认折叠。展开后正文最多 320px 滚动，报告用普通文本（不用
`code.Highlighter`，报告不是源码）。子代理内部的完整对话历史（`History`）**不显示**，
只有父上下文该看到的那份最终报告可见——这和「隔离上下文」的设计意图一致。

**状态归属**：

- 子代理卡的运行态由 `Manager` 的事件镜像驱动（`SubagentEvent`）；
- 工具卡自身的 `Success/Failed` 仍来自 `OnToolEnd`（父轮看到的工具结果）；
- 两者必须一致：后台启动时工具立刻 Success（父轮只负责派生），子代理卡继续
  Running 到真正结束；同步执行时两者在同一时刻结算。

**侧栏**：`openToolInSidePane` 对 `Agent` 打开「子代理」Tab（`SidePaneTabSubagent`），
不复用 Terminal Tab——terminal 卡渲染器会按 `$` 前缀着色行文本，报告内容会被误判成命令。

---

## 11. P2 能力补齐

### 11.1 P2-1 工具集

按使用频率分批：

| 批次 | 工具 | 说明 | 验收 |
| --- | --- | --- | --- |
| B1 | `TodoWrite` / `TodoRead` | 会话级待办；UI 已有解析器（`internal/ui/tool_cards.go`） | 增删改查、跨轮保留、UI 卡片 |
| B1 | `TaskOutput` / `TaskStop` | 子代理与后台任务统一（已完成，见 §10.2） | 见 P1-5 |
| B2 | `BashOutput` / `KillShell` + bash `run_in_background` | 进程注册表、输出环形缓冲 | 启动/轮询/杀进程/超时 |
| B2 | `WebFetch` | HTTP → 文本，域名与大小限制（已完成：SSRF防御、DOM转Markdown、15m缓存） | 单元测试全覆盖通过 |
| B3 | `WebSearch` | 需要供应商配置，暂缓 | 待决策 |
| B3 | `NotebookEdit` / 工作流 / rewind | 单机版优先级低 | 待排期 |

每个工具必须正确声明 `ReadOnly` / `Destructive` / `ConcurrentSafe`，
调度器的并发判定完全依赖元数据。

### 11.2 P2-2 读改写不变式

- `SessionFileTracker` 的 key 改为 `filepath.Abs + Clean`；`ResolvePath` 后统一注册；
- `write` 对已存在文件要求先读（与原版一致）；新建文件不要求；
- `edit` / `write` 执行前校验 `mtime + size` 与读取时一致，不一致返回「文件已被外部修改，请重新读取」；
- `read` 记录 `(path, offset, limit, mtime, size)`，相同参数且文件未变 → 返回
  `"file unchanged since last read"` stub；
- tracker 生命周期 = 会话，而不是 TurnLoop；切会话/工作区时清空（`Runtime.SetWorkspace` 也要清）。

### 11.3 P2-3 会话恢复与推理持久化

- `ModelMessage` 增加 `Reasoning string`（`json:"reasoning,omitempty"`）；
- 流式 reasoning 在轮次结束时写入对应 assistant 消息；provider 请求构造时**忽略**该字段
  （Anthropic thinking 的签名块暂不支持回放）；
- `hydrateMessagesLocked` 恢复 `ReasoningOpen` 内容；
- 会话 JSON 旧数据无该字段，读取兼容。

### 11.4 P2-4 事件溯源（待决策）

现状：`types.SessionEvent` 定义但全仓库无使用；`AGENTS.md` 铁律 3 要求
`reduce(transcript) ≡ reduce(events)`。

两个选项：

- **A（推荐，v1）**：修订铁律，明确「会话快照是唯一事实源，事件日志仅用于审计/回放」；
  实现 append-only `events.jsonl`，写入 turn/tool/usage 事件，不参与状态恢复。
- **B**：完整事件溯源，`SessionProjection` 由 reducer 生成；工作量大，单机版收益低。

在决策前不要新增依赖 `SessionEvent` 的业务逻辑。

### 11.5 P2-5 模型客户端

- 重试：默认 8 次，2s 起指数退避 + jitter，上限 60s；可通过 config 覆盖；
- `finish_reason == "length"`：追加一条 user 消息「Continue exactly where you left off」，
  合并文本，最多 3 次；仍截断则返回当前文本并标注；
- 执行模型 fallback：配置 `selection.fallbackModelID`，仅对 provider/network 归因失败生效；
- 断流恢复（mid-stream）：v2，先记录待决策。

### 11.6 P2-6 MCP 动态刷新

- `mcp.Client` 处理 `notifications/tools/list_changed`，标记 dirty；
- 每轮开始前 `Runtime.RefreshMCPTools(ctx)`：dirty 时重新 `ListTools`，
  `Registry.Replace` 新增/更新，移除消失的工具（需 Registry 支持按来源删除）；
- 设置页 MCP 编辑（P2，单独 spec）。

---

## 12. 实施顺序与里程碑

依赖关系：

```
M1  P0-3（状态机自愈）
    └→ P0-1（权限层）→ P0-2（Plan 闸门）
                     └→ P0-4（自动化骨架；完整语义见 automation-parity-spec.md）
M2  P1-1（压缩）
    P1-2（Hooks，依赖 P0-1）
M3  P1-4（中断闭合）→ P1-3（steering）
    P1-5（子代理，依赖 P1-4 的 ToolResult 闭合）
M4  P2-1 → P2-2 → P2-3 → P2-5 → P2-6
    P2-4 待决策
```

建议每个里程碑单独 PR，PR 描述按仓库要求写背景、设计意图、修改前后行为与回归验证。

### M1（P0，先做）

1. `P0-3` 状态机自愈 + 回归测试（最小改动，先止血）；
2. `P0-1` permission 包 + config + loop/scheduler 接线 + UI 审批卡 + CLI；
3. `P0-2` Plan 闸门 + Exit 阻塞；
4. `P0-4` runner 注入 + detached loop + 异步调度 + OffPeak 消费（2026-11-18 已完成的部分）；
   调度 owner、cron、run 台账与生命周期以 `automation-parity-spec.md` 为准。

### M2

5. `P1-1` Compactor + reactive + 工具结果预算；
6. `P1-2` hooks 包 + 6 个事件接入。

### M3

7. `P1-4` ErrInterrupted + 结果闭合 + 中断落盘；
8. `P1-3` Steer + UI 插入按钮；
9. `P1-5` 子代理并发/取消/镜像/TaskOutput。

### M4

10. 工具集 B1/B2；
11. 读改写不变式；
12. reasoning 持久化、模型重试/续写、MCP 刷新。

---

## 13. 测试与验收矩阵

| 层 | 范围 | 入口 |
| --- | --- | --- |
| 单测 | permission 矩阵、plan 阻塞、machine 自愈、scheduler 取消闭合、compact 边界、hooks 决策、steering 顺序 | `CGO_ENABLED=0 go test ./internal/core/... ./internal/tools/...` |
| 集成 | loop + scheduler + fake broker/model；automation runner；中断落盘 | `go test ./internal/agent/... ./test/...` |
| E2E | guarded 审批、plan 拦截、cron 真执行、steer 注入 | `go test ./test/e2e/...` |
| UI 手测 | 审批卡、PlanCard 阻塞、队列插入、停止状态 | `pnpm` 无关；`go run ./cmd/app` |

测试约定：

- 不新增 App 业务单测（仓库规则），编排层单测属于 core/runtime，允许且必须补；
- 所有阻塞路径必须有 ctx 取消测试，防 goroutine 泄漏；
- 所有拒绝/取消路径必须断言「ToolCall 与 ToolResult 数量一致」；
- 测试使用 fake model，不依赖真实 API Key。

---

## 14. 开放决策

| 编号 | 问题 | 选项 | 建议 |
| --- | --- | --- | --- |
| D1 | 新安装默认模式 | `yolo` / `guarded` | `guarded`；老配置无字段也迁到 guarded，但 UI 需明确提示危险命令会询问 |
| D2 | 会话 always-allow 是否持久化 | 内存 / 会话 JSON | v1 内存，v2 再评估 |
| D3 | OffPeak 队列是否落盘 | 内存 / JSON | v1 内存；若用户抱怨重启丢失再做 |
| D4 | 自动化是否独立模型客户端 | 共享 / 独立 | 共享 ModelClient，独立 TurnLoop；避免 turnMu 互相阻塞 |
| D5 | 事件溯源 A/B | 审计日志 / 全量 reducer | A；同时修订 AGENTS.md 铁律 3 |
| D6 | 子代理默认能否并行写 | 否 / 是 | 否；只有 explore/code-search 并行，general-purpose 串行 |
| D7 | reasoning 是否回放给模型 | 否 / 是 | 否；只做 UI 恢复，避免 Anthropic 签名块问题 |

---

## 15. 原版参考索引

仅列定位用文件（原版 TypeScript 在 `apps/zcode-cli/packages/core/src`）：

- 主循环：`runtime/methods/turn-loop.ts`、`runtime/methods/turn-model-step.ts`、`runtime/methods/turn-stop.ts`
- 状态机：`agent/turn-state.ts`
- 权限：`tool/executor/permission-flow.ts`、`permission/service.ts`、`permission/plan-mode-policy.ts`
- Hooks：`hooks/runner.ts`、`hooks/configured-runner.ts`、`contracts/src/hooks/index.ts`
- 压缩：`compact/policy.ts`、`compact/microcompact.ts`、`runtime/methods/compact-active.ts`
- 工具调度：`tool/scheduler.ts`、`tool/executor/batch-runner.ts`、`tool/executor/call-runner.ts`
- 流式/中断：`adapters/src/model/streaming-tool-call-assembler.ts`、`runtime/methods/interrupt-marker.ts`
- Steering：`runtime/methods/steering.ts`、`runtime/methods/turn-guide-drain.ts`
- 子代理：`runtime/methods/subagent.ts`、`subagent/runner.ts`、`tool/handlers/agent.ts`
- 会话恢复：`runtime/methods/resume.ts`、`agent/session-history-hydrator.ts`

---

## 16. 变更记录

| 日期 | 变更 |
| --- | --- |
| 2026-11-18 | 初版：差距清单、P0/P1/P2 设计、里程碑与验收矩阵 |
| 2026-11-18 | P0-3 已完成：`ExecuteTurnWithContent` 入口自愈 + 4 个回归测试（`internal/core/loop/turn_recovery_test.go`） |
| 2026-11-18 | P0-1 核心完成：`core/permission` + config + loop 预检 + Runtime 装配；UI 审批卡待接（见 §2.0） |
| 2026-11-18 | P0-2 核心完成：ExitPlanMode 阻塞审批/驳回回归/方案落盘/授权回落；Plan 只读闸门待 Broker（见 §3.0） |
| 2026-11-18 | P0-4 骨架完成：runner 注入、异步防重入、Stop 取消、per-automation 会话、OffPeak 消费入口（见 §5.0） |
| 2026-11-25 | P0-4 复查修正：自动化仍为半成品，调度 owner、cron、run 台账、生命周期、归档、工作区、执行轮工具面与闲时队列未完成，详见 `automation-parity-spec.md` |
| 2026-11-26 | 配置文件外部改写热重载：`config.ConfigWatcher`（800ms 轮询 + 字节哈希 + 意图哈希两级）+ `Runtime.ApplyConfig`（按 diff 重建客户端/权限/记忆/搜索），`main.go`/`cmd/app`/`cmd/web`/`cmd/cli` 全部接线。详见 `docs/config/settings-spec.md` §13 |
