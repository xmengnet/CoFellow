# 内置工具自描述注册与动态发现架构规格说明书

> **适用范围**：`apps/zcode-go` 内核工具系统与桌面设置 UI  
> **文档状态**：已实施（2026-12-09 复核）。工具元数据由 `Tool.Metadata()` 单一来源提供，
> `tools.Registry.List()` 供运行时快照，UI 侧通过注入的 `ChatApp.BuiltinToolCatalog`
> 动态发现（`internal/ui/settings_behavior_preferences.go` 用它统计常驻 / 按需工具数），
> 静态切片 `allBuiltinSkills` 与设置页工具卡片均已按本文撤销。  
> **关联规范**：[agent-orchestration-parity-spec.md](agent-orchestration-parity-spec.md)、[kernel-ui-decoupling-spec.md](kernel-ui-decoupling-spec.md)、[AGENTS.md](../../AGENTS.md)

---

## 1. 背景与现状问题

### 1.1 现状缺陷：双端硬编码（Duplication of Truth）
当前 `apps/zcode-go` 中内置工具存在明显的“两端写死”问题：
1. **内核装配硬编码**：在 `internal/agent/runtime.go` 中，每个内置工具都在初始化流程中逐行手动实例化并调用 `reg.Register(...)`。
2. **UI 设置页静态切片硬编码（主要痛点）**：在 `internal/ui/settings_skills.go` 中，定义了静态数组 `allBuiltinSkills`，手工手写了 20 余个工具的名称、分类、描述与图标。
3. **状态脱节风险**：
   - 当内核新增工具（例如 `web_fetch`）时，若 UI 静态数组未同步修改，设置页面完全看不到该工具；
   - 工具描述、只读属性若在工具端修改，UI 界面无法感知；
   - 工具名称若存在大小写差异（如 `WebFetch` vs `web_fetch`），会导致 UI 开关无法正确控制内核工具状态。

### 1.2 改造目标
* **单一事实源（Single Source of Truth）**：工具的所有元数据（名称、描述、分类、只读、破坏性、图标标识）由工具自身定义（`Tool.Metadata()`）。
* **动态发现与反射（Dynamic Discovery）**：UI 设置页通过 `ChatApp.BuiltinToolCatalog` 动态从内核 `Runtime.Tools()`（`tools.Registry.List()`）获取已注册工具列表，彻底移除 UI 侧的静态硬编码切片。
* **零维护成本**：内核只要注册了任何内置工具，运行时即可按 `ToolMetadata` 动态发现
  并（按需加载时）通过 `ToolSearch` 取回其 schema，见
  [tool-search-spec.md](tool-search-spec.md)。
* **工具元数据不再进入设置页**（2026-11-28 修订）：本规格第 4 节原文提到的
  「设置页自动呈现卡片」已撤销——技能页只列 `SKILL.md`，工具清单（含插件 MCP 工具）
  既不是技能也不是用户可操作的配置项。工具归属与启停在「插件」与「MCP 服务器」两页，
  上下文预算由「常规 → 工具加载」控制。

---

## 2. 核心架构设计

```mermaid
flowchart TD
    subgraph BuiltinTools["内置工具包 (internal/tools/...)"]
        T1["Read / Write / Edit (files.go)"]
        T2["BashTool (bash.go)"]
        T3["Glob / Grep (search.go)"]
        T4["TodoWrite / TodoRead (todo.go)"]
        T5["WebFetchTool (web_fetch.go)"]
        T6["Diff / Agent / Plan / Cron / Skill..."]
    end

    subgraph Metadata["自描述元数据 (ToolMetadata)"]
        MD["Name, Description, Parameters, ReadOnly\n+ Category (分类)\n+ DisplayTitle (可选展示名)\n+ Icon (图标标识)"]
    end

    subgraph Registry["工具注册中心 (tools.Registry)"]
        REG["Register(Tool) / Replace(Tool) / List() []ToolMetadata"]
    end

    subgraph Runtime["Agent 运行时 (Runtime)"]
        RT["Runtime.Tools() -> 返回已注册元数据清单"]
    end

    subgraph UI["设置页动态渲染 (settings_skills.go)"]
        Catalog["app.BuiltinToolCatalog() 动态注入"]
        Renderer["动态按 Category 分类聚类渲染\n+ 只读能力清单\n+ WebSearch 真实配置开关\n+ 实时过滤与搜索"]
    end

    BuiltinTools -->|实现 Metadata()| Metadata
    Metadata --> REG
    REG --> RT
    RT -->|依赖注入| Catalog
    Catalog --> Renderer
```

---

## 3. 详细接口契约设计

### 3.1 `ToolMetadata` 扩展（`internal/tools/tool.go`）
在原有元数据结构基础上，增加可选的 UI 呈现字段：
```go
type ToolMetadata struct {
	Name                    string `json:"name"`
	Description             string `json:"description"`
	Parameters              any    `json:"parameters"`     // JSON Schema 对象
	ReadOnly                bool   `json:"readOnly"`       // 是否纯只读
	Destructive             bool   `json:"destructive"`    // 是否具有破坏性
	ConcurrentSafe          bool   `json:"concurrentSafe"` // 是否并发安全
	RequiresUserInteraction bool   `json:"requiresUserInteraction,omitempty"`

	// --- 动态发现与呈现扩展字段 ---
	Category     string `json:"category,omitempty"`     // 业务分类（如："代码操作"、"网络检索"、"终端执行"等）
	DisplayTitle string `json:"displayTitle,omitempty"` // 可选展示名（默认回退到 Name）
	Icon         string `json:"icon,omitempty"`         // 图标标识（如："file-text", "globe", "terminal"）
}
```

### 3.2 图标映射器（`internal/ui/settings_skills.go`）
UI 层维护从 `Icon` 标识字符串到具体 `lucide.IconFn` 的映射表，解耦内核与 UI 图标库：
```go
func resolveToolIcon(iconKey string, category string) func() string {
    // 优先按 iconKey 匹配（如 "globe" -> lucide.Globe）
    // 未知时按 category 兜底
    // 最终兜底 lucide.Wrench
}
```

### 3.3 运行时清单导出（`internal/agent/runtime.go`）
`Runtime` 暴露查询接口：
```go
func (r *Runtime) Tools() []tools.ToolMetadata {
    if r.reg == nil {
        return nil
    }
    return r.reg.List()
}
```

### 3.4 UI 宿主注入（`cmd/app/main.go` 与 `ChatApp`）
在 `ChatApp` 中增加函数字段：
```go
BuiltinToolCatalog func() []tools.ToolMetadata
```
在组装应用时：
```go
app.BuiltinToolCatalog = func() []tools.ToolMetadata {
    if agentRuntime != nil {
        return agentRuntime.Tools()
    }
    return builtin.DefaultToolMetadataCatalog() // 无运行时测试时的兜底
}
```

---

## 4. 实施计划与任务分解

- [ ] **Task 1: 扩展 `ToolMetadata` 与内置工具自描述元数据**
  - 在 `internal/tools/tool.go` 中补充 `Category`、`DisplayTitle`、`Icon`；
  - 为现有内置工具（`files`, `diff`, `bash`, `search`, `todo`, `web_fetch`, `plan`, `subagent`, `automation`, `skills`）完善元数据声明；
  - 编写并运行单元测试验证元数据完整性。

- [ ] **Task 2: 在 `Runtime` 与 `builtin` 导出工具清单与兜底 Catalog**
  - 在 `internal/agent/runtime.go` 中增加 `Tools() []tools.ToolMetadata`；
  - 提供 `builtin.DefaultToolMetadataCatalog()` 便于独立测试；
  - 编写单测验证运行时能够正确导出已注册的工具元数据。

- [ ] **Task 3: 重构设置页内置技能渲染，彻底移除写死切片**
  - 移除 `settings_skills.go` 中的 `allBuiltinSkills` 硬编码切片；
  - 实现从 `app.BuiltinToolCatalog()` 读取工具并动态按分类聚类；
  - 适配图标映射与搜索过滤；
  - 保留并对齐规划中 `WebSearch` 呈现。

- [ ] **Task 4: 全量测试验证与编译门禁检查**
  - 运行 `TestSettingsSkills*` 验证动态渲染、搜索过滤、只读展示与 WebSearch 真实开关；
  - 运行 `CGO_ENABLED=0 go build ./...` 与 `go test ./...` 确保 100% 绿色通过。
