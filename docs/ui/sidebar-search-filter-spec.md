# 侧栏任务搜索与视图筛选（Sidebar Task Search & View Filter）

> 对应原版：`packages/ui/src/project-sidebar/ProjectSidebarListHeader.tsx`（列表头两个图标）
> 与 `packages/ui/src/TaskSearchDialog.tsx`、`packages/ui/src/command-center/CommandCenterDialog.tsx`
> 状态：2026-11-19 落地。

## 1. 背景与缺口

Go 版侧栏「任务列表」标题行右侧画了 🔍 与 ☰ 两个图标，但它们是**只画了图标，没有绑定任何点击动作**
（旧 `shell_view.go` 直接 `action.ActionIcon(...)` 丢弃返回值）。原版的行为是：

| 图标 | 原版行为 | 目标行为 |
| --- | --- | --- |
| 🔍 `Search` | 打开命令中心（`Cmd/Ctrl+K`），按标题与对话正文搜索任务，命中正文时给摘要片段 | 打开任务搜索弹窗，按标题 + 用户/助手正文搜索，命中处给片段 |
| ☰ `ListFilter` | 打开视图菜单：按项目 / 按分组 / 最近更新 / 按未读，选择持久化到用户偏好 | 同左，写入 `~/.cofellow/ui-state.json` |

原版 🔍 实际打开的是「命令中心」，里面还含「操作」与「文件」两个分区（`CommandCenterDialog.tsx`）。
本期只实现其中的**任务搜索**（与按钮 a11y 名「搜索任务」一致）；操作/文件分区按需后续补，
不在本 spec 内。

## 2. 状态所有者

| 事实 | 所有者 | 说明 |
| --- | --- | --- |
| 搜索弹窗开/关、查询词、选中项 | `ChatApp.SidebarSearch`（`SidebarSearchState`） | 纯 UI 瞬时状态，不落盘 |
| 搜索索引（会话正文的可搜索文本） | `session.SearchIndex` | 由 `SearchIndex` 独占，按文件 mtime+size 增量重建 |
| 当前视图（projects/grouped/timeline/unread） | `ChatApp.SidebarFilter.View` | 唯一事实；落盘 `ui-state.json` 的 `sidebarView` |
| 视图菜单开/关、分页上限 | `ChatApp.SidebarFilter` | UI 瞬时状态 |
| 会话标题/正文 | `SessionStore` | 索引只读，不复制为第二事实源 |

禁止：
- 在 UI 层另存一份「搜索结果」作为事实（结果每帧由查询词派生）；
- 把 `SessionMeta` 的标题写进索引缓存后当作最新标题（标题以索引重读的文件为准，文件变更会刷新）。

## 3. 搜索语义（对齐原版 `taskIndexRepo.ts`）

1. **匹配范围**：会话标题 + 用户/助手的正文文本。
   - 跳过 `system` / `tool` 消息；
   - 跳过 `reasoning` 块与工具调用参数（原版只索引可见正文）；
   - 每个会话最多收录 32 000 个字符（原版 200 000，Go 版按内存预算收敛，避免 300+ 会话常驻双份文本）。
2. **大小写**：不敏感（`strings.ToLower` 比较；中文不受影响）。
3. **排除归档会话**（原版 `TaskSearchDialog` 用 `kind: "active"`）。
4. **排序**：置顶优先，其余按 `UpdatedAt` 倒序（与 `ListSessions` 一致）。
5. **摘要片段**（`buildSearchSnippets` 的移植）：
   - 以前缀 20 / 后缀 72 个**rune** 为中心截窗，单条最多 140 个 rune；
   - 最多 4 条，窗口重叠的只保留第一条；
   - 标题命中但正文未命中时，回退一条整段摘要，避免标题下方空白；
   - 窗口前后截断时补 `...`，连续空白折叠成一个空格。
6. **空查询**：展示「近期任务」（按上面的排序，最多 9 条），与原版搜索弹窗打开时的默认视图一致。

## 4. 视图筛选语义（对齐原版 `ProjectSidebarListHeader` + `view.ts`）

| 视图 | 行集合 | 排序 |
| --- | --- | --- |
| 按项目（默认） | 现有行为：项目树 + 未归类任务 | 现有行为 |
| 按分组 | 按 `Session.GroupID` 分组；无分组的会话进「未分组」 | 组内 `UpdatedAt` 倒序 |
| 最近更新 | 全部未归档会话，平铺 | `UpdatedAt` 倒序，日期分段 |
| 按未读 | 仅 `Unread && !Archived` | `UpdatedAt` 倒序 |

- 日期分段（`timelineDates.ts` 的移植）：今天 / 昨天 / N 天前（≤3 天）/ 本周 / 上周 / 本月 / 上月 / 更早。
  周起点按中文习惯从周一开始。
- 分页：最近更新与按未读每页 20 条 + 「显示更多」；「按项目/按分组」沿用现有 5 条分页。
- 分组的写入入口只有任务右键「移动到分组」（以及其中的「新建分组…」）；新建任务默认不分组。
  分组列表与创建规则见 [sidebar-task-groups-spec.md](sidebar-task-groups-spec.md)。
- 视图菜单每项前有勾选标记表示当前视图；选择后**立即**切视图并落盘。

## 5. 交互

| 交互 | 行为 |
| --- | --- |
| 点击 🔍 / `Ctrl+K` | 打开搜索弹窗；输入框自动聚焦 |
| 输入 | 实时重算（查询词变化才重算，不是每帧） |
| ↑ / ↓ | 在结果间移动选中项（循环） |
| Enter | 打开选中项并关闭弹窗 |
| Esc / 点击遮罩 | 关闭弹窗并清空查询 |
| 点击结果行 | 打开该会话并关闭弹窗 |
| 点击 ☰ | 打开视图菜单；再点或点外部关闭 |
| 选择菜单项 | 切换视图、落盘、关闭菜单 |

弹窗内的热键走 `TextInput.OnTextKey`，回调里只改 `ChatApp` 状态，不持有渲染期 `Element`
（见 `mygo-ui-element-lifecycle` 的坑）。

`Ctrl+K` 注册在 `View` 根部（`renderSidebarSearchModal` 内），依赖 mygo 的
「modal 打开时 `Context.Shortcut` 返回 false」语义自动避让其它弹窗与设置页。

## 6. 验收场景

1. 侧栏 🔍 可点击；点击后弹窗出现，输入框获得焦点。
2. 输入只在会话正文中出现过的词，结果行出现该会话且带命中片段。
3. 输入只匹配标题的词，结果仍然出现（片段回退为正文摘要）。
4. 命中结果点击后：弹窗关闭、当前会话切换、输入框清空。
5. `Ctrl+K` 打开同一弹窗；弹窗打开时 `Ctrl+K` 不重复打开。
6. 归档会话不出现在搜索结果里。
7. ☰ 菜单列四项，当前项有勾选；选「最近更新」后侧栏改为日期分段列表。
8. 关闭应用重开后视图仍是上次选择（`ui-state.json` 的 `sidebarView`）。
9. 「按未读」只显示有未读标记的会话；打开会话后该行消失。
