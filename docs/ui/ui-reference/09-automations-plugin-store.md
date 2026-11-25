# Automations 主视图 + 插件商店主视图

> 入口：左侧栏「自动化」/「插件市场」→ `workspaceMainView = "automations" | "plugin-store"` ｜
> 平台：Desktop 与普通 Web（手机 `/remote` 不承载，见 §7）｜
> 复刻优先级：**Automations P0**（列表 + 卡片 + 编辑页 + 运行历史）、**插件商店 P1**（列表 + 卡片 + 详情）

两个页面共用同一套「Workspace 主视图」骨架：无 `WorkspaceHeader`、桌面 48px 拖拽 + 面包屑条、单列居中内容列、
整页滚动。因此 §1~§4 的容器结论对两者都成立。

---

## 1. 职责与入口路径

### 1.1 入口

| 入口 | 触发 | 源码 |
| --- | --- | --- |
| 侧栏「自动化」 | `onOpenAutomations()` → `workspaceMainView = "automations"`；写入浏览式前进/后退历史 | `packages/ui/src/project-sidebar/ProjectSidebarNavigation.tsx:43-56`、`docs/ui/scheduled-tasks-main-view.md:164-177` |
| 侧栏「插件市场」 | `onOpenPluginStore()` → `workspaceMainView = "plugin-store"` | `ProjectSidebarNavigation.tsx:57-69` |
| 会话内动作 | `onOpenAutomationsMain`（会话里「去到定时任务」）、`consumePluginStoreOpenTarget()`（深链） | `packages/ui/src/v4/SessionPane.tsx:6575`、`packages/ui/src/settings/PluginStorePage.tsx:156-162,339-365` |
| 已选中态 | 侧栏按钮 `automationsActive` / `pluginStoreActive` | `packages/ui/src/app-shell/WorkspaceShellLayout.tsx:2384-2386` |

### 1.2 主视图骨架（两个页面完全相同）

- 主视图不渲染 `WorkspaceHeader`：`shouldRenderMainViewHeader = workspaceMainView !== "automations" && !== "plugin-store"`
  （`WorkspaceShellLayout.tsx:2313-2316`），`shouldRenderWorkspaceHeader` 再叠加 `activeTaskId !== null || isDesktop`（`:2315-2316`）。
- 桌面树分支：`<main className="flex h-full min-h-0 flex-1 flex-col bg-background">` →
  `AutomationsMainBreadcrumbFrame` → 滚动容器 → 居中内容列（`WorkspaceShellLayout.tsx:2936-2990` automations、
  `:2991-3010` plugin store）。
- 远控复用的 `chatContent` 里还有一份同构副本（`:2494-2540`、`:2541-2572`），条件均为 `!isWebRemoteControlShell`。
- 远控一旦命中这两个主视图会立刻回落聊天：`WorkspaceShellLayout.tsx:1484-1493`。

### 1.3 面包屑框架

`AutomationsMainBreadcrumbFrame`（`packages/ui/src/settings/AutomationsMainBreadcrumbFrame.tsx:12-39`）：

```text
<SettingsBreadcrumbProvider sectionLabel={settings.automations.title | workspace.openPluginsSettings}>
  <div class="flex min-h-0 flex-1 flex-col">
    {isDesktop && <div class="h-12 shrink-0 [app-region:drag]">
        <SettingsHeaderBreadcrumb ariaLabel={automations.breadcrumbLabel|settings.breadcrumbLabel}/>
    </div>}
    {children}
```

- 编辑页会通过 `SettingsBreadcrumbReporter` 把当前任务名/插件名追加为最后一级（`AutomationEditView.tsx:1928-1935`、
  `PluginStorePage.tsx:556-565`）。
- ariaLabel：Automations `automations.breadcrumbLabel`「自动化路径」；插件商店 `settings.breadcrumbLabel`。

### 1.4 内层内容令牌（关键：两层限宽）

| 层 | 类名 | 实际宽度 | 源码 |
| --- | --- | --- | --- |
| 外层 route frame（Automations） | `mx-auto flex w-full max-w-5xl flex-col px-4 py-4 md:px-6 md:py-6` | 1024px 上限，24px 横 padding | `WorkspaceShellLayout.tsx:2519,2961` |
| 外层 route frame（插件商店） | `mx-auto flex w-full max-w-4xl flex-col px-4 py-4 md:px-6 md:py-6` | 896px 上限 | `WorkspaceShellLayout.tsx:2553,3003` |
| 内层 Settings 令牌（Automations 各子页） | `SETTINGS_FRAME_CONTENT_CLASSNAME` = `mx-auto w-full max-w-4xl px-4 pb-8 pt-0 lg:px-8 lg:pb-10` | 896px，`lg` 起 32px 横 padding | `packages/ui/src/settings/SettingsPageParts.tsx:22-23`，使用点 `AutomationsSection.tsx:1498`、`AutomationEditView.tsx:1927` |

结论：**Automations 最终内容列宽 = min(1024, 896) = 896px，再去掉内层 padding**；插件商店 = 896px 且只有一层。
规格 `docs/ui/scheduled-tasks-main-view.md:95` 描述相同（桌面可见列宽 802px 来自 Figma 量测，含外层 padding 差异）。

---

## 2. 线框图（桌面 1280px 视口）

### 2.1 Automations 列表（有任务）

```text
┌────────侧栏 264px────────┬──────────────── 主视图（896px 居中）──────────────────┐
│ …项目 / 任务…            │ ░ 48px 拖拽区 + 面包屑「自动化」                       │
│                          ├────────────────────────────────────────────────────────┤
│                          │ 自动化  工作流                       ← 页标题即切换 (30/34px)│
│                          │ 按计划运行任务，或在需要时随时执行。  ← 副标题 14px 弱色  │
│                          │                                                        │
│                          │ (定时任务)(闲时任务)          ⟳   [创建定时任务|▾]      │  ← mt-8
│                          │ (全部)(进行中)(已完成)(失败)                            │  ← mt-3
│                          │ ┌── 保持唤醒提示条 (44px, bg-surface) ──────────────┐   │
│                          │ │ ⓘ ZCode 运行会话时保持电脑唤醒。          [开关] │   │
│                          │ └───────────────────────────────────────────────────┘   │
│                          │ 已创建任务                                             │
│                          │ ┌───────────────────┐ ┌───────────────────┐           │
│                          │ │ 标题           ⋯  │ │ 标题           ⋯  │ 132px     │
│                          │ │ 指令摘要 2 行      │ │ 指令摘要 2 行      │           │
│                          │ │ [⏱每周一 09:00] 5次│ │ [已暂停][⏱…] 3次  │           │
│                          │ └───────────────────┘ └───────────────────┘           │
│                          │ ────────────── 整宽分割线 ──────────────               │
│                          │ 定时任务模板                                            │
│                          │ ┌───────────┐ ┌───────────┐  114px min                  │
│                          │ │▣ 站会摘要 │ │▣ 周报     │                            │
│                          │ └───────────┘ └───────────┘                            │
└──────────────────────────┴────────────────────────────────────────────────────────┘
```

### 2.2 Automations 空态

```text
│ 自动化  工作流
│ 创建定时任务，或排队在闲时算力空闲时后台执行。
│
│ ┌──────────────────────── 226px / rounded-2xl ────────────────────────┐
│ │                        还没有定时任务                                │  (整体下移 8px)
│ │        [创建定时任务 |▾]   [创建闲时任务]                            │
│ └─────────────────────────────────────────────────────────────────────┘
│ ⓘ ZCode 运行会话时保持电脑唤醒。                              [开关]     ← 空态在空卡之后
│ 闲时任务模板 / 定时任务模板（两类并列，各 4 张骨架 → 真实卡片）
```

### 2.3 编辑页（整页，不是弹窗）

```text
│ ‹面包屑：自动化 / 任务名                                    ← SettingsBreadcrumbReporter
│ 编辑定时任务                                    (18px = text-ui-xl semibold)
│ 调整此任务的执行时间、指令和运行方式。            (14px subtle)
│ (设置)(历史)                        [保存] [立即运行] [⋯]      ← h-8 pill + 右侧动作
│ 状态                                                          ← 仅编辑态
│   [● 运行中]  (h-8 pill)
│ 任务标题
│   [______________________________________]  (h-9 rounded-xl)
│ 调度
│   [每周 ▾][周一 ▾] 于 [09:00 ▾]                        (h-9 rounded-xl)
│ 指令
│   ┌ textarea 116~156px, 内侧 12px ─────────────────┐
│   │                                                  │
│   └──────────────────────────────────────────────────┘
│   (项目)(权限)(模型)(思考)                     ← 工具栏 h-10
```

### 2.4 插件商店列表

```text
│ ░ 48px 拖拽 + 面包屑「插件市场」
│ 插件市场                                        ⟳  🏪  [+ 创建 ▾] [插件管理]
│ (公开)(社区)(个人)                          [搜索插件……………]        ← 同一行
│ 应用插件                                                        ← 仅无关键词时
│ ────────────────────────────── 1px bg-surface
│ ┌──────────────────────────────┐ ┌──────────────────────────────┐
│ │ ▢40 名称 [👑付费][⬇可更新]   │ │ ▢40 名称                     │
│ │     描述单行截断     [打开][⋯][开关] │ │     描述单行截断       [安装] │
│ └──────────────────────────────┘ └──────────────────────────────┘
│ Featured
│ ──────────────────────────────
│ …同样两列卡片…
│ 开发工具 / 生产力 / …（每分类默认展开前 6 项，超出可收起）
```

### 2.5 插件详情

```text
│ ‹ 返回
│ ▢64 图标（rounded-2xl）
│ 插件名 [👑付费]                        [更新][⋯]
│ 描述 …
│ hero 图 / 示例提示词
│ 组件清单（命令 / 技能 / Hook / MCP / UI）
│ 高级（rootPath、Hook 明细、warning）
```

---

## 3. 尺寸与样式表

### 3.1 共用骨架

| 区域 | 尺寸/约束 | 背景/边框/圆角 | 滚动 | 源码 |
| --- | --- | --- | --- | --- |
| 主视图 main | `h-full min-h-0 flex-1 flex-col` | `bg-background` | 外层不滚 | `WorkspaceShellLayout.tsx:2937-2939,2992` |
| 桌面拖拽/面包屑条 | 固定 `h-12`（48px） | 无边框 | — | `AutomationsMainBreadcrumbFrame.tsx:27-31` |
| 滚动容器 | `min-h-0 flex-1 overflow-y-auto` + `[scrollbar-gutter:stable]` | — | 纵向滚动，滚动槽稳定防居中跳动 | `WorkspaceShellLayout.tsx:2950-2953,3002` |
| 内容列 | 见 §1.4 | — | — | 同上 |
| 面包屑文字 | `SettingsHeaderBreadcrumb` 默认 `text-ui-sm` 级别 | 弱色 + hover 前景 | — | `packages/ui/src/settings/SettingsHeaderBreadcrumb.tsx`（未逐行核对样式） |

### 3.2 Automations

| 区域 | 尺寸/约束 | 背景/边框/圆角 | 滚动 | 源码 |
| --- | --- | --- | --- | --- |
| 页标题 | `text-[30px] font-medium leading-[34px] tracking-[0.114px]`（h1）；可切换时 `flex items-baseline gap-5`，未选中 `text-foreground-subtle hover:text-foreground` | — | — | `packages/ui/src/settings/saved-workflows/AutomationsPageTitleSwitch.tsx:29-33,66-88` |
| 副标题 | `text-ui-base leading-5 text-foreground-subtlest` | — | — | `AutomationsSection.tsx:1468-1477` |
| Tab 行 | `mt-8 flex items-center justify-between`；左侧 `gap-2`；右侧 `gap-3` | — | — | `:1503-1523` |
| Tab pill | `rounded-full px-3 py-1 text-ui-base font-medium` | 选中 `bg-selected text-foreground`；未选中 `text-foreground-subtle`，hover `bg-hover` | — | `:1509-1522` |
| 刷新按钮 | `Button variant="outline" size="icon"`（28×28），图标 14px，刷新中 `animate-spin` + disabled | 描边按钮 | — | `:1525-1542` |
| 创建分体按钮 | 容器 `inline-flex h-7 items-center rounded-lg`；主按钮 `default size=default`；箭头 `icon-md`，`!w-6`，chevron 14px | 无外层边框、无分隔线，菜单 `align="end" sideOffset=4` | — | `AutomationDesignPrimitives.tsx:117-162` |
| 状态筛选行 | `mt-3 flex flex-wrap items-center gap-1.5` | — | — | `AutomationsSection.tsx:1563-1567` |
| 状态筛 pill | `rounded-full px-2.5 py-0.5 text-ui-sm font-medium` | 同 tab 选中语义 | — | `:1569-1583` |
| 加载态 | `mt-8 h-40` 居中 `Spinner size-5` | — | — | `:1587-1590` |
| 分区容器 | `flex flex-col gap-8`（`mt-5` 有任务 / `mt-8` 空） | — | — | `:1592-1598` |
| Keep-awake 条 | `min-h-11`（44px），`px-3 py-3 gap-3` | `rounded-[10px] bg-surface` | — | `AutomationDesignPrimitives.tsx:92-114` |
| 任务区标题 | `text-ui-base font-medium leading-5 text-foreground-subtle` | — | — | `AutomationsSection.tsx:1640-1643` |
| 任务网格 | `grid grid-cols-1 auto-rows-[132px] gap-x-4 gap-y-4 lg:grid-cols-2`；>8 张时 `max-h-[1198px] overflow-y-auto overscroll-contain lg:max-h-[606px]` | — | 卡区内部滚动（仅 >8） | `:1655-1663` |
| 任务卡 | 行高 132px（auto-rows），`p-3 gap-3`，`h-full` | `rounded-xl border border-card-border bg-background`；hover `bg-hover`；completed `opacity-60` | 文本截断/`line-clamp-2` | `:1710-1716` |
| 卡标题 | `truncate pr-12 text-ui-base font-medium leading-5` | — | 单行 | `:1718-1720` |
| 卡指令摘要 | `line-clamp-2 h-10 text-ui-base leading-5 text-foreground-subtle` | — | 2 行 | `:1721-1723` |
| 卡底行 | `mt-auto h-6 gap-2`；右侧次数 chip `rounded-md bg-surface px-1.5 py-0.5` | — | 单行 | `:1724-1806` |
| 调度徽标 | `rounded-lg bg-success/10 py-0.5 pl-1 pr-2 text-success`；20px 图标位内 16px 图标 | success 语义色 | 超长截断 + 溢出才出 tooltip | `AutomationScheduleBadge.tsx:44-71` |
| 卡菜单按钮 | 绝对定位 `right-3 top-3`，`size-6 rounded-md`；桌面 `opacity-0` → `group-hover`/focus/展开变 1；触屏常显 | hover `bg-hover` | — | `AutomationsSection.tsx:417-430,1810-1823` |
| 空态卡 | `h-[226px] rounded-2xl border border-card-border bg-background px-4`；内层 `translate-y-2 gap-5` | 同卡描边 | — | `:1832-1855` |
| 分割线 | 外层 `py-2` + `h-px w-full bg-card-border` | — | — | `:1875-1883` |
| 模板网格 | `grid grid-cols-1 gap-x-4 gap-y-4 sm:grid-cols-2`（闲时）/ `gap-4 sm:grid-cols-2`（定时） | — | — | `:1907,2007` |
| 模板卡 | `min-h-[114px] p-3 gap-2`，标题行 20px 图标位 + 16px 图标 | `rounded-xl border border-card-border bg-background`，hover `bg-hover` | 描述 `line-clamp-2` | `:1942,2014` |
| 模板骨架 | 4 张，`min-h-[114px] p-3 rounded-xl border border-card-border`，`animate-pulse`，内部 3 段 `bg-surface` 条 | — | — | `AutomationTemplateSkeletonGrid.tsx:6-30` |
| 模板空态 | `min-h-[114px] rounded-xl border border-card-border px-3` 居中 | — | — | `AutomationsSection.tsx:1900-1905,2000-2005` |

### 3.3 编辑页

| 区域 | 尺寸/约束 | 背景/边框/圆角 | 源码 |
| --- | --- | --- | --- |
| 容器 | `flex flex-col gap-6` + Settings 令牌 | — | `AutomationEditView.tsx:1927` |
| 标题 | `text-ui-xl font-semibold text-foreground` | — | `:1938-1945` |
| 副标题 | `text-ui-base text-foreground-subtle` | — | `:1946-1950` |
| 设置/历史 Tabs | 容器 `h-8 rounded-full bg-surface p-0.5`；选项 `h-7 rounded-full px-2.5 text-ui-base`；选中 `bg-background text-foreground` | — | `SettingsSegmentedTabs.tsx:26-44` |
| 保存按钮 | 文本按钮 `h-8 px-3 rounded-lg bg-white text-black`（编辑态，`text-ui-base font-medium`） | 无描边/shadow | `:1970-1980` |
| 立即运行 | `h-8 px-3 rounded-lg bg-white/[0.06]`（深色底），16px Play 图标 + 文案 | — | `:1982-1992` |
| 更多「⋯」 | `size-8 rounded-lg bg-white/[0.06]` | — | `:1994-2005` |
| 表单 | `space-y-4`，`id="automation-edit-form"` | — | `:2060-2064` |
| 字段容器 | `flex flex-col gap-1.5`（`AUTOMATION_FORM_FIELD_CLASSNAME`，即 6px） | — | `AutomationDesignPrimitives.tsx:41` |
| 状态 pill | `h-8 rounded-lg bg-card pl-2 pr-4`，圆点 `size-1.5` 在 `size-5` 槽内 | — | `:2072-2087` |
| 标题输入 | `Input size="lg"` → `h-9 rounded-xl bg-input px-3`，12px 内边距 | `border-input-border` / hover / focus 语义 | `:2101-2121` |
| 调度栏 | 固定 `h-9`，`rounded-xl`，`pl-[7px] pr-9`，单行 `flex-nowrap overflow-hidden` | `border-input-border bg-input` | `:2213` |
| 调度 tag | `rounded-full bg-hover py-px pl-2 pr-0.5`，行高 20px | — | `:2243` |
| 指令复合框 | `flex min-h-39 flex-col rounded-xl border-0 bg-surface @container/composer` | 无外边框，层级由 surface 表达 | `AutomationInstructionsComposer.tsx:41-50` |
| 指令 textarea | `h-29 min-h-29 max-h-39`（116 / 116 / 156px），`p-3`，`rounded-xl`，`resize-none` | `border-input-border bg-input` | `:96-106` |
| 指令工具栏 | `min-h-10 p-1.5`，sm 起固定 `h-10`；trigger `h-7 rounded-full text-ui-base` | hover / 展开 `bg-hover` | `:118-121`、`:22-23` |
| 运行历史表 | `overflow-x-auto rounded-[8px]`；表头 `h-[30px] bg-surface`；行 `h-[46px] border-b` | — | `:2722-2786` |
| 历史空态 | `min-h-[226px] rounded-xl border border-dashed border-card-border px-4`，文字 `text-ui-base text-foreground-subtle` | — | `AutomationDesignPrimitives.tsx:46-56` |
| 历史分页 | `mt-4 flex items-center justify-between text-ui-base`；页码按钮 `size-7 rounded-[6px]`，当前 `bg-surface` | — | `:2882-2920` |

### 3.4 插件商店

| 区域 | 尺寸/约束 | 背景/边框/圆角 | 滚动 | 源码 |
| --- | --- | --- | --- | --- |
| 页根 | `@container/plugin-store space-y-5` | — | 由 main 滚动 | `PluginStorePage.tsx:550-555` |
| 页头行 | `flex flex-wrap items-center justify-between gap-3` | — | — | `:574` |
| 页标题 | `text-ui-xl font-semibold tracking-tight` | — | — | `:587-592` |
| 页头动作组 | `flex flex-wrap items-center gap-2` | — | — | `:595-657` |
| 刷新 / 市场源按钮 | `variant="secondary" size="icon-lg"`（32×32），图标 14px | — | — | `:603-635` |
| 创建分体（PluginAddMenu） | `secondary size="lg"`（32px 高），`LoaderCircle`/`ChevronDown` 14px | — | — | `conversation-workspace-target/PluginAddMenu.tsx:41-57` |
| 插件管理按钮 | `default size="lg"` + `font-normal` | 主按钮 | — | `PluginStorePage.tsx:647-656` |
| 错误条 | `break-words rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-ui-base` | — | — | `:662-669` |
| 列表根 | `space-y-6` | — | — | `PluginStoreListView.tsx:146` |
| 分段行 | `flex flex-wrap items-center gap-x-4 gap-y-2`；pill 组 `gap-1.5`；搜索 `ml-auto flex-[1_1_14rem] sm:max-w-xs` | — | — | `:147-181` |
| 分段 pill | `rounded-full px-3 py-1 text-ui-base font-medium`，选中 `bg-selected` | 同 Automations tab | — | `:262-288` |
| 分区标题 | `px-2 pb-2` + `text-ui-lg font-medium`；下方 `h-px bg-surface`；内容 `mt-2` | — | — | `:291-309` |
| 卡片网格 | `grid gap-x-6 gap-y-1`，`@min-[40rem]/plugin-store:grid-cols-2` | — | — | `:311-328` |
| 商店卡（行式） | `flex items-center gap-3 rounded-xl px-2 py-3`（未固定高，约 64px） | hover `bg-hover` | 描述单行截断 `min-h-5` | `PluginStoreCard.tsx:342-381` |
| 卡头像 | `size-10`（40px） | 圆角方形容器，图标缺失回退中性 `Blocks` | — | `PluginStoreCard.tsx:357`、`PluginStoreAvatar.tsx:14-35` |
| 卡标题 | `truncate text-ui-base font-medium leading-5` + 徽标 `gap-1.5` | — | — | `:359-365` |
| 卡描述 | `mt-0.5 min-h-5 truncate text-ui-caption leading-5 text-foreground-subtle` | — | — | `:378-380` |
| 卡动作区 | `flex shrink-0 items-center gap-1.5`：打开 UI / 更新 / ⋯ / 开关 | 安装/更新 `secondary rounded-full` | — | `:382-424` |
| 「⋯」显隐 | 桌面 `opacity-0` → 卡 hover / focus-within / 展开变 1；`[@media(hover:none)]:opacity-100` | — | — | `:392` |
| 付费徽标 | `rounded-full bg-[--color-plugin-paid-plan-badge] px-1.5 py-0.5 text-ui-sm` + Crown 12px | 渐变令牌 | — | `:67-76` |
| 更新徽标 | `rounded-full bg-success-surface px-1.5 py-0.5 text-ui-sm` + Download 12px | — | — | `:230-239` |
| 展开/收起行 | `mt-2 flex w-full items-center gap-2 rounded-xl px-2 py-2 text-ui-base text-foreground-subtle`，前 3 个 20px 头像 | hover `bg-hover` | — | `PluginStoreListView.tsx:353-397` |
| 详情根 | `space-y-8`；头像 `size-16 rounded-2xl`；标题 `text-ui-xl font-medium` | — | — | `PluginStoreDetailView.tsx:140-151` |
| 空态（虚线） | `rounded-xl border border-dashed border-border px-4 py-3 text-ui-base text-foreground-subtle` | — | — | `PluginStoreListView.tsx:222-229,415-427,479-485` |

---

## 4. 组件树与关键伪代码

### 4.1 Automations

```text
AutomationsSection (packages/ui/src/settings/AutomationsSection.tsx:518)
├─ [view !== "list"] AutomationEditView | OffPeakEditView        // 整页替换，不是弹窗 (:1377-1456)
├─ [pageTab === "workflow"] SavedWorkflowsSection                 // 灰度开关 (:1481-1495)
└─ list:
   ├─ pageHeader: AutomationsPageTitle(自动化 / 工作流) + <p>描述</p>   (:1461-1479)
   ├─ tab 行: pills + ControlHintTooltip(刷新) + AutomationCreateDropdown + OffPeakCreateButton (:1503-1559)
   ├─ 状态筛选行 (:1563-1585)
   ├─ loading → Spinner (:1587-1590)
   └─ div.flex.flex-col.gap-8 (:1592)
      ├─ AutomationKeepAwakeNotice (:1602-1611)
      ├─ [tab=idle] OffPeakTaskList (:1615-1634)
      ├─ section 已创建任务 → div[data-testid=TID_AUTOMATIONS_LIST].grid (:1638-1651)
      │    └─ AutomationCard(role=button, onClick→edit) x N (:1697-1826)
      ├─ 空态卡 / 空态后的 KeepAwake (:1832-1869)
      ├─ 分割线 (:1875-1883)
      └─ 闲时模板 section / 定时模板 section (:1886-2040)
```

视图路由是一个判别联合，没有 URL 参与：

```ts
// AutomationsSection.tsx:231-237
type AutomationsView =
  | { mode: "list" } | { mode: "create"; draft } | { mode: "edit"; automation }
  | { mode: "offpeak-create"; draft? } | { mode: "offpeak-edit"; task }
```

### 4.2 插件商店

```text
PluginStorePage (packages/ui/src/settings/PluginStorePage.tsx:78)
├─ SettingsBreadcrumbReporter (非 embedded)                   (:556-565)
├─ view === "detail" → ghost 返回按钮                          (:566-571)
├─ view === "store"  → 页头（标题 + 4 个动作）                  (:572-659)
├─ 错误条                                                      (:662-669)
├─ view === "manage" → 返回 + h1 + PluginsSection mode="market" (:671-718)
├─ view === "detail" → PluginStoreDetailView + advanced 折叠     (:719-789)
├─ 始终挂载（hidden={view!=="store"}）PluginStoreListView        (:790-823)
├─ Dialog: 多个 UI surface 时让用户选                            (:825-845)
└─ PluginUninstallConfirmDialog / PluginStoreSourcesDialog / AddMarketplaceSourceDialog (:847-877)
```

```text
PluginStoreListView (PluginStoreListView.tsx:47)
├─ 分段 pills(公开/社区/个人) + SettingsSearchInput              (:147-184)
├─ 无关键词 → 应用插件区（CollapsibleCardGroup，默认展开）        (:185-212)
├─ 有关键词 → 搜索结果 section（空则虚线空态）                    (:214-236)
└─ 非个人段 → 社区空态 / PublicSegment(Featured + 分类分组)       (:237-334)
   个人段   → PersonalSegment(按市场分组)                        (:336-500)
```

---

## 5. 区域/卡片解剖

### 5.1 定时任务卡（132px 高）

| 字段/控件 | 规则 | i18n id |
| --- | --- | --- |
| 标题 | 单行截断，右侧预留 `pr-12` 给菜单 | 用户数据，不翻译 |
| 指令摘要 | `line-clamp-2`，空白归一化；空内容渲染一个空格 | —（`automationPromptSummary`，`:311-314`） |
| 状态徽标（失败） | `TriangleAlert` 16px + 「已失败」，`text-destructive`；旁边 cron 徽标 `opacity-40` | `automations.lifecycle.failed` |
| 状态徽标（active） | 绿色调度徽标：`Clock` 16px + 频率摘要（+ `· 下次运行 …`） | `automations.nextRun` |
| 状态徽标（paused/completed） | 状态文本 + 暗化 cron 徽标（`dimmed` → `opacity-40`） | `automations.lifecycle.paused/completed` |
| 次数 chip | `已运行 N 次`，失败/暂停时 `opacity-40` | `automations.runCount` |
| 更多菜单 | 立即运行 / 重新启动（仅 failed）/ 暂停或继续（非终态）/ 编辑 / 分隔线 / 删除 | `automations.runNow`、`automations.restart`、`automations.pause`、`automations.resume`、`automations.form.editTitle`、`automations.delete` |
| 菜单宽度 | `w-[190px]`，`align="end" sideOffset=4` | `AutomationsSection.tsx:432-437` |

状态推导（务必照抄优先级）：
`resolveAutomationStatusKind` = failed > completed > (paused 或 !enabled) > active
（`packages/ui/src/settings/automationFormat.ts:44-51`）；
`hasAutomationFailureState` 额外包含 `dispatchStatus==="failed_to_dispatch"` 与 `lastError` 非空（`:25-31`）。

卡片「下次运行」：
只展示严格晚于当前时间的 `nextRunAt`；≤30 天用相对时间（刚刚/分钟/小时/天 → "in 3 hours" 式本地化），
更远用绝对时间（`automationFormat.ts:82,423-466`）；失败/暂停/完成卡不追加（`AutomationsSection.tsx:1676-1685`）。

频率摘要：优先 `scheduleRule`（权威），旧数据回退 cron 解析；一次性任务（`recurring===false && maxRuns<=1`）
一律显示「自定义」（`automationCardSchedule.ts:31-46`）。

### 5.2 模板卡（min 114px）

| 段 | 内容 | i18n |
| --- | --- | --- |
| 标题行 | 16px 图标（`img`/Lucide 回退）+ 单行标题 | `resolveAutomationTemplateText(title)` |
| 描述 | `line-clamp-2 flex-1 text-ui-base text-foreground-subtle` | 同上（description） |
| 底部 | 定时：cron 摘要；闲时：「最早可用时段」 | `offPeak.form.soonestAvailable` |
| 分区标题 | 定时：`automations.moreIdeas`「定时任务模板」；闲时：`offPeak.templates.sectionTitle`「闲时任务模板」 | — |
| 模板不可用 | 114px 空态 | `automations.templates.unavailable`「无可用模板」 |

### 5.3 编辑页字段

| 字段 | 控件 | 必填校验 | i18n |
| --- | --- | --- | --- |
| 状态 | 只读 pill + 6px 圆点 | — | `automations.form.status.label`「状态」 |
| 任务标题 | `Input h-9 rounded-xl`，`maxLength=200` | 提交后空白告警 | `automations.form.title.label`「任务标题」、占位 `automations.edit.titlePlaceholder` |
| 调度 | 「添加计划」下拉 / 频率 pill + 时间 + 删除 | 删除后必须重新添加 | `automations.form.schedule.label`「调度」、`scheduledPreview.addSchedule`「添加计划」 |
| 指令 | `AutomationInstructionsTextarea` | 提交后空白告警 | `automations.form.prompt.label`「指令」、占位 `automations.form.prompt.placeholder` |
| 项目/权限/模型/思考 | 工具栏 trigger（`h-7 rounded-full`） | 模型未就绪时禁用保存 | `automations.workspace.label`、模型/思考复用会话 composer 文案 |
| 保存 / 立即运行 | 右上，`h-8` | 保存中 / 模型未就绪 / 项目不可用 → disabled | `automations.form.save`/`saving`、`automations.runNow` |

### 5.4 插件卡

| 字段 | 规则 | i18n |
| --- | --- | --- |
| 头像 | `listing.icon`（仅 https）→ 回退中性图标；40px | — |
| 名称 | 本地化显示名，单行截断 | 目录数据 |
| 付费徽标 | `listing.requiresPaidPlan` 才渲染，Crown + 短文案「编程套餐」，tooltip 给完整条件；不做安装门禁 | `settings.plugins.store.paidPlanBadge`、`settings.plugins.store.requiresPaidPlan` |
| 可更新徽标 | `canUpdatePluginItem` | `settings.plugins.list.updateAvailable` |
| 来源缺失 | `item.orphaned` → `TriangleAlert` + 警告色一行 | `settings.plugins.store.sourceMissing` |
| 描述 | 单行截断 | 目录数据 |
| 动作（未安装） | 安装胶囊（`secondary rounded-full`）；需更高插件 API 时改为 disabled「需要更新」 | `settings.plugins.store.install`、`settings.plugins.store.extension.requiresUpdate` |
| 动作（已安装） | 打开 UI（仅 UI 插件）/ 更新胶囊 / 「⋯」（启用或停用、卸载）/ 启停开关 | `settings.plugins.store.ui.open`、`settings.plugins.detail.update`、`settings.plugins.store.menu.*`、`settings.plugins.detail.uninstall` |

---

## 6. 状态与交互

### 6.1 Automations

| 场景 | 行为 | 源码 |
| --- | --- | --- |
| 新建（手动） | `setView({mode:"create",draft:null})` → 整页表单；超过 `AUTOMATION_CREATE_LIMIT=20` 时 toast | `AutomationsSection.tsx:970-976`、`packages/shared/src/automation-types.ts:10` |
| 新建（对话） | 主按钮右侧 chevron → 菜单「去会话中创建」→ 把预填 prompt 交给 Root 切会话（不自动发送）；未提供回调时回退手动表单 | `:978-999`、`AutomationDesignPrimitives.tsx:151-159` |
| 点模板 | 只预填表单（title/cron/instructions），不创建、不发消息 | `:1001-1014`、`:2010-2014` |
| 点卡片 | 整卡进入 `edit`（`role=button`，Enter/Space 等价） | `:1698-1709` |
| 保存 | `create`/`update`；失败仅 toast「保存失败，请重试」，原始错误只进 logger | `:1017-1082`、`:221`（规格） |
| 立即运行 | `queued` → 提示「已触发」+ 可选「查看」跳到新会话；`duplicate` → 「上一条正在运行中，请稍后再试」；`failed` → 失败提示 | `:1125-1191`、`i18n/zh-CN.ts:8088-8091` |
| 暂停/继续 | 更新列表项与当前编辑视图里的对象，避免文案停留旧状态 | `:1084-1108` |
| 删除 | 共享确认弹窗（Automation confirmation），文案 `automations.delete.title/description`；编辑页删除后回列表 | `:1193-1226` |
| 未保存返回 | 有改动才确认丢弃（文案 `automations.unsaved.title/description/discard`，Automation confirmation presentation）；无改动直接返回 | `AutomationEditView.tsx:1857-1887` |
| 状态筛选 | `{tab, filter}` 同一状态对象：切 tab 即把 filter 重置为 `all` | `automationStatusFilter.ts:57-64` |
| 筛选 0 命中 | 10px 圆角描边占位条 | `AutomationsSection.tsx:509-516` |
| 空态 | 226px 空卡 + 分体创建按钮（+ 灰度命中且无闲时任务时的闲时创建按钮） | `:1830-1856` |
| 加载 | 首次且无任何任务 → `h-40` Spinner；已有任务时不整页替换 | `:1587-1590` |
| 模板加载 | 保留分区标题 + 4 张骨架；失败/空目录 → 「无可用模板」 | `:1895-1905` |
| 运行历史 | 设置/历史 tab；空 → 226px 虚线空态；每页 8 条；失败行 status 可 hover 看错误 | `:1911-1920`、`:2705-2740`、`RUNS_PAGE_SIZE=8`（`:170`） |

### 6.2 插件商店

| 场景 | 行为 | 源码 |
| --- | --- | --- |
| 进入 | 初始化插件库存；官方市场按 10 分钟窗口自动刷新 | `PluginStorePage.tsx:166-195` |
| 刷新 | `updateMarketplace(null)` 全市场重拉；有更新 → toast「发现 N 个更新」，否则「已是最新」 | `:379-464` |
| 搜索 | 只在当前分段内过滤（名称/描述/拼音），Enter 上报 telemetry；空结果虚线空态 | `PluginStoreListView.tsx:128-144,214-236` |
| 分段切换 | 公开/社区/个人；个人段按市场分组、最近刷新的市场在前 | `:147-181`、`:95-119` |
| 分类分组 | 默认全展开；收起后只显示前 6 项 + 「查看 X、以及另外 N 个」 | `:28,330-397` |
| 安装 | 未安装 → 安装（可恢复内置走 `restoreBuiltin`）；成功后失效草稿会话并刷新技能 | `PluginStorePage.tsx:415-427,391-402` |
| 打开详情 | 记录列表滚动位置 → 切 detail → `main.scrollTop=0`；返回时恢复 | `:326-337,367-374` |
| 未安装点示例提示词 | 先安装，不新建会话；已安装 → `onCreateTask(initialPrompt + mention)` | `:480-499` |
| 删除来源/卸载 | 确认弹窗；卸载后刷新能力 | `:404-413,847-862` |
| 管理视图 | 同页切换 `view="manage"`（不跳设置页），可返回并保留搜索/来源 | `:671-718` |
| UI 插件多 surface | 弹出选择 Dialog | `:825-845` |

---

## 7. 响应式与平台差异

1. **手机远控不承载**：`workspaceMainView` 为两者时强制回 `chat`，侧栏入口也隐藏（`WorkspaceShellLayout.tsx:1484-1493`、
   `ProjectSidebarNavigation.tsx:43-80`）。mygo 若做移动布局，可安全省略这两个页面。
2. **宽度**：内容列 `max-w-4xl`；卡片网格在 `lg`（1024px 视口）才有两列（`AutomationsSection.tsx:1658`），
   插件卡网格按**容器宽度** ≥40rem 两列（`PluginStoreListView.tsx:317`）。
3. **窄屏表单**：权限/模型/思考 trigger 在 `@max-sm/composer` 下收缩为纯图标（`AutomationEditView.tsx:2670`）；
   指令工具栏 `sm` 以下允许换行（`AutomationInstructionsComposer.tsx:118-121`）。
4. **导航历史**：进入 Automations 会写入与会话共用的前进/后退栈，返回回到原会话（规格
   `scheduled-tasks-main-view.md:164-177`）；插件商店的 Shell 后退按钮等价于「返回聊天」
   （`WorkspaceShellLayout.tsx:1481-1483`）。
5. **Toast 锚点**：Automations 主视图 `id=AUTOMATIONS_TOAST_ANCHOR_ID`，toast 以 `main` 横向居中；
   设置页里的兼容入口没有该锚点，回退全窗口居中（`AutomationsSection.tsx:177-184`、`WorkspaceShellLayout.tsx:2496`）。

---

## 8. mygo 复刻建议（最小实现）

现成参照：`/home/user/VSCode/mygo/ui/api_gen.go`（布局/控件 API）、
`/home/user/VSCode/ZCode/apps/zcode-go/internal/ui/components/automation.go`（当前 Automations 看板，142 行）、
`/home/user/VSCode/ZCode/apps/zcode-go/internal/ui/chat.go`（`ui.Tabs` + 主视图切换 + `ui.List`）。

### 8.1 主视图容器（两个页面共用）

```go
func MainViewFrame(c *ui.Context, title string, body func()) {
    ui.Column(c).Fill().Background(components.ColorBackground).Children(func() {
        ui.Row(c).Height(48).PaddingX(12).AlignItems(ui.Center).Children(func() { // 拖拽/面包屑条
            ui.Text(c, title).FontSize(12).TextColor(components.ColorTextMuted)
        })
        ui.Scroll(c).Grow(1).Children(func() {          // 唯一滚动层
            ui.Column(c).MaxWidth(896).Padding(24, 24).Gap(16).Children(func() {
                body()
            })
        })
    })
}
```

注意 mygo 的 `MaxWidth` 是像素值、且没有 `mx-auto`；居中要靠外层 `Row` + `Spacer` 三明治，或
`ui.Row(c).Justify(ui.Center).Children(...)`（`api_gen.go:5876`）。`Scroll` 为独立 API（`:2185`）。

### 8.2 Automations 列表

```go
func AutomationsPage(c *ui.Context, app *App) {
    MainViewFrame(c, "Automations", func() {
        ui.Text(c, "Automations").FontSize(20).Bold()               // 页标题
        ui.Text(c, app.automationsDescription()).FontSize(14).TextColor(components.ColorTextMuted)
        ui.Spacer(c).Height(16)                                     // mt-8 → 32

        // tab 行：左侧 pill，右侧刷新 + 创建分体按钮
        ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
            ui.Segmented(c, &app.AutoTab, "Scheduled", "Idle-time") // rounded-full pill 近似
            ui.Spacer(c)
            if ui.Button(c, "⟳").Clicked() { app.RefreshAutomations() }
            split := ui.PrimarySplitButton(c, "Create scheduled task")
            if split.Button.Clicked() { app.OpenAutomationCreate() }   // Arrow.Clicked() → 去会话中创建
        })

        // 状态筛选 + 保活条
        ui.Row(c).Gap(6).Children(func() {
            ui.Segmented(c, &app.AutoFilter, "All", "In progress", "Completed", "Failed")
        })
        KeepAwakeRow(c, app)

        // 卡片网格：2 列 × 132px 高
        ui.Grid(c).ColumnTracks(ui.Fr(1), ui.Fr(1)).Gap(16).Children(func() {
            for _, t := range app.CronTasks {
                automationCard(c, t)                               // 内部 .Height(132).Radius(12).Border(...)
            }
        })

        // 分割线 + 模板双列（每张 min 114）
        ui.Divider(c)
        ui.Grid(c).ColumnTracks(ui.Fr(1), ui.Fr(1)).Gap(16).Children(func() {
            for _, tpl := range app.Templates { templateCard(c, tpl) }
        })
    })
}
```

`automationCard` 的最小结构（照抄 §5.1 字段顺序）：

```go
ui.Column(c).Height(132).Padding(12).Gap(12).Radius(12).
    Background(components.ColorBackground).Border(1, components.ColorBorder).Children(func() {
    ui.Row(c).Children(func() {
        ui.Text(c, t.Title).FontSize(14).Bold().MaxLines(1).Ellipsis("…")
        ui.Spacer(c)
        if ui.Button(c, "⋯").Clicked() { app.OpenTaskMenu(t) }   // 用 ui.MenuButton/PopoverMenuButton
    })
    ui.Text(c, t.Prompt).FontSize(14).MaxLines(2).TextColor(components.ColorTextMuted)
    ui.Spacer(c)
    ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
        components.Badge(c, statusLabel(t), badgeVariant(t))      // 20px 图标位 + 6px 圆点语义
        ui.Spacer(c)
        components.Badge(c, fmt.Sprintf("Runs %d", t.RunCount), components.BadgeNeutral)
    })
})
```

### 8.3 编辑页（整页）

- 用同一 `MainViewFrame`，标题区 `ui.Text("Edit scheduled task")` + 副标题；分段用
  `ui.Tabs(c, &app.EditTab, "Settings", "History")`（`api_gen.go:2684`）。
- 字段统一 `ui.Field(c, label, func(){ ... })`（`:1488`）；输入 `ui.TextInput`（`:2787`）、指令
  `ui.TextArea(c, &app.Prompt).Height(116)`（`:2737`）。
- 保存/运行按钮放同一 `Row` 右侧，`ui.PrimaryButton` 与 `ui.Button` 组合（`:2000/1022`）。
- 运行历史用 `ui.Table(c, &app.RunsState, cols, 8, cell)`（`api_gen.go:2661`），空态用
  `ui.Column(c).MinHeight(226)` 近似；虚线只能用 `ui.BorderDashed`（`mygo/ui/element.go:777-787`）
  经 `.BorderStyle(ui.BorderDashed)`（`api_gen.go:4025`）表达，没有专门的“虚线卡片”组件。

### 8.4 插件商店

```go
func PluginStorePage(c *ui.Context, app *App) {
    MainViewFrame(c, "Plugin Store", func() {
        ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
            ui.Text(c, "Plugin Store").FontSize(18).Bold()
            ui.Spacer(c)
            if ui.Button(c, "⟳").Clicked() { app.RefreshMarket() }
            if ui.Button(c, "Plugins").Clicked() { app.PluginView = PluginManage }
            _ = ui.PrimarySplitButton(c, "Create")      // .Button = Create plugin，.Arrow.Clicked() = Add marketplace
        })
        ui.Row(c).Gap(6).Children(func() {
            ui.Segmented(c, &app.StoreSegment, "Public", "Community", "Personal")
            ui.Spacer(c)
            ui.SearchField(c, &app.StoreQuery)          // api_gen.go:2231
        })
        ui.Grid(c).ColumnTracks(ui.Fr(1), ui.Fr(1)).GapX(24).GapY(4).Children(func() {
            for _, p := range app.FilteredPlugins() { pluginCard(c, p) }  // 40px 头像 + 两行文本 + 动作
        })
    })
}
```

`pluginCard`：`ui.Row(c).Padding(12, 8).Radius(12).Gap(12)` + 40px `ui.Box` 头像（`ui.Image`/`ui.Icon`）+
中间 `ui.Column`（名称行含 badge，描述 `.MaxLines(1)`）+ 尾部按钮/`ui.Switch(c, &p.Enabled)`（`:2601`）。

---

## 9. 相关规格索引

| 文档 | 用途 |
| --- | --- |
| `docs/ui/scheduled-tasks-main-view.md` | Automations 主视图全部产品规则、编辑页、模板、运行历史、Toast 锚点（本文主要依据） |
| `docs/ui/automation-card-border.md` | 卡片统一 `border-card-border`，禁止 shadow/border-surface 模拟描边 |
| `docs/automation-edit-status.md` | 编辑页状态、CronPauseSelf 语义（由主视图规格引用） |
| `docs/plugins/plugin-market-interactions-scope.md` | 商店分段、安装/启停/卸载、管理视图、卡片与开关交互 |
| `docs/plugins/plugin-store-mode-order.md` | 分类/插件排序（Code / Work 两种模式）、默认顺序 |
| `docs/plugins/plugin-publishing.md` | 目录字段、`requiresPaidPlan`、插件 API 版本兼容（«需要更新»） |
| `CONTEXT.md` | 插件商店领域词汇（Marketplace / Builtin / Segment / Restorable / Orphaned 等） |
| `DESIGN.md` | 语义 token、`text-ui-*` 字号、按钮与菜单基线 |

---

## 10. 未确认项

1. `SettingsHeaderBreadcrumb` 的字体、间距、分隔符与 hover 态未逐行核对（只确认了它的挂载位置与 ariaLabel）。
2. 编辑页「自定义重复」`CustomRepeatDialog`（400px 宽、12px 圆角、20px 内边距）只按规格
   `scheduled-tasks-main-view.md:124` 记录，未与源码逐项比对。
3. 插件商店 `PluginStoreSourcesDialog` / `AddMarketplaceSourceDialog` 内部布局未读取（本文只写入口）。
4. 插件详情页 hero 图尺寸、示例提示词卡片布局只读到结构（`PluginStoreDetailView.tsx:217-221`），
   具体像素未逐项核对。
5. 「工作流」子页（`SavedWorkflowsSection`）布局超出本文范围，未覆盖。
