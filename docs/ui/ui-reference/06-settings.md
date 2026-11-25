# 设置页（Settings）

> 入口：`tabStore.openSettingsTab()`（侧栏/头像菜单/命令面板 `Settings`/模型配置缺失横幅等）｜平台：桌面 Electron（macOS/Windows/Linux）、宽屏 Web；手机 `/remote` 无设置入口（`docs/ui/settings-sidebar-layout.md:57`）｜复刻优先级：**P0**（外壳 + 侧栏 + 内容列 + SettingsRow/卡片 + General/Appearance），其余 P1

本文只写当前源码可证实的布局与尺寸。规格与当前源码冲突时以源码为准，并在对应小节标注「源码为准」。所有 px 为默认界面字号（`--ui-font-size: 14px`）下的计算值。

> **单机版裁剪**：usage 计费、dataSync、shares、remoteDevices、coding-plan 相关分区在单机版本列为 P2 暂不实现（见 `README.md`「单机版裁剪建议」）；设置外壳与 General/Appearance/模型/Agent 能力组优先实现。

---

## 1. 职责与打开方式

### 1.1 它是「设置 tab」而不是普通 workspace tab

| 事实 | 说明 | 源码 |
| --- | --- | --- |
| tab 身份 | `SETTINGS_TAB_ID = "__settings__"`，`kind: "settings"`，`label: "settings"`；一个窗口只有一个设置 tab | `packages/ui/src/store/tabStore.ts:26-34`、`221-227` |
| 打开 | `openSettingsTab()` 把 settings tab 追加到 `tabs` 并 `activeTabId = settingsTab.id` | `packages/ui/src/store/tabStore.ts:598-601` |
| 判定 | `isSettingsTab(tab)` = `tab.kind === "settings"`；Root 用 `activeTab` 计算 `isSettingsTabActive` | `packages/ui/src/store/tabStore.ts:100`、`packages/ui/src/Root.tsx:447` |
| 有 workspace 时 | `WorkspaceSettingsLayer` 以 `absolute inset-0 z-10` 覆盖在 workspace 之上（workspace 子树仍挂载） | `packages/ui/src/root/WorkspaceSettingsLayer.tsx:33`、`packages/ui/src/Root.tsx:1642-1685` |
| 无 workspace 时 | Root 直接渲染 `<SettingsPage {...settingsLayerProps} />`（不再套覆盖层） | `packages/ui/src/Root.tsx:1560-1576`、`1620-1629` |

**结论**：导航语义是「占位 tab」（切走再切回保持上次分区），渲染语义是「整窗覆盖层」。

**源码为准的冲突**：`docs/ui/settings-sidebar-layout.md:78-94` 要求被覆盖的 workspace 同时标记 `aria-hidden` 与 `inert`；当前源码中 `packages/ui` 内除 `WebRemoteControlMobileShell.tsx`、`BrowserUseSidePaneContent.tsx` 等无关位置外，没有对设置层下层 workspace 施加 `inert`。复刻时若要贯彻该规格，需要自行加 `inert`，但不要把「规格已实现」写进说明。

### 1.2 分区状态归属

| 状态 | 所有者 | 说明 | 源码 |
| --- | --- | --- | --- |
| 当前分区 `activeSection` | `SettingsPage` 本地 state | 初值 `consumeInitialSettingsSection("general")`，挂载即写回偏好 | `SettingsPage.tsx:357-367` |
| 最近分区偏好 | `lib/settingsNavigation.ts`（`writeLastSettingsSectionPreference`） | 只存 section id，不存滚动/表单 | `SettingsPage.tsx:365`、`710-718` |
| 搜索定位目标 `searchTarget` | `SettingsPage`；草稿词由 `SettingsSearch` 自持 | 目标只在行挂载时消费 | `SettingsPage.tsx:371`、`packages/ui/src/settings-search/SettingsSearchTarget.tsx:6-23` |
| 面包屑 | 子分区通过 `SettingsBreadcrumbReporter` 上报，SettingsPage 只投影 | 二级页出现时才显示 | `packages/ui/src/settings/SettingsHeaderBreadcrumb.tsx:20-82` |
| 各分区设置值 | 各自 service/store（本机 Host settingService 等） | 设置页不持有业务副本 | `SettingsPage.tsx:797-799`、`1084-1092` |

---

## 2. 整页线框图

桌面 `lg`（≥1024px），二级页（有面包屑）状态：

```
┌──────────────────────────── DesktopWindowFrame（原生/自绘窗框） ─────────────────────────────┐
│ ┌────────────── 268px ──────────────┬──────────────────────────────────────────────────────┐ │
│ │ (h-12 drag 留白)                   │  ┌ panel: border bg-background rounded-xl ────────┐  │ │
│ │ ┌──────────────────────────────┐   │  │ ┌ 顶栏 h-12 drag ────────────────────────────┐ │  │ │
│ │ │ [←]  返回工作区               │   │  │ │ Memory > 项目名 > 文件.md          (?) 窗控│ │  │ │
│ │ └──────────────────────────────┘   │  │ └────────────────────────────────────────────┘ │  │ │
│ │ ┌ 搜索设置（outline，h-7）─────┐   │  │ main  overflow-y-auto scrollbar-gutter:stable   │  │ │
│ │ │ 🔍 搜索设置                  │   │  │   ┌ content 列 max-w-4xl(896) mx-auto ─────┐   │  │ │
│ │ └──────────────────────────────┘   │  │   │ (面包屑≥2 级时隐藏 section 大标题)      │   │  │ │
│ │ nav  overflow-y-auto px-2 pb-3     │  │   │ ┌ SettingsGroupCard ──────────────────┐ │   │  │ │
│ │  基础设置（group label）           │  │   │ │ SettingsRow  label/desc  [control]  │ │   │  │ │
│ │   ┌──────────────────────────┐     │  │   │ │ ───────── border-t ──────────────── │ │   │  │ │
│ │   │ ⚙ 常规            (active)│     │  │   │ │ SettingsRow  label/desc  [Switch]   │ │   │  │ │
│ │   ├──────────────────────────┤     │  │   │ └─────────────────────────────────────┘ │   │  │ │
│ │   │ 🎨 外观                   │     │  │   │ (下一张卡片：8px 组间距 space-y-8)      │   │  │ │
│ │   │ 📦 模型设置               │     │  │   └──────────────────────────────────────────┘   │  │ │
│ │   │ 🌐 浏览器                 │     │  │                                                  │  │ │
│ │   ├──────────────────────────┤     │  │                                                  │  │ │
│ │   │ 💾 远程设备 / 🖥 电脑控制 …│     │  │                                                  │  │ │
│ │   └──────────────────────────┘     │  │                                                  │  │ │
│ │  Agent 能力（group label）…        │  │                                                  │  │ │
│ │  数据与统计（group label）…        │  │                                                  │  │ │
│ │ ─────────────────────────────      │  │                                                  │  │ │
│ │ WorkspaceSidebarFooter（主题/语言/  │  └──────────────────────────────────────────────────┘  │ │
│ │ 使用统计/升级/头像，max-lg 隐藏）   │                                                        │ │
│ └────────────────────────────────────┴──────────────────────────────────────────────────────┘ │
└──────────────────────────────────────────────────────────────────────────────────────────────┘
```

窄于 `lg`（桌面 480–1023px）：左列收成 **68px 图标栏**，文字 `sr-only`，item 变 `size-10` 正方形，group 之间用 `border-t` 分隔，footer 隐藏。

`compact-web`（视口 <640px 且非桌面平台，见 `docs/settings-narrow-layout.md:12-21`）：

```
┌─────────────────────────── 顶栏（顶部自动行） ───────────────────────────┐
│ [←]  │ 🔍 │ ⚙常规 │ 🎨外观 │ … │（竖线）│ …  ← 横向滚动导航条          │
├──────────────────────────────────────────────────────────────────────────┤
│ 内容占满宽度（导航不再占左列）                                            │
└──────────────────────────────────────────────────────────────────────────┘
```

---

## 3. 尺寸与样式表

### 3.1 外壳

| 区域 | 尺寸/约束 | 背景/边框/圆角 | 滚动 | 源码 |
| --- | --- | --- | --- | --- |
| 根网格 | `grid h-screen min-h-full w-full`；`grid-cols-[68px_minmax(0,1fr)]`，`lg:grid-cols-[268px_minmax(0,1fr)]`；固定单行 `grid-rows-[minmax(0,1fr)]` | 无 | 无 | `SettingsPage.tsx:1490-1495` |
| compact-web 根网格 | `compact-web:grid-cols-1 compact-web:grid-rows-[auto_minmax(0,1fr)]` | — | — | `SettingsPage.tsx:1495` |
| 左侧 `<aside>` | `min-w-0`，内部 `flex h-full flex-col` | 无独立背景（**源码为准**：规格称 `bg-sidebar`，源码无此类名） | — | `SettingsPage.tsx:1516-1517` |
| asdie 顶部 drag 留白 | `h-12`（48px），`compact-web:hidden` | — | — | `SettingsPage.tsx:1518` |
| 右侧内容 `<section>` | `flex min-h-0 flex-col`；桌面 `pr-1 pb-1`，Windows `pr-1.5 pb-1.5`，Web `p-0` | — | — | `SettingsPage.tsx:1680-1687` |
| 内容面板框 | `h-full min-h-0`；顶部 inset 另占一行 | `border border-border bg-background`；`rounded-xl`，Windows `rounded-md` | 无（内部 main 滚） | `SettingsPage.tsx:1697-1703` |
| 顶部 inset | `h-1`（4px），Windows `h-1.5`（6px），mac `max-lg:h-16` | `[app-region:drag]` | — | `SettingsPage.tsx:1688-1696` |
| 顶栏（面包屑行） | `h-12`（48px），右让位 `mr-[134px]`（Windows/Linux 内联窗控）或 `mr-12` | `[app-region:drag]` | — | `SettingsPage.tsx:1726-1747` |
| 主滚动区 `<main>` | `min-h-0 flex-1` | — | `overflow-y-auto [scrollbar-gutter:stable]` | `SettingsPage.tsx:1749` |
| 内容列 | `mx-auto w-full max-w-4xl`（896px）；`px-4 pb-8 pt-0`，`lg:px-8 lg:pb-10`；`flex flex-col gap-8` | — | — | `packages/ui/src/settings/SettingsPageParts.tsx:22-23`、`SettingsPage.tsx:1750-1756` |
| section 内容束 | `space-y-8` | — | — | `SettingsPage.tsx:1791` |

### 3.2 侧栏

| 区域 | 尺寸 | 背景/边框/圆角 | 源码 |
| --- | --- | --- | --- |
| 返回按钮容器 | `px-2 pb-3 pt-3` | — | `SettingsPage.tsx:1519` |
| 返回按钮 | `Button variant=ghost size=lg` → `h-8`；`m-1 w-[calc(100%-0.5rem)] justify-start gap-2 rounded-xl px-1.5`；图标 `ArrowLeft size-4` | `bg-surface`，`text-remote-foreground-muted`，hover `bg-surface-hover` | `SettingsPage.tsx:1528-1561` |
| 窄屏返回 | `max-lg:m-1 max-lg:size-10 max-lg:justify-center max-lg:px-0`，文字 `max-lg:sr-only` | — | `SettingsPage.tsx:1536`、`1556` |
| 搜索入口容器 | `px-3 pb-3`；窄屏 `max-lg:flex max-lg:justify-center`；compact `compact-web:px-1` | — | `SettingsPage.tsx:1566` |
| 搜索按钮 | `Button variant=outline` 默认 `h-7`（28px）；`w-full justify-start gap-2`；图标 `Search size-4` | 继承 outline | `SettingsSearch.tsx:118-129` |
| 搜索按钮窄屏 | `max-lg:size-9 max-lg:justify-center max-lg:px-0`，文字 `max-lg:sr-only` | — | `SettingsSearch.tsx:124-127` |
| 导航容器 `<nav>` | `flex-1 px-2 pb-3`；compact `overflow-x-auto py-1.5` | — | `SettingsPage.tsx:1588-1591` |
| 导航分组容器 | `space-y-4`；组内 `space-y-1` | 第 2 组起：`max-lg:border-t max-lg:border-border max-lg:pt-3` | `SettingsPage.tsx:1593-1609` |
| 分组标题 | `px-2.5 pb-1 text-ui-sm font-medium`；`max-lg:sr-only` | `text-remote-foreground-muted` | `SettingsPage.tsx:1611-1616` |
| 导航项 | `h-8 w-full gap-2 rounded-xl px-2.5`；`max-lg:size-10`；compact `h-8 w-auto px-2.5` | active `bg-surface-hover text-foreground`；idle `text-remote-foreground-muted hover:bg-surface-hover` | `SettingsPage.tsx:287-303` |
| 导航项图标 | `size-4` 包裹 + `Icon size-4` | `text-foreground` | `SettingsPage.tsx:297-299` |
| 导航项文字 | `truncate text-ui-base text-foreground` | — | `SettingsPage.tsx:1645-1649` |
| 侧栏 footer | `max-lg:hidden`；复用 `WorkspaceSidebarFooter`（`settingsButtonMode="back"`） | — | `SettingsPage.tsx:1659-1676` |
| compact 组间分隔 | `compact-web:border-l compact-web:pl-2`（竖线） | — | `SettingsPage.tsx:1608` |

### 3.3 内容区通用部件

| 部件 | 尺寸 | 背景/边框/圆角 | 源码 |
| --- | --- | --- | --- |
| section 大标题 `h2` | `text-ui-settings-title`（= `--ui-font-size + 10px` → 24px），行高 4/3；`lg:text-ui-settings-title-lg`（30px，行高 1.2），`font-semibold tracking-tight` | `text-foreground` | `SettingsPage.tsx:1764`、`packages/ui/src/styles.css:182-185` |
| 标题徽标（Beta） | `h-6 rounded-md border border-border px-2 text-ui-xs font-semibold` | — | `SettingsPage.tsx:1768-1774` |
| section 头部行 | `flex flex-wrap items-center justify-between gap-3`，标题组 `gap-3` | — | `SettingsPage.tsx:1761-1763` |
| 描述段（如项目页导语） | `mt-2 max-w-2xl text-ui-base text-foreground-subtle` | — | `SettingsPage.tsx:1784-1788` |
| `SettingsGroupCard` | `Card` + `py-0 shadow-none`；`CardContent` `px-0 space-y-0` | `rounded-xl border border-border bg-card` | `SettingsPageParts.tsx:172-178` |
| `SettingsRow` 外框 | `border-t border-border px-4 py-3 first:border-t-0` | 高亮时 `bg-accent ring-1 ring-inset ring-input-border-focused` | `SettingsPageParts.tsx:126-135` |
| `SettingsRow` 内网格 | `grid items-center gap-4`；默认 `grid-cols-[minmax(0,1fr)_192px]`；`wide` 为 `grid-cols-1 sm:grid-cols-[minmax(0,1fr)_280px]` | — | `SettingsPageParts.tsx:140-147` |
| `SettingsRow` label | `text-ui-base font-medium text-foreground` | — | `SettingsPageParts.tsx:151` |
| `SettingsRow` description | `mt-1 text-ui-base leading-6 text-foreground-subtle` | — | `SettingsPageParts.tsx:152-154` |
| `SettingsRow` 控件列 | `flex w-full flex-nowrap items-center justify-end gap-2` | — | `SettingsPageParts.tsx:156-165` |
| 资源分组标题（带 actions） | `h-7 flex items-center gap-1.5 text-ui-base font-medium` + 计数 `text-ui-sm` | — | `SettingsResourceGroup.tsx:12-22` |
| 资源分组标题（带 hint） | `flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 px-1` | — | `SettingsResourceGroupHeader.tsx:22-29` |
| 资源列表容器 | `overflow-hidden rounded-xl bg-surface`；行间 `h-px bg-border/50` | `bg-surface`（**源码为准**：`settings-list-card-colors.md` 写 `bg-card`，`SettingsResourceList` 用 `bg-surface`） | `SettingsResourceGroup.tsx:28-48`、`SubagentsSection.tsx:1813-1816` |
| 列表行（示例 Command） | `grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-3 px-4 py-3`；图标块 `size-9 rounded-xl bg-background` | 可编辑行 `hover:bg-hover`，`cursor-default` | `packages/ui/src/settings/CommandCard.tsx:33-51` |
| 页头图标按钮 | `Button variant=outline size=icon-md`（28px）→ 更多/刷新；`icon-md` 图标 `size-4` | — | `SettingsResourceHeaderActions.tsx:72-122` |
| 页头 New 按钮 | `Button variant=default size=default rounded-lg` + `Plus` | — | `SettingsResourceHeaderActions.tsx:123-138` |
| 表单操作栏 | `flex flex-col gap-2 pt-1 sm:flex-row sm:items-center`，按钮组 `justify-end gap-2 sm:ml-auto` | — | `SettingsFormActions.tsx:11-15` |
| 二级页返回 | `Button variant=ghost size=lg -ml-2` + `ArrowLeft size-4` | — | `SettingsBackButton.tsx:11-22` |
| 表单 textarea | `rounded-lg border border-input-border bg-input px-2 py-2 text-ui-base` | — | `SettingsFormTextarea.tsx:9-14` |
| 搜索输入（分区内） | `Input size=lg` + `h-9 rounded-xl pl-9`，图标 `size-4` 左 12px | — | `SettingsSearchInput.tsx:25-40` |
| 空态（紧凑） | `rounded-xl px-4 py-3`，虚线 | `border-dashed border-border`，无背景 | `docs/ui/settings-empty-state.md:8` |
| 空态（居中） | `rounded-xl border border-dashed border-border bg-transparent px-4 py-8 text-center text-ui-base text-foreground-subtle` | — | `MemorySettingsSection.tsx:363-373` |
| 设备阻塞提示 | `flex items-center justify-center gap-2 rounded-xl border border-dashed px-4 py-8` | — | `settings-scope/ui/SettingsScopeBlockedNotice.tsx:38-43` |

### 3.4 按钮尺寸契约（全页复用）

| size | 高度/边长 | 圆角/内边距 | 源码 |
| --- | --- | --- | --- |
| `default` | `h-7`（28px） | `rounded-md` `px-2` | `components/ui/button.tsx:28-29` |
| `sm` | `h-6` | `px-2` | `:31` |
| `lg` | `h-8`（32px） | `rounded-lg px-2.5` | `:32` |
| `icon` / `icon-md` / `icon-lg` | `size-7` / `size-7 rounded-lg` / `size-8` | — | `:33-37` |
| `icon-sm` | `size-6` | — | `:35` |

`Input size="lg"` = `h-8 rounded-lg px-3`（`components/ui/input.tsx:15`）。

---

## 4. 组件树与关键伪代码

```
SettingsPage(props)
├─ DesktopWindowFrame(title=settings.title)
│  └─ div[data-testid=TID_SETTINGS_PAGE][data-active-section]  grid
│     ├─ WindowsTopLeftLogo            (Windows 桌面)
│     ├─ 内联窗控组                    (Windows/Linux: HelpMenuButton + DesktopWindowControls) absolute right top z-30
│     ├─ aside
│     │  └─ div.flex.h-full.flex-col
│     │     ├─ div.h-12.drag
│     │     ├─ 返回按钮 (ControlHintTooltip + Button ghost lg)
│     │     ├─ SettingsSearch  (Dialog + Button outline 触发)
│     │     ├─ nav[aria-label=settings.navLabel]
│     │     │  └─ 每组 role=group[aria-labelledby]，组标题 + SettingsSidebarButton[]
│     │     └─ WorkspaceSidebarFooter (max-lg:hidden)
│     └─ section[data-settings-content-frame]
│        ├─ div.h-1/.h-1.5.drag          (顶部 inset)
│        └─ div[data-settings-panel-frame]  border bg-background rounded
│           ├─ 帮助按钮 (非内联窗控平台；absolute top-0 right-0 h-10 w-10)
│           ├─ SettingsBreadcrumbProvider
│           │  └─ div.flex.flex-col
│           │     ├─ div.h-12 → SettingsHeaderBreadcrumb
│           │     └─ main[overflow-y-auto]
│           │        └─ div(SETTINGS_FRAME_CONTENT_CLASSNAME + gap-8)
│           │           ├─ 页头（dataSync 除外）：h2 + 徽标 + usage tabs + projects 导语
│           │           └─ div.space-y-8 → 当前 section 组件
```

关键伪代码（结构性摘录，非完整源码）：

```tsx
// SettingsPage.tsx:710-725 —— 唯一的分区导航入口
const setActiveSettingsSection = (section, fallback = activeSection) => {
  setSearchTarget(null);                              // 普通导航清除定位目标
  setActiveSection(resolveSettingsSection(section, fallback));
  writeLastSettingsSectionPreference(resolvedSection); // 只写 section id
};

// SettingsPage.tsx:1594-1655 —— 分组渲染
settingsSectionGroups.map((group) => (
  <div role="group" aria-labelledby={`settings-sidebar-group-${group.id}`}>
    <div id=... className="px-2.5 pb-1 text-ui-sm ...">{intl(group.titleId)}</div>
    {group.sections.filter(isSettingsSectionAvailable).map(({id, icon, titleId}) => (
      <SettingsSidebarButton active={activeSection === id} aria-current=... />
    ))}
  </div>
));
```

---

## 5. 区域解剖

### 5.1 返回工作区

- 只有传入 `onBack` 才渲染；`aria-label` 与 tooltip 都是 `workspace.backToWorkspace`（`SettingsPage.tsx:1520-1536`）。
- 点击：`runUserAction({featureId:"settings.navigation", action:"back_to_workspace"})`；若来源是插件市场（`pluginNavigationOrigin === "plugin-store"`）先 `requestPluginStoreOpen("user")`（`SettingsPage.tsx:1537-1553`）。
- 同一动作也挂在侧栏 footer 的齿轮按钮上（`onSettingsButtonClick={onBack}`，`SettingsPage.tsx:1665`）。

### 5.2 搜索设置（顶栏入口 + 弹窗）

| 项 | 内容 | 源码 |
| --- | --- | --- |
| 触发 | 侧栏搜索按钮；窄屏只显示图标 | `SettingsPage.tsx:1566-1586`、`SettingsSearch.tsx:118-129` |
| 弹窗容器 | `DialogContent`：`top-[15%] translate-y-0 gap-0 p-0 sm:max-w-xl`（576px），`showCloseButton=false` | `SettingsSearch.tsx:130-133` |
| 内部 Command | `Command shouldFilter={false} className="rounded-xl p-2"` | `SettingsSearch.tsx:160` |
| 输入行 | `CommandInput` + 右侧清空 `Button ghost icon-sm`（`absolute right-2 top-1.5`，`X size-4`） | `SettingsSearch.tsx:161-187` |
| 结果列表 | `CommandList max-h-[55vh]`；行 `CommandItem items-start rounded-md py-2`；主行 `text-ui-base`，副行分类 `text-ui-sm text-foreground-subtle` | `SettingsSearch.tsx:188-223` |
| 空态 | `px-4 py-8 text-center text-ui-base text-foreground-subtle`，i18n `settings.search.empty` | `SettingsSearch.tsx:192-199` |
| 键盘 | `ArrowUp/Down/Enter` 由 cmdk；`Escape`：输入法组合中忽略；有查询先清空，再关闭 | `SettingsSearch.tsx:143-152` |
| 选择结果 | 关闭后 `onCloseAutoFocus` → `onSelect(result)`；跳转目标行时 `event.preventDefault()` 保留行焦点 | `SettingsSearch.tsx:134-142` |
| 索引范围 | `SETTINGS_SEARCH_ITEMS`（固定设置行，id 即 i18n key）+ 所有可见分类入口 | `settings-search/settingsSearchIndex.ts:14-`、`SettingsSearch.tsx:50-85` |
| 可见性门禁 | `isSettingsSectionAvailable` + `visibility`（desktop / windowsHost / tray / notWindows / macDesktop / computerUse / workflow） | `SettingsSearch.tsx:86-105` |
| 行定位 | 匹配行的 `useSettingsSearchTarget` 在挂载时 `scrollIntoView({block:"center"})`、`focus`，2000ms 后仅撤高亮 | `settings-search/SettingsSearchTarget.tsx:12-21` |

### 5.3 导航分组与项

| 分组 id | 标题 i18n | 成员（顺序） |
| --- | --- | --- |
| `basics` | `settings.sidebar.group.basics` | 常规、外观、模型设置、浏览器、远程设备、电脑控制、快捷键、工作区文件搜索 |
| `agentCapabilities` | `settings.sidebar.group.agentCapabilities` | 个性化、行为与工具、记忆、子智能体、插件、MCP 服务器、技能、命令、自动化、钩子 |
| `dataAndStats` | `settings.sidebar.group.dataAndStats` | 数据同步、使用统计、项目管理、归档管理、分享管理 |

来源：`packages/ui/src/settings/settingsPageConfig.ts:52-222`（分组按 `groupId` 过滤后保持定义顺序，`:246-249`）。

- 组标题不可点击，不是入口（`SettingsPage.tsx:1611-1616`，`div` 而非 button）。
- 导航项：`SettingsSidebarButton` 包 `ControlHintTooltip title={label} side="right"`，`aria-label={label}`，`aria-current="page"`（仅激活项），`data-testid=TID_SETTINGS_SECTION_NAV:id`（`SettingsPage.tsx:1624-1650`）。
- 点击：`runUserAction({featureId:"settings.navigation", action:"open_section"})` → `navigateToSettingsSection(id)`；该函数还会清空 `pluginNavigationOrigin`、`targetSourceServerId`，并 `settingsSectionNavigationVersion + 1` 以重建需要重置的子页（`SettingsPage.tsx:719-725`）。
- 平台门禁：`isSettingsSectionEnabled`（灰度/实验开关）与 `isSettingsSectionAvailable`（`remoteDevices`/`dataSync`/`shares` 仅桌面）（`settingsPageConfig.ts:274-285`）。
- 若当前分区被异步移除（如灰度关闭 computerUse），回落到可见分区（`SettingsPage.tsx:1459-1464`、`settingsPageConfig.ts:254-264`）。

### 5.4 侧栏 footer

- 宽侧栏（`lg+`）显示 `WorkspaceSidebarFooter`：主题选择、语言菜单、返回工作区、使用统计、升级、登录/登出、头像菜单（`SettingsPage.tsx:1659-1676`）。
- `settingsButtonMode="back"`：齿轮语义变成「返回工作区」（`SettingsPage.tsx:1670`）。
- 窄侧栏与 compact-web 下整块 `max-lg:hidden`。

### 5.5 顶栏与面包屑

| 项 | 规则 | 源码 |
| --- | --- | --- |
| 高度 | `h-12`（48px） | `SettingsPage.tsx:1726` |
| 右侧让位 | 内联窗控平台 `mr-[134px]`（4×28px 按钮 + 2px 间距 + 8px padding），否则 `mr-12` | `SettingsPage.tsx:1737` |
| 一级页面 | `items.length < 2` 时组件直接 `return null`（顶栏保持空白拖拽区） | `SettingsHeaderBreadcrumb.tsx:93` |
| 容器 | `pointer-events-none flex h-full items-center overflow-hidden px-2.5`；`ol gap-0 text-ui-base/relaxed` | `SettingsHeaderBreadcrumb.tsx:96-103` |
| 分隔符 | `ChevronRight size-3.5 text-foreground-subtlest` | `SettingsHeaderBreadcrumb.tsx:108-114` |
| 上级层 | `Button variant=ghost size=default` + `pointer-events-auto` + `[app-region:no-drag]`，`text-foreground-subtle hover:text-foreground` | `SettingsHeaderBreadcrumb.tsx:126-137` |
| 当前层 | `span` + `px-2 text-foreground truncate`，`aria-current="page"` | `SettingsHeaderBreadcrumb.tsx:115-124` |
| 标题联动 | 有面包屑（≥2 级）时隐藏 section 大标题；插件市场来源例外 | `SettingsPage.tsx:1477-1480`、`1763-1767` |
| 面包屑来源 | 子页 `SettingsBreadcrumbReporter items`，一级由 Provider 注入 sectionLabel | `SettingsHeaderBreadcrumb.tsx:20-43`、`1721-1724` |

### 5.6 帮助与窗控

| 平台 | 位置 | 源码 |
| --- | --- | --- |
| Windows/Linux（内联窗控） | `absolute right-1.5 top-1.5`（Win）/ `right-1 top-1`（Linux），`h-12`，`[HelpMenuButton][DesktopWindowControls]`，`gap-0.5 px-2` | `SettingsPage.tsx:1499-1513` |
| macOS/Web | 内容面板内 `absolute right-0 top-0 h-10 w-10`，内部 `right-2.5 top-2.5` | `SettingsPage.tsx:1705-1720` |

帮助按钮固定为 `WorkspaceHelpMenuButton`（问号），与工作区一致（`SettingsPage.tsx:1507-1510` 注释）。

### 5.7 内容头与 section 清单

内容头仅在 `activeSection !== "dataSync"` 时渲染（`SettingsPage.tsx:1758-1790`）：`h2` + 可选 `titleBadgeId` + （仅 usage）provider tabs + （仅 projects）`projectManagement.intro` 导语。

各分区骨架（标题 i18n 取 `settingsPageConfig.ts` 的 `titleId`；`contentTitleId` 另有说明）：

| section id | 标题 i18n | 内容骨架 | 关键控件 | 源码 |
| --- | --- | --- | --- | --- |
| `general` | `settings.systemTitle` | `space-y-4`，7 张 `SettingsGroupCard`：语言 / 界面模式 / 终端 / 代理 / 桌面与更新（仅桌面，3 行开关）/ 数据目录 / 打开引导 | `Select size=lg w-[260px]`、wide 行 Select `sm:w-64`、`Switch`、`Input size=lg max-w-[520px]` + 保存按钮（脏态才可用）、`Button` 打开引导 | `settingsPageHelpers.tsx:344-790` |
| `appearance` | `settings.appearanceTitle` | 三段：界面设置卡（主题/界面字号/mac 字体平滑）→ 代码设置卡（明暗主题/行号/换行/代码字号）→ 预览区（`grid gap-4 sm:grid-cols-2` 两张预览卡） | 主题 `Select w-[260px]`、`FontSizeInput` 数字输入（Enter/blur 提交，Esc 还原）、`Switch`、`ThemePreviewCard` | `settingsCodePreview.tsx:105-306`、`SettingsPageParts.tsx:48-108` |
| `modelProvider` | `settings.modelProviderTitle` | 说明 + 页头刷新/新建；`rounded-xl border bg-card` 内 `grid grid-cols-[56px_1fr] md:grid-cols-[224px_1fr] min-h-[36rem]`，左导航右详情 | 供应商导航项、连接方式 Select、模型列表行、API Key 输入、保存/删除、反馈覆盖层 | `settings/model-provider-section/SectionLayout.tsx:51-90` |
| `personalization` | `settings.personalization.title` | 说明 → `SettingsFormTextarea`（`min-h-64`，无卡片包裹）→ 超限/字节计数行 → 操作栏 | 保存（`size=lg`，仅脏且未超限可用）、取消（ghost）、`Ctrl/Cmd+S`、`x KB / 100 KB` 计数 | `PersonalizationSection.tsx:220-305` |
| `agentBehavior` | `settings.agentBehavior.title` | 2 张卡：`工具搜索 + 增强搜索`；`交互行为 / 提问自动继续 / 插件自动推荐 / 动态工作流 / 完整保留模型 I/O / 显示思考过程 / 显示待办` | Select（工具搜索模式）、`Switch`、`DynamicWorkflowModeSetting`、`PluginAutoRecommendationSetting` | `settingsPageHelpers.tsx:827-990` |
| `memory` | `settings.memory` | 设备 scope 菜单行 → 开关卡 → 记忆 viewer（或"仅桌面可用"虚线空态） | `PluginScopeMenu`、`Switch`、viewer 内刷新/作用域切换 | `MemorySettingsSection.tsx:77-104`、`336-396` |
| `subagents` | `settings.subagents.title` | 顶部 `scope 菜单 | 计数` + 搜索 → 错误/能力提示 → 分组列表（User / 各插件 / Built-in） | `SettingsSearchInput w-full sm:w-64`、页头 `SettingsResourceHeaderActions`、行内模型选择/开关/删除 | `SubagentsSection.tsx:1848-1978` |
| `plugin` | `settings.plugins.title` | `PluginsSection mode="plugin"`：作用域菜单 + 胶囊 tabs（Plugins/MCPs/Skills，带计数）+ 搜索 + 列表/详情 | `TabsList variant=line h-7`、`SettingsSearchInput`、商店卡片与详情 | `PluginsSection.tsx:1139-1390` |
| `mcp` | `settings.mcpTitle` | `PluginsSection mode="mcp"`：计数标题 + 搜索；`McpSettingsSection` 内 installed 分组 + 其他分组 | 页头 `…/↻/New`、服务器行（开关/授权/编辑）、导入对话框 | `McpSettingsSection.tsx:1532-1650` |
| `skill` | `settings.skills.title` | `PluginsSection mode="skill"`：installed 分组 + 各插件分组 | 新建/导入/刷新、技能详情 Dialog（`max-w-xl`） | `SkillsSection.tsx:820-887`、`888-903` |
| `commands` | `settings.commands.title` | `PluginsSection mode="command"`：installed + 插件分组 | 新建/打开用户目录/刷新、`CommandCard` 行、删除确认 | `CommandsSection.tsx:450-500`、`CommandCard.tsx:33-75` |
| `automations` | `settings.automations.title` + badge `settings.automations.betaBadge` | **自带内容列**：`SETTINGS_FRAME_CONTENT_CLASSNAME + flex flex-col`；页头 → tab（Scheduled/Idle）→ 状态筛选胶囊 → 卡片栅格 | `AutomationCreateDropdown`、刷新 `Button variant=outline size=icon`、任务卡 | `AutomationsSection.tsx:1497-1600` |
| `hooks` | `settings.hooks.title` | scope + 计数 + 搜索 → 信任提示/错误 → `HooksList`（installed/plugin/compat） | 页头 `…/↻/New`、Hook 表单（Scope/Event/Runner 三列） | `HooksSection.tsx:525-618` |
| `browser` | `settings.browser.title` | `space-y-5`：控制+导入卡 / 文件树 HTML 打开方式 / 证书 / 浏览器数据（清理） | `Switch`、`BrowserOperationButton`（import/clear\*）、`FileTreeHtmlOpenSetting` | `BrowserSettingsSection.tsx:240-380` |
| `remoteDevices` | `settings.remoteDevicesTitle`（`contentTitleId` 同值） | `SourceServerManagementPanel`；无数据时显示 `common.loading` / `settings.source.empty` | 设备卡、创建连接、项目行、更新详情 | `SettingsPage.tsx:1924-2040` |
| `computerUse` | `settings.computerUse.title` | 总开关卡（2 行）→ mac 权限卡（wide 行：辅助功能/录屏）；仅桌面可见 | `Switch`、权限状态徽标 + 「打开设置」按钮、系统版本提示 | `ComputerUseSection.tsx:704-819` |
| `shortcuts` | `settings.shortcuts.title` | 搜索栏 + Reset all → `rounded-xl border` 表头 `grid-cols-[minmax(0,1fr)_minmax(0,1fr)_80px_40px]` + 行 | 键位录制、冲突替换、清空、重置全部 | `ShortcutSettingsSection.tsx:225-305` |
| `workspaceFileSearch` | `settings.workspaceFileSearch.title` | 导语 → 卡片内 `.zcodeignore` 编辑器（`min-h-64 font-mono`）+ 操作行 | 保存、同步 .gitignore、恢复默认、在文件管理器中显示、脏态提示 | `WorkspaceFileSearchSection.tsx:190-279` |
| `dataSync` | `remoteSync.title`（自带 h2，`contentTitleId` 同值） | 标题 + 「迁移」ghost 按钮 → 说明 + 帮助 popover → 设备列表 | 设备卡、连接设备、迁移入口 | `data-sync/ui/DataSyncSection.tsx:187-215`、`SettingsPage.tsx:1915-1923` |
| `usage` | `settings.usageTitle` | 标题行内 `SegmentPill` tabs（App / Coding Plan…）→ `AppUsagePanel` 或 `CodingPlanUsagePanel` | 范围 pill tabs（`h-7` 外层 / `h-6` trigger）、图表卡 `rounded-xl` | `SettingsPage.tsx:1775-1781`、`2174-2181`、`settings/UsageStatsSection.tsx:9-34` |
| `projects` | `projectManagement.nav` | 标题 + `projectManagement.intro` 导语 → `ProjectManagement` | 项目行、打开/移除、目录选择 | `SettingsPage.tsx:1784-1788`、`2154-2155` |
| `archives` | `archives.nav` | `space-y-6`：自动归档设置卡（2 行）+ `ArchiveManagement` | 开关 + 天数 Select、归档列表删除 | `SettingsPage.tsx:2156-2167`、`settingsPageHelpers.tsx:68-120` |
| `shares` | `conversationShare.manage.nav` | 未登录卡 / 加载失败卡 / 空态 / 列表（`divide-y` 卡片） | 分享行状态徽标、打开/复制/撤销、分页 | `conversation-share-interaction/SettingsShareManagement.tsx:474-537` |
| `migration` | `settings.migration.title` | **导航项当前被注释隐藏**；页面实现与分支仍在 | 扫描、筛选、导入 | `settingsPageConfig.ts:216-221`、`SettingsPage.tsx:2148-2153` |

> **Go 版口径（2026-11-19）**：单机版「使用统计」只做 App 用量，不提供 Coding Plan /
> 个人套餐 tab。记录结构、聚合规则、组件契约与验收见
> [../usage-stats-spec.md](../../config/usage-stats-spec.md)；该文档同时列出与原版的已知缺口
> （TTFT、reasoning tokens、子智能体用量、cache_creation 拆分）。

---

## 6. 状态与交互

| 场景 | 行为 | 源码 |
| --- | --- | --- |
| 打开设置 | 消费最近分区偏好并立即写回；隐藏分区回落到可见分区 | `SettingsPage.tsx:357-367`、`settingsPageConfig.ts:254-264` |
| 切换分区 | 清空搜索定位目标、写偏好、子页按 `settingsSectionNavigationVersion` 重建 | `SettingsPage.tsx:710-730` |
| 搜索跳转 | 关闭搜索 → 走原分类导航 → 行挂载时滚动/聚焦 → 高亮约 2s（`bg-accent` + inset ring） | `SettingsSearch.tsx:134-142`、`SettingsSearchTarget.tsx:12-21`、`SettingsPageParts.tsx:134` |
| 保存反馈 | 各分区自行 `toast(...)`；全局 toast 默认 **top-center、距顶 64px、3000ms**，容器 `z-[9999]` | `components/ui/toast.tsx:57-69,80,481-503` |
| 保存态 | 大多数行控件即时提交（Switch/Select）；文本类字段用「脏态才可用的保存按钮」或 Enter/blur 提交 | `settingsPageHelpers.tsx:432-464`、`settingsCodePreview.tsx:56-73` |
| 校验 | 表单页在字段级/提交时校验；保存中禁用按钮防重复提交（`docs/ui/settings-form-layout.md:37-38`） | — |
| 错误 | 分区内联 `rounded-lg border border-destructive/30 bg-destructive/10 px-3 py-2 text-ui-base text-destructive` | `SubagentsSection.tsx:1877-1881`、`HooksSection.tsx:559-563` |
| 加载 | `PluginLoadingState`（连接中/加载中）替代列表 | `SubagentsSection.tsx:1902-1905` |
| 空态 | 虚线框、无背景；资源列表空态 `rounded-xl px-4 py-3`；引导型可含标题/说明/按钮 | `docs/ui/settings-empty-state.md:5-12` |
| 设备离线 | `SettingsScopeBlockedNotice` 取代列表（fail-closed，不回退本机） | `settings-scope/ui/SettingsScopeBlockedNotice.tsx:7-60` |
| 快捷键 | 设置页无全局快捷键；文本编辑区支持 `Ctrl/Cmd+S`（个性化、.zcodeignore） | `PersonalizationSection.tsx:242-250`、`WorkspaceFileSearchSection.tsx:207-216` |
| compact-web 滚动 | 分区切换后若导航条横向溢出，把 `[aria-current="page"]` 滚入可见区 | `SettingsPage.tsx:377-387` |

---

## 7. 响应式与平台差异

| 断点/平台 | 差异 | 源码 |
| --- | --- | --- |
| `lg` 及以上 | 侧栏 268px（**源码为准**：规格写 264px = 256+8） | `SettingsPage.tsx:1495` vs `docs/ui/settings-sidebar-layout.md:7` |
| `max-lg`（<1024px，桌面窄窗） | 侧栏 68px 图标栏；导航项 `size-10`；文字 `sr-only`；分组标题隐藏、组间 `border-t`；footer 隐藏 | `SettingsPage.tsx:289,300,1518,1613,1608,1659` |
| `compact-web`（<640px 且非桌面平台） | 上下两行；导航条横向滚动（`overflow-x-auto`，组间竖线 `border-l`）；`SettingsRow` 改可换行 flex；页头操作组不压缩 | `docs/settings-narrow-layout.md:24-32`、`SettingsPage.tsx:1495,1517-1593` |
| Windows 桌面 | 内容面板 `rounded-md`、inset `h-1.5`、`pr-1.5 pb-1.5`；窗控内联在右上 `right-1.5 top-1.5` | `SettingsPage.tsx:1685,1693,1702,1504` |
| Linux 桌面 | 同内联窗控，`right-1 top-1`；面板 `rounded-xl` | `SettingsPage.tsx:1504,1702` |
| macOS 桌面 | `max-lg:h-16` 顶部避让；内容列 `pt-0` | `SettingsPage.tsx:1694,1754` |
| Web | 无窗控/无 inset（`p-0`），仍保留 `max-w-4xl` 内容列 | `SettingsPage.tsx:1685` |
| 手机 `/remote` | 无设置 tab 入口；`remoteDevices`/`dataSync`/`shares` 不显示 | `docs/ui/settings-sidebar-layout.md:57`、`settingsPageConfig.ts:274-285` |

`SettingsRow` 在 compact-web 下的行为（`SettingsPageParts.tsx:137-166`）：

```
默认: [ 文字列 minmax(0,1fr) ][ 控件列 192px ]
       └─ 文字被压到约 60px（375–430px 视口）时不可读
compact-web: flex wrap
       ├─ 文字列 flex-[999_1_10rem]（至少 160px，优先占满剩余）
       └─ 控件列 w-auto max-w-full flex-auto（放不下则换到文字下方，右对齐）
wide:  始终 grid-cols-1 sm:grid-cols-[minmax(0,1fr)_280px]
```

---

## 8. mygo 复刻建议（P0 最小实现）

先读 `mygo/ui/api_gen.go`。可用且合适的原语：`Box`（`:987`）、`Column`（`:1233`）、`Row`（`:2172`）、`Scroll`（`:2185`）、`ScrollHorizontal`（`:2211`）、`Sidebar`/`SidebarItem`/`SidebarSection`（`:2360-2398`）、`Tabs`/`Segmented`（`:2684`/`:2251`）、`DialogBase`/`Modal`（`:1382`/`:1785`）、`Text`/`Textf`（`:2725`/`:2838`）、`TextInput`（`:2787`）、`TextArea`（`:2737`）、`Select`（`:2279`）、`Switch`（`:2601`）、`Checkbox`（`:1068`）、`TooltipBase`（`:3082`）、`Toast`/`ToastViewportBase`（`:2909`/`:2943`）、`Spinner`（`:2459`）、`Divider`（`:1394`）。

**不要照搬 `SidebarSection`**：它是 Finder 风格可折叠分组（`api_gen.go:2374-2398`），而设置页分组标题**不可点击、不可折叠**。P0 建议自绘固定 rail：

```go
// 左 rail（固定 268px；<1024px 时 68px 图标模式）
Row(c).Width(268).GrowY().Background(surface)
  // 1) 返回：h-8 圆角 12 的 ghost 按钮
  Button(c, t("workspace.backToWorkspace")).Variant(Ghost).Height(32).Radius(12)
  // 2) 搜索入口：outline、h-28px、左图标
  Button(c, t("settings.search.title")).Variant(Outline).Height(28)
  // 3) 分组（不可点击标题 + 竖直列表）
  Column(c).Grow().Scroll(c, func() {   // Scroll 包内容，见 api_gen.go:2185
      for _, g := range groups {
          Text(c, g.Label).FontSize(12)         // text-ui-sm
          for _, it := range g.Items {
              Row(c).Height(32).Radius(12).Background(ifActive(it.ID, hover))
                  Icon(c, it.Icon)                 // size 16
                  Text(c, it.Label).FontSize(14)   // text-ui-base
          }
      }
  })
```

```go
// 右内容：面板框 + 固定顶栏 + 单滚动区 + 896px 居中列
Box(c).Grow().Border(1, border).Radius(12).Background(bg)
  Row(c).Height(48)                            // 面包屑行（biz: items>=2 才画）
  Box(c).Grow().Scroll(c, func() {             // 唯一滚动容器
      Column(c).Width(896).CenterX().PaddingX(32).PaddingBottom(40)
          Text(c, title).FontSize(24).SemiBold()      // 一级页；二级页隐藏
          for _, card := range cards {                // 每卡 = 一张圆角 12 卡片
              Column(c).Radius(12).Border(1, border).Background(card)
              for _, row := range card.Rows {
                  settingsRow(c, row)                 // 见下
              }
          }
  })
```

```go
// SettingsRow：默认 grid [1fr | 192px]，gap 16，px 16 py 12，行间 1px 分隔
Row(c).Padding(16, 12).BorderTop(1, border)
  Column(c).Grow()                      // 文字列：min 0
    Text(c, row.Label).FontSize(14).Medium()
    if row.Desc != "" { Text(c, row.Desc).FontSize(14).Color(subtle).MarginTop(4) }
  Box(c).Width(192)                     // 控件列，右对齐、gap 8
```

P0 落地顺序：
1. 外壳（268/68 两档 + 面板框 + 顶栏 + `max-w-4xl` 单滚动区）。
2. `SettingsGroupCard` + `SettingsRow`（default/wide 两变体）。
3. `general`（Select/Switch/Input+保存按钮）与 `appearance`（数字输入 + 双预览卡）两个分区。
4. 侧栏搜索（可用 mygo `Modal` + 自绘行；cmdk 无对应原语，键盘上下/Enter 需自实现）。
5. 其余分区按 §5.7 表格逐项补齐（资源页复用「分组标题 + 页头图标按钮 + 圆角列表」三件套）。

---

## 9. 相关规格索引

- `docs/ui/settings-sidebar-layout.md`（左右分栏、分组、搜索、阻塞隔离）
- `docs/ui/settings-form-layout.md`（表单卡片边界、操作栏顺序、Save→Cancel）
- `docs/ui/settings-header-breadcrumb.md`（面包屑层级与标题联动）
- `docs/ui/settings-header-action-buttons.md`（页头 28px 图标按钮）
- `docs/ui/settings-secondary-navigation.md`（`SettingsBackButton` 32px ghost）
- `docs/ui/settings-search-input.md`（`h-9 rounded-xl pl-9`）
- `docs/ui/settings-list-card-colors.md`、`settings-list-row-actions.md`、`settings-resource-row-navigation.md`
- `docs/ui/settings-resource-header-actions.md`（`… / ↻ / New` 顺序矩阵）
- `docs/ui/settings-empty-state.md`、`settings-usage-stats.md`
- `docs/ui/settings-model-provider-two-column-layout.md`（224px + `min-h-36rem`）
- `docs/ui/settings-appearance.md`、`settings-personalization.md`
- `docs/settings-narrow-layout.md`（`compact-web` 判据）
- `docs/ui/settings-command-source-filter.md`、`settings-community-link-config.md`（分区内筛选/链接细节）
- `docs/ui/project-memory-settings-navigation.md`（Memory 二级导航 → 面包屑）

---

## 10. 未确认项

1. **底层 workspace 的 `inert`**：规格要求设置页打开时下层 workspace `aria-hidden + inert`（`docs/ui/settings-sidebar-layout.md:78-94`），当前 `packages/ui` 源码未见设置层施加 `inert`，无法确认运行时是否由 Electron/其他层代管。
2. **侧栏背景 token**：规格写 `bg-sidebar`（`settings-sidebar-layout.md:6`），`SettingsPage.tsx:1516` 的 `<aside>` 无背景类；侧栏的实际底色来自 `DesktopWindowFrame`/外层未读部分的哪一层，未确认。
3. **268px vs 264px**：源码 `lg:grid-cols-[268px_...]`（`SettingsPage.tsx:1495`），规格 264px；如果复刻要同时满足两者需产品决策，本文按源码 268px。
4. **导航项 `h-8` 与规格 32px 一致性**：已一致（`Button size=lg` = `h-8`），但窄屏 `size-10` 的 40px 只在 `max-lg` 出现，与 68px 栏宽的 14px 左右留白是否另有约束，未确认。
5. **`automations` 内容列嵌套**：`AutomationsSection` 内再次套用 `SETTINGS_FRAME_CONTENT_CLASSNAME`（`AutomationsSection.tsx:1498`），父级也套了一次（`SettingsPage.tsx:1752`）。宽度同为 `max-w-4xl` 看不出差异，但水平 padding 是否叠加（`px-4` × 2）在窄屏下会改变有效行宽，未实测。
6. **`SettingsResourceGroupHeader` 两个实现**：`SettingsResourceGroupHeader.tsx:9`（count/hint）与 `SettingsResourceGroup.tsx:3`（count/actions）同名导出，不同分区引用不同，文档按引用处区分；是否有意统一未确认。
7. **空态/列表卡背景一致性**：`settings-list-card-colors.md:5-7` 写 `bg-card`，`SettingsResourceList` 与 `SubagentsSection` 用 `bg-surface`（`SettingsResourceGroup.tsx:39`、`SubagentsSection.tsx:1813`）；本文按源码记录，视觉差异需人工核对。
8. **`usage` 分区标题与 tabs 同行**：`SettingsPage.tsx:1761-1782` 的结构已确认，但 tabs 在窄屏是否换行由 `flex-wrap` 决定，未逐一实测中文长标签。
9. **`remoteDevices` 的 loading 文案分支**：`sharedSettings ? "settings.source.empty" : "common.loading"`（`SettingsPage.tsx:2035-2039`）依赖 `sharedSettings` 是否加载完成，具体时序未验证。
10. **`shares` 分区是否在 Web 隐藏**：`settingsPageConfig.ts:274-285` 把 `shares` 列为 desktop-only，但 `Root` 是否另有 Web 入口（如分享落地页）未确认。
