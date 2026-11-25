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
