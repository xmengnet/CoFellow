# CoFellow (ZCode-Go) 研发进度与完整生产级架构规范

> **定位**：脱离重型 Electron 框架，基于纯 Go 语言（`CGO_ENABLED=0`）自研的现代化 GPU 自绘 AI 智能结对编程助理与自动化 Agent 引擎。
>
> **能力对齐状态**：本页记录的是已落地的基础架构。与原版 ZCode 编排层的差距、实施顺序与验收场景见
> [agent-orchestration-parity-spec.md](agent-orchestration-parity-spec.md)。权限审批链（内核 + UI 审批卡 +
> Desktop 接线）、Plan 只读闸门、定时任务的 Agent 执行、中断闭合、待办工具与子代理权限继承已落地；
> Hooks、模型总结式压缩、CLI 交互审批器与闲时消费入口仍待实施。
> 下表中相关「✅ 已就绪」仅代表骨架/存储层就绪。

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

> P1 聊天可用性的规则、状态所有者与验收场景见 [chat-usability-spec.md](chat-usability-spec.md)。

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
   - 自动化引擎：`CronCreate`, `CronList`, `CronDelete`, `OffPeakCreate`, `OffPeakList`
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
