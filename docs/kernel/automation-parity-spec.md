# Go 自动化能力对齐规范（对照原版 ZCode）

> 日期：2026-11-25 ｜ 范围：`apps/zcode-go`（Desktop / Web / CLI 共享内核）｜ 状态：**后端已实施，A18 已完成，A19 部分完成**（2026-12-09 复核）
>
> 关联文档：[agent-orchestration-parity-spec.md](agent-orchestration-parity-spec.md)（P0-4 总索引）、
> [gateway-multi-device-spec.md](gateway-multi-device-spec.md)（会话归属与回投）、
> [web-api-spec-and-progress.md](../web/web-api-spec-and-progress.md)（Web 契约）、
> [ui-reference/09-automations-plugin-store.md](../ui/ui-reference/09-automations-plugin-store.md)（原版 UI 参考）、
> 原版产品规则 `docs/automation-*.md`、`docs/ui/scheduled-tasks-main-view.md`。
>
> 本文是 Go 版「定时任务 + 闲时任务」追平原版的唯一实施索引。原版 TypeScript 文档描述的是
> 跨端产品语义，不能直接当作 Go 已实现证据；完成一项后在这里补源码位置和验收证据。
>
> **2026-11-27 更新**：A0–A17、A20、A22–A24 的后端语义已落地（见 §10 实施记录）。
> A18（原生 mygo UI）已于 2026-11-27 完成：列表卡片 + 编辑页（设置/历史）+ 状态筛选 +
> 闲时任务页，旧的「新建弹窗」两条入口已删除。
>
> **2026-12-09 复核**：A19（Web 管理页）已从「待实施」变为**部分完成**——
> `web/src/features/Automations/index.tsx` 已有列表、状态排序、启停（`toggleAutomation`）、
> 删除、新建弹窗与错误横幅；仍缺**编辑页**与**运行历史**（`updateAutomation` /
> `getAutomationRuns` 在前端 API 里已封装，页面尚未消费），也未接 `runAutomationNow` /
> `restartAutomation`。

---

## 0. 结论

Go 版自动化目前是**可演示的半成品**，不是生产可用的调度系统：

- 能创建、列出、暂停、删除、立即运行，并且能真正跑一轮 Agent；
- 但「什么时候跑、跑几次、失败怎么办、重启后算什么、结果归谁、并发多少」这些自动化核心
  语义大部分未定义或未实现；
- Web、原生桌面 UI、CLI 三条入口已经出现语义分叉，且都是直接读写同一个进程内 Scheduler；
- `docs/status/PROGRESS.md` 的 M8/M9「100% 完成」只代表最初骨架与存储层跑通，不代表自动化能力完成。

结论：**不能再按“已经完成、只差 UI”推进**。必须先收口调度所有权与任务派发语义，再补 UI
运行历史、编辑和闲时消费。否则每增加一个入口都会继续放大重复执行和状态分叉。

---

## 1. 差距总索引

优先级：P0 = 会重复执行、丢任务、投错会话或破坏数据；P1 = 与原版核心产品语义不一致；
P2 = 体验与管理能力补齐。

| ID | 优先级 | 能力 | Go 当前事实 | 目标语义 | 状态 |
| --- | :---: | --- | --- | --- | :---: |
| A0 | P0 | 调度所有权 | 每个 Runtime 各建一份 Store/Scheduler 并 `Start`，但都指向同一数据目录 | 一个数据目录只有一个调度 owner | 已完成 |
| A1 | P0 | 持久化与并发安全 | SQLite + JSON 双写；进程内 map 为权威 | 只以事务数据库为权威，多入口可安全认领 | 已完成 |
| A2 | P0 | Cron 真实语义 | `Cron` 字段只保存不计算，全部退化为 interval | 五段 cron + 自定义规则统一计算 | 已完成 |
| A3 | P0 | 运行台账与幂等 | 只有单任务最后状态，没有 run 记录 | `runId` 台账、认领、重试、幂等结算 | 已完成 |
| A4 | P0 | 错过窗口 | 重启后把任意过期任务立刻补跑 | 宽限内执行；超出窗口记 skipped；一次性任务终态 | 已完成 |
| A5 | P0 | 生命周期 | `MaxRuns`/`Recurring`/`Status` 相互覆盖 | 定义、调度、执行、派发四层状态分离 | 已完成 |
| A6 | P0 | 归档联动 | 归档会话不暂停绑定任务，也不会重建执行会话 | 归档暂停绑定任务；恢复后按规则重建 | 已完成 |
| A7 | P0 | 会话归属 | Web API 可直接提交 `origin_session_id`；绑定到已归档旧会话时仍可继续写入 | 归属只由宿主身份注入，且执行前复核会话有效 | 已完成 |
| A8 | P0 | 工作区绑定 | 任务保存 `WorkspacePath`，执行仍用 Runtime 当前工作区 | 派发按任务快照工作区执行 | 已完成 |
| A9 | P0 | 执行轮权限边界 | 执行轮可继续 `CronCreate` 形成递归定时任务 | 执行轮隐藏写工具，只保留 `CronList` 和自暂停 | 已完成 |
| A10 | P0 | 闲时队列 | 纯内存、无自动消费、无持久化、无归档/工作区 | SQLite 队列、自动派发、恢复中断任务 | 已完成 |
| A11 | P0 | 启动窗口与执行工作区 | 调度循环早于 `SetRunner`；自动化工具按全局数据操作，执行仍按 Runtime 默认目录 | 装配完成后才启动；工具按执行 workspace 作用域 | 已完成 |
| A12 | P1 | 创建上限 | 无上限 | 全生命周期合计 20 条，事务内校验 | 已完成 |
| A13 | P1 | 编辑与重跑 | 无 Update API；失败任务无法重排 | 编辑定义、重算下次时间；仅 failed 可 restart | 已完成 |
| A14 | P1 | 运行历史 | 只有 `LastOutput`/`LastError` | 每次 run 的触发、派发、结果、会话可查 | 已完成 |
| A15 | P1 | 模型/权限/思考快照 | 创建参数可带，但执行不固定模型选择 | 首次派发固定，重试复用同一 run 选择 | 已完成 |
| A16 | P1 | 执行中通知 | 结果静默写字段，UI 不刷新 | 执行完成刷新/未读/可选 Bot 回投 | 已完成 |
| A17 | P1 | 并发上限 | 到期任务全部无界起 goroutine | 明确的并发上限与排队策略 | 已完成 |
| A18 | P2 | 原生 UI | 列表 + 编辑页（设置/历史）+ 状态筛选 + 卡片网格 | 列表、编辑页、历史、模板、状态筛选 | 已完成（模板待补） |
| A19 | P2 | Web UI | 仅 CRUD + toggle | 对齐原版管理页与错误反馈 | 部分完成（列表/新建/启停/删除/排序/错误提示已做；编辑页与运行历史未做） |
| A20 | P2 | CLI/工具面 | 只有 Create/List/Delete | 增加 Update、PauseSelf、统一错误码 | 已完成 |
| A21 | P2 | 观测与诊断 | 无结构化调度日志 | 认领/跳过/重试/结算可追踪 | 部分完成 |
| A22 | P0 | 无人值守权限档位 | 模型可通过 `CronCreate`/`OffPeakCreate.permission_mode` 提交 `yolo`；闲时空权限默认也是 `yolo`；Web API 还能直接写 `permission_mode` | 权限档位只能由用户/宿主注入，模型不可提权 | 已完成 |
| A23 | P1 | 来源辨识 | 执行消息没有 automation 来源标记；工具卡不能跳转到任务详情 | 执行轮消息带来源、任务卡直达管理页 | 已完成 |
| A24 | P1 | 闲时任务会话归属 | 每次执行都新建「闲时任务」会话，不绑定创建会话；任务本身不保存 `SessionID` | 会话内创建回原会话，独立任务创建专属会话 | 已完成 |

---

## 2. 原版实现与使用链路（只列当前源码事实）

### 2.1 所有权分层

```text
UI / CLI / Web
      │  管理命令与运行快照
      ▼
AutomationService（领域校验、cron 计算、生命周期重算）
      │
      ▼
AutomationRepo（tasks-index.sqlite，automations + automation_runs）
      ▲
      │  claimDue / claimManualRuns / 结算
Desktop scheduler utility process（只碰数据库，不执行 Agent）
      │  cron-dispatch-request
      ▼
Desktop main
      │  CronRun
      ▼
Workspace Host（resume/create task，sendPrompt，track terminal outcome）
      │
      ▼
Agent runtime / 会话时间线
```

关键源码：

- 领域服务：`packages/services/src/session/automationService.ts`
- 存储与状态机：`packages/services/src/session/automationRepo.ts`
- cron 与 scheduleRule：`packages/services/src/session/automationCron.ts`
- 常驻调度进程：`packages/desktop/src/scheduler/index.ts`
- main 进程管理：`packages/desktop/src/main/desktopCronScheduler.ts`
- Host 派发与终态：`packages/desktop/src/host/index.ts`（`dispatchCronRun`、`trackCronRunOutcome`）
- 会话工具端口：`apps/zcode-cli/packages/bootstrap/src/zcode-protocol/automation-port.ts`
- 工具契约：`apps/zcode-cli/packages/contracts/src/tools/automation.ts`
- 工具处理器：`apps/zcode-cli/packages/core/src/tool/handlers/cron.ts`
- 执行轮工具策略：`packages/services/src/zcode-agent/automationToolPolicy.ts`

### 2.2 原版产品语义

1. **调度规则以 `scheduleRule` 为权威，`cronExpr` 是兼容展示**。分钟间隔从创建/修改时刻锚定，
   不按墙钟刻度提前跑；小时、天、周、月、年也由结构化规则计算。
2. **一次性任务是一个确定目标时刻**。错过目标即终态，不从兼容 cron 推导下一周期。
3. **每次触发都有 `runId` 台账**：定时触发为 `automationId:scheduledAt`，手动触发为
   `automationId:manual:uuid`。认领、派发、结果都围绕 run 幂等结算。
4. **失效窗口不补跑**。启动或休眠恢复后，过期超过宽限的定时触发记 `skipped`，订阅者能看到
   挡住了什么，而不是开机瞬间倾倒一批历史任务。
5. **派发失败按退避重试**，而不是把定时任务直接标成业务失败；达到次数上限后循环任务跳下一轮，
   一次性任务才进入 failed。
6. **手动运行不推进原 cron 节奏**。它走独立 manual run，并占用同一任务的 single-flight 锁，
   防止同一任务并发投递两条 prompt。
7. **会话内创建绑定当前会话**。后续触发恢复/复用该会话；原会话归档时暂停绑定任务，避免一边
   归档一边继续写。
8. **执行轮禁止递归创建自动化**。定时执行轮只保留只读 `CronList` 和只能暂停本轮的
   `CronPauseSelf`；`CronCreate`/`CronUpdate`/`CronDelete` 在执行轮被隐藏并在执行器兜底拒绝。
   定时轮允许派生闲时任务（`OffPeakCreate`）；闲时执行轮反向隐藏 `OffPeakCreate`，并额外隐藏
   `SendMessage` / Workflow 派生能力，避免后台任务自我放大。
9. **创建上限是全局硬边界**。一个本地任务索引最多保留 20 条定义，所有状态都占名额；事务内
   检查，不按 workspace 放宽。
10. **执行结果回到可辨识的会话**。会话内创建的任务回原会话；独立任务创建执行会话；后台完成
    后置未读，不静默丢结果。
11. **无人值守权限来自用户上下文，不来自模型参数**。`CronCreate` 只接受标题、指令与调度；
    权限档位在创建时由宿主/UI 会话快照固化，执行轮不可借此提权。

### 2.3 使用入口

- 侧栏「自动化」/ 会话工具卡「去到定时任务」进入管理主视图；
- 管理页支持创建、编辑、立即运行、暂停/恢复、失败重排、删除、运行历史与跳回会话；
- Agent 通过 `CronCreate` / `CronUpdate` / `CronList` / `CronDelete` 管理当前 workspace；
- 执行轮通过 `CronPauseSelf` 在条件满足时自暂停；
- 闲时任务是独立领域：创建、列表、管理页/工具卡，调度进程独立派发，不计入 20 条上限。

### 2.4 Go 版入口现状

| 入口 | 位置 | 当前行为 |
| --- | --- | --- |
| 原生桌面看板 | `internal/ui/chat.go`、`internal/ui/components/automation.go` | 列表、新建、立即运行、暂停、删除 |
| Web API | `internal/webapi/handlers_automation.go` | 列表、创建、详情、toggle、删除 |
| Web UI | `web/src/features/Automations/index.tsx` | 列表、创建、toggle、删除、展开最后输出 |
| Agent 工具 | `internal/automation/tools.go` | `CronCreate`/`CronList`/`CronDelete` |
| 闲时工具 | `internal/automation/offpeak.go` | `OffPeakCreate`/`OffPeakList` |
| CLI | `cmd/cli/main.go` | `/cron`、`/offpeak` 查看 |

---

## 3. Go 现状证据

### 3.1 调度器可被多 Runtime 重复启动

`internal/agent/runtime.go` 每次 `NewRuntime` 都执行：

```go
autoStore, _ := automation.NewStore(filepath.Join(config.AppHome(), "automations.json"))
autoSched := automation.NewScheduler(autoStore, nil)
autoSched.Start(ctx)
```

同一 `~/.cofellow` 下每个 Runtime 都有一份独立的 `Store` 内存 map、独立的 5 秒 ticker 和
独立的 `runningTasks`。两个 Runtime 看到同一个到期记录后会各自认领、各自执行，数据库层没有
`running/claimed_at`，因此没有互斥。

此外，`autoSched.Start(ctx)` 发生在 `autoSched.SetRunner(runtime.runAutomationTask)` 之前。
若启动窗口内恰有到期任务，调度循环会以 nil runner 执行并落入失败分支。这个“失败”不是
真实业务失败，而是装配顺序造成的误判；若把任务直接收口为 `failed`，用户会看到一条
无法解释的失败历史。更安全的做法是暂缓认领，等 runner/Host 就绪后再开始 ticker。

即使当前 Desktop 只有一个 Runtime，`cmd/web`、`cmd/cli`、`cmd/app` 同时打开也已经是两个
调度 owner。不能用 UI 单例掩盖这个问题。

### 3.2 SQLite 不是权威

`internal/automation/store.go`：

- `load()` 只从 SQLite 读一次，之后所有查询走内存 `automations` map；
- `Add/Update/Delete` 先改 map，再 best-effort 写 SQLite，最后**无条件**写 JSON；
- SQLite 写失败被 `_ =` 忽略，调用方仍收到成功；
- JSON 写失败会让 `Add/Update/Delete` 返回错误，但内存和 SQLite 已发生变化；
- 两个进程同时写 JSON 会互相覆盖，SQLite 也不做条件更新。

因此当前状态不是“双持久化”，而是“内存权威 + 两份可能分叉的副本”。

### 3.3 cron 字段不参与调度

`Scheduler.CreateAutomation` 只根据 `DelayMinutes` / `IntervalMinutes` 计算 `NextRun`；
`executeTask` 对循环任务固定用 `IntervalMinutes`，缺省 60 分钟。`Cron` 字段虽写入结构体，
没有解析器，也没有任何计算路径。`CronCreate` 工具暴露 `cron` 参数，模型传了会静默退化成
“1 分钟后一次”或“每 N 分钟”。

这直接违背原版“`scheduleRule` 权威、cron 兼容展示”的语义，也让“每天 09:00”这类任务
无法表达。

### 3.4 MaxRuns 语义错误

当前 `executeTask`：

```go
if !a.Recurring {
    if a.MaxRuns > 0 && a.RunCount >= a.MaxRuns { ... completed/failed }
} else {
    a.NextRun = time.Now().Add(interval)
}
```

- `Recurring=true` 时完全忽略 `MaxRuns`，有限次循环任务永远不结束；
- `Recurring=false` 且 `MaxRuns>1` 时，执行成功后 `NextRun` 不推进，仍在过去，调度器每 5 秒
  再认领，可能连续跑满 `MaxRuns`；
- `Status` 同时承担“启用中/已暂停/已完成/失败”四种生命周期，`TogglePause` 对任何非
  `paused` 状态都会写 `paused`；再次 toggle 又把 `paused` 改回 `Active`。因此终态可被
  分两步复活，失败任务也能重新进入调度。

### 3.5 重启补跑与无 run 幂等

`CheckAndRunDue` 只判断 `now >= NextRun`，没有宽限窗口，也没有 `skipped` 台账。关机一周后
重开，所有过期的循环任务都会立刻各跑一次；一次性任务也会在过期后立即执行，而不是判断
“目标已错过”。

调度器只有内存 `runningTasks`，重启即丢失；没有 runId，无法判断某个执行是否已派发过，
也无法防止迟到结果重复结算。

### 3.5.1 2026-11-25 探针实测

用临时探针（未提交）直接调用现有 `CreateAutomation` / `CheckAndRunDue`，结果：

| 探针 | 结果 |
| --- | --- |
| `CronCreate` 输入 `cron="0 9 * * *"` | `NextRun = now + 1m`，cron 完全未参与计算 |
| `Recurring=true, MaxRuns=2` | 执行一次后仍为 `active`，`runCount=1`，没有按上限 completed |
| `Recurring=false, MaxRuns=3`，`NextRun` 设为过去 | 一轮 tick 后 `runCount=1`，`NextRun` 仍在过去，下一次 tick 会继续执行 |
| `NextRun` 设为 7 天前的一次性任务 | 立即执行并 `completed`，没有 skipped 记录 |

这些探针是只读验证，不替代正式回归；正式测试应在 Phase 0/1 实现后补到
`internal/automation` 的允许测试入口。

### 3.6 工作区没有按任务执行

`Automation` 和 `CreateOptions` 都有 `WorkspacePath`，但 `executeDetachedTurn` 固定使用
`r.workspacePath`；`sessionForAutomation` 新建会话也用 `r.workspacePath`。原生看板创建任务时
根本没有传工作区；Web API 虽然能传，执行时仍可能落到 Runtime 当前绑定的目录。

结果是：同一个任务定义来自项目 A，执行时工具根、cwd、系统提示词里的 Working Directory
和会话归属都可能变成项目 B。跨项目自动化目前不可靠。

### 3.7 归档与会话归属

`sessionForAutomation` 先复用 `a.SessionID`，**不复核该会话是否已归档**；只有首次绑定时
才检查 `OriginSessionID` 的归档态。用户归档创建任务的会话后，任务仍可继续往归档会话写。

任务执行会话一旦采用 `OriginSessionID` 或“最近活跃会话”，就永久写入 `SessionID`；原会话
后续归档/删除时没有重绑逻辑。原版规则是归档绑定任务并暂停，恢复后重新建立有效执行会话，
而不是偷偷改投“最近会话”。

### 3.8 执行轮可递归创建任务

`executeDetachedTurn` 给执行轮装配完整的工具注册表；`CronCreate` 从执行 ctx 捕获当前会话
身份并写入 `OriginSessionID`。因此定时任务执行期间可以继续创建定时任务，形成递归链。
`CronCreate` 的模型入参里还有 `permission_mode`，模型可把新建任务预设为 `yolo`。

原版在执行轮隐藏 `CronCreate`/`CronUpdate`/`CronDelete`，只保留 `CronList` 和
`CronPauseSelf`，并在 executor 层再次拒绝，避免 provider/旧入口绕过 UI 可见性。原版还会在
`automation-port` 检查当前会话是否已经绑定 automation：已绑定的会话再次创建直接 fail-closed，
所以普通用户轮也不能把新任务塞进已有自动化会话。
Go 版也没有任何 turn-scoped 工具面：闲时执行轮可以 `OffPeakCreate` 自我派生，也可以
`SendMessage` / Workflow 继续派生后台工作，而原版对这些做了独立 denylist。

### 3.9 闲时任务是内存占位

`OffPeakQueue` 没有持久化、没有 owner、没有自动消费；唯一真实执行入口是
`Runtime.RunNextOffPeak`，而 UI/CLI/Web 都没有调用。Web API 完全没有 off-peak 端点。

队列项也没有 `WorkspacePath`、`SessionID`、`ModelSelection`、`Timeout`，无法跨项目或重启恢复。

### 3.10 入口语义分叉

- 原生新建弹窗只传 `IntervalMinutes`，不传当前 `PermissionMode` / `WorkspacePath`；
- Web 新建能传 `permission_mode`，但不传 `OriginSessionID`，因此结果不会回创建它的对话；
- `CronCreate` 工具能拿会话归属，但创建后没有“去到定时任务”的卡片状态；
- CLI 只能看一眼列表，不能创建/编辑/暂停。
- `Scheduler.Trigger` 只查 ID 与运行中，不检查 `Status`；暂停、已完成、失败任务都可以被
  “立即运行”，这是当前原生看板与 Web 共用的隐含行为。
- 原生定时新建弹窗没有权限档位，`CreateCronTask` 也不传 `PermissionMode`；执行时
  `detachedPermission` 回落全局配置，而不是创建时看到的会话档位。
- Web 新建任务没有 `origin_session_id` 注入，原生新建也没有带创建会话；同一个自动化
  由谁创建、结果该回哪里，在 UI 入口之间不一致。

当前 Web UI 还能对 `completed`/`failed` 任务执行 toggle；`TogglePause` 会先把终态写成
`paused`，再一次 toggle 又回 `active`，等于可以分两步复活。原生 UI 的按钮文案按
`StatusPaused` 判断，其余终态都显示“暂停”，同样会先把终态改成 `paused`。这些入口行为
需要统一到唯一生命周期规则。

### 3.11 自动化工具没有 workspace 作用域

`Registry.For(workspacePath)` 只是复制全局工具表，并对实现了 `WorkspaceCloner` 的工具
换成绑定该根的副本；`CronCreate`/`CronList`/`CronDelete` 没有实现 cloner，因此全部共享
同一个 Scheduler/Store。结果是：

- 在项目 A 的会话里调用 `CronList`，返回的是全局任务，不是当前 workspace 的任务；
- `CronCreate` 可以创建没有 workspace 归属的任务，执行时只能落到 Runtime 默认目录；
- 原版“当前 workspace 的自动化”边界在 Go 版不存在。

原版并不是简单按 workspace 过滤 `CronList`：会话侧 `automation-port` 会把当前 session 的
workspace 透传给 Host，创建/执行归属必须匹配该 workspace；管理页则可以显式走
`listAllAutomations()` 展示跨项目列表。Go 版需要区分这两个读路径，不能用一个无作用域的
Store 同时冒充“当前 workspace”和“全项目管理”。

### 3.12 无人值守权限可被模型提权

`CronCreate` schema 把 `permission_mode` 暴露给模型（枚举含 `yolo`），注释还提示
“需要自动写文件/执行命令时显式传 yolo”。`OffPeakCreate` 同样暴露该字段，且
`OffPeakQueue.Enqueue` 在权限为空时默认写成 `yolo`。Web 创建接口也直接接受
`permission_mode`。这与原版“定时任务只继承会话稳定权限意图、模型不能改执行档位”不一致：
一个普通会话里的模型或本地 API 调用方可以创建未来无人值守的完全访问任务，绕开用户在 UI
上的权限选择。

目标：`CronCreate` 不接受模型可写的权限档位；权限由创建会话/项目执行快照注入，模型只能
填写 title/prompt/schedule。若确需在 UI 里选权限，管理员页/创建页由用户选择并写进
 任务定义。

原版 `CronCreateInputSchema` 本身没有 `permission_mode`；Go 版把该字段暴露给模型是
额外风险，不应以“原版也有”来保留。闲时任务的默认权限也必须来自会话/设置，不能使用
“空值即 yolo”的隐式提权。

### 3.13 Web API 可伪造结果归属

`handleAutomations` 把请求体直接解码进 `automation.CreateOptions`，其中包括
`origin_session_id`。任何能访问本地 Web API 的调用方都能把后续执行结果写进任意会话；
handler 也不校验该会话是否存在、是否属于当前 workspace、是否归档。

这不是“方便前端传参”的问题：归属是授权边界，必须由宿主根据已认证的会话上下文注入。

---

## 4. 目标模型

### 4.1 唯一 owner 与事件顺序

```text
                    ┌──────────────────────────────┐
                    │ Automation owner             │
                    │（每数据目录一个进程/实例）    │
                    └──────────────┬───────────────┘
                                   │
          ┌────────────────────────┼────────────────────────┐
          │                        │                        │
          ▼                        ▼                        ▼
   SQLite definition         claim due run            dispatch lease
   + run ledger              (BEGIN IMMEDIATE)         (runId, lease)
          │                        │                        │
          └──────────┬─────────────┴─────────────┬──────────┘
                     ▼                           ▼
              Runtime executor             UI / Web / CLI
              (task snapshot workspace)    (read projections only)
```

规则：

- 数据目录（不是 Runtime）是调度 owner 的边界；同一数据目录只能有一个调度循环。
- UI / Web / CLI 只能发管理命令与读快照，不得直接 `Start` 调度器或改任务状态。
- 任务执行不在 scheduler 进程内完成：owner 认领 → 派发给执行 Runtime → 结算。
- 所有写状态必须带条件（`running=0`、`version` 或 `runId`），不能读-改-写覆盖。

**推荐落地方式（Go 单机）**：

- owner 租约写进同一个 SQLite（`scheduler_owner` 表：`owner_id`、`lease_until`、`version`），
  用 `BEGIN IMMEDIATE` 续租；不要用单一平台文件锁作为唯一跨平台方案（不同系统的锁语义与
  进程生命周期不一致，也无法覆盖 Desktop/Web/CLI 多个入口）；
- 拿到租约的宿主启动调度循环，其它实例只作为执行端；租约过期后可由新实例接管；
- 如果 v1 不引入独立 scheduler 进程，则把 owner 放到应用宿主层（Desktop/Web 各入口的
  “runtime owner”），而不是 `automation.Scheduler` 构造器；
- 不要让每个 Runtime 各带一个 `Scheduler.Start`。这条必须先改，否则后续认领和幂等都没有意义。

### 4.2 状态分层

把当前一个 `Status` 拆成四个独立事实，避免互相覆盖：

| 层 | 字段 | 语义 |
| --- | --- | --- |
| 定义 | title / prompt / schedule / endAt | 用户要做什么、什么时候做 |
| 调度 | enabled / nextRunAt / retryAt / lifecycle | 下一轮是否会被认领 |
| 执行 | running / claimedAt / dispatchStatus | 当前这轮是否已被某个 owner 持有 |
| 结果 | runCount / lastRunAt / lastError / run history | 已经发生了什么 |

生命周期只允许：

```text
active --pause--> paused --resume--> active
active --dispatch success & exhausted--> completed
active --permanent failure / retry exhausted(one-shot)--> failed
failed --restart--> active
completed --(no restart)--> 不允许恢复
```

暂停/归档/恢复不能把 `completed` 或 `failed` 改成 `active`。失败任务只能走显式 restart。

### 4.3 调度规则

```text
Create / Update
   │
   ├─ relative delay => 固定目标时刻（一次性）
   ├─ five-field cron => cronExpr 权威
   ├─ interval carrier => scheduleRule.anchorAt 权威
   └─ validate: 1..200 interval, 合法 cron, recurring/maxRuns 不矛盾
   ▼
computeNextRunAt(rule, now)
   ├─ minute: anchorAt + k*interval
   ├─ hourly/daily/weekly/monthly/yearly: 本地日历
   └─ endAt 之后 => completed，不再排程
```

Go 不需要一次性复刻 TS 的全部结构，但必须满足：

- `minute/60` 与 `hourly/daily/weekly/monthly/yearly` 至少能用结构化规则表达；
- `cron` 五段表达式可解析并计算；
- 真实规则与 `cron` 展示字段不能互相矛盾；
- `anchorAt` 用于分钟/小时间隔，禁止按 tick 时间累加漂移；
- 一次性目标错过即终态，循环任务错过窗口记 skipped 后跳下一周期。

### 4.4 run 台账与幂等

最小 schema：

```text
automation_runs
  run_id            TEXT PRIMARY KEY   -- automationId:scheduledAt | automationId:manual:uuid
  automation_id     TEXT
  workspace_path    TEXT
  scheduled_at      INTEGER
  trigger           TEXT                -- schedule | manual
  dispatch_status   TEXT                -- claimed | dispatched | failed | skipped
  outcome           TEXT                -- running | succeeded | failed | stopped
  session_id        TEXT
  error             TEXT
  attempts          INTEGER
  created_at        INTEGER
  updated_at        INTEGER
```

必须保证：

- 同一 `runId` 的认领、派发成功、失败、终态回报都是幂等更新；
- 迟到的旧 run 结果不能结算到新 run；
- 被暂停的任务在派发窗口内仍保持 paused，不能被成功结算复活；
- 手动 run 不推进 `nextRunAt` / scheduled count，不污染 cron 节奏；
- 派发失败有退避上限，达到上限后按一次性/循环分别收口。

### 4.5 会话归属与归档

归属先看任务显式 `ExecutionScope`（2026-11-30 起）：

| scope | 执行会话 |
| --- | --- |
| `project` | 只复用「专属执行会话」（`SessionID` 且不等于 `OriginSessionID`）；否则新建「自动化 · 标题」 |
| `assistant` | 复用助手主会话（`OriginSessionID`），只用于助手自己的提醒/日程；主会话归档时明确失败 |
| `session` / 空 | 旧行为：`SessionID` → `OriginSessionID` → 新建 |

`project` 任务的工具根、记忆库、权限与模型都按目标项目取；不允许继承创建它的
助手会话的 yolo。跨项目任务由 `CronCreate.project_path` 指定，路径必须是宿主
已登记项目。

内置模板（`Template=memory-maintenance`）强制 `project` scope，必须带
`project_path`；执行器 `internal/agent/automation_memory.go` 直接调用
MemoryExtractor/MemoryStore，不接受自由 prompt，也不读取 `db.sqlite`。

旧数据兜底：若任务没有项目归属、来源会话是助手主会话、且 `SessionID` 为空或等于
`OriginSessionID`，下一次调度明确失败并提示补项目/改用 `assistant`，不能继续把
后台轮次写回助手对话。

「投到该 workspace 最近活跃会话」这条隐式回退仍然删除：最近活跃会话是用户可能
正在看的其它任务，投进去既无法解释来源，也让日常对话被后台输出污染。宁可创建
一个明确命名的执行会话，并在 UI 上链接过去。

归档联动：

- 会话归档与暂停绑定任务在同一事务内提交；只暂停 `active && enabled`，不碰终态；
- 恢复归档不自动恢复任务（与原版一致），用户需显式恢复；
- 用户手动重新开启任务后，允许继续调度；即使原会话仍归档，也按原版语义拒绝继续写入并重建
  执行会话（或恢复原会话后再执行），不能静默改投另一个会话；
- 若绑定会话被永久删除，下一次执行重建执行会话，并清空旧 `SessionID`；
- 任务执行前必须再次检查绑定会话未归档，防止归档/派发竞态。

### 4.6 执行轮权限

执行轮工具面：

- 定时轮允许：`CronList`、上下文注入的 `CronPauseSelf`、`OffPeakCreate`；
- 定时轮拒绝：`CronCreate`、`CronUpdate`、`CronDelete`；
- 闲时轮额外拒绝：`OffPeakCreate`、`SendMessage`、Workflow 派生工具；
- 以上拒绝必须在“注册给模型的 schema”与“工具执行器”两处同时生效；
- `CronPauseSelf` 的目标只能来自执行期 ctx，不能来自模型参数；
- 普通用户轮不得看到 `CronPauseSelf`。

Go 可以先在 `loop.TurnLoopOptions` 增加 per-turn 工具过滤/隐藏名单，再在 `Registry.Execute`
入口按 ctx 的 automation 身份做兜底拒绝。不要仅靠 prompt 或 UI 隐藏。

### 4.7 闲时任务

闲时任务独立于定时定义，但有同一套 owner/lease/幂等模型：

```text
queued --claim--> running --success--> completed
   ▲                    │
   └──recover-------failed/interrupted
```

要求：

- SQLite 持久化，不占 20 条定时任务名额；
- 任务保存 `workspace_path`、`permission_mode`、`model_selection`、`timeout`；
- 任务保存创建来源 `origin_session_id` / `bound_session_id`；会话内创建时绑定当前会话，
  独立创建时才生成专属执行会话；
- owner 自动认领可执行任务，而不是只有测试能调 `RunNext`；
- 启动时把上次进程残留的 `running` 恢复为 `queued`（保留会话可续跑）；
- 失败有退避与上限，不无限刷；
- UI 至少提供“运行下一个/取消排队/查看结果”，并明确自动消费策略。
- 绑定会话与定时任务一致：可以投回创建它的会话，但执行前必须复核该会话未归档/未删除；
  不允许为了“有地方落结果”而改投最近活跃的其它会话。

闲时任务与原版一致属于独立领域，不占 20 条定时任务上限；但“独立配额”不等于“可无限创建”，
仍需要队列长度与执行并发上限，否则模型可以批量写入后台任务。

### 4.8 并发与资源

- 定时任务默认并发上限（建议 2，可配置），超出排队而不是丢；
- 同一任务 single-flight；
- 单次执行 timeout 默认 15 分钟；
- 全局/队列有最大长度，防止 Web 或模型批量创建打爆进程；
- 关闭应用时先停止认领，再取消执行中的任务并等待退出。

---

## 5. 分阶段实施

### Phase 0：先停血（P0）

目标：不再重复执行、不再丢状态、不再投错会话。

1. **取消每个 Runtime 自行 `Start`**。抽出 `automation.Owner` / `automation.Scheduler.Loop`
   的宿主启动，保证每个数据目录一个 owner。先加 SQLite 租约与 owner 测试。
2. **Store 改为 SQLite 权威**。补 `running/claimed_at/dispatch_status/dispatch_attempts/retry_at`
   与 `automation_runs` 表；去掉“每次写 JSON”作为权威路径，JSON 只做一次性导入。
3. **修正执行前校验**：工作区、绑定会话归档态、终态不可恢复、single-flight、timeout；
   Web API 不接受调用方自填的 `origin_session_id`，归属由宿主身份注入并校验。
   调度循环必须在 runner/Host 装配完成后才启动；启动窗口不得把到期任务结算成业务失败。
4. **修正权限注入**：`CronCreate`/`OffPeakCreate` 移除模型可写的权限档位，改为宿主/UI
   会话快照注入；空权限不得默认 `yolo`。
5. **修正重启窗口**：加 missed window 宽限与 skipped 记录；一次性任务过期终态。
6. **修正生命周期**：`Recurring` 与 `MaxRuns` 统一，`completed`/`failed` 不可被 toggle 复活。

验收：

- 两个 Runtime 同时指向一个临时数据目录，到期任务只执行一次；
- 重启后过期循环任务只记 skipped 并排下一轮，不补跑；
- 一次性任务目标过期后为 completed，不执行；
- 归档绑定的 active 任务后，下一次到期不执行；
- 任意执行轮调用 `CronCreate` 被拒绝；模型伪造 `permission_mode=yolo` 被拒绝。

### Phase 1：调度语义（P0/P1）

1. cron 解析与 `computeNextRunAt`（含 minute anchor、日历规则、endAt）。
2. run 台账、手动 run、退避重试、终态结算与幂等。
3. 模型/权限/思考选择在首次派发固定，重试复用同一 run 选择。
4. 任务执行按 `WorkspacePath` 构造工具根与会话，不再依赖 Runtime 当前绑定。
5. 归档联动与会话重建规则。
6. 创建上限 20（事务内校验），编辑/restart。

验收：

- “每天 09:00”在本地时区只在该时刻触发；
- 同时创建 21 条，第 21 条明确失败且不落库；
- 手动运行不改变下一次定时时间；
- 派发失败退避 30s/60s/.../15min，达到上限后循环跳下一轮、一次性 failed；
- 同一 run 的迟到重复回报只计一次；
- 跨项目任务执行在任务自己的 workspace，cwd/工具根与会话 WorkspacePath 一致。

### Phase 2：能力面（P1）

1. 定时执行结果通知 UI/置未读；可选 Bot 回投。
2. 空闲队列持久化、自动派发、恢复中断、运行结果。
3. 执行轮 `CronPauseSelf` 与只有执行轮可见的工具面。
4. 统一 Web/原生 UI/CLI 的管理命令：create/update/toggle/run-now/restart/delete/run history。
5. 结构化日志与诊断：owner、认领、跳过、退避、结算。

### Phase 3：UI 对齐（P2）

1. 原生 UI 从行式列表升级到可编辑详情页 + 运行历史 + 状态筛选；
2. Web UI 对齐管理页：编辑、立即运行、失败重排、运行历史、错误反馈；
3. 统一卡片状态与“下次运行/已执行次数/来源会话”，避免三个入口展示不同事实；
4. 增加可复现 E2E：绑定会话、归档暂停、重启跳过、并发认领、跨项目执行。

---

## 6. 文档与代码边界修正

本轮只改文档，不改行为。以下文档收口已在本次复查中完成，后续代码按 `1` 的目标模型实施：

1. `apps/zcode-go/docs/kernel/agent-orchestration-parity-spec.md`
   - P0-4 已从“实施中/核心完成”改为“骨架完成、调度语义未完成”，见 automation-parity-spec.md；
   - “UI 消费入口待接”已替换为完整缺口索引；
   - 变更记录保留 2026-11-18 历史，并补“2026-11-25 复查修正”。
2. `apps/zcode-go/docs/status/PROGRESS.md`
   - M8/M9 自动化行已从 100% 完成改为“基础骨架完成（非生产可用）”；
   - 文件头已明确当前不是生产可用，并链接本规范。
3. `apps/zcode-go/docs/web/web-api-spec-and-progress.md` / `web-api-master-blueprint.md`
   - 当前 5 个端点已标为“基础 CRUD，调度语义未对齐”；
   - 说明已从“计划任务完整管理”改为“基础执行状态 + 最后输出”。
4. 根目录 `docs/status/PROGRESS.md`
   - M8/M9 已同步调整为“基础骨架完成（非生产可用）”；
   - 文件头已警告读者不要按旧进度表推断自动化已经可用。

---

## 7. 测试与验收矩阵

| 层 | 场景 | 入口 |
| --- | --- | --- |
| 单测 | cron 计算、interval anchor、endAt、missed window、生命周期 | `go test ./internal/automation/...` |
| 单测 | 多 owner 互斥、DB 条件更新、run 幂等、退避 | `go test ./internal/automation/... ./internal/agent/...` |
| 集成 | Runtime 真执行、会话绑定、归档暂停、跨 workspace | `go test ./internal/agent/... ./internal/webapi/...` |
| Web | CRUD、toggle、update、run-now、run history、错误码 | `go test ./internal/webapi/...` |
| UI | 原生看板操作与快照、Web 页面交互 | 现有 UI 测试 + 浏览器验收 |

约束：

- 自动化属于 App 业务单测退役范围；新增回归优先落在 core/runtime/CLI/CUA/E2E 允许入口；
- 所有 goroutine 必须有 ctx 取消与 Wait 收口，不能以 sleep 掩盖竞态；
- 所有“已执行/已跳过/已失败”都必须能从 run 台账复核，不只看单任务最后字段。

---

## 8. 开放决策

| 编号 | 问题 | 建议 |
| --- | --- | --- |
| D1 | owner 是独立 utility process，还是宿主 Runtime 选主 | 先做 SQLite 租约选主 + 单 owner，避免过早引入进程协议；不要用平台文件锁作为唯一语义 |
| D2 | 定时派发是否复用会话 turn 队列 | 复用执行会话的队列语义，但必须保留 automationId/runId 来源 |
| D3 | 绑定会话被删除 | 重建明确命名的执行会话，不投“最近活跃” |
| D4 | 任务失败是否自动重排 | 派发失败退避；业务执行失败按一次性/循环分别收口，不无限重跑 |
| D5 | 闲时任务自动消费时机 | 先做“无用户轮次时消费一个”的明确策略，并提供手动消费；不做隐式抢占 |
| D6 | 创建上限是否可配置 | v1 固定 20；配置化需要同步 UI 与迁移语义，暂不做 |

---

## 9. 变更记录

| 日期 | 变更 |
| --- | --- |
| 2026-11-25 | 初版：基于当前源码复查，确认 Go 自动化是半成品；新增调度 owner、run 台账、生命周期、归档、工作区、执行轮工具面与闲时队列的目标模型 |
| 2026-11-25 | 复查补充：加入探针实测、Web 伪造 `origin_session_id`、模型可写权限档位、执行轮来源/工具面与工具 workspace 作用域证据 |

### 9.1 本次核查结果

- 已执行：`CGO_ENABLED=0 go test ./internal/automation/...`（通过）
- 已执行：`CGO_ENABLED=0 go test ./internal/agent -run 'Automation|Cron|OffPeak'`（通过）
- 已执行：`CGO_ENABLED=0 go test ./internal/webapi -run 'Automation|Server|Config|Session'`（通过）
- 已执行：`git diff --check -- apps/zcode-go/docs docs/status/PROGRESS.md`（通过）
- 未能执行：`pnpm architecture:check --changed`，根目录缺少 `node_modules`，解析不到 `typescript`
- 未能执行：`pnpm typecheck` / `pnpm lint`，同上原因；本次没有改代码，仍如实记录未运行
| 2026-11-27 | **后端实施**：A0–A17、A20、A22–A24 落地（SQLite 权威 + owner 租约 + cron/ScheduleRule 计算 + run 台账 + misfire/退避 + 归档联动 + 工作区与模型固化 + 执行轮工具隔离 + 闲时 SQLite 队列与自动消费 + Web CRUD/run/history/restart + CLI 子命令）。A18/A19（UI 管理页）与 A21 的可观测日志仍待补，详见 §10 |

---

## 10. 2026-11-27 后端实施记录

### 10.1 落地清单（源码位置）

| 能力 | 实现位置 | 要点 |
| --- | --- | --- |
| SQLite 权威存储 | `internal/automation/store.go`、`store_state.go` | `db.sqlite` 唯一真源；旧 `automations.json` 只做一次性幂等导入；`BEGIN IMMEDIATE` 写事务 |
| owner 租约 | `Store.TryAcquireOrRenewLease` / `ReleaseLease`、`scheduler_owner` 表 | 同一数据目录只有一个调度循环；崩溃后租约过期可被接管 |
| 调度规则计算 | `internal/automation/schedule.go` | `robfig/cron` 解析 5 段 cron；`ScheduleRule`（minute/hourly/daily/weekly/monthly/yearly）以 `anchor_at` 推进，不随 tick 漂移；一次性过期识别 |
| run 台账与幂等 | `automation_runs` 表 + `UpsertRunClaimed`/`MarkRunDispatch`/`MarkRunOutcome` | `runId = automationId:scheduledAt` 与 `:manual:uuid`；迟到 running 不覆盖终态 |
| misfire 跳过 | `Scheduler.CheckAndRunDue` + `SkipAndReschedule` | 宽限 5min 内执行；超出记 `skipped`，一次性转 completed，循环跳下一周期 |
| 退避重试 | `ComputeBackoff` + `MarkDispatchFailed` | 30s→60s→120s→240s→480s（上限 15min），5 次后循环跳周期 / 一次性 failed |
| 生命周期 | `SetEnabled` / `Restart` / `UpdateDefinition` | 只有 active↔paused；completed 不可复活；restart 仅 failed；`scheduled_run_count` 与 `run_count` 分离 |
| 创建上限 | `CreateWithLimit` | 事务内全状态计数 >= 20 拒绝，错误码 `AUTOMATION_CREATE_LIMIT_REACHED` |
| 工作区作用域 | 全部工具实现 `CloneWithRoot` | `CronList`/`CronDelete`/`CronUpdate`/`OffPeak*` 按本轮 workspace 过滤 |
| 权限注入 | `ToolContextProviders`（`internal/agent/runtime.go`） | `permission_mode` 只能来自宿主；模型传入被显式拒绝 |
| 执行轮工具隔离 | `TurnLoopOptions.DisallowedTools` + `Registry.Without` + 工具 ctx | 定时轮隐藏三个写工具、开放 `CronPauseSelf`；闲时轮额外隐藏 `OffPeakCreate`/`SendMessage`/`Agent`；执行器再兜底拒绝 |
| 会话归属 | `sessionForAutomation` / `sessionForOffPeak` | 执行会话 → 创建会话 → 新建专属会话；删除「最近活跃会话」回退；执行前复核归档态 |
| 归档联动 | `SqliteSessionStore.SetSessionArchived` | 同一事务暂停绑定任务；仅「未归档→归档」跃迁触发；取消归档不自动恢复 |
| 统一轮次编排 | `service.ExecuteCancellable` + `Submission.RunnerOverride` | 后台轮次走 seat 队列，与用户对话互斥；完成后置未读 |
| 模型快照 | `newAutomationRunner` + `FixRunModelSelection` | 首次派发固化；重试复用；不可用时报永久错误而非静默跟随默认 |
| 闲时队列 | `internal/automation/offpeak.go`、`off_peak_tasks` 表 | 持久化、串行消费、`RecoverInterrupted`、退避重试、队列上限 100 |
| Web API | `internal/webapi/handlers_automation.go` | CRUD + `/run` + `/restart` + `/runs` + `/toggle`；`/api/offpeak/tasks` 全套 |
| CLI | `cmd/cli/main.go` | `/cron [run|pause|del|history]`、`/offpeak [run|cancel]` |

### 10.2 验收证据

| 层 | 用例 | 结果 |
| --- | --- | --- |
| 单测 | `TestAutomation_CronDrivesNextRun`（cron 真实参与计算） | 通过 |
| 单测 | `TestScheduleRuleComputation`（锚点不漂移 / 日历 / 溢出守卫） | 通过 |
| 单测 | `TestInitialNextRunStaleOneShot`（<60s 立即执行、60s..30m 拒绝） | 通过 |
| 单测 | `TestSchedulerLeaseIsExclusive`（多实例互斥 + 过期接管） | 通过 |
| 单测 | `TestSchedulerMisfireSkipsInsteadOfCatchingUp`（一次性终态 / 循环跳一轮） | 通过 |
| 单测 | `TestDispatchFailureBackoff`（退避序列 + 上限收口 + permanent） | 通过 |
| 单测 | `TestRunLedgerIdempotency` / `TestRunModelSelectionIsPinned` | 通过 |
| 单测 | `TestMarkDispatchedDoesNotResurrectPaused`（派发窗口内暂停不被复活） | 通过 |
| 单测 | `TestAutomation_CreateLimitIsGlobal`（第 21 条拒绝且不落库） | 通过 |
| 单测 | `TestCronCreateRejectsModelSuppliedPermissionMode` / `TestCronCreateInheritsHostPermission` | 通过 |
| 单测 | `TestCronCreateRejectedDuringAutomationTurn` / `TestCronCreateRejectedInBoundSession` | 通过 |
| 单测 | `TestCronPauseSelfRequiresAutomationContext` / `TestCronPauseSelfNoArgsAndNoTerminalRewrite` | 通过 |
| 单测 | `TestOffPeakStateMachine` / `TestOffPeakRecoverInterrupted` / `TestOffPeakRetryBackoff` / `TestOffPeakQueueLimit` | 通过 |
| 单测 | `TestArchivePausesBoundAutomations` / `TestArchiveIsIdempotent` | 通过 |
| 单测 | `TestAutomationTurnHidesMutationTools` / `TestUserTurnHidesCronPauseSelf` / `TestOffPeakTurnHidesDerivationTools` / `TestHiddenToolsAreNotResolvable` | 通过 |
| 集成 | `TestRuntime_AutomationRunnerExecutes`（真跑一轮 + 台账 + 手动不推进计划） | 通过 |
| 集成 | `TestAutomationBindsToOriginSession` / `TestAutomationCreatesOwnSessionWhenNothingUsable` / `TestAutomationSkipsArchivedSessions` / `TestAutomationSessionUsesTaskWorkspace` | 通过 |
| Web | `TestWebAPI_AutomationLifecycle`（CRUD + run + runs + toggle + delete） | 通过 |
| Web | `TestWebAPI_AutomationTerminalCannotBeRevived` / `TestWebAPI_AutomationIgnoresClientSuppliedOrigin` / `TestWebAPI_AutomationValidatesBoundSession` | 通过 |
| Web | `TestWebAPI_OffPeakLifecycle` / `TestWebAPI_OffPeakDoesNotConsumeAutomationQuota` | 通过 |
| 门禁 | `CGO_ENABLED=0 go build ./...` / `go vet ./...` | 通过 |
| 门禁 | `CGO_ENABLED=1 go test -race ./internal/{automation,agent,core/loop,web,session}/...` | 通过 |

### 10.3 原生 UI 实施记录（2026-11-27 第二轮）

| 文件 | 职责 |
| --- | --- |
| `internal/ui/automation_state.go` | 页面状态（视图模式/页签/筛选/编辑草稿/历史缓存）与全部业务动作（保存/立即运行/重排/删除/加载历史/闲时消费） |
| `internal/ui/automation_edit_view.go` | 定时任务编辑页：面包屑返回、状态行、标题、调度三形态（每 N 单位 / cron / 延迟一次）、指令、权限卡片、运行历史表 |
| `internal/ui/automation_offpeak_view.go` | 闲时任务编辑页：标题/指令/权限 + 只读队列状态 |
| `internal/ui/components/automation.go` | 列表页：页签、状态筛选、卡片网格（132px）、调度徽标、行内动作、空态 |
| `internal/ui/chat.go` | Tab 2 路由到 `renderAutomationMainView`；删除旧的 `CreateCronModal` / `CreateOffPeakModal` 状态与渲染 |
| `cmd/app/main.go` | 注入 `chatApp.RunNextOffPeak = rt.RunNextOffPeak` |

关键交互规则：

1. **调度三形态**共用一个草稿，`ScheduleEdited` 标记是否真的动过调度——只改标题/指令不会重算 `anchor_at`，
   否则「每 10 分钟」会被悄悄重新计时。
2. **终态不可复活**：`completed` / `failed` 卡片不提供「立即运行」「暂停」，失败任务只提供「重新启动」。
3. **权限只能由用户选择**：编辑页的权限卡片把档位写进任务定义；模型工具路径仍不接受 `permission_mode`。
4. **删除二次确认**：列表/编辑页的删除都先写 `DeleteConfirmID`，确认框确认后才真正删库。
5. **运行历史**：切到历史页时按需 `ListRuns`，显示触发时间、来源（定时/手动）、派发状态、执行结果、
   绑定会话与错误首行。
6. **闲时任务**：新建后自动跳到闲时页签；排队/暂停状态可编辑，运行中拒绝编辑。

UI 验收证据：

| 用例 | 结果 |
| --- | --- |
| `TestAutomationListRendersCardsAndCreateEntry` | 通过 |
| `TestAutomationEditLoadsAndSaves`（只改标题不重算 NextRun） | 通过 |
| `TestAutomationEditSwitchToDelayOnce`（改成一次性 + ~12 分钟后） | 通过 |
| `TestAutomationEditValidation`（空标题/空指令/非法 cron 全部拒绝且不落库） | 通过 |
| `TestAutomationCreateSavesAndReturnsToList`（归属注入当前会话） | 通过 |
| `TestAutomationHistoryRendersRuns` / `TestAutomationHistoryEmptyForNewDraft` | 通过 |
| `TestAutomationDeleteRequiresConfirmation` | 通过 |
| `TestAutomationListTerminalActions`（终态无运行/暂停，失败可重启） | 通过 |
| `TestAutomationListFilterAndTabs` | 通过 |
| `TestOffPeakCreateSavesIntoQueue`（不隐式提权 yolo） | 通过 |
| `TestAutomationCreatePersistsChosenPermission` | 通过 |
| `TestComponents_AutomationView` / `TestComponents_AutomationViewTerminalStates` | 通过 |

### 10.4 仍未完成

1. **A18 模板**：原版有「定时任务模板 / 闲时任务模板」卡片区，当前未实现（需要模板目录来源）。
2. **A19 Web UI**：`web/src/features/Automations/index.tsx` 已有列表、状态排序、启停、删除、
   新建弹窗与错误横幅；仍缺编辑页与运行历史——`api.ts` 已暴露
   `updateAutomation`/`runAutomationNow`/`restartAutomation`/`getAutomationRuns` 与整套 off-peak 接口，页面尚未消费。
3. **A21 观测**：只有台账可查，没有结构化日志（认领/跳过/重试/结算）。
4. **Bot 回投**：CoFellow 无 Bot 通道，暂不实现。
5. ~~模型选择器~~：已完成。项目/权限/模型/思考四项作为「指令复合框」下方工具栏 chip
   呈现（与原版一致），定时任务与闲时任务共用同一组组件。
