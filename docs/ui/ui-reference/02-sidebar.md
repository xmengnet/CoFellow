# 左侧工作区侧栏（Sidebar）

> 入口：`packages/ui/src/WorkspaceSidebar.tsx`（兼容导出）→ `packages/ui/src/project-sidebar/index.tsx`（`ProjectSidebar`）
> 平台：Desktop Electron / 普通 Web；手机远控复用同一组件但裁剪入口（见 `08-web-mobile.md`）
> 复刻优先级：**P0**（任务列表 + 新建任务 + 底部区；项目树/分组/文件树按 P1 补齐）
>
> **已确定决策**（2026-11-17）：
> 1. 视觉采用 **Lobe 默认 token**（`theme.Apply`），侧栏尺寸仍按本文的 264px 规格。
> 2. 收起行为：**264px ↔ 完全隐藏**（用 `layout.DraggablePanel` Left 或自研 split，不用 Lobe `DraggableSideNav` 的 64px rail）。
> 3. 聊天专用组件自研组合；侧栏任务行同样用 Lobe 原语 + MyGo `ui.List` 自绘。

---

## 1. 职责与层级

侧栏是窗口级导航的唯一入口（顶部没有工作区 tab 条，见 `01-app-shell.md` §1.3）。自上而下四段：

1. **顶部拖拽留白**：`h-12`，`[app-region:drag]`，让 macOS 红绿灯/Win 窗控不压住内容（`project-sidebar/index.tsx:244-246`）。
2. **主导航**：新建任务、Automations、插件市场、扩展 `nav.primary`（`ProjectSidebarNavigation.tsx:31-80`）。
3. **任务列表**：列表头（标题/搜索/视图切换）+ 可滚动区域（项目树 / 分组 / 时间线 / 未读四种视图）。
4. **底部区**：`WorkspaceSidebarFooter`（头像/计划徽标/用量/主题/语言/设置/登录，`WorkspaceSidebarFooter.tsx:235`）。

侧栏自身**没有背景色**（透明，露出窗口根背景），也没有边框；与主区之间靠 4px 拖拽把手分隔（`01-app-shell.md` §3）。

## 2. 整栏线框图（264px）

```
┌──────────────────────────── 264px ────────────────────────────┐
│ h-12  [app-region:drag]                                       │
├───────────────────────────────────────────────────────────────┤
│ px-2 py-3 gap-1                                               │
│ ┌───────────────────────────────────────────────────────────┐ │
│ │ ✚  新建任务                                        ⌘N     │ │ h-8
│ │ 🕘  自动化                                                │ │ h-8
│ │ 🧩  插件市场                                              │ │ h-8
│ └───────────────────────────────────────────────────────────┘ │
├───────────────────────────────────────────────────────────────┤
│ border-t border-border/50 pt-3                                │
│  任务列表                            🔍      ☰               │ 列表头 px-2 pb-2
│ ┌───────────────────────────────────────────────────────────┐ │
│ │ 已置顶                                                    │ │
│ │  • 任务 A                                   2 分钟前      │ │ ~28px
│ │ 项目 A                                              ⌄     │ │ h-8
│ │  • ● 重构 composer                          12:30        │ │ ~28px
│ │  •      设计稿走查                          昨天          │ │ ~28px
│ │ 项目 B                                              ⌄     │ │ h-8
│ │  …                                                        │ │
│ │ 显示更多                                                  │ │
│ └───────────────────────────────────────────────────────────┘ │
│  ↑ flex-1 overflow-y-auto（ScrollFadeViewport，只纵向）        │
├───────────────────────────────────────────────────────────────┤
│ px-4 pt-2 pb-4 gap-2.5                                        │
│ [头像] 用户名                         [设置]                  │
│ [用量摘要 / 计划徽标 / 升级入口]                               │
└───────────────────────────────────────────────────────────────┘
```

## 3. 尺寸与样式表

| 区域 | 尺寸/约束 | 布局 | 背景/边框/圆角 | 滚动 | 源码 |
| --- | --- | --- | --- | --- | --- |
| 侧栏根 | 宽 264px（默认=最小），最大容器 50%；收起 0 | `flex h-full min-h-0 flex-col overflow-hidden` | 透明 | 无 | `app-shell/WorkspaceShellLayout.tsx:144-150,2667-2700`、`project-sidebar/index.tsx:243` |
| 顶部留白 | `h-12`(48px)，远控手机 `max-md:hidden` | 块级 `[app-region:drag]` | — | — | `project-sidebar/index.tsx:244-246` |
| 内容容器 | `relative min-h-0 flex-1 overflow-clip` | 绝对内层 `inset-0 flex flex-col` | — | 内部列表滚 | `project-sidebar/index.tsx:248-253` |
| 主导航 | `px-2 py-3`，`gap-1` | `flex flex-col` | — | — | `ProjectSidebarNavigation.tsx:37` |
| 新建任务行 | `h-8`(32px)，`rounded-lg`，`pl-2.5 pr-2.5`，`gap-2` | `inline-flex items-center` | hover `bg-surface-hover`；禁用 `text-foreground-subtlest` | — | `NewTaskButtonGroup.tsx:28-40` |
| 导航按钮（自动化/插件） | `size=lg` → `h-8`，`w-full justify-start gap-2` | `Button ghost` | 选中 `bg-selected text-foreground` | — | `ProjectSidebarNavigation.tsx:42-79` |
| 列表区容器 | `border-t border-border/50 pt-3` | `flex min-h-0 flex-1 flex-col` | 上边框 | 内部滚 | `project-sidebar/index.tsx:257-260` |
| 列表头 | `px-2 pb-2`，`gap-1`；标题 `px-2.5 text-ui-base font-medium text-foreground-subtle` | `flex items-center` | — | — | `ProjectSidebarListHeader.tsx:35-44` |
| 列表头按钮 | `icon-sm`（24×24），图标 `size-3.5`(14px) | ghost | `text-foreground-subtle`，hover `text-foreground` | — | `ProjectSidebarListHeader.tsx:60-70,78-88` |
| 滚动区 | `flex flex-col gap-3 pb-3`，`overflow-x-hidden` | `ScrollFadeViewport` | 边缘渐隐 mask | **只纵向** | `project-sidebar/index.tsx:269-334` |
| 项目行 | `h-8`(32px)，`ml-2`，`rounded-lg`，`gap-1`，`pr-1` | `flex items-center` | hover `bg-surface-hover`；拖拽落点 `bg-accent` / 蓝框 | — | `ProjectNodeContent.tsx:232`、`ProjectNode.tsx:139` |
| 任务行（默认） | `py-1` + 首行 20px ≈ **28px**；`pl-2.5 pr-1`，`gap-2`，`rounded-lg` | `flex items-center` | 选中 `bg-selected`；hover `bg-surface-hover` | 行内不滚 | `TaskListItem.tsx:630-637` |
| 任务行（timeline 变体） | `py-1.5`，首行 + 元信息行 ≈ **48px** | `items-start` 纵向两行 | 同上 | — | `TaskListItem.tsx:633-637,685-728` |
| 任务前置状态槽 | `size-4`(16px) | 居中 | error 6px 红点；unread 7px 蓝点；loading 14px 旋转 | — | `TaskListItem.tsx:645-680` |
| 分组头 | `h-8`(32px)，`mb-0.5`，`pl-1.5 pr-1`，`rounded-lg` | `flex items-center gap-1` | hover `bg-surface-hover` | — | `grouped/types.ts:42-47` |
| 分组行 | `min-h-7`(28px)，首行 `h-7`，`pl-2.5 pr-1` | 纵向列 | 透明/hover | — | `grouped/types.ts:50-53` |
| 分组内容缩进 | `ml-4 border-l py-px pl-2` | — | 左边框 | — | `grouped/types.ts:49` |
| 分组计数 | `min-w-5 rounded-full bg-tag/50 px-1.5 py-0.5 text-ui-sm` | inline-flex | — | — | `grouped/types.ts:48` |
| 底部区 | `px-4 pt-2 pb-4`，`gap-2.5` | `flex flex-col` | — | — | `WorkspaceSidebarFooter.tsx:235` |
| 头像行 | `Button ghost size=lg`（h-8），`justify-start gap-2`，`pl-0` | `flex min-w-0 flex-1` | 透明 | — | `WorkspaceSidebarFooter.tsx:240-256` |
| 文件树行 | **28px**（`h-7`），`gap-1.5`，`pr-2 py-1`，`rounded-lg` | `flex items-center` | 选中边框 `--color-input-border-focused`；hover `bg-surface-hover` | 虚拟列表 | `workspace-file-tree/WorkspaceFileTreeRowView.tsx:250-252`、`docs/ui/workspace-file-tree.md` |

## 4. 组件树与关键伪代码

```
aside  (264px, flex col, overflow-hidden)                 project-sidebar/index.tsx:243
├─ div.h-12 [app-region:drag]
└─ div.relative.min-h-0.flex-1.overflow-clip
   └─ div[data-project-sidebar-panel=navigation] absolute inset-0 flex col
      ├─ ProjectSidebarNavigation                         :255
      │  ├─ [WebRemote] WebRemoteControlDeviceHeader
      │  ├─ NewTaskButtonGroup                            (h-8)
      │  ├─ Button 自动化                                  (h-8)
      │  ├─ Button 插件市场                                (h-8)
      │  └─ NavPrimarySlot (扩展)
      ├─ div[data-testid=sidebar-task-list-region] flex-1 border-t pt-3
      │  ├─ ProjectSidebarListHeader                      :261
      │  │  ├─ 标题 "taskList.title"
      │  │  ├─ [grouped 工具栏 slot]
      │  │  ├─ 搜索按钮 (Cmd+K)
      │  │  └─ 视图菜单 (projects/grouped/timeline/unread)
      │  └─ div.relative.flex-1
      │     ├─ div (grouped sticky 占位)
      │     └─ ScrollFadeViewport overflow-x-hidden
      │        └─ div.flex.flex-col.gap-3.pb-3
      │           ├─ ProjectTaskRows kind=pinned / 当前视图
      │           ├─ SortableProjects (置顶项目)
      │           ├─ ProjectSections / TaskGroupedView
      │           └─ loading / error 行
      └─ WorkspaceSidebarFooter                           :336
```

骨架伪代码（Go/mygo，按决策）：

```go
// 外壳：左侧 264 ↔ 0，用 DraggablePanel(Left) + 外部开关
layout.DraggablePanel(c, &sidebarWidth, &sidebarOpen, layout.DraggablePanelProps{
    Placement: layout.Left, MinSize: 264, MaxSize: 520, NoToggle: true,
}, func() {
    theme.Apply(c)
    sidebarView(c)
})
```

## 5. 行级解剖

### 5.1 新建任务行（`NewTaskButtonGroup`）

- 高 32px，圆角 8，左侧 `MessageCirclePlus` 16px，文案 `taskList.newThread`（「新建任务」），右侧快捷键 `⌘N`/`Ctrl+N`（`text-ui-xs text-foreground-subtlest`）。
- 整行可点，hover `bg-surface-hover`；对应原版「新建任务」入口（`NewTaskButtonGroup.tsx:28-40`）。

### 5.2 项目行（`ProjectNodeContent`）

- 高 32px，`ml-2`，左侧折叠箭头 + 项目文件夹图标 16px + 项目名（`text-ui-base text-foreground-subtle`），右侧可选置顶图标/远程设备标签/未读数/更多按钮。
- hover 或 focus-within 才显示右侧操作（`opacity-0 → 1`）；触屏设备常显（`ProjectNodeContent.tsx:333`）。
- 展开后渲染项目内任务行；空项目显示「新建任务」入口。

### 5.3 任务行（默认视图，`TaskListItem`）

| 槽位 | 内容 | 规格 |
| --- | --- | --- |
| 前置状态槽 | error 红点 6px / unread 蓝点 7px / loading 旋转 14px / 无状态留空 | `size-4`，槽位始终占位 |
| 标题 | 任务标题，单行，右侧渐隐（非省略号） | `text-ui-base text-foreground` |
| 交互徽标 | 权限/问答等待：`TaskInteractionBadge`（`h-5`，success surface） | 有等待交互时替代时间显示 |
| 元信息 | 相对时间、变更摘要、cron/off-peak 图标、worktree 标签 | `text-ui-sm text-foreground-subtle` |
| hover 操作 | 置顶/归档/更多，默认 `opacity-0`，hover/focus 显示 | 触屏常显 |

- 选中态 `bg-selected`；hover `bg-surface-hover`；不为每行画分隔线（靠行圆角与留白）。
- 双击重命名（`renameOnDoubleClick`），归档需行内二次确认（Esc/外部点击取消）。
- 分页：普通视图每次 5 条 + 「显示更多」，时间线/未读每次 20 条；置顶最多 20 条（`ProjectTaskRows.tsx:105-112`）。

### 5.4 分组视图（`TaskGroupedView`）

- 分组头 32px：颜色点 + 组名 + 计数徽标 + hover 操作（新建任务/更多）。
- 组内容 `ml-4 border-l pl-2`，行 28px，首行标题 + 右侧元信息；行下可挂工作流运行行。
- 草稿行：虚线边框 `h-8 rounded-lg border-dashed`，点击在组内新建任务（`grouped/task-item.tsx:32-46`）。

### 5.5 时间线 / 未读视图

- 时间线按日期分组（今天/昨天/更早），行使用 `variant="timeline"`：首行标题，第二行工作区名 + 时间 + 变更摘要。
- 未读视图只显示有 `unreadAt` 的任务，行前置蓝点。

### 5.6 文件树行（`FileManagerPane` / `WorkspaceFileTree`）

- 行高 28px，基础左内边距 8px，每级缩进 12px；缩进区绘制 1px 竖向引导线（`WorkspaceFileTreeRowView.tsx:250-303`）。
- 目录单击展开/收起；文件单击打开右侧 Preview；Git 变更字母 `M/A/D/R/U` 在文件名右侧，目录用 `●` 聚合提示。
- 虚拟滚动（`@tanstack/react-virtual`），sticky 目录头；行选中边框 `--color-input-border-focused`。

## 6. 底部区（WorkspaceSidebarFooter）

```
px-4 pt-2 pb-4, gap-2.5
┌────────────────────────────────────────────┐
│ [Avatar 32] 用户名                 [⚙]     │  h-8
│ 计划徽标 / 用量摘要 / 升级入口（可选）       │
└────────────────────────────────────────────┘
```

- 头像 + 用户名是**设置菜单入口**（不是登录按钮）：菜单内含语言、主题（system/zai-dark/zai-light）、界面模式、设置、登录/退出（`WorkspaceSidebarFooter.tsx:240-360`）。
- 计划徽标/用量摘要为远程/账号态，单机版 P2（可隐藏或显示本地 token 用量）。
- 设置页复用同一 footer（`settingsButtonMode="back"`，`max-lg:hidden`）。

## 7. 交互与状态

| 交互 | 行为 | 源码 |
| --- | --- | --- |
| 视图切换 | `projects` / `grouped` / `timeline` / `unread`，存偏好 | `ProjectSidebarListHeader.tsx:94-140` |
| 搜索 | 打开命令中心（`Cmd/Ctrl+K`），不是本地过滤框 | `ProjectSidebarListHeader.tsx:60-70` |
| 新建任务 | 顶层新建省略项目归属，继承当前项目 | `project-sidebar/index.tsx:254` |
| 置顶 | 项目/任务可置顶，置顶区在列表顶部 | `ProjectSections.tsx`、`ProjectTaskRows.tsx` |
| 拖拽排序 | 项目可排序；任务可跨项目/分组拖拽 | `ProjectNode.tsx:60-140`、`grouped/useGroupedDrag.ts` |
| 行内操作 | hover 显示置顶/归档/更多；右键菜单同源 | `ProjectNodeContent.tsx:333-405`、`TaskListItemContextMenu` |
| 归档确认 | 行内二次确认，Esc/外部点击取消 | `TaskListItem.tsx:243-290` |
| 重命名 | 双击标题进入内联编辑；Enter 保存/Esc 取消 | `TaskRenameDialog`、`renameOnDoubleClick` |
| 未读 | 未读点 + 未读视图；打开任务清除 | `docs/ui/task-unread-state.md` |
| 收起/展开 | 顶部浮层按钮或 Header 按钮；264→0，宽度过渡 200ms | `01-app-shell.md` §6 |

## 8. Lobe MyGo 落地建议（按已定决策）

| 原版元素 | Lobe/MyGo 实现 | 说明 |
| --- | --- | --- |
| 侧栏容器 | `layout.DraggablePanel{Placement: Left, MinSize: 264, NoToggle: true}` + 外部开关 | 精确 264↔0；Lobe 的 `DraggableSideNav` 是 280↔64 rail，不采用 |
| 主导航按钮 | `action.Button{Variant: Text/Filled, Size: Large}` | Lobe Button 高度 24/32/40；`Large`=40，需用 `.Height(32)` 或选 `Middle`(32) |
| 新建任务行 | `ui.ButtonBase` + `lucide.MessageCirclePlus` + `display.Hotkey` | 高度 32、圆角 `tk.BorderRadius` |
| 列表头 | `display.Text` + `action.ActionIcon{Size: Small}` | 视图切换用 `overlay.DropdownMenu`；注意 Lobe Dropdown 目前无 radio/submenu（TODO P1），可用 `field.Select` 或自绘 |
| 任务行 | 自绘行（`ui.ButtonBase` + `display.Text` + `feedback.Badge` + `action.ActionIconGroup`）放进 MyGo `ui.List`（虚拟化、`ListState.FollowEnd` 用于列表回底） | Lobe `display.List` 不虚拟化，任务多时会卡 |
| 项目行 | 自绘 `ui.ButtonBase` + `lucide.ChevronRight/Folder` + `display.Text`；展开用 `ui.AccordionBase` 或本地 expanded map | 文件树不用 Collapsible，用 expandedPaths |
| 分组头 | `layout.Block{Variant: Borderless, Clickable: true}` + `display.Tag` 计数 | — |
| 底部头像 | `display.Avatar` + `overlay.DropdownMenu` + `feedback.Badge` | 账号项单机 P2 隐藏 |
| 文件树 | 自绘虚拟列表（MyGo `ui.List`）+ `lucide.File/Folder` + `display.Text`；行高 28 | Lobe 无 Tree 组件 |
| 滚动 | `layout.ScrollArea{Direction: Vertical, Fade: true}` | Lobe 细滚动条 + 边缘渐隐，接近原版 ScrollFadeViewport |
| 搜索/视图菜单 | `overlay.DropdownMenu`（flat items）或 `field.Select` | 子菜单未实现前不要用 |

建议文件划分：

```
internal/ui/sidebar/
├─ sidebar.go        // DraggablePanel + 导航 + footer 组装
├─ nav.go            // 新建任务/Automations/插件市场
├─ task_list.go      // 虚拟列表 + 行组件
├─ project_tree.go   // 项目树 + 分组
├─ file_tree.go      // 文件树（P1）
└─ footer.go         // 头像/主题/语言/设置
```

## 9. 相关规格索引

- `docs/ui/workspace-sidebar-navigation.md`、`workspace-sidebar-footer.md`、`workspace-sidebar-scroll-mask.md`
- `docs/ui/sidebar-task-view-switcher.md`、`sidebar-task-timeline-groups.md`、`sidebar-tooltips.md`、`sidebar-show-more-typography.md`
- `docs/ui/task-grouped-view.md`、`task-row-hover-details.md`、`task-item-title-overflow.md`、`task-unread-state.md`、`task-list-context-menu.md`、`task-empty-result-state.md`、`pinned-task-storage.md`
- `docs/ui/workspace-file-tree.md`、`workspace-file-tree-html-browser.md`
- `docs/ui/sidebar-purpose-section-order.md`、`sidebar-coding-plan-usage.md`（单机 P2）

## 10. 未确认项

1. 任务默认行实际渲染高度：`py-1` + 20px 行高 = 28px，但设计稿可能按 32px 标注；实现时以 28px 为准并实测。
2. `ProjectSections` 的「显示更多」分页具体阈值（普通 5/时间线 20）以 `ProjectTaskRows.tsx:105-112` 为准，项目内任务是否同一分页未逐行核对。
3. Lobe `DropdownMenu` 的 radio/submenu 未实现，视图切换菜单需要替代方案（`Select` 或自绘）。
4. 文件树 sticky 目录头的精确触发线（`28px × 吸顶层数`）需要运行时验证。
5. 侧栏收起后顶部浮层按钮的重新布局（原版 `DesktopTopOverlay` 宽度跟随 `--workspace-sidebar-panel-width`）需要在 Go 壳里单独处理。
