# 侧栏项目行菜单与任务分组（Sidebar Project Menu & Task Groups）

> 对应原版：`packages/ui/src/project-sidebar/ProjectNodeContent.tsx`（项目行 hover 更多 + 右键同源菜单）、
> `packages/ui/src/project-sidebar/grouped/task-context-menu-content.tsx`（任务的「移动到分组」子菜单）
> 状态：2026-11-20 落地。

## 1. 背景与缺陷

Go 版侧栏存在两处「画了入口但没有行为」的问题：

1. 项目行悬停时出现的「⋯」图标只渲染了 `action.ActionIcon`，返回值被丢弃，
   点击没有任何反应；项目菜单实际只能从右键打开。
2. 任务右键菜单的「移到分组」子菜单是**假数据**：
   - 条目来自 `GroupOptions()` 的硬编码 `["对话", "核心工具", "杂项研究", "临时任务"]`；
   - 「New Group」把任务移进一个字面量为 `"New Group"` 的组，不是用户创建的分组；
   - 移动成功只写 `StatusMessage`，而这个字段当前没有任何渲染出口；
   - 默认「按项目」视图不展示分组，点击后界面没有任何可见变化；
   - 新建任务默认被塞进 `GroupOptions()[0]`（即「对话」），凭空制造了一个用户没建过的分组。

结果就是「展示的和点击的都没法用」。

## 2. 产品规则

### 2.1 项目行菜单

- 项目行悬停操作里的「⋯」与右键**打开同一个菜单**，条目、顺序、禁用态完全一致。
- 唯一实现方式：项目行上挂一个 `ui.ContextMenuBase`；右键由 mygo 在指针处展开，
  「⋯」点击把同一个 `open` 置为 true，由 mygo 在行下方展开。
- 不新增第二套菜单或第二份条目清单，避免两处漂移。
- 菜单条目（沿用现状）：新建任务 / 查看文件 / 在文件管理器中打开 / 编辑项目 / 置顶 /
  移除项目（危险色）/ 分隔线 / 管理项目...。

### 2.2 任务分组

- **分组事实只有一处**：`Session.GroupID`（字符串）。不引入独立的分组表，
  与 `docs/ui/sidebar-search-filter-spec.md` §4「按分组」的既有口径一致。
- 「移动到分组」子菜单的条目**从会话元数据派生**：
  1. `移出分组`：仅当任务已有分组时出现；
  2. 分隔线；
  3. 已有分组（全部会话 `GroupID` 去重、按名称排序）：当前所在分组禁用；
     没有分组时显示一行禁用的「暂无分组」；
  4. 分隔线 + `新建分组…`。
- 归档会话上的组名也参与派生：组内任务可能暂时全部归档，但组名不应从菜单里消失。
- `新建分组…` 打开一个名称输入弹窗；名称留空时使用默认名「新分组」。
  创建动作 = 把当前任务移动到该名称下；创建成功后关闭弹窗并轻提示。
- 新建任务（草稿提交）**不再自动分配分组**，`GroupID` 为空，进入「按分组」视图的
  「未分组」。需要分组时由用户显式移动。
- 移动结果用 Toast 反馈，不再写无人渲染的 `StatusMessage`；
  实际可见位置是「按分组」视图（「按项目」视图不展示分组，符合原版信息架构）。

## 3. 状态所有者

| 事实 | 所有者 | 说明 |
| --- | --- | --- |
| 项目菜单开/关 | 项目行元素的 `ui.Local("projectContextMenu")` | mygo 菜单引擎读写；「⋯」只翻转它 |
| 任务菜单开/关 | 任务行元素的 `ui.Local("taskContextMenu")` | 既有实现，不变 |
| 分组归属 | `Session.GroupID` / `SessionStore` | 唯一事实；移动走 `UpdateSessionProjectAndGroup` |
| 子菜单可选分组 | `ChatApp.sidebarGroupNames` | **渲染投影**：每帧由 `sidebarRenderTaskViews` 从会话元数据重建，不落盘 |
| 新建分组弹窗草稿 | `ChatApp.CreateGroupModalOpen` / `NewGroupName` / `GroupTargetSessionID` | 纯 UI 瞬时状态，不落盘 |

禁止：
- 在 UI 层保存第二份「分组清单」当作事实；
- 在渲染阶段顺手写 `Session.GroupID`（只能由用户菜单动作触发）。

## 4. 接口

```go
// 派生：去重 + 排序；包含归档会话上的组名，空串忽略。
func SidebarGroupOptions(metas []session.SessionMeta) []string

// 移动任务；空串表示移出分组。成功时 Toast，失败时错误 Toast 并返回 false。
func (app *ChatApp) MoveSessionToGroup(id, group string) bool

// 移动任务到项目；空串表示移出项目成为独立任务。成功时 Toast 并继承目标项目执行偏好。
func (app *ChatApp) MoveSessionToProject(id, projectID string) bool

// 项目行菜单：返回 mygo 菜单的 open 指针，「⋯」点击时翻转它。
func (app *ChatApp) projectContextMenu(c *ui.Context, row ui.Element, p *ProjectItem, tk *theme.Tokens) *bool

// 新建分组弹窗；确认后调用 MoveSessionToGroup 并关闭。
func (app *ChatApp) renderCreateGroupModal(c *ui.Context)
```

## 5. 事件顺序

### 5.1 「⋯」打开项目菜单（同一帧）

```
pointer down on ⋯
  → ActionIcon.Clicked() == true
  → *projectMenuOpen = !*projectMenuOpen
  → ContextMenuBase(row, projectMenuOpen) 读到 open == true
  → mygo 在项目行下方展开菜单
  → 点击条目：menuRow.Clicked() → handleProjectContextMenuAction → 菜单关闭
```

右键路径：mygo 记录 `rt.menu.asked = row.id` → 下一帧 `ContextMenuBase` 在指针处展开，
条目由同一个 builder 渲染。

### 5.2 移动任务到已有分组

```
任务行右键 → ContextMenuBase(task)
  → 悬停/点击「移动到分组」→ 子菜单（SidebarGroupOptions）
  → 点击组名 → MoveSessionToGroup(id, group)
      → LoadSession(id) 取 ProjectID
      → UpdateSessionProjectAndGroup(id, sameProjectID, group)
      → CurrentSession.GroupID 同步（若正是当前会话）
      → Toast「已移动到分组 / <group>」
  → 「按分组」视图下一帧按新 GroupID 重组
```

### 5.3 新建分组

```
子菜单「新建分组…」→ CreateGroupModalOpen = true, GroupTargetSessionID = taskID
  → 输入名称（空 → 「新分组」）→ 创建
  → MoveSessionToGroup(taskID, name) 成功 → 关闭弹窗
```

## 6. 验收场景

1. 悬停项目行出现「⋯」；点击后出现与右键完全相同的菜单（含「移除项目」「管理项目...」）。
2. 点击「⋯」不会顺带展开/收起项目。
3. 右键项目行仍在指针处打开同一菜单。
4. 悬停的另外两个图标（「查看文件」「在项目中新建任务」）只执行各自动作，
   不得弹出项目上下文菜单；「是否点了悬停图标」与「是否翻转菜单 open」必须是两个独立信号。
5. 任务右键「移动到分组」子菜单只出现真实分组 + `移出分组`（有分组时）+ `新建分组…`；
   不再出现「对话 / 核心工具 / 杂项研究 / 临时任务」这类硬编码。
6. 点击已有分组：`Session.GroupID` 落盘为该组名；切到「按分组」视图能看到任务在该组下。
7. 当前所在分组在子菜单中禁用，重复点击不产生写入。
8. 「新建分组…」输入名称并确认后，任务落在该组；名称为空时落在「新分组」。
9. 「移出分组」后任务回到「按分组」视图的「未分组」。
10. 新建任务（草稿提交）的 `GroupID` 为空，不会自动进入任何分组。
11. 分组移动失败（存储报错）时弹错误 Toast，任务归属不变。
12. 任务右键「移动到项目」子菜单展示全部可用项目与「移出项目」选项；点击后将会话 ProjectID 落盘至 SQLite，并触发项目模型与权限偏好继承。
13. 项目实体统一收口至内核 `internal/project.Store`，共享 SQLite 数据持久化与 `projects.json` 自动平滑迁移。

## 7. 非目标

- 独立的分组注册表、分组颜色、分组重命名/删除、拖拽排序（原版由 task-groups 服务提供；
  Go 版当前仍是字符串分组，本期不扩展）。
- 「按项目」视图中展示分组徽标。
- 项目菜单里「置顶 / 编辑项目」的持久化语义（本期只保证入口可达，行为沿用现状）。
