# Web 侧栏项目分组与 LobeHub 视觉规范

> 适用：`apps/zcode-go/web`
> 状态：2026-11-22 落地
> 关联：`docs/web/web-api-spec-and-progress.md`（PATCH 会话移动项目）、`docs/ui-reference/02-sidebar.md`（原生侧栏信息架构）、`docs/web/web-ui-spec-and-progress.md`（Web 进度）

## 1. 目标与边界

### 1.1 目标

1. 侧栏从「平铺列表 + 项目下拉过滤」改为「置顶 / 项目折叠组 / 任务组 / 孤儿组 / 已归档」。
2. 视觉采用 LobeHub 默认设计语言：单色主色、12/14/16 字号、4px 间距、fill 代替边框、单行 32–36px 行高。
3. 用单侧栏替代「56px rail + 270px 列表」的双列结构，与原生版信息架构一致。
4. 所有项目/会话管理动作走正常弹窗与菜单，禁止 `prompt()` / `alert()` / `confirm()`。
5. 插件市场先提供导航入口与占位页，不伪造真实功能。

### 1.2 非目标

- 拖拽排序、跨项目拖拽（P2）。
- 自定义任务分组（`GroupID` 的 UI 暂不暴露）。
- 未读计数、运行状态徽标（后端字段已有，但本期不渲染）。
- 插件市场的真实安装/卸载能力。
- 手机端完整两页壳（本期先保证桌面浏览器；窄屏侧栏走抽屉）。

## 2. 布局与视觉基线

### 2.1 壳体

```text
app-shell (bgLayout)
├─ Sidebar (280px，可拖拽 240–400)
│  ├─ PrimaryNav：新建任务 / 自动化 / 使用统计 / 长期记忆 / 插件市场
│  ├─ TaskListHeader：任务列表 · 搜索 · 筛选
│  ├─ ScrollArea：置顶 → 项目组 → 任务 → 孤儿 → 已归档
│  └─ SidebarFooter：logo / 工作区名 / 设置 / 主题
└─ main-shell (bgContainer，圆角 12，8px 外边距)
   └─ 按 activeView 渲染对话、统计、自动化、记忆、设置、插件占位
```

- 侧栏背景 `colorBgLayout`，**不再画右边框**；与主区靠 `bgLayout → bgContainer` 的层级和 8px 外边距分隔。
- 主区是一个 `border-radius: 12px` 的容器；窄屏（≤900px）外边距与圆角归零。
- 侧栏宽度默认 280px，允许 240–400px；拖拽手柄 4px，宽度写 `localStorage`。

### 2.2 Token

直接采用 LobeHub 语义 token，以 CSS 变量落地：

| Token | Light | Dark |
| --- | --- | --- |
| `--color-bg-layout` | `#f8f8f8` | `#000000` |
| `--color-bg-container` | `#ffffff` | `#0d0d0d` |
| `--color-bg-container-secondary` | `#fbfbfb` | `#070707` |
| `--color-bg-elevated` | `#ffffff` | `#1a1a1a` |
| `--color-text` | `#080808` | `#ffffff` |
| `--color-text-secondary` | `#666666` | `#aaaaaa` |
| `--color-text-tertiary` | `#999999` | `#6f6f6f` |
| `--color-text-quaternary` | `#bbbbbb` | `#555555` |
| `--color-border` | `#e3e3e3` | `#202020` |
| `--color-border-secondary` | `#eeeeee` | `#1a1a1a` |
| `--color-fill` | `rgba(0,0,0,.12)` | `rgba(255,255,255,.16)` |
| `--color-fill-secondary` | `rgba(0,0,0,.06)` | `rgba(255,255,255,.10)` |
| `--color-fill-tertiary` | `rgba(0,0,0,.03)` | `rgba(255,255,255,.06)` |
| `--color-fill-quaternary` | `rgba(0,0,0,.015)` | `rgba(255,255,255,.02)` |
| `--color-primary` | `#222222` | `#eeeeee` |
| `--color-success` | `#379d4a` | `#c4f042` |
| `--color-warning` | `#ee9e0b` | `#ffb224` |
| `--color-error` | `#ec5e41` | `#f4416c` |
| `--color-info` | `#0072f5` | `#60b1ff` |

- 圆角：4 / 6 / 8 / 12；控件高度：28 / 36 / 40。
- 字号：正文 14，次要 12，计数 11，页面标题 20；不再引入 10 / 12.5 / 13 / 13.5 / 14.5 等档位。
- 字体：Geist + Geist Mono（自托管），CJK 回落 `HarmonyOS Sans SC / PingFang SC / Microsoft YaHei`。
- 阴影只给浮层（`--shadow-secondary`），侧栏行与卡片不使用阴影。
- 激活/悬停统一用 `--color-fill-tertiary` / `--color-fill-secondary`；不使用边框表达选中。

### 2.3 组件基线

| 组件 | 规格 |
| --- | --- |
| 会话行 | 高 32，圆角 8，左右 8，字号 14；时间 11 tertiary；hover `fill-tertiary`；active `fill-tertiary` + 标题 `text` |
| 项目组头 | 高 32，chevron 14 + folder 15（stroke 1.5）+ 项目名 14 secondary + 计数 11；hover fill-tertiary；右侧 `+` / `⋯` hover 出现 |
| 主导航行 | 高 36，图标 18，文字 14；active fill-tertiary |
| 分区标题 | 12px secondary weight 500，计数 11 |
| 搜索框 | 高 32，填充 `fill-tertiary`，无边框，圆角 8 |
| 菜单 | `bg-elevated` + `border-secondary` + `shadow-secondary`，圆角 12，item 高 32，danger 用 `color-error` |
| 弹窗 | 圆角 12，`shadow`，标题 16/600，正文 14 secondary，按钮 36 |
| Toast | 底部居中，`bg-elevated`，圆角 8，`shadow-secondary`，2s |
| 空态 | 12/14 secondary + 一个 36 的 ActionIcon 或虚线行，不用大插画 |
| 加载 | skeleton 条，`fill-tertiary`，不用 spinner 占满列表 |

## 3. 数据模型

### 3.1 输入

- `sessions: SessionMeta[]`：`GET /api/sessions`，后端已按 `pinned DESC, updated_at DESC` 排序。
- `projects: ProjectItem[]`：`GET /api/projects`，含 `id / name / path / pinned / sessionCount`。
- `activeSessionId`、`expandedProjectIds`、`showArchived`、`groupMode`。

### 3.2 派生模型（纯函数）

```ts
interface SidebarGroup {
  id: string;
  kind: 'project' | 'orphan' | 'tasks' | 'archived';
  name: string;
  path?: string;
  sessions: SessionMeta[];
  orphan?: boolean;
  count: number;
}

interface SidebarModel {
  pinned: SessionMeta[];
  groups: SidebarGroup[];   // 项目 / 孤儿 / 任务
  archived: SessionMeta[];
  archivedCount: number;
}
```

规则：

1. `archived` 会话默认排除；`showArchived` 为真时进入独立「已归档」组。
2. `pinned` 会话进入顶部置顶区，并从所有组中排除。
3. `projectId === ""` → 「任务」组。
4. `projectId` 命中 `projects` → 对应项目组；项目即使 0 条会话也保留。
5. `projectId` 非空但项目不存在 → 孤儿组，组名 `basename(workspacePath) || projectId`，只读投影，不写盘。
6. 组内按 `updatedAt DESC`；项目组顺序：置顶项目 → 最近会话更新时间 → 空项目按名称；「任务」组固定最后。
7. 组内标题展示前去掉与项目名相同的前缀：`"<项目名> · "`；只影响展示，不改 `Session.Title`。

### 3.3 唯一事实

| 事实 | 所有者 |
| --- | --- |
| 项目归属 | `Session.ProjectID`（SQLite） |
| 项目元数据 | `projects` 表 |
| 置顶/归档 | `Session.Pinned / Archived` |
| 展开状态 | `localStorage`（UI 偏好） |
| 搜索关键字与结果 | 组件/Zustand 瞬时状态 |
| 弹窗草稿 | 组件局部 state |

不得在 UI 层保存第二份项目清单当作事实，不得按项目名匹配归属。

## 4. 产品规则

### 4.1 分组渲染

- 顶层顺序：置顶 → 项目组 → 任务 → 孤儿组 → 已归档（仅开关打开时）。
- 项目组头：chevron、folder open/closed、项目名、计数、hover `+`/`⋯`。
- 空项目展开后显示虚线行「在 <项目名> 中新建任务」。
- 任务组头：标题「任务」+ 计数 + `+`。
- 孤儿组头：标题 + 弱提示，hover 菜单提供「移动到项目」。
- 选中会话时自动展开其所属组；折叠状态持久化。
- 搜索模式隐藏整棵树，显示扁平结果；退出搜索恢复树与滚动位置。

### 4.2 移动走 PATCH

- 会话「移动到项目」调用 `PATCH /api/sessions/{id}`，body `{ projectId }`：
  - 目标项目必须存在，否则后端 400；
  - `projectId: ""` 表示移回「任务」组；
  - 前端不得本地改 `sessions` 数组充当事实，成功后重新拉取列表。
- 同一菜单里提供「任务（未归类）」。

### 4.3 新建与删除

- 顶部「新建任务」/ 任务组 `+` → `POST /api/sessions`，不带 `projectId`（未归类）。
- 项目组 hover `+` / 空项目虚线行 → `POST /api/sessions`，带该项目 `projectId`。
- 新建项目弹窗字段：名称（必填）、工作区路径（可空；空则后端用默认工作区）。
- 删除项目：不删除会话；会话保留 `projectId`，前端渲染孤儿组。确认弹窗明确说明。
- 删除会话：danger 确认弹窗，删除后自动选择下一条。

### 4.4 搜索、归档、置顶

- 搜索：侧栏头部搜索图标进入搜索模式；`Ctrl/Cmd+K` 聚焦；260ms 防抖调用 `/api/sessions/search`；结果平铺，正文命中显示 2 行摘要；Esc/清空退出。
- 归档：默认隐藏；筛选菜单「显示已归档」控制；已归档行使用 12px tertiary 的「已归档」标记。
- 置顶：顶部置顶区；菜单切换；置顶会话不在项目组/任务组重复出现。
- 视图：`项目` / `时间` 两种；时间模式按 今天 / 昨天 / 更早 分组；视图选择写 `localStorage`。

## 5. 状态与事件顺序

### 5.1 新建任务

```text
点击顶部「新建任务」
  → createSession("新任务", "", undefined)
  → POST /api/sessions
  → loadSessions()
  → selectSession(newId)
  → 新会话进入「任务」组，并滚动到可见
```

### 5.2 项目内新建

```text
项目组 hover + / 空项目虚线行
  → createSession("新任务", project.path, project.id)
  → POST /api/sessions { workspacePath, projectId }
  → loadSessions() + 展开该组
  → selectSession(newId)
```

### 5.3 移动任务

```text
会话菜单「移动到项目」→ 选择目标
  → PATCH /api/sessions/{id} { projectId }
  → 成功：toast「已移动到 <项目名>」 + loadSessions()
  → 失败：toast error，不本地改组
```

### 5.4 删除项目

```text
项目菜单「删除项目」→ 确认弹窗
  → DELETE /api/projects/{id}
  → loadProjects() + loadSessions()
  → 会话的 projectId 未变 → 渲染为孤儿组
```

## 6. 接口

### 6.1 前端

```ts
buildSidebarModel(sessions, projects, {
  showArchived,
  groupMode,
}): SidebarModel

cleanSessionTitle(title: string, projectName?: string): string
formatRelativeTime(iso: string, now?: Date): string
```

### 6.2 后端（已就绪）

- `PATCH /api/sessions/{id}`：`projectId` / `groupId`；目标项目不存在 400；空串移回任务组。
- `POST /api/sessions`：`workspacePath` / `projectId`。
- `POST/PATCH/DELETE /api/projects/{id}`：项目 CRUD；删除项目不影响会话。
- `GET /api/sessions/search?q=&limit=`：跨会话检索。

## 7. 验收场景

1. 280px 侧栏，light/dark 均无横向滚动；240–400 可拖拽并持久化。
2. 真实数据：2 条会话在 `zcode-go` 组，4 条在「任务」组，`LobeHub Redesign Project` 空项目可见。
3. 顶部「新建任务」创建未归类任务；项目组 `+` 创建带 `projectId` 的任务，刷新后仍在组内。
4. 会话菜单「移动到项目」后立即改组；`projectId: ""` 回到「任务」；目标项目不存在时提示错误且不改组。
5. 折叠/展开刷新后保持；选中会话自动展开所属组。
6. 搜索标题/正文命中；Esc 退出恢复树；空结果、加载、错误三态可见。
7. 归档会话默认不显示；打开「显示已归档」后出现在已归档组，可取消归档。
8. 删除项目后会话不消失，进入孤儿组；删除会话有二次确认。
9. 无 `prompt/alert/confirm`；菜单可 Esc/点击外部关闭，键盘可操作。
10. 新代码无硬编码 HEX；侧栏字号只出现 11/12/14；激活态不使用 border + shadow。
11. `pnpm build`（web）与 `go test ./internal/web/...` 通过；浏览器无 console error。

## 8. 实施文件

```text
web/src/ui/tokens.css
web/src/ui/primitives/*.tsx
web/src/features/Sidebar/index.tsx
web/src/features/Sidebar/PrimaryNav.tsx
web/src/features/Sidebar/TaskListHeader.tsx
web/src/features/Sidebar/ProjectGroup.tsx
web/src/features/Sidebar/SessionRow.tsx
web/src/features/Sidebar/SearchResults.tsx
web/src/features/Sidebar/model.ts
web/src/features/Sidebar/preferences.ts
web/src/features/Sidebar/dialogs.tsx
web/src/features/PluginMarket/index.tsx
web/src/App.tsx
web/src/store/useAppStore.ts
web/src/services/api.ts
web/src/styles/theme.css
```

## 9. 未决项

- 手机端侧栏抽屉的断点与安全区（本期先做 ≤900px 的抽屉，不做完整两页壳）。
- 插件市场真实功能与后端契约（本期仅占位）。
