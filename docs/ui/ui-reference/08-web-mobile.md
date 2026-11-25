# 手机远控 Web UI（Web Remote Control Mobile Shell）

> 入口：`packages/web`（relay + bootstrap）→ `WorkspaceShellLayout` → `WebRemoteControlMobileShell` ｜
> 平台：手机浏览器（iOS Safari / Android Chrome / WebView），视口宽度 ≤767px ｜
> 复刻优先级：**P1**（能力本身 P0，但视觉只要求「任务列表页 + 聊天页 + 底部输入区」，无复杂动效）

本文只描述**已实现并可从源码验证**的布局。规格文档 `docs/web-remote-control/mobile-task-home-design.md`
与 `docs/ui/web-remote-control-mobile-task-timeline.md` 均已标记「已废弃」，凡与源码冲突处以源码为准并在
§1.4 逐条列出差异。

---

## 1. 职责与入口路径

### 1.1 调用链

| 层 | 文件 | 职责 | 源码 |
| --- | --- | --- | --- |
| Web 入口 | `packages/web/src/main.tsx` | relay token、device bootstrap、把 `webRemoteControlWorkspaceSwitcher` 注入 Root；无自有布局类名 | `packages/web/src/main.tsx:1584,1649,1693` |
| 全局样式 | `packages/web/src/styles.css` | 只有两行：`@import "@zcode/ui/styles.css"` + `@source "./**/*.{ts,tsx}"`，布局样式全部来自 UI 包 | `packages/web/src/styles.css:1-4` |
| Shell 判定 | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx` | `isWebRemoteControlShell = Boolean(webRemoteControlWorkspaceSwitcher)` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:494` |
| 手机断点 | 同上 | `WEB_REMOTE_CONTROL_MOBILE_QUERY = "(max-width: 767px)"`，`matchMedia` 同步到 `isWebRemoteControlMobileViewport` | `:139`,`:1171-1197`,`:547-549` |
| 两页壳 | `packages/ui/src/WebRemoteControlMobileShell.tsx` | `home` / `chat` 两页切换、移动 header、侧栏抽屉、切换/重连遮罩 | `packages/ui/src/WebRemoteControlMobileShell.tsx:148-278` |
| 任务首页 | `WorkspaceSidebar` → `ProjectSidebar` | 手机 home 与桌面侧栏共用同一组件，仅通过 `isWebRemoteControl` 收窄能力 | `WorkspaceShellLayout.tsx:2331-2407,2425` |
| 聊天页 | `V4ChatPane` → `SessionPane` | `compactForRemoteControl={true}`（以下简称 compact） | `WorkspaceShellLayout.tsx:2493-2642`、`packages/ui/src/v4/SessionPane.tsx:6649-6652,6831-6832` |

### 1.2 页面模型（源码事实）

```text
WebRemoteControlMobileShell (isMobileViewport = width <= 767)
  ├─ page "home"：<section data-mobile-page="home">  (WebRemoteControlMobileShell.tsx:164-166)
  │     └─ renderTaskHome() = renderWorkspaceSidebar() = <WorkspaceSidebar/>   (WorkspaceShellLayout.tsx:2425)
  └─ page "chat"：<section data-mobile-page="chat">  (WebRemoteControlMobileShell.tsx:168-242)
        ├─ 移动 header   h-11：返回 + "Task chat" + 主题菜单          (:172-188)
        ├─ renderChatHeader()：WorkspaceHeader（仅 task 变体时渲染）    (:189, WorkspaceShellLayout.tsx:2427-2509)
        ├─ <main data-mobile-chat-surface>：V4ChatPane（含底部 composer）
        ├─ side-pane 右侧覆盖抽屉（z-30）                              (:203-230)
        └─ chatOverlay（查找框，z-40）                                  (:231-240)
```

- 页面身份写入浏览器 history：`{ zcodeMobilePage: "chat" | "home" }`；刷新后按 `history.state` 恢复
  （`WebRemoteControlMobileShell.tsx:26-57,125-143`），`popstate` 直接决定页面（`:129-143`）。
- `initialNavigationIntent === "chat"`（例如扫码带 task）首次进入即落到 chat（`:43-57,120-123`）。
- 桌面树（`wideContent`）只在 **非手机视口** 渲染：`isMobileViewport ? 移动页 : children`（`:161,273-275`）。

### 1.3 远控边界（必须照抄的裁剪）

- 远控**不承载** Automations / 插件市场：`workspaceMainView` 为 `automations`/`plugin-store` 时被强制回落到
  `chat`（`WorkspaceShellLayout.tsx:1484-1493`）；两个主视图分支本身也带 `!isWebRemoteControlShell`
  （`:2494`,`:2541`）。
- 侧栏导航隐藏「自动化」「插件市场」以及扩展 `nav.primary` 槽位；设备行与「新建任务」保留
  （`packages/ui/src/project-sidebar/ProjectSidebarNavigation.tsx:40-80`）。
- Task 更多菜单在窄屏隐藏「在文件管理器中打开」「前往 Provider 配置」
  （`packages/ui/src/TaskActionMenuContent.tsx:144-156,193-208`，flag 来自
  `packages/ui/src/WorkspaceHeaderSections.tsx:572`）。
- WorkspaceHeader 动作区在窄屏只保留侧栏面板开关：帮助菜单、终端开关、分享入口都不渲染
  （`packages/ui/src/WorkspaceHeaderSections/WorkspaceHeaderActionSection.tsx:52-82`）。
- 顶栏任务导航（前/后按钮）在窄屏隐藏（`WorkspaceShellLayout.tsx:3186` `hideTaskNavigationButtons`）。
- 侧栏顶部 48px 拖拽留白在窄屏隐藏（`packages/ui/src/project-sidebar/index.tsx:244-246`）；无设备行时导航区用
  `max-md:pt-11`（44px）补回顶部占位（`ProjectSidebarNavigation.tsx:37`）。

### 1.4 规格与源码的已知冲突

| 规格描述 | 源码现状 | 结论 |
| --- | --- | --- |
| 手机 home 为专用 `WebRemoteControlMobileTaskHome`、workspace card 可展开 | 该组件已删除；home 直接是 `ProjectSidebar`（项目分组 / 置顶 / 搜索 / 视图菜单） | 以源码为准 |
| 顶栏返回按钮带 attention 数字角标 | 只有 `ArrowLeft` + `chatTitle` 文案，无角标 | 以源码为准 |
| 新建任务为右下角悬浮按钮 + 底部工作区选择弹层 | 侧栏顶部 `NewTaskButtonGroup`（h-8 ghost 行）+ 项目内新建 | 以源码为准（`packages/ui/src/NewTaskButtonGroup.tsx:1-49`） |
| 手机端隐藏 `attention` 独立分区 | 源码无 attention 分区逻辑 | 一致（源码无该功能） |
| 顶部导航抽屉：拖动把手控制 `--web-remote-navigation-height` | 代码存在，但只挂在 `wideContent` 上；≤767px 时 `wideContent` 不渲染，≥768px 时 `max-md:` 不命中 | 见 §2.3「历史分支」，mygo 不必实现 |

---

## 2. 线框图（360~430px 宽）

### 2.1 任务首页（home）

```text
┌──────────────────────────────────┐ 430px
│ ▣  MacBook Pro            ⇅      │ 32px  WebRemoteControlDeviceHeader (仅 relay v2 有 deviceNavigation)
│ ✚  新建任务              ⌘N      │ 32px  NewTaskButtonGroup
│ 任务列表                  🔍  ☰   │ ~32px ProjectSidebarListHeader
├──────────────────────────────────┤  ← 1px border (border-border/50)
│ 已置顶                           │  ProjectTaskRows kind="pinned" (最多 20 行，可展开)
│  • 修一下登录超时          12:30  │  单行约 28px（py-1 + 20px 标题行），行高由内容决定
│ 项目 A                       ⌄   │  ProjectNode 折叠头
│  • ● 重构 composer      2 分钟前  │  TaskListItem: 16px 状态槽 + 单行标题
│  •      设计稿走查       昨天     │
│ 项目 B                       ⌄   │
│  …（本页整体纵向滚动）            │
└──────────────────────────────────┘
```

### 2.2 聊天页（chat）

```text
┌──────────────────────────────────┐ 430px
│ ‹   任务聊天                  🎨 │ 44px  h-11 bg-header border-b（返回 / 标题 / 主题菜单）
├──────────────────────────────────┤
│ 标题…                     ▣      │ 48px  WorkspaceHeader h-12（仅 activeTaskId 存在时）
├──────────────────────────────────┤
│                                  │
│  会话时间线（flex-1 内滚）        │  overflow-y-auto, scrollbar-gutter:stable both edges
│                                  │
│                                  │
│ ┌──────────────────────────────┐ │
│ │ 输入框（16px 字号）           │ │ sticky bottom-0, z-20, px-2
│ │ [项目][权限][模型][思考] ↑    │ │ composer dock
│ └──────────────────────────────┘ │
└──────────────────────────────────┘
```

### 2.3 侧栏抽屉与浮层（chat 页内）

```text
┌──────────────────────────────────┐
│  chat 内容（被 inert，禁交互）    │
│                        ┌────────┐│  side-pane: w = min(88vw, 28rem)
│   scrim                │ 面板内容││  top-0 right-0 h-full border-l shadow-2xl
│   bg-background/60     │        ││  translate-x-0 / translate-x-full, 200ms ease-out
│                        └────────┘│
└──────────────────────────────────┘
```

### 2.4 历史分支（源码保留但当前宽度下不可达）

```text
Shell（远控）  max-md 堆叠分支：
┌──────────────────────────────────┐
│ 侧栏 panel：h = --web-remote-navigation-height（默认 min(vh*0.5-48, 352)）
│  border-b bg-sidebar             │
├──────────────────────────────────┤
│ content（conversation-column）   │
└──────────────────────────────────┘
     ▲ 顶部中央 GripHorizontal 把手：absolute top-12/0, size-7 (icon-md)
```

`WorkspaceShellLayout.tsx:2664,2683-2686,2738,2749,2761,2774,2789,2831-2832,2903-2934` 实现了上图的
`max-md:flex-col` 堆叠、`--web-remote-navigation-height` 高度变量与拖动把手；但该 DOM 位于 `wideContent`，
而 `WebRemoteControlMobileShell` 在 ≤767px 只渲染移动两页、≥768px 又让 `max-md:` 不命中
（`WebRemoteControlMobileShell.tsx:161,273-275`）。**静态推断：该抽屉在当前源码下不会出现在任何宽度**；
未做运行时验证（见 §10）。

---

## 3. 尺寸与样式表

| 区域 | 尺寸/约束 | 背景/边框/圆角 | 滚动 | 源码 |
| --- | --- | --- | --- | --- |
| 根节点 | `height: 100dvh; overflow: hidden` | — | 无（内部各自滚动） | `packages/ui/src/styles.css:124-129` |
| 手机外壳根 | `h-full min-h-0 min-w-0 flex flex-col` | `bg-background` | 无 | `WebRemoteControlMobileShell.tsx:162` |
| home 页 | `h-full min-h-0 min-w-0 flex-col` | — | 列表区滚动 | `:164` |
| chat 页 | 同上 + `bg-background text-foreground` | — | 内容区滚动 | `:169` |
| 移动 header | 固定 `h-11`（44px），`px-2`，`gap-2` | `border-b border-border`、`bg-header` | — | `:172` |
| header 返回按钮 | ghost `size="icon-sm"` → 24×24，图标 `size-4` | 透明，hover `bg-hover` | — | `:173-183` |
| header 标题 | `flex-1 truncate text-ui-base font-medium` | — | 截断 | `:184-186` |
| 主题菜单 | ghost `icon-sm`（24×24），`Palette` 16px | 下拉 `w-48` | — | `WebRemoteControlThemeMenu.tsx:19-54` |
| WorkspaceHeader | `h-12`（48px），`p-2`，`gap-2` | `border-b border-border/50`（task）/ `border-transparent`（draft） | — | `packages/ui/src/WorkspaceHeader.tsx:158-182` |
| 聊天主区 | `flex-1 min-h-0 flex-col overflow-hidden` | — | 由时间线滚动 | `WebRemoteControlMobileShell.tsx:190-202` |
| 侧栏抽屉容器 | 覆盖 `absolute inset-0 z-30` | `transition-opacity 200ms` | — | `:203-211` |
| 抽屉遮罩 | `absolute inset-0` | `bg-background/60 backdrop-blur-[1px]` | — | `:212-217` |
| 抽屉面板 | `w-[min(88vw,28rem)] max-w-full h-full` | `border-l border-border bg-background shadow-2xl`，`duration-200 ease-out` | 面板内自滚 | `:218-228` |
| chatOverlay | `pointer-events-none absolute inset-0 z-40` | — | — | `:231-240` |
| 切换遮罩 | `absolute inset-0 z-40` 居中 | `bg-background/72 backdrop-blur-[1px]`；卡片 `rounded-lg border bg-card px-3 py-2` | — | `:245-256` |
| 重连胶囊 | `top-3 left-1/2 -translate-x-1/2 z-50`，`max-w-[calc(100vw-1.5rem)]` | `rounded-lg border border-border bg-toast px-3 py-2 shadow-lg` | — | `:257-271` |
| 时间线滚动区 | `flex-1 min-h-0 overflow-x-hidden overflow-y-auto`，`scrollbar-gutter:stable both-edges` | — | 纵向；横向裁切 | `packages/ui/src/v4/ConversationTimeline.tsx:2036-2045` |
| composer dock | `sticky bottom-0 z-20 w-full`，内层 `px-2` | 透明外壳，内容自带 `bg-input` 描边 | 不滚动 | `ConversationTimeline.tsx:2206-2253` |
| 设备行 | ghost `size="lg"` → `h-8`，`px-2.5`，`gap-2` | 透明，hover `bg-hover` | 单行截断 | `packages/ui/src/web-remote-control/WebRemoteControlDeviceHeader.tsx:19-34` |
| 新建任务行 | `h-8 rounded-lg px-2.5 gap-2` | hover `bg-surface-hover` | 单行截断 | `packages/ui/src/NewTaskButtonGroup.tsx:28-48` |
| 列表头 | `px-2 pb-2`，标题 `px-2.5 text-ui-base`，两个 `icon-sm` 按钮 | — | — | `packages/ui/src/project-sidebar/ProjectSidebarListHeader.tsx:31-51` |
| Task 行 | `rounded-lg pl-2.5 pr-1 py-1`（timeline 变体 `py-1.5`），`gap-2` | 选中 `bg-selected`，hover（非远控）`bg-surface-hover` | 单行标题右侧渐隐 | `packages/ui/src/TaskListItem.tsx:629-638,686-715` |
| Task 状态槽 | `size-4` 固定列；未读点 `7px`，错误点 `6px`（`h-1.5 w-1.5`） | `bg-icon-blue` / `bg-destructive` | — | `TaskListItem.tsx:644-669` |

字体：`--ui-font-size: 14px`（`styles.css:91`），`text-ui-base = 14px`、`text-ui-sm = 12px`、
`text-ui-xs = 10px`、`text-ui-lg = 16px`、`text-ui-xl = 18px`（`styles.css:186-194`）。

---

## 4. 组件树与关键伪代码

```text
WorkspaceShellLayout
└─ DesktopWindowFrame
   └─ WebRemoteControlMobileShell (isMobileViewport = width<=767)
      ├─ WebRemoteControlTaskViewReporter            // 无视觉
      ├─ [home] <section data-mobile-page="home"> → WorkspaceSidebar → ProjectSidebar
      │     ├─ WebRemoteControlDeviceHeader?         // 仅 switcher.deviceNavigation
      │     ├─ NewTaskButtonGroup
      │     ├─ (隐藏) 自动化 / 插件市场 / nav.primary
      │     ├─ ProjectSidebarListHeader              // 标题 + 搜索 + 视图菜单
      │     └─ ScrollFadeViewport
      │           ├─ HomeOnlyWorkspaceRows?          // 无 base attachment 时
      │           ├─ ProjectTaskRows kind="pinned"
      │           └─ SortableProjects / ProjectSections → ProjectNode → TaskList → TaskListItem
      └─ [chat] <section data-mobile-page="chat">
            ├─ header h-11 (back / title / ThemeMenu)
            ├─ WorkspaceHeader (task 变体)            // 简化动作区
            ├─ <main data-mobile-chat-surface> V4ChatPane → SessionPane
            │     └─ ConversationTimeline → sticky composer dock → ConversationComposer
            ├─ side-pane overlay (z-30)
            └─ chatOverlay (z-40)
```

手机页切换（去掉样式细节的等价伪代码，行号见括号）：

```tsx
// WebRemoteControlMobileShell.tsx:98-143
const [page, setPage] = useState(resolveInitial(initialNavigationIntent)) // chat | home
useLayoutEffect(() => { if (mobile && page === "chat") recordMobileChatHistory() }, [page])
useEffect(() => { popstate -> setPage(hasMobileHistoryPage(e.state,"chat") ? "chat" : "home") })

// :161-243
if (!mobile) return children                       // 桌面/宽屏：原 shell
return page === "home"
  ? <section data-mobile-page="home">{renderTaskHome({navigateToChat, setSwitching})}</section>
  : <section data-mobile-page="chat">
      <header className="h-11 ...">back · title · <ThemeMenu/></header>
      {renderChatHeader({ onBackHome: navigateHome })}
      <main inert={sidePaneOpen}>{chatContent}</main>
      {sidePaneOpen && <SidePaneDrawer/>}
    </section>
```

底部 composer 由 `ConversationTimeline` 承担（不是固定 `position: fixed`）：

```tsx
// ConversationTimeline.tsx:2206-2253
<div data-v4-composer-dock className={cn("pointer-events-none z-20 flex w-full justify-center",
    floating ? "absolute inset-x-0 bottom-0" : "sticky bottom-0")}>
  <div className="pointer-events-auto relative z-10 w-full shrink-0 px-2">{bottomDock}</div>
</div>
```

---

## 5. 区域/元素解剖

### 5.1 home 导航区

| 元素 | 内容 | i18n id（zh-CN） | 状态 |
| --- | --- | --- | --- |
| 设备行 | 平台图标 + 设备名（单行截断）+ `ChevronsUpDown`；整行可点 = 切换设备 | `webRemoteControl.switchDevice`「切换设备」；缺名 `webRemoteControl.unnamedDevice`「未命名设备」 | 无 `deviceNavigation` 时整行不渲染（`ProjectSidebarNavigation.tsx:40`） |
| 新建任务 | `MessageCirclePlus` + 文案 + 快捷键 | `taskList.newThread` | 只读时 `disabled` |
| 列表标题 | 文本 | `taskList.title`「任务列表」 | — |
| 搜索 | 打开 command center | `commandCenter.open`「搜索」 | — |
| 视图菜单 | 项目 / 分组视图切换 | `project.view`「筛选视图」 | — |
| 收起留白 | 无 `deviceNavigation` 时 `max-md:pt-11`（44px 顶部占位） | — | `ProjectSidebarNavigation.tsx:37` |

### 5.2 Task 行

- 左固定 16px 状态槽：`loading` 转圈 / `unread` 蓝点 / `error` 红点 / 空（无「空闲灰点」）
  （`TaskListItem.tsx:661-669`）。
- 标题单行右侧渐隐（不是 `truncate` 的 `…`）；`timeline` 变体额外显示更新时间的日期分组由父级
  `timelineDateHeadings` 提供（`ProjectTaskRows.tsx:139-150`）。
- 手机正在操作的行显示 `Smartphone` 16px 图标 + tooltip「手机正在操作此任务」
  （`taskList.mobileActive`，`TaskListItem.tsx:689-706`）。
- 分页：项目内 5 条/批，timeline/pinned 20 条/批（`ProjectTaskRows.tsx:127-131`）。

### 5.3 chat 页

| 元素 | 说明 | i18n id |
| --- | --- | --- |
| 返回 | 直接回 home 并改写 history（聊天可能是首项，无法后退） | `webRemoteControl.mobileShell.backHome`「Back to task home」 |
| 标题 | 固定文案「Task chat」，不是任务标题 | `webRemoteControl.mobileShell.chatTitle` |
| 主题菜单 | System / `zai-dark` / `zai-light` 三项 radio | `webRemoteControl.themeMenu.trigger`、`sidebar.settings.theme.*` |
| 重连胶囊 | `LoaderCircle` + 「Reconnecting automatically...」，不拦截点击 | `webRemoteControl.mobileShell.reconnecting` |
| 切换遮罩 | 跨 workspace 打开任务期间盖住整页 | `common.loading` |
| 抽屉关闭 | 遮罩按钮的读屏器名为「收起侧边面板」 | `sidePane.collapse` |

`WorkspaceHeader` 仅在有 `activeTaskId` 或桌面时渲染（`WorkspaceShellLayout.tsx:2313-2316`）；手机草稿态
只保留移动 header 一条。

---

## 6. 状态与交互

| 场景 | 行为 | 源码 |
| --- | --- | --- |
| 进入远控 | `history.state.zcodeMobilePage` 决定 home/chat；无 state 默认 home | `WebRemoteControlMobileShell.tsx:43-57` |
| 点任务 | 由 `WorkspaceSidebar.onWebRemoteTaskOpen` 包一层：跨 workspace 时再 `navigateToChat`，并折叠顶部导航、写一次性折叠意图 | `WorkspaceShellLayout.tsx:2389-2405,1328-1342` |
| 返回 | `navigateHome()` 直接切 home 并 `replaceState{zcodeMobilePage:"home"}`（不依赖 `history.back`） | `:111-118` |
| 浏览器后退 | `popstate` → 按 state 决定 chat/home | `:129-143` |
| 抽屉打开 | chat 主区 `inert` + `aria-hidden`，抽屉成为唯一可交互区；`data-mobile-chat-surface="inert"` | `:105,190-202` |
| 查找浮层 | 独立 z-40 overlay，放在 inert 表面之外，保留可聚焦 | `:231-240` |
| 工作区切换中 | `setSwitching(true)` → 全屏 loading 遮罩 | `:101,245-256`；`WorkspaceShellLayout.tsx:3190-3203` |
| 重连 | `terminalTransportState === "reconnecting"` → 顶部胶囊 | `:257-271` |
| 任务查看上报 | 仅在 `currentPage==="chat" && !drawerOpen && !switching` 时上报 | `:150-160` |
| 空态 | home 无任务：`taskList.noTasks`（若 `showEmptyState`）；home-only 无工作区：`webRemoteControl.homeOnlyWorkspaces` 分区 + 重连按钮 | `TaskList.tsx:471-476`、`HomeOnlyWorkspaceRows.tsx:54-120` |

---

## 7. 响应式与平台差异

1. **断点**：`max-width: 767px`（JS，`:139`）与 Tailwind `max-md`（`< 48rem = 768px`）同时使用；1px 差异对
   布局无实际影响，但复刻时统一按 **≤767px = 手机** 处理。
2. **宽屏远控（≥768px）**：直接渲染桌面 `wideContent`，侧栏 + 内容分栏（默认侧栏 264px，最小也是 264px，
   最大 50% 视口，`WorkspaceShellLayout.tsx:144-146,2673`）。
3. **iOS 输入放大兼容**：`--text-mobile-input-safe: 16px` 固定不随界面字号缩放
   （`styles.css:197-198`）；聊天输入与权限弹窗输入通过
   `resolveMobileInputTextSizeClassName()` 返回 `text-mobile-input-safe leading-6`，桌面返回
   `text-ui-base leading-5`（`packages/ui/src/lib/mobileTextInput.ts:99-109`，
   使用点 `packages/ui/src/LexicalChatInput.tsx:1810,1828`、`packages/ui/src/PermissionDialog.tsx:1253`）。
4. **触摸判定**：`"(max-width: 767px) and (hover: none) and (pointer: coarse)"`
   （`mobileTextInput.ts:3`）；壳层断点只看宽度（`:139`）。
5. **悬浮菜单**：手机端模型二级菜单宽度上限 `calc(100vw - 2rem)`，超出由 Radix 收缩并内部截断
   （`docs/web-remote-control/mobile-task-home-design.md:193-224`，与源码 `SessionPane` 的菜单配置一致；
   具体浮层数值未逐项核对，见 §10）。
6. **安全区**：仅底部移动 sheet 与 toast 使用 `env(safe-area-inset-bottom)`
   （`packages/ui/src/components/mobile-ui/bottom-sheet.tsx:34`、`packages/ui/src/components/ui/toast.tsx:58`）；
   远控 chat 页 composer **没有** 显式 safe-area padding（源码无对应类名）。

---

## 8. mygo 复刻建议（最小实现）

现有实现参考：`/home/user/VSCode/mygo/ui/api_gen.go`、`/home/user/VSCode/ZCode/apps/zcode-go/internal/ui/chat.go`
（`Row` + `Sidebar` + `Column` 双栏）、`/home/user/VSCode/ZCode/apps/zcode-go/internal/ui/components/automation.go`。
mygo 无 CSS 伪类/媒体查询，用 Go 分支 + 固定尺寸近似：

| Web 概念 | mygo 对应 |
| --- | --- |
| `flex flex-col` | `ui.Column(c)`；横向 `ui.Row(c)` |
| `flex-1` | `.Grow(1)` / `.Fill()` |
| `h-11` / `h-12` | `.Height(44)` / `.Height(48)` |
| `px-2` / `p-3` | `.PaddingX(8)` / `.Padding(12)` |
| `gap-2` / `gap-3` | `.Gap(8)` / `.Gap(12)` |
| `rounded-lg` / `rounded-xl` | `.Radius(8)` / `.Radius(12)` |
| `border border-border` | `.Border(1, components.ColorBorder)` |
| `bg-background` / `bg-header` / `bg-sidebar` | `.Background(components.ColorBackground)` 等 |
| 固定底部 composer | 三段 `Column`：header（固定高）+ `ui.Scroll(c).Grow(1)` + 底部 `Column`（固定高，最后渲染即可贴底） |
| 单行截断 | `.SingleLine()` + `.Ellipsis("…")`（或 `.MaxLines(2)`） |
| 状态点 | 8px `ui.Box(c).Width(7).Height(7).Radius(4).Background(color)` |

最小骨架（手机 home / chat 两页 + 底部输入）：

```go
type MobilePage int
const (PageHome MobilePage = iota; PageChat)

func (app *ChatApp) MobileView(c *ui.Context) {
    switch app.MobilePage {
    case PageHome:
        ui.Column(c).Fill().Background(components.ColorBackground).Children(func() {
            deviceRow(c, app)                       // 32px ghost 行：图标 + 名称 + ⇅
            newTaskRow(c, app)                      // 32px ghost 行
            listHeader(c, app)                      // 标题 + 搜索 + 视图
            ui.Divider(c)                           // 1px ColorBorderSubtle
            ui.Scroll(c).Grow(1).Children(func() {  // 任务列表：整页滚动
                ui.List(c, &app.MobileList, len(app.Tasks), func(i int) { taskRow(c, app.Tasks[i]) })
            })
        })
    case PageChat:
        ui.Column(c).Fill().Children(func() {
            ui.Row(c).Height(44).PaddingX(8).Gap(8).AlignItems(ui.Center).
                BorderWidth(0, 0, 1, 0).BorderColor(components.ColorBorder).
                Background(components.ColorSurface).Children(func() {
                if ui.Button(c, "‹").FontSize(14).Clicked() { app.MobilePage = PageHome }
                ui.Text(c, "Task chat").FontSize(14).Bold().TextColor(components.ColorText)
                ui.Spacer(c)
                // 主题菜单：ui.MenuButton / ui.PopoverMenuButton
            })
            header(c, app)                          // 48px WorkspaceHeader（草稿态省略）
            ui.List(c, &app.ListState, len(app.Messages), func(i int) { app.renderMessage(c, app.Messages[i]) }).
                Grow(1).Padding(16, 12).Gap(16)     // 时间线内滚
            composer(c, app)                        // 固定高底部区（输入框 FontSize >= 16 防 iOS 缩放，Web 端语义）
        })
    }
}
```

复刻要点：
1. 两页用 `app.MobilePage` 单一状态驱动，不要模拟 history；Go 桌面壳没有浏览器后退语义，返回按钮直接切页。
2. 抽屉用覆盖层：`ui.Overlay(c, func(){ ... })` + 右侧 `Column().Width(320).FillHeight()`；覆盖期间不要重建
   chat 子树（等价于 Web 的 `inert`：mygo 用 `ui.Box(c).Disabled(true)` 包住底层，或直接不给底层绑定事件）。
3. 16px 输入下限：mygo 的 `ui.TextInput` 直接 `.FontSize(16)`，不要复用全局 14px。
4. 断点：mygo 未发现运行时窗口宽度 API（`api_gen.go` 无 resize/width 访问器）；建议由 App 侧在
   `WindowOptions.MinWidth` 之外自行维护宽度，或直接以窄窗（如 390×844）单独构建移动布局。

---

## 9. 相关规格索引

| 文档 | 用途 | 状态 |
| --- | --- | --- |
| `docs/web-remote-control/web-remote-control-architecture.md` | 远控架构、relay、owner/lease | 有效 |
| `docs/web-remote-control/mobile-task-home-design.md` | 手机首页/聊天页交互历史设计 | **已废弃**（§1.4） |
| `docs/ui/web-remote-control-mobile-task-timeline.md` | 手机时间线分组、排序 | **已废弃**（源码为 `project-sidebar/ProjectTaskRows.tsx:139-150`） |
| `docs/web-remote-control/wide-screen-task-list.md` | 宽屏远控列表 | 有效（宽屏分支） |
| `docs/remote/project-first-remote-navigation-spec.md` | 项目优先导航、原地重连 | 有效（home-only 工作区行为） |
| `docs/ui/side-pane-full-view.md` | 侧栏面板/全屏视图 | 有效（手机抽屉不复用该全屏语义，只做覆盖抽屉） |
| `docs/design/r3-remote-ui-redesign.md` | 远程 UI 入口索引 | 只做索引，指向上述文档 |
| `DESIGN.md` | 语义 token / 字号 / 尺寸基线 | 有效 |

---

## 10. 未确认项

1. `max-md` 抽屉分支（`--web-remote-navigation-height` + `GripHorizontal` 把手）是否在**某个未发现的路径**
   下仍会渲染 —— 静态推断为不可达，未做运行时验证。
2. 手机端模型/权限等浮层的精确宽度与翻转规则：源码分散在 `SessionPane`/Radix 配置，未逐项读取数值，
   仅按规格文档描述记录。
3. 项目分组头（`ProjectNode`）、`ProjectSections` 的行高与图标尺寸未逐行核对；本文只给出 Task 行与导航区的
   精确值。
4. `HomeOnlyWorkspaceRows` 的重连错误文案与按钮布局只读到前 90 行，尾部细节未确认。
5. 远控 chat 页是否依赖浏览器 `visualViewport` 处理软键盘遮挡：源码未发现相关监听（`WebRemoteControlMobileShell.tsx`
   与 `ConversationTimeline.tsx` 均无 `visualViewport`），未确认是否为宿主 WebView 行为。
