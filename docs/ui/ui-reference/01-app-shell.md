# 桌面 App 外壳（App Shell）

> 入口：`packages/ui/src/app-shell/WorkspaceShellLayout.tsx`（唯一窗口布局编排）→ `packages/ui/src/App.tsx:1248` → `packages/ui/src/root/RootWorkspaceContent.tsx:151` → `packages/ui/src/Root.tsx:1607`
> 桌面 renderer：`packages/desktop/src/renderer/src/main.tsx:356-381`（`appRoot.render`）＋ `packages/desktop/src/renderer/index.html:8-14`
> 平台：Desktop Electron（macOS / Windows / Linux）为主；Web 与手机远控复用同一 DOM，靠 `max-md` 与 `webRemoteControlWorkspaceSwitcher` 分流
> 复刻优先级：**P0**（没有这一层，其余面板无处安放）
> 数值口径：`--ui-font-size: 14px`（`packages/ui/src/styles.css:91`）；Tailwind 间距 1 单位 = 4px；颜色/字号 token 明细见 `00-design-tokens.md`，本文只写外壳几何。

本文所有结论都来自当前检出的源码。规格文档与源码冲突处，逐条标注「源码为准」。

---

## 1. 职责与页面关系

### 1.1 这一层负责什么

| 职责 | 说明 | 源码 |
| --- | --- | --- |
| 窗口容器 | 铺满视口、裁切溢出、提供平台窗口根背景与（Linux）外沿圆角 | `packages/ui/src/DesktopWindowFrame.tsx:31-48` |
| 横向两栏 | 左侧 Sidebar + 右侧内容区，Sidebar 宽度可拖拽、可收起 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2655-2762` |
| 右侧内容区 | 顶部窗口拖拽留白 + 上层「会话列 / Side Pane」，会话列内部再纵向分「会话 / 终端」 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2769-3152` |
| 窗口操作 | 左上角浮层按钮组（侧栏开关、任务前进后退、新建任务、更新入口） | `packages/ui/src/DesktopTopOverlay.tsx:104-228` |
| 窗口拖拽 | 标题栏区域 `[app-region:drag]`：会话 Header、Side Pane tab 条、顶部留白条 | `packages/ui/src/WorkspaceHeader.tsx:179`、`packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:1024-1026`、`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2766` |
| 启动态 | 数据库/会话恢复期间的整页 logo 启动画面 | `packages/ui/src/root/RootStartupLoading.tsx:10-25`、`packages/ui/src/Root.tsx:1532-1545` |

### 1.2 与其它页面的关系

- **设置页**不是外壳内部路由，而是覆盖在工作区之上的一层：`WorkspaceShellLayout` 常驻挂载，设置页用 `absolute inset-0 z-10` 覆盖，底层用 `opacity-0 pointer-events-none` + `inert` 保留几何（避免侧栏 EventTarget/焦点被抢）（`packages/ui/src/root/RootWorkspaceContent.tsx:113-118,196-221`）。
- **主视图三种分支**：`chat` / `automations` / `plugin-store`。后两者只替换会话列里的 `<main>` 内容，Header、Sidebar、Side Pane 几何不变（`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2935-3021`）。
- **手机远控**走 `WebRemoteControlMobileShell`，外壳几何改为 `max-md` 上下堆叠 + 抽屉（`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2411-2645,2664,2683-2685`），详见第 7 节。
- **Side Pane 的内部内容**（tab 类型、预览器、浏览器 guest）见 `05-side-pane.md`；本文只写它在壳体里的槽位、宽度与 tab 条。

### 1.3 窗口顶部没有「工作区 tab 条」（重要结论）

| 问题 | 结论 | 证据 |
| --- | --- | --- |
| 顶部是否有类似 VS Code 的工作区 tab 条 | **没有**。桌面 renderer 直接渲染 `Root`，`Root` → `RootWorkspaceContent` → `App` → `WorkspaceShellLayout`，中间没有任何 tab bar 容器 | `packages/desktop/src/renderer/src/main.tsx:356-381`、`packages/ui/src/Root.tsx:1607-1691`、`packages/ui/src/App.tsx:1248` |
| `tabStore.workspaceTabs` 是什么 | 侧栏「已打开工作区」的数据源 + 窗口恢复/跨窗口去重，不是可视 tab 条 | `docs/ui/workspace-sidebar-navigation.md:11-15`、`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:797-799` |
| `DesktopWindowFrame` 的 `tabBar` prop | 死参数：组件签名保留 `tabBar?: ReactNode`，但函数体解构为 `_tabBar` 且从不渲染；全仓库无 `tabBar=` 调用 | `packages/ui/src/DesktopWindowFrame.tsx:8,19,26` |
| 唯一的 tab 条在哪 | Side Pane 顶部（`h-12`，见 3、5 节）；底部终端另有一条 `Terminal` 内部 tab 条（`packages/ui/src/Terminal.tsx:281-347`），不属于窗口 chrome | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:1018-1027` |

> 因此侧栏是窗口级导航的唯一入口；`Cmd/Ctrl+N`、`File > New task` 等仍落到「最近 active workspace」（`docs/ui/workspace-sidebar-navigation.md:6-7`）。

---

## 2. 整屏线框图（标 px / 比例）

```
┌───────────────────────────────────────────────────────────────────────────────────────────┐
│ DesktopWindowFrame  h-dvh(100vh) × 100vw  overflow-hidden                                  │
│ 根背景：macOS bg-background-alt / Win+Linux+Web bg-background-win-alt                       │
│ Linux 外沿：16px 圆角 + clip-path:inset(0 round 16px)（最大化时均归零）                     │
│                                                                                           │
│ ┌───────────────────┬─4px─┬──────────────────────────────────────────────────────────────┐ │
│ │ DesktopTopOverlay │     │ #content  flex:1  min-width:320px  flex-col                  │ │
│ │ absolute l0 t0    │     │ 右/下外沿：mac+Linux 4px，Windows 6px                        │ │
│ │ h-14(56) z-20     │     │ ┌──────────────────────────────────────────────────────────┐ │ │
│ │ ┌───────────────┐ │     │ │ 顶部拖拽留白条 [app-region:drag]  h-1(4) / Win h-1.5(6)  │ │ │
│ │ │logo/侧栏/←/→/+│ │     │ ├──────────────────────────────────────────────────────────┤ │ │
│ │ │28×28 按钮 gap2│ │     │ │ ResizablePanelGroup#workspace-body-layout（横向）         │ │ │
│ │ └───────────────┘ │     │ │ ┌───────────────────────────┐ ┊3px┌──────────────────┐ │ │ │
│ │                   │     │ │ │ conversation-column       │ ┊   │ Side Pane        │ │ │ │
│ │ Sidebar           │     │ │ │ default 52%（面板开时）   │ ┊   │ 展开 45%         │ │ │ │
│ │ 264px（默认=最小）│     │ │ │ min 360px                 │ ┊   │ min 240 / max100%│ │ │ │
│ │ 可拖到 50% 容器宽 │     │ │ │ ┌───────────────────────┐ │ ┊   │ ┌──────────────┐ │ │ │ │
│ │                   │     │ │ │ │ conversation-frame    │ │ ┊   │ │ tab bar h-12 │ │ │ │ │
│ │ ┌───────────────┐ │     │ │ │ │ WorkspaceHeader h-12  │ │ ┊   │ │ tab h-7      │ │ │ │ │
│ │ │ h-12 拖拽留白 │ │     │ │ │ ├───────────────────────┤ │ ┊   │ ├──────────────┤ │ │ │ │
│ │ ├───────────────┤ │     │ │ │ │ <main> 会话内容       │ │ ┊   │ │ 面板内容     │ │ │ │ │
│ │ │ 导航 px-2 py-3│ │     │ │ │ │ flex-1 overflow-hidden│ │ ┊   │ │              │ │ │ │ │
│ │ │ 新建任务/自动化│ │     │ │ │ └───────────────────────┘ │ ┊   │ └──────────────┘ │ │ │ │
│ │ │ 插件市场      │ │     │ │ │ min 35%（纵向）           │ ┊   └──────────────────┘ │ │ │
│ │ ├───────────────┤ │     │ │ ├── 4px handle ────────────┤ │ ┊                        │ │ │
│ │ │ 任务列表滚动区│ │     │ │ │ terminal-frame           │ │ ┊  ← 3px 热区承载拖动   │ │ │
│ │ │ flex-1        │ │     │ │ │ 展开 30%，min140/max50%  │ │ ┊                        │ │ │
│ │ │ overflow-y:auto│ │     │ │ └──────────────────────────┘ │ ┊                        │ │ │
│ │ └───────────────┘ │     │ └───────────────────────────┘ ┊└────────────────────────┘ │ │ │
│ │ footer            │     │                              3px                            │ │ │
│ └───────────────────┴─────┴──────────────────────────────────────────────────────────────┘ │
└───────────────────────────────────────────────────────────────────────────────────────────┘
  ↑ 4px = Sidebar 拖动把手（收起侧栏时该列变成 4px/6px 留白；面板开关动画走宽度过渡）
  ↑ ┊3px = 会话与 Side Pane 之间的透明热区（仅 Side Pane 展开且非完整视图时存在）
```

关键读数（全部见第 3 节）：Header `h-12=48px`；tab 条 `h-12=48px`；Sidebar 默认/最小 `264px`；会话列 `min 360px`、面板开时默认 `52%`；Side Pane `45%`、`min 240px`；终端 `30%`、`min 140px / max 50%`；窗口外沿留白 `4px`（Windows `6px`）。

---

## 3. 区域尺寸与样式表

| 区域 | 尺寸/约束 | 布局 | 背景/边框/圆角 | 滚动 | 源码 |
| --- | --- | --- | --- | --- | --- |
| 窗口根 `DesktopWindowFrame` | `h-dvh` × `w-full`；`min-h-0` 内层 | `flex flex-col overflow-hidden` | 根背景：macOS `bg-background-alt`，Win/Linux/Web `bg-background-win-alt`；`border-border` 只设颜色未设宽度；Linux `rounded-[16px]` + `[clip-path:inset(0_round_16px)]`，最大化归零 | 无（`overflow-hidden`） | `packages/ui/src/DesktopWindowFrame.tsx:27-48` |
| 内侧 `div` | `flex-1 min-h-0 w-full` | `relative` | 透明 | 无 | `packages/ui/src/DesktopWindowFrame.tsx:47` |
| 左上浮层 `DesktopTopOverlay` | `h-14`(56px)，宽 `w-fit`；侧栏可见时宽=`var(--workspace-sidebar-panel-width)` | `absolute left-0 top-0 z-20`，`pointer-events-none`，内层 `pointer-events-auto` | 无背景（浮在侧栏/Header 之上）；按钮 ghost | 无 | `packages/ui/src/DesktopTopOverlay.tsx:104-137` |
| 左上浮层按钮 | `size-7`(28px) 方钮，`gap-1`(4px)，普通图标 `size-4`(16px)；Win/Linux 侧栏开关内的 logo 底座 `size-5`(20px) | `flex items-center` | `variant=ghost`，`rounded-lg`(8px)，hover `bg-hover`；Win/Linux 开关按钮额外 `overflow-hidden` 做 logo↔图标交叉淡入 | — | `packages/ui/src/DesktopTopOverlayActionButton.tsx:33-50`、`packages/ui/src/components/ui/button.tsx:36`、`packages/ui/src/DesktopTopOverlay.tsx:144-155` |
| Sidebar | 默认 `264px` = 最小 `264px`；最大 `容器宽 × 0.5`；键盘步长 `16px`；收起占位 4px（Windows 6px） | `flex-none`，内部 `flex-col` | **无自身背景**（透明，露出窗口根背景）；无边框（与内容区靠 4px 把手分隔） | 内部任务列表 `overflow-y-auto` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:144-150,2667-2700`、`project-sidebar/index.tsx:243-270` |
| Sidebar 拖动把手 | 命中区 `w-1`(4px) 全高；指示线 `w-0.5`(2px)、`rounded-full` | `role=separator` + `aria-orientation=vertical` | 指示线默认 `opacity-0`，hover/聚焦/拖动时 `bg-foreground-subtlest/50`；桌面覆盖为 `bg-resize-handle`（浅 sky-500 / 深 sky-400）；端点内缩 `--workspace-resize-handle-inset` | — | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2718-2741`、`packages/ui/src/styles.css:205,384` |
| Sidebar 分隔线延伸 | 高 `1px`、宽 `4px`、`bg-border/50` | `absolute`，锚点定位任务列表右上角 | `border/50` | — | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2742-2752` |
| 内容区 `#content` | `flex-1`，`min-w-320px`；右/下内边距 4px（Windows `pr-1.5 pb-1.5`=6px） | `flex flex-col` | 透明 | 无 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2754-2762` |
| 内容区顶部拖拽条 | 高 4px（Windows 6px） | 块级 `[app-region:drag]` | 透明 | — | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2764-2768` |
| 横向面板组 | `flex-1 min-h-0`，`layoutId="workspace-body-layout"`，持久化到 localStorage | `ResizablePanelGroup`（flex row） | 透明 | 无 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2769-2781`、`packages/ui/src/components/ui/resizable.tsx:43-72` |
| `conversation-column` | `min 360px`（手机远控 `0`）；Side Pane 可见时 `default 52%`，否则用库持久化值/自动值 | 横向 panel 第一列 | 透明 | 无 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2782-2791` |
| 会话外框 `conversation-frame` | 填满 panel | `flex flex-col overflow-hidden` | `bg-background`；类名 `border-[0.5px]` + `border-border`（计算值见 10.13）；`rounded-[var(--workspace-panel-radius)]`；`shadow-xs`（完整视图去掉圆角/边框） | 内部 `<main>` `overflow-hidden`，消息滚动在聊天组件内 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2813-2835` |
| `WorkspaceHeader` | `h-12`(48px) 整宽 | `flex`，内层 `p-2`(8px) + `gap-2`(8px) | 分隔线 `border-b`：task 态 `border-border/50`，draft 态 `border-transparent` | 无横向滚动（`overflow-hidden`） | `packages/ui/src/WorkspaceHeader.tsx:159-182` |
| 会话主体 `<main>` | `flex-1 min-h-0` | `relative flex flex-col overflow-hidden` | `bg-background`（部分分支） | 内容自身滚动 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:3022` |
| 纵向面板组 | `h-full min-h-0`，`layoutId="workspace-conversation-column-layout"` | `orientation="vertical"` | 透明 | 无 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2802-2807` |
| conversation 纵向 panel | `min 35%` | 纵向第一格 | 透明 | 无 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2808-2812` |
| 终端拖动把手 | 命中区 4px 高（`aria-[orientation=horizontal]:h-1`） | `ResizableHandle` | 指示线 `h-0.5`(2px)、`rounded-full`、颜色同 Sidebar；端点横向内缩 `--workspace-panel-radius` | — | `packages/ui/src/app-shell/AnimatedTerminalPanel.tsx:91-102` |
| 终端 panel / 外框 | `default 0`、展开 `30%`、`min 140px`、`max 50%`、`collapsedSize 0` | 纵向第二格 | `bg-background`；`rounded-t-[var(--workspace-panel-radius)]`；`border` + `border-t`（1px） | xterm 内部滚动 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:3119-3145`、`packages/ui/src/app-shell/AnimatedTerminalPanel.tsx:103-151` |
| Side Pane 拖动把手 | 命中区 3px（`w-[3px]`），`after:left-px` | `ResizableHandle` | 指示线 2px、颜色同 Sidebar、端点纵向内缩 `--workspace-panel-radius` | — | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:1524-1533`、`packages/ui/src/components/ui/resizable.tsx:14-20` |
| Side Pane panel | `default 0`、展开 `45%`、`min 240px`、`max 100%`、`collapsedSize 0`；`id="browser"` | 横向 panel 第二列 | — | — | `packages/ui/src/app-shell/animatedSidePanePanelModel.ts:79-86`、`packages/ui/src/app-shell/sidePaneLayout.ts:1-2`、`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:863` |
| Side Pane 外框 | 填满 panel；展开时内容宽度锁 `--side-pane-content-width` | `h-full overflow-hidden` | `bg-background`；类名 `border-[0.5px]` + `border-border`；`rounded-[var(--workspace-panel-radius)]`；`shadow-xs`；完整视图 `absolute inset-0 z-0` | 内部 tab 内容各自滚动 | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:962-985` |
| Side Pane tab 条 | `h-12`(48px)，`p-0` | `flex`；左组 `p-2`，tab 容器 `gap-1 py-2.5`，右组 `px-2 gap-1` | `bg-transparent`；底边 `border-b border-border/50`；`[app-region:drag]`，按钮/tab 为 `no-drag` | tab 容器 `overflow-x-auto`（隐藏滚动条，两端 16px mask 渐隐） | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:1018-1128` |
| Side Pane tab | 高 `h-7`(28px)；`flex-basis 9.75rem`(156px)，最小 `60px`，最大 `156px` | `inline-flex items-center gap-1` | 默认透明；hover `bg-hover`；选中 `bg-selected`；`rounded-lg`(8px)；无 outline | 标题用 mask 渐隐，不滚动 | `packages/ui/src/app-shell/SidePaneTabTrigger.tsx:149-160,244-252` |
| Side Pane 新增/总览按钮 | `size-7` | 左组第一枚为「标签总览」(`ChevronsDown`)，溢出时右组出现「+」 | ghost | — | `packages/ui/src/app-shell/SidePaneTabOverview.tsx:144-154`、`packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:734-750,1109,1125-1128` |
| Side Pane 空态 launcher | 内容区满铺 | `flex flex-col`；`px-7 py-6`；标题 `text-ui-xl`；双列 `@min-[36rem]` | `bg-background` | 内层 `overflow-y-auto` | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:829-880` |
| 行内窗控（Win/Linux） | 3 × `size-7`(28px)，`gap-0.5`(2px)，图标 16px | `flex items-center`，位于 Header 操作组末尾或 Side Pane tab 条右组 | ghost；关闭 hover `bg-destructive text-destructive-foreground`；最大化为还原图标 | — | `packages/ui/src/DesktopWindowControls.tsx:53-77` |
| 全页覆盖层窗控 | 容器 `h-12`、`right-1 top-1`、`px-2`、`z-30` | `absolute`，仅 Windows/Linux 显示 | 透明 | — | `packages/ui/src/DesktopOverlayWindowControls.tsx:6` |
| 启动态 | 满屏居中；`gap-6`(24px)；logo 96×96（`size-24 rounded-3xl`） | `flex flex-col items-center justify-center` | `bg-background text-foreground` | 无 | `packages/ui/src/root/RootStartupLoading.tsx:15,40-43`、`packages/ui/src/Root.tsx:1532-1545` |

### 3.1 圆角 / 留白 / 指示线推导值

| 平台 | `--workspace-panel-radius` | 桌面外沿留白 | `--workspace-resize-handle-inset` | 源码 |
| --- | --- | --- | --- | --- |
| Windows | 6px（`rounded-md`；不支持原生圆角时 `rounded-l-md`） | 6px（右/下/顶部留白、侧栏收起左留白） | 12px（6 + 6） | `packages/ui/src/app-shell/workspaceShellWindowChrome.ts:15-31,47-62`、`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:493-508,2759` |
| macOS Sequoia(15) 及更早 / 版本未知 | 6px | 4px | 10px（6 + 4） | `packages/ui/src/app-shell/workspaceShellWindowChrome.ts:20-31` |
| macOS Tahoe(26)+ | 12px | 4px | 16px（12 + 4） | `packages/ui/src/app-shell/workspaceShellWindowChrome.ts:23,30` |
| Linux | 12px（`rounded-xl`） | 4px | 16px | `packages/ui/src/app-shell/workspaceShellWindowChrome.ts:41`、`DESIGN.md:250` |
| Web / 手机 | 12px（x 方向不套桌面留白） | 0 | 16px（未显示把手） | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:496,2759` |

- 面板内部圆角与布局外框分级：布局外框（窗口 shell / 留白条 / 分隔条）不计入内容圆角层级（`DESIGN.md:377-379`、`docs/design/workspace-independent-panels.md:36`）。
- Windows 工作区与设置页统一 6px；Linux 主面板 12px、窗口 shell 16px（`DESIGN.md:250`、`docs/design/workspace-independent-panels.md:7,13-17`）。

### 3.2 关键 CSS 变量（运行时注入在 shell 根节点）

| 变量 | 含义 | 值 | 源码 |
| --- | --- | --- | --- |
| `--workspace-sidebar-panel-width` | 侧栏实际占位 | 展开=用户宽度；收起=4px（Windows 6px，Web 0） | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:508,1391-1393` |
| `--workspace-sidebar-width` | 侧栏用户宽度（持久化值） | 264..50% 容器 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:1394` |
| `--workspace-panel-radius` | 面板圆角 | 6 / 6 / 12 / 12（见上表） | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:1395` |
| `--workspace-resize-handle-inset` | 指示线端点内缩 | 10 / 12 / 16 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:1396` |
| `--side-pane-content-width` | 开关动画期间锁定内容宽 | 过渡时临时设置 | `packages/ui/src/app-shell/useAnimatedResizablePanel.ts:80-83` |
| `--web-remote-navigation-height` | 手机远控顶部导航高度 | 运行时 px | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:1378-1385` |
| `--windows-caption-controls-right-inset` | Windows 原生控制区预留 | 固定 136px | `packages/ui/src/windowCaptionControls.ts:3-22` |
| `--windows-caption-control-width` | 三等分宽度（旧 caption 菜单用） | `136px / 3` | `packages/ui/src/windowCaptionControls.ts:20-21` |

### 3.3 层级（z-index）汇总

| 层 | z-index | 说明 | 源码 |
| --- | --- | --- | --- |
| HTML 启动壳 `#loading` | `2147483647` | 在 React 首帧前覆盖整页 | `packages/desktop/src/renderer/index.html:25-33` |
| 设置页覆盖层 | `z-10` | 覆盖工作区，底层保留几何 | `packages/ui/src/root/RootWorkspaceContent.tsx:196-202` |
| 面板拖动把手 | `z-10` | ResizableHandle | `packages/ui/src/components/ui/resizable.tsx:94` |
| Side Pane 内容 / 空态 | `z-10` | tab 内容与 launcher | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:1194,1146-1147` |
| 左上浮层 | `z-20` | DesktopTopOverlay | `packages/ui/src/DesktopTopOverlay.tsx:109` |
| 完整视图宿主播 | `z-30`（`fixed`） | 对话宿主，浮在面板外框与插件停靠层之上 | `packages/ui/src/side-pane-full-view/ConversationHost.tsx:429-433`、`docs/ui/side-pane-full-view.md:39` |
| 覆盖层窗控 | `z-30` | 欢迎页/内嵌网页 | `packages/ui/src/DesktopOverlayWindowControls.tsx:6` |
| 完整视图面板外框 | `z-0`（`absolute inset-0`） | 只建立层叠上下文，不抬高 | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:984` |
| Web 远控切换遮罩 | `z-40` | 跨工作区点击任务时的 loading | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:3190-3203` |
| Draft 拖拽遮罩 | `z-40` | Header 内文件 drop 遮罩 | `packages/ui/src/WorkspaceHeader.tsx:167-175` |
| 菜单 / Tooltip / Toast | `z-[60]` / `z-50` / `z-[9999]` | 见 `00-design-tokens.md` 5.2 | — |

---

## 4. 组件树与关键伪代码

### 4.1 DOM / 组件树

```text
DesktopWindowFrame                                  packages/ui/src/DesktopWindowFrame.tsx:30-48
└─ div.relative.flex-1.min-h-0.w-full
   └─ (RootShell) div.relative.h-dvh                packages/ui/src/root/RootShell.tsx:11
      └─ RootWorkspaceContent > App > WorkspaceShellLayout
         └─ div[data-workspace-shell] flex row      packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2655-2665
            ├─ div#sidebar [data-workspace-sidebar-panel]      (264px / 4-6px 收起)
            │   └─ aside > ScopedErrorBoundary > WorkspaceSidebar（project-sidebar）
            ├─ div[role=separator][data-testid=resizable-handle] (4px)
            ├─ span[data-sidebar-divider-extension]
            ├─ div#content flex-col  (pr/pb 4|6px)
            │   ├─ div 顶部拖拽条 (h-1 | h-1.5)
            │   ├─ ResizablePanelGroup#workspace-body-layout
            │   │   ├─ ResizablePanel#conversation-column (52% / min 360)
            │   │   │   └─ SidePaneFullViewConversationHost
            │   │   │      └─ ResizablePanelGroup(vertical)
            │   │   │         ├─ ResizablePanel#conversation (min 35%)
            │   │   │         │   └─ section[data-workspace-conversation-frame]
            │   │   │         │      ├─ WorkspaceHeader (h-12)  ← 仅非完整视图
            │   │   │         │      └─ <main> 会话 / automations / plugin-store
            │   │   │         ├─ ResizableHandle (terminal, 4px)
            │   │   │         └─ AnimatedTerminalPanel
            │   │   │            └─ ResizablePanel#terminal > div[data-workspace-terminal-frame]
            │   │   └─ AnimatedSidePanePanel
            │   │      ├─ ResizableHandle (3px)
            │   │      └─ ResizablePanel#browser > div[data-workspace-side-frame]
            │   │         └─ Tabs
            │   │            ├─ TabsList (h-12 tab 条)
            │   │            └─ 内容 slot [data-side-pane-content-slot]
            │   └─ DesktopTopOverlay (absolute z-20)
            └─ (Web 远控) 切换遮罩 z-40
```

### 4.2 外壳骨架伪代码（结构，不复制源码）

```tsx
// packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2647-2665（简化）
<div data-workspace-shell style={cssVars} className="relative flex h-full min-h-0 w-full overflow-hidden">
  <div id="sidebar" className="w-[var(--workspace-sidebar-panel-width)] max-w-[50%] flex-none
        overflow-hidden duration-200 ease-out transition-[width,opacity]">…</div>
  <div role="separator" className="w-1 …" />           // 4px 热区 + 2px 指示线
  <div id="content" className="flex min-w-[320px] flex-1 flex-col pr-1 pb-1">  // Win: pr-1.5 pb-1.5
    <div className="w-full [app-region:drag] h-1" />  // Win: h-1.5
    <ResizablePanelGroup layoutId="workspace-body-layout">
      <ResizablePanel id="conversation-column" minSize="360px" defaultSize={sidePane ? "52%" : undefined}>
        <ResizablePanelGroup orientation="vertical">
          <ResizablePanel id="conversation" minSize="35%">…header + main…</ResizablePanel>
          <AnimatedTerminalPanel … />
        </ResizablePanelGroup>
      </ResizablePanel>
      <AnimatedSidePanePanel … />
    </ResizablePanelGroup>
  </div>
  <DesktopTopOverlay … />
</div>
```

CSS 变量注入（`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:1387-1406`）：

```ts
style = {
  "--workspace-sidebar-panel-width": `${visible ? widthPx : collapsedWidthPx}px`,
  "--workspace-sidebar-width": `${widthPx}px`,
  "--workspace-panel-radius": `${radiusPx}px`,          // 6(Windows/mac≤15) / 12(mac26+/Linux/Web)
  "--workspace-resize-handle-inset": `${radiusPx + 4}px`, // Windows +6
}
```

---

## 5. 逐组件说明

### 5.1 `DesktopWindowFrame`（窗口壳）

| 项 | 内容 |
| --- | --- |
| 位置 | 最外层，包住整个工作区；`data-desktop-window-frame="true"` |
| 内容 | 无自有 header/标题文字；`title` 参数传 `ZCode / <workspace 叶子名>` 但未渲染（`_title`） |
| 功能 | 视口高度、裁切、平台根背景、Linux 外沿圆角 |
| 状态 | 无内部状态；纯 props（`isDesktop/isMacDesktop/isWindowsDesktop`） |
| 交互 | 无；拖拽能力由内部 `[app-region:drag]` 区域提供 |
| 源码 | `packages/ui/src/DesktopWindowFrame.tsx:4-50` |

> `showHeader` 参数同样未被使用（`_showHeader`），窗口内没有统一标题栏组件；标题栏由各区域自己的 drag 区拼成。

### 5.2 `DesktopTopOverlay`（左上角浮层）

| 项 | 内容 |
| --- | --- |
| 位置 | `absolute left-0 top-0`，覆盖侧栏顶部 48px 区域；侧栏可见时容器宽度 = 侧栏宽度 |
| 内容顺序 | ① 侧栏开关（Win/Linux 用「logo 与 `PanelLeftClose/Open` 交叉淡入」按钮；mac 直接显示 `PanelLeftClose/Open`）② 任务后退 `ArrowLeft` ③ 任务前进 `ArrowRight` ④ 新建任务 `MessageCirclePlus`（仅侧栏收起时显示，宽 28px、淡入淡出）⑤ 更新状态按钮 `UpdateStatusButton` |
| i18n | `workspaceSidebar.toggleSidebar`（切换侧边栏）、`taskNav.back/forward`（后退/前进）、`sidebar.newTask`（新建任务）、`updateReady.*` |
| 功能 | 侧栏开关、任务历史导航、新建任务、更新入口 |
| 状态 | `isSidebarVisible` 决定图标与新建按钮；`canTaskNavBack/Forward` 决定禁用；hover logo 交叉淡出（`group-hover:opacity-0`） |
| 交互 | 全部 `[app-region:no-drag]`；`ControlHintTooltip` 显示标题 + 快捷键；容器整体 `pointer-events-none`，内部 `pointer-events-auto` |
| 源码 | `packages/ui/src/DesktopTopOverlay.tsx:104-228`、`packages/ui/src/DesktopTopOverlayActionButton.tsx:19-53` |

平台定位：

| 平台 | 容器 | 内层 |
| --- | --- | --- |
| Windows | `top-1.5`(6px) + `mt-px`(1px) | `h-12`、`pl-3`(12px) + `ml-px`；`padding-right: var(--windows-caption-controls-right-inset)`(136px) |
| Linux | `top-1`(4px) + `mt-px` | 同上 |
| macOS（窗口态） | `h-14` | `padding-left` = 平台红绿灯安全区（默认 96px，`getWindowControlsOverlayMetrics` 可覆盖）；`pt-1` |
| macOS（全屏） | `h-14` | `pl-3/pl-5 + pt-1`，不再留红绿灯区 |
| iOS/Web/手机 | `h-14`（容器） | 内层无固定高度（内容按钮 28px 自然撑开），无平台 padding |

源码：`packages/ui/src/DesktopTopOverlay.tsx:81-102,110-128`、`packages/ui/src/app-shell/useAppChromeState.ts:7-40`。

### 5.3 `DesktopWindowControls` / `DesktopOverlayWindowControls`

| 项 | 内容 |
| --- | --- |
| 内容 | 最小化 `MinusIcon`、最大化/还原 `WindowMaximizeIcon/WindowRestoreIcon`、关闭 `XIcon` |
| 尺寸 | 3 × `size-7`(28px)，`gap-0.5`(2px)，图标 `size-4`(16px) |
| 样式 | ghost；关闭按钮 hover `bg-destructive text-destructive-foreground`，其余 `bg-hover` |
| 状态 | `maximized` 由 `platform.getDesktopWindowChromeState()` 初值 + `onDesktopWindowChromeStateChanged` 事件维护（事件优先，晚到初值不覆盖） |
| 交互 | `platform.executeDesktopCommand(DesktopCommandIds.MinimizeWindow / ToggleMaximizeWindow / CloseWindow)` |
| 位置 A | 工作区 Header 操作组末尾：仅 `showWindowControls && !isSidePaneOpen`（Win/Linux） |
| 位置 B | Side Pane tab 条右组：`showWindowControls && !mobileOverlay`（Win/Linux），与「完整视图」「收起面板」同组 |
| 位置 C | 欢迎页 / 内嵌网页：`DesktopOverlayWindowControls` 提供 `absolute right-1 top-1 z-30 h-12 px-2` 容器 |
| 源码 | `packages/ui/src/DesktopWindowControls.tsx:10-79`、`packages/ui/src/WorkspaceHeaderSections/WorkspaceHeaderActionSection.tsx:83`、`packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:811-828`、`packages/ui/src/DesktopOverlayWindowControls.tsx:4-9`、`packages/ui/src/windowCaptionControls.ts:3-27` |

### 5.4 `WindowsCaptionMenuButton` / `WindowsTopLeftLogo`（当前工作区未启用）

| 组件 | 现状 | 证据 |
| --- | --- | --- |
| `WindowsCaptionMenuButton` | **死代码**：全仓库只有定义文件自身引用，`WorkspaceHeader` / `WorkspaceShellLayout` / 设置页都没有导入；`docs/ui/windows-titlebar-menu.md`、`docs/ui/windows-caption-menu-button.md` 描述的「合并菜单按钮」在当前源码里不存在 | `grep -rn "WindowsCaptionMenuButton" packages apps` 仅命中 `packages/ui/src/WindowsCaptionMenuButton.tsx:34` 与一处注释 |
| `WindowsTopLeftLogo` | 仅设置页使用（`packages/ui/src/SettingsPage.tsx:1497`），工作区外壳不用 | `packages/ui/src/SettingsPage.tsx:118,1497` |
| 对复刻的含义 | 顶部左侧只需要第 5.2 节的浮层；不需要复刻 caption 下拉菜单 | — |

### 5.5 `Root` / `RootShell` / `RootStartupLoading`（启动态层级）

| 项 | 内容 |
| --- | --- |
| `RootShell` | `div.relative.h-dvh`，承载主内容 + 五个全局宿主：`CuaPermissionObservationAttachment`、`AlertDialogHost`、`ConfirmDialogHost`、`PluginUiFollowUpDialogHost`、`PluginUiBackgroundHost`（`packages/ui/src/root/RootShell.tsx:7-19`） |
| 启动门禁 | `isStartupRenderBlocked = shouldShowRootStartupLoading(...)` → 返回 `RootShell > RootStartupLoading`（外加模型选择错误、安全 bridge、远程连接/目录浏览器弹窗） （`packages/ui/src/Root.tsx:1532-1545`） |
| 启动画面 | `flex h-full min-h-dvh flex-col items-center justify-center gap-6 bg-background text-foreground`；`role=status aria-busy`；logo `size-24 rounded-3xl`，深色渐变底 + 1px 白 10% 描边（`packages/ui/src/root/RootStartupLoading.tsx:10-51`） |
| 标题栏用的小 logo | 同一组件的 `size="titlebar"`：`size-5 rounded`（20px，4px 圆角）+ `before:border-white/20`（`packages/ui/src/root/RootStartupLoading.tsx:36-44`） |
| 数据库阶段 | 业务 Root 之前还有一层 `GlobalDatabaseStartupLoading`（`packages/desktop/src/renderer/src/main.tsx:171-195`），布局同样是整页；HTML `#loading` 在 React ready 后 500ms 移除（`packages/desktop/src/renderer/index.html:25-33,145-150`） |
| 正常态 | `RootShell > OccupationOnboarding > RemoteWorkspaceControllerProvider > RemoteProjectPresentationProvider > RootWorkspaceContent`（`packages/ui/src/Root.tsx:1607-1691`） |
| 设置页 | 覆盖层而非替换：`absolute inset-0 z-10`；底层 `inert` + `opacity-0 pointer-events-none`（`packages/ui/src/root/RootWorkspaceContent.tsx:113-118,196-221`） |

### 5.6 `WorkspaceShellLayout` 各区域

| 子区域 | 说明 | 源码 |
| --- | --- | --- |
| Sidebar 槽 | `w-[var(--workspace-sidebar-panel-width)] max-w-[50%] flex-none overflow-hidden duration-200 ease-out transition-[width,opacity]`；隐藏时 `pointer-events-none opacity-0`；拖动中通过 `data-[workspace-sidebar-resizing=true]:transition-opacity` 关掉宽度过渡 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2667-2688` |
| Sidebar 内容 | 外层 `aside` 保留挂载（收起不卸载），`aria-hidden` 跟随可见性 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2691-2715` |
| 侧栏把手 | 指针捕获 + `aria-valuemin=264` / `aria-valuenow`；键盘 Left/Right ±16、Home=264、End=50% | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2718-2741,1122-1155` |
| 内容区 | `#content`，`min-w-[320px]`，`pr/pb` 平台留白，顶部 drag 条 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2754-2768` |
| 会话 / Side Pane 分栏 | `ResizablePanelGroup#workspace-body-layout`；`WORKSPACE_BODY_PANEL_IDS = ["conversation-column","browser"]`；完整视图时加 `relative` 供面板 `absolute inset-0` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:163,2769-2781` |
| 会话列 | 纵向组 `orientation="vertical"`，`WORKSPACE_CONVERSATION_PANEL_IDS = ["conversation","terminal"]` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:164,2802-2807` |
| 会话外框 | `section[data-workspace-conversation-frame]`，圆角/边框两套分支（Side Pane 开时用 `--workspace-panel-radius`，关时用 `resolveWorkspaceShellWindowChromeClass`） | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2813-2835` |
| Header | 仅 `shouldRenderWorkspaceHeader && !isFullView`；完整视图由 Side Pane tab 条取代 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2837-2902`、`docs/ui/side-pane-full-view.md:35` |
| 主内容 | automations / plugin-store / chat 三分支；chat 分支里还有 worktree 创建视图覆盖层 `absolute inset-0 z-10` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2935-3113` |
| 终端 | `AnimatedTerminalPanel`，只在非 automations/plugin-store 或远控时渲染 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:3117-3145` |
| Side Pane | `sidePanePanel` 在 `conversation-column` 之后、同一 Group 内（保持 Browser Guest 与主视图路由解耦） | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:3149-3152` |
| 浮层 | `ScopedErrorBoundary scope="desktop-top-overlay"` 包 `DesktopTopOverlay` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:3154-3188` |

派生判定（复刻时必须一致）：

| 判定 | 规则 | 源码 |
| --- | --- | --- |
| `hasDesktopPanelInset` | `isMacDesktop \|\| isWindowsDesktop \|\| isLinuxDesktop` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:496` |
| `usesInlineWindowControls` | Windows 或 Linux | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:497` |
| `collapsedSidebarWidthPx` | 桌面：Windows 6，其余 4；非桌面 0 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:508` |
| `shouldRenderWorkspaceHeader` | 主视图不是 automations/plugin-store 且（有 activeTask 或桌面端） | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2313-2316` |
| `isFullView` | `workspaceMainView === "chat"` 且 fullViewController 有记录 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:811-821` |
| `simplifyHeaderForNarrowRemote` | 远控壳且视口 `< 767px` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:139,872` |
| 顶部「新建任务」按钮 | `showTopOverlayNewTaskButton = !isSidebarVisible` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:873` |

### 5.7 `WorkspaceHeader` + `WorkspaceHeaderSections`

| 项 | 内容 |
| --- | --- |
| 结构 | `header h-12`（`data-workspace-header-variant="draft\|task"`）> `div.flex.p-2.gap-2 [app-region:drag]` > 左标题区 + 右操作区 |
| 左标题区 | 工作区图标按钮（本地 `Folder`，worktree `FolderGit2`，远端 `RemoteConnectionStateIcon`；ghost，`icon-md`/`icon-sm`）→ 任务标题 `h1`（`min-w-12 max-w-100`=48..400px，`font-semibold text-ui-base`，窄容器 30vw/22vw 递减）→ 「更多」`Ellipsis` 菜单 |
| 工作区信息 | 图标按钮 hover/聚焦/触屏点按打开 `ControlHintTooltip` 卡片（`w-72`、`p-3`、`rounded-lg`）：名称 + 路径（`text-ui-sm`）+ 最近活动 + 分支（分隔线 `border-border/50`）；非 Git 不显示分支 |
| 右操作区 | `WorkspaceEditorButtonGroup`（task 态）→ `ConversationShareMenu`（登录 + 桌面 + 非远控）→ `WorkspaceHelpMenuButton`（`CircleHelpIcon`）→ `WorkspaceTerminalToggleButton`（`SquareTerminalIcon`，office 模式隐藏）→ `WorkspaceSidePaneToggleButton`（`PanelRightOpen/Close`，面板开时**不渲染**）→ `DesktopWindowControls`（Win/Linux 且面板关） |
| 激活态 | 终端 / 面板按钮选中时 `!bg-selected text-foreground` |
| 分隔线 | `border-b`：task `border-border/50`，draft `border-transparent`（Side Pane 展开时 draft 也保持透明） |
| 侧栏收起留白 | `resolveTopOverlayLeadingPaddingClass`：mac 窗口态 `pl-58`(232px)/有更新 `pl-66`(264px)；mac 全屏 `pl-38`(152)/`pl-48`(192)；其他平台 `pl-38`(152)/`pl-44`(176) |
| 源码 | `packages/ui/src/WorkspaceHeader.tsx:25-42,159-249`、`packages/ui/src/WorkspaceHeaderSections.tsx:361-536`、`packages/ui/src/WorkspaceHeaderSections/WorkspaceHeaderActionSection.tsx:33-84`、`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2837-2902` |

按钮细节：

| 按钮 | 图标 | i18n id | 尺寸 |
| --- | --- | --- | --- |
| Side Pane 开关 | `PanelRightOpen`（关）/ `PanelRightClose`（开） | `sidePane.togglePanel`、aria `sidePane.expand` / `sidePane.collapse` | `icon-md` 28px |
| 终端开关 | `SquareTerminalIcon` | `terminal.toggle`，快捷键 `toggleTerminal` | `icon-md` 28px |
| 帮助 | `CircleHelpIcon` | `workspaceHeader.help.menu`（帮助） | `icon-md` 28px |
| 分享 | `ConversationShareMenu` 自有图标 | — | 同组 `gap-0.5` |
| 更多 | `Ellipsis` | `common.more` | `icon-sm`/`icon-md` |

### 5.8 GitBranchSwitcher 在 Header 的落点（结论）

- **当前不在 `WorkspaceHeader` 里**。Header 只保留工作区图标 + 信息 tooltip（内含分支名），没有分支切换胶囊（`docs/design/workspace-independent-panels.md:48`、`packages/ui/src/WorkspaceHeaderSections.tsx:386-495`）。
- `GitBranchSwitcher` 的实际落点是 **草稿态 Composer 头部**：`ProjectComposerMenu` 内，`className="px-0 pt-0"`，`popoverClassName="w-72"`，`branchListClassName="max-h-48"`（`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:1958-1972`）。
- 任务态若要切换分支，使用 Git 面板 / Review 入口，不在窗口标题栏；复刻时不要把分支胶囊放回 Header。

### 5.9 Side Pane tab 条（外壳中的唯一 tab 条）

| 项 | 内容 |
| --- | --- |
| 左组 | `p-2`(8px) 容器内是「标签总览」按钮 `ChevronsDownIcon`（`icon-md`），点击打开 `Popover w-72 bg-menu`，内含搜索 + 打开/最近关闭 tab 列表 |
| 完整视图 | 左组后追加「对话」tab（`SidePaneFullViewConversationTab`，固定第一位、不可关闭、不可拖动、无「⋯」） |
| tab 容器 | `flex-1 min-w-0 overflow-x-auto !scrollbar-hide h-12`，两端按溢出方向加 16px mask；内层 `flex w-full gap-1 py-2.5` |
| tab | `flex-[1_1_9.75rem] min-w-15 max-w-39 h-7 rounded-lg`；内容 = 图标(`size-3.5`) + 标题 + 可选 diff 徽标（`text-ui-xs` 胶囊）；标题右端 `mask-image` 渐隐，不显示省略号 |
| 关闭按钮 | `icon-xs` `absolute right-1 top-1/2`；非选中时 `opacity-0 pointer-events-none`，tab hover/focus-within 才显现 |
| 右组 | `ml-auto flex h-full gap-1 px-2`：溢出时的「+」→ 完整视图按钮（`Maximize2`/`Minimize2`，`sidePane.fullView.enter\|exit`，`CmdOrCtrl+Shift+f`）→ 收起面板按钮 → Win/Linux 行内窗控 |
| 拖拽/排序 | 整条 `[app-region:drag]`；`button` 与 `[data-side-pane-tab-id]` 显式 `no-drag`；tab 支持 DnD 排序、中键关闭、右键菜单（关闭/关闭其他/全部关闭） |
| 内容区 | `[data-side-pane-content-slot]`：`relative min-h-0 flex-1 isolate`；完整视图且无 tab 时显示 launcher |
| 空态 | `px-7 py-6`，`max-w-3xl`，标题 `sidePane.openTab`（新标签页），条目含 files/browser/terminal/review/sites/selection-chat/developer-tools（按能力过滤） |
| 源码 | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:734-880,962-1148,1495-1561`、`packages/ui/src/app-shell/SidePaneTabTrigger.tsx:120-267`、`packages/ui/src/app-shell/SidePaneTabOverview.tsx:29-266` |

### 5.10 `AnimatedSidePanePanel` / `AnimatedTerminalPanel` / `useAnimatedResizablePanel`

| 组件 | 关键行为 | 源码 |
| --- | --- | --- |
| `AnimatedSidePanePanel` | 面板外框常驻挂载（收起只 `opacity-0`，Browser Guest 不丢）；可拖拽折叠只在显式关闭时允许（`collapsible={isDragCollapsible} = !isVisible`）；隐藏时 `disabled` 掉边缘 resize target，避免从边缘拖出；手机 `mobileOverlay` 分支用普通 `div` 而非 `ResizablePanel` | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:1500-1561` |
| `AnimatedTerminalPanel` | 首次展开后才渲染 `Terminal`（避免未用先建 PTY/xterm），之后收起只隐藏；`minSize=140px`、`maxSize=50%`、`defaultSize=0`；拖拽时把 `isPanelResizing` 传给终端做低频 resize | `packages/ui/src/app-shell/AnimatedTerminalPanel.tsx:36-40,59-66,103-120` |
| `useAnimatedResizablePanel` | `isVisible` 直接等于业务开关（不维护第二份状态）；展开 `panel.resize(expandedSize)` 或 `expand()`；收起记 `rememberExpandedSize` 再 `collapse()`；每次开关延迟一帧到 rAF 执行，避免库约束未注册时崩溃；宽度过渡 200ms 只作用于开关 | `packages/ui/src/app-shell/useAnimatedResizablePanel.ts:17-98,101-135` |
| 默认尺寸 | Side Pane `45%`；终端 `30%`；两者均 `rememberExpandedSize: true` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:844-867`、`packages/ui/src/app-shell/sidePaneLayout.ts:1-2` |

---

## 6. 交互与状态

### 6.1 拖拽改变宽度

| 区域 | 触发 | 过程 | 结束/持久化 | 源码 |
| --- | --- | --- | --- | --- |
| Sidebar | `pointerdown`（鼠标左键，仅可见时） | 记录 `containerWidth/pointerId/startWidth/startX`，`setPointerCapture`；`pointermove` 用 `startWidth + dx` 经 `clampWorkspaceSidebarWidth` 后**只写 CSS 变量**（避免每帧 React state） | `pointerup` 提交 state 并写 `localStorage["zcode:workspace-shell:sidebar-width-px"]`；`pointercancel` 不持久化 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:984-1120` |
| 会话 / Side Pane | `ResizableHandle`（3px） | `react-resizable-panels` 内部按比例分配；`layoutId="workspace-body-layout"` 自动持久化（`isUsableLayout` 校验 99<sum<101） | 布局写入 localStorage；关闭 Side Pane 后左列自然恢复 | `packages/ui/src/components/ui/resizable.tsx:30-72` |
| 会话 / 终端 | `ResizableHandle`（4px） | 同上，`layoutId="workspace-conversation-column-layout"` | 同上；`rememberExpandedSize` 记录收起前比例 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2802-2806`、`packages/ui/src/app-shell/useAnimatedResizablePanel.ts:67-74` |

Sidebar 宽度约束：`min=max(264, min(width, container*0.5))`，四舍五入到整数 px（`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:194-204`）。

### 6.2 双击重置

- **当前源码未实现**「双击拖动把手重置宽度」：`packages/ui/src/app-shell/WorkspaceShellLayout.tsx`、`packages/ui/src/app-shell/AnimatedSidePanePanel.tsx`、`packages/ui/src/app-shell/AnimatedTerminalPanel.tsx`、`packages/ui/src/lib/workspaceSidebarResizeState.ts` 中均无 `onDoubleClick` / `dblclick` 处理（grep 无命中）。
- 复刻时如需双击重置，属于超出原版的行为；建议只在文档标注「新增」而不是当成原版行为。

### 6.3 键盘调节

| 键 | 作用 | 条件 | 源码 |
| --- | --- | --- | --- |
| `ArrowLeft` | Sidebar 宽度 −16px | 把手聚焦且侧栏可见 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:1135-1137` |
| `ArrowRight` | Sidebar 宽度 +16px | 同上 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:1138-1140` |
| `Home` | 264px | 同上 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:1141-1142` |
| `End` | 容器宽 × 50% | 同上 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:1143-1144` |
| 其它 | 无 keydown 处理 | Side Pane / 终端把手未注册键盘尺寸调整（`react-resizable-panels` 默认可聚焦，但源码未绑定自定义步长） | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:1524-1533`、`packages/ui/src/app-shell/AnimatedTerminalPanel.tsx:91-102` |

### 6.4 自动折叠阈值

```
window.resize ──(debounce 300ms)──▶ 读 conversation panel 实际宽度
        │
        ├─ 完整视图生效? ──是──▶ 直接返回（对话列宽度不代表可见区）
        ├─ Side Pane 开 && width < 480 ──▶ 收起 Side Pane，下一帧再判断侧栏
        └─ 侧栏开 && width < 360 ──▶ 收起侧栏
```

- 只响应用户触发的 `window.resize`，不监听 conversation 自身 `ResizeObserver`（避免用户手动打开面板时被策略立刻关回去）。
- 只在变窄时触发；窗口放大后不自动恢复。
- Side Pane 自动收起只隐藏容器，不关闭 tab。
- 源码：`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:153,159-160,888-978`；规格 `docs/ui/workspace-resize-auto-collapse.md:9-14`。

### 6.5 显示 / 隐藏动画

| 对象 | 动画 | 源码 |
| --- | --- | --- |
| Sidebar | `transition-[width,opacity] duration-200 ease-out`；拖动期间只保留 opacity 过渡；`motion-reduce:transition-none` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2673` |
| Side Pane | `flex-grow` 过渡 200ms `ease-out`（临时加类）；内容宽度用 `--side-pane-content-width` 锁定；面板本身 `transition-opacity duration-200` | `packages/ui/src/app-shell/useAnimatedResizablePanel.ts:44-85,101-135`、`packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:1549` |
| 终端 | `transition-opacity duration-200 ease-out` | `packages/ui/src/app-shell/AnimatedTerminalPanel.tsx:117-120` |
| Side Pane tab 关闭按钮 | `opacity` 过渡；非选中时同时禁用指针 | `packages/ui/src/app-shell/SidePaneTabTrigger.tsx:174-178` |
| 左上浮层 logo | hover 时 logo `opacity-0` / 侧栏图标 `opacity-100`，`duration-150` | `packages/ui/src/DesktopTopOverlay.tsx:147-155` |
| 左上浮层新建按钮 | 仅淡入淡出（宽 28px ↔ 0，`duration-300`），不做宽度动画触发布局 | `packages/ui/src/DesktopTopOverlay.tsx:194-211` |
| 完整视图 | 对话宿主在 `left/top/width/height` 上 150ms 过渡，拖动时取消过渡 | `packages/ui/src/side-pane-full-view/ConversationHost.tsx:429-433` |

### 6.6 快捷键（`channel: "window"`）

| 命令 | 默认绑定 | 作用 | 源码 |
| --- | --- | --- | --- |
| `toggleSidebar` | `CmdOrCtrl+b` | 侧栏显隐 | `packages/shared/src/shortcutCommands.ts:71` |
| `toggleTerminal` | `CmdOrCtrl+j` | 终端显隐 | `packages/shared/src/shortcutCommands.ts:73` |
| `toggleSidePane` | `CmdOrCtrl+Alt+b` | Side Pane 显隐 | `packages/shared/src/shortcutCommands.ts:74` |
| `toggleSidePaneFullView` | `CmdOrCtrl+Shift+f` | 完整视图进出（仅桌面注册处理器） | `packages/shared/src/shortcutCommands.ts:75-76`、`docs/ui/side-pane-full-view.md:13-19` |
| `newTask` | `CmdOrCtrl+n` | 新建任务（落到最近 active workspace） | `packages/shared/src/shortcutCommands.ts:86` |
| `openWorkspace` | `CmdOrCtrl+o` | 打开工作区 | `packages/shared/src/shortcutCommands.ts:87` |

### 6.7 完整视图（Side Pane Full View）对外壳的影响

| 规则 | 说明 | 源码 |
| --- | --- | --- |
| Header 隐藏 | `!isFullView` 才渲染 `WorkspaceHeader`，tab 条成为内容区顶栏 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2837`、`docs/ui/side-pane-full-view.md:35` |
| 对话 tab | 固定在 tab 条第一位，聊天图标 + 任务标题（草稿 `taskList.untitled`=新任务），不可关/拖/更多 | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:1034-1041`、`docs/ui/side-pane-full-view.md:36` |
| 面板外框 | `absolute inset-0 z-0` 铺满整行；Group 加 `relative` | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:984`、`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2779` |
| 会话宿主 | `position: fixed`，`z-30`；对话 tab 时铺满 slot，面板 tab 时按吸附位置浮动 | `packages/ui/src/side-pane-full-view/ConversationHost.tsx:429-433`、`docs/ui/side-pane-full-view.md:47-69` |
| 拖动把手 | 完整视图中隐藏 | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:1524`（`isVisible && !fullView`） |
| 自动折叠 | 完整视图不参与自动收起 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:933-936` |

### 6.8 开关按钮与归属切换（Windows/Linux 窗控）

| 状态 | Header 中的窗控 | Side Pane tab 条中的窗控 | 源码 |
| --- | --- | --- | --- |
| Side Pane 收起 | 显示（Header 右端） | 不渲染 | `packages/ui/src/WorkspaceHeaderSections/WorkspaceHeaderActionSection.tsx:83` |
| Side Pane 展开 | 不渲染（Side Pane 按钮本身也不渲染） | 显示（右组最右） | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:811-828` |
| 手机远控 | 不渲染 | `mobileOverlay` 分支不渲染 | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:812` |

---

## 7. 平台差异与响应式

### 7.1 三平台窗口 chrome

| 平台 | 主进程窗口参数 | renderer 外壳表现 | 源码 |
| --- | --- | --- | --- |
| macOS | `titleBarStyle: "hidden"`、`trafficLightPosition`、`vibrancy: "under-window"`、透明底色 | 原生红绿灯；外壳 `bg-background-alt`；面板圆角 6/12 按版本；左浮层留红绿灯安全区（默认 96px）；无自绘窗控 | `packages/desktop/src/main/desktopWindowChrome.ts:140-153`、`packages/ui/src/DesktopWindowFrame.tsx:43`、`packages/ui/src/DesktopTopOverlay.tsx:90-93,126-127`、`packages/ui/src/app-shell/useAppChromeState.ts:7-40` |
| Windows | `frame: false`、`backgroundMaterial: "acrylic"`、透明底色 | 自绘窗控 28px；面板圆角 6px；外沿留白 6px；`supportsNativeRoundedCorners=false` 时面板 `rounded-l-md`（右侧直角）；最大化时仍保留完整圆角与边框 | `packages/desktop/src/main/desktopWindowChrome.ts:155-161`、`packages/ui/src/windowCaptionControls.ts:13-22`、`packages/ui/src/app-shell/workspaceShellWindowChrome.ts:47-62` |
| Linux | `frame: false`、`transparent: true`、`hasShadow: false` | 自绘窗控 28px；窗口 shell `rounded-[16px]` + `clip-path`（最大化归零，根类 `.window-maximized`）；面板 12px；外沿 4px | `packages/desktop/src/main/desktopWindowChrome.ts:163-174`、`packages/ui/src/DesktopWindowFrame.tsx:39-40`、`packages/ui/src/app-shell/useAppChromeState.ts:129-140` |
| Web / 手机 | 浏览器 | 无窗控；外沿 0；面板 12px；手机 `max-md` 堆叠 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:496,2664` |

补充事实：

- Windows/Linux 的 Header 内容区统一 `p-2`，窗口按钮组紧贴右侧。旧版「原生 caption 安全区 136px」只保留在 `DesktopTopOverlay` 的 padding 与 `packages/ui/src/windowCaptionControls.ts` 常量中；Header 自身不再为原生按钮预留（`docs/design/workspace-independent-panels.md:98,100`、`packages/ui/src/WorkspaceHeader.tsx:176-182`）。
- 平台类名：`platform-mac-desktop` / `platform-windows-desktop` / `platform-linux-desktop` / `platform-linux-window-maximized` 定义于 `packages/ui/src/styles.css:34-42`。
- macOS 字体平滑：`platform-mac-desktop.font-smoothing-enabled` 时才应用 `-webkit-font-smoothing: antialiased`（`packages/ui/src/styles.css:104-106`、`docs/ui/macos-font-smoothing.md:3`），不影响布局。

### 7.2 规格与源码的冲突（以源码为准）

| 规格说法 | 当前源码 | 结论 |
| --- | --- | --- |
| `docs/ui/workspace-layout.md:11-15`：侧栏显隐入口挂在 `packages/ui/src/App.tsx` 最外层 shell，绝对定位覆盖左上角、固定 `h-11` | 当前 `packages/ui/src/App.tsx` 不再渲染该入口，改由 `WorkspaceShellLayout` 内的 `DesktopTopOverlay` 渲染（`h-14` 容器、内层 28px 按钮、绝对定位 `left-0 top-0`）；视觉位置等价 | 源码为准；尺寸按 28px 按钮而不是 `h-11` |
| `docs/ui/workspace-layout.md:20-30`：上层双列「Conversation + Browser」，Browser 是独立列 | 代码里横向组只有 `conversation-column` 与 `browser` 两个 panel，但 `browser` 面板承载的是整个 **Side Pane**（所有 tab 类型），不是单独的 Browser 列 | 源码为准；复刻按「会话列 + Side Pane」 |
| `docs/ui/windows-titlebar-menu.md:12-14`：草稿态渲染轻量 `h-10` 标题栏 + 共享 Terminal/合并菜单 | 当前桌面草稿态直接渲染完整 `WorkspaceHeader variant="draft"`（`h-12`），且合并菜单组件未被引用 | 源码为准；草稿只裁剪 Header 内容，不另建轻量 header |
| 同上：合并菜单 `WindowsCaptionMenuButton` | 全仓库无引用（死代码） | 不复刻 |
| `docs/ui/windows-titlebar-menu.md:9`：主窗口 `titleBarStyle: "hidden" + titleBarOverlay` | 主窗口实际是 `frame: false` + 自绘窗控；`titleBarOverlay` 只出现在更新状态小窗 | 源码为准 |
| `docs/design/workspace-independent-panels.md:41`：窗控不保留独立悬浮层 | 与源码一致（`DesktopOverlayWindowControls` 只用于欢迎页 / 内嵌网页，不在工作区） | 一致 |

### 7.3 响应式（Web / 手机远控）

| 断点 / 条件 | 行为 | 源码 |
| --- | --- | --- |
| `isWebRemoteControlShell`（有 `webRemoteControlWorkspaceSwitcher`）且 `max-md`（<768px） | 外壳 `flex-col`：Sidebar 变为顶部面板（高 `--web-remote-navigation-height`），内容区在下 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:494,2664,2676-2685` |
| 同上，导航收起 | Sidebar 面板 `h-0 basis-0`，`overflow-clip` 保留挂载；`aside` `max-md:hidden` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2685,2697` |
| 导航展开/拖拽把手 | 顶部导航底边中央的 `GripHorizontal` 按钮（`absolute left-1/2 top-12 z-30`），拖动改高度 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2903-2934` |
| 手机远控 Side Pane | `max-md` 变成底部面板 `h-[min(45dvh,24rem)]`、全宽、上边框；或 `mobileOverlay` 抽屉 | `packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:1550-1554` |
| 手机远控 Sidebar 内边距 | 无设备头时 `max-md:pt-11` 给窗口拖拽区让位 | `packages/ui/src/project-sidebar/ProjectSidebarNavigation.tsx:37` |
| Sidebar 拖动把手 | 手机远控 `max-md:hidden`；分隔线延伸同样隐藏 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2738,2749` |
| 会话外框 | 手机 `max-md:rounded-none max-md:border-x-0 max-md:border-b-0` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2831-2832` |
| Header 简化 | `simplifyForNarrowRemote`：隐藏后退/前进与终端/帮助，标题 `max-md:max-w-[42vw]` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:872`、`packages/ui/src/WorkspaceHeaderSections.tsx:367,501`、`packages/ui/src/WorkspaceHeaderSections/WorkspaceHeaderActionSection.tsx:62-73` |
| 普通 Web（非远控） | 不做 `max-md` 堆叠；窗口外沿留白 0、圆角 12px | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:496,2664` |

---

## 8. mygo 复刻建议

> 目标 API：`/home/user/VSCode/mygo/ui/api_gen.go`、`/home/user/VSCode/mygo/ui/split.go`、`/home/user/VSCode/mygo/ui/context.go`；现有实现参考 `apps/zcode-go/internal/ui/chat.go:124-173`、`apps/zcode-go/internal/ui/components/sidebar.go:13`、`apps/zcode-go/internal/ui/components/theme.go`。窗口需 `mygo.WindowOptions{TitleBarStyle: mygo.TitleBarHidden}`（`apps/zcode-go/main.go:126-131`）。

### 8.1 分层落地顺序（P0）

1. **窗口 + 空壳**：`c.TitleBar()` 拿红绿灯/按钮安全区，`ui.Row` 铺满；左侧 sidebar 宽度、右侧内容区留白先用常量。
2. **三段式骨架**：`ui.SplitPercent`（Sidebar | 内容区）→ 内容区 `ui.SplitPercent`（会话列 | SidePane）→ 会话列 `ui.SplitVerticalPercent`（conversation | terminal）。
3. **面板外框**：`Background` + `Border(1)` + `Radius` + `Shadow`，内部 `Clip()`（原版类名写 0.5px，见 10.13；mygo 若支持亚像素再改 0.5）。
4. **Header / tab 条**：48px `Row`，`DragWindow()`，左右分组，按钮 28px。
5. **左上浮层**：`Absolute().Left(0).Top(0).ZIndex(20)` 的 `Row`；浮层容器本身不要标 `DragWindow()`，拖拽只留给它下面的 Header/tab 条等区域。
6. **启动态**：整页 `Column` 居中 + logo，最后接 `Root` 主壳。

### 8.2 骨架伪代码（Go / mygo）

```go
func (app *App) View(c *ui.Context) ui.Element {
    bar := c.TitleBar() // Height/Left/Right/Bottom（/home/user/VSCode/mygo/ui/context.go:428）

    return ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
        // 左：Sidebar，默认/最小 264；Split 只能保证 40 DIP，需自己 clamp
        ui.Split(c, &app.sidebarW, func() {
            app.sidebar(c) // 48px 顶部 DragWindow + 任务列表 Scroll
        }, func() {
            ui.Column(c).Grow(1).Padding(0, outerInset, outerInset, 0).Children(func() {
                ui.Row(c).Height(outerInset).DragWindow() // 顶部拖拽留白
                ui.SplitPercent(c, &app.convPct, func() {
                    ui.SplitVerticalPercent(c, &app.chatPct, func() {
                        ui.Column(c).Grow(1).Clip().Background(bg).Border(1, borderColor).
                            Radius(panelRadius).Children(func() {
                                app.header(c)          // h=48
                                app.chatArea(c)        // Grow(1)
                            })
                    }, func() { app.terminal(c) })
                }, func() { app.sidePane(c) })
            })
        })
        app.topOverlay(c) // Absolute().Left(0).Top(0).ZIndex(20)
    })
}
```

要点：

- `Split` 的 `*size` 单位是 DIP（`SplitPercent` 是 0–100）；用户拖动后它会被写回，**在每次 build 开头 clamp**：`if app.sidebarW < 264 { app.sidebarW = 264 }`，再按 `min(width, container*0.5)` 收紧上限。
- Sidebar 折叠/展开动画：mygo 有 `Transition`（`/home/user/VSCode/mygo/ui/transition.go`）与 `ElementTransition`；原版只做宽度 200ms + opacity，建议先做瞬时切换，动画放 P1。
- 双击重置：原版没有，但 mygo 自带 `SplitReset(264)`（`/home/user/VSCode/mygo/ui/split.go:41-60`），可直接用于 sidebar；终端 / Side Pane 要显式决定是否给。
- 间距：mygo `Padding(top, right, bottom, left)` 参数顺序见现有代码（`apps/zcode-go/internal/ui/chat.go:131` 用 `Padding(10, 20)` = 上下 10、左右 20）；外壳用 `Padding(0, inset, inset, 0)` 表达「右/下留白」。
- 圆角：`Radius(6)` / `Radius(12)`；只对上/下两侧圆角可用变参 `Radius(...)`（按角）或在本层用 `Clip`。
- 拖拽热区：mygo `Split` 自带手势，默认最小窗格 `Theme.Space(10)`=40 DIP、比 grip `Theme.Space(1.5)`≈6 DIP（`Spacing` 默认 4，`/home/user/VSCode/mygo/ui/theme.go:104-110`）；原版是 4px（sidebar/terminal）与 3px（side pane）**透明**热区 + 2px 指示线。建议先接受 mygo 默认，再在分隔条上叠一个窄 `Row` 做视觉（P1）。
- 顶部拖拽：`ui.Row(c).Height(4).DragWindow()`；Header/tab 条同样 `DragWindow()`；按钮只放在这些拖拽区内部、不要额外标 `DragWindow()`。
- 入口按钮：`ui.Button`/`ui.Toolbar` 做 ghost 风格需要自定义 `Background(ui.Transparent)` + hover；原版 28px 方钮、8px 圆角、16px 图标，先统一常量 `SidebarW=264`、`HeaderH=48`、`ControlSize=28`、`TabBarH=48`、`PanelRadius=12`。
- 侧栏背景：原版侧栏**没有背景色**，直接露出窗口根背景；Go 版若窗口有 vibrancy，按 `c.Vibrancy()` 决定是否给 Sidebar 上色（`api_gen.go:743` 文档示例）。
- 图标：mygo 用 `ui.Icon(c, *ui.SVG)`；原版是 Lucide 1.5 线宽。建议用 16px 线框 SVG 自绘侧栏/终端/面板图标，不要塞 emoji（现有 Go 版 `💬/📑` 属于待替换项）。

### 8.3 易错点

| 易错点 | 后果 | 正确做法 |
| --- | --- | --- |
| 把 workspace tab 条补到窗口顶部 | 与原生不一致，且会和 Side Pane tab 条混淆 | 不实现；工作区导航只在 Sidebar |
| 把 `browser` 当成第三列 | 宽度分配错误、Side Pane 其它 tab 无处显示 | 横向只有两列；browser 是 Side Pane 的 tab |
| 收起侧栏后左留白为 0 | 面板贴窗口边、圆角被裁 | 桌面收起态保留 4px（Windows 6px） |
| 拖拽中每帧 setState/重建整棵树 | 原版专门改为「拖拽只写 CSS 变量」，Go 版应只改 float 并让引擎重绘，不要重建状态机 | 分离「布局值」与「业务状态」 |
| 侧栏宽下限用百分比 | 原版下限是绝对 264px，上限才是 50% | 先 clamp 264，再 clamp 上限 |
| 面板边框宽度拍脑袋 | 原版会话/Side Pane 写的是 `border-[0.5px]`（终端 `border`=1px），但实际计算值未实测 | 先按 1px 实现并在代码注释标注差异，不要宣称 0.5px 已验证 |
| Windows 最大化时去掉圆角 | 原版现在保留完整圆角与四边边框（面板已有外沿留白） | 最大化仍用 6px + 四边边框 |
| 把窗控画进 Side Pane 内容区 | 原版在 tab 条右组 | 跟随 tab 条 |
| 忘记 `min-w-320px` 内容区 | 窗口缩小时侧栏把会话挤成 0 | 内容区最小 320px，触发自动收起 |

---

## 9. 相关规格文档索引

| 文档 | 用途 |
| --- | --- |
| `DESIGN.md:236-250,354-432,598` | 颜色用法、Linux 16px shell、间距基准、圆角层级、面板外框原则 |
| `docs/design/workspace-independent-panels.md` | 独立面板几何、平台留白/圆角、拖动指示线、窗控归属、Side Header 规则 |
| `docs/ui/workspace-layout.md` | 三段式布局意图（注意与源码的 Browser 列差异） |
| `docs/ui/workspace-header-structure.md` | Header 左右分区、草稿态裁剪 |
| `docs/ui/workspace-header-variants.md` | draft / task 同一组件、variant 切换 |
| `docs/ui/workspace-sidebar-navigation.md` | 侧栏导航语义、workspace/task 二级结构 |
| `docs/ui/workspace-resize-auto-collapse.md` | 480 / 360 自动折叠阈值与只收不放策略 |
| `docs/ui/side-pane-full-view.md` | 完整视图布局、宿主定位、z-index 边界 |
| `docs/ui/windows-titlebar-menu.md` | Windows 外沿与 DWM 规则（合并菜单部分已过时） |
| `docs/ui/windows-caption-menu-button.md` | 旧 caption 按钮规则（组件当前未启用） |
| `docs/ui/macos-font-smoothing.md` | macOS 字体平滑（不改变布局） |
| `apps/zcode-go/docs/ui-reference/00-design-tokens.md` | 颜色/字号/圆角/阴影/z-index token 总表 |
| `apps/zcode-go/docs/ui-reference/05-side-pane.md` | Side Pane 内部 tab 与内容 |
| `apps/zcode-go/docs/ui-reference/04-composer.md` | 会话输入区（会话列内部） |

---

## 10. 未确认项

1. **Side Pane 关闭时的 conversation 初始比例**：`defaultSize` 只在 Side Pane 可见时显式给 `"52%"`，关闭时为 `undefined`，实际值来自 `react-resizable-panels` 的 localStorage（`workspace-body-layout`）或库默认分配。仓库内没有写死「关闭时 60/40」之类的常量，**未确认**；复刻建议固定 100%（会话占满）。
2. **终端 tab 条内部几何**：`packages/ui/src/Terminal.tsx:281-347` 读到外壳 `p-3 pb-2`、tab 条 `h-7 gap-1`，但其 tab 宽度/关闭按钮/溢出规则未逐行展开，本文未覆盖，标 **未确认**。
3. **Side Pane 的 `captionControlsStyle`**：类型与渲染分支存在（`packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:372,1019`），但 `WorkspaceShellLayout` 从未传入，实际恒为 `undefined`；136px 原生控制区预留只在 `DesktopTopOverlay` 上生效。是否属于遗留参数，**未确认**。
4. **`WorkspaceHeader` 的 `reserveWindowControls` prop**：类型声明与调用处传了（`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2845`），但函数解构未包含该字段，实际未使用，**未确认**是否为清理遗漏。
5. **双击重置宽度**：源码无实现（grep `onDoubleClick|dblclick` 在相关文件无命中），因此不是原版行为；侧栏的「双击」若在产品中出现，**未确认**来源。
6. **Side Pane / 终端把手的键盘调整**：只有 Sidebar 绑定 Arrow/Home/End；其余把手依赖 `react-resizable-panels` 默认行为，**未确认**是否有可用步长。
7. **Windows 10（无原生圆角）**：`rounded-l-md` 分支已实现（`packages/ui/src/app-shell/workspaceShellWindowChrome.ts:53-57`），但「只收直角右侧两角」的真实像素表现未在本环境验证，**未确认**。
8. **macOS Tahoe 12px**：代码按 `macOSMajorVersion >= 26` 选择（`packages/ui/src/app-shell/workspaceShellWindowChrome.ts:23`），真机视觉未验证。
9. **Linux 最大化**：`window-maximized` 类由 renderer 打上（`packages/ui/src/app-shell/useAppChromeState.ts:129-140`），依赖主进程状态事件；窗口管理器差异（X11/Wayland）未验证。
10. **顶栏高度在不同主视图下是否一致**：automations / plugin-store 分支复用同一 `conversation-frame` 与 Header，但 `main` 内部没有 Header；由 `shouldRenderMainViewHeader` 统一控制（`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2313-2316`），视觉未逐页截图确认。
11. **移动端 `max-md` 的 45dvh 面板**：`min(45dvh,24rem)` 只在 `mobileStacked && !mobileOverlay` 生效（`packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:1552-1554`）；真实手机浏览器 dvh 行为未验证。
12. **`--radius-*` 像素值**：仓库未覆写 Tailwind 默认；6/8/12 来自 Tailwind v4 默认与 `docs/design/workspace-independent-panels.md:7` 的明文，详见 `00-design-tokens.md` 第 9 节第 1 条。
13. **面板边框计算宽度**：会话与 Side Pane 同时挂了 `border`（1px）与 `border-[0.5px]`（`packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2829`、`packages/ui/src/app-shell/AnimatedSidePanePanel.tsx:976`）。最终取哪个宽度取决于 Tailwind 生成 CSS 的顺序，本环境未构建、未用 CDP 实测，**未确认**；规格文字写的是「完整 1px 边框」（`docs/design/workspace-independent-panels.md:102`）。
