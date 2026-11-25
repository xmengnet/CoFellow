# CoFellow (ZCode-Go) 研发进度与完整生产级架构规范

> **Buddy 个人智能助手**：对齐 Cindy Buddy 的设计规范见
> [buddy-assistant-spec.md](buddy-assistant-spec.md)。状态：设计完成，未实现；
> 实施前必须先完成该 spec 的 Stage 0（TurnID 同源、持久幂等、workspace 记忆隔离）。

> **定位**：脱离重型 Electron 框架，基于纯 Go 语言（`CGO_ENABLED=0`）自研的现代化 GPU 自绘 AI 智能结对编程助理与自动化 Agent 引擎。
>
> **能力对齐状态**：本页记录的是已落地的基础架构。与原版 ZCode 编排层的差距、实施顺序与验收场景见
> [agent-orchestration-parity-spec.md](../kernel/agent-orchestration-parity-spec.md)。权限审批链（内核 + UI 审批卡 +
> Desktop 接线）、Plan 只读闸门、定时任务的**基础执行骨架**、中断闭合、待办工具与子代理权限继承已落地；
> 自动化调度 owner、cron 真实语义、run 台账、工作区/归档会话归属边界与执行轮工具面仍未完成；
> 见 [automation-parity-spec.md](../kernel/automation-parity-spec.md)。Hooks、模型总结式压缩与 CLI 交互审批器仍待实施。
> 下表中相关「✅ 已就绪」仅代表骨架/存储层就绪；带 ⚠️ 的自动化入口只代表基础 CRUD。
>
> M8/M9 原先把自动化标成「100% 完成」，
> 2026-11-25 复查已下调为「基础骨架完成（非生产可用）」；自动化能力的唯一进度索引是
> [automation-parity-spec.md](../kernel/automation-parity-spec.md)。

---

## 2026-11-23 MyGo 原生桌面 UI 对齐内核解耦能力与交互增强

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **项目领域仓储收口 (`internal/project`)** | 原生 UI 层 `projects_state.go` 彻底收口至内核统一的 `project.Store`；`ProjectItem` 改为类型别名；`internal/project` 内建旧版 `projects.json` 自动幂等平滑迁移 | `TestProjects` 全套、`project_test.go` 全通过 |
| **任务右键菜单支持「移动到项目」** | 侧栏任务右键上下文菜单增加「移动到项目」级联菜单，支持在已有项目之间流转或移出为独立任务；切换后自动同步活跃会话的项目模型与权限偏好，且伴随 Toast 提示 | `TestMoveSessionToProject` 单测与 `group_move_test.go` 全绿 |
| **交互 Dock 全面对接 `service.Service`** | 统一交互坞（方案审批 `PlanCard` 与澄清提问 `QuestionCard`）全面接入内核 `service.RespondPlanApproval` 与 `service.RespondQuestions`，打通内核请求表与多端事件闭环 | 交互审批链路单测与手动点击回归验证 |
| **放开历史消息内联编辑与截断重发** | 去除原先只允许编辑最后一条用户消息的硬编码限制；支持在任意历史轮次发起内联编辑，保存后调用内核 `service.TruncateAt` 安全裁剪后续历史并无缝发起新一轮生成 | `TestInlineEditHistoricalUserMessageTruncatesAndRegenerates` 全绿 |
| **思维链（Reasoning）流式与耗时增强** | `PartReasoning` 在流式生成期间展示动态思考秒数，详情展开态附加游标动效，并在正文或工具到达时精确冻结该段思考时长 | `TestReasoning*`、`TestStreaming*` 8 个测试 100% 通过 |
| **会话生效模型展示与项目偏好继承** | 顶栏标题旁常驻当前生效模型/提供商芯片徽标；草稿态切换项目即时触发 `applyProjectExecutionLocked`，自动继承项目的模型与权限预设 | `TestTopBar*`、`TestProjectExecution*` 全绿 |

---

## 2026-11-22 Web 适配器独立解耦与多二进制架构落地 (K4)

> **前后端协作与总全景规范文档**：
> - 🗺️ **全景接口总名单与规划图谱**：[web-api-master-blueprint.md](../web/web-api-master-blueprint.md)（11 大业务域、32 个核心接口的权威对照表）
> - 📄 **前端接口对接与字段规格**：[web-api-spec-and-progress.md](../web/web-api-spec-and-progress.md)
> - 🎨 **前端 UI 组件与对接状态看板**：[web-ui-spec-and-progress.md](../web/web-ui-spec-and-progress.md)

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **独立 Web 适配器 (`internal/web`)** | 完全独立于 MyGo 桌面 UI，纯 Go 原生标准库实现：REST API（会话 CRUD、提交、打断、重试）+ SSE 长连接（`TurnEvent` 流式增量推送），深度打通 `service.Service` 与 `RequestBroker` 交互请求（工具权限审批、用户澄清提问、实施方案批准） | `server_test.go` 全通过（配置、静态根、会话生命周期与 SSE 流断言） |
| **开箱即用 Web 前端** | `internal/web/static/index.html`：基于 Go `embed.FS` 内嵌现代高质感单页应用，支持流式打字机、思考过程折叠、工具调用卡片、行内权限审批决策卡片、澄清提问回答与实施方案审批 | 真实 E2E 接口与页面渲染断言 |
| **独立构建目标 (`cmd/web`)** | 新增 `apps/zcode-go/cmd/web`，编译为轻量独立二进制 `cofellow-web`（仅 20MB，`CGO_ENABLED=0`，零 C/零 GUI 库依赖），支持 `--port`、`--host`、`--workspace` 与 `--open` 自动启动浏览器 | 单独构建 `CGO_ENABLED=0 go build -o /tmp/cofellow-web ./cmd/web` 成功，仅用时 2s |
| **多二进制拆分决策** | 架构层正式确立单内核+多入口模式：`cmd/cli`（纯终端/TUI，~18MB）、`cmd/web`（Web 服务端，~20MB）、`cmd/app`（原生桌面 GUI）。杜绝将图形引擎与轻量服务强行捆绑成臃肿单二进制 | 独立入口验证通过 |
| **Web API v1.1 扩展能力交付** | 新增模型与提供商列表与全局/会话级切换（`GET/POST /api/models`、`POST /api/sessions/{id}/model`）、会话任意节点分叉（`POST /api/sessions/{id}/fork`）、能力集查询（`GET /api/skills`、`GET /api/tools`）、工作区沙箱文件树与文件安全读取（`GET /api/workspace/tree`、`GET /api/workspace/file`） | `server_test.go` 5 个集成用例 100% 通过，单二进制内嵌验证通过 |
| **Web API v1.2 扩展能力交付** | 新增 Git 状态统计与 Diff 对比（`GET /api/git/status`、`GET /api/git/diff`）、多模态附件上传与静态读取（`POST /api/attachments`、`GET /api/attachments/{id}`）、系统诊断与健康探针（`GET /api/health`、`GET /api/system`） | `server_test.go` 7 个集成测试全覆盖通过（耗时 8.2s），独立单二进制编译测试通过 |
| **Web API v1.3 项目与会话联动** | 新增项目领域核心 `internal/project` 并打通统一 SQLite 持久化；交付 `/api/projects` 全套 CRUD（支持统计 sessionCount 与模型预设）；`GET /api/sessions` 支持 `?projectId=` 与归档状态过滤；创建会话自动继承项目物理工作区与模型偏好；会话快照完整呈现消息、TurnUsages 逐轮用量与上下文 Breakdown 拆解 | `server_test.go` 8 个集成套件全部通过（项目生命周期、会话绑定、项目偏好继承断言验证） |
| **Web API v1.4 统计、自动化与长期记忆（基础 CRUD）** | 新增使用量聚合统计 `GET /api/usage`（复用纯函数 `internal/usage`，返回摘要/热力图/模型与工具排行）；新增自动化任务基础 CRUD `GET/POST /api/automations`、`GET/DELETE /api/automations/{id}`、`POST /api/automations/{id}/toggle`；新增长期记忆 `GET /api/memory`（支持 `?query=` 检索）、`GET/DELETE /api/memory/{name}`（删除同步清理 MEMORY.md 索引）。自动化端点只做到基础执行状态，调度语义见 `automation-parity-spec.md` | `server_test.go` 9 个集成套件全部通过（含使用量、自动化基础生命周期与记忆检索断言），耗时约 60s |
| **Web API v1.5 编辑回退、检索与设置项** | 新增 `POST /api/sessions/{id}/truncate`（走内核 `service.TruncateAt`，支撑「编辑消息后重发」）、`GET /api/sessions/search`（标题优先 + 正文 UTF-8 安全摘要）、`GET /api/skills/{name}`（技能详情）、`GET/PUT /api/settings/user-instructions`（AGENTS.md 个性化指令，超 100 KiB 返回 413）、`GET /api/mcp/servers`（只暴露环境变量键名，绝不返回值）；`PATCH /api/sessions/{id}` 新增 `projectId`/`groupId`（侧栏分组「移动走 PATCH」，目标不存在返回 400、空串移回「任务」组） | `handlers_v15_test.go` 3 组集成测试（截断/检索/技能/指令/超限/MCP、会话移动项目）与全量 `go vet`、`gofmt` 通过 |
| **Web API v1.6 插件生态与嵌入式 PTY 终端** | 新增插件生态全套 Web 接口：`GET /api/plugins/marketplaces`（市场全景与多维搜索）、`POST /api/plugins/marketplaces/refresh`、`GET /api/plugins/installed`、`POST /api/plugins/install`（在线免 git 安装并热重载 `ReprojectPlugins`）、`POST /api/plugins/{id}/toggle`（持久化启停）、`DELETE /api/plugins/{id}`（卸载并热重载）、`GET /api/plugins/diagnostics`；新增嵌入式 PTY 终端 WebSocket 双向通道：`/api/sessions/{id}/terminal`（会话工作区对齐）与 `/api/terminal/ws`（工作区/独立终端，尺寸自适应与进程生命周期回收）；`POST /api/sessions` 补充 `projectId` 校验（不存在返回 400 对齐 PATCH） | `handlers_v16_test.go` 2 组集成测试（插件全生命周期、PTY WebSocket 握手/回显/resize/exit）全通过，单二进制编译冒烟成功 |

---

## 2026-11-21 内核与 UI 解耦 P2/K2/K2.5/K3：AgentService 统一请求表与 UI 闭环接入

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **AgentService 服务层 (K2)** | `internal/agent/service`：抽象核心服务层，支持准入排队（`Queue`/`StartNow`）、统一请求表（`RequestPending`/`RespondRequest`）、多端事件订阅广播；提问与审批完全下沉到内核请求表 | `service_test.go` 8 条（排队/幂等/打断/请求响应） |
| **UI 全面接入 service.Submit (K2.5)** | `chat.go` 的 `submitContent` 彻底下沉内核服务：UI 仅保留四个生命周期展示钩子（`OnStarted`/`OnFinished`/`OnEvent`/`PrepareRunner`），展示数据按 `Submission.ClientRef` 绑定；队列芯片在起跑时由 `OnStarted` 自动移除；消息截断走 `service.TruncateAt` | `concurrent_session_test.go`、`session_execution_parity_test.go`、UI 全量测试 |
| **CLI headless 接入 (K3)** | `cmd/cli` 完全切入 `AgentService`，终端交互审批下沉内核统一流程 | CLI headless 流程验证 |
| **取消提前登记** | 修复 cancel 之前在异步协程内登记的窗口期缺陷：Submit 返回后立即 Stop 会落空（导致多步轮次永久挂死）——改为起跑前同步 `seat.SetCancel` | `long_turn_test.go` |
| **排队续发独立 Context** | 修复排队续发沿用上一轮即将 cancel 的 ctx 导致续发轮瞬间被取消缺陷，改用独立会话级上下文 | 队列排队自动续发测试 |
| **Seat 状态泄漏防护** | 修复早返回路径（如缺少 runner）未调用 `seat.FinishTurnWith` 导致 seat 卡死在 `running` 状态阻塞后续轮次缺陷，增加兜底回收 | `seat_test.go` |
| **Session 存储快照语义** | `SessionStore`（JSON 与 SQLite）实现 `Session.Clone`：`LoadSession` 永远返回独立私有副本，彻底消除执行协程改写 Messages 与 UI 读方并发数据竞态，解决收尾中断标记被旧历史覆盖的分叉缺陷 | `-race ./internal/session/...` 全绿 |
| **Automation 竞态修复（仅内存快照）** | `automation.Store` 同样实现快照语义，修复执行协程与查询读方的既有数据竞态；调度、持久化与生命周期仍未对齐，详见自动化规范 | `-race TestRuntime_AutomationRunnerExecutes` 全绿 |
| **侧栏状态异步落盘竞态修复** | `saveSidebarStateAsync` 在锁内抓取 map 快照后再起 goroutine 落盘，既消除了与 UI 线程写活 map 的竞态，又避免了提前拍快照导致过期状态反向覆盖的问题 | `TestChatApp_PerSessionComposerDrafts` 8 连跑全绿 |

---

## 2026-11-20 内核与 UI 解耦 P1：多会话真并行

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **TurnRunner 抽象** | `internal/agent/session/turn_runner.go`：UI 不再依赖具体 `*loop.TurnLoop`（12 个方法的接口 + `ModelFactory`）。为「每会话一个 runner」铺路 | `turn_runner_test.go`（编译期断言 + 经接口跑一轮） |
| **SessionSeat** | `seat.go` / `registry.go`：状态机、准入（Queue / StartNow）、队列、会话级授权、`Close` 回收。授权不落盘、不跨 seat、不跨进程 | `seat_test.go` 16 条（含并发 Submit 只有一个起跑、迟到收尾拒绝） |
| **seat 收尾** | `finish.go` + `adapter.go`：落盘顺序（先 Save 再 RecordUsage）、中断保留半轮 + 标记、上下文分类落盘、`StoreRepo` 只覆盖 seat 拥有的字段 | `finish_test.go` 5 条、`adapter_test.go` 3 条 |
| **多会话真并行** | `Runtime.NewSessionRunner(sessionID, workspacePath)`：每会话一个 TurnLoop（各自的 `turnMu`）。共享工具注册中心/记忆/模型客户端，隔离状态机与用量 | `parallel_test.go`：barrier 证明能同时进模型调用 + 反向证明同 runner 确实串行 |
| **工作区快照** | `Registry.For(root)` + `WorkspaceCloner`：工具根从「进程内可写字段」改为「每轮只读快照」，不同工作区的会话不再互相踩 | `registry_snapshot_test.go` |
| **按会话路由** | `activeAssist map[sessionID]`、工具事件进 `TurnEvent`、`RunningSessionID` → seat 状态。UI 只是投影 | `multi_session_test.go` 5 条、`e2e_parallel_test.go`（真实 SubmitPrompt 并发，barrier 判定） |
| **授权按会话隔离** | `permission.Request.SessionID` + `scopeKey` 会话前缀 + `GrantToolsFor` / `RevokeSession` | `session_isolation_test.go` 4 条 |
| **审批按 requestID** | 单槽 → 请求表；`SubmitPermissionByID`；「拒绝并停止」取消发起方会话而非当前显示会话 | `permission_route_test.go` 3 条 |
| **计划模式按会话** | `plan.Registry`：每会话一个 Controller。方案文件按会话分，授权按会话发放 | `plan/registry_test.go` 4 条 |
| **任务归属回投（基础）** | `tools.ContextWithSession` + `Automation.OriginSessionID`；模型入参伪造在工具路径无效，但 Web API 仍可直接写 `origin_session_id`。三级回退（执行会话 → 创建会话 → 最近活跃 → 新建）的“最近活跃”会投错会话，目标模型见自动化规范 | `origin_session_test.go` 3 条、`automation_binding_test.go` 4 条 |
| **CLI 收尾统一** | 改用 `seat.FinishTurnWith`：修掉「中断丢半轮」与「从不记录逐轮用量」两个既有缺陷 | `adapter_test.go` |
| **运行中指示** | 侧栏 `ui.Spinner` 按会话渲染（与该任务未读点互斥） | `running_state_follow_test.go` |
| **运行态收敛** | `ChatApp.Seats` 是唯一事实（UI 只做投影：查 `seat.State()`、`seat.FinishTurn`、`seat.CancelFunc()`）。消除 `runningSessions` 与 `Seat` 的双份状态 | `seat_test.go`、`concurrent_session_test.go` |
| **热更新广播** | 六处热更新（提示词 / 工作区 / 技能 / 模型 / 记忆库 / 权限）广播到每会话 runner。此前 `syncSessionRunners` 定义了从未调用，多会话永远用旧配置 | `runner_sync_test.go` 3 条 |

### 实测报障后的三轮修复

多会话并行落地后，用户实测报了三批问题，全部定位并修复：

| 症状 | 根因 | 修复 | 回归 |
| --- | --- | --- | --- |
| 切走再切回，正在跑的内容消失 | `hydrateMessagesLocked` 全量重建 `Messages`，但进行中的 assistant 消息不在磁盘历史里；`activeAssist` 成为孤儿指针（后续增量写进已丢弃的对象） | hydrate 后把活跃消息接回列表尾 | `concurrent_session_test.go` |
| 切会话导致正在跑的会话用错工作区、界面卡顿 | `rebindWorkspaceLocked` 用「当前显示会话是否在跑」判断，从跑着的 A 切到空闲的 B 会触发 `SetWorkspace`，改掉 Runtime 级共享工具根；且 `SetWorkspace` 在 UI 线程（持锁）上重扫技能/插件/记忆 | 改用「任意会话是否在跑」判定 | `concurrent_session_test.go` |
| 停不下来 / 没回答 / 加载动画消失 | `StopCurrentTurn` 在**持有 `app.mu` 时**调用 `cancel()`：同步 Dispatcher 立即死锁；异步 Dispatcher 回调堆积，表现为「点了没反应」 | 取 cancel 后先解锁再调用 | `long_turn_test.go` 2 条 |
| 多会话答非所问 | 六处热更新只作用于主 TurnLoop，`syncSessionRunners` 从未调用 | 全部广播（见上表） | `runner_sync_test.go` |
| 切会话丢失运行态（无身份轮次） | `anonymousTurnKey` 被写成字符串字面量而非常量引用 | 统一引用常量 | 既有 UI 测试覆盖 |

> **状态**：多会话并行已实测可用（两个长轮次并行、来回切换、分别停止）。
> 规范与分步计划：`docs/kernel/p1-session-seat-steps.md`、`docs/kernel/kernel-ui-decoupling-spec.md` §3–§5。
>
> **已知既有竞态**（非本次引入，干净 HEAD 上同样复现）：`tools/scheduler/interrupt_test.go`
> 的 `blockingTool`、`agent/TestRuntime_AutomationRunnerExecutes`、`ui` 的
> `composer.go` / `usage_view.go` 两条。
>
> **已知失败用例**（与多会话改动无关，设置页重构遗留）：
> `ui/settings_geometry_test.go::TestModelProviderSectionLayout`
> （断言缺 "Claude" 与 "模型（2）" badge）。

---

## 2026-11-20 本轮落地（内核与 UI 解耦 P0：TurnEvent + TurnSink）

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **事件契约** | 新增 `internal/core/types/events.go`：`TurnEvent`（纯数据、可 JSON 往返）、`TurnSink`、`SeqSink`（补 SessionID / 盖章 Seq 与 At，换轮归零）、`MultiSink`（扇出且隔离单 sink panic）、`WithTurnSink` / `EmitTurnEvent(For)` | `internal/core/types/events_test.go`（JSON 往返 / seq 单调与换轮归零 / 缺 payload / 扇出与 panic 隔离 / 并发 Emit 唯一 seq） |
| **流归属下沉** | 删除 `WithParentTurn` / `IsParentTurn`（及全仓未使用的 `SessionEvent`）；`StreamHandler` 只剩子代理 scoped 通道，父轮增量改经 ctx 里的 sink 发出。fail-closed 语义不变，判据从布尔标记换成「有没有 sink」 | `internal/model/stream_scope_test.go` 改写为 sink 断言（无 sink 静默 / 有 sink 投递 / agentScope 优先 / nil 与空增量） |
| **轮次生命周期事件** | `TurnLoop` 入口发 `turn.started`（模型身份），`defer` 统一发 `turn.finished`（状态 / 用量 / 上下文分类），覆盖正常、中断、错误全部返回路径 | `go test ./internal/core/loop/` |
| **定时任务不再串台** | detached 轮次的 ctx 不装 sink，因此复用同一个 `ModelClient` 也不会把正文写进当前对话（旧机制靠父轮布尔标记，loop 统一打标导致必然串台） | `internal/agent/detached_stream_test.go`（主轮 sink 收不到 detached 正文，且自身通道确非空） |
| **三处 adapter** | UI：`internal/ui/turn_events.go` 把 delta 翻成既有渲染动作，`submitContent` 每轮装 `SeqSink`；CLI：`runTurn` 装 sink 输出到终端；自动化：不装（静默） | `internal/ui/turn_events_test.go`（分派 / 未知与畸形事件忽略 / 不改 IsStreaming） |
| **子代理事件多订阅** | `SetObserver` → `AddSink(fn) (remove func())`：列表化、串行投递、单订阅者 panic 隔离、幂等取消 | `internal/core/subagent/events_test.go`（多订阅 / 取消 / panic 隔离） |
| **顺手修复** | `known-issues §1` 的 `IsStreaming` 裸读：`View` 改为帧首带锁快照，新增 `IsStreamingSnapshot()` 供跨 goroutine 调用方使用 | `go test -race ./internal/ui/ -run 'TestChatApp_HeadlessUIRenderAndSend\|TestQueuedPromptAutoSendsAfterTurn\|TestInlineEditSaveButtonActuallyRegenerates'` |
| **热切模型丢子代理流** | UI 两处热切模型（设置页保存 / 模型胶囊切换）原本新建 `StreamHandler` 时没有 scoped 回调，导致切模型后子代理卡停止更新且无报错。改为宿主注入 `ChatApp.ModelClientFactory`（Runtime 提供 `NewModelClient`），与构造路径共用同一工厂 | `go build ./...`、`go test ./internal/agent/ ./internal/ui/` |

> 规范：`docs/kernel/kernel-ui-decoupling-spec.md` §3.0（盖章归属与 P0 范围）、§3.2（验收记录）。
> **未完成**：`SessionSeat` / `AgentService`（P1）、工具事件收编进 sink、`permission.asked` / `question.asked` 事件真正发出。

---

## 2026-11-19 本轮落地（Agent 编排对齐 P0/P1 部分）

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **权限审批接线（P0-1）** | `ChatApp` 实现 `permission.Broker`，审批模态卡阻塞到用户决策；`cmd/app` 调 `SetPermissionBroker` 启用权限层（此前该调用点缺失，档位与 Plan 闸门全部空转） | `internal/ui/permission_prompt_test.go`（阻塞/拒绝理由/取消/并发；`-race` 通过） |
| **Plan 只读闸门（P0-2）** | 随 Broker 接线生效：计划模式下非只读工具被 deny，`ExitPlanMode` 阻塞审批与 `allowed_prompts` 授权闭环 | `internal/core/plan/*_test.go`、`internal/core/permission/permission_test.go` |
| **Anthropic 端点** | 新增 `internal/model/baseurl.go` 统一补 `/v1`；实测 `POST api.anthropic.com/messages` → 404、`/v1/messages` → 401（正确），Z.ai 同类错位 | `internal/model/anthropic_endpoint_test.go`（断言 `RequestURI == /v1/messages`） |
| **工具调用顺序** | Anthropic 按 content_block index 排序（旧实现走 map 迭代，顺序随机）；OpenAI 兼容按 index 升序（旧实现假设 index 从 0 连续，跳号会静默丢调用） | `TestAnthropicToolCallsKeepModelOrder`（`-count=50` 稳定）、`TestOpenAIToolCallsWithNonContiguousIndex` |
| **思考强度下发** | `ReasoningLevel/ReasoningLevels` 进客户端 `Config`；OpenAI 发 `reasoning_effort`（仅目录声明档位时），Anthropic 发 `thinking.budget_tokens`（≥1024 且 < max_tokens） | `internal/model/reasoning_test.go`（含预算边界与「不支持时不发」） |
| **思考档位保真** | `/v1/models` 的 `none/minimal/low/medium/high/xhigh/max/ultra` 原值保留，不再把 `max` 折叠成 `high`；刷新覆盖旧档位，OpenAI 原值下发，Anthropic 按完整档位梯度换算；设置页移除重复档位选择 | `internal/config/reasoning_levels_test.go`、`internal/model/remote_models_test.go::TestListRemoteModelsKeepsWideReasoningLevels`、`internal/model/reasoning_test.go`（扩展档位透传/预算） |
| **中断闭合（P1-4）** | 新增 `loop.ErrInterrupted`；调度器为所有未结算调用补齐 `[interrupted by user]` 结果，批次结束后检查取消；`appendToolBatch` 兜底；UI 中断轮次同样落盘、追加中断标记并保留半轮正文 | `internal/tools/scheduler/interrupt_test.go`（`-race`、`-count=3`）、`internal/ui/interrupt_persist_test.go` |
| **子代理治理（P1-5）** | 子代理继承父级 `Permission`/`Broker`；后台执行改为可取消 ctx（旧实现 `context.Background()` 无法停止）；热切模型同步 `SetModelClient`；`Runtime.Close` 级联 `CancelAll` | `internal/core/subagent/governance_test.go`（继承阻断写入、取消、模型同步、批量取消） |
| **子代理展示（P1-5）** | 新增 `internal/core/subagent/events.go`（事件镜像 + 实例快照 + 存活上限）；`tools.CallClassifier` 让 explore/后台 Agent 可并发（旧实现按静态 `ReadOnly:false` 一律串行）；`lid` 透传经 `tools.ContextWithCallID` 把实例挂回派生它的工具卡；新增 `TaskOutput`/`TaskStop`；UI 新增子代理卡（描述/类型/状态/步数/最近工具，运行中实时刷新）与侧栏 `subagent` Tab | `internal/core/subagent/events_test.go`、`internal/tools/scheduler/classify_test.go`、`internal/ui/subagent_card_test.go` |
| **子代理流归属** | `types.WithStreamScope` + `StreamHandler.emitText/emitReasoning`：子代理流式正文不再追加进父对话，改走 `OnScopedText`（未订阅时丢弃，不回退 `OnText`） | 同上；`internal/model` 全量测试通过 |
| **待办工具（P2-1）** | 新增 `TodoWrite`/`TodoRead` 与 `TodoStore`（全量覆盖语义、状态收敛）；UI 待办卡分支此前是死代码 | `internal/tools/builtin/todo_test.go` |
| **步数软限制** | 主循环与子智能体的 `MaxSteps` 从硬停改为「超过即注入一次模型可见提醒、轮次继续」（对齐原版「tool call 数量不设硬停止条件」）；重复工具调用同样从 `PhaseError` 熔断改为注入警告；保留 ctx 取消、模型错误、压缩 rapid-refill、自动化超时等真实资源边界 | `internal/core/loop/step_limit_test.go`、`internal/core/context/compact_test.go`、`internal/core/loop/turn_recovery_test.go` |
| **轮次退出原因落盘** | `TurnUsageRecord` 增加 `errorTitle/errorSummary/errorDetail/retryable`，由 `ClassifyTurnError` 统一填充（seat 与定时任务两条写入路径）；原生 UI 水合时还原错误卡，`cancelled` 显示「已停止」、`error` 显示「本轮失败」，并为「模型首步即失败」补失败占位消息 | `internal/agent/session/exit_reason_test.go`、`internal/ui/turn_exit_reason_test.go`、`internal/ui/conversation_parts_test.go` |

> 已知未完成：CLI 交互审批器、闲时任务 UI 消费入口、Hooks、模型总结式压缩、reasoning 落盘、write 前置读。

---

## 架构演进与里程碑总览

| 模块 | 核心能力与关键技术 | 交付状态 |
| :--- | :--- | :---: |
| **执行状态机** | `TurnMachine` 严格保证状态单向演进与铁律两阶段闭合，杜绝死锁与非法转移 | ✅ 已就绪 |
| **并发调度器** | DAG 只读操作并发执行、写操作绝对串行，前置读依赖校验 (`Pre-read Violation`) | ✅ 已就绪 |
| **多 Provider 连接** | 原生兼容 OpenAI, DeepSeek (R1 思考流), Claude (Extended Thinking), Ollama 与本地辅助引导 | ✅ 已就绪 |
| **全链路记忆体系** | 双阶段检索 (Manifest 清单 + 启发式/模型精选)、系统提示词动态装配、Turn 后异步提炼与并发安全锁 | ✅ 已就绪 |
| **上下文管理** | 动态微压缩 `Microcompact`（保留 ToolID/拓扑，清除旧输出）、`EnforceBudget` 滑动窗口修剪与死循环熔断 `LoopGuard` | ✅ 已就绪 |
| **核心工具集** | 20 个原生核心工具就绪（Read, Write, Edit, Diff, Bash, Glob, Grep, TodoWrite, TodoRead, Skill, Plan, Agent, SendMessage, TaskOutput, TaskStop, Cron, OffPeak）+ 动态 MCP | ✅ 已就绪 |
| **双端运行时** | 统一统一核心 `agent.Runtime`，驱动 15MB 桌面端应用 (`cmd/app`) 与 7.7MB 终端客户端 (`cmd/cli`) | ✅ 已就绪 |
| **原生自绘 UI** | 基于 MyGo `ui` 引擎，支持流式 Markdown、思维链折叠卡片、产物查看器与双向交互提问 | ✅ 已就绪 |
| **聊天可用性 P1** | 图片/文本附件（选择、拖拽、粘贴）、流式输入队列、结构化错误卡片与重试、上下文分类占用/缓存命中率、模型胶囊与启用模型列表、流式中切模型不阻塞、429/5xx 退避重试与按窗口推导预算 | ✅ 已就绪 |
| **端到端集成测试** | 真实沙箱磁盘操作、多步 ToolCall 闭合、会话持久化、计划模式与子 Agent 委托全链路通过 | ✅ 已就绪 |

> P1 聊天可用性的规则、状态所有者与验收场景见 [chat-usability-spec.md](../ui/chat-usability-spec.md)。

---

## 1. 统一内核架构 (`internal/agent/runtime.go`)

### 1.1 双端共享运行时
无论是桌面客户端 (`cofellow-app`) 还是终端交互模式 (`cofellow-cli`)，均通过单一统一门面 `agent.NewRuntime` 构建，包含：
1. **多环境配置**：自动扫描并持久化于专属隔离工作区 `~/.cofellow/`；
2. **20 个生产级核心工具**：
   - 文件与审查：`read`, `write`, `edit`, `diff`
   - 执行与检索：`bash`（内置 AST 安全审查）、`glob`, `grep`
   - 进度跟踪：`TodoWrite`, `TodoRead`
   - 技能与扩展：`Skill`（自动加载 `.agents/skills` 等目录）、动态 `MCP` 外部插件接入
   - 交互与规划：`EnterPlanMode`, `ExitPlanMode`, `AskUserQuestion`
   - 多智能体体系：`Agent`（隔离上下文执行）、`SendMessage`、`TaskOutput`（不阻塞读进度）、`TaskStop`（停止后台子代理）
   - 自动化引擎：`CronCreate`, `CronList`, `CronDelete`, `OffPeakCreate`, `OffPeakList`（基础骨架，调度语义未完成）
3. **大模型推理引擎**：统一适配 OpenAI 协议标准分块合并 (`ToolCallAccumulator`) 与 Claude 原生分块事件；
4. **记忆全生命周期挂载**：在单轮执行前后自动执行相关度召回与异步沉淀；
5. **双向流式管道**：实时分发思考 Token (`OnReasoning`) 与最终回复 Token (`OnText`)。

---

## 2. 记忆系统全链路闭环 (`internal/memory`)

```mermaid
flowchart TD
    UserPrompt[用户发起 Prompt] --> PreRecall[Pre-turn: MemoryRetriever 检索]
    PreRecall --> Manifest[扫描 Manifest 清单]
    Manifest --> Selector[Heuristic / ModelSelector 精选 Top-K]
    Selector --> Inject[组装 <system-reminder> 注入系统提示词]
    Inject --> Loop[TurnLoop 驱动自主执行]
    Loop --> ToolExec[DAG 工具并发与串行执行]
    ToolExec --> FinalReply[模型输出最终汇报]
    FinalReply --> PostExtract[Post-turn: MemoryExtractor 异步触发]
    PostExtract --> HeuristicExtract[启发式与模型提炼持久偏好/架构事实]
    HeuristicExtract --> MemStore[写入 ~/.cofellow/memories/projects/]
```

1. **记忆类型区分**：
   - `feedback`：用户习惯或行为约束（包含 `Why` 和 `How to apply`）
   - `user`：用户画像与技术栈
   - `project`：项目背景、架构决策
   - `reference`：关键文档索引
2. **两阶段召回**：
   - 阶段 1：遍历本地 YAML 前置头，快速聚合 Manifest 摘要；
   - 阶段 2：通过词元/精确度打分器或轻量模型精确选出最相关的 5 条记忆，避免上下文污染。
3. **Turn 后异步提炼**：
   - 轮次执行完毕后，在后台 Goroutine 中对对话记录进行信息蒸馏，保存至本地并同步更新 `MEMORY.md` 索引。
4. **设置页开关与浏览**（`internal/ui/settings_memory.go`）：
   - `memory.enabled` 为真实总开关，点击即写盘并热应用运行时；关闭后停止召回/沉淀，文件保留；
   - 扫描 `~/.cofellow/memories/projects/*/memory`，按项目哈希映射项目名，支持项目切换、
     搜索与刷新，行内可打开文件或定位目录（只读，对齐原版边界）。

---

## 3. 上下文预算与熔断保护机制 (`internal/core/context`)

1. **动态微压缩 (Microcompact)**：
   - 仅对历史超出保留窗口（默认最近 2 轮）的工具输出做正文清理，替换为 `[Old tool result content cleared]`；
   - 绝对保留 `ToolCallID`、工具名与输入参数拓扑，确保严格满足模型协议的不变式。
2. **滑动窗口截断 (EnforceBudget)**：
   - 若微压缩后仍超过上下文预算 `MaxTokens`，系统保留第 0 位系统提示词与活跃尾部交互，修剪中间早期对话并插入系统安全告示，避免触发模型 Context Window 报错。
3. **死循环熔断保护器 (LoopGuard)**：
   - 跟踪连续相同工具与相同参数哈希调用；
   - 连续出现 3 次无实质推进调用时自动熔断中止，防止模型陷入递归无限消耗 Token。

---

## 4. 验证与门禁指标

- **编译与构建验证**：
  ```bash
  CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/cofellow-cli ./cmd/cli
  CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/cofellow-app ./cmd/app
  ```
  - `cofellow-cli`：**7.7 MB**
  - `cofellow-app`：**15 MB**
  - 无任何 CGO 外部动态链接库依赖。

- **全量单元测试与 E2E 集成测试**：
  ```bash
  CGO_ENABLED=0 go test -v ./...
  ```
  - `internal/agent`：通过
  - `internal/core/...` (loop, context, machine, plan, subagent, types)：通过
  - `internal/memory/...` (dream, extraction, recall, store)：通过
  - `internal/model`：通过
  - `internal/session`：通过
  - `internal/skills`：通过
  - `internal/tools/...` (bash, builtin, diff, mcp, scheduler, search)：通过
  - `internal/ui/...` (chat, components, snapshots)：通过
  - `test/e2e` (全链路自主循环、计划模式与子智能体)：通过
  - **总通过率**：**100% PASS**（全工程测试耗时约 1.5 秒）

---

## 2026-11-26 配置热重载、标题去前缀与右侧面板收起

| 主题 | 变更 | 验证 |
| :--- | :--- | :--- |
| **配置文件外部改写热重载** | 新增 `internal/config/watch.go`（800ms 轮询 + 字节哈希 + 运行时意图哈希两级判定）与 `Runtime.ApplyConfig`（按 diff 重建模型客户端/预算/权限/记忆/搜索）；`main.go`、`cmd/app`、`cmd/web`、`cmd/cli` 全部接线。外部工具（插件/脚本/手改）改写 `~/.cofellow/config.json` 后立即生效，不再需要重启。进程内写盘经 `markConfigApplied` 同步监听器基线，杜绝自写回环。`LoadConfig` 解析失败改为返回错误（原实现静默回落默认配置，会把半截 JSON 误当成空配置）。详见 [settings-spec.md §13](../config/settings-spec.md) | `internal/config/watch_test.go` 4 条、`internal/agent/apply_config_test.go` 3 条、`internal/agent/watch_config_e2e_test.go`（真实 Runtime + 直接改写文件）全绿 |
| **侧栏标题剥离项目名前缀** | 新增 `internal/ui/session_title.go`：`displaySessionTitle` 在展示期按当前项目名剥掉「`<项目名> · `」前缀，与 Web 端 `cleanSessionTitle` 同规则；侧栏任务行、顶栏标题、搜索命中三处统一调用。落盘数据不变（历史会话立刻变干净，项目改名也不会错剥） | `internal/ui/session_title_test.go` 6 个子用例 + 纯函数边界 5 条 |
| **右侧面板关最后一个 Tab 自动收起** | `CloseSidePaneTab` 在 Tab 清空时同时置 `SidePaneOpen=false`，不再留下常驻的空面板；显式点顶栏开关仍可回到「打开一个视面」启动页 | `TestSidePaneTabsLifecycle`（含重开断言）、`TestSidePaneCloseLastTabDoesNotAffectOtherSessions` |
| **权限 E2E 适配步数软限制** | 步数硬停移除后，`wireModelServer` 无限重复同一 `write` 会把轮次跑到 ctx 超时（三个 E2E 从 0.02s 退化到 30.5s）。改为「前 3 次请求工具、之后正常收口」，与真实模型收到拒绝结果后的行为一致 | `test/e2e` 整包 0.13s（修复前 91.6s） |
