# 工具展示与审查面板重构规范（Tool Output, Diff & Subagent Side Pane Spec）

> **目标**：对齐原版 ZCode 体验，解决 Go 桌面版在聊天过程中工具卡片冗余侧栏开关、大文本输出刷屏污染对话、右侧代码审查 Diff 显示效果差、子 Agent 无法在右侧面板打开等问题。
> **适用范围**：`apps/zcode-go` UI 模块（`internal/ui/` 及 `internal/ui/components/`）。
> **生效时间**：2026-11-20

---

## 一、背景与问题根因分析

| 问题表现 | 现有 Go 版实现缺陷 | 原版（TypeScript/React）设计规范 | 改造策略 |
|---|---|---|---|
| **工具卡侧栏开关泛滥且效果差** | `conversation.go` 中的 `toolCard` 摘要行及展开详情顶部强制加了 `lucide.PanelRightOpen` 图标，点击后将 stdout 文本强行装进伪终端 Tab 或只读代码 Tab。 | `ToolLayout.tsx` 与 `ToolSummaryRow.tsx` 普通工具**根本没有侧栏打开按钮**。Side Pane 只为独立视面（终端/Review/文件/子代理/计划）服务。 | **彻底移除**所有通用工具卡上的“在侧栏打开”图标与按钮，普通工具仅在聊天流就地展开。 |
| **只读工具输出严重刷屏** | `read`、`search`、`glob`、`grep` 等大输出工具在聊天流中均可展开，几百上千行文本/路径倾倒进滚动框，严重污染会话历史。 | 原版 `renderers/read.tsx` 与 `renderers/search.tsx` 设为 `canToggle: false, content: null`，只在摘要行显示文件名或查询词，**彻底不展开输出**。 | 对 `read`、`search`、`glob`、`grep`、`web_fetch` 等只读大工具关闭展开体，仅保留单行紧凑摘要，点击文件名可在右侧打开文件预览。 |
| **右侧文件变更显示粗糙** | 1. `components/diff.go` 仅简单 split 文本加红绿底色，无行号列、未剥离 unified diff 的 `+/-` 符号、无左侧指示条、无 hunk 头美化。<br>2. `renderChangesView` 审查时每点一个文件就新建一个独立 Tab，极易撑爆标签栏。 | 1. `LightweightDiffPreview.tsx` 具备**固定宽度行号槽（Gutter）、左侧 3px Accent bar、剥离 `+/-` 保持代码缩进对齐、低调 Hunk 分隔条**。<br>2. `GitPaneChangeCard.tsx` 在 Review 面板中**直接在卡片下方就地展开该文件的 Diff**，可一次性连贯审查所有文件。 | 1. 重构 `components.DiffView` 为高保真 Diff 组件。<br>2. 重构 `renderChangesView` 为就地展开审查的手风琴卡片列表。 |
| **子 Agent 无法在右侧显示** | `subagent_side_pane.go` 已写好右侧面板渲染，但 `subagent_card.go` 中点击仅执行 `tool.Expanded = !tool.Expanded`，无任何调用 `OpenSubagentTab` 的入口。 | 原版 `renderers/agent.tsx:384` 规定父会话中 Agent 只保留单行摘要，点击整行触发 `summaryAction` 直接在右侧 Side Pane 打开会话面板。 | 聊天流中 Agent 卡设为单行紧凑卡，**点击整行直接调用 `app.OpenSubagentTab(tool)`**，在右侧宽阔面板打开子智能体全流程。 |

---

## 二、详细技术方案与改动规范

### 1. 移除普通工具侧栏打开按钮（`conversation.go`）

* **涉及文件**：`apps/zcode-go/internal/ui/conversation.go`
* **改动点**：
  1. 在 `toolCard`（约 L729-L736）：
     * 删除 `paneBtn := iconButton(c, lucide.PanelRightOpen(), ...)` 及其点击逻辑。
  2. 在 `toolOutput`（约 L784-L801）：
     * 删除详情顶条操作栏中的 `popBtn`（“展开到右侧面板”）。详情顶条仅保留“输出预览”标题或直接简化内衬。

### 2. 屏蔽大输出工具的展开倾倒（`tool_cards.go`）

* **涉及文件**：`apps/zcode-go/internal/ui/tool_cards.go`
* **改动点**：
  1. **`renderReadCard`**：
     * 去除 `toggleLabel` 与 chevron 展开图标；
     * 将卡片改为不可展开（`canToggle: false`）；
     * 移除 `code.Highlighter` 展开块；
     * 点击文件名或整个摘要行时，若存在文件路径，可直接调用 `app.OpenFileTab(fullPath, content)` 在右侧打开完整文件，或保持纯单行摘要；
  2. **`renderCustomToolCard` 新增对 `search` / `glob` / `grep` / `list_files` 的拦截**：
     * 新增 `renderSearchCard`：显示 `lucide.Search()` 图标 + “搜索” + 查询参数，单行展示，不渲染输出文本。

### 3. 子 Agent 右侧 Side Pane 联动打通（`subagent_card.go`）

* **涉及文件**：`apps/zcode-go/internal/ui/subagent_card.go`
* **改动点**：
  1. 修改 `renderSubagentCard`：
     * 对齐原版单行摘要规格：第一行展示机器人图标、任务标题、类型徽标、状态徽标、运行步数/最近工具；
     * 将卡片右侧的 Chevron 替换或配置为跳转提示（或整行可点击）；
     * **核心事件绑定**：
       ```go
       if summary.Clicked() {
           app.OpenSubagentTab(tool)
       }
       ```
     * 移除聊天流中内部高度只有 320px 的臃肿展开框（或仅保留最精简任务摘要），引导用户统一在右侧宽阔面板查看子 Agent 完整时间线。

### 4. 高保真 Diff 组件重构（`components/diff.go`）

* **涉及文件**：`apps/zcode-go/internal/ui/components/diff.go`
* **设计规范**（对齐 `LightweightDiffPreview.tsx`）：
  1. **数据解析结构**：
     ```go
     type DiffLineKind int
     const (
         DiffLineContext DiffLineKind = iota
         DiffLineAdded
         DiffLineRemoved
         DiffLineHunk
     )
     type DiffLine struct {
         Kind     DiffLineKind
         OldNum   int    // -1 表示无行号
         NewNum   int    // -1 表示无行号
         Content  string // 剥离前导 +/- 后的纯代码文本
         Raw      string
     }
     ```
  2. **行号追踪状态机**：
     * 遇到 `@@ -oldStart,oldCount +newStart,newCount @@` 时解析起始行号；
     * 遇到 `-`（删除行）：`OldNum = oldLine++`，`NewNum = -1`；
     * 遇到 `+`（添加行）：`OldNum = -1`，`NewNum = newLine++`；
     * 遇到普通上下文行：`OldNum = oldLine++`，`NewNum = newLine++`。
  3. **视觉布局**：
     * **行高与字体**：18-20px 行高，等宽字体（`Code: true`）；
     * **行号槽（Gutter）**：宽度 48px，右对齐数字，右侧 1px 细边框 `tk.BorderSecondary`；
     * **左侧 Accent Bar**：增加行左侧 `3px` 纯色 `tk.Success`，删除行左侧 `3px` 纯色 `tk.Error`；
     * **背景配色**：增加行用 `tk.SuccessFillTertiary`，删除行用 `tk.ErrorFillTertiary`；
     * **Hunk 块**：全宽灰底（`tk.FillTertiary`），居中/靠左显示 `@@ ... @@`，字体颜色 `tk.TextTertiary`。

### 5. 审查变更面板（Review）就地展开重构（`side_pane_view.go`）

* **涉及文件**：`apps/zcode-go/internal/ui/side_pane_view.go`
* **改动点**：
  1. 修改 `renderChangesView`：
     * 维护各文件卡片的展开状态 `expandedArtifacts map[string]bool`；
     * 每个变更项渲染为一个 Card，头部为文件基本信息（图标、文件名、路径、+N -M、展开箭头）；
     * 点击卡片头就地切换 `expandedArtifacts[item.ID] = !expandedArtifacts[item.ID]`；
     * 若卡片展开：直接在卡片下方渲染 `components.DiffView(c, item.DiffText)`；
     * 顶部提供“全部展开 / 全部收起”快捷按钮。

---

## 三、逐步实施指南

### Step 1: 清理普通工具的侧栏打开按钮
1. 编辑 `conversation.go`，将 `toolCard` 摘要行的 `paneBtn` 移除；
2. 将 `toolOutput` 顶部的 `popBtn` 移除。

### Step 2: 屏蔽 `read`、`search` 等只读大工具的展开体
1. 编辑 `tool_cards.go`，在 `renderReadCard` 中将 `summary.Clicked()` 展开逻辑移除，不再渲染下方大段输出；
2. 新增 `renderSearchCard` 拦截 `search` / `glob` / `grep` / `list_files`，实现紧凑只读单行摘要。

### Step 3: 打通子 Agent 在右侧 Side Pane 显示
1. 编辑 `subagent_card.go`，将 `renderSubagentCard` 的 `summary.Clicked()` 改为触发 `app.OpenSubagentTab(tool)`；
2. 在卡片右侧添加显式提示图标（如 `lucide.PanelRightOpen()`）或直接整行作为入口；
3. 确保 `subagent_side_pane.go` 正常读取并高保真呈现进度与报告。

### Step 4: 重写 `components/diff.go` 为高保真 Diff 组件
1. 实现 Myers Diff / Unified Diff 行状态机解析，计算 `oldNum` 与 `newNum`；
2. 实现带行号槽（Gutter）、左侧 Accent Bar、剥离前导符号的视图渲染。

### Step 5: 重写 `side_pane_view.go` 中的 `renderChangesView`
1. 引入局部展开映射表；
2. 实现类似 GitHub Review 的文件折叠卡片列表，展开即调用新 `DiffView`。

### Step 6: 编译与测试验证
1. 运行 `go test ./...` 保证全量单元测试通过；
2. 启动 `mygo dev .` 验证视觉对齐与无崩溃。
