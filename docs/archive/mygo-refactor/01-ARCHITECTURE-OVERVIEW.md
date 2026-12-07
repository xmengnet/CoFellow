# 01 - 总体架构与系统设计

## 1. 进程模型与分层架构对比

### 1.1 原版 ZCode（四进程拓扑）
```
+-------------------------------------------------------------------------+
| [Electron App]                                                          |
| ├─ Renderer 进程 (React 19 + Zustand)                                   |
| │     ↕ (Electron IPC / MessagePort)                                    |
| ├─ Main 进程 (窗口管理、原生能力、Relay 中转)                            |
| │     ↕ (IPC)                                                           |
| ├─ Window Host 进程 (每个窗口唯一，维持 Controller 投影)                |
| │     ↕ (stdio NDJSON - ZCode Protocol)                                 |
| └─ zcode-cli 子进程 (每个 WorkspaceKey 独立进程，负责 Agent 权威状态)    |
+-------------------------------------------------------------------------+
```
**问题**：跨 4 个进程传递事件和 Token 流，序列化反序列化损耗严重，任何一个环节异常都会出现孤儿进程或事件丢失。

### 1.2 MyGo 重构版（单进程多协程原生拓扑）
```
+-------------------------------------------------------------------------+
| [MyGo 桌面应用 - 唯一 OS 进程]                                           |
|                                                                         |
| ┌─────────────────────────────────────────────────────────────────────┐ |
| │ 主线程 (Main Thread): GUI 事件循环                                   │ |
| │ - MyGo AppKit/Win32/GTK 原生窗口事件驱动                             │ |
| │ - package ui 界面自绘 (GPU 加速 / 双缓冲 Arena 内存池)                 │ |
| │   * Markdown Stream 视图 (平滑 Reveal 渲染)                         │ |
| │   * 代码 Diff 视图 (ui/editor)                                      │ |
| │   * Ghostty 嵌入式终端 (plugins/terminal)                           │ |
| └───────────────────────────────▲─────────────────────────────────────┘ |
|                                 │                                       |
|                                 │ win.Update(func()) / Channel[T]       |
|                                 │ (零跨进程开销，指针安全传递)          |
| ┌───────────────────────────────▼─────────────────────────────────────┐ |
| │ 后台 Goroutine 工作池 (Agent Runtime)                                │ |
| │ ├─ Turn Loop 执行循环 (Context / Abort 传播)                         │ |
| │ ├─ DAG 工具并发调度器 (sync.WaitGroup / 并行只读 / 串行写)            │ |
| │ ├─ 记忆子系统 (两阶段 Selector 召回 / 异步提取 / 闲时整理)           │ |
| │ ├─ LLM 流式网络客户端 (HTTP/2 SSE / Reasoning 标签提取)             │ |
| │ └─ SQLite 本地存储 (modernc.org/sqlite 纯 Go 驱动)                   │ |
| └─────────────────────────────────────────────────────────────────────┘ |
+-------------------------------------------------------------------------+
```

---

## 2. 核心技术栈与无 CGO 规则

为保证项目极致便携、跨平台静态编译和零外部编译依赖，严格执行以下技术选型约束：

### 2.1 铁律：`CGO_ENABLED=0`
- 绝不引入 `import "C"`。
- 底层操作系统调用（macOS Metal/AppKit、Windows D3D11/Win32、Linux GTK3/OpenGL）统一通过 MyGo 内部的 `ebitengine/purego`（动态加载 `.dylib`/`.so`/`.dll` + 汇编 Trampoline）和标准库 `syscall` 完成。
- **构建命令**：
  ```bash
  CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o zcode-agent ./cmd/app
  ```

### 2.2 核心依赖选型清单

| 能力域 | 依赖包 | 理由与说明 |
|---|---|---|
| **GUI 引擎** | `github.com/egoist/mygo` | 桌面外壳，窗口管理，本地原生能力封装 |
| **自绘 UI 库** | `github.com/egoist/mygo/ui` | 纯 Go 自绘 UI，内置 Markdown 流式渲染器与 Editor |
| **Shell 语法分析** | `mvdan.cc/sh/v3/syntax` | 工业级 POSIX Shell 解析器，用于精准提取命令 AST 和只读白名单判定 |
| **嵌入式 SQLite** | `modernc.org/sqlite` | 纯 Go 编写的 SQLite 驱动，无 CGO 依赖，支持事务与并发读 |
| **YAML 解析** | `gopkg.in/yaml.v3` | 记忆文件 Frontmatter 解析与序列化 |
| **MCP 客户端** | `github.com/mark3labs/mcp-go` | 官方标准 Go MCP 协议实现，支持 stdio/SSE |
| **代码 Diff 算法** | `github.com/sergi/go-diff/diffmatchpatch` | 精确计算文件补丁并支持 Hunk 级比对 |

---

## 3. 核心目录与工程分层结构

```text
zcode-mygo/
├── cmd/
│   ├── app/                    # 桌面 GUI 入口 (基于 mygo)
│   └── cli/                    # 无头 CLI 入口 (支持终端交互与自动化)
├── internal/
│   ├── core/                   # Agent 执行内核
│   │   ├── machine/            # Turn 状态机定义与迁移逻辑
│   │   ├── loop/               # Turn Loop 执行主循环
│   │   ├── context/            # 上下文装配器、Token 预算、Microcompact 截断
│   │   └── types/              # 协议核心数据类型 (完全对齐 ZCode Protocol)
│   ├── memory/                 # 记忆系统 (完全兼容 ZCode 存储规范)
│   │   ├── store.go            # Markdown + YAML Frontmatter 读写与 MEMORY.md 维护
│   │   ├── recall.go           # 两阶段 Selector 检索器
│   │   ├── extraction.go       # 异步 Extraction 调度与执行子循环
│   │   └── dream.go            # 闲时文件锁与冗余整合 (Consolidation)
│   ├── tools/                  # 工具系统
│   │   ├── registry.go         # 工具注册表
│   │   ├── scheduler.go        # DAG 并发拓扑调度器
│   │   ├── builtin/            # 内置核心工具 (read, write, edit, glob, grep)
│   │   ├── bash/               # 基于 AST 的 Bash 安全审计与执行
│   │   └── mcp/                # MCP 外部工具集成
│   ├── model/                  # LLM 客户端抽象 (流式、Reasoning、Token 统计)
│   └── ui/                     # 基于 mygo/ui 的原生界面呈现
│       ├── app.go              # 顶层窗口与状态持有
│       ├── chat.go             # 聊天会话流、用户输入框、打字机
│       ├── tool_view.go        # 工具调用卡片、执行状态与输出折叠
│       └── diff_view.go        # 代码修改 Diff 审查组件
└── test/                       # 回归与集成测试集
```
