# 使用统计规范（设置 → 使用统计）

> 日期：2026-11-19 ｜ 范围：`apps/zcode-go` ｜ 状态：**已实现**（2026-12-09 复核）
>
> 关联：[settings-spec.md](settings-spec.md)、
> [chat-usability-spec.md](../ui/chat-usability-spec.md)、[ui-reference/06-settings.md](../ui/ui-reference/06-settings.md)
>
> 落地位置：记录类型 `internal/core/types/usage.go`、聚合 `internal/usage`、
> 数据状态 `internal/ui/usage_view.go`、页面渲染 `internal/ui/settings_usage_view.go`
> （settings 分区拆分后）。仍未采集的项见 §7。
> 原版对照：`packages/ui/src/settings/usage-stats/AppUsagePanel.tsx`、
> `UsageHeatmap.tsx`、`AppUsageDailyModelTrendChart.tsx`、`AppUsageModelUsagePieChart.tsx`

## 1. 目标与范围

设置页「使用统计」从「只读汇总几个数字」升级为原版「应用用量」页的真实统计：

1. **按时间范围**（近 7 日 / 近 30 日 / 全部）统计 token、轮次与工具调用；
2. 提供 **52 周 Token 热力图**、**每日按模型的趋势**、**模型用量占比**；
3. 数据来自**真实供应商 usage**，不再用字符数估算；
4. 聚合口径与原版对齐，差异处在本文件「已知缺口」显式列出。

非目标（单机版 P2，见 [ui-reference/README.md](../archive/mygo-refactor/README.md)「单机版裁剪建议」）：
Coding Plan / 个人套餐 tab、账号额度、升级入口、分享与数据同步。

## 2. 数据模型与所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| 逐轮用量事实 | `session.Session.TurnUsages` | 随会话 JSON 落盘，磁盘是唯一事实源 |
| 采集动作 | `loop.TurnLoop` → `session.SessionStore.RecordTurnUsage` | TurnLoop 产出记录，Store 是唯一写入入口 |
| 会话级累计 `Session.Usage` | `session.Session` | 保留，供上下文/兼容读取；不再作为统计页口径 |
| 聚合快照 | `internal/usage` 纯函数 + `ui.UsageStatsState` 内存缓存 | 派生数据，可随时从文件重建 |

### 2.1 记录结构（`internal/core/types/usage.go`）

```go
// TurnUsageRecord 一轮（一次用户输入触发的完整 Agent 循环）的用量事实。
type TurnUsageRecord struct {
    TurnID       string       `json:"turnId"`
    StartedAt    time.Time    `json:"startedAt"`
    CompletedAt  time.Time    `json:"completedAt"`
    Status       string       `json:"status"` // completed | error | cancelled
    DurationMs   int64        `json:"durationMs"`
    // TTFTMs 是本轮第一次模型请求的首字耗时（请求发出 → 第一个正文/思考增量）；
    // 该请求没有可见输出（例如只返回工具调用）时为 0，UI 不渲染。
    TTFTMs       int64        `json:"ttftMs,omitempty"`
    Steps        []StepUsage  `json:"steps"`
    InputTokens  int          `json:"inputTokens"`
    OutputTokens int          `json:"outputTokens"`
    CachedTokens int          `json:"cachedTokens"`
    TotalTokens  int          `json:"totalTokens"`
    ToolCalls    int          `json:"toolCalls"`
    ToolErrors   int          `json:"toolErrors"`
    Tools        []ToolCallStat `json:"tools,omitempty"`
    // 退出原因：只有 Status 为 error / cancelled 时才填。
    // 重开会话时 UI 靠这组字段还原错误卡，否则折叠区只剩「已工作 N 秒」。
    ErrorTitle   string       `json:"errorTitle,omitempty"`
    ErrorSummary string       `json:"errorSummary,omitempty"`
    ErrorDetail  string       `json:"errorDetail,omitempty"`
    Retryable    bool         `json:"retryable,omitempty"`
}

// StepUsage 一次模型调用的用量与归属。一轮内可能切换模型，因此模型归属放在步骤级。
type StepUsage struct {
    StartedAt        time.Time `json:"startedAt"`
    DurationMs       int64     `json:"durationMs"`
    // TTFTMs 是本次请求的首字耗时；只出工具调用的步骤为 0。
    TTFTMs           int64     `json:"ttftMs,omitempty"`
    ProviderID       string    `json:"providerId"`
    ModelID          string    `json:"modelId"`
    InputTokens      int       `json:"inputTokens"`
    OutputTokens     int       `json:"outputTokens"`
    CachedTokens     int       `json:"cachedTokens"`
    TotalTokens      int       `json:"totalTokens"`
    ToolCallCount    int       `json:"toolCallCount"`
    EstimatedTokens  bool      `json:"estimatedTokens,omitempty"` // 供应商未返回 usage 时为 true
}

// ToolCallStat 单个工具的调用结算。
type ToolCallStat struct {
    Name        string `json:"name"`
    Failed      bool   `json:"failed"`
    DurationMs  int64  `json:"durationMs"`
}
```

**规则**

- 只记录**真实 usage**；供应商未返回时记 `EstimatedTokens=true`，token 取
  `corecontext.EstimateTokens(history)` 估算值，并在 UI 标注「估算」。不允许把估算与真实值混成一档而不标注。
- `Session.TurnUsages` 为增量数组，旧会话缺该字段时按空处理，读取不受影响。
- 单一写入入口：`SessionStore.RecordTurnUsage(sessionID string, rec types.TurnUsageRecord)`。
  它负责「读出会话 → 追加 → 同步累加 `Session.Usage` → 原子写回」，禁止其它地方直接改
  `Session.TurnUsages` 后各自 `SaveSession`。
- 分支（`ForkSession`）：只复制**前缀消息覆盖到的**轮次记录。判定方式为前缀内最后一个
  `RoleTool`/`RoleAssistant` 消息序号与轮次记录数对齐；无法对齐时不复制（只复制消息），
  宁缺失也不让分支出身带上时间错乱的用量。
- 删除会话：记录随会话 JSON 一起删除，无独立清理路径。
- 保留期：本机不限；聚合页以 52 周网格与 range 过滤呈现。
- 首字时间（TTFT）：`TurnLoop` 在每次模型请求前给 ctx 里的 `TurnSink` 套一层观测装饰，
  收到第一个 `text.delta` / `reasoning.delta` 时记下耗时，写进该步 `StepUsage.TTFTMs`；
  整轮取第一次请求的值（`TurnUsageRecord.TTFTMs`）。`tool.start` 在整段响应解析完之后才发，
  不计入首字；第一次请求只出工具调用时保持 0，轮尾指标行不渲染该字段（不显示 0s）。

### 2.2 身份字段来源

`ProviderID` / `ModelID` 取自当前模型选择，**不参与网络请求**：

- `TurnLoop.SetModelInfo(providerID, modelID string)` 与 `SetModel(client)` 成对调用；
- 调用点：`agent.Runtime` 初始化与 `UpdateModelConfig`（`runtime.go:124`、`:474`）、
  `ChatApp.SaveSettings`（`chat.go:1648`）、`ChatApp.ApplyModelSelection`（`chat.go:2066`）。
- 每个模型步骤前读取一次身份快照，与模型客户端同批读取，保证「流式中切模型从下一步生效」
  与用量归属一致（`loop.go:360-371` 现有语义不变）。

## 3. 采集链路与事件顺序

```
用户发送
  └─ ChatApp.submitContent
       └─ TurnLoop.ExecuteTurnWithContent
             ├─ 每 step: 读 model+identity → client.Chat → recordStepUsage(含耗时/工具数)
             ├─ 每批工具: appendToolBatch → recordToolStats(name/duration/failed)
             └─ 返回 history + err
       └─ ChatApp（轮次结束后，无论成功/失败）
             └─ usage := TurnLoop.LastTurnDetail()
             └─ SessionStore.RecordTurnUsage(sessionAtStart.ID, usage)   ← 唯一写入点
```

- 失败也可能已消耗 token：`Status=error` 的记录同样落盘（与现有 `Session.Usage` 累积规则一致）。
- 取消（`context.Canceled`）记 `Status=cancelled`。
- 自动化/闲时任务走 `agent.Runtime.executeDetachedTurn`（`automation_runner.go:83`），
  同样在轮次结束后调用 `RecordTurnUsage`，否则任务产生的 token 永远不进统计。
- 子智能体（`core/subagent`）当前不落库，见 §7。

**时序约束**

- `RecordTurnUsage` 必须在 `ExecuteTurn*` 返回之后调用，不能在轮次内部写：轮次内写会把
  半轮记录落盘，破坏「一轮一条」。
- 与 `SaveSession(sessionAtStart)` 的先后不敏感，但两者都必须基于**轮次开始时的会话 ID**，
  避免用户中途切会话后写到别的会话（沿用 `chat.go:1300-1315` 现有约定）。

## 4. 聚合规则（`internal/usage`）

### 4.1 输入

`Aggregate(sessions []session.Session, opts Options) Snapshot`，`Options{Range, TimeZone, Now}`。

- `TimeZone`：取本机时区（`time.Local`）；按「本地自然日」归桶：
  `day = TurnRecord.StartedAt.In(loc).Format("2006-01-02")`。
- Range：`7d` = 含今天的最近 7 个自然日；`30d` = 最近 30 天；`all` = 全部记录。
- 空记录（`StartedAt` 为零值或晚于 `Now`）跳过，不参与分桶。

### 4.2 快照结构

```go
type Snapshot struct {
    Range          string
    GeneratedAt    time.Time
    Summary        Summary
    Heatmap        Heatmap   // 固定 52 个自然周，首行周日
    DailyModelUsage []DayModels
    Models         []ModelUsage
    Tools          []ToolUsage
}
```

字段口径：

| 指标 | 口径 |
| --- | --- |
| `Summary.TotalTokens` | range 内所有轮次 `TotalTokens` 之和 |
| `Summary.InputTokens` / `OutputTokens` | 轮次级输入/输出之和 |
| `Summary.CacheHitRate` | `CachedTokens / InputTokens`（`InputTokens>0`，否则 0） |
| `Summary.TotalSessions` | range 内出现过的 `sessionID` 去重计数 |
| `Summary.TotalTurns` | range 内轮次记录条数 |
| `Summary.ToolCallCount` / `ToolErrorRate` | 工具调用总数 / `ToolErrors ÷ ToolCalls` |
| `Summary.ActiveDays` | 有任一轮次的自然日数 |
| `Summary.CurrentStreakDays` / `LongestStreakDays` | 从今天往回连续有记录的天数 / 历史最长连续段 |
| `Summary.PeakDayTokens` | 单日 token 最大值 |
| `Summary.LongestSessionMs` | 同一会话内 `max(CompletedAt) - min(StartedAt)` 的最大值 |
| `Summary.AvgTurnDurationMs` | 轮次 `DurationMs` 平均（无记录为 0） |
| `Summary.FavoriteModel` | `Models` 中 `TotalTokens` 最大者及其占比 |
| `Heatmap.Weeks` | 以最后一条记录所在周为末端、向前 52 周；每格 7 天，缺失日补 0 格 |
| `Heatmap.Level` | `tokens/max`：`>0.75→4`、`>0.5→3`、`>0.25→2`、`>0→1`、`=0→0` |
| `DailyModelUsage` | 每日 → 模型 token 明细；range 内空白日期补 0 值日（供折线连续） |
| `Models` | 按 `StepUsage.ModelID` 聚合（同一轮跨模型时分别计入）；`Share = model tokens / total` |
| `Tools` | 按 `ToolCallStat.Name` 聚合调用次数、失败率、平均耗时 |

**模型归属规则**：token 按**步骤**计入 `StepUsage.ModelID`，而不是按轮次。这样流式中切换模型
后，前半轮归属旧模型、后半轮归属新模型，与原版 `model_usage` 表语义一致。

### 4.3 估算与真实值

`Snapshot.HasEstimated`（任一参与聚合的记录 `EstimatedTokens=true`）为 true 时，
页面在摘要条旁标注「含估算值」，避免把估算当成账单数据。

缓存命中率只聚合 `Estimated=false` 的轮次：估算轮没有可信的 cache 字段，
把它们放进分母会机械性拉低命中率（本机 7 个估算轮曾把真实 84.5% 拉成 77.3%）。
估算 token 仍计入总量，并由上述徽标提示。

## 5. UI 契约（`internal/ui/usage_view.go`）

### 5.1 布局（自上而下）

| 区块 | 内容 | 尺寸/约束 |
| --- | --- | --- |
| 范围 tabs | 近 7 日 / 近 30 日 / 全部 | pill：外层高 28，trigger 高 24 |
| 摘要条 | 累计 Token、峰值 Token、最长聊天时长、当前连续天数、最长连续天数 | 5 等分，纵向分隔线 1px |
| 热力图卡 | 标题 + 每日/每周/累计 tabs + 52×7 网格 + 月份标签 | 卡片圆角 12，格间距 2，格最小高 8 |
| 每日趋势卡 | 按模型分线的折线（近 7/30 日） | 高度 200，Y 轴上限取可见序列单点峰值 |
| 模型占比卡 | 环形图 + 右侧明细（名称 / token / 占比） | 最多 6 个分区，其余合并「其他模型」 |
| 底部操作 | 刷新（重新扫描并重建快照） | 右对齐 |

- 颜色：`usage-chart-1..6` / `usage-heatmap-0..4` 用主题基色派生（`theme.Tokens` 的
  `Blue`/`Cyan`/`Purple`/`Rose` 等 + `ui.Color.Mix`），禁止写裸 RGB 常量；深浅主题各一套。
- 网格用 `ui.Grid`；格子用 `ui.Box` + `Tooltip`（日期 / tokens / 轮次）。
- 折线用 `ui.Box.Draw` + `chart.Line`（`~/VSCode/mygo/ui/chart`）；环形用 `chart.Pie` + `chart.Sector`。
  不引入第三方图表库。

### 5.2 状态

| 状态 | 触发 | 表现 |
| --- | --- | --- |
| 加载中 | 缓存未就绪且首次扫描中 | 摘要条骨架 + 「正在统计中」空态 |
| 空态 | 无任何记录 | 「还没有可展示的数据」+ 说明；仍显示范围 tabs |
| 错误 | 读盘失败 | 错误说明 + 「重试」按钮（重新扫描） |
| 就绪 | 快照可用 | 完整区块 |
| 含估算 | `HasEstimated` | 摘要条旁徽标「含估算值」 |

### 5.3 缓存与刷新（修复项）

设置页每次渲染都会重建界面，禁止在渲染函数里扫盘：

- `ui.UsageStatsState` 持有 `Snapshot` 与 `Loaded/Range`；开关规则：
  - 首次进入或范围切换 → 后台协程扫描一次，完成后 `Dispatcher` 回写；
  - 「刷新」按钮 → 强制重扫；
  - 轮次结束后（`RecordTurnUsage` 成功）→ 把 `Loaded=false`，下次进入重算。
- 扫描在后台协程执行，UI 线程只读快照；扫描期间保留上一份快照，不清空。

## 6. 验收

| 场景 | 测试 |
| --- | --- |
| 记录往返、旧会话无字段兼容 | `internal/session/usage_test.go` 扩展：`TurnUsages` 编解码 |
| 唯一写入入口累加 `Session.Usage` | `internal/session`：`RecordTurnUsage` 追加并累加 total |
| 分支只复制前缀覆盖的轮次 | `internal/session`：`ForkSession` 用量前缀判定 |
| 时区归日与 7d/30d 边界 | `internal/usage`：固定时区 + 固定 Now |
| 热力图 52 周对齐（首行周日、缺失补 0） | `internal/usage` |
| 模型按步骤归属（流式中切模型） | `internal/usage`：一轮两步骤两模型 |
| 连续天数 / 峰值日 / 最长会话 | `internal/usage` |
| 工具失败率与平均耗时 | `internal/usage` |
| 失败轮次也落记录 | `internal/ui` 或 `internal/agent`：error 路径 |
| 自动化任务计入统计 | `internal/agent/automation_runner_test.go` |
| 渲染不扫盘 | `internal/ui`：注入计数 Store，连续 `Frame()` 两次断言扫描次数 |
| 空态 / 错误态 / 含估算徽标 | `internal/ui` 快照测试 |

## 7. 已知缺口（不在本期）

| 项 | 现状 | 说明 |
| --- | --- | --- |
| reasoning tokens | 不采集 | OpenAI 流未解析 `reasoning_tokens`；Anthropic 无独立计数 |
| cache_creation 拆分 | 计入 `InputTokens`，另记 `CacheWriteTokens` | 写入缓存不是命中，不能进入 CacheHitRate 分子 |
| 子智能体用量 | 不落库 | `core/subagent` 无会话归属；计入会污染主会话时长与模型占比 |
| Coding Plan / 个人套餐 | 不实现 | 单机版无账号与额度接口 |
| 数据导出 / 保留期清理 | 不实现 | 记录随会话文件生命周期 |

## 8. Go 与当前实现的差异（改造前后）

| 维度 | 改造前 | 改造后 |
| --- | --- | --- |
| 数据粒度 | 会话级累计 `Session.Usage` | 逐轮 + 逐步 + 逐工具记录 |
| 时间维度 | 无（只有会话 `UpdatedAt`） | 每条记录带起止时间，按本地日归桶 |
| 模型维度 | 无（只有全局 `ChatApp.CurrentModel`） | 步骤级 `ProviderID`/`ModelID` |
| 范围筛选 | 无 | 7d / 30d / all |
| 图表 | 无 | 52 周热力图 + 每日趋势 + 模型环形 |
| 自动化用量 | 丢弃 | 与交互轮次同样落库 |
| 设置页开销 | 每帧两次全量读盘 | 缓存快照 + 后台扫描，渲染零 IO |
