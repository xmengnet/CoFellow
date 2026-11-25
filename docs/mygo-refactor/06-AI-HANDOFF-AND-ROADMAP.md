# 06 - AI 接手指南、系统不变量与分阶段路线图

> **致接手本项目的 AI / 工程师**：
> 本文是执行工程实现的最高准则。请在编写任何代码之前仔细阅读系统不变量。请严格按阶段迭代，先单测、后集成，先 CLI 内核、后原生 GUI。

---

## 1. 核心系统不变量（Invariants Checklist）

任何代码修改、模块重构或特性扩展，必须保证以下 **5 条铁律** 不被违背：

- [ ] **Invariant 1: 编译绝无 CGO (`CGO_ENABLED=0`)**
  构建必须在任何无 C/C++ 工具链的环境下直接成功运行。平台能力必须通过 `purego` 或 `syscall` 动态链接，不得引入带 CGO 的第三方库（如 `mattn/go-sqlite3` 应替换为 `modernc.org/sqlite`）。
- [ ] **Invariant 2: 工具历史严格闭合（No Dangling Tool Calls）**
  模型调用产生多少个 `ModelToolCall`，在下一次请求发送给模型前，历史消息中必须同步且完整注入对应 `toolCallId` 的 `ToolResult`（无论是成功、报错或用户拒绝）。严禁在历史中留下悬空的工具调用。
- [ ] **Invariant 3: 单调序列不回退（Strict Monotonic EventSeq）**
  会话全局 `sequenceNumber` 必须单调严格递增，重放客户端状态必须与实时事件流应用完全等价。
- [ ] **Invariant 4: 记忆系统目录与格式完全互操作**
  记忆存储目录必须遵循 `~/.zcode/cli/memories/projects/<hash>/memory/`，文件头必须是标准 YAML Frontmatter（包含 `name`, `description`, `metadata.type`），`MEMORY.md` 仅作为轻量索引行，不得写入正文。
- [ ] **Invariant 5: UI 与后台解耦（Update via win.Update）**
  所有后台 Goroutine（Agent Loop、网络请求、工具执行）严禁直接读写 `ui.Context` 或修改 UI 绑定的数据结构，必须通过 `win.Update(func() { ... })` 派发至主线程执行变更。

---

## 2. 研发路线图与验收门禁（Roadmap & Milestones）

### Milestone 1: 纯 Go Agent 核心微内核 (CLI 模式)
- **目标**：不启动任何窗口，仅在终端跑通完整的 Agent 对话与工具循环。
- **任务分解**：
  1. 定义 `internal/core/types`（消息、工具调用、Token 统计等核心结构体）。
  2. 实现 `internal/core/machine`（Turn 状态机，编写覆盖全部分支的单元测试）。
  3. 实现内置工具：`Read`, `Write`, `Edit`, `Glob`, `Grep`。
  4. 实现基于 `mvdan.cc/sh/v3/syntax` 的 Bash AST 审计与命令执行器。
  5. 实现 `internal/core/loop`（对接 OpenAI/Claude 兼容 API，支持流式 Token 提取与工具调用解析）。
- **验收标准**：
  - 在终端运行 `go run ./cmd/cli`。
  - 用户输入：“*帮我读取当前目录下的 package.json 并把版本号修改为 1.0.0*”。
  - Agent 成功调用 `Read`，随后调用 `Edit` 准确替换，成功返回并在终端输出结果。

---

### Milestone 2: 完整记忆系统闭环 (Memory Subsystem)
- **目标**：与现存的 ZCode 记忆库无缝互通，实现两阶段检索与后台异步提取。
- **任务分解**：
  1. 实现 `internal/memory/store`（解析与序列化 YAML Frontmatter，读写 `MEMORY.md`）。
  2. 实现 `internal/memory/recall`（读取 Manifest，调用轻量模型按 JSON Schema 挑选前 5 个最相关文件并注入 `<system-reminder>`）。
  3. 实现 `internal/memory/extraction`（对话结束后在后台 Goroutine 启动专用 Memory Agent，提取新事实写入）。
  4. 实现 `internal/memory/dream`（`.consolidate-lock` 文件锁与定时整理逻辑）。
- **验收标准**：
  - 启动 CLI 对话告诉 Agent：“*我喜欢使用纯 Go 编写代码，不要用 CGO*”。
  - 会话结束后，检查 `~/.zcode/cli/memories/.../`，自动生成了符合规范的 `prefer-pure-go.md`，且 `MEMORY.md` 中正确追加了对应条目。
  - 开启新会话询问：“*我刚才对编译有什么要求？*”，Agent 在收到问题后自动通过 Selector 召回该记忆并准确回答。

---

### Milestone 3: MyGo 原生自绘桌面端集成 (Native UI)
- **目标**：接入 MyGo 框架与 `package ui`，实现超轻量桌面窗口。
- **任务分解**：
  1. 初始化 `cmd/app`，配置 MyGo 窗口生命周期。
  2. 构建自绘聊天流（`ui.List` + `markdown.Stream` / `markdown.View`）。
  3. 构建工具卡片组件（展示工具名称、执行状态、可折叠输入输出）。
  4. 接入代码审查 Diff 组件（`ui/editor` DiffView），在 Agent 修改文件时高亮差异。
  5. 将后台 Agent Runtime 通过 `win.Update` 与前端视图状态双向绑定。
- **验收标准**：
  - 运行 `go run ./cmd/app`，窗口在 50ms 内启动。
  - 常驻内存监控显示占用不超过 60MB。
  - 大模型生成长文本时，Markdown 呈现平滑打字机动画，无任何卡顿或画面撕裂。

---

## 3. 常见陷阱与避坑指南

1. **避免在 `ui.View` 闭包外访问 `ui.Element`**：
   MyGo 的 `package ui` 采用即时模式 Arena 内存池，Element 在每一帧结束时即失效。跨帧保存状态必须使用 `ui.Handle` 或普通 Go struct。
2. **Bash 审计必须处理多重管道和逻辑运算符**：
   严禁使用简单的 `strings.HasPrefix(cmd, "ls")`！必须通过 `syntax.Walk` 遍历 AST 中的每一个叶子节点，防范 `ls && rm -rf /` 这样的组合攻击。
3. **Edit 工具必须是唯一匹配**：
   如果 `old_string` 在文件中出现多次，或者未在文件中找到，必须直接报错拒绝写入，严禁猜测替换位置。
4. **模型流式断流恢复**：
   网络闪断时，若已部分消费 Token，必须基于已经落盘的工具历史或断点发起续写，不能直接重发第一轮 Prompt 导致重复扣费和重复执行工具。

---

## 4. 下一步行动建议
接手的 AI 或工程师，建议直接从 **Milestone 1** 启动：
在项目根目录下创建 Go 模块（或独立子包），实现 `internal/core/types` 与 `turn-machine`，编写并通过第一批单元测试！
