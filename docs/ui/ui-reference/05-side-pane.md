# 右侧面板（Side Pane）

> 入口：`WorkspaceHeader` 右侧面板按钮（`PanelRightOpen/Close`，默认快捷键 `CmdOrCtrl+Alt+b`）、内部各工具卡/文件链接、`+` 新标签页、标签总览、`Cmd/Ctrl+W` 关闭当前 tab、`CmdOrCtrl+Shift+f` 进入完整视图
> 平台：桌面 Electron 为主；桌面 Web 复用同一 DOM（`supportsEmbeddedBrowser=false` 时不提供 Browser 入口）；手机远控 `/remote` 走 `mobileOverlay` 抽屉
> 复刻优先级：**P0**（外壳 + tab 条 + Code/Diff/Markdown 预览 + Review + Terminal），其余 P1

本文只写当前源码可证实的布局与交互。规格与源码冲突处在对应小节标注「源码为准」。

---

## 1. 职责、打开方式、与主区的关系

### 1.1 职责

- 承载「同一份工作区/会话上下文里的次级视图」：文件与 diff 预览、终端、内嵌浏览器、Git Review、子代理会话、计划详情、工作流详情/产物、模型轨迹、Treemap、白板、开发者工具、后台 Bash 输出、插件面板。
- 只做展示/局部交互，不拥有 Agent runtime、session、队列等业务事实；计划详情、子代理、工作流面板都复用父会话或子会话既有投影（`docs/ui/plan-detail-side-pane.md:5-8`、`packages/ui/src/app-shell/PlanDetailSidePane.tsx:35-49`）。

### 1.2 与主区的关系（三栏）

| 关系项 | 规则 | 源码 |
| --- | --- | --- |
| 面板展开默认宽度 | `45%`（`SIDE_PANE_DEFAULT_EXPANDED_SIZE` / `SIDE_PANE_DEFAULT_EXPANDED_RATIO = 0.45`） | `packages/ui/src/app-shell/sidePaneLayout.ts:1-2`、`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:863` |
| 拖拽最小宽度 | `240px`（`minSize`），`maxSize: "100%"`，`collapsedSize: "0px"` | `packages/ui/src/app-shell/animatedSidePanePanelModel.ts:79-86` |
| 面板默认尺寸 | 首次挂载 `defaultSize: "0px"`；展开时用 `panel.resize(expandedSize)` 或 `panel.expand()` | `animatedSidePanePanelModel.ts:81`、`useAnimatedResizablePanel.ts:59-66` |
| 对话列让位 | side pane 可见时对话列 `defaultSize: "52%"`；对话列 `minSize: "360px"`（手机远控 `0px`） | `WorkspaceShellLayout.tsx:2782-2791` |
| 自动折叠阈值 | 窗口 resize 稳定 300ms 后，若 **conversation 列实际宽度 < 480px**，自动收起 side pane；随后再判断左侧栏 < 360px | `WorkspaceShellLayout.tsx:153`、`938-954`；`CONVERSATION_AUTO_COLLAPSE_RESIZE_IDLE_MS = 300`（同文件 `160`） |
| 面板开关过渡 | `flex-grow` 过渡 `duration-200`，`motion-reduce:transition-none`；过渡期间用 `--side-pane-content-width` 锁内容宽度 | `packages/ui/src/app-shell/useAnimatedResizablePanel.ts:44-47,76-85,102-105` |
| 分隔手柄 | 仅展开且非完整视图时渲染；宽 `3px`，`after:left-px` | `AnimatedSidePanePanel.tsx:1524-1533` |
| 折叠态 | panel 保持挂载，`opacity-0 pointer-events-none`（截图 surface 期间保持 `opacity-100`） | `AnimatedSidePanePanel.tsx:1548-1557` |

```
┌──────────────────────── 窗口 ────────────────────────┐
│ Sidebar 264px │      conversation-column (≥360px)     │▐│ side pane 45% │
│               │  WorkspaceHeader / 会话时间线 / 输入框  │▐│ 48px tab 条    │
│   任务列表     │      Terminal（底部，可选 30%）        │▐│ 内容区         │
└──────────────────────────────────────────────────────┘
                                  ▐ = ResizableHandle 3px
```

### 1.3 展开/收起判定归属

| 状态 | 权威 | 说明 | 源码 |
| --- | --- | --- | --- |
| `isSidePaneCollapsed`（按 owner） | `taskSidePaneMemory.sidePaneCollapsedByOwner` | `ownerTaskId ?? "__draft__"`；只存内存，按 workspace LRU | `hooks/useAppPanels.ts:330-404`、`docs/ui/side-pane-full-view.md:70-90` |
| 可见 tab 集 | `getVisibleSidePaneTabs(tabs, scope)` | 当前 workspace + owner 过滤；tab 本体隐藏不销毁 | `lib/workspaceSidePane.ts:1267`、`AnimatedSidePanePanel.tsx:501-510` |
| 空集合时的启动页 | 展开动作里由 `useAppPanels` 补建 `new-tab` | 「关闭末标签必须收敛到收起态」 | `useAppPanels.ts:378-404`、`1816-1831` |
| 完整视图 | 桌面且非远控且面板打开且当前 owner 有记录 | slot 由 `fullViewSlotRef` 提供 | `AnimatedSidePanePanel.tsx:391-399`、`1141-1148` |

**源码为准的冲突**：`docs/ui/conversation-selection-side-chat.md:294-296` 描述「可见集合为空时显示启动页、不渲染空 tab shell」；当前实现要求先补建 `new-tab` tab，启动页是 `new-tab` tab 的内容（`AnimatedSidePanePanel.tsx:1383-1384`），且 `!hasVisibleTabs && !fullView` 时整个 Tabs 容器 `hidden`（`997-1001`）。复刻时按「空 → 收起；显式展开 → 建 new-tab → 渲染启动页」实现。

---

## 2. 整体线框图

桌面（面板展开，普通视图）：

```
┌───────────────────────┬──────────────────────────────────────────────────────────────────┐
│ 面板外框 rounded, border-[0.5px], shadow-xs, overflow-hidden, bg-background             │
│ ┌──────────────────────────────────────────────────────────────────────────────────┐ │
│ │ tab 条 TabsList  h-12 (48px)  border-b border-border/50  bg-transparent            │ │
│ │ ┌────┐ ┌──────────────┐ ┌──────────────┐ ┌──────────────┐        [+][⤢][◫][▣▣▣] │ │
│ │ │⌄总览│ │▓ 图标 标题 × │ │  图标 标题 ×  │ │  图标 标题 ×  │  ← 横向滚动区 →          │ │
│ │ └────┘ └──────────────┘ └──────────────┘ └──────────────┘        px-2 gap-1         │ │
│ └──────────────────────────────────────────────────────────────────────────────────┘ │
│ ┌──────────────────────────────────────────────────────────────────────────────────┐ │
│ │ 内容 slot：relative min-h-0 flex-1 isolate                                        │ │
│ │                                                                                  │ │
│ │   每个 tab 一个 TabsContent（forceMount，inactive 时 data-[state=inactive]:hidden）│ │
│ │   活动 tab z-10，非活动同层但 display:none；Browser/终端保留实例                    │ │
│ │                                                                                  │ │
│ └──────────────────────────────────────────────────────────────────────────────────┘ │
└──────────────────────────────────────────────────────────────────────────────────────┘
   ⌄总览 = ChevronsDown 标签总览弹窗       + = 新标签页        ⤢ = 完整视图   ◫ = 关闭面板
   ▣▣▣ = Windows/Linux 窗口按钮（showWindowControls）
```

手机远控（`mobileOverlay`）：不渲染 `ResizablePanel`/手柄，改为满宽容器 + `transition-opacity duration-200` 抽屉，仍是同一份 tab 条与内容（`AnimatedSidePanePanel.tsx:1500-1520`、`WorkspaceShellLayout.tsx:2639`）。

---

## 3. 尺寸与样式表

| 区域 | 尺寸/约束 | 背景/边框/圆角 | 滚动 | 源码 |
| --- | --- | --- | --- | --- |
| 面板外框 | 宽度由 PanelGroup 决定（默认 45%，最小 240px） | `bg-background`；`border-[0.5px] shadow-xs`；圆角来自 `frameClassName`（Linux/默认 `rounded-xl`=12px；Win `rounded-md`=6px；macOS Tahoe≥26 12px，否则 6px） | `overflow-hidden` | `AnimatedSidePanePanel.tsx:962-986`、`workspaceShellWindowChrome.ts:15-25,33-63` |
| 面板圆角变量 | `--workspace-panel-radius`（同上平台值，写进 shell style） | — | — | `WorkspaceShellLayout.tsx:1395`、`workspaceShellWindowChrome.ts:15-31` |
| tab 条容器 `TabsList` | 高 `48px`（`h-12`），`p-0` | `bg-transparent`，`border-b border-border/50`，`rounded-none`，无阴影 | `overflow-hidden` | `AnimatedSidePanePanel.tsx:1018-1028` |
| tab 条左侧内层 | `p-2`（8px），与 Header 对齐 | — | — | `AnimatedSidePanePanel.tsx:1029-1033` |
| tabs 滚动 viewport | `flex-1 min-w-0`，高 `h-12` | `scrollbar-hide`；溢出时左右 `16px` 渐变 mask | `overflow-x-auto` | `AnimatedSidePanePanel.tsx:1049-1063` |
| tabs 内容行 | `flex w-full gap-1 py-2.5`（间距 4px，上下 10px） | — | — | `AnimatedSidePanePanel.tsx:1067-1071` |
| 单个 tab | 基宽 `156px`（`flex-[1_1_9.75rem]`、`max-w-39`），最小 `60px`（`min-w-15`），高 `28px`（`!h-7`） | 非选中透明；`hover:bg-hover`；选中 `bg-selected` + `text-foreground` + `shadow-[0_1px_2px_-1px_rgb(0_0_0/0.08)]`；`rounded-lg`（8px）；`[corner-shape:superellipse(1.5)]` | `overflow-hidden` | `SidePaneTabTrigger.tsx:149-160` |
| tab 内容区 | `flex min-w-0 flex-1 gap-1` | 右侧 mask 淡出（`--tab-fade-offset` 1.25rem 或 0） | — | `SidePaneTabTrigger.tsx:245-266` |
| tab 图标位 | `size-4`（16px）容器，图标 `size-3.5`（14px）或 favicon | — | — | `SidePaneTabTrigger.tsx:254-256`、`276-395` |
| tab 关闭按钮 | `icon-xs`，`absolute right-1 top-1/2 -translate-y-1/2`，图标 `size-3` | ghost，`rounded-md` | — | `SidePaneTabTrigger.tsx:169-189` |
| diff 徽标 | `rounded-full border border-border bg-surface px-1 py-0 text-ui-xs leading-3` | — | — | `SidePaneTabTrigger.tsx:260-264` |
| 拖拽浮层 | `w-39 !h-7 min-w-15 max-w-39 rounded-lg bg-selected shadow-md` | — | — | `SidePaneTabTrigger.tsx:210-229` |
| 新增按钮 | `icon-md`，图标 `PlusIcon size-4`；未溢出时在 tabs 末尾，溢出后固定右侧 | ghost | — | `AnimatedSidePanePanel.tsx:734-750`、`1109`、`1125-1128` |
| 右侧按钮组 | `ml-auto flex h-full items-center gap-1 px-2` | 依序：新标签页（溢出时）、完整视图、面板开关、窗口按钮 | — | `AnimatedSidePanePanel.tsx:1125-1128`、`811-828` |
| 内容 slot | `relative min-h-0 flex-1 isolate` | — | 各面板自管 | `AnimatedSidePanePanel.tsx:1141-1145` |
| 每个 tab 内容 | `relative z-10 h-full min-h-0 bg-background`；非活动 `hidden` | — | 各面板自管 | `AnimatedSidePanePanel.tsx:1189-1197` |
| 标签总览弹窗 | 宽 `288px`（`w-72`），列表 `max-h-80`（320px），搜索框 `h-8` | `bg-menu`，`p-0` | 列表内部滚动 | `SidePaneTabOverview.tsx:155-168` |
| 启动页（new-tab） | 外层 `px-7 py-6`（28/24px），内层 `max-w-3xl`（768px），`gap-6`；列表单列，容器 ≥`36rem` 双列，列间距 `32px` | `bg-background` | 外层纵向滚动 | `AnimatedSidePanePanel.tsx:830-899` |
| 启动页标题 | `text-ui-xl`（18px）`font-semibold`，`pl-2` | — | — | `AnimatedSidePanePanel.tsx:834-836` |
| 启动页条目 | 行 `rounded-xl px-2 py-2.5`，图标块 `size-12`（48px）`rounded-xl bg-surface`，名称 `text-ui-base font-semibold`，说明 `text-ui-sm`，尾部胶囊 | `hover:bg-hover`，无边框 | — | `plugin-ui/components/PluginUiLauncherItems.tsx:218-296` |
| 文本字号 | `--ui-font-size: 14px` 基准：`ui-base`=14、`ui-lg`=16、`ui-xl`=18、`ui-sm`=12、`ui-xs`=10 | — | — | `packages/ui/src/styles.css:91,186-191` |

尺寸换算：`h-12`=48、`h-7`=28、`w-39`=156、`min-w-15`=60、`w-72`=288、`px-7`=28、`gap-8`=32、`rounded-xl`=12。

---

## 4. 组件树与关键伪代码

```
WorkspaceShellLayout
├─ ResizablePanelGroup #workspace-body-layout
│  ├─ ResizablePanel id="conversation-column" (min 360px, default 52%)
│  │  └─ SidePaneFullViewConversationHost
│  │     └─ ResizablePanelGroup vertical (conversation / terminal 30%)
│  └─ AnimatedSidePanePanel  ← panelRef=sidePanePanelRef
│     └─ <div frame: w-[--side-pane-content-width] frameClassName border-[0.5px]>
│        └─ ScopedErrorBoundary scope="workspace-side-pane"
│           └─ Tabs (value=visibleActiveTabId | full-view conversation value)
│              ├─ TabsList h-12
│              │  ├─ SidePaneTabOverview  (Popover + Command)
│              │  ├─ [fullView] SidePaneFullViewConversationTab
│              │  ├─ DndContext > div[data-side-pane-tabs-viewport] > div[data-side-pane-tabs-content]
│              │  │  └─ SortableContext > SortableSidePaneTabTrigger × n
│              │  └─ div.ml-auto: [addTabButton?] [FullViewToggle][SidePaneToggle][WindowControls]
│              └─ div[data-side-pane-content-slot]
│                 └─ tabs.map(tab => TabsContent|BrowserUseSidePaneContent|SuspendedBrowser…)
└─ （终端底部面板 AnimatedTerminalPanel，同级另一 panel）
```

关键伪代码（`AnimatedSidePanePanel.tsx:493-521, 993-1128, 1149-1190`）：

```tsx
const tabs = sidePaneState?.tabs ?? []
const visibleTabs = getVisibleSidePaneTabs(tabs, { workspaceKey, ownerTaskId: sidePaneOwnerId,
                                                    pluginUiSessionId, pluginUiWorkspaceKey })
const visibleActiveTabId = visibleTabs.some(t => t.id === activeTabId) ? activeTabId
                                                                      : (visibleTabs.at(-1)?.id ?? "")
const contentActiveTabId = fullView?.surface === "conversation" ? "" : visibleActiveTabId

<Tabs value={fullView?.surface === "conversation" ? CONV_TAB : visibleActiveTabId}
      onValueChange={v => v === CONV_TAB ? fullView.onSelectSurface("conversation")
                                         : activateSidePaneTab(v)}>
  <TabsList className="h-12 border-b border-border/50">
    {overview}{convTab}{scrollable tabs}{right cluster}
  </TabsList>
  <div data-side-pane-content-slot>
    {tabs.map(tab =>  // 注意：遍历全量 tabs，不是 visibleTabs
      isBrowser(tab) && !shouldMountBrowserTabGuest(tab) ? <SuspendedBrowser…/> :
      <TabsContent value={tab.id} forceMount className="… data-[state=inactive]:hidden">…</TabsContent>)}
  </div>
</Tabs>
```

> 两个易错点：①tab 条渲染 `visibleTabs`，内容区渲染全量 `tabs`（隐藏 tab 的终端/浏览器实例必须保活）；②`TabsTrigger` 用 `asChild` 落到 `div`，`onPointerDown` 里 `preventDefault()`，Radix 不会触发 `onValueChange`，所有激活入口必须走 `activateSidePaneTab`（`AnimatedSidePanePanel.tsx:519-524`、`SidePaneTabTrigger.tsx:104-138`）。

---

## 5. Tab 条解剖

### 5.1 结构线框

```
┌─ TabsList (h-12, p-0, border-b border-border/50) ─────────────────────────────────────────┐
│ ┌p-2┐ ┌────────────────────────── 横向滚动 viewport（flex-1）────────────────────────┐ ┌─┐│
│ │ ⌄ │ │ ┌─────────────┐4px┌─────────────┐4px┌─────────────┐                        │ │+││
│ │总 │ │ │▣ Title   × │   │▣ Title   × │   │▣ Title   × │  ← 等宽收缩到 60px →     │ │⤢││
│ │览 │ │ └─────────────┘   └─────────────┘   └─────────────┘                        │ │◫││
│ └───┘ └────────────────────────────────────────────────────────────────────────────┘ └─┘│
└───────────────────────────────────────────────────────────────────────────────────────────┘
```

### 5.2 规则表

| 规则 | 数值/行为 | 源码 |
| --- | --- | --- |
| tab 宽度策略 | 基宽 `156px`，grow/shrink 相同 → 等宽收缩，最小 `60px`；仅当 `tabCount*60 + (n-1)*4 + 4 + addBtnWidth > viewport + 1` 才横向滚动 | `SidePaneTabTrigger.tsx:48-50,149-152`、`sidePaneLayout.ts:4-29` |
| 溢出判定容差 | `SIDE_PANE_TAB_OVERFLOW_TOLERANCE_PX = 1` | `sidePaneLayout.ts:6,27` |
| 新增按钮位置 | 未溢出：tabs 末尾（`!isTabsOverflowing ? addTabButton : null`）；溢出：右侧固定区 | `AnimatedSidePanePanel.tsx:1109,1125-1128` |
| 滚动 mask | 两侧可滚才两侧渐变；只一侧可滚只显一侧；渐变宽 `16px` | `AnimatedSidePanePanel.tsx:1054-1062,634-647` |
| 激活 tab 自动滚入视野 | `scrollBy({left: overflow, behavior:"smooth"})`，按真实 DOM rect 计算 | `AnimatedSidePanePanel.tsx:691-732` |
| 关闭按钮可见性 | 选中始终显示；非选中仅 `group-hover` / `group-focus-within`（同时切 `pointer-events`）；隐藏时 `--tab-fade-offset:0`，显示时 `1.25rem` | `SidePaneTabTrigger.tsx:166-178,245-252` |
| 标题溢出 | 不用省略号，用 `mask-image` 右侧淡出；标题 `shrink-0 whitespace-nowrap`，由内容容器裁切 | `SidePaneTabTrigger.tsx:245-259` |
| 中键关闭 | `onAuxClick button===1` → `preventDefault` + `onCloseTab`；`onClick` 里也拦截 `button===1` 避免先激活 | `SidePaneTabTrigger.tsx:122-148` |
| 拖拽 | `@dnd-kit` `PointerSensor` `activationConstraint.distance: 4`；只锁水平位移（scaleX/Y=1）；`horizontalListSortingStrategy` | `AnimatedSidePanePanel.tsx:569-593`、`SidePaneTabTrigger.tsx:81-98` |
| 排序语义 | 只改 `tabs` 数组顺序，不改 `activeTabId` | `docs/ui/side-pane-tabs.md:99`、`useAppPanels.ts:1890` |
| 右键菜单 | 关闭当前 / 关闭其他（仅 1 个 tab 时禁用）/ 关闭全部；宽 `w-44`（176px） | `SidePaneTabTrigger.tsx:194-207` |
| 标题 Tooltip | 延迟 `1500ms`（`SIDE_PANE_TAB_TOOLTIP_DELAY_MS`），`skipDelayDuration=0`；拖拽中强制关闭 | `SidePaneTabTitleTooltip.tsx:5,26-33` |
| tab 图标映射 | file-manager→FolderOpen、plan-detail→NotepadText、plugin-ui→Plug、workflow-run→Workflow、workflow-directory→ListTree、actor→BotMessageSquare、workspace→Terminal、artifact→Package、selection-side-chat→MessageSquareText、subagent-directory→ListTree、browser→favicon（缺省 Globe）、browser-permissions→ShieldCheck、git→FileDiff、treemapping→Map、whiteboard→Palette、model-trajectory→Waypoints、new-tab→File、plugin-market→Puzzle、developer-tools→Bug、terminal/bash-output→SquareTerminal、diff→文件类型图标或 FileDiff | `SidePaneTabTrigger.tsx:276-395` |
| tab 标题规则 | `new-tab`→`sidePane.newTab`；`git`→`sidePane.review`；`selection-side-chat`→`"Side conversation N"`；`workflow-actor-session`→`"{name} #{ordinal}"`；其余见函数 | `SidePaneTabTrigger.tsx:500-601` |
| 标签总览 | 搜索标题/路径 hint/类型；标题命中权重 120/90/70，hint 40，类型 20；同分保持原序；相对时间每 60s 刷新 | `SidePaneTabOverview.tsx:56-131,185-258`、`sidePaneTabSearch.ts:44-67` |

### 5.3 tab 类型与归属

| tab.type | 归属 scope 字段 | 单例/多实例 | id 形态（源码） |
| --- | --- | --- | --- |
| `git` | 工作区公共 | singleton（`id:"git"`） | `workspaceSidePane.ts:712` |
| `developer-tools` | 工作区公共 | singleton | `workspaceSidePane.ts:743` |
| `treemapping` | 工作区公共 | singleton | `workspaceSidePane.ts:720` |
| `extension-view` / `extension-logs` / `plugin-market` | 工作区公共 | singleton | `workspaceSidePane.ts:1190-1194,1915` |
| `browser` | `ownerTaskId`（+ 可选 `remoteSessionId`），main 侧 owner=`"unscoped"` 表示草稿 | 多实例 | `workspaceSidePane.ts:15-32` |
| `browser-use` | `sessionId` | 多实例 | `workspaceSidePane.ts:145-168` |
| `browser-permissions` | `ownerTaskId` | 按 origin 多实例 | `workspaceSidePane.ts:37-44,1376` |
| `file-manager` / `code-viewer` / `whiteboard` | `ownerTaskId` | 多实例；code-viewer 按 `sourceKey` 去重 | `workspaceSidePane.ts:1069-1078` |
| `terminal` | `ownerTaskId` | 多实例（每次 `+` 新建） | `workspaceSidePane.ts:133-143` |
| `subagent-session` | `rootSessionId` | 按 child 去重 | `subagent-session:{ws}:{root}:{child}`（`767-798`） |
| `subagent-directory` | `rootSessionId` | 单例 per (ws, root, parent) | `810-825` |
| `selection-side-chat` | `parentSessionId` | 按 child 多实例 | `834-849` |
| `plan-detail` | `parentSessionId` | 按 toolCallId 去重 | `856-872` |
| `workflow-run` / `workflow-directory` / `workflow-actor-session` / `workflow-workspace` / `workflow-artifact` | `parentSessionId` | 按结构化 id | `875-1008` |
| `bash-output` | `rootSessionId` | 按 workId | `2556` |
| `model-trajectory` | `ownerTaskId` | 按 task 去重 | `workspaceSidePane.ts:733` |
| `plugin-ui` | `parentSessionId` + 插件工作区 | 按 surface | `workspaceSidePane.ts:118-124` |
| `new-tab` | `ownerTaskId` | 多实例，每次 `+` 新 uuid | `2567` |

可见性判定源码：`isSidePaneTabVisibleInScope`（`lib/workspaceSidePane.ts:1174-1223`）。

---

## 6. 各面板骨架

> 通用约定：面板根节点 `h-full min-h-0`，`bg-background`（白板/后台 Bash 用 `bg-panel`）；顶部工具条自己画 `border-b border-border`；内容区自己负责 `overflow-*`。侧栏 tab 已提供标题，多数面板内部不再重复大标题（workflow / treemap / whiteboard / devtools 有二级标题区）。

### 6.1 Code Viewer / Diff / Markdown 预览 / 图片 / PDF / Office

入口：`FileManagerPane` 右侧 panel 渲染 `PreviewPane`（`WorkspaceFileTree.tsx:189-205`）；`code-viewer` 与 `file-manager` 两种 tab 都走它（`AnimatedSidePanePanel.tsx:1301-1344`）。

```
┌──────────────────────────────────────────────────────────────┐
│ header h-10 (40px)  bg-surface/30  border-b                   │
│ ┌ 面包屑 flex-1 横向滚动 ─────────────────────────┐ ┌ 右侧动作 ┐│
│ │ ws › dir › dir › [icon] file.ts                │ │[源码预览][⋯/打开]│
│ └────────────────────────────────────────────────┘ └──────────┘│
├──────────────────────────────────────────────────────────────┤
│ body min-h-0 flex-1（renderHeavyContent=false 时高度锁定 + 遮罩）│
│  ├ text/markdown   → MarkdownPreviewContent（p-4）             │
│  ├ text/svg        → SvgPreviewContent  |  CodeContent(shiki)  │
│  ├ patch           → PatchFallbackContent → DiffViewer          │
│  ├ multi-file-diff → DiffViewer(oldFile,newFile)                │
│  ├ image           → ImagePreviewContent                        │
│  ├ media           → <video>/<audio> controls                   │
│  ├ pdf             → PdfViewer（lazy，底部操作条）               │
│  ├ office          → xlsx / docx / legacy doc（lazy）            │
│  └ pptx            → PptxPreviewContent（缩略图 + 单页）          │
└──────────────────────────────────────────────────────────────┘
```

| 区域 | 尺寸/约束 | 背景/边框 | 源码 |
| --- | --- | --- | --- |
| header | 高 `40px`（`h-10`），`gap-2` | `bg-surface/30`；`headerContainer` 存在时无底色/无分隔线（portal 到 FileManager 顶栏） | `PreviewPane.tsx:1551-1558` |
| 面包屑 | `overflow-x-auto scrollbar-hide`，`px-3 gap-0.5`，chevron `size-3.5`，末节点文件图标 `14px` | 文本 `text-foreground-subtle`，末节点 `text-foreground` | `PreviewPane.tsx:1559-1590` |
| 面包屑 mask | 左右 `16px` 渐变，按滚动位置 4 态 | — | `PreviewPane.tsx:84-90,1560-1564` |
| 右侧动作区 | `pr-1.5 gap-2`；「打开源码预览」图标+文字；无 path 时单 `⋯`；有 path 时 `OpenSplitButton`（主按钮 + 视图菜单） | ghost，`rounded-lg` | `PreviewPane.tsx:1592-1652` |
| 视图菜单 | `w-64 max-w-[calc(100vw-1rem)]`；markdown 预览/源码、SVG 预览/源码、自动换行 | — | `PreviewPane.tsx:1485-1549,1631` |
| 延迟渲染占位 | 12 行骨架，行高 `h-4`，容器 `p-3 gap-1.5` | 占位条 `bg-surface` / `bg-surface-hover` | `PreviewPane.tsx:243-260` |
| 重内容开关 | 活动 tab 且可见宽度 ≥ `96px`（`MIN_PREVIEW_PANE_HEAVY_CONTENT_VISIBLE_INLINE_SIZE_PX`）；媒体在 resize settling 时保持挂载 | — | `animatedSidePanePanelModel.ts:1,89-127` |
| diff 渲染 | `DiffViewer`：`diffIndicators:"bars"`、`lineDiffType:"word-alt"`、隐藏文件头、内置 hunk 分隔 | 用 `lightTheme/darkTheme/fontSizePx` | `docs/ui/diff-viewer.md:5-16` |
| PDF 底部操作条 | `border-t`，居中：上一页 / 页码输入 + `/ 总页数` / 下一页 / 分隔线 / 缩小 / 百分比 / 放大；缩放 25%–400%，步长 25% | — | `docs/ui/pdf-viewer.md:18-24` |
| Office | `.xlsx` 在插件面板可用时优先分流到内置 `spreadsheets`；本面板承接 `.xlsm/.xls` 与回退；`.docx/.doc` 走 Word 渲染器 | 加载态 `data-office-preview-pending` 空白 `bg-background` | `docs/ui/preview-pane.md:9` 段、`previewPaneOfficeContent.tsx:59-66` |
| PPTX | 左缩略图列表 + 右单页预览 + 底部翻页/页码/缩放 | — | `docs/ui/pptx-preview.md`、`previewPaneContent.tsx:339-371` |

关键交互：面包屑不导航；「打开源码预览」新建独立 `file` source（不切换当前 diff tab，因此 diff 与源文件可并排，`docs/ui/diff-viewer.md:45-57`）；`⋯` 菜单只在无 path 时独立出现，有 path 时并入 `Open` 下拉（`PreviewPane.tsx:1616-1650`）。

分派顺序（`previewPaneContent.tsx:173-479`）：`patch` → `multi-file-diff` → `text`(markdown/svg/code) → `image` → `media` → `pdf` → `file`+officeKind → `pptx` → 文件加载/过大/二进制/空 → code-review 投影 → 最终 `CodeContent`。

### 6.2 Git diff 面板（Review）

```
┌──────────────────────────────────────────────────────────────┐
│ p-3  flex justify-between gap-3                              │
│ [ Select 变更来源 ▾ (size=lg, max-w-full) ]      [⟳ Refresh] │
├──────────────────────────────────────────────────────────────┤
│ 虚拟滚动列表 overflow-auto                                    │
│ ┌ sticky h-8 px-3 bg-background ───────────────────────────┐ │
│ │ [icon] src/file.ts  src/         +12  -3            ⌄    │ │
│ ├──────────────────────────────────────────────────────────┤ │
│ │ （展开）overflow-x-auto 的 DiffViewer / 轻量 patch 预览     │ │
│ └──────────────────────────────────────────────────────────┘ │
│ 空态：居中 FileText 32px + 标题 + 说明                        │
└──────────────────────────────────────────────────────────────┘
```

| 区域 | 尺寸/约束 | 背景/边框 | 源码 |
| --- | --- | --- | --- |
| 顶部工具条 | `p-3`（12px），`gap-3` | 无边框 | `GitPane.tsx:452-478` |
| 来源 Select | `size="lg"`，`max-w-full` | — | `GitPane.tsx:453-464` |
| 刷新按钮 | `size="lg"`，图标 `size-3.5`（loading 时 spin） | ghost | `GitPane.tsx:467-476` |
| 列表 | `h-full overflow-auto`；用 `top` 偏移做虚拟定位（保留 sticky） | — | `GitPane.tsx:482-510` |
| 文件行 | `sticky top-0 z-10 h-8 px-3 gap-3`；展开时 `bg-surface-hover`；`backdrop-blur-sm` | `bg-background` / hover `bg-surface-hover` | `GitPaneChangeCard.tsx:88-96` |
| 行内统计 | `+N` `text-diff-added`，`-N` `text-diff-removed`，`ml-2 gap-3` | — | `GitPaneChangeCard.tsx:113-117` |
| 展开 diff 容器 | `overflow-x-auto overflow-y-hidden`（窄面板不裁长行） | `bg-background` | `GitPaneChangeCard.tsx:153-154` |
| 右键菜单 | 宽 `w-56`：在文件管理器中显示 / 复制绝对路径 / 复制相对路径 / 分隔线 / 在文件树中显示 | — | `GitPaneChangeCard.tsx:127-151` |
| 空态 | 居中，图标 `size-8`，标题 `mt-3`，说明 `mt-1` | `text-foreground-subtlest` / `-subtle` | `GitPane.tsx:537-541` |

展开 diff 降级链：`isDiffLoading` → 「加载中」；轻量计划 → 纯文本 hunk 预览；patch 校验通过 → `DiffViewer`；有 before/after → `MultiFileDiff`；否则 fallback 文案（`GitPaneChangeCard.tsx:155-203`、`docs/ui/diff-viewer.md:20-34`）。

### 6.3 终端面板（side pane 单实例）

```
┌──────────────────────────────────────────────────────────────┐
│ section p-3 h-full min-h-0 overflow-hidden bg-background      │
│ ┌ terminal-xterm-shell h-full w-full overflow-hidden ───────┐ │
│ │ $ █                                                       │ │
│ │ （xterm canvas + 链接打开 + 右键 复制/粘贴）                 │ │
│ └───────────────────────────────────────────────────────────┘ │
└──────────────────────────────────────────────────────────────┘
```

| 区域 | 尺寸/约束 | 背景 | 源码 |
| --- | --- | --- | --- |
| 外层 | `p-3`（12px），`overflow-hidden` | `bg-background` | `SidePaneTerminalPane.tsx:36-37` |
| 终端壳 | `h-full min-h-0 w-full overflow-hidden`，类名 `terminal-xterm-shell` | xterm 主题 token `--color-terminal-bg` 默认 `#171717` | `TerminalSession.tsx:1133-1139`、`terminalTheme.ts:44-67` |
| 右键菜单 | 复制 / 粘贴（图标 `size-4 mr-2`） | — | `TerminalSession.tsx:1141-1150` |

- 每个 side pane terminal tab = 一个独立 `TerminalSession`，内部无第二层 tabs（`SidePaneTerminalPane.tsx:31-49`、`docs/ui/side-pane-terminal-tabs.md:12-17`）。
- 保活：`persistentKey = sessionId = tab.id`，xterm/PTY 归 `sidePaneTerminalSessionRegistry` 模块级单例，卸载只 detach（`SidePaneTerminalPane.tsx:15-25`）。
- 标题：`workspace 末级目录`，重复则 `名称 2/3/…`，无法解析回退 `Terminal`（`useAppPanels.ts:188-210`）。
- 主题 token 全表见 `docs/ui/terminal-theme-tokens.md` 与 `terminalTheme.ts:44-67`；profile 回来只继承 ANSI/选区色，`background/foreground/cursor/cursorAccent` 强制跟 app 主题（`terminalTheme.ts:80-97`）。
- 底部 Terminal 面板与 side pane 终端不共享 session（`docs/ui/terminal-sessions.md:135`）。

### 6.4 内嵌浏览器（Human / browser-use 共用布局）

```
┌──────────────────────────────────────────────────────────────┐
│ form h-12 px-3 gap-2  (BrowserToolbar)                       │
│ [←][→][⟳]  ┌──── 地址栏 flex-1（rounded-full h-8）────┐ [▭][✥][⋯]│
│             │ ⌨ 站点设置        https://…            │        │
│             └────────────────────────────────────────┘        │
├──────────────────────────────────────────────────────────────┤
│ @container/browser-canvas  relative flex-1                    │
│  ├ <webview>（viewport surface）                              │
│  ├ 空态 / 最近访问 / 加载失败 / guest 失败（absolute inset-0 z-10）│
│  ├ 响应式视口工具条（进入 responsive 模式时）                   │
│  ├ 设计模式工具条 + 右侧检查器浮层（可用时）                     │
│  └ 权限弹窗层（仅可见 tab 挂载）                                 │
└──────────────────────────────────────────────────────────────┘
```

| 区域 | 尺寸/约束 | 背景/边框 | 源码 |
| --- | --- | --- | --- |
| 工具条 | 高 `48px`（`h-12`），`px-3 gap-2` | — | `EmbeddedBrowserPaneParts.tsx:113-123` |
| 导航按钮 | `BrowserIconButton`，图标 `16px`；back/forward 按状态 disabled，reload loading 时 spin | ghost/icon | `EmbeddedBrowserPaneParts.tsx:125-145` |
| 地址栏容器 | `min-w-0 flex-1`，容器查询 `@container/browser-address` | — | `EmbeddedBrowserPaneParts.tsx:153-157` |
| 地址输入 | 高 `32px`（`h-8`），`rounded-full`；宽 ≥`9rem` 失焦时 `px-14` 且文字居中，窄时 `px-2` 左对齐 | — | `EmbeddedBrowserPaneParts.tsx:158-167` |
| 站点设置入口 | 绝对定位 `left-0.5`，输入聚焦或地址栏 `<9rem` 时隐藏，改由「更多」菜单提供 | — | `EmbeddedBrowserPaneParts.tsx:168-172,214-228` |
| 响应式/选元素按钮 | 图标 `16px`，带 `active/pressed` 态 | — | `EmbeddedBrowserPaneParts.tsx:173-196` |
| 更多菜单 | `w-52`：在浏览器打开 / 导出 PNG / 导出 PDF / 站点设置 / DevTools | — | `EmbeddedBrowserPaneParts.tsx:263-325` |
| 画布 | `relative flex min-h-0 flex-1`，容器查询 `@container/browser-canvas` | `bg-background` | `UnifiedBrowserView.tsx:1362-1395` |
| 空态 | `absolute inset-0 z-10`，`max-w-sm`，图标 `size-16`，加载时 spinner | `bg-background` | `EmbeddedBrowserPaneParts.tsx:331-368` |
| 错误态 | 同上，警告图标 `size-16 text-warning`，错误文本 `font-mono break-all`，重试 `mt-6` | — | `EmbeddedBrowserPaneParts.tsx:474-515` |
| 权限页 | 独立 tab 类型 `browser-permissions` → `BrowserSitePermissionsPage` | — | `AnimatedSidePanePanel.tsx:1437-1441` |
| 截图 surface | 固定窗口内 `opacity:0.001`、`pointer-events:none`，宽高 = viewport（高度 `+48`） | — | `BrowserUseSidePaneContent.tsx:44-60` |

平台差异：

| 平台 | 行为 | 源码 |
| --- | --- | --- |
| 桌面 Electron | 真实 `<webview>`，`browserView*` IPC 管理 guest/residency | `AnimatedSidePanePanel.tsx:1442-1486` |
| 桌面 Web / 手机 | `supportsEmbeddedBrowser=false`：启动页与 `+` 菜单不出现 Browser，深链创建被忽略，外链走 `window.open` | `docs/ui/web-embedded-browser-capability.md:9-34`、`animatedSidePanePanelModel.ts:30-32` |
| browser-use（Agent 控制） | 独立 tab 类型，`sessionId` 归属；favicon 事件回填，缺省 Globe | `SidePaneTabTrigger.tsx:362-368,579-584` |

### 6.5 计划详情（plan-detail）

```
┌──────────────────────────────────────────────────────────────┐
│ h-full overflow-y-auto bg-background px-4 py-4                │
│   ┌ mx-auto w-full max-w-4xl ─────────────────────────────┐  │
│   │ # 完整计划 Markdown（MessageResponse，可点文件/外链）   │  │
│   └────────────────────────────────────────────────────────┘  │
└──────────────────────────────────────────────────────────────┘
```

| 区域 | 尺寸/约束 | 源码 |
| --- | --- | --- |
| 滚动容器 | `h-full min-h-0 overflow-y-auto px-4 py-4`（16px） | `PlanDetailSidePane.tsx:59-63` |
| 正文宽度 | `mx-auto w-full max-w-4xl`（896px），`break-words` | `PlanDetailSidePane.tsx:64-65` |
| 数据 | 父会话投影中按 `toolCallId` 找 tool row → 提取 markdown；流式增长同步更新，终态保留最后非空正文 | `PlanDetailSidePane.tsx:35-58` |
| tab 身份 | `(workspaceKey, parentSessionId, toolCallId)` 稳定复用 | `workspaceSidePane.ts:852-873`、`docs/ui/plan-detail-side-pane.md:16` |

### 6.6 子代理会话 / 子代理目录 / 选区侧聊

**子代理会话**（`subagent-session`）：整块交给只读 `SessionPane`，没有额外 chrome。

```
┌──────────────────────────────────────────────┐
│ SessionPane(readOnly, openTrigger="subagent")│
│  ├ 消息时间线（同主对话渲染器）                │
│  └ 底部只读输入区/状态（无发送）               │
└──────────────────────────────────────────────┘
```

| 项 | 规则 | 源码 |
| --- | --- | --- |
| provider scope | `{workspacePath, workspaceIdentity?, remoteSessionId?}` | `SubagentSessionSidePane.tsx:32-39` |
| SessionPane props | `paneId=tab.id`、`sessionId=childSessionId`、`rootSessionId`、`readOnly`、`allowWorkspaceFileRewind`、`focused`、`telemetryVisible=focused` | `SubagentSessionSidePane.tsx:41-61` |
| 手机 | `compactForRemoteControl` | 同上 `48-50` |

**子代理目录**（`subagent-directory`）：

```
┌──────────────────────────────────────────────────────────────┐
│ header border-b px-4 py-3   h2 text-ui-base font-semibold     │
├──────────────────────────────────────────────────────────────┤
│ 列表 overflow-y-auto px-2 py-3                                │
│  分区标题 px-3 pb-1.5 text-ui-sm text-foreground-subtlest      │
│  ┌ 行 rounded-lg px-3 py-2.5 hover:bg-surface-hover ───────┐  │
│  │ [状态图标] 标题  类型(ui-sm)                 相对时间      │  │
│  │            说明 ui-sm truncate                            │  │
│  └──────────────────────────────────────────────────────────┘  │
│  第二分区 mt-5（同结构）                                        │
└──────────────────────────────────────────────────────────────┘
```

源码：`SubagentDirectorySidePane.tsx:157-205`（行样式 `73-97`；状态图标 loading/paused/done/error/blocked/dashed `44-61`）。

**选区侧聊**（`selection-side-chat`）：与子代理会话同构，`SessionPane` + `selectionSideChat`，`openTrigger="selection"`、`rootSessionId=parentSessionId`；不可用回调关闭当前 tab（`SelectionSideChatPane.tsx:35-53`）。tab 标题固定 `Side conversation N`，编号取当前父任务最小可用正整数（`SidePaneTabTrigger.tsx:532-534`、`docs/ui/conversation-selection-side-chat.md:283-288`）。

### 6.7 工作流：运行详情 / 产物 / 运行目录 / actor 会话 / 脚本

**运行详情**（`workflow-run`）：

```
┌─ flex h-full min-h-0 flex-col bg-background ──────────────────┐
│ WorkflowRunStatusHeader（标题、状态灯、用量摘要、保存/再次运行、   │
│                         取消/恢复、配置入口、子代理模型）        │
│ WorkflowRunProvenance（来源信息，可选一行）                     │
│ WorkflowRunResultSections（结果区）                            │
│ WorkflowRunPhaseList（纵向站点清单 + 升级提问行；图不可得时       │
│   显示 data-testid="workflow-run-graph-unavailable" 文案）      │
│ WorkflowRunArtifactsSection（产物区，默认展开；无产物整区缺席）   │
└───────────────────────────────────────────────────────────────┘
```

`WorkflowRunSidePane.tsx:342-437`；设置浮层 `WorkflowRunSettingsPopover` 仅在 `settings.configurable` 时挂载（`373-382`）。

**产物**（`workflow-artifact`）：

```
┌ header border-b px-4 py-3 ────────────────────────────────────┐
│ [22px 圆角图标块]  产物标题（truncate, text-ui-base medium）     │
│ 第二行 mt-1.5：kind 文案 · 版本步进器 [‹ 2/5 ›] · 右侧 [显示][复制]│
│ 可选 description mt-1.5 text-ui-sm                             │
├───────────────────────────────────────────────────────────────┤
│ body min-h-0 flex-1：按 kind 渲染（预设看板 / html / 文本…）     │
└───────────────────────────────────────────────────────────────┘
```

`WorkflowArtifactSidePane.tsx:241-330`（版本步进器 `358-400`）。缺失三态分开：读取中 / 该会话不支持 / id 不存在（`95-112`）。

**运行目录**（`workflow-directory`）：`header border-b px-4 py-3` + `body overflow-y-auto px-2 py-3`，两个分区 `running` / `ended`，行样式同子代理目录，截断时末尾提示（`WorkflowRunDirectorySidePane.tsx:187-246`）。

**actor 会话**（`workflow-actor-session`）：门 + 只读 `SessionPane`；未启动渲染整屏占位（图标 `size-8` + 标题 + 正文，居中）且**不挂载** SessionPane（`WorkflowActorSessionSidePane.tsx:27-43,56-100`）。

**脚本 transcript**（`workflow-workspace`）：

```
┌ header border-b px-5 pt-4 pb-3.5 flex flex-col gap-3 ─────────┐
│ [34px 圆角9 图标块]  眉题(ui-xs uppercase tracking .08em)       │
│                      run 名(ui-lg medium truncate)  [运行状态灯] │
│ 第二行 pl-[46px] ui-sm：摘要三段用 3px 圆点分隔                  │
├───────────────────────────────────────────────────────────────┤
│ body（章节 + 文件/日志列表）                                     │
└───────────────────────────────────────────────────────────────┘
```

`WorkflowWorkspaceSidePane.tsx:287-343`。

### 6.8 模型轨迹（model-trajectory）

```
┌ header px-3 py-2 flex flex-col ───────────────────────────────┐
│ [标题 truncate ui-base medium] [🔍][展开项▾][全展开][📂][⟳][×] │
│ 摘要行 ui-sm：N calls · 12,345 tok · model-a, model-b          │
│ [搜索栏（打开时）]                                             │
├ 1px 分隔线 ────────────────────────────────────────────────────┤
│ 滚动区 overflow-y-auto overflow-x-hidden                       │
│  ├ 空态/错误/加载（居中 EmptyState）                            │
│  ├ ModelTrajectoryTimeline（role 着色、可展开消息、工具 payload）│
│  └ 截断提示 px-3 py-2 text-center ui-base text-foreground-subtle│
└───────────────────────────────────────────────────────────────┘
```

| 区域 | 尺寸/约束 | 源码 |
| --- | --- | --- |
| header | `px-3 py-2`，图标按钮 `icon-sm`，图标 `size-3.5`~`size-4` | `ModelTrajectoryPane.tsx:176-260` |
| 分隔线 | `h-px bg-border` | `ModelTrajectoryPane.tsx:292` |
| 滚动区 | `min-h-0 flex-1 overflow-x-hidden overflow-y-auto` | `ModelTrajectoryPane.tsx:294-330` |
| 搜索 | `ModelTrajectorySearchBar`，匹配高亮 + 上/下移动 | `ModelTrajectoryPane.tsx:280-290` |

### 6.9 Treemap（treemapping）

```
┌ header border-b px-4 py-3 ────────────────────────────────────┐
│ 标题(ui-base medium truncate) + 作用域说明(ui-base subtle)   [LIVE]│
│ mt-3 grid-cols-3 gap-2：Files | Diff(+/-) | Views             │
├ body min-h-0 flex-1 overflow-auto p-3 ─────────────────────────┤
│ 嵌套 DirectoryBox（中性边框表达层级；文件叶子按状态着色）        │
│ 空态：dashed 边框块居中                                        │
├ footer border-t bg-card px-3 py-2 ─────────────────────────────┤
│ 选中节点：图标 + 文件名 + 路径（truncate）                       │
└───────────────────────────────────────────────────────────────┘
```

`TreemappingPane.tsx:348-400`（footer `403-420`）。配色语义：目录中性嵌套框；文件绿=新增、黄=修改、红=删除、蓝=仅查看；面积按 `diffCount`，删除文件保留红色历史叶子（`docs/ui/treemapping.md:12-18`）。

### 6.10 白板（whiteboard）

```
┌ bg-panel flex-col ────────────────────────────────────────────┐
│ 工具条 min-h-10 px-2 gap-2 border-b                            │
│ [名称 Input max-w-48]              [图片→聊天][笔][橡皮][…]    │
├ 画布 h-full w-full touch-none ─────────────────────────────────┤
│ （stroke 渲染，支持 undo/redo；缺失时整屏 whiteboard.missing）  │
└───────────────────────────────────────────────────────────────┘
```

`WhiteboardPane.tsx:207-260`（缺失态 `196-201`）。

### 6.11 开发者工具（developer-tools）

```
┌ header border-b px-4 py-3：🐞 图标 + 标题(ui-base semibold) ───┐
├ body min-h-0 flex-1 overflow-auto px-4 py-4 space-y-5 ─────────┤
│ § Token：图标+标题，然后 grid-cols-2 键值摘要（值 font-mono）   │
│   表格容器 overflow-auto rounded-md border；表 min-w-[38rem]    │
│   表头 sticky top-0 bg-background，单元格 px-2 py-1.5，数字右对齐│
│ § Network：反向时间序列表（同表格样式）                         │
└───────────────────────────────────────────────────────────────┘
```

`DeveloperToolsPane.tsx:104-180`（表格 `143-179`）。

### 6.12 后台 Bash 输出（bash-output）

```
┌ section bg-panel flex-col text-foreground-subtle ─────────────┐
│ [错误条 role=alert px-4 py-2 text-danger + 重试]               │
│ 状态条 px-4 pt-3 ui-sm：⟳ Running …            [查看完整文件↗] │
├ ScrollFadeViewport overflow-auto px-4 py-3 ────────────────────┤
│ <pre> whitespace-pre-wrap break-words font-mono ui-base leading-5│
│                                  [↓ 回到底部（失焦跟随时）]     │
└───────────────────────────────────────────────────────────────┘
```

| 区域 | 尺寸 | 源码 |
| --- | --- | --- |
| 状态条 | `px-4 pt-3`，`ui-sm`，`gap-x-3 gap-y-1` | `BackgroundBashOutputSidePane.tsx:47-82` |
| 输出区 | `px-4 py-3`，`leading-5`（20px） | `BackgroundBashOutputSidePane.tsx:83-116` |
| 回到底部 | `absolute bottom-3 left-1/2 -translate-x-1/2 rounded-full`，图标 `size-4` | `BackgroundBashOutputSidePane.tsx:117-130` |
| 跟随语义 | 距底 ≤`8px` 视为到底；向上滚离开底部 → pause；滚回底部 → resume | `BackgroundBashOutputSidePane.tsx:89-108` |

### 6.13 文件管理（file-manager）与 Code Viewer 的容器

`file-manager` / `code-viewer` 共用 `FileManagerPane`，是「目录树 + 预览」两栏，外层还有 `h-10` 顶栏承接 PreviewPane 的 header portal。

```
┌ @container flex-col ──────────────────────────────────────────┐
│ 顶栏 h-10 border-b bg-surface/30：                             │
│ [◧/◨ 目录开关 px-1.5 border-r] [PreviewPane header portal flex-1]│
├ ResizablePanelGroup（layoutId="file-manager-layout"）──────────┤
│ ┌ directory 192px(min160,max60%) ┐▐┌ preview flex-1 ─────────┐ │
│ │ 工作区文件树 + 搜索             │▐│ PreviewPane             │ │
│ └─────────────────────────────────┘▐└──────────────────────────┘ │
└───────────────────────────────────────────────────────────────┘
```

| 区域 | 尺寸/约束 | 源码 |
| --- | --- | --- |
| 顶栏 | `h-10`，`border-b border-border`，`bg-surface/30` | `WorkspaceFileTree.tsx:125` |
| 目录开关 | `px-1.5 border-r`，`icon-sm` | `WorkspaceFileTree.tsx:126-143` |
| 目录栏 | 默认 `192px`，最小 `160px`，最大 `60%`（导航独占时 `100%`），`collapsible collapsedSize=0` | `WorkspaceFileTree.tsx:159-169` |
| 分隔手柄 | 垂直手柄；目录隐藏/窄布局/手机时隐藏 | `WorkspaceFileTree.tsx:180-188` |
| 预览栏 | `minSize 160px`，`collapsible` | `WorkspaceFileTree.tsx:189-196` |
| 窄布局 | 容器宽度 `< 384px` → `isNarrow`，目录改为临时覆盖、预览占满 | `WorkspaceFileTree.tsx:47-51,78-97` |
| 空预览 | 居中 `FolderOpenIcon size-6` + `fileManager.empty` | `WorkspaceFileTree.tsx:199-204` |

---

## 7. 全屏视图与浮窗 composer

规格：`docs/ui/side-pane-full-view.md`（已实现，仅桌面 Electron）。模块：`packages/ui/src/side-pane-full-view/`。

```
普通视图                                     完整视图
┌──────┬──────────────┬──────────┐    ┌──────┬────────────────────────────────┐
│任务列│ WorkspaceHeader│[tabs][⤢][◫]│    │任务列│ [💬 对话][tab…][+]     [⤡][◫] │
│      │ 对话          │ 面板内容   │    │      │ 面板内容（或对话全宽）           │
│      │ 终端          │           │    │      │               ┌────────────┐ │
└──────┴──────────────┴──────────┘    │      │               │ 浮动输入框   │ │
                                      └──────┴───────────────┴───┴────────────┴─┘
```

| 区域/常量 | 值 | 源码 |
| --- | --- | --- |
| 面板外框（完整视图） | `absolute inset-0 z-0`（只建层叠上下文，避免盖住插件停靠层） | `AnimatedSidePanePanel.tsx:980-984` |
| 对话 tab value | `"__side-pane-full-view-conversation__"`（保留值，不进 registry） | `ConversationTab.tsx:7` |
| 对话 tab 样式 | `!h-7 max-w-60`（最大 240px），`rounded-lg`，图标 `MessageCircle size-4`，标题可截断，`[app-region:no-drag]`，不可关闭/拖动 | `ConversationTab.tsx:17-38` |
| 进入时状态 | `{surface:"side-pane", floating:"collapsed"}` | `side-pane-full-view/model.ts:10-13` |
| 浮窗宽度 | `560px`，过窄时 `slotWidth - 32` | `model.ts:26,50-52` |
| 浮窗展开高度 | `min(640px, slotHeight - 32)` | `model.ts:28,54-59` |
| 浮窗最小化尺寸 | `48px` 圆形按钮 | `model.ts:29` |
| 吸附位置 | 7 个：top-left / top-right / left-center / right-center / bottom-left / bottom-center / bottom-right；默认 `bottom-right` | `model.ts:15-25` |
| 边距 | `16px` | `model.ts:26` |
| 拖动判定 | 位移 < `4px` 视为点击（打开菜单） | `model.ts:31` |
| 操作栏高度 | `FLOATING_HEADER_HEIGHT_PX = 40` | `ConversationHost.tsx:79` |
| 抽屉塞入量 | `DRAWER_TUCK_UNDER_COMPOSER_PX = 16` | `ConversationHost.tsx:81` |
| 抽屉样式 | 同宽，`rounded-2xl bg-background border-border shadow-lg` | `docs/ui/side-pane-full-view.md:126` |
| 标题栏按钮顺序 | `[−] [⌃/⌄] ◌(loading) [⠿]` | `ConversationHost.tsx:474-560` |
| 最小化/恢复动效 | 从吸附角 `scale(.92→1)` + 淡入 `150ms`；不做宽高过渡 | `docs/ui/side-pane-full-view.md:130` |
| 回答气泡 | 浮窗上方（顶部吸附时下方），`rounded-2xl px-4 py-3 shadow-lg`，仅正文前两行纯文本 | `ConversationHost.tsx:429-470` |
| 状态存储 | `taskSidePaneMemory.sidePaneFullViewByOwner[ownerTaskId ?? "__draft__"]`；偏好 `localStorage:zcode:side-pane-full-view:floating-anchor` | `docs/ui/side-pane-full-view.md:70-80` |

单实例原则：对话区始终只有一棵 `SessionPane`，完整视图只改变宿主容器定位（`ConversationHost` 用 `ResizeObserver` 读 slot 坐标写 style），不移动 DOM、不复制 composer（`docs/ui/side-pane-full-view.md:42-68`）。

---

## 8. 状态与交互

### 8.1 tab 生命周期

| 事件 | 行为 | 源码 |
| --- | --- | --- |
| 点 `+` | 新建并激活 `new-tab`，每次新 uuid；不弹菜单 | `AnimatedSidePanePanel.tsx:734-750`、`workspaceSidePane.ts:2567` |
| 在新标签页里选工具 | 原位置替换当前 `new-tab`；已打开的单例只激活既有 tab 并移除 new-tab | `useAppPanels.ts:406-441` |
| 打开 code-viewer | 按 `sourceKey` 复用；patch/multi-diff 把内容 hash 纳入 key，使不同 diff 可并存 | `workspaceSidePane.ts:1016-1057` |
| 激活 tab | 统一 `activateSidePaneTab`；激活时清掉收起态（完整视图同时切回 side-pane surface） | `AnimatedSidePanePanel.tsx:519-524`、`docs/ui/side-pane-tabs.md:92` |
| 关闭当前 | 关掉后若当前 scope 可见集为空 → 收起面板；不补建 tab | `useAppPanels.ts:378-386`、`2018-2024` |
| 关闭其他 / 全部 | 关闭其他保留并激活被右键 tab；关闭全部同样收敛到收起 | `useAppPanels.ts:2025-2040` |
| 最近关闭 | 上限 `8`（`RECENT_CLOSED_SIDE_PANE_TAB_LIMIT`），只列当前 scope 可恢复的 tab；`selection-side-chat` / `browser-use` / `new-tab` 不入列 | `useAppPanels.ts:185,1897-1915,2098` |
| 重新打开 | 校验同一 scope，保持原归属 | `docs/ui/side-pane-tabs.md:108`、`useAppPanels.ts:2041` |
| 切换对话 | 按 scope 隐藏而非销毁；切回重新选 preferred/current/latest 并主动展开 | `docs/ui/side-pane-tabs.md:93-95` |
| 草稿首发 | 按 `ownerTaskId` 归属的可见 tab 迁到新任务，跳过 `new-tab`；继承首发时折叠态 | `docs/ui/side-pane-tabs.md:30-43` |
| 任务归档/删除 | 该任务全部 tab 关闭（Browser 先由 main 关 guest），不进最近关闭 | `docs/ui/side-pane-tabs.md:27` |

### 8.2 keep-alive 矩阵

| 内容 | 折叠时 | 切走对话时 | 切到其他 tab 时 | 源码 |
| --- | --- | --- | --- | --- |
| Browser / browser-use `<webview>` | 必须挂载（`shouldMountSidePaneContent` 为真） | 必须挂载 | 必须挂载（`forceMount`） | `workspaceSidePane.ts:599-613`、`AnimatedSidePanePanel.tsx:1149-1155` |
| bash-output | 必须挂载（同上） | 挂载 | 挂载 | 同上 |
| Terminal（xterm + PTY） | 组件可卸载，session 由 registry 复用 | 保留 | 保留 | `SidePaneTerminalPane.tsx:15-25` |
| 其他面板 | `hasRenderedSidePane` 一旦渲染就不再卸载 | 保留实例 | `data-[state=inactive]:hidden` | `AnimatedSidePanePanel.tsx:538-601,1189-1197` |
| suspended browser | 只渲染空壳并 ack main 关闭 guest | — | — | `AnimatedSidePanePanel.tsx:150-184`、`workspaceSidePane.ts:615-619` |

### 8.3 键盘

| 快捷键 | 行为 | 源码 |
| --- | --- | --- |
| `CmdOrCtrl+Alt+b` | 切换 side pane（`toggleSidePane`，channel `window`） | `packages/shared/src/shortcutCommands.ts:74` |
| `CmdOrCtrl+Shift+f` | 进入/退出完整视图（`toggleSidePaneFullView`） | `shortcutCommands.ts:76`、`packages/ui/src/App.tsx:150-151` |
| `Cmd/Ctrl+W` | 面板展开且有 active tab → 关闭该 tab；否则回退关窗 | `docs/ui/side-pane-tabs.md:112`、`lib/closeActiveContext.ts:8-16` |
| 关闭末标签后再按 | 沿用关窗 fallback | `docs/ui/side-pane-tabs.md:91` |
| tab 条键盘 | Radix `Tabs` 默认方向键/Home/End 在 `TabsList` 内切换 | `components/ui/tabs`（Radix 包装） |
| 中键 | 关闭所点 tab（不先激活） | `SidePaneTabTrigger.tsx:122-148` |
| PDF 预览获焦后 | `←/→` 翻页（页码输入框内不拦截） | `docs/ui/pdf-viewer.md:28` |
| 完整视图 | Esc 仅在焦点位于对话 DOM 内停止 agent；浏览器 tab 内 Esc 不停止 | `docs/ui/side-pane-full-view.md:63` |

### 8.4 远控差异

| 维度 | 桌面 | 手机 `/remote` | 源码 |
| --- | --- | --- | --- |
| 承载 | `ResizablePanel` + 3px 手柄 | 满宽抽屉（`mobileOverlay`），无 ResizablePanel | `AnimatedSidePanePanel.tsx:1500-1520` |
| 布局常量 | `defaultSize 0 → 45%`，`min 240px` | `collapsed 0 / default 100% / min 0`，`useResizablePanel:false` | `animatedSidePanePanelModel.ts:68-77` |
| 完整视图 | 有 | 无入口（`fullView` 只在非 mobileOverlay 传入） | `WorkspaceShellLayout.tsx:2227-2241` |
| Browser | 支持 | 不支持（`supportsEmbeddedBrowser=false`） | `docs/ui/web-embedded-browser-capability.md` |
| 预览重内容 | 宽度 < 96px 可延迟 | 始终渲染（transform 抽屉首次测量不可靠） | `animatedSidePanePanelModel.ts:110-114` |
| 侧聊入口 | 有（非手机文本视口） | `mobileOverlay` 时不出现 | `animatedSidePanePanelModel.ts:56-66` |
| 终端/工具 | 一致 | 一致（复用同一 tab 模型） | `docs/ui/side-pane-terminal-tabs.md:26` |

---

## 9. mygo 复刻建议

参考：`/home/user/VSCode/mygo/ui/api_gen.go`（`Tabs`/`TabsBase`、`Split`/`SplitVertical`、`Scroll`/`ScrollBoth`、`ScrollHorizontal`、`WebView`、`Popover`、`ContextMenuBase`、`Tree`、`Divider`、`TooltipBase`、`Outline`/`OutlineTable`）、`/home/user/VSCode/ZCode/apps/zcode-go/internal/ui/components/artifact.go`（左右分栏 + 列表 + 选中态写法）、`diff.go`（逐行 `+/-/@@` 着色）。

### 9.1 外壳（P0）

1. 用 `Split` 承载「对话列 / side pane」，初始比例 55/45，最小像素 360/240。mygo 的 `Split` 没有「收起但仍布局」语义，Go 侧自持 `collapsed bool`：收起时只跳过绘制并记 0 宽，不销毁面板 struct（对应 React 里 `shouldMountSidePaneContent` 的保活）。
2. 面板外框：一个 `Column`，`Radius(12)`（Windows 6）、`Border(1, ColorBorder)`、`Fill()`；内部固定两段：`tabbar`（高 48）+ `content`（`Grow(1)`）。
3. `tabbar` = `Row`：`[总览按钮 32x32] [tabs ScrollHorizontal Grow(1)] [右侧按钮组]`，底部 1px 分隔线（`Divider` 或 1px `Box`）。
4. tab 自绘（不要直接用 `ui.Tabs` 的默认外观）：每 tab 一个 `Row`，宽 = `clamp(60, available/n, 156)`，高 28，`Radius(8)`，选中底色 `Selected`，`Gap(4)`，右侧留 20px 给关闭按钮；标题裁剪 + 右侧淡出（无 mask 时叠一段渐变块）。
5. 溢出：总宽 < `n*60 + (n-1)*4 + 4 + 32` 时进入横向滚动（`ScrollHorizontal`），并把 `+` 移到右固定组。

### 9.2 面板接线（P0）

用 `tab.Type` 的 switch 渲染内容；**实例常驻**：为每个 tab 保存 Go struct（滚动位置、选中行、webview 句柄、PTY session id 等），切换只改变「绘制哪个」。Browser 必须持有 `ui.WebView` 实例不重建（对应 `shouldMountBrowserTabGuest`）。Terminal 的 PTY 归全局 registry（`map[tabId]*Session`），tab 关闭才释放。

### 9.3 优先级

| 优先级 | 内容 | 说明 |
| --- | --- | --- |
| P0 | 外壳 + tab 条（溢出/关闭/右键/中键/拖拽）+ new-tab 启动页 | 所有面板共用 |
| P0 | Code / Diff / Markdown 预览（`DiffView` 已有逐行着色可复用，需补 hunk 折叠与行号） | 最高频 |
| P0 | Review（Git）列表 + 展开 diff | 复用 `DiffView` |
| P0 | Terminal（mygo 若无可嵌终端，先做只读输出 + 输入行） | 依赖 PTY |
| P1 | Browser（`ui.WebView`）+ 地址栏/前进后退/刷新/更多菜单 | 仅桌面 |
| P1 | 子代理会话 / 选区侧聊（复用主对话时间线渲染器，只读） | 依赖会话渲染 |
| P1 | 计划详情（Markdown + 最大宽 896 居中） | 简单 |
| P1 | 工作流运行/产物/目录/脚本、后台 Bash 输出 | 结构化数据面板 |
| P2 | 模型轨迹、Treemap、白板、开发者工具、插件面板、标签总览弹窗、完整视图浮窗 | Treemap 需自绘嵌套框；浮窗需窗口内 fixed 定位层 |

---

## 10. 相关规格索引

| 规格 | 覆盖点 |
| --- | --- |
| `docs/ui/side-pane-tabs.md` | 多 tab 模型、归属 scope、开关/关闭/最近关闭、拖拽排序、中键、tooltip、快捷键、完整视图入口 |
| `docs/ui/side-pane-terminal-tabs.md` | side pane terminal tab 命名与独立实例、保活边界 |
| `docs/ui/side-pane-full-view.md` | 完整视图布局、单实例原则、浮窗几何与状态归属 |
| `docs/ui/preview-pane.md` | source 类型、各预览分派、媒体主题、大文件与 PDF/PPTX 数据加载 |
| `docs/ui/diff-viewer.md` | DiffViewer 选项、patch 安全边界、diff 头部「打开源码」动作 |
| `docs/ui/pdf-viewer.md` | PDF 单页模式、底部操作条、缩放/翻页、两段式渲染 |
| `docs/ui/office-file-preview.md` | Office 入口路由（xlsx→spreadsheets 插件）与渲染器 |
| `docs/ui/pptx-preview.md` | PPTX 缩略图 + 单页 + 工具栏 |
| `docs/ui/treemapping.md` | Treemap 数据来源、配色与合并优先级 |
| `docs/ui/plan-detail-side-pane.md` | 计划卡片 → 详情 tab 的入口、tab 身份、只读投影 |
| `docs/ui/conversation-selection-side-chat.md` | 侧聊入口、stable tab key、命名编号、生命周期 |
| `docs/ui/web-embedded-browser-capability.md` | Web/手机不提供 Browser 的能力开关链路 |
| `docs/ui/terminal-sessions.md`、`docs/ui/terminal-theme-tokens.md` | 终端 registry 保活、xterm 主题 token |
| `docs/ui/chat-view-composition.md` | 主区组合（side pane 与 chat 视图的关系） |
| `docs/ui/workspace-header-variants.md` | 草稿/任务 Header 与 side pane 按钮共存（`docs/ui/side-pane-tabs.md:89` 引用） |
| `apps/zcode-go/docs/ui-reference/00-design-tokens.md` | 颜色/圆角/字号 token 基线 |

---

## 11. 未确认项

1. `--workspace-panel-radius` 在 macOS 的取值依赖运行时 `desktopWindowChromeState.macOSMajorVersion`：源码只给 6 / 12 两档，旧系统实际观感未在仓库中验证（`workspaceShellWindowChrome.ts:15-31`）。
2. Radix `Tabs` 在 tab 条上的键盘细节（方向键是否循环、是否自动聚焦面板内容）未找到项目级覆写，按 Radix 默认行为推断。
3. 拖拽排序落点完全依赖 `@dnd-kit` `closestCenter` + `horizontalListSortingStrategy`；等价数值语义源码未给出。
4. 规格 `docs/ui/side-pane-tabs.md:107` 提到标签总览支持「关闭其他 / 关闭全部」，当前 `SidePaneTabOverview.tsx` 只渲染逐项关闭与最近关闭列表——以源码为准（无分组级关闭按钮）。
5. Browser `residency`（`active/suspended/suspend-pending/restoring`）完整状态机在 desktop main 进程，本文只覆盖 UI 消费点。
6. 白板笔触渲染/撤销栈实现在 `WhiteboardPane.tsx` 之外的 store，本文只确认工具条与画布容器尺寸。
7. 完整视图抽屉滑动时长（规格只写「随浮窗尺寸过渡」）无精确 ms；仅最小化恢复确认 `150ms`（`docs/ui/side-pane-full-view.md:130`）。
