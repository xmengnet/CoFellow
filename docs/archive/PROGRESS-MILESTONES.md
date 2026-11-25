# CoFellow (AI 工作伙伴) 研发进度与里程碑看板

> **项目定名**：**CoFellow**（简写 `cofellow` / `cof`，寓意 **Co-** 协同 + **Fellow** 并肩作战的工程师伙伴）。
> 本项目借鉴并深度提炼了 ZCode 的 Agent 执行循环、Turn 状态机和三位一体记忆系统，基于 **纯 Go 语言与 MyGo 原生自绘框架（/home/user/VSCode/mygo/）** 打造完全兼容但极致轻量的高性能工作伙伴。
>
> **自动化能力状态**：M8/M9 原先把定时任务与闲时队列标为「100% 完成」，2026-11-25 复查确认
> 这只是基础骨架；调度 owner、cron 真实语义、run 台账、生命周期、归档联动与闲时自动消费仍未完成。
> Go 自动化唯一实施索引与验收方案见 `apps/zcode-go/docs/kernel/automation-parity-spec.md`。
>
> **核心原则**：
> 1. **数据物理绝对隔离**：所有配置、会话记录、记忆库拥有专属独立存储目录 `~/.cofellow/`，仅提供对原生 ZCode 会话与记忆的**纯只读单向导入能力**，绝不回写或污染原生的 ZCode 数据。
> 2. **内核优先策略**：优先将 Agent 执行内核（流式客户端、DAG 调度、上下文预算、微压缩、死循环熔断、MCP 扩展）做深做透，UI 界面逐步精雕细琢。
> 3. **极简自绘与开箱即用**：零 CGO 依赖，单二进制独立分发，组件库高内聚低耦合，方便未来独立开源。

---

## 一、里程碑完成进度总览

| 里程碑 | 内容域 | 核心交付成果 | 状态 | 验证门禁 |
|---|---|---|:---:|:---:|
| **M1** | **Agent 核心微内核** | - `types`: 核心消息协议 (Message, ContentBlock, ToolCall, ToolPart)<br>- `machine`: TurnMachine 状态机 (严密流转校验)<br>- `loop`: TurnLoop 执行循环 (多步推理、工具调度、结算注入)<br>- `tools/builtin`: Read, Write(原子写), Edit(严格单次匹配)<br>- `tools/bash`: 基于 `mvdan.cc/sh` 抽象语法树(AST)的 Shell 只读审计<br>- `cmd/cli`: 终端交互微内核原型 | **100% 完成** | 全量单元测试 PASS<br>`CGO_ENABLED=0` 编译通过 |
| **M2** | **三位一体记忆系统** | - `memory/store`: YAML Frontmatter 与 `MEMORY.md` 索引同步器<br>- `memory/recall`: 两阶段 Selector 检索模型调用与上下文装配<br>- `memory/extraction`: 会话后异步非阻塞提取子 Agent<br>- `memory/dream`: 跨进程文件锁 (`.consolidate-lock`) 与闲时睡眠冗余整理 | **100% 完成** | 全量单元测试 PASS<br>与 ZCode 记忆格式完全兼容 |
| **M3** | **MyGo 原生 UI 接入** | - `internal/ui`: 聊天虚拟化列表、流式 Markdown (`markdown.Stream`)、工具卡片展开折叠、动态 Stop/Send<br>- `ui.NewTester`: **纯 Go 无头 UI 自动化测试** (点击、输入、状态流转)<br>- `cmd/app`: MyGo 原生桌面窗口启动入口 | **100% 完成** | 无头 UI 测试 122ms 全过<br>桌面启动无 CGO 依赖 |
| **M4** | **数据隔离与会话管理** | - 彻底切断对原生 `~/.zcode` 的写入，切至专属独立目录 `~/.cofellow/`<br>- `internal/importer/zcode`: 纯只读会话与记忆无损导入器 (Zero Mutation 单测)<br>- `internal/session`: 会话生命周期存储管理 (创建、追加、原子持久化、倒序元数据列表)<br>- UI 接入 `+ New Task` 与 `Import ZCode` 交互 | **100% 完成** | 全量单测 PASS<br>零修改验证通过 |
| **M5** | **Agent 核心硬核深化** | - `internal/model`: 真实流式 HTTP 客户端 (原生 SSE 流式解析、DeepSeek R1 / Claude 思考流提取、ToolCall 分块聚合 Coalescer)<br>- `internal/tools/scheduler`: DAG 并发工具调度器 (只读并发池加速、副作用串行隔离、Edit 前置读强校验)<br>- `internal/core/context`: Token 预算管理与 Microcompact 历史微压缩引擎 (截断历史工具输出，保持 toolCallId 骨架)<br>- 端到端 DAG 调度与上下文压缩闭环测试 | **100% 完成** | 3并发 40ms 完成验证<br>全量测试 100% PASS |
| **M6** | **MCP 协议与生产级 CLI** | - `internal/config`: 全局配置中心 (`~/.cofellow/config.json` 与环境变量多级回退)<br>- `internal/tools/mcp`: 纯 Go JSON-RPC 2.0 stdio MCP 协议客户端 (支持任意外部工具动态探测与挂载)<br>- `cmd/cli`: 生产级全功能交互式命令行终端 (流式打字机、思考流高亮、工具实时调用) | **100% 完成** | 全量单元测试 PASS<br>无 CGO 编译通过 |
| **M7** | **Subagent 与 Skill 运行时 & Diff 引擎** | - `internal/core/subagent`: 子 Agent 协同体系与管理器 (`Agent` 与 `SendMessage` 工具、上下文隔离、精简成果简报回传、防递归爆炸)<br>- `internal/skills`: 技能解析与运行时 (`.agents/skills`, `.cofellow/skills`, `~/.cofellow/skills` 自动探测、Prompt 注入、`Skill` 工具、`/<skill-name>` 快捷命令)<br>- `internal/tools/diff`: 纯 Go LCS/Myers 差异审查引擎 (统一 Unified Diff、Hunk 聚类、`Edit` 增量可视化) | **100% 完成** | 18个测试包 100% PASS<br>单二进制编译验证通过 |
| **M8** | **代码检索与任务自动化引擎** | - `internal/tools/search`: 纯 Go 极速代码检索 (支持 `**` 通配符的 `glob` 工具、基于正则的 `grep` 多文件搜索、自动过滤二进制与工程干扰目录)<br>- `internal/automation`: 任务存储与调度骨架（SQLite `automations` 表 + 兼容导入旧 `automations.json`，支持单次延迟与分钟间隔重复）<br>- `CronCreate`, `CronList`, `CronDelete` 工具注册与 CLI 快捷指令 (`/cron`, `/find`, `/grep`) | **基础骨架完成（非生产可用）** | 20个测试包 PASS；cron/认领/run 台账/生命周期未对齐，见 `apps/zcode-go/docs/kernel/automation-parity-spec.md` |
| **M9** | **计划模式闭环与原生 UI 强化** | - `internal/core/plan`: 计划模式与人机决策闭环 (`EnterPlanMode`, `ExitPlanMode`, `AskUserQuestion` 工具、方案待审与审批驳回状态机)<br>- `internal/automation/offpeak`: 闲时低峰任务队列 (`OffPeakCreate`, `OffPeakList` 工具)<br>- `internal/ui`: 原生自绘 UI 强化 (工具卡片统一 Diff 增删行色彩高亮、计划模式状态与审批操作条、MyGo 无头 UI 全套测试) | **基础骨架完成（非生产可用）** | 21个测试包 PASS；闲时队列仅内存态、无自动消费，见 `apps/zcode-go/docs/kernel/automation-parity-spec.md` |
| **M10** | **可复用原生自绘组件库与多视图桌面工作台** | - `internal/ui/components`: 独立可开源自绘组件库 (Theme, Badge, Sidebar, PlanCard, ToolCard, DiffView, ReasoningCard, QuestionCard, ArtifactViewer, AutomationView)<br>- `internal/ui`: 多视图桌面工作台 (顶部 `💬 Chat` / `📑 Files & Changes` / `⏱ Automations` 选项卡切换、智能跟随滚动与问答聚焦)<br>- `internal/ui/snapshot_test.go`: 无头高保真全视图片元导出 (真实 PNG 视觉审查闭环) | **100% 完成** | 22个测试包 100% PASS<br>视觉快照无裁切无遮挡 |

---

## 二、每次迭代提交日志（Changelog）

### 2026-11-17
- **Commit `cc972a84`** - `docs: add technical design specifications for mygo-based agent core refactor`
  - 完成系统全景架构设计、Turn 执行循环、记忆系统、工具系统、MyGo 原生 UI 规格文档。
- **Commit `4fe8da58`** - `feat(agent-go): implement pure-Go agent core, turn loop, tools, and AI development guide`
  - 创建规范指南 agent.md。
  - 初始化纯 Go 模块。
  - 完成核心协议类型 `types`、状态机 `machine`、工具集 `tools` 及基于 AST 的 Bash 审计。
  - 实现执行循环 `loop` 并在 `cmd/cli` 跑通终端端到端演示。
- **Commit `78009a78`** - `feat(agent-go): implement memory subsystem and native MyGo UI with headless tests`
  - 完成 `internal/memory` 四大组件：存储 `store`、召回 `recall`、提取 `extraction`、闲时整理 `dream`。
  - 完成 `internal/ui` 原生自绘聊天界面与组件。
  - 基于 MyGo 的 `ui.NewTester` 编写首套无头 UI 自动化测试，验证点击、输入与打断。
  - 交付首个桌面端入口 `cmd/app`。
- **Commit `8dfd467d`** - `feat(agent-go): isolate user data path, implement zcode importer, and add session manager`
  - 数据彻底隔离至 `~/.cofellow/`，保护原生 ZCode 数据。
  - 增加纯只读 ZCode 会话与记忆导入模块 `internal/importer/zcode`。
  - 增加会话存储管理器 `internal/session`。
  - UI 增加 `+ New Task` 与 `Import ZCode`，扩展无头 UI 测试。
- **Commit `ecc080d9`** - `feat(agent-go): implement streaming client, DAG tool scheduler, and microcompact engine`
  - 落地真实流式网络客户端（支持 SSE、Reasoning 深度思考、ToolCall 聚合）。
  - 落地 DAG 并发工具调度器与 Edit 前置读校验。
  - 落地 Token 预算管理与 Microcompact 历史微压缩。
- **Commit `fde6e30a`** - `feat(agent-go): implement MCP stdio client, config manager, and production interactive CLI`
  - 落地全局配置中心（环境变量 + `~/.cofellow/config.json`）。
  - 落地基于 JSON-RPC 2.0 stdio 的纯 Go MCP 客户端。
  - 交付全功能生产级交互式 CLI。
- **Commit `cfe238aa`** - `feat(agent-go): implement subagent coordination, skill runtime, and pure-Go diff engine`
  - 落地子智能体协同体系 `internal/core/subagent`，提供 `Agent` 与 `SendMessage` 工具，支持只读/通用角色隔离与异步执行。
  - 落地技能体系 `internal/skills`，自动发现并解析工程中 `.agents/skills` 与 `~/.cofellow/skills`，提供 `Skill` 工具及快捷调用。
  - 落地纯 Go LCS 统一差异引擎 `internal/tools/diff`，支持 Hunk 折叠并集成至 `Edit` 工具实时预览。
  - 升级 `cmd/cli` 支持 `/skills`、`/agents` 与 `/<skill-name>` 命令。
- **Commit `429e7beb`** - `feat(agent-go): implement codebase search and persistent task automation engine`
  - 落地纯 Go 代码库检索工具 `internal/tools/search`（支持通配符 `glob` 与多文件正则 `grep`，内置二进制与依赖过滤）。
  - 落地任务自动化与调度骨架 `internal/automation`（当时为 `~/.cofellow/automations.json` 原子落盘，后续增加了 SQLite 兼容；只支持相对延迟与分钟间隔触发，cron 等调度语义后补）。
  - 注册 `CronCreate`, `CronList`, `CronDelete` 工具，并在 CLI 终端增加 `/cron`, `/find`, `/grep` 指令。
- **Commit `441db156`** - `feat(agent-go): implement plan mode, offpeak queue, and enhanced native UI with diff styling`
  - 落地计划模式与人机提问闭环 `internal/core/plan`（`EnterPlanMode`, `ExitPlanMode`, `AskUserQuestion` 工具及审批驳回流转）。
  - 落地闲时低峰计算任务队列 `internal/automation/offpeak.go`（`OffPeakCreate`, `OffPeakList` 工具）。
  - 强化 MyGo 原生自绘 UI `internal/ui`（Diff 色彩高亮呈现、计划待审条与审批动作、无头 UI 全套测试）。
- **Commit `0e69d4bd`** - `feat(agent-go): build reusable GUI component library, multi-view workbench, and visual snapshot engine`
  - 交付独立可复用原生自绘组件库 `internal/ui/components`（Badge, Sidebar, PlanCard, ToolCard, DiffView, ReasoningCard, QuestionCard, ArtifactViewer, AutomationView, Theme）。
  - 交付现代三选项卡工作台架构（`💬 Chat`, `📑 Files & Changes`, `⏱ Automations`）。
  - 优化计划横幅折叠机制与澄清问答卡片（紧贴输入栏，直觉化交互）。
  - 解决滚动遮挡问题，引入 `FollowEnd = app.IsStreaming` 策略，保障全屏自由回滚与舒适阅读。
  - 扩展无头自绘快照测试，生成高保真真实效果图，通过全量单元测试与无 CGO 门禁。
- **Commit [HEAD]** - `fix(mygo): configure native project entrypoint, mygo.json and icon for mygo dev`
  - 修复 `mygo dev` 找不到根目录 Go 文件的报错，提供标准根目录原生启动入口 `main.go`。
  - 添加标准 MyGo 配置文件 `mygo.json`（name、identifier、out 配置）。
  - 添加应用图标资产 `resources/icon.png` 与编译忽略规则 `.gitignore`。
  - 验证 `mygo dev` 毫秒级热重载（Watching for changes）及 `mygo build` 自动化多格式打包（deb、tar.gz、desktop）。
