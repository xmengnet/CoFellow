# MyGo 重构 ZCode Agent 核心工程设计与规格文档

> **项目目标**：基于 **Go 语言** 与 **MyGo 框架（/home/user/VSCode/mygo/，含纯 Go package ui 原生自绘引擎）**，提取并完全兼容 ZCode 的核心能力（**Agent 运行时、Turn Loop 执行循环、三位一体记忆系统、工具调度与 Bash AST 审计**），打造一款极致轻量、内存占用 <60MB、启动 <50ms、单二进制免 CGO 的下一代桌面 AI Agent 客户端。

---

## 为什么发起本次重构？

原版 ZCode（基于 Electron 41 + TypeScript Monorepo）经过多年演进，积累了极高的工程深度，但同时也面临典型的巨石应用痛点：
1. **多进程 IPC 拓扑复杂**：`Renderer (React 19) ↔ Main ↔ Window Host ↔ zcode-cli (stdio NDJSON)` 四层进程嵌套，跨进程管道容易出现背压丢失、进程死锁和冷启动延迟（2~5秒）。
2. **资源消耗沉重**：空载运行常驻内存 500MB ~ 1.5GB+，打包体积 150MB+。
3. **厚重边缘特性分散核心体验**：手机远控 Relay、SSH/WSL 虚拟连接池、Playwright 浏览器自动化、Office 文档渲染补丁等占据了全仓 60 万行代码的大部分，但日常 Coding Agent 最核心、最具价值的灵魂是其 **执行循环（Turn Loop）** 与 **记忆系统（Memory System）**。

通过 Go 语言并发协程调度与 MyGo 的原生能力，我们可以用原版不到 5% 的代码体积，100% 还原并增强 ZCode 最优秀的 Agent 与记忆体验！

---

## 规格文档索引导航

本目录下包含供任何后续 AI 或工程师接手开发的完整技术与架构规格，请按顺序阅读：

| 章节 | 文件 | 核心内容 |
|---|---|---|
| **01** | [01-ARCHITECTURE-OVERVIEW.md](01-ARCHITECTURE-OVERVIEW.md) | 总体架构、进程拓扑、单二进制与无 CGO 规则、模块依赖边界 |
| **02** | [02-AGENT-LOOP-AND-TURN-MACHINE.md](02-AGENT-LOOP-AND-TURN-MACHINE.md) | TurnMachine 状态机、Turn Loop 执行循环、EventSeq 单调序列、Token 预算与 Microcompact |
| **03** | [03-MEMORY-SUBSYSTEM.md](03-MEMORY-SUBSYSTEM.md) | 记忆系统规格：YAML Frontmatter 格式、两阶段 Selector 检索、异步 Extraction、Dream 文件锁合并 |
| **04** | [04-TOOLING-AND-BASH-SECURITY.md](04-TOOLING-AND-BASH-SECURITY.md) | 工具注册中心、DAG 并发拓扑调度、Read/Edit/Write、基于 `mvdan.cc/sh` 的 Bash AST 审计 |
| **05** | [05-MYGO-NATIVE-UI-SPEC.md](05-MYGO-NATIVE-UI-SPEC.md) | 基于 MyGo `package ui` 的原生界面设计：流式 Markdown、Diff 审查视图、Ghostty 原生终端 |
| **06** | [06-AI-HANDOFF-AND-ROADMAP.md](06-AI-HANDOFF-AND-ROADMAP.md) | **【AI 接手必读】** 系统不变量（Invariants）、分阶段开发卡口、测试用例与工程脚手架 |

---

## 核心设计边界（Design Boundaries）

### 严格纳入（In Scope - 阶段一）
- **Agent 执行内核**：Turn 状态机、动态 Prompt 装配、模型流式客户端（OpenAI/Claude/Gemini/DeepSeek 兼容）。
- **完整记忆闭环**：两阶段 Selector 召回、异步 Extraction 调度、闲时 Dream 文件锁合并、兼容 ZCode `~/.zcode/cli/memories/` 规范。
- **工具沙箱与调度**：只读/并发/破坏性工具 DAG 调度器、Bash AST 静态安全分析拦截、Read/Write/Edit 状态跟踪。
- **MyGo 原生 UI**：基于 MyGo `package ui` 的聊天界面、`ui/markdown` 平滑淡入流式打字、`ui/editor` Diff 代码审查、`plugins/terminal` 终端。

### 后续增量接入（Out of Scope for v1 / Deferred）
- 手机端 WebRTC / Remote Relay 中继服务。
- 复杂的跨主机 SSH / WSL 虚拟连接池（初期统一走本地进程 / 标准终端执行）。
- Playwright 无头浏览器与 Computer Use 驱动。
- Office 文档（Word/PPT/Excel）专用可视化渲染插件。
