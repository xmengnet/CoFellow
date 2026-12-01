# CoFellow (AI 开发规范与工程指南)

> **适用范围**：本文档是所有接手 **CoFellow**（前身是 ZCode 的 MyGo 重构分支）的 AI 智能体与工程师必须严格遵守的最高行为准则。
> 在进行任何代码编写、重构或测试前，请务必完整阅读并严格遵守本文档。
>
> **仓库定位变更**：本仓库原为 ZCode 仓库的 `apps/zcode-go/` 子目录，2026-11-26
> 通过 `git subtree split` 独立成库，180 个提交的作者、时间与提交信息均原样保留。
> 因此本文档中出现的 `apps/zcode-go` 历史路径指的就是当前仓库根目录。
>
> **学习入口**：第一次接手先读 [docs/learn/README.md](docs/learn/README.md)；
> 代码放置与日常写法见 [docs/learn/project-conventions.md](docs/learn/project-conventions.md)。

---

## 1. 项目愿景与架构定位

本项目旨在基于 **Go 语言** 与 **MyGo 原生自绘框架（`/home/user/VSCode/mygo/`，纯 Go 自绘 UI）**，完全兼容并重写 ZCode 的核心能力：
- **核心内核**：Turn 状态机（TurnMachine）、执行循环（Turn Loop）、DAG 工具调度与安全审计。
- **记忆系统**：两阶段 Selector 召回、异步 Extraction 提取、闲时 Dream 整合，与 ZCode 现有记忆库（`~/.zcode/cli/memories/`）100% 互操作。
- **原生 UI**：基于 MyGo `package ui` 实现流式 Markdown（自动语法闭合、逐词平滑淡入）、代码审查 DiffView、Ghostty 原生终端。
- **性能基准**：单二进制跨平台分发（15MB~25MB）、冷启动 < 50ms、常驻内存 < 60MB。

---

## 2. 五大系统不变式（Core Invariants - 绝对红线）

任何代码修改若违反以下任意一条，视为严重违规，不得合入：

### 🔴 铁律 1: 绝对无 CGO (`CGO_ENABLED=0`)
- **禁止任何形式的 `import "C"`**。
- 所有系统级调用（图形驱动、窗口句柄、剪贴板）必须通过 MyGo 内置的 `ebitengine/purego` 动态符号加载或标准库 `syscall` 实现。
- 严禁引入依赖 CGO 的第三方库（例如：SQLite 必须使用纯 Go 实现的 `modernc.org/sqlite`，严禁使用 `mattn/go-sqlite3`）。
- **验证命令**：`CGO_ENABLED=0 go build ./...` 必须随时可成功编译。

### 🔴 铁律 2: 工具历史严格闭合（No Dangling Tool Calls）
- 模型在一次推理中返回的所有 `ModelToolCall`，在下一次向模型发起上下文组装前，必须在历史消息中同步闭合对应的 `ToolResult`（无论成功、失败、超时或用户拒绝）。
- 严禁产生孤儿工具调用或缺失结果的调用，否则会导致模型上下文混乱。

### 🔴 铁律 3: 事件序列单调严格递增（Strict Monotonic EventSeq）
- 会话内的 `SessionEvent.SequenceNumber` 必须全局严格单调自增（1, 2, 3...），不可重复、不可回退。
- 基于历史快照归约（Reducer）得到的状态必须与实时事件流应用得到的状态严格等价（`reduce(transcript) ≡ reduce(events)`）。

### 🔴 铁律 4: 记忆系统规范 100% 互操作
- 存储路径必须严格匹配：`~/.zcode/cli/memories/projects/<project-hash>/memory/`。
- 每个事实文件必须由标准 YAML Frontmatter（包含 `name`, `description`, `metadata.type`）与 Markdown 正文组成。
- `MEMORY.md` 仅包含单行索引指针，严禁把事实正文直接写入索引。

### 🔴 铁律 5: UI 状态更新必须跨协程派发（Thread-Safe via `win.Update`）
- MyGo 的 `package ui` 采用即时模式 Arena 内存池，`ui.Element` 绝不能跨帧或跨 Goroutine 持有。
- 后台 Goroutine（网络请求、Agent 执行、工具运行）向 UI 派发状态变更时，**必须且只能** 通过 `win.Update(func() { ... })` 闭包委托给主事件循环执行。

---

## 3. 标准开发与修改工作流（AI Modification Workflow）

每当接到新功能开发、缺陷修复或重构任务时，必须严格按以下 5 步循环推进：

```mermaid
flowchart TD
    A[1. 需求与上下文分析] --> B[2. TDD: 编写失败的单元测试]
    B --> C[3. 实现最小可用代码]
    C --> D[4. 验证测试与无 CGO 编译]
    D --> E{全量通过?}
    E -- 否 --> C
    E -- 是 --> F[5. 规范 Git 提交]
```

### 第一步：明确设计边界与接口契约
- 先查 [docs/README.md](docs/README.md) 找到对应领域的规格文档：
  内核与编排在 `docs/kernel/`，UI 在 `docs/ui/`，配置在 `docs/config/`。
  进度与已知差距见 [docs/status/PROGRESS.md](docs/status/PROGRESS.md)。
- 立项期的全景设计在 [docs/mygo-refactor/](docs/mygo-refactor/)，保留作为设计溯源；
  部分内容已过时，以 `docs/kernel/` 与进度看板为准。
- 确认本次改动影响的数据结构、所有权以及是否涉及协议更新。

### 第二步：编写或更新单元测试（测试先行）
- 在对应的 `_test.go` 中编写能复现问题或覆盖新特性的单元测试。
- 遵循命名规范：`Test<StructName>_<MethodName>_<Scenario>`。

### 第三步：编写符合 Go 习惯的简洁代码（Idiomatic Go）
- 错误处理优先使用显式 `if err != nil { return fmt.Errorf(...) }`，包裹清晰的上下文错误链。
- 并发使用 `context.Context` 贯穿传递超时与取消信号（支持用户随时打断 Agent）。
- 避免使用大锁，合理使用 `sync.RWMutex` 或通道（Channel）同步状态。

### 第四步：执行全量测试与门禁验证
在提交前，必须在终端执行以下完整检查：
```bash
# 1. 进入仓库根目录（即 Go 模块目录）
cd ~/VSCode/CoFellow

# 2. 纯 Go 强制编译检查 (绝无 CGO)
CGO_ENABLED=0 go build ./...

# 3. 静态语法与代码规范扫描
go vet ./...

# 4. 分层/依赖方向规则（pkg 不得依赖 internal，内核不得依赖 UI/HTTP）
go test ./test/arch/ -v

# 5. 执行全量单元测试 (带详细输出；-race 需 CGO_ENABLED=1)
CGO_ENABLED=1 go test -v -race ./...
```

### 第五步：规范 Git 提交
- 遵循 [Conventional Commits](https://www.conventionalcommits.org/) 规范。
- 提交信息必须用中文或英文清晰阐述：
  - **修改原因（Why）**
  - **核心机制（How）**
  - **测试覆盖（Validation）**

示例：
```bash
git commit -m "feat(core): implement TurnMachine state transitions and validation

- Add TurnPhase definitions matching ZCode runtime protocol
- Enforce valid state transition graph with mutex protection
- Add comprehensive test suite covering all legal and illegal transitions"
```

---

## 4. 目录结构与各包职责

分层原则：**内核 / 传输 / 客户端 / 表现**四层，依赖只能自上而下。
判断一个新包该放哪：先问「它知道 HTTP 吗」「它知道窗口吗」——两个都不知道的属于内核。

```text
.
├── cmd/                              # 每个目录一个可执行程序
│   ├── app/                          # 桌面 GUI（mygo + package ui）
│   ├── cli/                          # 终端交互式 CLI（无 GUI 的完整客户端）
│   ├── web/                          # Web 端（JSON + SSE，内嵌前端产物）
│   ├── remote/                       # 无头远程宿主（起 webapi + 连网关）
│   └── gateway/                      # 远控中继网关
├── mobile/                           # React Native 手机端（Expo，独立 Node 工程）
├── internal/
│   │
│   ├── ── 内核层：不知道 HTTP，也不知道窗口 ──
│   ├── core/                         # Agent 执行内核
│   │   ├── types/                  # 协议核心数据结构 (ModelToolCall, TurnEvent 等)
│   │   ├── machine/                # Turn 状态机与生命周期
│   │   ├── loop/                   # Turn Loop 执行主循环
│   │   ├── context/                # Token 预算管理与 Microcompact 微压缩
│   │   ├── permission/             # 审批请求表与风险分级
│   │   ├── plan/                   # 计划模式控制器
│   │   ├── subagent/               # 子代理编排
│   │   └── hooks/                  # 生命周期钩子
│   ├── agent/                        # Runtime 装配 + Service 编排层
│   ├── memory/                       # 记忆子系统 (100% 兼容 ZCode 记忆格式)
│   ├── tools/                        # 工具系统（内置 / MCP / DAG 调度）
│   ├── model/                        # LLM API 客户端 (流式 SSE、Reasoning 标签)
│   ├── session/ project/ worktree/   # 会话 / 项目 / worktree 持久化
│   ├── config/ skills/               # 配置 / 技能
│   ├── usage/ automation/ plugin/    # 用量 / 自动化 / 插件
│   ├── sqliteutil/ buildinfo/ powermgr/ terminal/ notify/ importer/
│   │
│   ├── ── 传输层：知道 HTTP，不知道窗口 ──
│   ├── webapi/                       # JSON + SSE 接口（会话/项目/工具/设置/事件流）
│   ├── webstatic/                    # 前端产物的 embed + 静态托管 + SPA 回退
│   ├── gateway/                      # 手机 ↔ 桌面的中继（只搬字节，不懂业务）
│   ├── remote/                       # 隧道协议与桌面侧隧道客户端
│   └── remotehost/                   # 远控设备与配对管理
│   │
│   ├── ── 客户端层：手机侧，不依赖渲染框架 ──
│   ├── mobile/
│   │   ├── link/                     # 配对链接解析（纯函数）
│   │   ├── cache/                    # 离线缓存（SQLite）
│   │   └── policy/                   # 缓存白名单（纯函数）
│   └── legacy/webview/               # WebView 手机客户端（待原生版取代后整体删除）
│   │
│   ├── ── 表现层：知道怎么画，不知道连的是谁 ──
│   ├── chat/
│   │   ├── model/                    # 消息片段模型 + 顺序推导（纯数据）
│   │   └── view/                     # Markdown / 代码块 / 公式 / Mermaid 渲染
│   └── ui/                           # 桌面外壳：窗口、顶栏、侧栏、设置、模态
│   └── hostnotify/                   # 桌面托盘与系统通知
├── pkg/                              # 可独立复用的纯内核（不依赖 internal）
│   ├── mermaid/                      # Mermaid 图表解析、排版与 SVG 生成
│   ├── gitgraph/                     # Git 提交图谱读取与泳道布局
│   └── modelcatalog/                 # 内嵌模型能力目录（models.dev 快照）
└── test/                             # 端到端集成测试与跨平台用例
```

**三条必须守住的依赖方向**（都有测试或 go list 可查）：

| 规则 | 原因 |
| --- | --- |
| `chat/model`、`chat/view` 不导入 `internal/ui` | 原生手机端要复用它们；一旦反向依赖，手机端就得把 44k 行桌面外壳一起链进去 |
| `webstatic` 不导入 `webapi`，也不导入任何内核包 | 它是纯静态托管；WebView 客户端只该为 embed 付这个代价，不该链进整个 Agent |
| 内核层不导入 `webapi` / `ui` / `legacy` | 反向依赖会让 CLI 与无头部署被迫带上 GUI 或 HTTP |
| `pkg/*` 不导入 `internal/*` | 纯内核要能单独测试、单独开源；反向依赖会把产品代码拖进来 |

以上四条由 `test/arch` 自动检查；新增边界时同步补规则。

---

## 5. 常见陷阱与避坑准则

1. **绝对不要向 `MEMORY.md` 写入正文**：
   `MEMORY.md` 必须保持纯索引（`- [标题](slug.md) — 一句话描述`），因为它在每个会话首次组装配系统提示词时被注入（上限 200 行 / 25KB，超限截断并警告），正文写入会导致系统提示迅速膨胀、并把更靠后的索引条目挤出上下文。
   详见 [docs/mygo-refactor/03-MEMORY-SUBSYSTEM.md](docs/mygo-refactor/03-MEMORY-SUBSYSTEM.md) §2.4。
2. **`Edit` 工具的字符串替换必须唯一**：
   在实现 `Edit` 工具时，如果 `old_string` 在目标文件中出现 0 次或超过 1 次，必须直接返回明确错误，绝对不能盲目猜测或强制替换第一处。
3. **Bash 命令审计必须用 AST，禁止正则**：
   像 `echo dangerous > file.txt` 或者 `cat a && rm -rf b`，简单正则很容易被管道、重定向或 subshell 绕过，必须通过 `mvdan.cc/sh/v3/syntax` 遍历 AST 树检查全部叶子节点。
4. **MyGo UI 的 Element 生命周期**：
   在 `ui.View(func(c *ui.Context) { ... })` 内部生成的 `ui.Element` 仅在当前帧有效，绝不能将其赋值给全局变量或在 Goroutine 中跨帧操作。
