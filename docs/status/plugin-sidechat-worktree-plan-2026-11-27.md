# 插件系统修复、`/side` & `/btw` 辅助侧栏对话与 Git Worktree 整改规划（2026-11-27）

> **状态**：Phase 1、Phase 2、Phase 3 均已实施并通过 `CGO_ENABLED=0 go build ./...`、
> `go vet ./...`、全量 `go test ./...` 与关键包 `go test -race`。
>
> **背景**：对照原版 ZCode（v4.0.0）与 CoFellow 现行实现后，梳理出三组高影响差距与真实缺陷——插件系统宿主机配置串用与能力残缺、缺少 `/side`/`/btw` 右侧辅助侧栏分支对话、以及缺少 Git Worktree 会话工作目录隔离。本文档记录每项问题的根因、精简可落地的修复方案（不过度设计）以及验收标准。

---

## 总览与实施顺序

| 阶段 | 主题 | 核心问题 | 设计原则 |
| :--- | :--- | :--- | :--- |
| **Phase 1** | 插件系统与 `browser-use` 修复 | 读写 `~/.zcode/cli/config.json` 与 `installed_plugins.json` 导致串配置；`browser-use`/`control-browser` 不可用却被投影进技能与 `/` 菜单；`ReprojectPlugins` 不删旧工具且不同步活跃 runner；`ui.surfaces` 解析失败；`/` 菜单 6 条截断；插件 `commands`/`agents`/`hooks` 未投影 | CoFellow 独立保存状态，ZCode 插件缓存只读复用；强耦合插件明确门控 + 诊断说明；复用内核已有 `skills` / `hooks` / `subagent` / `tools` 能力 |
| **Phase 2** | `/side` & `/btw` 辅助侧栏对话 | 缺少在不打断主对话的前提下针对代码片段或当前上下文开右侧子分支提问的能力 | 对齐原版 `selection_side_chat` 模型：Side Pane 新增辅助对话 Tab，安全边界分叉父消息历史（无悬空工具调用），子会话对侧栏/搜索隐藏，经 `<system-reminder>` 边界与父会话并行运行，关闭即清理 |
| **Phase 3** | Git `worktree` 会话工作目录隔离 | 长会话或并行任务无法用独立 git worktree 隔离文件修改，且需要保证项目归属与记忆仍挂在源仓库上 | 对齐原版「worktree 只是 session 的 `cwd`，不是独立项目」原则：`Session.WorkspacePath` 与 `Project.Path` 解耦；只加最必要 Git 包装、草稿开关、回复分叉与工作树管理弹窗 |

---

## Phase 1：插件系统与 `browser-use` 兼容修复

### 1.1 现存缺陷与根因

1. **配置与安装清单跨宿主污染（高危）**
   - `internal/plugin/store.go` 中 `DefaultPluginsDir()` 在检测到 `~/.zcode/cli/plugins` 时直接将其作为 `baseDir`。
   - `loadEnabledPluginsLocked()` 与 `SetPluginEnabledPersistent()` 随后读写 `filepath.Join(filepath.Dir(s.baseDir), "config.json")`（即 `~/.zcode/cli/config.json`）以及 `~/.zcode/cli/plugins/installed_plugins.json`。
   - 后果：CoFellow UI 切换插件开关会直接改写原版 ZCode CLI 的 `config.json` 与 `installed_plugins.json`；同时原版 ZCode 的默认启用表（如 `browser-use: true`、办公插件 `false`）也会反向覆盖 CoFellow。
2. **`browser-use` / `control-browser` 不可用却暴露给模型和用户**
   - `browser-use` 插件里的 `control-browser`、`web-gui-tester` 技能依赖原版 ZCode 专属的 `mcp__node_repl__js` 与浏览器宿主（`agent.browsers`），CoFellow 纯原生端并不具备 `node-repl-host` 与 IAB/CDP 运行时。
   - `internal/plugin/effective.go` 的 `zcodeCoupledPluginNames` 漏掉了 `"browser-use"`；且 `Projector.ProjectAll()` 对强耦合插件仅记了一条 warning 诊断，仍照常把其 `skills`（如 `control-browser`）与 MCP 投影进运行时与 `/` 菜单，导致用户点击或模型执行必定失败。
3. **`ReprojectPlugins` 残留旧工具且未同步活跃会话 runner**
   - `internal/agent/runtime.go` 的 `ReprojectPlugins()` 在禁用/卸载插件后，只调用 `r.Registry.Replace(tool)` 覆盖新工具，从未从 `r.Registry` 移除已下线插件的旧 MCP 工具。
   - 同时 `ReprojectPlugins()` 只调用 `r.TurnLoop.SetSkillsPrompt(...)`，没有调用 `r.syncSessionRunners(...)`，导致已打开会话的 `TurnRunner` 仍持有旧工具快照或旧 `SkillsPrompt`。
4. **`ui.surfaces` 清单字段解析 bug**
   - 原版官方插件清单中 `ui` 为对象 `{"surfaces": [{"id": ..., "title": {"zh-CN": ...}}]}`，而 `internal/plugin/manifest.go` 直接尝试按 `[]UISurface` 反序列化 `raw.UI`，导致所有 `{"surfaces": [...]}` 形式均静默解析为空。
5. **`/` 菜单被硬截断为 6 条**
   - `internal/ui/composer_context.go` 中 `slashCandidates()` 硬写 `if len(out) > 6 { out = out[:6] }`，而 `builtinSlashCommands` 已占 5 条，导致无论装多少技能/插件命令，`/` 弹窗最多只显示 1 个技能，且输入前看不全可选项。
6. **插件四大组件缺失 `commands` / `agents` / `hooks`**
   - 当前 `Projector` 仅投影 `skills` 与 `mcp`，缺失插件目录中的：
     - `commands/*.md`（斜杠命令提示词，应入 `/` 菜单并在发送时展开为命令提示）
     - `agents/*.md`（插件子代理定义，应由 `subagent.Store`/`Manager` 加载）
     - `hooks/hooks.json` 或清单 `hooks` 字段（应只读合并进 `hooks.Runner`，不能覆写 `~/.cofellow/hooks.json`）

### 1.2 修复方案

1. **CoFellow 独立状态 + ZCode 缓存只读继承**
   - `Store` 明确区分「CoFellow 状态目录」（默认 `filepath.Join(config.AppHome(), "plugins")` 与 `filepath.Join(config.AppHome(), "config.json")`）与可选的「只读外部市场/缓存目录」（当 `COFELLOW_PLUGIN_DIR` 未显式设置且检测到 `~/.zcode/cli/plugins` 时仅以只读方式扫描其 `marketplaces/` 与 `cache/`）。
   - `SetPluginEnabledPersistent()`、`SaveInstalled()`、`SaveKnownMarketplaces()` 始终只写入 CoFellow 自身目录；当 `COFELLOW_PLUGIN_DIR` 显式设置时（例如单测夹具），状态文件落在该覆盖目录内，绝不触碰真实 `~/.zcode/cli/` 或真实 `~/.cofellow/`。
2. **门控不可用的 ZCode 强耦合插件**
   - 将 `"browser-use"` 加入 `zcodeCoupledPluginNames`（说明原因：依赖 ZCode 专属 `node_repl` 与浏览器自动化宿主）。
   - `Projector.ProjectAll()` 遇到 `zcodeCoupledPluginNames` 插件时记录 `warning` 诊断并**跳过投影**其 skills / commands / agents / hooks / MCP（不再把注定失败的 `control-browser` 等注入工具表或 `/` 菜单）。
3. **完善 `ReprojectPlugins` 与 `tools.Registry` 生命周期**
   - 在 `tools.Registry` 增加 `Remove(name string) bool`（或按前缀/来源清理插件工具的方法）。
   - `Runtime` 记录上一次投影出的插件 MCP 工具名集合；`ReprojectPlugins()` 先移除不再属于新集合的旧插件工具，再注册新工具，更新 `HooksRunner` 与 `SubagentMgr`，并调用 `syncSessionRunners` 同步所有活跃会话（以及按需刷新 UI 的 slash 命令/技能目录）。
4. **修复 `Manifest.UI` 与补齐 `commands` / `agents` / `hooks` 投影**
   - `manifest.go` 解析 `raw.UI` 同时兼容 `{"surfaces": [...]}` 对象与 `[]UISurface` 数组，`UISurface.Title` 兼容字符串与多语言 map（优先 `zh-CN` / `en` / 首项）。
   - `types.go` / `manifest.go` / `projector.go` 扩展支持：
     - `commands/*.md`（以及 `manifest.Commands` 声明路径）→ 投影为 `ProjectedCommand`（名称格式 `<plugin>:<cmd>` 或去前缀短名，遵循清单文件名约定，含 description / argument-hint / prompt 模板与 `$ARGUMENTS` 替换）。
     - `agents/*.md`（以及 `manifest.Agents`）→ 投影为只读扩展目录或解析列表交给 `subagent.Manager`/`Store` 合并。
     - `hooks/hooks.json`（及 `manifest.Hooks`）→ 兼容 `{"hooks": {"PreToolUse": ...}}` 与直接事件 map，按「用户 `~/.cofellow/hooks.json` + 活跃插件 hooks」在内存中合并且更新 `r.HooksRunner`。
5. **修复 `/` 菜单截断**
   - `slashCandidates()` 提高/取消 6 条硬上限（如保留高上限并在列表超出可视高度时使用有限高度的可滚动视图 + 选中项自动滚入可视区），并把已投影的插件 commands 与 `/side`、`/btw` 一起纳入候选列表。

### 1.3 验收标准

- 默认环境下切换任意插件开关或安装/卸载插件，不会修改 `~/.zcode/cli/config.json` 或 `~/.zcode/cli/plugins/installed_plugins.json`。
- `browser-use` 默认禁用且不向运行时投影 `control-browser`；手动启用时可在插件诊断页看到清晰不可用原因，且模型/UI 看不到失效技能。
- 禁用/启用插件触发 `ReprojectPlugins()` 后：旧插件 MCP 工具从 `Registry` 与已有会话快照中消失，新插件 `skills`/`commands`/`agents`/`hooks` 无需重启应用即生效。
- `manifest.go` 能正确解析 `documents` 等插件的 `ui.surfaces`；`/` 菜单可浏览全部命令与技能。

---

## Phase 2：`/side` 与 `/btw` 辅助侧栏对话

### 2.1 对齐目标（参照 ZCode `selection-side-chat`）

在不打断主对话流（甚至主对话仍在流式输出时），支持用户输入 `/side [问题]` 或 `/btw [问题]`，或者在右侧 Side Pane 打开「辅助对话」标签页，快速基于当前主会话上下文开一个轻量分叉子对话。

### 2.2 关键设计与边界（避免过度设计）

1. **会话模型与隔离 (`internal/session`)**
   - `Session` 与 `sessions` SQLite 表新增轻量字段（向后兼容增量列）：
     - `TaskType string`（空或 `"interactive"` 为普通任务；`"selection_side_chat"` 为辅助侧栏对话）
     - `ForkBoundaryCount int`（继承自父会话的前缀消息数；用于 UI 仅展示辅助对话自身新增轮次，同时发送给模型时携带完整上下文）
   - `ListSessions` / 侧栏任务分组 / `SearchBodies` 默认过滤 `TaskType == "selection_side_chat"`，保证辅助对话不会污染主侧栏、项目任务数或全局搜索。
2. **安全边界分叉**
   - 新增 `ForkSideChatSession(parentID string)`：
     - 复制父会话至「最近一个稳定非悬空消息边界」的消息切片：跳过尚未成对闭合的末尾 `ToolCall` / 进行中助手气泡（严格遵守 [AGENTS.md](../../AGENTS.md) 不变式 2：禁止悬空工具调用）。
     - 若父会话正处于流式生成末尾且仅有用户刚发的输入 + 未闭合工具轮，截断回退到上一个完整闭合轮次或最后一条已提交稳定消息，并记录 `ForkBoundaryCount`。
     - 新子会话继承父会话的 `ProjectID`、`WorkspacePath`、模型与模式配置，独立持有自己的 `SessionID`。
3. **模型边界提示与并行执行**
   - 当执行 `TaskType == "selection_side_chat"` 的回合时（在 `internal/agent/service` 的提示构建 / `runTurnOnce` 中），若历史长度 `>= ForkBoundaryCount > 0`，在构建给模型的上下文视图时于 `ForkBoundaryCount` 边界位置注入一条不落盘或只对模型可见的 `<system-reminder>` 分隔提示，明确告知模型前面是继承自父对话的历史，接下来只针对用户新问题作简明解答，不替代主对话修改任务轨道。
   - 子会话通过已有的 `Service.Submit` + `NewSessionRunner` 调度运行，天然支持与主会话并行流式输出，共享 `Approval` 与工具安全策略（默认延续或只读限制可清晰呈现）。
4. **UI 交互与清理 (`internal/ui`)**
   - `SidePaneTabKind` 新增 `SidePaneTabSideChat`：
     - 支持多标签辅助对话或单/多 Side Chat Tab，标签关闭（`CloseSidePaneTab`）时清理内存流式状态并删除临时子会话（`DeleteSession`），切换主会话可关闭或按项目/会话隔离不串显。
   - 触发方式：
     - `/` 菜单内置 `side`（辅助侧栏对话）与 `btw`（顺便问一嘴，共用侧栏辅助对话实现）；直接回车打开/聚焦辅助对话 Tab；输入 `/side 问题内容` 或 `/btw 问题内容` 回车立即分叉并在辅助对话 Tab 提交该首条问题。
     - Side Pane 头部 `+` 菜单与空态提供「新建辅助对话」入口。
   - **焦点与 `Esc` 停止**：`Esc` 优先停止当前获得输入焦点的面板（辅助对话输入框有焦点时停子会话，否则按现有逻辑停主会话或关弹窗）。

### 2.3 验收标准

- 在主会话已有历史（含父会话流式运行中/包含工具调用时）执行 `/side 问题` 或 `/btw 问题`，主会话不被中断，右侧打开辅助对话 Tab，仅显示用户刚问的问题与子回复。
- 模型收到的请求消息满足「无悬空 tool call」与「`<system-reminder>` 边界清晰」。
- 辅助对话不会出现在左侧任务列表、项目计数与全局搜索结果中。
- 关闭辅助对话 Tab 后子会话及其 runner 被释放清理。

---

## Phase 3：Git Worktree 会话工作目录隔离

### 3.1 对齐目标（参照 ZCode `docs/git/worktree.md`）

> 核心心智：**Worktree 只是某个 Session 的 `cwd`（`WorkspacePath`），不是一个新的 Project。**

同一个仓库的项目身份（`ProjectID` / `Project.Path`）、记忆目录哈希（`ComputeProjectHash`）、项目级设置与权限规则始终挂在**源仓库根目录**；具体工具执行（`Read` / `Edit` / `Write` / `Bash` / `Glob` / `Grep`）、Git 状态条、分支展示与内嵌终端绑定到该会话的 `cwd`（即 worktree 目录）。

### 3.2 极简实现范围（不过度设计）

1. **会话工作目录与项目根解耦**
   - `session.Session` / `sessions` SQLite 表支持区分：
     - `ProjectID` / 源项目路径 `Project.Path`（归属、记忆、`agents`/配置加载）
     - `WorkspacePath`（会话实际的 `cwd`；普通会话等于 `Project.Path`，worktree 会话等于新建 worktree 根目录）
     - `WorktreeSourceRoot string`（仅在 worktree 会话非空，记录源仓库根，便于 UI 识别图标与反向关联，以及在 worktree 目录被删除后回退显示）。
   - `agent/runtime.go`、`service/submit.go`、`ui/shell_view.go`、`ui/terminal_view.go`、`ui/gitinfo.go` 统一：
     - 工具沙盒/路径绑定与 terminal/gitinfo 使用 **会话 `cwd`**（`WorkspacePath`）。
     - 记忆目录哈希（`memoryDirForSession`）、项目级自定义指令/权限继承源仓库（`Project.Path`）。
2. **`internal/worktree` 轻量 Git 封装**
   - 目录布局：`<AppHome>/worktrees/<project-hash>/<slug-or-id>`，避免污染源仓库同级目录。
   - `CreateWorktree(ctx, repoRoot, opts)`：
     - 校验 `repoRoot` 是 git 仓库且 `baseRef` 合法；调用 `git worktree add --detach <target> <baseRef>`（或指定起始分支 `HEAD` / 所选分支）。
     - 若源仓库存在 `.worktreeinclude`，按其中的相对路径/glob 模式把被 gitignore 的本地文件（如 `.env`）复制到新 worktree。
   - `CopyUncommittedChanges(ctx, fromDir, toDir)`：供「在新 worktree 中分叉」使用，携带当前目录的已暂存/未暂存 diff 与未跟踪文件。
   - `ListWorktrees(ctx, repoRoot)`：解析 `git worktree list --porcelain`，结合 `git status --porcelain` 与当前活跃会话占比给出状态。
   - `RemoveWorktree(ctx, repoRoot, wtPath, force, busyPaths)`：拒绝删除仍有运行中 Turn（`Service.Seats()`）占用的 worktree；执行 `git worktree remove`（必要时 `--force`）及 `git worktree prune`。
3. **极简 UI 入口 (`internal/ui`)**
   - **草稿态输入区**：当前选中的是 Git 项目时，在上下文栏提供 `worktree` 勾选开关 + 可选起始分支选择器；发送首条消息时先创建 worktree 并把新会话 `WorkspacePath` 设为该目录再发消息（失败时显式报错且不创建残废会话）。
   - **消息分叉**：消息操作栏「分叉」在 Git 项目下提供两项选择：「在当前目录分叉」与「在新 worktree 中分叉（携带未提交改动）」。
   - **侧栏项目菜单**：在 `projectContextMenu` 增加「管理 Worktrees…」弹窗，列出源仓库下所有 worktree（路径、HEAD、脏文件数、关联会话数），支持打开新草稿到该 worktree、删除闲置 worktree、清理失效记录。
   - **侧栏任务标识**：worktree 会话在任务行显示 `GitBranch` 小图标及 tooltip 区分，内嵌终端与底部 git 状态栏自动跟踪会话对应的 worktree `cwd`。

### 3.3 验收标准

- 在真实临时 Git 仓库单测下：`CreateWorktree` 创建独立 detached worktree 并正确复制 `.worktreeinclude` 文件；分叉 worktree 能带走未提交修改与未跟踪文件；`RemoveWorktree` 拒绝删除活跃运行中的 worktree，并在闲置后干净清理。
- Worktree 会话执行文件读写工具时实际作用于 worktree 目录而不改动主工作区；记忆（`memory`）与项目规则仍命中源仓库哈希。
- 关闭或删除 worktree 后不会把源项目弄丢或造成崩溃，UI 任务列表与终端目录切换正确。

---

## 实施记录（2026-11-27）

### Phase 1 落地

| 项 | 实现位置 | 验证 |
| :--- | :--- | :--- |
| 启用态自有化 | `internal/plugin/store.go`：新增 `EnabledPluginsFile`（`enabled_plugins.json`），不再读写 `~/.zcode/cli/config.json` | `compat_test.go::TestStoreSeparatesFromZCodeSharedDir`（断言原版 config.json 字节不变） |
| 只读复用原版目录 | `Store.SharedDir()` + `LoadMarketplaceCatalog` / `loadKnownMarketplacesLocked` 的回退读取；`COFELLOW_PLUGIN_DIR` 显式设置时完全隔离 | 同上 |
| 强耦合插件门控 | `effective.go::IsZCodeCoupledPlugin`（新增 `browser-use`）；`projector.go` 命中后记录 warning 并 **跳过投射** | `TestCoupledPluginsAreNotProjected`（断言 control-browser 不出现） |
| 重投影差分清理 | `Runtime.pluginToolNames` + `tools.Registry.Remove/Names`；同时 `syncSessionRunners` 同步技能提示词 | `internal/agent/reproject_test.go` 两例 |
| `ui.surfaces` 解析 | `types.go` 自定义 `UnmarshalJSON` 兼容 `{"surfaces":[…]}` 与数组；`title` 支持多语言 map | `TestParseUISurfacesObjectForm` |
| 插件 commands | 新增 `internal/plugin/commands.go`：`/<plugin>:<cmd>` 命名、frontmatter 解析、`$ARGUMENTS` 展开 | `TestPluginCommandsProjectionNamingAndExpansion` |
| 插件 agents | 新增 `internal/plugin/agents.go` + `subagent.Store.SetPluginAgentDirs`（只读目录注入） | 由既有 subagent 测试覆盖加载路径 |
| 插件 hooks | 新增 `internal/plugin/hooks.go`：只内存合并、用户优先、占位符展开、支持嵌套/扁平两种声明 | `TestPluginHooksMergedAfterUserHooks` |
| `/` 菜单截断 | `composer_context.go`：上限 6 → 24 + 滚动面板；新增插件命令候选与「插件」标签 | `composer_plugin_commands_test.go` 四例 |

### Phase 2 落地

| 项 | 实现位置 | 验证 |
| :--- | :--- | :--- |
| 会话隔离 | `Session.TaskType` / `ForkBoundaryCount`；SQLite 增量列 | `TestForkSideChatSessionIsolatesFromTaskList` |
| 安全边界分叉 | `session/side_chat.go::StableForkBoundary`（尾部回退到无悬空 tool call）+ `ForkSideChatSession`（两种 store） | `TestStableForkBoundary*` 三例 |
| 模型边界提醒 | `session.ApplySideChatBoundary`（user `<system-reminder>`，只进请求不写盘）+ `service.runTurnOnce` 接入 | `internal/agent/service/side_chat_test.go` 四例 |
| 侧栏过滤 | `ListSessions` 默认排除；`ListSessionsIncludingSideChats` 供内部统计 | 同上（主列表缺席 / 完整列表在场） |
| UI 入口 | `internal/ui/side_chat.go`（tab 创建/输入/流式/关闭清理）+ `/side`、`/btw` 内置命令 + 空面板入口 | `internal/ui/side_chat_test.go` 四例 |

### Phase 3 落地

| 项 | 实现位置 | 验证 |
| :--- | :--- | :--- |
| Git 封装 | 新增 `internal/worktree`：`Allocate` / `Create`（detached + `.worktreeinclude`）/ `CarryChanges` / `List` / `Remove` / `Prune` / `IsManaged` | `worktree_test.go` 七例（真实 git 仓库） |
| cwd 与项目解耦 | `Session.ProjectRoot` / `WorktreeRoot`；`ProjectPath()`；SQLite 增量列 | `TestApplyWorktreeToSessionRecordsPlacement` |
| 记忆跟项目 | `Runtime.SetWorkspaceFor(executionDir, projectRoot)`；`resolveCurrentProjectRoot` | `TestMemoryHashUsesProjectRootNotWorktree` |
| 执行目录优先 | `workspacePathForSession` 在 worktree 任务里优先用 `WorkspacePath`（不被 `Project.Path` 覆盖） | `TestWorkspacePathForSessionUsesWorktreeCwd` |
| 草稿入口 | `Composer` 头部 worktree 勾选（仅 Git 项目）+ 首条消息前创建（锁外执行） | `TestProjectWorktreeLayoutIsScopedPerProject` |
| 管理弹窗 | 项目右键「Worktrees…」+ `renderWorktreeManager`（列表/占用统计/受管校验/删除） | 同上 |

### 明确未做（保持「不过度设计」）

- 插件 UI Surfaces 渲染（Go 自绘端没有 WebView，维持降级展示）。
- 辅助对话的选区引用（框选正文带入提问）、多开编号回收上限、重启后 tab 恢复。
- worktree 的 setup/cleanup 脚本、依赖目录处理、自动清理、"在新 worktree 中分叉"菜单项、
  以及在既有 worktree 中新建任务。
