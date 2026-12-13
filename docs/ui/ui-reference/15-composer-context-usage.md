# 输入区 · 上下文容量（Context Usage）

> 作用：记录原版输入区右下「上下文容量圆环」的**悬停/点击各自打开什么、面板里有什么、
> 数字从哪来**，作为 Go/mygo 版改造依据。外观数值见 [04-composer.md](04-composer.md) §5.5 / §6.6。
> 相关原始设计说明：`docs/ui/chat-input-context.md`、`docs/ui/chat-input-context-coding-plan-usage.md`。

---

## 1. 控件清单

| # | 控件 | 位置 | Go 版对应 | 语义 |
| :-: | --- | --- | --- | --- |
| 1 | 上下文容量圆环触发器 | 工具栏右侧，模型触发器左边 | `renderContextUsageIndicator` | 28px 图标按钮，图标是**百分比圆环** |
| 2 | 悬浮面板（HoverCard） | `side=top`、向上 2px | `composerPopover` | 固定 320px，纵向 3 段 |
| 3 | 段一：上下文窗口 | 面板顶部 | 「上下文容量」 | 标题 + 摘要 + 分段进度条 + 来源分类 + 缓存命中率 |
| 4 | 段二：Coding Plan 额度 | 段一下方 | **无** | 5 小时 / 每周 / 工具 / MCP 额度网格 |
| 5 | 段三：Start Plan 余额 | 段二下方 | **无** | 今日余额 + 升级入口 |
| 6 | 触发器 Tooltip | 悬停时最上层 | 无 | 额度重置机会提醒（礼物/闹钟） |

**关键交互差异：触发方式是 hover，不是 click。** 原版用 `HoverCard`
（`openDelay=0`、`closeDelay=0`，`components/ai-elements/context.tsx:88`），
指针移入即展开、移出即收起；触屏设备额外在 `pointerdown` 时手动打开一次。
Go 版是点击切换（`composerPopover`)——这一点是否对齐取决于你的偏好，但要意识到这是差异。

---

## 2. 动作速查

| 用户动作 | 原版行为 | 面板 | 写入/请求 |
| --- | --- | --- | --- |
| 指针移入触发器 | 打开面板；同时发起一次静默额度刷新（`onAccess`） | 打开 | 只读请求（entitlement/balance） |
| 指针移出 | 关闭（延迟 0） | 关闭 | 无 |
| 触屏 `pointerdown`（`hover:none`） | 手动打开（Radix 会拦 touchstart 后续 click） | 打开 | 同上 |
| 键盘聚焦触发器 | 同悬停（HoverCard 默认支持 focus） | 打开 | 同上 |
| 面板内「更多」/「升级」 | 先关面板，再跳设置页/Usage 页 | 关闭 | 无 |
| 面板内「重置额度」 | 打开额度重置弹窗；弹窗存活期间拒绝关闭面板 | 保持 | 写远端 |
| 点面板外 / `Esc` | 关闭 | 关闭 | 无 |
| 额度刷新失败 | 段内显示失败提示 + 「重试」 | 保持 | 重试请求 |

Go 版当前：点击开、点击关、外部点击关。若要对齐 hover，需要 mygo 侧自己实现
「进入开/离开关」的判定（`ui.PopoverBase` 只管点击与外部点击）。

---

## 3. 触发器规格

源码：`packages/ui/src/components/ai-elements/context.tsx:78-139`、
`packages/ui/src/chat-input-toolbar/contextUsage.tsx:966-993`。

| 项 | 值 |
| --- | --- |
| 尺寸 | `size=icon-md`（28×28），ghost |
| 图标 | 圆形进度环：SVG 24 视口、半径 10、`stroke-width=4`；底环 opacity 0.25，进度环 opacity 0.7、`stroke-linecap: round`，rotate(-90°) |
| 默认色 | `text-foreground-subtle` |
| 加载态 | 图标整体换成旋转的 `LoaderCircle`（额度自动重置进行中） |
| 有重置机会时 | `text-success` |
| 进入最后 3 分钟 | `bg-warning/10 text-warning`（淡底 + 警示字） |
| aria-label | 「上下文已用 X / 总量 Y」或额度类标题 |
| 是否渲染 | 上下文用量、Coding Plan 额度、Start Plan 余额**三者都不存在**时整块返回 `null` |

进度环填充比例 = `min(max(used/max, 0), 1)`，`max<=0` 时按 0（有 0 上限保护）。

> Go 版现在用 `lucide.CircleDashed` 静态图标，**没有进度环**——即看不到「用了多少」。
> 这是最值得补的一条：触发器本身应该携带用量信息。

---

## 4. 面板规格

源码：`packages/ui/src/chat-input-toolbar/contextUsage.tsx:995-1100`。

| 项 | 值 |
| --- | --- |
| 宽 | 固定 `!w-80`（320px），不因 MCP 额度出现而扩宽 |
| 圆角/阴影 | `!rounded-xl`（12px）`!shadow-md`；`side=top`、`sideOffset=2` |
| 内边距 | `ContextContentBody` 统一 `space-y-3`、`p-3` |
| 段间分隔 | `border-t border-border pt-3`，由后一段自己画（`separated` 开关） |
| 数字 | `font-mono tabular-nums`；百分比 1 位小数 |
| Token 单位 | 紧凑格式：英文 K/M/B，中文 万/亿 |

### 4.1 段一：上下文窗口

```text
上下文容量                            12.3K/64K (19.2%)   ← 标题 14px + 摘要 mono 12px
[━━━━━━━━━━━━━━━░░░░░░░░░░] h-2，分段色阶
■ 消息              9.1%            ← 5px/2px 圆点 + 名称 + 右侧百分比
■ 系统提示词        4.2%
■ 其他 …
平均缓存命中率       82.4%           ← 仅 ≥78% 才显示
```

规则：

- 进度条 `h-2`（8px），`bg-surface` 轨道、`min-w-2` 最小可见宽度。
- 分段色阶以 `--color-usage-chart-1` 为基准逐级变浅（5 档：100/78/58/42/28% 混合 surface），
  按各来源字符数占比排序，超出 5 类归到最后一档颜色。
- 来源分类固定 7 类：消息 / 系统提示词 / 其他(meta_user_context) / 技能 / 工具提示词 /
  系统工具 / MCP 工具。每类只显示**占比**，不显示 token 数（避免与顶部总量口径混读）。
- 缓存命中率低于 78% 时**整行不显示**（开发环境例外，便于观察真实值）。
- `used<=0` 或 `max<=0` 视为不可渲染 → 整段不显示（不画误导性的 0%）。

### 4.2 段二：Coding Plan 额度

仅当当前选中模型属于 paid Coding Plan provider 时展示（按 provider 精确匹配，
不回落另一家权益）。额度网格最多 3 列：

```text
套餐用量                              More ↗
┌───────────────┬───────────────┬───────────────┐
│ 5 小时        │ 每周          │ 工具调用       │
│ 87%           │ 64%           │ 41%           │
│ ▬▬▬▬▬ h-1.5   │ ▬▬▬▬          │ ▬▬            │
└───────────────┴───────────────┴───────────────┘
```

- 每格：label（12px `text-foreground-subtle`）→ `百分比 · 重置时间`（百分比 mono、
  时间 `text-ui-xs` 非 mono）→ 进度条 `h-1.5`（6px），**余量口径**（越长表示剩得越多）。
- 颜色依次 `usage-chart-1`(蓝) / `-2`(绿) / `-3`(紫) / `-5`(暖黄，仅 MCP)。
- MCP 额度：主额度不足 3 张时同排补位；已满 3 张时另起一行横跨三列，带顶部 `border-border` 分隔线。
- 刷新：hover 打开时静默刷新，标题右侧显示「更多 ↗」链接与刷新态。
- 状态分支：加载中（转圈）→ 失败（提示 + 重试）→ 无套餐（「当前连接账号暂无有效编程套餐」）→ 正常。

### 4.3 段三：Start Plan 余额

仅当当前模型属于 Start Plan provider 时展示；`upgrade` 按钮直达套餐升级。

```text
今日余额                              Upgrade
┌─────────────────────────────────────────────┐
│ 模型 label                                  │
│ 99% · 23:02                                 │
│ ▬▬▬▬▬▬▬▬ h-1.5（success 绿）                │
└─────────────────────────────────────────────┘
```

- 只显示剩余百分比 + 重置时间，不显示已用/总量。
- 时间是今天 → 只显示时刻；非今天 → 日期 + 时刻。

---

## 5. 数据来源

| 展示项 | 来源 | 说明 |
| --- | --- | --- |
| `used` / `max` | V4 conversation snapshot 的 `usage.contextWindow` | 最近一轮真实请求；`used<=0` 不渲染 |
| 分段 breakdown | 同 snapshot 的 `contextWindow.breakdown`（每个来源的 chars） | 由字符数占比推算，与 used 口径不同，故只显示百分比 |
| 缓存命中率 | `contextWindow.cache.hitRate` | 0–1 |
| Coding Plan 额度 | entitlement 缓存（与侧栏/Usage 页共用同一 provider/apiKey 指纹） | hover 时静默刷新，不重复请求 |
| Start Plan 余额 | balance 配置（`onAccess` 同链路） | 与 Coding Plan 互斥 |

Go 版数据来源：`internal/ui/usage_view.go` 的 `contextUsage()`（`LastBreakdown.Total`，
回落 `LastPromptTokens`）+ `cachedRatio()`；breakdown 来自 `loop.ContextBreakdown`。
**Coding Plan / Start Plan 在 Go 侧尚不存在**（无 entitlement 客户端）。

---

## 6. Go 版现状对照

源码：`apps/zcode-go/internal/ui/composer.go:449-536`。

| 项 | 原版 | Go 现状 | 差距 |
| --- | --- | --- | --- |
| 触发 | hover 开、移出关 | 点击切换 | 交互模型不同 |
| 触发器图标 | 百分比圆环（含 loading / 警示配色） | 静态 `CircleDashed` | 缺用量表达与状态色 |
| 面板宽 | 320px | 280px | 差 40px |
| 段一 | 标题 + 摘要 + **分段色阶** + 7 类占比 + 缓存 ≥78% | 标题 + 摘要 + 单色进度条 + 6 类已识别来源占比 + 命中率（无阈值） | 缺分段色阶与阈值 |
| 段二/三 | Coding Plan / Start Plan | 无 | 缺（依赖后端能力） |
| 空态 | 三者皆无才整体隐藏 | 无数据时面板内显示「还没有可用的用量数据」 | 策略不同 |
| 分类行 | 5px 圆点 + 名称 + 右侧百分比 | 同 | 已对齐 |
| 进度条 | `h-2`（8px）分段 | `Height(4)`（4px）单色 | 高度/表达不同 |

### 6.1 面板几何实测（1180×800、草稿态）

| 元素 | X | 宽 | 右边界 |
| --- | --- | --- | --- |
| 输入卡 | 401 | 642 | 1043 |
| 模型面板 | 676 | 328 | 1004 |

容量面板当前 280px，从工具栏右端向左伸出；改成 320 后左边界会再左移 40px
（约 236）。建议两个面板统一到 **320**（模型面板 328 已接近），
避免切换菜单时左右边界跳变。

可复用件：`formatTokens`（中文万/亿）、`breakdown.Sum()`、`cachedRatio()`、
`composerPopover`（需改造为支持 hover）。

### 6.2 「无数据不渲染」在 Go 侧是危险的（先读这段）

原版「三者皆无就整体 `return null`」是有前提的：上下文用量来自**已运行的会话快照**，
Coding Plan / Start Plan 来自 entitlement 缓存——一个全新会话本来就该什么都没有。

但 Go 侧的 `contextUsage()`（`internal/ui/usage_view.go:35-55`）在无数据时会做两件兜底：

```go
used = app.LastBreakdown.Total
if used <= 0 { used = app.LastPromptTokens }   // 新会话两者都是 0
if window <= 0 { window = 64000 }              // 窗口未知时硬编码 64000
```

也就是说 `used=0, window=64000` 一定会被算出来，**「无数据」在 Go 侧不是 nil，而是一个
看起来合法的 0%**。如果照抄原版的 `return null`，判断条件必须改成
`used <= 0`（而不是「对象为 nil」），否则触发器永远不会隐藏。

另外 64000 这个回落值本身值得单独决策：

| 方案 | 行为 |
| --- | --- |
| 保留 64000 兜底 | 新会话显示 `0/64000 (0.0%)`，但真实窗口可能是 128K/200K，用户会误判余量 |
| 无窗口时不显示百分比 | 圆环空、面板只显示「暂无用量」，用 `CurrentContextWindow<=0` 作为判断依据 |

建议后者：`CurrentContextWindow` 为 0 说明模型目录还没解析或该模型没声明窗口，
这时候给出任何数字都是编的。这与 `settings-spec.md` §1.4「不预设模型选择」的取向一致——
宁可空着，也不显示一个连不上的假模型。

另外 Go 侧 breakdown 的 6 类是**固定顺序**（`composer.go:495-504` 的 `rows` 字面量），
原版按占比降序。改排序时注意：`breakdown.Sum()` 为 0 时的兜底分支会把 `used` 塞进
`Messages`（`composer.go:456-461`），排序要在这个兜底之后做。

### 6.3 2026-12-13 口径修正：「其他」不再是残差

用户报障「其他 20.6%，到底是什么成分」。实测（`~/.cofellow/db.sqlite` 的
`turn_usages.record_json`）确认：旧实现的 `Other = 真实 prompt tokens - 字符估算`，
里面混了三样东西，没有一样是某个真实来源：

| 成分 | 量级（实测会话） | 说明 |
| --- | --- | --- |
| 回放的历史 reasoning | 上限 64K 字符 ≈ 2.1 万 token | DeepSeek V4 / MiMo 的 tool-call 续轮要回传当前轮推理；`EstimateTokens` 只看正文与 tool call 参数，一个字都没算 |
| 图片块 | 每张约 1–2k token | `EstimateTokens` 对 `BlockImage` 计 0 |
| 分词器误差 | 约 10–15% | 估算按 3 字符/token，中文实际更密集 |

修正后（对齐原版 `classifier.ts` 的「只有已识别来源」）：

- 拆解基于 `client.ProjectRequest` 投影后的历史（`loop.RequestProjector`），
  被投影剥掉的 reasoning / 失败轮半截输出不再算占用；
- 回放的 reasoning 计入「消息」；
- `Synthetic` user 消息（项目指令、技能清单、日期、记忆召回、子代理清单、
  hook 上下文、后台任务通知、工具图片回灌）单独成为「上下文注入」一行，
  对应原版 `meta_user_context`（原版中文标签就叫「其他」，这里换成了能自解释的名字）；
- `Normalize()` 把估算与真实 Total 的差额**按比例摊回各来源**，不再产出残差类；
  旧会话落盘的 `other` 在读取时同样被吸收。

代价：图片 token 仍按 0 估算，其分量被等比摊到各来源（占比略有偏差，但各项之和恒等于顶部真实占用）。

---

## 7. 改造要点与待决策

### 7.1 决策

1. **hover 还是 click**：Go/mygo 的 `PopoverBase` 只处理点击与外部点击。若要对齐 hover，
   需要自建「指针进入即开启、离开即关闭」的判定（在触发器上读 `Hovered()` 并写 `*open`），
   代价是触摸设备与「点开后想停住看」的体验要单独处理。原版对触屏是显式特判的。
   - 建议：保留 click 打开/关闭（对触屏和键盘更稳），但要补上「打开时静默刷新」的等价逻辑。
2. **是否引入 Coding Plan / Start Plan 段**：这需要后端 entitlement 客户端，
   属于能力缺口而不是 UI 缺口，建议单独一项，不在本次视觉对齐里做。
3. **窗口未知时的展示**：保留 `64000` 硬编码回落，还是不显示百分比。见 §6.1，建议后者。

### 7.2 可以直接落地

- [ ] 触发器图标改为百分比圆环（自绘 SVG 或 mygo 画弧），填充按 `used/window`
- [ ] 触发器状态色：无数据/正常 `TextTertiary`；将来有重置机会时再用 success/warning
- [ ] 面板宽度 280 → 320（注意 §6.1 的几何实测：面板右边界已在卡内，加宽会进一步左伸）
- [ ] 进度条高度 4px → 8px，改为**分段色阶**：按 breakdown 占比拆分多段，
      颜色以主色为基准逐级变浅
- [ ] 分类行按占比降序排列（当前是固定顺序，见 §6.2 的兜底顺序要求）
- [ ] 缓存命中率加 78% 阈值
- [ ] 打开面板时刷新一次用量数据（当前只在流式结束时更新）
- [ ] 空态：`used <= 0` 时不渲染触发器（注意：不是判断对象为 nil，见 §6.2）

### 7.3 验收清单

- [ ] `go test ./internal/ui -run 'Context|Composer'` 通过
- [ ] 触发器圆环填充比例与面板百分比一致（同一帧取像素抽样）
- [ ] `used <= 0` 时不渲染触发器（不是判断对象为 nil）
- [ ] breakdown 分段颜色随占比变化，且各段宽度之和等于进度条
- [ ] 缓存命中率 <78% 时不显示该行
- [ ] 面板宽 320，长模型名/大数字不撑破
- [ ] 打开/关闭都只走一条路径（外部点击、Esc、再次点击都能关）
