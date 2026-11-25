# 使用统计实施方案（Go 版）

> 日期：2026-11-19 ｜ 规格：[usage-stats-spec.md](usage-stats-spec.md) ｜ 范围：`apps/zcode-go`
>
> 本文是把「设置 → 使用统计」从占位汇总页做成原版「应用用量」页的实施计划。
> 规格是事实源；本文只讲落地顺序、改动点与每步验证方式。

## 0. 现状基线（已完成）

| 项 | 状态 |
| --- | --- |
| 规格落盘 + 既有文档引用同步 | ✅ `docs/config/usage-stats-spec.md`、`settings-spec.md`、`chat-usability-spec.md`、`ui-reference/06-settings.md` |
| 设置页每帧两次全量读盘 | ✅ 已修：快照缓存 + 后台扫描；回归测试 `internal/ui/settings_usage_test.go` |
| Phase A 数据层 | ✅ `types.TurnUsageRecord`、`Session.TurnUsages`、`SessionStore.RecordTurnUsage`（含分支前缀截取）、TurnLoop 逐步采集、chat/automation/runtime 接线 |
| Phase B 聚合层 | ✅ `internal/usage.Aggregate`（范围/时区归日/热力图/模型/工具/连续天数） |
| Phase C 页面 | ✅ 摘要条 + 52 周热力图 + 每日趋势折线 + 模型环图 + 工具列表 + 空/加载/错误态 |

**实现中修正的两处设计偏差**

1. 热力图格子不能用 `AspectRatio(1)`：mygo 按「宽度/比率」推高度，而弹性列布局前宽度为 0，
   网格会退化成一列竖条。改用固定格高（`usageHeatmapCellSize`），列宽仍由 Row 等分。
2. 无数据格不能完全等同底色：Go 版没有网格背景层，0 档若完全融入底色会让整张网格只剩
   有数据的几格可见。0 档给 6% 基色（`usage_palette.go`）。

**改动文件**：新增 `internal/usage/{usage,usage_test}.go`、`internal/core/types/usage.go`、
`internal/ui/{settings_usage_view,usage_palette}.go` 与三个测试文件；修改 `session.go`、
`loop.go`、`runtime.go`、`automation_runner.go`、`chat.go`、`settings.go`、`settings_view.go`、
`usage_view.go`（热点文件只做字段/一行调用的最小 seam）。


## 1. 分层与依赖方向

```
internal/core/types         TurnUsageRecord / StepUsage / ToolCallStat        （新文件 usage.go）
        ↑
internal/core/loop          TurnLoop 采集逐步用量与工具结算，暴露 LastTurnDetail()
        ↑
internal/session            Session.TurnUsages + SessionStore.RecordTurnUsage  （唯一写入入口）
        ↑
internal/usage              Aggregate() 纯函数：按 range/时区产出 Snapshot   （新包）
        ↑
internal/ui                 usage_view.go 渲染 + SettingsDraft.UsageStats 缓存
```

依赖只能向上：`usage` 不导入 `ui`，`types` 不导入任何业务包。

## 2. 分期实施（每期可独立验收）

### Phase A — 数据层（记录与采集）

**A1. 记录类型**（新文件 `internal/core/types/usage.go`）
`TurnUsageRecord` / `StepUsage` / `ToolCallStat`，字段与规格 §2.1 一致。
`TokenUsage` 保持不变（复合 `Session.Usage` 仍用它）。

**A2. 会话落盘**（`internal/session/session.go`，热点文件，只加字段与方法）
- `Session.TurnUsages []types.TurnUsageRecord \`json:"turnUsages,omitempty"\``
- `SessionStore.RecordTurnUsage(sessionID string, rec types.TurnUsageRecord) error`：
  读 → 追加 → `Session.Usage.Add(rec tokens)` → 原子写。
- `ForkSession` 按前缀消息数截取 `TurnUsages`（规格 §2.1 规则）；无法对齐则只复制消息。

**A3. TurnLoop 采集**（`internal/core/loop/loop.go`，冷区，可放心改）
- 新增字段：`turnStartedAt`、`turnSteps []StepUsage`、`turnTools []ToolCallStat`。
- `ExecuteTurnWithContent` 入口重置；返回前组装成 `TurnUsageRecord`（`LastTurnDetail()`）。
- step 级：`client.Chat` 前后测耗时；token 取 `resp.Usage`，为空则估算并置 `EstimatedTokens`。
- 模型归属：新增 `SetModelInfo(providerID, modelID)`，与 `SetModel` 成对；
  每 step 读一次快照。
- 工具级：`appendToolBatch` 已拿到 `ExecutionResult{DurationMs, Error}`，直接累计。

**A4. 写入点接线**
- `ui/chat.go` 轮次结束后调 `RecordTurnUsage`（替换现有直接改 `Session.Usage` 的写法）。
- `agent/automation_runner.go::executeDetachedTurn` 同样调用。
- `agent/runtime.go` 与两个模型设置写入点补 `SetModelInfo`。

**A 验收**
- `internal/session`：追加/累加/分支截取/旧 JSON 兼容。
- `internal/core/loop`：一轮两 step 两模型 → 两条 `StepUsage`；失败轮次仍有记录。
- `internal/agent`：自动化轮次产生 `TurnUsages`。
- `internal/ui`：既有 `Session.Usage` 断言不回归。

### Phase B — 聚合层

**B1. 新包 `internal/usage`**（纯函数，无 IO）
- `Options{Range, TimeZone, Now}`、`Snapshot{Summary, Heatmap, DailyModelUsage, Models, Tools}`。
- `Aggregate(sessions []session.Session, opts Options) Snapshot`。
- 归日：`StartedAt.In(loc)` 的本地日期键；7d/30d/all 边界；空白日补 0。
- 热力图：以最后一条记录所在周为末端回溯 52 周、首行周日、缺失补 0 格。
- 模型按 `StepUsage.ModelID` 聚合；工具按 `ToolCallStat.Name` 聚合并算错误率/平均耗时。
- 派生指标：连续天数、峰值日、最长会话、缓存命中率、最常用模型。

**B2. 读取入口**
`SessionStore.ListSessionsWithUsage()`（或复用 ListSessions + 批量 Load），
供 UI 后台协程一次取全量数据后交给 `usage.Aggregate`。

**B 验收**
- `internal/usage`：固定时区 + 固定 `Now` 下的边界、连续天数、峰值、模型归属、工具错误率。

### Phase C — 页面

**C1. 数据状态**（`internal/ui/usage_view.go`）
`usageStatsState` 从「5 个计数」升级为：
```go
type usageStatsState struct {
    Loaded   bool
    Range    usage.Range      // 7d / 30d / all
    Snapshot usage.Snapshot
    Scanning bool
    ScanError string
}
```
后台协程扫描 + `Dispatcher` 回写；渲染只读 `Snapshot`。沿用已修的失效规则。

**C2. 组件**
- 范围 pill tabs（28/24 高）
- 摘要条（5 等分 + 1px 分隔线）
- 热力图卡（52×7 `ui.Grid` + `ui.Box` 格子 + `Tooltip`；每日/每周/累计三档）
- 每日趋势卡（`ui.Box.Draw` + `chart.Line`，按模型分线，Y 上限取可见序列峰值）
- 模型占比卡（`chart.Pie` + `chart.Sector` 环形图 + 右侧明细）
- 状态：加载 / 空 / 错误 + 刷新 / 「含估算值」徽标

**C3. 配色**
新增 `internal/ui/usage_palette.go`：从 `theme.Tokens` 的 `Blue/Cyan/Purple/...` 用
`ui.Color.Mix` 派生 `usage-chart-1..6` 与 `usage-heatmap-0..4`，深浅主题各一套，禁止裸 RGB。

**C 验收**
- `internal/ui`：范围切换改变快照；空态/错误态渲染；连续 `Frame()` 不重扫（已修项保持）。
- 快照测试导出 PNG 供视觉回归。

## 3. 改动文件清单

| 文件 | 类型 | 说明 |
| --- | --- | --- |
| `internal/core/types/usage.go` | 新增 | 记录类型 |
| `internal/core/loop/loop.go` | 修改（冷区） | 采集逐步用量与工具结算 |
| `internal/session/session.go` | 修改（热点，小 seam） | `TurnUsages` 字段 + `RecordTurnUsage` |
| `internal/usage/*.go` | 新增 | 聚合纯函数 |
| `internal/ui/usage_view.go` | 重写 | 数据状态 + 页面渲染 |
| `internal/ui/usage_palette.go` | 新增 | 图表配色派生 |
| `internal/ui/chat.go` | 修改（热点，小 seam） | 轮次结束写 `RecordTurnUsage`；`SetModelInfo` |
| `internal/agent/automation_runner.go` | 修改 | 自动化轮次记录 |
| `internal/agent/runtime.go` | 修改 | `SetModelInfo` 接线 |
| `docs/config/usage-stats-spec.md` | 已建 | 规格 |

**避让提示**：`chat.go` / `settings_view.go` / `session.go` 是并行会话热点，
只做加法（字段、方法、一行调用），绝不重写；`loop.go` / `usage` / `types/usage.go` 属冷区。

## 4. 不做的部分

见规格 §7：TTFT、reasoning tokens、cache_creation 拆分、子智能体用量、
Coding Plan / 个人套餐、数据导出与保留期清理。

## 5. 交付顺序建议

1. Phase A（数据层）——可独立提交，既有断言全绿，统计页数字口径与改造前一致但有了明细；
2. Phase B（聚合层）——纯函数 + 单测，不碰 UI；
3. Phase C1（数据状态）——页面接快照但不换视觉，验证缓存与范围切换；
4. Phase C2/C3（图表与配色）——最后落地视觉，配快照与视觉回归。
