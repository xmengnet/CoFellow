# 子智能体管理与配置规格 (Subagent Management Spec)

本文档定义 Go 版 ZCode (CoFellow) 子智能体的存储规范、数据模型、运行时编排以及设置页交互标准，对齐原版 ZCode TypeScript 实现 (`packages/shared/src/subagents-types.ts`、`packages/services/src/subagents/` 以及 `apps/zcode-cli/packages/bootstrap/src/subagents.ts`)。

---

## 1. 核心原则与单一事实源

1. **唯一事实源**：
   - 内置子智能体：运行时注册，默认不可删除/重命名；
   - 用户自定义子智能体：以 Markdown 文件形式落盘于 `{AppHome}/agents/*.md`（默认 `~/.cofellow/agents/`）；
   - 工作区子智能体：以 Markdown 文件形式落盘于 `<workspace>/.zcode/agents/*.md`；
   - 启用/停用与内置模型覆盖状态：统一保存在 `{AppHome}/v2/agents-state.json`。
2. **禁止假开关/假状态**：UI 中的开关与修改必须直接持久化到磁盘并同步至 `subagent.Manager`，刷新或重启后保持一致。
3. **安全写盘**：测试环境下写盘必须通过 `config.GuardedWrite`，且 AppHome 必须在临时目录下，杜绝破坏真实用户数据。

---

## 2. 数据结构与 ID 规范

### 2.1 状态 ID 生成
统一使用 `createAgentStateId`：
```text
format: ${source}:${scope}:${strings.ToLower(strings.TrimSpace(name))}
示例:
  内置: built-in:built-in:general-purpose
  用户: user:user:code-reviewer
  工作区: user:workspace:project-tester
```

### 2.2 SubagentSpec 规格定义
- `Type`: SubagentType（类型标识，内置为 `general-purpose`, `Explore`, `code-search`，自定义为名称 lowercase）
- `Name`: 显示名称（3-50字符，仅允许字母、数字、连字符、下划线）
- `Description`: 功能描述（必填）
- `SystemPrompt`: 核心提示词正文（必填）
- `Color`: 预设颜色标签（`red`, `blue`, `green`, `yellow`, `purple`, `orange`, `pink`, `cyan`）
- `AllowedTools`: 允许工具列表（为空表示继承父级所有安全工具）
- `DisallowedTools`: 禁止使用的工具列表
- `MaxSteps`: 步数提醒阈值（默认 15）。**不是硬上限**：超过后子代理只收到一次
  「该收尾了」的提醒，仍可继续工作，详见
  [step-limit-and-turn-exit-spec.md](step-limit-and-turn-exit-spec.md)
- `InjectAgentsMd`: 是否注入工作区 `AGENTS.md`（默认 `true`）
- `ModelSelection`: 指定模型覆盖（ProviderID, ModelID, ReasoningLevel）
- `Scope`: `built-in` | `user` | `workspace`
- `Source`: `built-in` | `user` | `plugin`
- `Enabled`: 启用状态（布尔值，持久化于 `agents-state.json`）
- `ReadOnly`: 是否只读（内置和插件为只读，用户和工作区自定义可编辑/删除）
- `Path`: 文件所在绝对路径

---

## 3. Markdown 文件格式规范

自定义子智能体采用带 YAML Frontmatter 的 Markdown 格式存储（与原版完全兼容）：

```markdown
---
name: "code-reviewer"
description: "审查代码质量与规范，发现潜在缺陷"
color: "purple"
model: "openai/gpt-4o"
thoughtLevel: "high"
tools:
  - read
  - diff
disallowedTools:
  - bash
  - write
maxTurns: 10
injectAgentsMd: true
---
你是一名专业的代码审查专家。请仔细阅读并检查相关代码变更，重点检查代码规范、潜在并发问题与边界安全。
```

---

## 4. 运行时与工具联动

1. **类型发现**：`AgentTool` 的参数 schema 与描述动态从 `subagent.Manager` 获取当前所有**已启用**的子智能体列表。
2. **严防静默降级**：调用未知或已禁用的 `subagent_type` 时，明确返回错误及当前可用列表，不再静默回退为 `general-purpose`。
3. **上下文提示词注入**：
   - 顺序：基础 Spec 系统提示词 → (若 `InjectAgentsMd` 为真) 工作区 `AGENTS.md` → 全局用户指令 (`~/.cofellow/AGENTS.md`)。
4. **运行中消息（引导）**：`SendMessage` 命中运行中的实例时不做新轮次，而是调用
   `TurnLoop.Steer` 把正文投递给当前轮，在下一个模型步开始前追加为 user 消息
   （对齐原版 `message-steering.ts` 的 `delivery: "guide"`）。投递前等待轮次跨过起点
   （200ms 窗口），超时如实报错，不假装送达。
5. **冷恢复**：实例表纯内存。`SendMessage` 遇到未知 `agentID` 时先通过
   `SessionLoader` 从持久化子会话恢复历史、身份与终态，再走正常续跑；
   续跑的事件与落盘写回**同一条**子会话，不新建。存储无记录时保持 `not found`。
   恢复出的 `WorkspacePath` / `ProjectRoot` 必须随实例保留，续跑继续在派生时的
   执行目录里跑；续跑前还要重新解析规格，规格已删除或停用时直接拒绝，
   绝不能拿零值 spec 继续（否则会丢掉工具白名单与 `permissionMode` 收紧）。
6. **已结束实例的异步恢复**：有父会话时，`SendMessage` 命中终态实例立即返回
   ack（`resuming in the background`），续跑在后台协程执行，结果通过
   `task-notification` 回到父会话；没有父会话（CLI 直接调用）时保持同步返回。
   后台续跑不随父轮取消，只能由 `TaskStop` / 进程退出显式停止。
7. **结构化用量**：每轮结束用 `TurnLoop.LastTurnDetail` 采集 token、工具调用数
   与耗时，按实例跨续跑累加。同步 hand-back、完成通知与 `TaskOutput` 都输出
   `<usage>`（`subagent_tokens` / `tool_uses` / `duration_ms`）；
   `TaskOutput` 另带 `Last activity` 与是否在等审批。
8. **可读输出文件**：记录器为每个子会话写
   `<会话库根>/subagent-output/<sessionID>.md`（Markdown transcript），
   后台启动消息以 `<output_file>` 交给父模型，可直接用 `Read` 读取；
   文件不可用时退化为纯 `TaskOutput` 指引（对应原版 `canReadOutputFile` 分支）。
   终态 transcript 与可读输出都会过滤 `Synthetic` 消息：步数/重复调用提醒、
   上下文公告只给模型看，不能落成子会话里的用户气泡，也不能在冷恢复续跑时
   被当成旧上下文再次回放。
9. **停滞提醒**：后台实例首次 15 分钟无真实进度（模型步完成 / 工具开始或结束）
   即向父会话投递 `<background-agent-stall>`，之后每次翻倍、上限 4 小时；
   任何进度重置节奏，等待用户审批期间不发提醒。提醒在出队时重新校验实例
   仍在运行，已完成/已停止的过时提醒直接丢弃。
10. **定义目录热监听**：Runtime 以 2 秒轮询用户 `{AppHome}/agents`、
    工作区 `.zcode/agents`、插件投影目录与 `agents-state.json` 的指纹；
    外部编辑 Markdown 或切换启用态后自动 `Manager.Reload()`，
    下一次派发即使用新规格，无需重启。运行中的实例保留各自规格快照。

---

## 5. 设置页 UI 规范

1. **导航与分组**：
   - 顶部搜索：支持按名称和描述即时过滤；
   - 作用域标签：全部 (All) / 内置 (Built-in) / 用户自定义 (User) / 工作区 (Workspace)；
   - 顶部操作：「+ 新建子智能体」按钮。
2. **列表卡片**：
   - 标题行：颜色标记、名称、Scope 徽标、启用/停用开关（用户子智能体支持切换）；
   - 正文：功能描述、工具清单 Tag、模型覆盖 Tag、步数 Tag；
   - 底部操作：内置规格支持“查看提示词”；自定义规格支持“编辑”、“删除”。
3. **编辑/新建表单**：
   - 校验：名称格式与唯一性、描述非空、提示词非空；
   - 保存即原子写盘并刷新内存规格表。
