# 会话主视图（Conversation）

> 入口：`packages/ui/src/v4/V4WorkspaceChatArea.tsx`（分屏宿主）→ `packages/ui/src/v4/WorkbenchPane.tsx`（pane 壳）→ `packages/ui/src/v4/SessionPane.tsx`（页面编排）→ `packages/ui/src/v4/ConversationTimeline.tsx`（滚动/时间线）＋ `packages/ui/src/v4/ConversationComposer.tsx`（底部输入壳）
> 平台：Desktop Electron / 普通 Web / 手机 Web 远控（同一 React 组件；`compactForRemoteControl` 与 container query 分流）
> 复刻优先级：P0
> 数值口径：`--ui-font-size: 14px`（`packages/ui/src/styles.css:91`）⇒ `text-ui-base`=14px、`text-ui-caption`=13px、`text-ui-sm`=12px、`text-ui-xs`=10px（`packages/ui/src/styles.css:186-191`）。Tailwind 间距 1 单位 = 4px。`max-w-2xl`=672px、`max-w-4xl`=896px、`max-w-6xl`=1152px、`max-w-xl`=576px、`w-80`=320px、`max-h-60`=240px、`max-h-8.5`=34px、`pt-14`=56px。
>
> **边界说明**：本文只覆盖 pane（会话区）内部；pane 上方还有外壳的 48px `WorkspaceHeader`（见 `01-app-shell.md` §5.7），不属本文范围。下文「没有可见的页头」指 pane 自身没有标题横条，不否定外壳 Header 的存在。

---

## 1. 职责与工作台分屏模型

会话主视图负责：多 pane 分屏工作台、每 pane 一个会话（含跨 workspace）、滚动时间线、底部 dock（queue/阻塞交互/composer）、右上角状态面板。

### 1.1 三层 owner

| 层 | 所有者 | 职责 | 源码 |
| --- | --- | --- | --- |
| 布局/焦点 | `usePaneLayoutStore`（或 workbench group） | 二叉分割树、每 pane 绑定、focused pane、持久化 | `packages/ui/src/v4/paneLayoutStore.ts:67-116` |
| 数据面 | `V4PaneConversationProvider`（每 pane 一个） | 按 endpoint+workspaceKey 复用 transport/SessionDataLayer；projection store 只读 | `packages/ui/src/v4/WorkbenchPane.tsx:396-401`、`packages/ui/src/v4/conversationProjectionStore.ts:1-12` |
| Shell 绑定 | `WorkbenchShellBinding`（primary pane 专属） | `sessionId`（activeTaskId）、readOnly、Git/status 面板 props、find/highlight props | `packages/ui/src/v4/WorkbenchPane.tsx:198-250` |

分屏状态机（纯函数布局）：

```
paneLayoutStore.root (PaneLayoutNode)
  ├─ leaf        → { paneId, rect 表达式 }
  └─ split(row|column, ratio, first, second)
        ratio ∈ [0.25, 0.75]（拖拽与恢复共用 clamp）
  ↓ collectWorkbenchLayout()
WorkbenchLayout { leaves[].rect, dividers[].{boundary,regionFraction} }
  ↓ 容器 style: --v4-split-<splitId> = ratio
绝对定位叶子（key=paneId，拆分不重挂）+ 9px 分隔条
```

- 叶子上限 `MAX_WORKBENCH_PANES = 4`（`packages/ui/src/v4/paneLayoutTree.ts:23`）；primary paneId 固定 `"workspace-main"`（`paneLayoutTree.ts:20`），初值单 primary（`paneLayoutTree.ts:110-114`）。
- 占比 clamp：`SPLIT_RATIO_MIN=0.25` / `SPLIT_RATIO_MAX=0.75` / 默认 `0.5`（`paneLayoutTree.ts:25-33`）。
- 拖动中只写容器 CSS 变量（rAF 合帧），pointerup 才提交 store；拖动期间 pane 子树零重渲染（`packages/ui/src/v4/WorkbenchSplitDivider.tsx:96-139`、`packages/ui/src/v4/workbenchLayout.ts:1-6`）。
- 恢复守卫：从 localStorage 恢复且未验证的绑定，用该 pane 自己 scope 的 sessions-index 验证存在性，缺失则塌缩（`WorkbenchPane.tsx:141-196`）。
- 跨 workspace pane 不复用 shell 的 Git/status（`WorkbenchPane.tsx:380`、`:442-458`）；active task change summary 只给 primary（`:450`）。
- 完整视图浮窗形态下多 pane 只显示 focused pane，其余 `hidden` 但保持挂载（`packages/ui/src/v4/V4WorkspaceChatArea.tsx:249-251`、`WorkbenchPane.tsx:103-107`）。
- `compactForRemoteControl`（手机远控）强制单 primary pane，忽略 group 与 paneLayout（`V4WorkspaceChatArea.tsx:218-222`）。

### 1.2 焦点视觉

| 状态 | 表现 | 源码 |
| --- | --- | --- |
| 多 pane 且 focused | `ring-1 ring-inset ring-[var(--color-brand)]` | `WorkbenchPane.tsx:105` |
| 多 pane 且非 focused | 遮罩 `backgroundColor: color-mix(in oklab, var(--color-background) 34%, transparent)` + `backdropFilter: brightness(0.94) saturate(0.94)`，`absolute inset-0 z-30 rounded-md`，`pointer-events-none` | `WorkbenchPane.tsx:70-73`、`:108-115` |
| 单 pane | `showFocusIndicator=false`，不画焦点框 | `V4WorkspaceChatArea.tsx:251` |
| 焦点获取 | `onPointerDownCapture` + `onFocusCapture`（capture，不干扰子树） | `WorkbenchPane.tsx:99-100` |

---

## 2. 整区线框图

单 pane、已绑定会话、1280px 以上（状态面板展开、消息列左移 168px）：

```
┌───────────────────────────── WorkbenchPane（absolute rect，h-full）─────────────────────────────┐
│  (floating) [workspace-badge 28px][X 关闭 28px]  ← 零高度，absolute left-2 top-2 z-20          │
│ ┌──────────────────── @container/conversation（flex col, flex-1, min-h-0）───────────────────┐ │
│ │                                              ┌─ ConversationStatusPanel（absolute top-0）─┐│ │
│ │                                              │ pt-4 right-4, z-20, w-80 / mini 胶囊 34px  ││ │
│ │                                              └────────────────────────────────────────────┘│ │
│ │ ┌── ConversationTimeline（flex col, flex-1, pb-4）───────────────────────────────────────┐ │ │
│ │ │ ┌ nav（w-12，仅 ≥864px，z-10）┐ ┌──────── 滚动视口 overflow-y-auto ─────────────────┐ │ │ │
│ │ │ │ ▬▬▬ turn rail（w-9）        │ │  content：flex min-h-full flex-col                 │ │ │ │
│ │ │ │                             │ │  ┌ 消息列（mx-auto，=100%-96/384px，max-w-6xl）─┐ │ │ │ │
│ │ │ │                             │ │  │ Turn section  pt-14 px-6 pb-5 gap-5          │ │ │ │
│ │ │ │                             │ │  │   ├ [user bubble 右对齐, max-w-xl]           │ │ │ │
│ │ │ │                             │ │  │   ├ history-status 「已工作 N 秒」+ 分割线    │ │ │ │
│ │ │ │                             │ │  │   ├ [reasoning 行]                            │ │ │ │
│ │ │ │                             │ │  │   ├ [tool call 行 ×N / 摘要组]                │ │ │ │
│ │ │ │                             │ │  │   ├ [assistant markdown 正文]                 │ │ │ │
│ │ │ │                             │ │  │   ├ [file summary 卡]                         │ │ │ │
│ │ │ │                             │ │  │   └ [轮尾操作栏 hover]                        │ │ │ │
│ │ │ │                             │ │  └───────────────────────────────────────────────┘ │ │ │ │
│ │ │ │                             │ │  ┌ bottom dock（sticky bottom-0，px-2，z-20）───┐  │ │ │ │
│ │ │ │                             │ │  │  [quota / runtime-exit / recover banners]    │  │ │ │ │
│ │ │ │                             │ │  │  [ConversationQueuePanel rounded-t-2xl]      │  │ │ │ │
│ │ │ │                             │ │  │  [权限卡 / 问答卡 圆角 16px，可折叠]          │  │ │ │ │
│ │ │ │                             │ │  │  [composer 输入壳]                            │  │ │ │ │
│ │ │ │                             │ │  │  [草稿态：推荐提示 mt-6]                      │  │ │ │ │
│ │ │ │                             │ │  └──────────────────────────────────────────────┘  │ │ │ │
│ │ │ │                             │ │       ↑ 「回到底部」圆钮 absolute bottom-full mb-2  │ │ │ │
│ │ │ └─────────────────────────────┘ └────────────────────────────────────────────────────┘ │ │
│ │ └────────────────────────────────────────────────────────────────────────────────────────┘ │ │
│ └────────────────────────────────────────────────────────────────────────────────────────────┘ │
└──────────────────────────────────────────────────────────────────────────────────────────────────┘
分隔条：9px 命中区，内部 1px 线，absolute z-10，hover/拖动变 brand 色
```

要点（都有源码依据）：

- **没有可见的页头横条**。`ConversationHeader` 只渲染 `sr-only` 标题节点 + 悬浮的 workspace 徽标/关闭按钮，不占布局高度（`packages/ui/src/v4/ConversationHeader.tsx:31-45`）。
- 状态面板覆盖在会话区右上角（`absolute top-0 z-20 pt-4`），不是 flex 兄弟（`ConversationStatusPanel.tsx:2062-2074`）；首轮用 `pt-14` 让位（`conversationLayout.ts:14-19`、`ConversationTimeline.tsx:2120-2133`）。
- 消息列与 composer dock 用**同一** `contentWidthClassName`，保证左右严格对齐（`ConversationTimeline.tsx:2095-2114`、`:2227-2234`）。
- 底部留白在滚动视口**之外**（timeline 根节点 `pb-4`），滚动条延伸到输入框底边（`ConversationTimeline.tsx:1976`、`docs/ui/chat-view-composition.md`）。

---

## 3. 区域尺寸与样式表

| 区域 | 尺寸/约束 | 布局 | 背景/边框/圆角 | 滚动 | 源码 |
| --- | --- | --- | --- | --- | --- |
| Workbench 容器 | `h-full min-h-0 w-full`，`position: relative` | 绝对定位子项 | 无 | 无 | `V4WorkspaceChatArea.tsx:533` |
| Pane 叶子 | `rect` = `calc()` 表达式（left/top/width/height）；`absolute flex min-h-0 min-w-0 flex-col` | 绝对定位 | 焦点环：`ring-1 ring-inset ring-[var(--color-brand)]`；非焦点遮罩见 §1.2 | 无 | `WorkbenchPane.tsx:94-117`、`workbenchLayout.ts:129-136` |
| 分隔条命中区 | 行方向 `width: 9px`；列方向 `height: 9px`；`translateX/Y(-50%)` | 绝对；`z-10` | 内部 `w-px`/`h-px`，`--color-border`；hover/拖动 `--color-brand` | 无 | `workbenchLayout.ts:138-155`、`WorkbenchSplitDivider.tsx:165-178` |
| Pane 根 | `relative flex h-full min-h-0 flex-col` | 纵向 flex | 无 | 无 | `SessionPane.tsx:6649-6652` |
| 拖拽落区提示 | `absolute inset-0 z-50`，`bg-accent/55 backdrop-blur-sm`；胶囊 `rounded-full px-4 py-2` | 居中 | `border-border bg-accent shadow-sm` | 无 | `SessionPane.tsx:6654-6668` |
| 悬浮 pane 动作区 | `absolute left-2 top-2 z-20`，`max-w-[calc(100%-1rem)]`，gap-1 | 横向 | 徽标：`h-7 max-w-[10rem] rounded-md border bg-[--color-popover] px-2 font-mono text-ui-base shadow-md`；关闭按钮 `size-7`（icon-md） | 无 | `ConversationHeader.tsx:42-81` |
| conversation 容器 | `@container/conversation`，`relative flex min-h-0 flex-1 flex-col` | 纵向 flex | 无 | 无（滚动在 timeline 内） | `SessionPane.tsx:6675-6681` |
| 状态面板外层 | `absolute top-0 z-20 pt-4`，右 `right-4`（inline）或 `inset-x-0 justify-end px-4`（auto），≥1280 改 `right-4 px-0` | 绝对 | — | 无 | `ConversationStatusPanel.tsx:2062-2074` |
| 状态面板（panel） | `w-80`（320px），`max-w-[calc(100cqw-2rem)]`，`max-h-[min(64dvh,32rem)]` | flex col | `rounded-2xl border-[--color-popover-border] bg-[--color-popover] shadow-md` | 内容容器 `overflow-y-auto p-2` | `ConversationStatusPanel.tsx:2094-2105`、`:2163-2168` |
| 状态面板（mini 胶囊） | `max-h-8.5`（34px），`w-max`，`max-w-[min(20rem,calc(100cqw-2rem))]` | inline-flex col | 同上 | 无 | `ConversationStatusPanel.tsx:2100-2101` |
| 胶囊摘要行 | `h-8`，`px-2 pr-8`，gap-1.5 | 横向 | 文字 `text-ui-base` + `text-ui-sm` 指标 | 无 | `ConversationStatusPanel.tsx:277-296` |
| Timeline 根 | `relative flex min-h-0 flex-1 flex-col`；有 dock 且非居中/浮窗时 `pb-4` | 纵向 flex | 无 | 无 | `ConversationTimeline.tsx:1968-1977` |
| 滚动视口 | `min-h-0 flex-1`；`overflow-x-hidden overflow-y-auto`；`[scrollbar-gutter:stable_both-edges]`；CSS 变量 `--markdown-table-layout-left/right-inset:16px`（`max-md` 8px） | 原生滚动 | 无 | **唯一纵向滚动 owner**；宽内容（表格/代码）由各自内部容器横滚 | `ConversationTimeline.tsx:2011-2050` |
| 内容层 | `flex min-h-full flex-col`；`style: overflow-anchor: none` | 纵向 | 无 | 不滚（跟随视口） | `ConversationTimeline.tsx:2052-2069` |
| 消息列 | `mx-auto w-full shrink-0` + `contentWidthClassName` + 状态面板偏移类 | 纵向 | 无 | 视口 | `ConversationTimeline.tsx:2104-2114` |
| 消息列宽度（会话） | `<864px`：`w-full`；`≥864px`：`calc(100% - 96px)`，上限 `896px`；`≥1280px`：`calc(100% - 384px)`，上限 `1152px` | — | — | — | `conversationLayout.ts:4-7` |
| 消息列宽度（草稿居中） | `max-w-2xl`（672px） | — | — | — | `conversationLayout.ts:3`、`:27` |
| 状态面板让位 | `@min-[1280px]/conversation:-translate-x-42`（= 168px 左移） | translate | — | — | `conversationLayout.ts:9-12`、`:50-57` |
| Turn section | `relative mx-auto flex w-full flex-col gap-5 px-4 @md/conversation:px-6 pb-5`；首轮 `pt-14`，被 timeline 清顶时 `pt-0` | 纵向 | 无 | 视口 | `ConversationTurnGroup.tsx:1482-1491` |
| user 行 | `group/user-row flex flex-col items-end`，无水平内边距（由 turn 提供） | 右对齐列 | 见 §5 | 视口 | `ConversationRowView.tsx:1130` |
| user 气泡 | `rounded-xl rounded-tr-xs border border-border bg-surface px-4 py-3`；`max-w-full`，容器 `≥624px` 时 `max-w-xl` | 纵向 gap-2 | 见左 | 内部正文折叠（120px） | `ConversationUserInputBubble.tsx:28-30` |
| assistant 正文 | `w-full text-ui-base`；markdown 容器 `size-full leading-[1.75] tracking-wide` | 纵向 | 无 | 视口 | `ConversationRowView.tsx:1613`、`message.tsx:2002-2005` |
| reasoning 行 | `not-prose min-w-0 flex flex-col` + `w-full` | 纵向 | 无 | 内容 `max-h-60 overflow-auto` | `reasoning.tsx:210`、`:451-475` |
| 工作历史状态行 | `flex w-full flex-wrap items-center justify-between gap-2 border-b pb-2`（border `--color-border`/50） | 横向 | 下边框 | 无 | `ConversationTurnGroup.tsx:581-587` |
| 工具行 | `py-0`（无 per-tool padding），连续间距由组容器 `gap-1` 提供 | 纵向 | 无 | 视口 | `ConversationRowView.tsx:1897-1898`、`ConversationTurnGroup.tsx:316-317` |
| 工具详情 | `CollapsibleContent`（`text-popover-foreground`）+ 内层 `pt-2` | 纵向 | 无 | 内部预览自滚 | `ToolLayout.tsx:20-22`、`:346-357` |
| composer dock | `pointer-events-none z-20 flex w-full justify-center`；会话态 `sticky bottom-0`；内容 `px-2` | 横向居中 | 无 | 同滚动视口 | `ConversationTimeline.tsx:2206-2234` |
| composer 壳 | `chat-composer-region z-20 w-full shrink-0 @container/composer`；草稿 `max-w-2xl` | 纵向 | 有 contextHeader 时内层 `rounded-2xl bg-surface shadow-xl/5` | 无 | `ConversationComposer.tsx:2896-2905`、`:2968-2978` |
| 队列面板 | 全宽；`rounded-t-2xl border border-border bg-surface p-1`；`-mb-7 pb-7`（与 composer 咬合） | 纵向 | 见左 + `backdrop-blur-md` | 列表 `overflow-hidden`（不滚） | `ConversationQueuePanel.tsx:439-448` |
| 阻塞交互卡 | 全宽，`rounded-2xl border border-border bg-popover shadow-xs`；`max-h-[min(72dvh,42rem)]` | 纵向 | 见左 | 卡内单一滚动区 | `PermissionDialog.tsx:892-901`、`ElicitationDialog.tsx:963-980` |
| 草稿推荐提示 | `w-full min-w-0 px-2 py-4`（非主动推荐态外层 `h-8`） | 纵向 | 条目 `rounded-xl p-3` | 无 | `ConversationDraftSuggestedPrompts.tsx:195`、`ConversationDraftSuggestedPromptsContainer.tsx:736-737` |
| turn navigator | nav `absolute inset-y-0 left-0 z-10 w-12`；rail `left-3 w-9 max-h-[calc(100%-6rem)]` | 绝对 | 条：`h-0.5 w-3 rounded-full`，`bg-foreground`/`bg-foreground-subtlest` | rail 自身 `overflow-y-auto`（隐藏滚动条） | `ConversationTurnNavigator.tsx:143-160`、`:257-273` |
| 回到底部按钮 | `size-7`（icon）+ `rounded-full` | `absolute bottom-full mb-2 left-1/2 -translate-x-1/2 z-30`（dock 内）；无 dock 时 `absolute bottom-3` | `bg-card hover:bg-card-selected`，`variant=outline` | 无 | `ConversationTimeline.tsx:2236-2248`、`:2256-2262`、`:160-179` |

全局滚动条样式（桌面与 Web 共用）：`width/height: 14px`，轨道透明，thumb `min-height:32px`、`border:3px solid transparent`、`border-radius:9999px`、`background: var(--color-border)`、`background-clip: padding-box`（`packages/ui/src/styles.css:892-914`）。滚动中显色、停 1s 淡出由 `[data-scrollbar-*]` 属性驱动（`styles.css:2372-2426`），会话滚动容器不切换 `overflow`。

---

## 4. 组件树与关键伪代码

```
V4WorkspaceChatArea                         V4WorkspaceChatArea.tsx:532-571
├─ WorkbenchLeafPane × leaves               :534-557
│  └─ ChatPaneShell (absolute, data-focused) WorkbenchPane.tsx:79-119
│     ├─ [非焦点遮罩 div]                    :108-115
│     ├─ PaneRestoredGuard（可选）           :141-196
│     └─ V4PaneConversationProvider
│        └─ SessionPane                      SessionPane.tsx:6620-6963
│           ├─ [drag overlay]
│           ├─ ConversationHeader（零高度）   ConversationHeader.tsx:39-84
│           └─ div.@container/conversation
│              ├─ ConversationSharePopover / SelectionPanel（可选）
│              ├─ ConversationStatusPanel     ConversationStatusPanel.tsx:2062+
│              ├─ [readOnly 错误条 / 订阅错误面板 + runtimeExitBanner]
│              └─ ConversationTimeline        ConversationTimeline.tsx:1968-2264
│                 ├─ ConversationSelectionTooltip（划词，可选）
│                 ├─ ConversationTurnNavigator
│                 ├─ div[role=scroll]  ← 唯一纵向滚动
│                 │  └─ content
│                 │     ├─ [emptyState | message layer]
│                 │     │   ├─ headerSlot（分享导入块）
│                 │     │   ├─ virtual history（absolute rows, translateY）
│                 │     │   ├─ live tail（运行中轮）
│                 │     │   └─ ConversationPendingGuideList
│                 │     └─ bottomDock（sticky bottom-0）
│                 │        └─ ConversationBottomDockTransition(mode="chat")
│                 │           └─ [quota][runtimeExit][recovery][Queue]
│                 │              [V4InteractionDialogs][composer][suggested]
│                 └─ ConversationBackToBottomButton（无 dock 时）
└─ WorkbenchSplitDivider × dividers          :558-569
```

居中列与断点伪代码：

```
contentWidthClassName =
  centeredEmptyLayout ? CONVERSATION_DRAFT_CONTENT_WIDTH_CLASS_NAME   // "max-w-2xl"
  : statusPanelLayout === "none"
      ? CONVERSATION_CONTENT_WITHOUT_STATUS_PANEL_WIDTH_CLASS_NAME
      : CONVERSATION_CONTENT_WITH_STATUS_PANEL_WIDTH_CLASS_NAME
// 两个常量当前完全相同（源码事实）：
//   "w-full
//    @min-[864px]/conversation:w-[calc(100%_-_6rem)]
//    @min-[864px]/conversation:max-w-4xl
//    @min-[1280px]/conversation:w-[calc(100%_-_24rem)]
//    @min-[1280px]/conversation:max-w-6xl"
// conversationLayout.ts:4-7

offsetClassName = statusPanelLayout === "none" ? undefined
                : "@min-[1280px]/conversation:-translate-x-42"   // 168px
// conversationLayout.ts:50-57
```

`statusPanelLayout` 由 SessionPane 派生（`SessionPane.tsx:5741-5756`）：

```
variant = override ?? "auto"                                  // conversationLayout.ts:35-41
inline  = !isDraft && hasContent && variant !== "mini"        // conversationLayout.ts:43-48
layout  = !inline ? "none" : variant === "auto" ? "auto" : "inline"
```

自适应用词（源码口径）：

- `auto`：`< 1280px` 时只显示 mini 胶囊且**不**让位；`≥ 1280px` 显示完整面板并左移 168px（`ConversationStatusPanel.tsx:2071`、`:2104`）。
- `inline`（用户手动「始终展开」）：任何宽度都 `right-4` 完整面板 + 偏移。
- `none`：不挂载面板、不预留偏移。

---

## 5. 消息行解剖

V4 **没有头像、没有时间戳徽标、没有气泡尖角之于 assistant**。assistant 是平铺文本；user 是右对齐气泡。

| 行类型 | 结构 | 关键样式 | 源码 |
| --- | --- | --- | --- |
| user | `RowShell.group/user-row flex flex-col items-end` | turn 提供 `px-4 @md:px-6` | `ConversationRowView.tsx:1130` |
| user 附件区 | `mb-2 flex max-w-xl flex-col items-end gap-2`；媒体 `flex flex-wrap justify-end gap-2`；文件/引用 pills 同层顺序：文件 → 评论 → 网页 → PPT → 对话引用 → 插件 | 右对齐换行 | `ConversationRowView.tsx:1147-1214` |
| user 气泡 | `rounded-xl rounded-tr-xs border border-border bg-surface px-4 py-3 text-ui-base`；`max-w-full`，容器 ≥624px 时 `max-w-xl`（576px） | 右上角 2px 小圆角 | `ConversationUserInputBubble.tsx:28-30` |
| user 长正文 | 收起 `max-height:120px`；`scrollHeight > 121` 进入可展开；mask `linear-gradient(to bottom, black 0%, black 70%, transparent 100%)`；展开按钮 `rounded-full bg-background shadow-sm`（`size=sm`，图标 16px），收起态绝对居中贴底，展开态 `pt-2` | 高度过渡 `300ms ease-out`，`motion-reduce:transition-none` | `ConversationUserInputBody.tsx:7-25`、`:107-145` |
| user 来源/状态 | `mt-1 text-right text-ui-sm text-foreground-subtlest`（计划任务来源、genUi、插件、pending guide status） | 右对齐小字 | `ConversationRowView.tsx:1131-1139`、`:1230-1260` |
| user 操作 | `MessageActions mt-1`：复制 + 编辑（`PencilIcon size-3.5`）；桌面 `opacity-0 → group-hover/user-row:opacity-100 focus-within:opacity-100`；远控常显 | `MessageActions` = `flex items-center gap-1` | `ConversationRowView.tsx:1263-1286`、`message.tsx:153-157` |
| assistant 正文 | `RowShell.group/assistant-row` → `div[data-conversation-selectable] w-full text-ui-base` → `GenUiMessageResponse`（markdown 渲染） | `leading-[1.75] tracking-wide`，首/末子元素去 margin | `ConversationRowView.tsx:1606-1633`、`message.tsx:2002-2005` |
| assistant 尾部卡片 | 代码评论卡 `mt-3`、预览卡 `mt-3`（见 §7） | — | `ConversationRowView.tsx:1634-1660` |
| assistant 操作 | 完成态才渲染：复制 / 赞 / 踩 / fork / retry / hook 详情 / bot 投递；`mt-1`，桌面 hover 显现；时间文字 `select-none text-ui-sm text-foreground-subtlest` | 图标按钮 `size-7`，gap-1 | `ConversationRowView.tsx:1664-1683`、`:1508` |
| reasoning | `Reasoning`（`not-prose min-w-0 flex flex-col`）→ `ReasoningTrigger`（`inline-flex gap-2 text-ui-base`，Brain 16px + 标签 + 单行流式摘要 + chevron 16px，chevron 收起时 `opacity-0 → group-hover/reasoning:opacity-100`）→ `ReasoningContent`（`pt-3`，内容 `max-h-60 overflow-auto ml-2 border-l pl-3.5`，文字 `whitespace-pre-wrap text-foreground-subtlest`） | 默认收起；用户手动展开不被 streaming 覆盖 | `ConversationRowView.tsx:1688-1720`、`reasoning.tsx:352-355`、`:412-420`、`:451-475` |
| tool | `RowShell.py-0` → `ToolCallBlock`（按 tool identity 选 renderer） | 摘要行 `inline-flex gap-2 text-ui-base`；见 §6 | `ConversationRowView.tsx:1897-1981` |
| system/状态行 | 无独立 "system bubble"。协议侧用：`turnHeader`（灰底分隔：`border-b py-1 text-ui-sm`，正文 `turn · {origin} · {state}`，通常不显示）、`timelineMarker`（分隔线组件）、`subagent` 兜底摘要、`artifact` 卡、`unreadable` 警示条 | artifact：`rounded-lg border border-card-border bg-card px-3 py-2`；unreadable：`text-ui-xs` + `InfoIcon size-3.5` | `ConversationRowView.tsx:1723-1731`、`:161-175`、`:256-277`、`:1984-1998`、`:2023-2079` |
| error | 不在行内：错误横幅统一进 bottom dock（见 §7） | — | `SessionPane.tsx:6788-6816` |

行间距（重要）：

- turn 内部：`gap-5`（20px）；工作历史内容之间 `gap-1`（4px），历史块前 `pt-5`（20px）（`ConversationTurnGroup.tsx:1487`、`:317`、`:386`）。
- 兄弟节点补 `mt-5`（20px）而不是 flex gap，避免折叠动画末帧跳动（`ConversationTurnGroup.tsx:738-740`）。
- turn 之间：`pb-5`（20px）+ 下一轮 `pt-14` 或 `pt-0`（`ConversationTurnGroup.tsx:1488`）。
- 工具行之间无额外 padding，由 `gap-1` 提供（`ConversationRowView.tsx:1895-1898`）。

**规格冲突（以源码为准）**：`docs/ui/v4-chat-turn-render-units.md` 说运行底部是「13px Orbit 方块」；源码是 16px 图标槽（`size-4`）+ 20px SVG（`size-5`）+ 文字 `text-ui-base` + 计时 `text-ui-caption`（`chat-loading.tsx:137-141`、`:204-228`、`ConversationTurnGroup.tsx:233-239`）。

---

## 6. 工具调用卡片

### 6.1 层级

```
row.kind==="toolCall"
  ↓ ConversationRowView.ToolCallRowView        ConversationRowView.tsx:1758-1981
  ↓ toolCallRowToLegacyNode(row)               v4/toolCallRowAdapter.ts
  ↓ ToolCallBlock → resolveRenderer(tool identity)
  ↓ ToolLayout（摘要行 + 可折叠详情）            ToolCallBlocks/ToolLayout.tsx:67-359
     ├─ ToolSummaryRow（图标 / kind / 主文本 / 次文本 / diff / 状态 / chevron）
     └─ CollapsibleContent(pt-2) → ToolCallBody（预览 / 参数 / 结果）
```

连续只读工具在 `ConversationAssistantWorkItems` 里被聚合为 `ConsecutiveSummaryGroup`（`ConversationTurnGroup.tsx:318-370`、`ToolSummaryRow.tsx:261-387`）。

### 6.2 摘要行规格

| 元素 | 规格 | 源码 |
| --- | --- | --- |
| 容器 | `inline-flex max-w-full items-center gap-2 self-start text-ui-base` | `ToolSummaryRow.tsx:231` |
| 图标槽 | 16px（`size-4`），`text-foreground-subtle`；hover 提升为 `foreground`；分组内隐藏（`[data-summary-leading-icon]:hidden`） | `ToolSummaryRow.tsx:86-93`、`:378` |
| kind 标签 | `font-normal whitespace-nowrap shrink-0`；运行中 `animated-gradient-text`，否则 `text-foreground-subtle` | `ToolLayout.tsx:143-148` |
| 主/次文本 | `SummaryContent`：`flex items-center gap-2 font-normal text-foreground-subtle` | `ToolSummaryRow.tsx:156-174` |
| diff 计数 | 摘要行 `trailingText`：`inline-flex items-center gap-1 whitespace-nowrap font-mono leading-none tabular-nums`；`+N` 用 `text-diff-added`、`-N` 用 `text-diff-removed`，两者都为 0 时不渲染 | `ToolCallBlocks/renderers.tsx:14-45`、`ToolSummaryRow.tsx:163-171` |
| 状态词 | 有 tooltip 时 `underline decoration-dotted underline-offset-2 cursor-help`，tooltip `max-w-96`，内含复制按钮（1.5s 反馈） | `ToolLayout.tsx:241-303` |
| 展开箭头 | `ChevronRightIcon size-4`，`opacity-0`，`group-hover/tool-summary:opacity-100`，展开 `rotate-90`，`duration-200` | `ToolSummaryRow.tsx:235-243` |
| 可点击但非折叠（summaryAction） | `role=button tabIndex=0`，Enter/Space 触发；用于 subagent 打开侧栏 | `ToolSummaryRow.tsx:195-209` |
| 状态映射 | 运行 `chat.toolCall.status.running`；失败 `failed`；另有 `denied`/`stopped`；终态无结果文案见 `tool-display-rendering.md` | `ToolCallBlocks/renderers/explore.tsx:37`、`edit.tsx:92-94`、`task-output.tsx:61-67` |

### 6.3 折叠/展开与内存

- 展开状态键：`persistOpenKey ?? toolId`，模块级 `Map<string, boolean>` 持久（跨虚拟列表重挂保留）（`ToolLayout.tsx:17-19`、`:106-109`）。
- 收起后**延迟 300ms** 才卸载内容：Radix 折叠动画需要读 `--radix-collapsible-content-height`，提前卸载会撑出空白块（`ToolLayout.tsx:20`、`:196-211`）。
- `autoOpen` 一次性自动展开；`autoCollapseOnComplete` 只在 running→完成边沿收起一次（`ToolLayout.tsx:155-180`）。
- 分组头不写原工具展开记忆，强制 `canToggle:false`（preview 模式）（`ToolLayout.tsx:362-386`）。

### 6.4 详情体

| 内容 | 规格 | 源码 |
| --- | --- | --- |
| 通用顺序 | 内联预览 → （plan 预览）→ 参数 → 结果 → kind | `ToolCallBody.tsx:47-84` |
| 参数/结果 | `ToolInput`/`ToolOutput`：标题 `text-ui-base uppercase tracking-wide`，内容 `max-h-60 overflow-auto rounded-md bg-muted/50` | `components/ai-elements/tool.tsx:118-166` |
| 内联 markdown | `max-h-60 overflow-auto rounded-xl border border-border bg-muted/15 px-3 py-3` | `ToolCallBody.tsx:109` |
| 内联代码 | `max-h-60 overflow-auto rounded-xl bg-muted/15` | `ToolCallBody.tsx:129` |
| 内联 diff | `space-y-3`；diff 容器 `mb-2 max-h-60 overflow-auto rounded-xl border border-border bg-card` | `ToolCallBlocks/renderers/EditInlineDiffContent.tsx:63-72` |
| 回退工具卡 | 浅底细边框、12px 内边距（`p-3`），参数→结果分区细线 | `docs/ui/tool-display-rendering.md`（“兜底工具”段） |

### 6.5 批量分组

- 只有「连续同族只读摘要」成组；组头显示统计（`formatAssistantSummaryStatistics`）或折叠态变更摘要，展开后完整保留组内真实顺序、状态与展开记忆（`ConversationTurnGroup.tsx:318-370`）。
- 组内容区：`mt-2 max-h-[calc(16lh+30*var(--spacing))] overflow-y-auto`；内层 `ml-2 flex flex-col gap-2 pl-4` + 左侧 1px 导线（`before:border-l before:border-border`），并隐藏组内条目图标与 reasoning 缩进（`ToolSummaryRow.tsx:365-383`）。
- 组运行态：`groupRunning = taskRunning && tailRowId === lastRowId`，此时组头显示滚动摘要且扫光，不显示统计（`ToolSummaryRow.tsx:286-352`）。

---

## 7. 会话内嵌面板

| 面板 | 位置 | 尺寸/样式 | 源码 |
| --- | --- | --- | --- |
| 状态面板（Git/Goal/Todo/Plan/Running） | conversation 容器右上角，`absolute top-0 pt-4 right-4`（auto 时 `<1280` 只显示 mini） | panel `w-80 max-h-[min(64dvh,32rem)]`，`rounded-2xl`，内容 `p-2 gap-2 overflow-y-auto`；mini 胶囊 `max-h-8.5` | `ConversationStatusPanel.tsx:2062-2105`、`:2163-2168` |
| 区块限高 | Goal/计划/终端/智能体内容 `max 12rem`；进程区块 `max 20rem`；超出只滚该区块 | — | `docs/ui/chat-summary-panel.md`（“区块”段） |
| 文件变更汇总（轮尾） | turn 内、最终正文之后、操作栏之前 | 卡 `overflow-hidden rounded-xl border border-border bg-card`；头行 `h-10 px-2`，`ChevronRightIcon size-3.5`，标题 `font-medium truncate`，统计 `tabular-nums`；展开区 `border-t` | `ConversationFileSummaryPanel.tsx:245-302`、`ConversationTurnGroup.tsx:1571-1577` |
| 队列面板 | bottom dock 内、composer 之前 | `rounded-t-2xl border border-border bg-surface p-1 backdrop-blur-md`，`-mb-7 pb-7`（下方 28px 与 composer 咬合）；行 `rounded-xl px-1.5 py-1 pr-1`，hover `bg-hover/30`，`space-y-0.5`；拖拽把手 `GripVertical size-4`；立即发送按钮 `variant=secondary` + 图标 14px | `ConversationQueuePanel.tsx:439-513`、`:221-378` |
| 队列暂停横幅 | 面板顶部 | `mb-1 min-h-10 rounded-xl border border-border/70 bg-surface-raised px-3 py-2` + 「恢复」ghost 按钮 | `ConversationQueuePanel.tsx:449-479` |
| 配额横幅 | bottom dock 最前 | 见 `ChatErrorBanner` 同族壳（`rounded-xl border bg-surface px-3 py-2`） | `SessionPane.tsx:6486-6502` |
| 命令恢复横幅 | 配额之后 | 非阻断提示条 | `SessionPane.tsx:6504-6512` |
| runtime 退出横幅 | dock 内（会话正常时）；错误面板替换时间线时移到面板尾部 `max-w-2xl px-4` | `mb-3 flex flex-wrap items-center gap-2 rounded-xl border border-border bg-surface px-3 py-2 backdrop-blur-md`，关闭按钮 `rounded-md px-2 py-1 hover:bg-hover` | `AgentRuntimeExitBanner.tsx:47-70`、`SessionPane.tsx:6503`、`:6813-6815` |
| 错误横幅 ChatErrorBanner | composer 之上（composer 内 `mb-6`） | 外层 `flex w-full justify-center`；条 `w-full flex flex-wrap items-center gap-2 rounded-xl bg-surface backdrop-blur-md border border-border px-3 py-2`；图标 16px，文字 `text-ui-base font-medium`（配置类可换行，否则 truncate） | `ChatErrorBanner.tsx:284-317`、`ConversationComposer.tsx:2914-2943` |
| 只读提示 | 替换整个 bottom dock | `w-full min-w-0 break-words rounded-xl border border-border bg-surface px-4 py-3 text-ui-base text-foreground-subtle` | `SessionPane.tsx:6474-6483` |
| 只读控制错误 | conversation 容器内 `mx-4 mt-3` | `rounded-lg border bg-surface-hover px-3 py-2 text-ui-base text-danger` | `SessionPane.tsx:6788-6796` |
| 待引导消息 | 消息层末尾（live tail 之后） | `flex flex-col gap-5 px-4 pt-5`；逐条渲染 user row，状态文案 `chat.message.turnSteer.pending` | `ConversationPendingGuideList.tsx:40-51`、`ConversationTimeline.tsx:2183-2203` |
| 空态（草稿） | 滚动内容顶部，居中 | 外层 `flex min-h-full flex-col items-center px-2` + `before:min-h-[52px] before:basis-[29dvh]` + `after:min-h-4 after:flex-1`；问候 `max-w-2xl mb-10 gap-6`，字号 20–30px 自适应（远控固定 20px），Logo `absolute` 居中 `w-[min(72vw,25rem)] aspect-[5/4]` | `ConversationTimeline.tsx:2060-2062`、`ConversationDraftEmptyState.tsx:171-206` |
| 草稿推荐提示 | composer 之后（dock 流内） | 容器 `w-full px-2 py-4`，标题行 `px-3 pb-2 text-ui-sm`，条目 `rounded-xl p-3 gap-3 hover:bg-hover`；非主动推荐态外层 `h-8`；`SessionPane` 追加 `mt-6`（办公模式 `mt-4`） | `ConversationDraftSuggestedPrompts.tsx:195-258`、`ConversationDraftSuggestedPromptsContainer.tsx:736-737`、`SessionPane.tsx:6568-6585` |
| 助手代码评论卡 | assistant 正文下 `mt-3` | 折叠外壳 `overflow-hidden rounded-xl border border-border bg-card`；头行 `h-10 px-3`，展开后 `border-t`，内部条目 `min-h-10 px-6 py-2` | `AssistantCodeCommentCards.tsx:54-95`、`:135-172` |
| 助手预览卡 | assistant 正文下 `mt-3` | 列表 `flex w-full flex-col gap-3`；单卡 `rounded-xl border border-card-border bg-card p-3 pr-4`，图标槽 `size-11 rounded-md bg-background`，标题/副文本 `text-ui-base leading-5` truncate | `AssistantPreviewCards.tsx:231-232`、`:294-343` |
| 分享导入提示 / 分享面板 | 消息列顶部 headerSlot / 左 rail 替代 | 与消息列同宽同偏移 | `ConversationTimeline.tsx:2087-2103`、`SessionPane.tsx:6695-6706` |

**历史面板（已无消费者，不要复刻）**：`packages/ui/src/v4/ConversationGoalBanner.tsx`、`packages/ui/src/v4/ConversationBackgroundWorks.tsx`、`packages/ui/src/TodoPanel.tsx`、`packages/ui/src/MessageChangeSummaryPanel.tsx` 在 `packages/ui/src` 中已无引用（仅 `MessageChangeSummaryPanel` 被一个待评审 fixture 引用）。Goal/Todo/Plan/后台任务当前全部由 `ConversationStatusPanel` 呈现（`docs/ui/plan-mode-panel.md:1-5`）。

---

## 8. 阻塞交互（会话内卡片）

`V4InteractionDialogs` 从 `snapshot.pendingInteractions` 取**第一个**可渲染项（permission / userInput / pluginInstall），渲染在 bottom dock 内、composer 之前（`SessionPane.tsx:6534-6551`、`V4InteractionDialogs.tsx:117-123`、`:340-491`）。composer 保持挂载但 `aria-hidden` 且 `display:none`（`ConversationComposer.tsx:2896-2905`）。

| 交互 | 判定 | 卡片规格 | 键盘/倒计时 | 源码 |
| --- | --- | --- | --- | --- |
| 权限确认 | `payload.kind === "permission"` | `w-full shrink-0 relative z-1`；卡 `rounded-2xl border border-border bg-popover shadow-xs overflow-hidden`；内层 `p-3 gap-3`；标题行 `text-ui-base font-medium text-foreground-subtle` + origin badge；选项 listbox `space-y-1`（`role=listbox`）；反馈输入行 `flex w-full items-center gap-3 rounded-xl px-3 py-2`，序号 `w-5`，Textarea `max-h-[5lh]`；底栏 `flex items-center justify-between px-1`：左 `Info size-4` + `chat.permission.keyboardHint`，右确认按钮 `size=lg`（32px）`bg-brand text-foreground-inverse` | 方向键/数字选；Enter 确认；确认按钮在反馈为空时禁用；`responseError` 行 `text-destructive` | `PermissionDialog.tsx:892-962`、`:965-1258`、`:1260-1286` |
| 权限卡（高窗） | SaveWorkflow 类 | `max-h-[min(72dvh,42rem)] overflow-y-auto`；`min-height ≥36rem` 时切「选项钉底、上方单滚动区」 | 单一滚动容器（不允许嵌套多层滚动） | `PermissionDialog.tsx:891-915`、`docs/ui/tool-display-rendering.md`（“WorkflowPermissionBlock”段） |
| AskUserQuestion / Elicitation | `payload.kind === "userInput"`，且 `toolName` 为 `askuserquestion` 或存在 `autoResolution` | `w-full shrink-0`；卡 `flex max-h-[min(72dvh,42rem)] flex-col overflow-hidden rounded-2xl border border-border bg-popover shadow-xs`；内层 `p-3 gap-3`；正文滚动区 `overflow-y-auto overscroll-contain pr-1`；标题区 `<Badge>`(`max-w-40 truncate`) + 题干 `leading-6 whitespace-pre-wrap`（移动端 `line-clamp-4` + 展开按钮）；翻页行 `ChevronLeft/Right size-3` + `n / total`（`min-w-10 text-center`）；底栏「忽略 / 确认」`size=lg`，主按钮 `bg-brand` | 倒计时按钮 `data-elicitation-countdown-seconds`（`chat.elicitation.countdownSeconds`），首次交互即触发 snooze；移动端整卡可折叠为一行摘要（`max-md:hidden` 切换） | `ElicitationDialog.tsx:963-1160`、`:944-960`、`V4InteractionDialogs.tsx:432-477`、`docs/ui/ask-user-question-header-title.md` |
| ExitPlanMode（计划模式退出） | `toolName === "exitplanmode"`（仍是 ElicitationDialog） | 与问答卡同壳；一次性提交后上报 `onPlanInteractionAccepted` 供远控恢复 | 无独立倒计时 | `V4InteractionDialogs.tsx:432`、`:462-476` |
| 插件安装 | `payload.kind === "pluginInstall"` | `PluginInstallCard` | — | `V4InteractionDialogs.tsx:348-358` |
| workspaceHookReview | 不进通用 Dialog | 由 Settings/Hooks 行内处理，这里返回 null | — | `V4InteractionDialogs.tsx:344-347` |

AskUserQuestion 在**消息流里的工具行**另有 `ToolCallBlocks/renderers/ask-question.tsx` 摘要展示（`ToolCallBlocks/renderers/ask-question.tsx`），但它不承担阻塞应答。

---

## 9. 交互与状态

### 9.1 滚动锚定（FOLLOWING / DETACHED）

```
FOLLOWING ──用户上滚且可离底(distanceToBottom > 48px)──▶ DETACHED
    ▲                                                        │
    └──────────用户回底 / 点「回到底部」/ 提交新 prompt────────┘
```

| 规则 | 数值/实现 | 源码 |
| --- | --- | --- |
| 离底阈值 | `BOTTOM_ANCHOR_EPSILON_PX = 48` | `packages/ui/src/v4/timelineScrollAnchor.ts:13` |
| 程序化贴底 | `scrollTop = scrollHeight - clientHeight`（不用 smooth） | `docs/ui/chat-scroll-bottom-pinning.md`（“实现边界”） |
| 用户意图优先 | wheel/touch/keyboard 先登记意图，再处理 `scroll` 事件 | 同上；`timelineScrollAnchor.ts:44-70`、`:109-168` |
| 回到底部可见性 | `shouldShowBackToBottom(following,rowCount) = !following && rowCount>0` | `timelineScrollAnchor.ts:200-206` |
| 滚动记忆 | 按 workspaceKey + pane + session 隔离，最多 200 项，renderer-local | `docs/ui/chat-scroll-bottom-pinning.md`（“实现边界”）、`packages/ui/src/lib/chatSessionScrollMemory.ts` |
| 内容锚点 | 内容层 `overflow-anchor: none`（禁用浏览器 scroll anchoring，自管锚点） | `ConversationTimeline.tsx:2068` |
| 历史前插 | 前插后 `scrollTop += (nextTotalSize - prevTotalSize)`；触发阈值 `LOAD_OLDER_TRIGGER_PX=64`、预取 2 屏 | `timelineScrollAnchor.ts:279-295` |

### 9.2 虚拟滚动

- 虚拟单位 = **turn render unit**（不是 raw row）；`estimateSize` 优先用按 `turnId` 的高度缓存，未知轮保守取一屏（`clientHeight`），兜底 `DEFAULT_ROW_HEIGHT_ESTIMATE_PX = 72`（`ConversationTimeline.tsx:845-886`、`packages/ui/src/v4/timelineRowHeightCache.ts:11`）。
- `overscan: 2`（`ConversationTimeline.tsx:121`、`:879`）。
- `getItemKey = unit.key`（稳定 turnId）→ 拆分/关闭/前插不重挂（`ConversationTimeline.tsx:846-849`）。
- `scrollMargin = headerSlotHeight`（分享导入块占据同一滚动容器）（`ConversationTimeline.tsx:882-886`）。
- 运行中最后一轮不进虚拟历史，单挂在 `data-v4-live-tail` 容器里；终态时迁入虚拟列表（`ConversationTimeline.tsx:2151-2182`）。

### 9.3 turn navigator（左 rail）

| 条件 | 值 | 源码 |
| --- | --- | --- |
| 启用 | 容器宽 ≥ `CONVERSATION_TURN_NAVIGATOR_MIN_WIDTH_PX = 864` 且 query 行 ≥ 2 且未被分享面板隐藏 | `conversationTurnNavigatorHelpers.ts:73`、`ConversationTimeline.tsx:620-621` |
| 外壳 | `absolute inset-y-0 left-0 z-10 w-12`；`<864px` 时 `invisible opacity-0 -translate-x-2` | `ConversationTurnNavigator.tsx:150` |
| rail | `absolute left-3 top-1/2 max-h-[calc(100%-6rem)] w-9 -translate-y-1/2 overflow-y-auto`，隐藏滚动条 | `:152-158` |
| 单项 | 10px 高命中行；条 `h-0.5 w-3 origin-left rounded-full`，`backgroundColor` 用 `bg-foreground`/`bg-foreground-subtlest`，`opacity` 由视觉状态给出，运行中最低 0.72 | `:219-273` |
| hover 卡 | 侧右 `sideOffset={8}`，`w-80 max-w-[calc(100vw-2rem)] border p-3`，两句预览各 `line-clamp-2/3` | `:277-299` |
| 行为 | 点击平滑滚动（`prefers-reduced-motion` 时 auto）；目录失效按 `turnNavigatorDirectoryRevision` 重探测 | `:245-250`、`ConversationTimeline.tsx:2004-2008` |

### 9.4 会话内查找

- 查找框 `TaskFindDialog` 属于聊天区，挂在 `WorkspaceShellLayout` 的 chat placement（`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:1363`），手机端由 shell 的独立 `chatOverlay` 插槽承载；不进入聊天正文 DOM，不占窗口按钮区（`docs/ui/chat-find-placement.md`）。
- 定位型滚动（查找高亮、全局搜索高亮、fork 锚点）必须先退出吸底，避免下一帧流式布局把视口拉回底部（`docs/ui/chat-scroll-bottom-pinning.md`）。
- 查找导航请求版本与命中索引分离；查询/命中/导航三者在 renderer 本地（`chat-find-placement.md`“结果导航语义”）。

### 9.5 分屏拖拽

| 步骤 | 行为 | 源码 |
| --- | --- | --- |
| pointerdown（主键/触摸） | `setPointerCapture`，记录 `regionPx = 容器主轴尺寸 × regionFraction` | `WorkbenchSplitDivider.tsx:65-94` |
| pointermove | rAF 合帧写 `--v4-split-<splitId>`，不触发 React 渲染 | `:96-115` |
| pointerup/cancel | 写最终 CSS 变量 → `onCommitRatio` → store → localStorage | `:117-139` |
| 视觉 | 命中区 9px、`cursor-col-resize`/`row-resize`；1px 线 hover/拖动变 `--color-brand` | `:153-179` |

### 9.6 只读态 / 流式中

| 状态 | 行为 | 源码 |
| --- | --- | --- |
| `readOnly` | 不渲染 composer；bottom dock 只剩只读提示；行内编辑/fork/retry/反馈入口关闭 | `SessionPane.tsx:6280`、`:6474-6483`、`:6845-6850`、`:6931-6949` |
| subagent 只读 pane | `binding.readOnly`：不渲染 composer，不反写 shell activeTaskId | `WorkbenchPane.tsx:376-379`、`V4WorkspaceChatArea.tsx:387-397` |
| 流式中 | FOLLOWING 时内容增长持续贴底；底部 `ChatLoading`（Orbit + `chat.loading.working` + 100ms 计时，`text-ui-caption`）；顶部不显示「工作中」标签与分割线 | `chat-loading.tsx:192-228`、`ConversationTurnGroup.tsx:725-731` |
| 折叠状态 | 运行中 history 强制展开（`open = turnRunning || defaultOpen || userOpen`）；终态按 `assistantHistoryDefaultOpen` 折叠为「已工作 N 秒」；异常终态 `chat.history.stopped` 强制展开 | `ConversationTurnGroup.tsx:731-736`、`:540-631`、`docs/ui/v4-chat-turn-render-units.md` |
| 交互阻塞 | 有 pendingInteraction 时 composer 隐藏且底部 `ChatLoading` 不显示 | `ConversationComposer.tsx:2899-2900`、`conversationRowContext.ts:60-62` |

---

## 10. 平台 / 远控差异

| 维度 | Desktop / 普通 Web | 手机 Web 远控（`compactForRemoteControl`） | 源码 |
| --- | --- | --- | --- |
| Pane 模型 | 最多 4 pane 分屏，group 可跨 workspace | 强制单 primary pane；忽略 group/paneLayout | `V4WorkspaceChatArea.tsx:218-222` |
| 行内操作可见性 | hover 显现（`opacity-0 → group-hover:opacity-100`） | 常显 `opacity-100`（无 hover） | `ConversationRowView.tsx:1263-1269`、`:1676-1682`、`ConversationTurnGroup.tsx:1604-1610` |
| 状态面板 | auto：<1280 mini / ≥1280 完整；可手动 panel/mini | `isWebRemoteControl` 传入，移动视口走紧凑判断 | `ConversationStatusPanel.tsx:2094-2105`、`SessionPane.tsx:6726-6727` |
| 草稿问候 | 字号 20–30px 随标题宽度自适应 | 固定 20px（`text-xl/[1.2]`） | `ConversationDraftEmptyState.tsx:63-65`、`:190-195` |
| 草稿空态 | 居中 + dock 贴底（`centerEmptyStateWithDock`） | `compactEmptyStateWithDock`：改用普通居中文案，不用 29dvh 布局 | `ConversationTimeline.tsx:557-558`、`SessionPane.tsx:6904-6916` |
| 查找框 | 挂 conversation panel | shell 的 `chatOverlay` 插槽，层级高于抽屉遮罩，仍可聚焦 | `docs/ui/chat-find-placement.md` |
| 划词动作 | 启用（非移动视口） | `isMobileTextInputViewport` 时整体不提供 | `SessionPane.tsx:6931-6949` |
| 消息链路 | `desktop-continuous` 直连流 | `web-remote-replayable` 快照/gap 恢复；UI 只是渲染差异，不改消息边界 | `docs/ui/chat-view-composition.md`、`AGENTS.md`（进程/协议段） |
| 面板描边/间距 | 对话与 side pane 0.5px 描边、间距 3px、微弱阴影 | 无面板描边布局 | `docs/ui/v4-chat-turn-render-units.md`（“面板与滚动呈现”） |

---

## 11. mygo 复刻建议

### 11.1 现有 Go 版差距（`apps/zcode-go/internal/ui/chat.go`）

当前实现是「侧栏 + 顶栏 Tab + 一个 List + 输入行」的简化工作台：

```
ui.Row(c).Fill()
├─ Sidebar(...)                                      chat.go:126
└─ Column(Grow(1))                                   chat.go:129
   ├─ 顶栏 Row(Padding(10,20), Border 0,0,1,0)       chat.go:131-143
   ├─ Tabs（Chat / Files / Automations）             chat.go:140
   └─ renderChatWorkflow                             chat.go:176-246
      ├─ PlanCard（Plan Mode 时）                    chat.go:178-189
      ├─ ui.List(Grow(1).Padding(16,24).Gap(16))     chat.go:192-194
      ├─ QuestionCard                                chat.go:197-226
      └─ 输入行 Row(Padding(14,24), Border top)      chat.go:229-245
```

对照 React 版的差距（逐项）：

| React 版事实 | Go 版现状 | 差距 |
| --- | --- | --- |
| 无可见页头，会话标题只做 `sr-only`；pane 徽标/关闭按钮浮在左上 8px | 有 1 像素下边框的实心顶栏，含 Tab 与状态 Badge | 布局模型不同：顶栏挤占高度，与状态面板 `absolute top-0` 冲突 |
| 右上角状态面板（Git/Goal/Todo/Running）浮层，panel 320px / mini 34px | 无 | 需新增浮层 + `container` 宽度断点 |
| 消息列居中且有 96px/384px 收窄与 max-w 上限 | `ui.List` 全宽 + `Padding(16,24)` | 需引入居中列 + 断点 |
| turn = 一个虚拟单元（user + 全部 assistant work + 尾行） | 每条 message 一个 list row | 需重划虚拟单位与折叠边界 |
| assistant work 折叠为「已工作 N 秒」 | reasoning 常开（`ReasoningOpen: true`，`chat.go:398`） | 与「默认收起、运行中只显示加载」相反 |
| tool 卡摘要行（icon+kind+主文本+状态+chevron），详情 240px 内滚 | `components.ToolCard` 只显示 name/state/output | 摘要/详情分层与状态词缺失 |
| user 气泡 576px 上限、右上 2px 圆角、长正文 120px 折叠 | `MaxWidth(650)`、`Radius(12)` 全角 | 数值与折叠语义都不一致 |
| composer 贴底 sticky，滚动条延伸到输入框底边 | 输入行是 List 的兄弟，固定占位 | 需改为滚动视口内 sticky（或视口外固定 + 16px 底部留白） |
| 阻塞交互卡（权限/问答）在 dock 内、composer 之前 | `QuestionCard` 独立区块（`chat.go:197-226`） | 位置正确但无 composer 互斥/倒计时/折叠 |
| 队列面板与 composer 咬合（`-mb-7 pb-7`） | 无 | 可后置 |

### 11.2 最小可行 component 划分（mygo 原生）

```
ui.Column (Grow(1) FillHeight)                        // SessionPane
├─ StatusPanel（可选）  ui.Column.Absolute().Right(16).Top(16).ZIndex(20)
│     panel: Width(320).MaxHeight(min(64dvh,512))     // 32rem=512
│            Radius(16).Border(1, PopoverBorder).Background(Popover)
│     mini : MaxHeight(34) + 单行 HStack
├─ ui.List(&listState, len(units))  Grow(1)           // Timeline；ListState.FollowEnd
│     Padding(0).ScrollbarInsets(...)                 // 4 边留白 + 16px gutter
│     行内：TurnView（一个 render unit）
│        ui.Column().Gap(20).Padding(20,24,20,24)      // gap-5 / px-6 / pb-5
│          ├─ UserBubble   ui.Row -> ui.Spacer + Column(MaxWidth(576), Padding(12,16), Radius(12))
│          ├─ HistoryStatus ui.Row.Border bottom 1px + Text("已工作 N 秒")
│          ├─ ReasoningRow 折叠（默认收起）MaxHeight(240) 内滚
│          ├─ ToolRow(s)   摘要 HStack + 折叠详情 MaxHeight(240)
│          ├─ AssistantText markdown.View / markdown.Stream
│          └─ TurnActions（hover 显现用 Element.Hovered() 切换 Opacity）
└─ BottomDock（dock 需与 List 同滚动视口 → 见下）
      QueuePanel（可选）
      InteractionCard（权限/问答）
      Composer（TextInput + 发送/停止）
```

mygo 可用能力对照（`/home/user/VSCode/mygo/ui/api_gen.go`、`ui/list.go`）：

| 需要 | mygo API | 说明 |
| --- | --- | --- |
| 吸底跟随 | `ListState.FollowEnd` + `FollowAnimation` | 语义接近 React 的 FOLLOWING；滚动离开即停跟随、回到底部自动恢复（`ui/list.go:54-68`） |
| 保持历史位置 | `ListState.Key`（turnId）+ `KeepOffset` | 分页前插时不跳（`ui/list.go:42-53`） |
| 底部固定 dock | 方案 A：`Element.Sticky()`（`api_gen.go:8088`）；方案 B：List 之外固定高度 Column，等价于 “视口外 16px 留白” | React 版把留白放视口外，Go 版用 B 更容易对齐 |
| 浮层（状态面板） | `Absolute` + `Top/Right` + `ZIndex`（`api_gen.go:3416`、`:8780`） | 容器需 `Relative`/`Clip` 语义对应 `overflow-hidden` |
| 折叠（工具/思考/历史） | `Collapsible`（`CollapsibleParts.Panel`，`api_gen.go:129-160`） | 高度动画由框架给；内容延迟卸载需自行保 300ms 以免末帧跳动 |
| hover 才显示的操作栏 | `Element.Hovered()`（`api_gen.go:5651`）+ `Opacity` | 远控/触屏改为常显 |
| 左侧 turn rail | `Absolute().Left(12).Width(36)` + `ui.List`（rail 自身列表） | 每项 10px 高、条 12×2px、圆角 |
| 回到底部按钮 | `Absolute` + `Bottom`/`Translate` + `Button` | 只在离底且行数 >0 时绘制 |
| 内滚容器（reasoning/工具详情） | `MaxHeight` + `Scrollbars(true)` + `KeepScrollbars` | 与 React 的 `max-h-60 overflow-auto` 对齐 |
| 文本字号 | `FontSize(14)` / `12` / `10`；行高 `LineHeight(1.75)` 给正文 | 与 `text-ui-*` 一一对应 |

建议落地顺序（每步都可独立验收）：

1. 把「每 message 一行」改成「每 turn 一行」；`ListState.Key` 用 turnId，`FollowEnd` 打开。
2. 引入居中列：`MaxWidth(1536)` 级容器 + 左右 `(Grow+Fixed)` 或指标居中；先不做 1280 断点，固定 1152px 上限。
3. 抽 `TurnView`：user 气泡 → history status → reasoning → tools → assistant → actions。
4. 加 status panel 浮层（先只做 Running + Git 两种摘要，mini 形态固定 34px）。
5. 底部 dock 改为固定列（queue / interaction / composer），并让 List 底部留白 16px。
6. 最后补 tool 摘要/详情分层与 240px 内滚。

---

## 12. 相关规格索引

| 主题 | 文档 |
| --- | --- |
| 页面编排（历史版，已标注不作为规范） | `docs/ui/chat-view-composition.md` |
| turn render unit / 折叠 / Explore 聚合 / 状态面板 | `docs/ui/v4-chat-turn-render-units.md` |
| user 消息展示与长正文折叠 | `docs/ui/v4-user-message-display.md`、`docs/ui/user-message-plain-text.md` |
| assistant history DOM（历史版） | `docs/ui/assistant-message-history-layout.md` |
| 吸底与滚动权 | `docs/ui/chat-scroll-bottom-pinning.md` |
| 虚拟滚动 | `docs/ui/chat-virtual-scroll.md` |
| 状态面板（右上角） | `docs/ui/chat-summary-panel.md` |
| 队列 | `docs/ui/chat-message-queue.md`、`docs/ui/composer-edit-mode.md` |
| 查找框位置 | `docs/ui/chat-find-placement.md`、`docs/ui/task-find-dialog.md` |
| 工具展示 | `docs/ui/tool-display-rendering.md`、`docs/ui/tool-inline-diff.md` |
| 计划模式（已并入状态面板） | `docs/ui/plan-mode-panel.md` |
| AskUserQuestion 头部/移动端 | `docs/ui/ask-user-question-header-title.md` |
| 助手预览卡 / 代码评论卡 | `docs/ui/assistant-preview-cards.md`、`docs/ui/assistant-code-comment-cards.md` |
| 文件变更汇总 | `docs/ui/task-file-change-summary.md` |
| 轮次导航 | `docs/ui/conversation-turn-navigator.md` |
| runtime 退出提示 | `docs/ui/agent-runtime-exit-notice.md` |
| 输入区（复刻参考） | `apps/zcode-go/docs/ui-reference/04-composer.md` |
| 设计令牌 | `apps/zcode-go/docs/ui-reference/00-design-tokens.md` |

---

## 13. 未确认项

1. **`@md/conversation` 的具体 px 断点**：源码只声明容器断点 `md`，本仓库未覆盖 `--container-md`，按 Tailwind v4 默认应为 `28rem`(448px)，未在仓库内找到显式数值定义 → 标「未确认」。`@min-[624px]`、`@min-[864px]`、`@min-[1280px]` 是显式值，可直接照抄。
2. **composer 高度**：dock 无固定高度，由输入框行数与工具栏决定；`--v4-floating-composer-dock-height` 只在浮窗形态由 JS 上报（`ConversationTimeline.tsx:2043-2045`），未找到固定基线值。
3. **state 面板各区块内部的精确行高/间距**只按类名归纳（例如 Git 行 `h-8`、Goal 条目 `px-2 py-2`），未逐项验证所有子组件；对复刻影响小的细节应在实现时以视觉验收为准。
4. **`ConversationShareSelectionPanel` / 分享只读时间线**不在本文范围（属于分享流程），文中只标注了它占据 headerSlot 与左 rail 的事实。
5. **手机 Web 的 `chatOverlay` 具体挂载节点**：只确认在 `WebRemoteControlMobileShell` 的插槽，未逐行核对 DOM 层级。
6. **Go 版 mygo 细节**：`Element.Sticky()` 在 List 滚动容器内的实际行为、`Collapsible` 的高度动画是否自带 300ms 卸载保护，需要在实际 mygo 版本上验证（本文按 API 签名与注释推断）。
7. `docs/ui/v4-chat-turn-render-units.md` 与源码的两处冲突已在正文标注（13px Orbit vs 16px 槽；面板描边 0.5px 未在本文核对对应 CSS）。
