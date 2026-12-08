# 原生输入区布局规范

> 适用范围：`apps/zcode-go` 的 Go / MyGo 原生界面。
>
> 技术前提：视觉 token 来自 `github.com/lobehub/lobe-mygo`；输入、工具栏、弹层由
> `internal/ui/composer.go` 自研组合。本文是输入区的视觉契约，不替代
> [04-composer.md](04-composer.md) 中记录 React 原版行为的参考文档。

## 1. 设计目标

输入区应当像一张安静的工作台，而不是一组悬浮卡片：

- 第一眼看到正文与当前模型，而不是边框、阴影和胶囊。
- 输入卡只定义一层表面；内层编辑器不再画背景、边框、圆角。
- 工具默认透明，只在 hover、按下或展开时出现弱填充。
- 弹层用紧凑列表和细分组线建立层级，不把每一行做成小卡片。
- 当前状态用勾选、前景色和少量弱填充表达，不用整行高对比底色。

不适用的做法：给输入卡、胶囊、菜单各加一套背景与边框；把 `rounded-full`
当作所有工具栏控件的默认形状；用高饱和色强调普通交互。

## 2. 层级公式

输入区内只使用以下四层，不再从“组件类型”临时推导样式：

| 层级 | 用途 | 背景 | 轮廓 | 阴影 |
| --- | --- | --- | --- | --- |
| Page | 会话/欢迎页底色 | `BgLayout` | 无 | 无 |
| Composer surface | 主输入卡 | `BgElevated` | 1px `BorderSecondary` | `0 8 24 rgba(0,0,0,.12)` |
| Tool trigger | 模式、模型、上下文等工具 | 默认透明；hover/open `FillTertiary`；pressed `FillSecondary` | 无 | 无 |
| Overlay | 模型、模式、容量、附件菜单 | `BgElevated` | 1px `BorderSecondary` | `0 10 28 rgba(0,0,0,.18)` |

约束：

1. 主输入卡是输入区唯一带背景和边框的容器。
2. 编辑器使用 `ui.TextAreaBase`，不得同时保留 MyGo `ui.TextArea` 的内层边框。
3. 触发器默认无底色；不能把胶囊、按钮和输入区都做成常驻实心块。
4. 浮层外壳只保留一层轮廓；不要再叠加 `tk.Elevate` 的 1px ring。
5. 行级选中态使用 `FillQuaternary`，次级强度永远低于 hover。

## 3. 几何规则

### 3.1 主输入卡

| 项目 | 值 | 说明 |
| --- | --- | --- |
| 宽度 | 草稿 `min(contentWidth, 672)`；会话态与消息列同轴 | 不因附件、模型名长度变化 |
| 圆角 | `16px` | 原生输入壳的唯一例外 |
| 内边距 | `12px 14px 8px 14px` | 正文与工具栏共享左右边界 |
| 段落间距 | `8px` | 队列、附件、编辑器、工具栏之间 |
| 编辑器最小高度 | `48px` | 单行提示不贴边 |
| 编辑器最大高度 | `160px` | 超出后编辑器内部滚动 |
| 编辑器命中区 | 与编辑器高度一致，至少 `48px` | 最小高度必须设在 `TextAreaBase` 自身；只给父 `Column` 设高度会让下半区无法点击聚焦 |

**消息列（＝输入卡）宽度公式**（`conversationContentWidthOf`，2026-11-19 修订）：

```
可用列宽 = 窗口宽 − 侧栏宽 − 右侧面板宽
内容宽度 = min(可用列宽 × 0.88, 1280) − 32   // 32 = 左右内边距之和
```

- 旧实现在 1284~1728 之间锁死 864px、上限 1152px：全屏（1920+）时输入卡明显偏窄，
  用户报障「全屏和非全屏一样宽」。
- 原版 `conversationLayout.ts` 的 384px 预留是 React 里容器仍包含右栏时的口径；
  Go 版的 `可用列宽` 已经扣过右侧面板，再减 384 会扣两次。
- 0.88 与原版 1284 宽窗口下 864px 的实测值吻合，且随窗口单调增长。

### 3.2 工具栏

| 项目 | 值 | 说明 |
| --- | --- | --- |
| 行高 | `32px` | 包含 28px 触发器与上下呼吸 |
| 控件高度 | `28px` | 文本触发器、上下文按钮、发送按钮 |
| 控件圆角 | `14px`（全圆角胶囊） | 文本触发器、`+`、容量按钮与草稿态上下文 chip 共用 `composerPillRadius` |
| 组内间距 | `4px` | 左侧 `+` 与模式；右侧容量、模型、发送 |

**为什么工具栏控件用全圆角**：草稿态上下文 chip（`rounded-full`）与工具栏控件在同一张
输入卡里，只要两者圆角不同，上下两排的 hover 填充就是两种形状（用户反馈「上面是椭圆
阴影、下面是方角」）。因此 28px 高的控件统一取 `composerControlHeight / 2 = 14px`，
`composerControlRadius = 6px` **只用于浮层内的菜单行**，不得再用于工具栏控件。

`+` 与发送按钮仍是刻意的圆形：它们与 28px 高的触发器同高，全圆角与圆形在 28×28 下
几何等价，不需要额外分支。

### 3.3 浮层

| 项目 | 值 | 说明 |
| --- | --- | --- |
| 外壳圆角 | `10px` | 介于输入壳与菜单项之间 |
| 外壳内边距 | `6px` | 只负责外壳，不给内容再套第二层 padding |
| 距触发器 | `6px` | 所有 composer 浮层一致 |
| 菜单项高度 | `28–32px` | 模式行可 32px；模型与管理入口 30–32px |
| 菜单项圆角 | `6px` | 与工具栏控件一致 |
| 列表行间距 | `1–2px` | 不形成卡片化间隔 |
| 分组线 | 1px `BorderSecondary`，上下 `2–4px` | 只分隔语义区，不包裹每组 |
| 最大高度 | 模型列表 `224px` | 超出后内部滚动 |

## 4. 组件结构

```text
ComposerCard (BgElevated + 1px BorderSecondary + 16px radius)
├─ context header（仅草稿态）：[项目 chip] [分支 chip] [+] … [☐ worktree]
├─ queue chips
├─ attachment row
├─ TextAreaBase (transparent, no border, no inner radius)
└─ Toolbar (32px)
   ├─ [+] [Mode trigger]
   └─ [Context usage] [Model trigger] [Send]

Overlay (BgElevated + 1px BorderSecondary + 10px radius)
├─ header / current value
├─ 1px separator
└─ option list
   ├─ row: transparent / hover FillTertiary / selected FillQuaternary
   └─ row: 6px radius, 28–32px height
```

### 4.1 草稿 context header（单行）

| 项 | 值 | 说明 |
| --- | --- | --- |
| 行高 | `28px` | 与工具栏控件同高，整条不额外撑高卡片 |
| 排布 | 单行：项目、分支、`+` 靠左；worktree 开关靠右 | 右端用 `ui.Spacer(c)` 吃掉中间空间 |
| 项目 / 分支 chip | 透明底；hover 或菜单展开 `FillTertiary`；`28px` 高、全圆角 | 常驻实心底会让头部比正文抢眼 |
| chip 文字 | `FontBody`，默认 `Text`；图标与箭头 `TextTertiary` | 不放大、不加粗 |
| `+` | 紧跟分支 chip 的 `28×28` 圆形幽灵按钮，tooltip「编辑项目」 | 对齐原版 `composer-edit-project`：打开编辑项目弹窗。只在草稿归属到真实项目时渲染 |
| worktree 开关 | `16px` 方框 + `worktree` 文案，同一行右端；勾选时方框 `Primary` 实心 + 对勾 | 不再单独占一行，也不加说明副标题 |
| worktree 方框描边 | `TextTertiary` 45% 透明度 | 深色主题 `BorderSecondary` 与 `BgElevated` 同为 `#1a1a1a`，直接用等于没画 |

行为约束：头部只在草稿态出现；独立任务（无项目归属）整条不渲染。

## 5. 状态规则

### 5.1 触发器

| 状态 | 背景 | 前景 |
| --- | --- | --- |
| 默认 | 透明 | `Text` 主信息，`TextSecondary` 辅助信息 |
| Hover | `FillTertiary` | 保持主信息，辅助信息可提升一级 |
| 展开 | `FillTertiary` | 同 hover |
| 按下 | `FillSecondary` | 同 hover |
| 禁用 | 透明 | `TextDisabled` |

模式标题、模型名和当前档位应当始终可见；不要为了“极简”把默认状态做成纯图标，
除非窗口宽度确实无法容纳文本。

### 5.2 菜单行

| 状态 | 背景 | 选中表达 |
| --- | --- | --- |
| 默认 | 透明 | 无 |
| Hover | `FillTertiary` | 无 |
| 按下 | `FillSecondary` | 无 |
| 当前项 | `FillQuaternary` | 勾选或强调前景 |

同一行不能同时使用强底色、边框和额外选中块。当前项的背景只用于让眼睛落位，
真正的状态由勾选、模型名或档位文本表达。

### 5.3 输入状态

- 输入框不在编辑器内部绘制 focus ring。
- 聚焦增强由外层输入卡承担；不要把内层 TextArea 恢复成带边框控件。
- 拖入文件时提升外卡边框对比度，不新增覆盖式卡片。
- 附件、队列和错误提示位于编辑器上方，与正文共享同一内边距。

## 6. 模型选择器

> **改动中**：本节记录的是 Go **当前**布局。React 原版的段序是
> 「供应商行 → 模型列表（滚动）→ 思考强度滑杆 → 管理入口」，
> 与本节的「档位轨道在上、模型列表扁平铺开」不同。
> 改造依据与差异清单见 [13-composer-model-switch.md](13-composer-model-switch.md) §4 / §6；
> 该改造落地后本节需同步改写。

模型选择器承担两件事：确认当前模型、切换模型。信息顺序固定为：

1. 当前模型名；
2. “推理强度”标签与当前档位；
3. 一条细的可点击档位轨道；
4. 分组线；
5. 单行模型列表；
6. 独立的“管理模型”入口。

禁止把推理档位做成整页最大的黄色文字。档位是当前模型的属性，不是弹层标题。

档位数量完全来自模型目录（`ReasoningLevelsSorted`），支持
`none/minimal/low/medium/high/xhigh/max/ultra` 的任意子集；不得在 UI 上假定只有三档。
设置页不提供第二份档位选择，唯一入口是这里的滑杆。

供应商筛选行同样不设数量上限：胶囊放在 `ui.ScrollHorizontal` 里横向滚动，
每个胶囊必须 `Shrink(0)`（否则 Row 会压缩内容、不产生滚动范围），
视口宽度与面板一致（`modelMenuWidth = 320`）。末尾「未就绪」提示属于滚动内容，
不挤占视口；回归见 `internal/ui/composer_panels_test.go::TestModelProviderRowScrollsWhenOverflowing`。

模型行使用单行：`[provider logo] 模型名 [供应商名] [档位] [就绪/选中标记]`。
供应商名只作为弱化辅助信息，用于区分同名模型，不得挤占模型名的主视觉。

## 7. 权限模式与容量浮层

> **改动中**：React 原版的权限是「3 选 1 + plan 独立勾选」，有 Plan marker 与
> 完全访问确认框；容量触发器是百分比圆环、面板 320px 宽。差异清单见
> [14-composer-mode-plan-switch.md](14-composer-mode-plan-switch.md) 与
> [15-composer-context-usage.md](15-composer-context-usage.md)。

- 权限模式的四个选项使用图标 + 标题 + 说明，行高稳定；当前项显示勾选。
- 说明文字使用 `FontCaption` / `TextSecondary`，不得比标题更突出。
- 容量浮层先显示标题与占比，再显示一条 4px 进度条，最后显示分类和缓存率。
- 分类使用 5px 圆点与文本；不要给分类行加背景或分割卡片。
- 没有用量数据时只显示一行弱提示，不渲染空进度区。

## 8. 可访问性与交互

- 所有触发器保留可读的 `Label`，例如“执行模式”“选择模型”“Context usage”。
- 浮层打开后，触发器仍有 hover/open 反馈；关闭后视觉回到透明默认态。
- 外部点击、Escape、选择完成都走同一条关闭路径，不在各菜单重复写状态。
- 键盘焦点必须能进入浮层选项，并保持与鼠标 hover 相同的可读对比。
- 深色主题下 `BorderSecondary` 可能接近 `BgElevated`；浮层仍需依赖阴影或更亮的
  `Border` 保持边界可见，不能只靠同色边框。

## 9. 验收清单

- [ ] 输入卡外只有一层可见边框；编辑器内部没有第二层背景/边框。
- [ ] 未展开的模式、模型、容量触发器在默认态没有常驻实心底。
- [ ] 模型弹层首屏能同时看到当前模型、档位轨道和至少若干模型行。
- [ ] 模型行高度稳定，供应商副标题不换行、不顶到行边界。
- [ ] 模式弹层的当前项有勾选，且整行没有高对比选中块。
- [ ] 容量浮层只有一条主进度条，分类行无背景。
- [ ] 宽窗口（≥720）下浮层矩形完全落在窗口内，且不与输入卡正文重叠。
- [ ] **窄窗口（≤520）当前不满足**：模型触发器被挤成零宽或在窗口外，
      面板无法打开。实测数据见
      [13-composer-model-switch.md](13-composer-model-switch.md) §6.2。
      改造前本节不宜再以「窄窗口不被裁切」作为已达成项。
- [ ] `go test ./internal/ui -run 'Composer|Model|Context|Effort'` 通过；
      相关快照由人工复核。

## 10. 维护入口

- 视觉常量与共用外壳：`internal/ui/composer.go`
  - `composerRadius`
  - `composerControlHeight`
  - `composerControlRadius`（仅浮层菜单行）
  - `composerPillRadius`（工具栏控件与上下文 chip，`composerControlHeight / 2`）
  - `composerMenuRadius`
  - `composerMenuPadding`
  - `composerPopover`
  - `composerMenuShell`
  - `composerTrigger`
  - `composerMenuRowState`
- 参考布局（React 原版）：[04-composer.md](04-composer.md)
- 组件库决策：[11-ui-library.md](11-ui-library.md)
