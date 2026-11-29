# 工具搜索（按需加载）规格

> **适用范围**：`internal/tools`、`internal/core/loop`、`internal/agent`、设置页
> **文档状态**：已实施（2026-11-28）
> **关联规范**：[builtin-tools-discovery-spec.md](builtin-tools-discovery-spec.md)、
> [agent-orchestration-parity-spec.md](agent-orchestration-parity-spec.md)、
> [../config/settings-spec.md](../config/settings-spec.md) §12

---

## 1. 背景

装几个官方插件后，工具注册表会从 27 个涨到 100+：PDF / Documents / Spreadsheets
各自带 10 余个 MCP 工具。旧实现每轮都把这些工具的完整 JSON Schema 发给模型，
带来两个问题：

1. **token 成本**：schema 是请求里最占空间的部分之一，且每步都要重付；
2. **选择负担**：模型在 80+ 个工具里挑，命中率并不比 30 个时更高。

原版 ZCode 的解法是 **ToolSearch**：MCP 与插件工具默认只给名字（`exposure.ts`
的 `deferred` 集合），模型用 `ToolSearch` 取回 schema 后才调用；内置
read/write/edit/bash/glob/grep/skill/webfetch 常驻。

本版对齐该思路，但实现形态是**提升式**：取回的 schema 直接进入下一步请求的
`tools` 列表，模型按名字正常调用。原版另有的 `DeferredToolCall` 双层包装
（`LocalToolSearch` + `DeferredToolCall`）不在本版范围内——少一层包装意味着
权限、钩子、调度与 UI 卡片全部沿用既有路径。

## 2. 默认策略与配置

`config.BehaviorConfig.ToolLoading`（磁盘键 `behavior.toolLoading`）：

| 取值 | 行为 |
| --- | --- |
| `defer`（默认） | 只发常驻工具；`Deferrable` 工具仅公告名称，模型用 `ToolSearch` 取回 |
| `full` | 注册表全量 schema 都发给模型（旧行为） |

- 缺失或未知值由 `BehaviorConfig.Normalize` 收敛为 `defer`，因此**旧配置升级后
  自动进入按需加载**，不需要用户手动切换。
- `intentSource`（`internal/config/watch.go`）包含该字段：外部改写
  `config.json` 后下一轮即生效，与其它运行时意图字段同一套热重载路径。
- 设置页入口：「常规 → Agent 工具 → 工具加载」（分段控件，即时写盘并热应用）。

## 3. 常驻 / 按需的判定

判定写在工具元数据里（`tools.ToolMetadata.Deferrable`），零值语义是「常驻」：

| 工具 | Deferrable | 理由 |
| --- | --- | --- |
| 内置 27 个（read/write/edit/diff/bash/glob/grep/WebSearch/web_fetch/Skill/Agent/Todo/Plan/Cron/OffPeak …） | false | 几乎每轮都会用到，延迟只会多一步搜索 |
| `ToolSearch` 自身 | false | 它若被延迟，模型永远无法取回任何 schema |
| 用户 MCP 工具（`tools/mcp.NewToolAdapterAs`） | true | 数量随服务器增长，单会话通常只用一两个 |
| 插件 MCP 工具（`plugin.NewLazyToolAdapter`） | true | 同上，且懒启动下连进程都没有 |

两条构造点各改一处即可覆盖全部外部工具，内置工具不需要逐条断言。

## 4. 请求工具面的选择（`internal/core/loop/tool_surface.go`）

`selectTurnToolDefs(metas, mode, promoted)`：

- `full` → 原样返回；
- `defer` → 保留 `Deferrable=false` 的工具与**已提升**的工具，
  其余进入 `deferred` 名单；
- 只有 `deferred` 非空时才把 `ToolSearch` 加入 defs。没有 MCP/插件工具时
  多给一个检索入口只会浪费 schema 与一次可能的无效调用。

`turnDefs` 每步重算：上一步的 `ToolSearch` 结果会在本步立刻变成完整定义。

## 5. 会话状态

| 字段 | 位置 | 作用域 | 语义 |
| --- | --- | --- | --- |
| `promotedTools` | `TurnLoop` 实例 | 会话 | 已通过 ToolSearch 提升的工具名；本会话内保持可用，不再重新搜索 |
| `announcedDeferred` | `TurnLoop` 实例 | 会话 | 已公告过「名称可用、schema 未加载」的工具，公告只插一次 |

- 作用域是**会话**：`Runtime` 按 `sessionID+workspace` 缓存 runner，每个会话
  一个 `TurnLoop`，因此字段天然隔离；同一对话第二次提到 PDF 不会让模型重搜。
- **不落盘**。schema 会随插件升级变化，跨进程复用旧 schema 会让模型按过期参数
  调用；重启后重新搜索一次是正确且廉价的。
- 插件停用/卸载后由 `pruneRetiredTools` 清理记录：否则重新启用时会被当成
  「已提升」而漏发 schema，模型拿到一个它以为能调用、实际参数未知的名字。

## 6. 名称公告

每步请求前，若存在「未公告且未提升」的按需工具，插入一条提醒（`RoleUser`
+ 固定 `[System Note: ...]` 前缀，与步数提醒/压缩摘要同一形态）：

```text
[System Note: 以下工具可按需加载，当前只公告名称、没有加载参数定义，直接调用会失败。
需要时先用 ToolSearch 取回（query 写 "select:<name>"，多个用逗号分隔）：
pdf__open_document
pdf__read_document
...
]
```

- 只列名字，**不含 schema**；
- 整轮/整个会话只插一次（`announcedDeferred` 记忆），避免提醒本身变成噪声；
- 不放进系统提示词：系统提示词是 prompt cache 的前缀，逐轮变化会让缓存全部失效。

## 7. ToolSearch 工具（`internal/tools/builtin/tool_search.go`）

查询语法（与原版 `search.ts` 同构，便于模型在两端之间迁移）：

| 形式 | 行为 |
| --- | --- |
| `select:A,B` | 精确取回；不存在的名字忽略，不做模糊兜底 |
| 完整工具名 | 直接命中该工具 |
| `+term` | 必须命中（名称分词或描述） |
| 关键词 | 按名称分词（10）/ 名称包含（5）/ 整名包含（3）/ 描述包含（2）加权，同分按名称升序 |

`max_results` 默认 5。检索范围**只有** `Deferrable=true` 的工具：常驻工具本来就
在请求里，返回它们只会让模型多走一步。

输出：

```text
本次取回的工具定义如下，下一步即可直接按名称调用：
<functions>
<function>{"name":...,"description":...,"parameters":{...}}</function>
</functions>
<!--cofellow:promoted pdf__read_document-->
```

末尾的 HTML 注释是执行循环解析提升信息的唯一来源（`loop.ParsePromotedToolNames`）。
标记缺失或格式错误一律视为「没有提升」（fail-closed）：模型下一步仍会看到
「未加载」提示，不会误以为可以直接调用。

## 8. 未提升调用的拒绝

模型可能从公告里知道名字就直接调用，而请求里没有该工具的 schema。此时
`deferredCallRejection` 在执行前生成失败结果：

```text
工具 "pdf__read_document" 处于按需加载状态：参数定义尚未加载，不能直接调用。
请先调用 ToolSearch，query 写 "select:pdf__read_document"，取回定义后再调用。
```

- 走与权限拒绝相同的路径（`results[i]` 填好再调度），**ToolCall/ToolResult 数量闭合**
  （铁律 2）；
- 不依赖上游报错：真实上游对缺失定义的工具只会返回参数校验错误，模型会误判成
  「工具坏了」并反复重试。

## 9. 与其它机制的交互

- **`ErrLockTurnTools`**：锁定工具面时按**注册表全量**（`allMetas`）锁定，而不是本轮
  `toolDefs`——按需加载下后者只是可见子集，用它会留下大量仍可执行但不再声明的工具。
- **上下文占用统计**（`computeContextBreakdown`）：按实际 `toolDefs` 估算，被延迟的
  工具自然不计入 `SystemTools`/`MCPTools`；切到 `full` 后数字会相应上升。
- **子代理**：`subagent.Manager.SetToolLoading` 跟随父级。子代理在没有
  `allowedTools` 白名单时会拿到完整工具面，若不同步，一次「探索」子代理就会把
  整套 schema 重新灌进自己的上下文。
- **定时/闲时轮次**：`automation_runner` 同样传 `toolLoadingMode(config)`。
- **热更新**：`Runtime.SetToolLoading` 只改执行循环选项，不重建注册表、不重启会话；
  选项在下一个 step 的请求前被读取，开关立即生效，且已提升的工具记录不受影响。

## 10. 验收

- `internal/config/behavior_config_test.go`：默认 `defer`、未知值收敛、显式 `full` 保留。
- `internal/tools/builtin/tool_search_test.go`：`select:` 精确/多名/不存在的名字、
  关键词排序、常驻工具不可检索、无命中提示、空查询、nil 注册表、元数据常驻、
  标记格式错误、`max_results`。
- `internal/core/loop/tool_loading_test.go`：`defer` 裁剪、`full` 全量、公告只插一次
  且不含 schema、未提升调用被拒且 Result 闭合、搜索后下一步带 schema、
  提升跨轮保持、下线后清理、无按需工具时不加 ToolSearch、公告跳过已提升/已公告。
- `internal/agent/apply_config_test.go::TestApplyConfigUpdatesToolLoading`：
  外部改写与 `SetToolLoading` 两条路径都把策略下发到主循环。
- `internal/ui/settings_plugins_test.go::TestSettingsToolLoadingTogglesConfig`：
  设置页两档切换写盘为 `defer`/`full`。
- `internal/ui/settings_snapshot_test.go`：`cofellow_settings_tool_loading.png`
  人工核对分段控件与工具面统计。
