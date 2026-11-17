# 输入区（Composer）

> 入口：`packages/ui/src/v4/ConversationComposer.tsx`（壳）＋ `packages/ui/src/prompt-editor/ChatPromptEditor.tsx`（输入卡）＋ `packages/ui/src/LexicalChatInput.tsx`（编辑器）
> 平台：Desktop Electron / 普通 Web / 手机 Web 远控（同一 React 组件，靠 container query 与媒体查询分流）
> 复刻优先级：P0
> 数值口径：`--ui-font-size: 14px`（`packages/ui/src/styles.css:91`），`text-ui-base`=14px、`text-ui-lg`=16px、`text-ui-caption`=13px、`text-ui-sm`=12px、`text-ui-xs`=10px（`packages/ui/src/styles.css:186-198`）。Tailwind 间距 1 单位 = 4px。

---

## 1. 职责与在页面中的位置

Composer 是会话页唯一输入入口，负责：正文编辑（Lexical）、@//$ 触发器面板、`+` 附件/上下文菜单、附件条与上传状态、模式/模型/思考等级/上下文用量工具栏、语音输入、发送/停止、草稿编辑态、队列面板贴边。

**定位方式**：Composer 不在 pane 里固定，而由时间线的 bottom dock 承载。

| 维度 | 规则 | 源码 |
| --- | --- | --- |
| dock 插入点 | 时间线滚动容器末尾的 `<div data-v4-composer-dock>`，`z-20 flex w-full justify-center pointer-events-none` | `packages/ui/src/v4/ConversationTimeline.tsx:2206-2224` |
| 会话态定位 | `sticky bottom-0`（与消息同一滚动视口，滚到底时贴底） | `ConversationTimeline.tsx:2222` |
| 浮窗形态 | `absolute inset-x-0 bottom-0`（完整视图浮窗，不随消息滚动） | `ConversationTimeline.tsx:2216-2217` |
| 草稿居中形态 | 非 sticky：`shrink-0` / `mt-3 shrink-0`，由居中容器摆位 | `ConversationTimeline.tsx:2218-2222` |
| dock 内容宽度 | 复用 `contentWidthClassName`；非居中、非浮窗时额外 `px-2`（8px） | `ConversationTimeline.tsx:2225-2234` |
| 视口底部留白 | 有 dock 且非居中时时间线根节点 `pb-4`（16px） | `ConversationTimeline.tsx:1976` |
| 草稿垂直位置 | 居中空态列表用 `before:basis-[29dvh]` 撑出约 29dvh 的顶部空白 | `ConversationTimeline.tsx:2060-2062` |

**列宽（与消息列对齐）** — `packages/ui/src/v4/conversationLayout.ts:3-7`：

| 场景 | class | 实际宽度 |
| --- | --- | --- |
| 草稿居中（`centered`） | `max-w-2xl` | 672px |
| 会话 ≥864px | `@min-[864px]/conversation:w-[calc(100%_-_6rem)] @min-[864px]/conversation:max-w-4xl` | 容器宽 − 96px，上限 896px |
| 会话 ≥1280px | `@min-[1280px]/conversation:w-[calc(100%_-_24rem)] @min-[1280px]/conversation:max-w-6xl` | 容器宽 − 384px，上限 1152px |
| 会话 <864px | `w-full` | 100% |

`centered` 由宿主传入：`contextHeader={isDraft && !isFloatingPresentation ? draftComposerHeader : undefined}`、`centered={isDraft}`（`packages/ui/src/v4/SessionPane.tsx:6317-6318`）；composer 自身再叠 `max-w-2xl`（`packages/ui/src/v4/ConversationComposer.tsx:2901-2904`）。

**DOM 层级（从外到内）**：

```
div.chat-composer-region (z-20 w-full shrink-0 @container/composer)   ConversationComposer.tsx:2896-2905
├─ input[type=file].hidden                                            :2907-2913
├─ ChatErrorBanner 包裹 (mb-6)                                        :2918-2943
├─ 初始化失败条 (mb-2)                                                :2944-2967
└─ div.chat-composer-input-surface (relative w-full)                  :2968-2978
   ├─ [草稿] contextHeader 行 (p-1.5)                                 :2986-2993
   ├─ 选区上限 alert (mb-2)                                           :2994-3003
   ├─ ChatPromptEditor (form + 输入卡)                                :3004-3071
   └─ 附件错误 p-3                                                    :3072-3077
```

---

## 2. 整体线框图

### 2.1 草稿态（centered，带 context header 卡片）

```
             ┌──────────── max-w-2xl (672px) ────────────┐
             │  div.chat-composer-input-surface           │
             │  rounded-2xl bg-surface shadow-xl/5        │
             │ ┌────────────────────────────────────────┐ │
             │ │ p-1.5  [📁 project ▾] [⎇ main ▾]   [☐] │ │ contextHeader: 40px
             │ ├────────────────────────────────────────┤ │
             │ │ ┌ form (relative) ────────────────────┐ │ │
             │ │ │ ┌ 输入卡 rounded-2xl border p-3 ───┐ │ │ │
             │ │ │ │ [附件行 / 编辑条]  topContent    │ │ │ │
             │ │ │ │ placeholder / 正文 min-h-10      │ │ │ │
             │ │ │ │                                  │ │ │ │
             │ │ │ │ [+] [mode▾][plan]  [◔][model▾][🧠][↑] │ │ │
             │ │ │ └──────────────────────────────────┘ │ │ │
             │ │ └──────────────────────────────────────┘ │ │
             │ └────────────────────────────────────────┘ │
             └────────────────────────────────────────────┘
```

### 2.2 会话态（stacked，无 context header）

```
   ┌───── 宽度按 conversationLayout 计算 ─────┐
   │ ┌ 输入卡 rounded-2xl border-[0.5px] p-3 ┐│
   │ │ [附件缩略图 48×48 …] [文件 chip h-12]  ││ topContent
   │ │                                        ││
   │ │ 正文 / placeholder   min-h-10 max-h-40 ││
   │ │                                        ││
   │ │ [+] [Agent▾] [💡Plan]   [◔][model▾][🧠 Medium][🎤][↑] ││
   │ └────────────────────────────────────────┘│
   └───────────────────────────────────────────┘
        ↑ 队列表贴在卡片上方（rounded-t-2xl，-mb-7/pb-7）
```

### 2.3 弹层相对位置

```
        ┌──── @ // $ / + 面板（与输入卡等宽）────┐
        │  绝对定位容器 absolute inset-x-0        │
        │  bottom-full z-20（在 form 内）         │
        └────────────────┬───────────────────────┘
                    mb-1 │ 4px
        ┌────────────────┴───────────────────────┐
        │            Composer 输入卡              │
        └────────────────────────────────────────┘
                模型/模式/思考菜单：side=top 向上弹出
```

---

## 3. 尺寸与样式表

| 区域 | 尺寸/约束 | 背景/边框/圆角 | 源码 |
| --- | --- | --- | --- |
| `chat-composer-region` | `w-full shrink-0`，`z-20`，container `@container/composer`；草稿 `max-w-2xl` | 无 | `ConversationComposer.tsx:2901-2904` |
| 草稿外层卡（有 contextHeader） | 无内边距（内层自己排） | `rounded-2xl`(16px) `bg-surface` `shadow-xl/5` | `ConversationComposer.tsx:2972-2977` |
| contextHeader 行 | `p-1.5`(6px)，`flex-wrap`，`gap-0`；子项高 28px | 无（跟随外层卡） | `ConversationComposer.tsx:2986-2993` |
| 输入卡（form 内 shell） | `p-3`(12px)，`flex flex-col gap-3`(12px)，`overflow-hidden` | `rounded-2xl`(16px)；`border-[0.5px] border-input-border`；`bg-input`；`shadow-(--shadow-composer-soft)` | `ChatPromptEditor.tsx:418-430` |
| 输入卡 hover/focus | hover 边框 `input-border-hover`；`focus-within` 边框 `input-border-focused`(brand) + `bg-input-focused` | — | `ChatPromptEditor.tsx:424` |
| 输入卡拖拽激活 | `border-brand bg-input-focused ring-1 ring-brand/30` | — | `ChatPromptEditor.tsx:426-428` |
| 输入卡 inline 变体 | `flex-row flex-wrap items-end gap-2 p-2` | — | `ChatPromptEditor.tsx:425` |
| 编辑器 | `min-h-10`(40px) / `max-h-40`(160px)，`overflow-y-auto`；正文 `text-ui-base leading-5`(14/20px)，手机远控 `text-mobile-input-safe leading-6`(16/24px) | 透明、无边框、`outline-none` | `LexicalChatInput.tsx:1824-1835`、`lib/mobileTextInput.ts:99-108` |
| placeholder | `absolute left-0 top-0`，同字号；`text-foreground-subtlest`；手机远控 `line-clamp-2` | — | `LexicalChatInput.tsx:1805-1818` |
| 工具栏行 | `flex items-end gap-3`(12px)；inline 变体 `gap-1.5 shrink-0` | — | `ChatPromptEditor.tsx:454-457` |
| 工具栏左簇 | `flex shrink-0 items-center gap-1`(4px) | — | `ChatPromptEditor.tsx:458-466` |
| 工具栏右簇 | `ml-auto flex shrink-0 items-center justify-end gap-1.5`(6px) | — | `ChatPromptEditor.tsx:468-471` |
| `+` 按钮 | `size-7`(28px)，`rounded-lg`(8px)，图标 `size-4` | ghost | `ChatPromptActionMenu.tsx:248-262` |
| 发送按钮 | `size-7`(28px)，`rounded-full`，图标 `size-4` | `bg-brand text-foreground-inverse`，hover `bg-brand/80` | `ChatPromptEditor.tsx:489-503`、`ConversationComposer.tsx:2734-2746` |
| 停止按钮 | `size-7`(28px)，`rounded-full`，`SquareIcon size-4 fill-current` | `variant=secondary` | `ConversationComposer.tsx:2712-2726` |
| 编辑态取消按钮 | `size-8`(32px)，`icon-lg` | ghost | `ChatPromptEditor.tsx:472-487` |
| 附件媒体缩略图 | `size-12`(48px) | `rounded-lg bg-surface`，`::after` 叠 `border-border` | `ConversationComposer.tsx:2309` |
| 附件文件 chip | `h-12`(48px)，`w-fit`，`p-1.5`(6px) `pr-6`(24px)，`gap-2` | `rounded-lg border border-border bg-surface` | `ConversationComposer.tsx:2310` |
| 附件文件图标块 | `size-9`(36px) | `rounded-md bg-background` | `ConversationComposer.tsx:2375-2380` |
| 附件删除按钮 | `size-3.5`(14px)，`right-0.5 top-0.5`；默认 `opacity-0`，hover/focus/无 hover 设备常显 | `rounded-full bg-primary` | `ConversationComposer.tsx:2502` |
| 队列表 | `p-1`，`-mb-7 pb-7`（压到输入卡下方） | `rounded-t-2xl border border-border bg-surface backdrop-blur-md` | `ConversationQueuePanel.tsx:439-447` |
| 队列行 | `px-1.5 py-1 pr-1 gap-2` | `rounded-xl`，hover `bg-hover/30` | `ConversationQueuePanel.tsx:231-232` |
| 编辑态条 | `gap-2 px-2 py-1`，`text-ui-sm` | `rounded-md bg-secondary` | `composer-edit-mode/ComposerEditBar.tsx:63-75` |
| 错误横幅容器 | `mb-6`(24px) | 独立于输入卡 | `ConversationComposer.tsx:2918` |
| 初始化失败条 | `mb-2 px-3 py-2 gap-2` | `rounded-lg border border-card-border bg-card` | `ConversationComposer.tsx:2947-2966` |
| 附件错误提示 | `p-3 gap-2`，`text-warning` | — | `ConversationComposer.tsx:3073` |
| 拖拽遮罩 | `absolute inset-0`，`bg-accent/55 backdrop-blur-sm` | `rounded-2xl` | `ChatPromptEditor.tsx:431-438` |
| 拖拽提示 pill | `px-4 py-2 gap-2`，`text-ui-base` | `rounded-full border border-border bg-accent shadow-sm` | `ChatPromptEditor.tsx:433-436` |

**阴影 token**：`--shadow-composer-soft` 在 `@theme` 为 `0 0 #0000`（无阴影，`styles.css:90`），仅 `.theme-zai-light` 覆盖为 `0 1px 3px rgb(0 0 0 / 4%), 0 6px 18px rgb(0 0 0 / 4%)`（`styles.css:555`）。即 **Zai Dark 的输入卡没有投影，只靠 0.5px 边框**。

**按钮尺寸 token**（`packages/ui/src/components/ui/button.tsx:27-37`）：

| size | 尺寸 | 圆角 |
| --- | --- | --- |
| `xs` | `h-5`(20px) `px-2` `text-ui-base` | `rounded-sm`(4px) |
| `sm` | `h-6`(24px) `px-2` `text-ui-base/relaxed` | 默认 `rounded-md` |
| `default` | `h-7`(28px) `px-2` `text-ui-base` | 默认 |
| `lg` | `h-8`(32px) `px-2.5` | `rounded-lg`(8px) |
| `icon` / `icon-md` | `size-7`(28px) | `icon`: 默认；`icon-md`: `rounded-lg` |
| `icon-sm` | `size-6`(24px) | 默认 |
| `icon-lg` | `size-8`(32px) | `rounded-lg` |
| `icon-xs` | `size-5`(20px) | `rounded-sm` |

**最小高度推算**（stacked、无 topContent）：`12(p-3) + 40(编辑器 min-h-10) + 12(gap-3) + 28(h-7 工具栏) + 12(p-3) = 104px`。
带 contextHeader 的草稿卡：`+ p-1.5×2(12) + 28 = +40`，约 144px。

---

## 4. 组件树与关键伪代码

```
ConversationComposer (memo)
└─ div.chat-composer-region
   ├─ ChatErrorBanner / 初始化失败条
   └─ div.chat-composer-input-surface
      ├─ [draft] contextHeader: ProjectComposerMenu(workspace chip) + GitBranchSwitcher + WorktreeToggle
      └─ ChatPromptEditor   (form)
         ├─ div.app-trigger-panel  absolute inset-x-0 bottom-full z-20   ← 面板 portal 目标
         └─ div[data-composer-layout]  (输入卡 shell)
            ├─ 拖拽遮罩
            ├─ topContent  = [ComposerEditBar] + [附件行/引用 chip 行]
            ├─ LexicalChatInput (editor)
            │  ├─ ContentEditable  min-h-10 max-h-40
            │  └─ plugins: SlashCommandPlugin / MentionPlugin / PromptHistoryPlugin /
            │              PasteCapturePlugin / LeadingChineseSlashAliasPlugin / …
            └─ 工具栏行
               ├─ 左: [ChatPromptActionMenu(+)] [V4ComposerModeSwitch] [Plan marker]
               │      [Hook/MCP 指示] [CUA 入口] [BackgroundWork 入口]
               └─ 右: submitControl =
                      [ComposerStatusSlot] [ChatContextUsage]
                      [ModelConfigSelect] [HighspeedIndicator] [ThoughtLevelCycleControl]
                      [VoiceInputButton] [Stop | Send]
```

关键伪代码（结构，不复制实现）：

```tsx
// ConversationComposer.tsx:2887-2968
<div className={cn("chat-composer-region z-20 w-full shrink-0 @container/composer",
                   centered && "max-w-2xl")}>
  {visibleError && <div className="mb-6 w-full shrink-0"><ChatErrorBanner/></div>}
  <div className={cn("chat-composer-input-surface relative w-full",
                     contextHeader && "rounded-2xl bg-surface shadow-xl/5")}>
    {contextHeader && <div className="relative z-10 p-1.5 flex min-w-0 flex-wrap items-center gap-0">
                        {contextHeader}</div>}
    <ChatPromptEditor topContent={topContentNode}
                      leadingActions={leadingActionsNode}
                      submitControl={submitControlNode} ... />
  </div>
</div>
```

```tsx
// ChatPromptEditor.tsx:410-506
<form className="relative">
  <div className="absolute inset-x-0 bottom-full z-20" ref={setPanelContainer} />
  <div data-composer-layout className="relative flex flex-col gap-3 overflow-hidden
       rounded-2xl border-[0.5px] border-input-border bg-input p-3
       shadow-(--shadow-composer-soft) hover:border-input-border-hover
       focus-within:!border-input-border-focused focus-within:bg-input-focused">
    {topContent}
    <LexicalChatInput/>                  {/* 编辑区 */}
    <div className="group/toolbar flex items-end gap-3">
      <div className="flex min-w-0 flex-1 items-center">…左侧…</div>
      <div className="ml-auto flex shrink-0 items-center justify-end gap-1.5">…右侧…</div>
    </div>
  </div>
</form>
```

---

## 5. 自上而下解剖

### 5.1 Context header（仅草稿态）

- 只在 `isDraft && !isFloatingPresentation` 时传入（`SessionPane.tsx:6317`）。
- 外层：`relative z-10 p-1.5 flex min-w-0 flex-wrap items-center gap-0`（`ConversationComposer.tsx:2988`）→ 行高 = 6+28+6 = **40px**。
- 内容顺序（`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:1914-1984`）：
  1. `ProjectComposerMenu` — workspace chip：`rounded-full hover:bg-surface-hover`，按钮 `text-ui-base/relaxed`，图标 `size-4`，尾部 `ChevronDownIcon size-3.5`，标题 `truncate`（`project-sidebar/ProjectComposerMenu.tsx:302-357`）。office 模式改为 `WorkspacePluginPreview`。
  2. `GitBranchSwitcher` — 分支 chip：`Button size=default`(h-7) `rounded-full pl-3 pr-2`，`GitBranchIcon size-4`，文案 `max-w-25`(100px) `truncate`，尾部 `chevron 14px` 或 `LoaderCircle 14px animate-spin`；手机远控只剩 `size-8` 图标（`GitBranchSwitcher.tsx:181-216`）。
  3. 可选 `WorktreeToggle`，`ml-auto` 贴右（`WorkspaceShellLayout.tsx:1976-1983`）。
- 两个 chip 容器都传 `className="px-0 pt-0"`，避免切换时高度抖动（`WorkspaceShellLayout.tsx:1956,1965`）。
- 下拉菜单：`w-72 max-w-[calc(100vw-2rem)]`，搜索框 `h-8`，列表 `max-h-60`（`ProjectComposerMenu.tsx:366-394`）；分支菜单 `w-72`、列表 `max-h-48`、强制向上弹出（`WorkspaceShellLayout.tsx:1966-1970`）。

> 注意：源码里 contextHeader 只有 workspace / 分支 / worktree 三项，**没有**配额 chip。配额在工具栏右侧的 context 圆点浮层里（见 6.5），与 `docs/ui/chat-input-context.md` 一致。

### 5.2 编辑区

| 项 | 值 | 源码 |
| --- | --- | --- |
| 最小高度 | 40px（`min-h-10`） | `LexicalChatInput.tsx:1828` |
| 最大高度 | 160px（`max-h-40`），超出后编辑器内部滚动 | `LexicalChatInput.tsx:1828` |
| 行高/字号（桌面） | 20px / 14px（`leading-5` + `text-ui-base`） | `LexicalChatInput.tsx:1828`、`lib/mobileTextInput.ts:108` |
| 行高/字号（手机远控） | 24px / 16px（`leading-6` + `text-mobile-input-safe`） | `lib/mobileTextInput.ts:106-108` |
| 段落 margin | `0`（`EDITOR_THEME.paragraph = "m-0"`） | `LexicalChatInput.tsx:1701-1703` |
| placeholder 定位 | `absolute left-0 top-0`，与正文同左边界 | `LexicalChatInput.tsx:1809-1814` |
| placeholder 颜色 | `text-foreground-subtlest` | 同上 |
| placeholder 行数 | 桌面不限制；手机远控 `line-clamp-2` | `LexicalChatInput.tsx:1810` |
| 外层 | `div.relative.flex-1` → `LexicalComposer` → `div.relative` | `LexicalChatInput.tsx:1851-1855` |
| inline 布局下 | 外层附加 `min-w-1/2 flex-1 py-1 [&_[contenteditable]]:min-h-5` | `ChatPromptEditor.tsx:359` |

**placeholder 文案与状态分流**（`packages/ui/src/lib/chatPlaceholder.ts:9-23`，调用点 `ConversationComposer.tsx:2131-2143`）：

| 状态 | i18n id | en-US | zh-CN |
| --- | --- | --- | --- |
| 无历史、非处理态、桌面 | `chat.placeholder.newTask` | `Ask ZCode anything, @ to add context, / for commands or capabilities` | `向 ZCode 提问，使用 @ 添加上下文，使用 / 选择命令或能力` |
| 无历史、非处理态、手机远控 / inline | `chat.placeholder.newTaskMobile` | `Ask ZCode anything…` | `向 ZCode 提问…` |
| 有历史、非处理态 | `chat.placeholder.followUpAsk` | `Ask for follow-up changes` | `提出后续修改要求` |
| 处理态（pending/inputPending/canStop） | `chat.placeholder.followUpQueue` | `Keep typing to queue follow-up changes` | `继续输入以排队后续修改` |
| inline 且运行中 | `chat.history.workingFor` | `Working for {duration}` | — |
| 远端不可用 | `remote.conversation.sendUnavailable` | `Device disconnected. Sending is unavailable.` | — |
| 已有 sessionId 但快照未到 | `""`（空，不显示新任务提示） | — | — |

优先级：`处理态 > 无历史 > 有历史`；`submitting/creating/restoring/streaming` 都算处理态（`docs/ui/chat-composer-placeholder.md:11-16`）。

> **规格与源码冲突**：`docs/ui/chat-composer-placeholder.md:5` 写的 newTask 文案是 `…@ for files, folders, or whiteboards, / for commands or agents, $ for skills, # for related conversations`，当前源码已是短版（见上表）。**以源码为准**。

**mention 内联 chip**（编辑器内的 @/#/$ 标签）：

- 基础类：`inline-flex cursor-default items-center gap-1 align-top text-ui-base leading-5 font-medium`（`mentions/mentionChip.ts:3-6`）。
- 颜色按 category：skills→`text-skill-node-foreground`、subagents→`text-subagent-node-foreground`、commands→`text-command-node-foreground capitalize`、sessions→`text-session-node-foreground`、plugins→`text-plugin-node-foreground`、files/whiteboards/elements→`text-file-node-foreground`（`mentionChip.ts:8-30`）。
- 图标是 CSS 装饰，不产生文本节点；DOM 文本必须等于 `__text`（`docs/ui/mention-node-tokens.md:18-23`、`docs/ui/mention-editor-selection.md:11-16`）。

### 5.3 附件条 / 引用 chip 行（topContent）

- 容器：`flex max-w-full flex-col gap-2`（`ConversationComposer.tsx:2251`）。
- 编辑态时先渲染 `ComposerEditBar`，再渲染附件行，两者 `gap-2`（`ConversationComposer.tsx:2613-2620`）。
- 附件行：`Attachments variant="inline"` + `flex max-w-full flex-wrap gap-2`（`ConversationComposer.tsx:2252-2257`）。
- 排序：图片/视频（媒体组）在前，普通文件在后；组内保持添加顺序（`ConversationComposer.tsx:2201-2209`）。
- 媒体：48×48 `rounded-lg`，中央圆形进度环 + 百分比，完成后 `showComplete`（`chat-file-attachments.md:109`）。文件：h-12 chip，36px 图标块，标题 `max-w-48`，状态文案 `max-w-28 truncate text-ui-sm`，删除按钮 14px 在右上（`ConversationComposer.tsx:2309-2310,2441-2502`）。
- 长文本粘贴 ≥ **5120 UTF-16 code units** 时转为 `clipboard-text` 附件（chip 文案「粘贴文本 · 128 行」，图标 `ClipboardPenLine`），不再进正文（`docs/ui/chat-long-paste-text-attachment.md:9-16,34-47`）。
- 元素引用 chip：`ContextAttachmentPill` / `ConversationSelectionReferenceChip` / `WebElementContextAttachmentChip` / `PptxElementReferenceChip` / `CodeCommentAttachmentChip`（`packages/ui/src/v4/composer/`）。
- 隐藏的元素截图附件不进 DOM，只在根节点留下 `data-composer-element-screenshots`（`ConversationComposer.tsx:2226-2234,2969`）。

### 5.4 工具栏左侧

顺序固定（`ChatPromptEditor.tsx:458-466` + `ConversationComposer.tsx:2808-2860`）：

| # | 项 | 尺寸/样式 | 源码 |
| --- | --- | --- | --- |
| 1 | `+` 动作菜单 | `icon-md` 28px，`rounded-lg`，`PlusIcon 16px` | `ChatPromptActionMenu.tsx:248-262` |
| 2 | 模式选择（Agent / Ask / Plan 权限 + Plan 勾选） | `Button size=sm` 但覆写 `h-7 gap-1 rounded-lg px-2 text-ui-base`；图标 16px；文字 `RollingToolbarLabel`；`ChevronDownIcon 14px` | `V4ComposerModeControls.tsx:128-146` |
| 3 | Plan marker（仅 planEnabled） | 前面 1px×12 divider `bg-border`；按钮同 h-7，图标在 hover 时 `LightbulbIcon`→`XIcon` | `V4ComposerModeControls.tsx:206-232` |
| 4 | Workspace Hook / MCP 等待指示 | 组件自绘 | `ConversationComposer.tsx:2821-2843` |
| 5 | CUA 常驻入口 | 组件自绘，内部判定平台/远程可见性 | `ConversationComposer.tsx:2846-2852` |
| 6 | Background works 入口 | 组件自绘 | `ConversationComposer.tsx:2853-2858` |

模式按钮颜色语义：高权限值（`bypassPermissions`/`full-access`/`agent-full-access`/`yolo`）→ `text-warning` + `ShieldAlertIcon`；`default`/`build`→`HandIcon`；`plan`→`NotepadText`；`auto|acceptEdits|agent|autoEdit|dontAsk|edit|guarded`→`ShieldCheckIcon`；`guarded` 额外 `text-icon-blue`（`chat-input-toolbar/display.tsx:260-283,369-379`）。

### 5.5 工具栏右侧（`submitControl`）

`div.flex min-w-0 items-center gap-1`（`ConversationComposer.tsx:2652`），内容：

| # | 项 | 尺寸/样式 | 源码 |
| --- | --- | --- | --- |
| 1 | 插件扩展槽 `composer.status` | 插件自绘，紧挨 context 圆点左侧 | `ConversationComposer.tsx:2665-2669` |
| 2 | 上下文用量圆点 | `icon-md` 28px ghost，图标 16px；默认 `text-foreground-subtle`；有重置机会时 `text-success`，最后 3 分钟 `bg-warning/10 text-warning` | `contextUsage.tsx:966-993` |
| 3 | 模型选择 trigger | `w-fit justify-between gap-1 rounded-lg pl-2 pr-1.5 text-ui-base whitespace-nowrap`；打开时锁宽 `w-(--composer-model-open-width)`，最小 128px；文案在 `@sm/composer` 以下隐藏；压缩到最后一档变成 28px `Package` 图标 | `ModelConfigSelect.tsx:600-632`、`V4ComposerToolbar.tsx:1384-1391` |
| 4 | Highspeed 指示/倒计时 | `h-7 w-[82px]`（窄容器 `w-7`） | `V4ComposerToolbar.tsx:156-168` |
| 5 | 思考等级 | `SelectTrigger size=default` 覆写 `gap-1 rounded-lg px-1.5 py-1.5 text-ui-base`；`BrainIcon 16px` + 4px 竖向进度条（`w-1`，`bg-current/10`，填充 `bg-success`，`duration-300 [cubic-bezier(0.34,1.56,0.64,1)]`）+ 文案 + `ChevronDownIcon 14px` | `ThoughtLevelCycleControl.tsx:196-232,277-302` |
| 6 | 语音输入 | 空闲为 `icon-md rounded-full` 麦克风；录音为浅蓝胶囊（见 7.4） | `VoiceInputControls.tsx:176-236` |
| 7 | 停止 **或** 发送 | 二者互斥：`showStopControl ? Stop : Send` | `ConversationComposer.tsx:2712-2747` |

发送/停止细节：

- Stop：`variant=secondary`，`icon-md` + `rounded-full`，`SquareIcon size-4 fill-current`，tooltip `chat.stop` + 快捷键 `Esc`（`ConversationComposer.tsx:2713-2726`）。
- Send：`type=submit`，`icon-md` + `rounded-full bg-brand text-foreground-inverse hover:bg-brand/80`，`ArrowUpIcon size-4`；`pending` 时换 `Spinner size-4`；tooltip 文案 = `chat.send`（idle）或 `chat.queue.enqueue`（队列入队），快捷键仅 `enterSubmits` 时显示 `Enter`（`ConversationComposer.tsx:2728-2746`、`ChatPromptEditor.tsx:489-503`）。
- `submitLabel` 还会被 follow-up modifier（Cmd/Ctrl 反向投递）替换（`ConversationComposer.tsx:2147-2157`）。

**工具栏自适应压缩**（`prompt-editor/useComposerToolbarFit.ts:36-59`）：按 `data-composer-collapse-priority` 依次收起 `extension` → `0`(CUA) → `1`(mode 变正方形) → `2`(Plan 变正方形) → `3`(think 文字+绿条) → 隐藏 provider 前缀 → think 变正方形 → 模型变 28px 图标。每档够用即停，放宽时逆序恢复；实现过程用不可见克隆副本测量，避免真实按钮抖动（`:82-110`）。

### 5.6 发送 / 停止 / 排队按钮的判定

| 条件 | 结果 |
| --- | --- |
| `showStopControl`（可停止） | 显示 Stop 圆钮 |
| 否则 | 显示 Send 圆钮 |
| `mode === "enqueue"` | tooltip 用 `chat.queue.enqueue` |
| `submitDisabled` / `!canSend` | Send 禁用 |
| 空正文但 `hasAttachments`/`hasCodeCommentContexts`/`hasWebElementContexts`/`hasPptxElementReferences`/`hasConversationSelectionReferences`/`hasPluginUiContexts` | 仍允许发送（`allowSubmitWhenEmpty`） |
| held queue 下发送 | 弹确认 Dialog（见 7.7） |

源码：`ChatPromptEditor.tsx:3017-3032`、`ConversationComposer.tsx:2734-2746`。

---

## 6. 弹层

所有 `@` `/` `$` `+` 面板共用一个 portal 容器：`ChatPromptEditor` 里的 `<div className="absolute inset-x-0 bottom-full z-20">`（`ChatPromptEditor.tsx:412-417`）。因此面板**底边紧贴输入卡顶边、宽度等于输入卡宽度**。

### 6.1 MentionPanel 通用外壳（@ / # / $ / ¥ / + / / 共用）

| 项 | 值 | 源码 |
| --- | --- | --- |
| 外壳 | `mb-1 overflow-hidden rounded-2xl border border-border bg-menu shadow-xs` | `MentionPanel.tsx:283-288` |
| 与输入卡间距 | `mb-1` = 4px | 同上 |
| 滚动区 | `max-h-56`(224px) `overflow-y-auto px-1 py-0.75`；`[overflow-anchor:none]` | `MentionPanel.tsx:290-297` |
| 滚动遮罩 | 上下渐隐 mask，仅对应方向仍可滚动时显示 | `MentionPanel.tsx:191-214`、`docs/ui/mention-panel-layout.md:92` |
| 选项行 | 可见 `h-8`(32px)，虚拟行高 **34px**，`px-3 gap-3 rounded-xl` | `MentionPanel.tsx:78,446-469` |
| 分组标题 | 可见 `h-8`(32px)，虚拟高 34px，`px-3 text-ui-base font-semibold uppercase tracking-wide text-foreground-subtle` | `MentionPanel.tsx:81-86,355-365` |
| 选项文字 | 主标题 `text-ui-base font-medium text-foreground`；描述 `text-ui-xs text-foreground-subtlest` | `MentionPanel.tsx:483-495` |
| 状态行（空/错误/notice） | 40px；错误 `bg-destructive text-destructive-foreground rounded-xl px-5 py-2` | `MentionPanel.tsx:79,391-427` |
| 加载骨架 | 4 行 × 34px，每行 `h-8 gap-3 px-3`，`motion-safe:animate-pulse` | `MentionPanel.tsx:80,368-388` |
| 空查询底部说明 | `flex items-center gap-2 px-4 py-3 text-ui-base text-foreground-subtle` + `Info size-4` | `MentionPanel.tsx:345-350` |
| 选中/悬停 | 选中 `bg-selected`；悬停 `bg-hover`；禁选 `opacity-50 cursor-not-allowed` | `MentionPanel.tsx:460-469` |
| 选项布局 | 主行左对齐、描述换到第二行（`mt-1 block`），整体仍固定 32px 可见高度 | `MentionPanel.tsx:483-495` |

**键盘**：`↑/↓` 跨分组循环并跳过禁选项；`Enter`/`Tab` 选择；`Esc` 只关面板不改写输入；`+` 菜单额外支持 `Space` 选择（`MentionPlugin.tsx:660-735`、`ChatPromptActionMenu.tsx:285-302`、`docs/ui/mention-panel-layout.md:93-94`）。

**分组顺序**：`@` = Plugins → 文件 → 对话 →（保留）Whiteboards；`/` = 命令 → Skills → Agents；`$` = Skills（`docs/ui/mention-panel-layout.md:12-16`）。面板标题/说明 id：`chat.mention.title`、`chat.mention.searchHint`（`Type to search plugins, files, or conversations`）、`chat.mention.emptyResults`；`/` 用 `chat.slash.title`、`chat.slash.searchHint`（`Type to search commands, skills, or agents`）、分组 `chat.slash.commands.title` / `chat.slash.skills.title` / `chat.slash.subagents.title`（`i18n/locales/en-US.ts:7684-7718`）。

### 6.2 `+` 动作菜单（ChatPromptActionMenu）

- 浮层：`PopoverContent align="start" side="top" sideOffset={0}`，`w-(--radix-popover-trigger-width) max-w-[calc(100vw-1rem)] gap-0 border-0 bg-transparent p-0 shadow-none`（`ChatPromptActionMenu.tsx:266-273`）→ 与输入卡等宽、无自带外观，外观来自内部 MentionPanel。
- 列表高度上限：`listMaxHeight="min(24rem, max(8rem, calc(var(--radix-popover-content-available-height, 32rem) - 6rem)))"`（`:307`）。其余 `@`/`/` 面板仍用 `max-h-56`，不受影响（`docs/ui/chat-composer-action-menu.md:28`）。
- 分区：`添加`（附件 → 目标 → 工作流）→ `插件` → `文件` → `会话`；无候选项的分类隐藏，插件保留空态（`:126-194`）。
- 底部说明行：`flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 text-ui-sm text-foreground-subtle`，三组 `@`/`/`/`$` 各为 `code.size-5(20px) rounded bg-tooltip-tag font-mono` + 文案，最后是 `Info size-4` + `chat.composer.contextSearchHint`（`:308-329`）。
- 文本 id：`chat.composer.addSection`=`Add`/`添加`、`chat.composer.addWorkflow`=`Workflow`/`工作流`、`chat.composer.attachment`=`Attachments`/`附件`、`chat.composer.contextShortcut`/`capabilityShortcut`/`skillShortcut`、`chat.composer.contextSearchHint`。
- 打开时快照草稿是否为空，决定「目标 / 工作流」是否出现（`:221-244`）；选择后恢复保存的 Lexical 选区再插入（`:196-216`）。

### 6.3 模型菜单（ModelConfigSelect）

| 项 | 值 | 源码 |
| --- | --- | --- |
| 容器宽度（composer） | `w-72`(288px)，`overflow-y-hidden`，仅 Models 列表收缩 | `ModelConfigSelect.tsx:678-685` |
| 容器宽度（非合并、单 provider） | `w-48`(192px) `max-h-72`(288px) `overflow-y-auto`；provider 级 `w-max min-w-48 max-w-[calc(100vw-2rem)]` | `ModelConfigSelect.tsx:682-684` |
| 展开方向 | `side="top"`（默认），`align` 由调用方给 `center` | `ModelConfigSelect.tsx:239-240`、`V4ComposerToolbar.tsx:1353` |
| 碰撞内边距 | `collisionPadding={12}`（composer 模式） | `ModelConfigSelect.tsx:686` |
| 行高 | 菜单项 `min-h-8`(32px) `gap-2 px-2 text-ui-base`；分组标题 `min-h-8 px-2 py-1` | `ModelConfigSelect.tsx:395-408,745-758` |
| 底部「管理模型」 | sticky 底部 `bg-menu`，`min-h-8 gap-2 px-2` | `ModelConfigSelect.tsx:802-816` |
| trigger | `w-fit justify-between gap-1 rounded-lg pl-2 pr-1.5`；图标 16px；箭头 `ChevronDownIcon 14px` | `ModelConfigSelect.tsx:623-641` |
| 视觉/Vision 徽标 | 细边框 + 弱表面圆形 pill，`text-ui-xs` | `docs/ui/chat-model-select-menu.md:18` |
| 搜索 | `Ctrl+M` 只打开菜单，不循环模型 | `toolbarShortcuts.ts:1-13` |

### 6.4 模式菜单（V4ComposerModeSwitch，DropdownMenu）

- `DropdownMenuContent side="top" sideOffset={4} className="w-64"`（`V4ComposerModeControls.tsx:149-152`）→ 256px 宽。
- 首项：`DropdownMenuCheckboxItem`（Plan 勾选），`min-h-13`(52px) `items-start gap-3 py-2`，`LightbulbIcon 18px` + 标题 + 描述 `text-ui-sm text-foreground-subtle`（`:161-176`）。
- 分隔线后：`DropdownMenuRadioGroup`，每项 `min-h-13 items-start gap-3 py-2`，模式图标 `size-4.5`(18px)，标题 + 描述（`:178-203`）。
- 关闭后焦点回到 `[data-testid=TID_V4_COMPOSER_INPUT]`（非触控、无待确认弹窗时）（`:153-159`）。
- 关闭模型/模式/思考任一菜单都会恢复输入框焦点，但**触屏设备不强制恢复**，避免拉起键盘（`lib/pickerFocus.ts`、`display.tsx:473-497`）。

### 6.5 思考等级菜单（ThoughtLevelCycleControl）

- `SelectContent position="popper" side="top" align="start" sideOffset={4} collisionPadding={8}`（`ThoughtLevelCycleControl.tsx:304-309`），宽度未写死（跟随内容）。
- 选项 `SelectItem` 默认行高，文案首字母大写（`first-letter:uppercase`）（`:328-357`）。
- 单档模型（`isFixedThoughtLevel`）退化为只读 `span h-7`，不显示箭头（`:234-253`）。
- `Ctrl+T` 跳过菜单直接循环下一档（`docs/ui/chat-thought-level-control.md:19`）。

### 6.6 上下文用量浮层（ChatContextUsage）

- 触发器：`icon-md` 28px ghost 圆点；`ContextContent side="top" sideOffset={2}`（`contextUsage.tsx:995-999`）。
- 面板宽度固定 `!w-80`(320px)，不因 MCP 额度扩宽；`!rounded-xl`(12px) `!shadow-md`（`contextUsage.tsx:399,996`、`docs/ui/chat-input-context-coding-plan-usage.md:28`）。
- 内部：`ContextContentBody className="space-y-3"`；进度条 `h-2`（上下文）/ `h-1.5`（Coding Plan 额度）；百分比 `font-mono text-ui-sm tabular-nums`（`contextUsage.tsx:1000-1069`）。
- 只有主轮 cache hit rate ≥ 78% 才显示该行（`docs/ui/chat-input-context.md:20`）。

### 6.7 其他弹层

| 弹层 | 尺寸/定位 | 源码 |
| --- | --- | --- |
| 语音权限引导 Popover | `w-80`(320px) `gap-3` | `voice-input/ui/VoiceInputControls.tsx:98` |
| 队列发送确认 Dialog | `max-w-xl gap-6 p-6 sm:p-8`；按钮 `size=lg min-w-32 rounded-full` | `ConversationComposer.tsx:3106-3158` |
| 图片预览 / PDF 预览 | `ImagePreviewDialog` / `ChatMediaAttachmentPreviewDialog` | `ConversationComposer.tsx:3079-3092` |

---

## 7. 状态与交互

### 7.1 空态

- 草稿：居中列 `max-w-2xl`，上方由时间线 `before:basis-[29dvh]` 撑出空白（`ConversationTimeline.tsx:2060`），下方可挂 `ConversationDraftSuggestedPromptsContainer`（`SessionPane.tsx:6568-6572`）。
- 空输入且只有附件也算可发送（`allowSubmitWhenEmpty`，`ChatPromptEditor.tsx:3023-3032`）。

### 7.2 聚焦

- 输入卡：`focus-within:!border-input-border-focused`（brand）+ `focus-within:bg-input-focused`（`ChatPromptEditor.tsx:424`）。
- hover：`hover:border-input-border-hover`（同上）。
- 关闭任一 picker 后焦点回 `data-testid=chat-input`（`ModelConfigSelect.tsx:689-707`）。

### 7.3 拖拽文件

两条独立路径：

| 拖拽内容 | 行为 |
| --- | --- |
| 操作系统文件（`dataTransfer.types` 含 `Files`） | 设置外部拖拽态 → 显示附件遮罩，drop 交给外层 SessionPane 统一接管 |
| 工作区文件树（`WORKSPACE_FILE_DRAG_MIME`） | 不进附件，转换为 `@` 文件 mention 插入编辑器（`ChatPromptEditor.tsx:306-336`） |

- 遮罩：`pointer-events-none absolute inset-0 z-10 flex items-center justify-center rounded-2xl bg-accent/55 backdrop-blur-sm` + pill（`ChatPromptEditor.tsx:431-438`）。
- 文案：工作区文件 `chat.composer.workspaceFileDragHint`=`Drop to mention this file or folder`；系统文件 `chat.attachments.dragHint`=`Drop to add attachments`（`ChatPromptEditor.tsx:347-355`、`i18n/locales/en-US.ts:6337-6338`）。
- `dragleave` 必须在离开整个输入卡时才清除（判断 `relatedTarget` 是否仍在内部）（`ChatPromptEditor.tsx:293-304`）。

### 7.4 语音输入 pill

- 外层 `flex shrink-0 items-center rounded-full transition-colors duration-200`（`VoiceInputControls.tsx:184-188`）。
- 录音中底色 `bg-voice-input-surface`（`#e0f2fe`），波形色 `--color-voice-input-wave`（`#0284c7`）（`styles.css:206-209`）。
- 展开动画：`grid` 列 `0fr → 1fr` + opacity，200ms ease-out，`motion-reduce` 关闭（`:190-205`）。
- 波形：容器 `flex h-3.5 items-center gap-1 pr-1 pl-3`，单条 `w-0.75 rounded-full`，高度随音量（`:72-78`）。
- 按钮 `icon-md rounded-full`：idle=`MicIcon 16px`，recording=`size-2.5 rounded-[3px] bg-voice-input-wave`，finishing=`Spinner 16px`（`:206-231`）。
- `onMouseDown preventDefault`，按下不抢输入框焦点（`:218`）。

### 7.5 长文本粘贴

- 纯文本 ≥ 5120 UTF-16 code units → 写宿主临时目录并生成 `text/plain` 文件附件，**不插入正文**；宿主写盘失败则拦截并显示附件错误（`docs/ui/chat-long-paste-text-attachment.md:9-16`）。
- Excel 复制场景优先走文本（存在制表符/Excel HTML 标记时不得把合成 PNG 当图片）（`docs/ui/chat-file-attachments.md:119-122`）。
- Mistake 防护：剪贴板含文件时文件优先（同上 `:13`）。

### 7.6 草稿持久化 / 历史

- 仅当 `text.trim().length > 0` 才写草稿；删空删除记录；附件不跨重启持久化（`docs/ui/composer-text-draft-persistence.md:7-11,80`）。
- 历史：`localStorage` 按工作区存，最多 30 条；仅过滤**连续**重复（`trim()` 比较），`↑/↓` 仅在空输入或已在历史浏览态时接管（`docs/ui/composer-prompt-history.md:7-30,44-57`）。
- 输入框 `Ctrl+A` / 选区 / 复制剪切遵循 mention 原子语义（`docs/ui/mention-editor-selection.md:18-25`）。
- `、` 在全文首位手输时替换为 `/`；粘贴/预填不替换（`docs/ui/slash-command-leading-dunhao-alias.md:9-19`）。

### 7.7 运行中发送（队列）

- 运行中不锁输入，只改 placeholder（`docs/ui/chat-composer-placeholder.md:15`）。
- 普通 `sendText` 由 CLI admission 决定 `startNow | enqueue | guide`；UI 不改本地数组（`docs/ui/chat-message-queue.md:5-17`）。
- 队列面板贴在输入卡上方，`rounded-t-2xl` + `-mb-7 pb-7` 让底边塞进输入卡圆角下（`ConversationQueuePanel.tsx:444-447`）。
- held queue 下发送弹确认 Dialog：`chat.queue.sendConfirm.title/description`，按钮「清空队列发送」`destructive` 与「保留队列发送」（`ConversationComposer.tsx:3093-3161`）。
- 队列项编辑复用本 composer（`composer-edit-mode/`），编辑期间该行原位冻结（`docs/ui/composer-edit-mode.md:31-47`）。

### 7.8 只读 / 禁用 / 阻塞

| 状态 | 表现 | 源码 |
| --- | --- | --- |
| 只读 pane（subagent 观察视图） | 不渲染 composer | `SessionPane.tsx:6280` |
| 权限/问答阻塞交互 | composer 仍挂载，`aria-hidden` + `display:none`（保留草稿与编辑器内部状态） | `ConversationComposer.tsx:2896-2900,2883-2886` |
| runtime 阻塞 / 连接中 / 草稿重建 / 配额阻止提交 | `disabled` 传给 ChatPromptEditor → 编辑器只读、发送禁用、`+` 禁用 | `SessionPane.tsx:6328-6333`、`ChatPromptEditor.tsx:3015` |
| 远端不可用 | placeholder 改 `remote.conversation.sendUnavailable`，右侧显示同样文案 | `ConversationComposer.tsx:3010-3014,2653-2660` |
| 附件未 ready | 发送按钮禁用，submit 再次校验 | `docs/ui/chat-file-attachments.md:24` |
| 选区超限 | 输入卡上方 `mb-2` warning 条 | `ConversationComposer.tsx:2994-3003` |

### 7.9 快捷键

| 快捷键 | 行为 | 源码 |
| --- | --- | --- |
| `Enter` | 发送（桌面）；手机远控改为换行 | `lib/mobileTextInput.ts:71-87`、`ConversationComposer.tsx:781-784` |
| `Shift+Enter`（手机远控等价 Enter） | 换行 | 同上 |
| `Cmd/Ctrl+Enter`（`modifiedEnter`） | 反向投递（运行中「引导/入队」切换），tooltip 随之变化 | `ConversationComposer.tsx:1395-1401,2147-2157` |
| `Esc` | 运行中停止当前轮；行内编辑态取消 | `ChatPromptEditor.tsx:242-262` |
| `Ctrl+M` | 打开模型菜单 | `toolbarShortcuts.ts:1-13` |
| `Ctrl+Shift+M` | 循环下一个模式 | 同上 |
| `Ctrl+T` | 循环下一个思考等级 | 同上 |
| `↑/↓` | 空输入时浏览历史 | `docs/ui/composer-prompt-history.md:28,53-57` |

---

## 8. 平台 / 移动端差异

| 差异点 | 桌面 | 手机 Web 远控 | 源码 |
| --- | --- | --- | --- |
| 视口判定 | `(max-width: 767px) and (hover:none) and (pointer:coarse)` 判定手机输入视口 | 同左 | `lib/mobileTextInput.ts:3` |
| 编辑器字号 | `text-ui-base leading-5`（14/20） | `text-mobile-input-safe leading-6`（16/24），防 iOS 聚焦缩放 | `lib/mobileTextInput.ts:99-108` |
| placeholder | 完整长文案 | `chat.placeholder.newTaskMobile` + `line-clamp-2` | `ConversationComposer.tsx:793,2141` |
| Enter 行为 | 发送 | 换行，按钮发送 | `ConversationComposer.tsx:781-784` |
| 关闭菜单后聚焦 | 强制回输入框 | 不强制（避免拉起键盘） | `lib/pickerFocus.ts`、`display.tsx:482-497` |
| 分支 chip | 图标 + 分支名 + 箭头 | 仅 `size-8` 图标 | `GitBranchSwitcher.tsx:189-215` |
| 附件选择器 | 系统文件选择 / 拖拽 | 无系统拖拽入口，仅复用渲染层 drop 路由 | `docs/ui/chat-file-attachments.md:116` |
| 长粘贴转附件 | 写宿主临时目录 | 需经 shared-host 代理写桌面宿主临时目录 | `docs/ui/chat-long-paste-text-attachment.md:32` |
| 布局模式 | `stacked` | `stacked`（浮窗为 `inline`） | `SessionPane.tsx:6319` |
| safe-area inset | 未确认（源码未见到 `env(safe-area-inset-*)` 用于 composer） | 未确认 | — |

`inline` 布局（完整视图浮窗）不是平台差异而是形态差异：`flex-row flex-wrap items-end gap-2 p-2`，`+` 移到输入区左侧，编辑器 `min-w-1/2 py-1`，工具栏 `shrink-0 gap-1.5`（`ChatPromptEditor.tsx:425,445,447-450,454-457`）。

---

## 9. mygo 复刻建议

现状（`apps/zcode-go/internal/ui/chat.go:228-245`）：

```go
ui.Row(c).Padding(14, 24).BorderWidth(1, 0, 0, 0).BorderColor(components.ColorBorder).
    AlignItems(ui.Center).Gap(10).Children(func() {
        in := ui.TextInput(c, &app.Input).
            Placeholder("Ask CoFellow anything (Shift+Enter for newline)...").Grow(1).AutoFocus()
        if app.IsStreaming { /* Stop 按钮 */ } else {
            canSend := strings.TrimSpace(app.Input) != ""
            sendBtn := ui.PrimaryButton(c, "Send").Disabled(!canSend)
            ...
        }
    })
```

与目标差距（按优先级）：

| # | 差距 | 现状证据 | 目标 |
| --- | --- | --- | --- |
| 1 | 输入控件是单行 | `chat.go:230` 用 `ui.TextInput`，却提示 `Shift+Enter for newline` | 改 `ui.TextArea(c, &app.Input).Multiline(true)`（`mygo/ui/api_gen.go:2737`、`Element.Multiline` `:6505`） |
| 2 | 无输入卡容器 | 只有 `Padding(14,24)` + 上边框的裸 Row | 新建 `Column`：`Padding(12)` + `Radius(16)` + `BorderWidth(0.5)` + `Background(ColorInput)` + `Gap(12)`；高度 `MinHeight(40)`、`MaxHeight(160)` 给编辑器 |
| 3 | 无列宽与居中 | `List` 直接 `Grow(1)`，输入栏满宽 | 外层 `Spacer` + `Column.MaxWidth(672)` + `Spacer`（草稿）；会话态 `MaxWidth(896/1152)` |
| 4 | 无外壳 `+` / 模式 / 模型 / 思考 / 上下文 | 右侧只有 Send/Stop | 工具栏 `Row`：左 `PressedButton`（`+`，28px，`Radius(8)`）＋模式按钮；右侧 `Spacer` 后接上下文、模型、思考、发送（28px 圆形） |
| 5 | 无面板体系 | 无 @ / / $ 面板 | `ui.PopoverBase(c, composerEl, &open, func(panel ui.Element){ panel.AttachTo(composerEl, ui.AnchorEnd, ui.AnchorStart) ... })`，见 `api_gen.go:1963-1984`、`Element.AttachTo` `:3773`；列表用 `ui.List` 或固定行 `Row` 32px 高 + `MaxHeight(224)` |
| 6 | 无键盘分流 | `Submitted()` 仅对单行 TextInput 有效（`api_gen.go:2094` 注释） | 用 `Element.OnTextKey(func(k ui.TextKey) bool)`（`:6683`）：`k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0` → 发送并返回 true；否则返回 false 交给 TextArea 换行 |
| 7 | 无附件 / 队列 / 语音 / 草稿持久化 | `ChatApp` 只有 `Input string` 与 `Messages` | 先做正文 + 工具栏；附件条用 `Row` + 48px 方块（`Width/Height(48)` + `Radius(8)`）；队列表放在输入卡上方、`Radius` 只取上两角需自行封装或接受全圆角 |
| 8 | 无 placeholder 状态机 | 固定一句话 | 移植 `resolveChatPlaceholderKey`（`lib/chatPlaceholder.ts:9-23`）：处理态 > 无历史 > 有历史，四档文案 |
| 9 | 无聚焦态 | 无 `focus-within` 等价 | mygo 未见 `:focus-within` 语义 API（未确认），可在 `TextArea` 的 `OnTextKey`/焦点回调里切换 shell 边框色；若无焦点事件则先用恒定边框 |
| 10 | 无压缩档位 | — | mygo 无对应测量 API（未确认），建议先用固定顺序 + 固定宽度，超窄时隐藏标签只留图标（用容器宽度状态位手写） |

最小可落地的 mygo 结构（概念）：

```go
// 草稿态
ui.Row(c).Grow(1).Children(func() {
    ui.Spacer(c)
    ui.Column(c).MaxWidth(672).Gap(12).Padding(12).Radius(16).
        BorderWidth(0.5).BorderColor(components.ColorInputBorder).
        Background(components.ColorInput).Children(func() {
            // 1) 可选：workspace / 分支 chip 行（高 28）
            // 2) 正文
            ui.Column(c).MinHeight(40).MaxHeight(160).Grow(1).Children(func() {
                ui.TextArea(c, &app.Input).Multiline(true).
                    Placeholder(placeholderFor(app)).FontSize(14)
            })
            // 3) 工具栏
            ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
                plusButton(c, app)          // 28×28, Radius 8
                modeButton(c, app)          // 高 28
                ui.Spacer(c)
                contextDot(c, app)          // 28×28
                modelLabel(c, app)          // 高 28
                sendOrStop(c, app)          // 28×28 圆形
            })
        })
    ui.Spacer(c)
})
```

注意 mygo 无 `JustifyContent`（`api_gen.go` 中不存在），左右分布一律用 `ui.Spacer(c)`；圆形按钮用 `Width/Height` + `Radius` 自绘，不要用 `PrimaryButton`（它是有内边距的文字按钮）。

---

## 10. 相关规格索引

| 规格 | 与本文关系 |
| --- | --- |
| `docs/ui/chat-composer-placeholder.md` | placeholder 四态与首发交接（文案已被源码缩短，见 5.2 冲突说明） |
| `docs/ui/chat-composer-action-menu.md` | `+` 菜单分区、底部提示、列表高度公式 |
| `docs/ui/chat-input-context.md` | 工具栏 context 圆点与浮层内容 |
| `docs/ui/chat-input-context-coding-plan-usage.md` | context 浮层 `w-80` 与额度网格 |
| `docs/ui/mention-panel-layout.md` | @/##/$ 入口、分组顺序、面板密度 |
| `docs/ui/mention-node-tokens.md` | 编辑器内 mention chip 的语义色 token |
| `docs/ui/mention-editor-selection.md` | mention 原子选区 / Markdown 序列化 |
| `docs/ui/chat-model-select-menu.md` | 模型菜单形态与 trigger 压缩 |
| `docs/ui/chat-thought-level-control.md` | 思考等级档位、`Ctrl+T`、窄屏收起规则 |
| `docs/ui/chat-message-queue.md` | 队列权威与操作 |
| `docs/ui/composer-edit-mode.md` | 队列项/已发送消息的底部编辑态 |
| `docs/ui/chat-file-attachments.md` | 附件状态机、传输路由、drop 归属 |
| `docs/ui/chat-long-paste-text-attachment.md` | 5120 字符阈值与 chip 展示 |
| `docs/ui/composer-prompt-history.md` | `↑/↓` 历史与去重规则 |
| `docs/ui/composer-text-draft-persistence.md` | 仅持久化有文字草稿 |
| `docs/ui/slash-command-skill-suggestions.md` | `/` 面板含 Skills/Agents |
| `docs/ui/slash-command-leading-dunhao-alias.md` | 首位 `、` → `/` |
| `docs/ui/quickpick-command-palette.md` | 全局 quickpick（composer 内仅触发字符，不落在输入卡） |
| `apps/zcode-go/docs/ui-reference/00-design-tokens.md` | 颜色/字号/圆角 token 基线 |

---

## 11. 未确认项

1. **手机 safe-area inset**：未在 composer / dock 源码找到 `env(safe-area-inset-*)`；手机 Web 底部是否有额外留白未确认。
2. **`text-ui-base/relaxed` 的实际 line-height**：`project-sidebar/ProjectComposerMenu.tsx:338`、`GitBranchSwitcher.tsx:190` 使用该写法，`styles.css` 未覆写 `relaxed`，按 Tailwind v4 默认 `1.625` 推算为 22.75px，未在源码中显式确认。
3. **模型菜单 `align="center"` 与 `w-72` 组合下的实际左右溢出**：Radix 碰撞处理后的最终位置未在代码中固定，只能确认调用参数（`V4ComposerToolbar.tsx:1353`、`ModelConfigSelect.tsx:686-688`）。
4. **`@`/`/` 面板在 windows/macOS 上的最大可视高度**：面板只有 `max-h-56`，未按视口高度再做收缩（`+` 菜单例外，见 6.2）；当输入卡高于视口一半时是否被裁切未确认。
5. **mention 面板滚动遮罩的遮罩渐隐像素值**：由 `getVerticalScrollMaskStyle` 生成（`mentions/components/scrollMask.ts`），本次未展开该文件，渐隐尺寸未确认。
6. **Composer 在手机远控是否存在底部固定 padding/遮罩**：只确认时间线 `pb-4`（`ConversationTimeline.tsx:1976`），手机是否有独立覆盖未确认。
7. **mygo 的 `:focus-within` 等价能力**：`mygo/ui/api_gen.go` 未检索到焦点样式 API，是否存在焦点事件回调未确认，影响 5.2 的聚焦态复刻方案。
8. **工具栏压缩在 mygo 的可测宽度**：mygo 未见与 `ResizeObserver` 等价的布局测量 API，第 5.4 节的七档压缩只能用固定宽度或手写状态降级。
