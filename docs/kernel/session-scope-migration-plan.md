# 会话作用域迁移方案（对齐原版 AgentRuntime）

> 状态：P0–P11 全部完成（P11 为复审回归修复）
> 最后更新：2026-12-10
> 相关：[runtime-flow-spec.md](runtime-flow-spec.md)、[agent-orchestration-parity-spec.md](agent-orchestration-parity-spec.md)、[kernel-ui-decoupling-spec.md](kernel-ui-decoupling-spec.md)

---

## 1. 结论

CoFellow 现在的骨架是「**一个进程级 Runtime + 每会话 TurnRunner**」；
原版 ZCode 是「**每个会话一个 AgentRuntime**」。

两者的差别不是实现细节，而是**状态归属**：原版把 workingDirectory、工具注册表、
MCP 会话视图、插件投影、hooks、子代理都挂在会话对象上；CoFellow 把它们放在共享
`Runtime` 里，再靠 `SetWorkspaceFor` 切换。只要同时存在两个项目的会话，就必须不断
加「后置过滤 / 广播 / 忙时跳过重绑」的补丁——这就是 2026-12 这批串项目缺陷的根因。

目标不是重写，而是把原版的**三个边界**逐步搬过来：

1. 会话作用域对象（SessionScope）拥有自己的工具视图与提示词快照；
2. 插件投影按项目池化，工具按会话注入，不再进全局 Registry；
3. MCP 改为「会话视图 + 连接池 lease」，连接可共享，可见性永远按会话。

---

## 2. 问题回顾（为什么必须改）

2026-12-10 实际事故：CoFellow 会话 A 在跑时，另一个项目 B 的新任务提交，
`SetWorkspaceFor` 把 workspace / AGENTS.md / 技能清单广播给了**所有**已缓存 runner；
随后切回 A 继续发消息，A 的下一轮读到 B 的 AGENTS.md、按 B 的目录执行。

已修（P0，见 §5）：工作区/AGENTS/技能、hooks、子代理、定时轮、MCP 可见性。
仍未修：**插件投影 cwd**（`PluginProj.WorkspaceDir` 全局，最后切换的项目胜出）。

这些补丁共同说明一件事：共享可变单例上做隔离，只能一层层打补丁。

---

## 3. 原版怎么做的（证据）

原版仓库：`/path/to/ZCode`（作者的本地检出路径）。

### 3.1 一会话一 AgentRuntime

- `apps/zcode-cli/packages/bootstrap/src/app/create-app.ts`
  - `new AgentRuntime(sessionId, runtimeConfig, deps)`（约 :1002）；
  - `workingDirectory` 在 app 创建时解析并固定（约 :191）；
  - 注释明确「本 app 只服务一个 session」（约 :609）。
- `apps/zcode-cli/packages/core/src/runtime/agent-runtime.ts`
  - `AgentRuntime` 字段持有 `sessionId`、`registry`、`hookRunner`、`mcpSession`、
    `permissionService`、`messageHistory`、`readFileState` 等（约 :169-210）；
  - 每个 runtime 自建 `createToolRegistry()`（约 :192）；
  - `initializeRuntimeTooling(runtime, deps, sessionId)`（约 :402）；
  - `createMcpSession(...)` 传 `workingDirectory` / `workspaceKey`（约 :413）。
- 子代理：`core/src/runtime/methods/subagent.ts` 再 `new AgentRuntime(...)`（约 :309）。

### 3.2 MCP：会话视图 + 连接池租约

- `apps/zcode-cli/packages/core/src/mcp/runtime/session.ts`
  - `createMcpSession` 产出 `McpSessionView { configuration, servers, tools }`；
  - `classifyServer` 把「未配置/停用/未连接/等待授权/失败/已连接」收敛成唯一判定；
  - 工具目录按会话投影（`read()`），执行准入与报错文案都读同一判定。
- `apps/zcode-cli/packages/adapters/src/mcp/pool.ts`
  - 连接上下文：`{ mcpConnectionId, mcpIsolation: "session"|"workspace", sessionId, workspaceKey }`（约 :33）；
  - 连接按 `configHash + workspace/session` 入池，可被多个会话 lease 共享（约 :683-714）。

### 3.3 插件 MCP 按会话工作目录解析

- `adapters/src/mcp/config-loader.ts`：`resolvePluginMcpServers({ ..., workingDirectory })`（约 :143）。
- `adapters/src/plugins/mcp.ts`：server 命名为 `plugin:<name>:<server>`。
- `docs/plugins/workspace-level-plugin-architecture.md`：
  `WPL-010`「相同 path、不同 identity 不串配置和 runtime」；`WPL-014` 项目插件信任后「新会话可用」。
- `docs/plugins/draft-mcp-ui-session-spec.md`：「插件上下文按有效 session 隔离」。

> 结论：原版的「workspace」是会话身份的一部分（创建时固定、按会话解析），
> 不是运行时可以随时切换的全局变量。

---

## 4. 现状与差距

```text
现在： Desktop/Web/Mobile ──> 同一个 Runtime
                               ├─ workspacePath/projectRoot   （全局，SetWorkspaceFor 切换）
                               ├─ Registry                   （全局，ForProject 后置过滤）
                               ├─ HooksRunner                （P0 已改成每 runner 一份）
                               ├─ MemStore / Retriever       （全局展示 + 每 runner 记忆）
                               ├─ PluginProj + MCPPool        （全局，最后切换项目胜出）
                               └─ sessionRunners map[session+workspace]TurnRunner
                                                        └─ TurnLoop：opts 里带 workspace/AGENTS/技能/hooks
```

| 能力 | 原版 | 当前 | 差距 |
| --- | --- | --- | --- |
| 工作区 | 会话固定 | 全局可切 | 切回会话依赖重绑，忙时跳过 → 已出事故 |
| 工具注册表 | 每会话一份 | 全局 + `ForProject` 过滤 | MCP 已过渡；插件工具仍全局 |
| MCP | 会话视图 + lease | 全量连接 + ScopeProject 过滤 | 可见性已隔离；连接不可按会话复用 |
| 插件投影 | 按会话 workingDirectory | 全局 Projector | **未修，本轮最后一项债** |
| hooks | 每 runtime | P0 每 runner | 已对齐 |
| 子代理 | 子 AgentRuntime | 共享 Runtime + 参数继承 | 工作目录已修，其余（工具面）未拆 |
| 技能/AGENTS | 每会话快照 | P0 每 runner 快照 | 已对齐 |

---

## 5. P0：已完成（2026-12-10）

| 提交 | 内容 |
| --- | --- |
| `b6a4a79` | 工作区 / AGENTS / 技能清单按会话隔离；`SetWorkspaceFor` 不再广播给所有 runner |
| `6b33c79` | 技能设置页按当前会话取工作区 |
| `821350e` | 子代理工作目录跟随父轮（`SpawnOptions.WorkspacePath`） |
| `5bf5e2b` | hooks 执行器按项目隔离 + `ReloadHooks` |
| `ddc3be0` | 定时/闲时轮使用任务自己项目的技能与 hooks |
| `79c24d1` | MCP：全量连接 + `tools.ScopedToProject` + `Registry.ForProject` |

回归用例：`internal/agent/workspace_isolation_test.go`、
`internal/core/subagent/manager_inject_test.go`、`internal/tools/registry_snapshot_test.go`、
`internal/agent/mcp_mount_test.go`。

---

## 6. 目标模型

### 6.1 sessionScope（会话作用域快照）

实际实现（`internal/agent/scope.go`）没有引入 Runtime 级 `scopes` 缓存，而是由
每个 `TurnRunner` 在构造时拿一份**不可变快照**；runner 本身按
`sessionID + workspacePath` 缓存，因此同一会话不会每条消息重扫目录：

```go
type sessionScope struct {
    SessionID     string
    WorkspacePath string // 执行目录（worktree 会话 = worktree cwd）
    ProjectRoot   string // 项目主目录（记忆、项目设置、插件/MCP 作用域）

    MemoryDir    string
    ProjectInstructions     string
    ProjectInstructionsPath string
    SkillsPrompt string        // 技能清单提示词
    Hooks        *hooks.Runner // 本项目用户+插件 hooks
    Registry     *tools.Registry // 基础工具 + 本项目插件/MCP 工具
}
```

**所有权**：`Runtime.sessionRunners[runnerKey]` 持有 runner；`runnerKey =
sessionID + "\x00" + workspacePath`，项目根另存 `runnerMemoryRoot[key]`
（worktree 会话下执行目录是 worktree cwd，项目根是源仓库）。

**原则**：

- 任何跨会话的批量更新（`syncSessionRunners`）只允许改**用户级全局**内容
  （用户 AGENTS、全局模型默认）；项目相关内容必须逐 scope 计算。
- 不允许进程级 `workspacePath` 参与正式会话的执行；它只服务草稿/无会话路径。
- 可变部分通过 `TurnLoop.SetRegistry` / `UpdateOptions` 显式推送；
  `pushScopeRegistries` 按 runner 的会话与项目重新投影工具面。

### 6.2 插件投影池

```text
Runtime.pluginTargets map[pluginTargetKey]*pluginTarget
  pluginTargetKey = execDir + "\x00" + sessionID
  pluginTarget
      ├─ 独立 Projector / MCPPool / WorkspaceDir / WorkspaceKey
      └─ 工具实例（执行期持有 target 生命周期读锁）
```

- 插件工具**不再注册进全局 Registry**，只注入对应会话的注册表；
- 默认按「执行目录 + 会话」一份（对齐原版插件 MCP 默认 session isolation）；
  `sessionID == ""` 的 target 只服务设置页/草稿视图；
- 同名插件在两个项目（或两个会话）启用时各有自己的工具与子进程池；
- 插件启停/安装/卸载/force 重投影：先替换 map，再关闭旧 target；
  `close` 会等待在途工具调用结束（上限 `pluginTargetDrainTimeout`），
  不再直接杀掉别的会话正在用的子进程；
- 全局 `PluginProj` 只保留给设置页诊断/状态（当前活动项目），不再决定会话工具面。

### 6.3 MCP 会话隔离与连接池

实际实现对齐原版 pool 的 `connectionKey` 语义：

```go
// 一个连接池键 = server + isolation scope
// session（默认）：server + "\x00session:" + sessionID
// workspace：     server + "\x00workspace:" + 项目路径
func mcpPoolKey(server string, cfg config.MCPServerConfig, sessionID, projectRoot string) string

// 设置页/工具目录专用连接：只拉 tools/list 与展示状态，不参与会话执行
func mcpCatalogPoolKey(server string) string
```

- `config.MCPServerConfig.Isolation`：`""`/`"session"` 默认每会话一条连接，
  `"workspace"` 才在同一项目/工作区共享（与原版一致）；
- 工具绑定（`mcpToolBinding`）携带自己会话的 `poolKey`，执行时按该池取连接；
  空闲回收/配置变更后按需重连，工具面不消失；
- 工具目录存 `Runtime.mcpDiscovered[server]`，各会话注册表按目录即时投影；
- 状态/授权/失败记录在 server 级；设置页沿用现有 MCP 列表（与原版一致，不做按会话面板）；
- 同一 server 的建连按 server 锁串行化，不同 server 不再被一把全局锁串行阻塞。

> P0 的「union + ScopeProject」是 P3 之前的过渡态；P3 落地后已删除
> `tools.ScopedToProject` 在 MCP 上的使用。工具实例按 `poolKey` 绑定，
> 不再存在「看到工具却共享别的会话连接」的中间态。

### 6.4 生命周期

```text
创建会话      -> 计算 scopeKey/ProjectRoot -> 建 SessionScope（注册表、技能、AGENTS、hooks、记忆）
提交轮次      -> PrepareRunner 按 scope 应用模型；TurnLoop 用 scope.Registry / WorkspacePath
切换显示会话  -> 只切 UI 指针，不动 Runtime 全局态
worktree 分支 -> 新 workspacePath => 新 scope（旧 scope 保留到会话结束）
删除会话      -> 释放 scope（MCP lease / 插件引用 / 记忆客户端）
```

`workspace_binding.go` 的「引擎忙就跳过重绑」在 P4 删除：
正式会话不再需要重绑，草稿路径的绑定与运行中轮次无关。

---

## 7. 实施步骤

每一步都必须独立提交、独立回归；任何一步让 `go build` / `go vet` / `test/arch` /
`-race` 变红都回滚该步，不带着问题进入下一步。

### P1. 抽 SessionScope（纯重构，无行为变化）✅ 已完成（2026-12-10）

**目标**：把 `NewSessionRunner` / `runAutomationTurn` 里散落的选项装配收进一个
`buildScope(sessionID, workspacePath)`，runner 只消费 scope。

**改动**：

- 新增 `internal/agent/scope.go`：`SessionScope`、`scopeKey`、`buildScope`、
  `Runtime.scopeFor(sessionID, workspacePath)`；
- `NewSessionRunner`：`scope := r.scopeFor(...)`，`TurnLoopOptions` 全部来自 scope；
- `automation_runner.go`：临时构造一个不缓存的 scope（后台轮不占会话缓存）；
- `Runtime.runnersMu` 周边的 `runnerMemoryRoot` 可由 scope 派生，保留一个版本周期后再删。

**验收**：

- 现有全部测试通过，尤其 `workspace_isolation_test.go`、`memory_isolation_test.go`；
- 新增 `scope_test.go`：同一 `(session, workspace)` 复用同一 scope；换 workspace 得到新 scope；
- 关键断言：**并发构造两个项目的 scope，互不读写对方的字段**（用 race 跑）。

**风险**：低（无行为变化）。**提交**：`refactor(agent): 抽出 SessionScope`。

### P2. 插件投影池化 ✅ 已完成（2026-12-10）

**目标**：插件工具跟随项目，而不是最后切换的 `PluginProj.WorkspaceDir`。

**改动**：

- `internal/plugin/projector.go`：`Projector` 保持单项目语义；
  新增 `ProjectorPool`（`map[projectKey]*Projector`，含各自的 `MCPPool`）；
- `Runtime.ReprojectPlugins`：对「已知项目集合」逐个投影；
  已知项目 = 当前 scope + 所有已注册 scope 的 ProjectRoot（P1 的 scope 表可反查）；
- 注册表：插件工具写入 `pluginTools[projectKey]`，不再 `r.Registry.Replace`；
- `agentsession.TurnRunner` 增加 `SetRegistry(*tools.Registry)`；
  `loop.TurnLoop` 实现（`stateMu` 下替换 `l.registry`）；
- `buildScope`：`Registry = baseRegistry.With(pluginTools[key]...)`；
- 插件启停/安装/卸载：重投影受影响项目 + 对所有 scope 调 `SetRegistry(buildRegistry(scope))`；
- 诊断：沿用现有设置页的插件诊断（当前活动项目），不新增按会话的面板（原版也没有）。

**验收**：

- 两个项目启用同一插件时，各自 turn 的 `ListTools` 都含该插件工具，且执行 cwd 是各自项目；
- 禁用 A 项目的插件不影响 B；
- 新增 `internal/agent/plugin_scope_test.go`（用本地目录市场/假 projector 做双项目）；
- `internal/plugin` 既有测试与 `-race` 通过。

**风险**：中（工具注册路径改动）。**回滚**：恢复全局 `PluginProj` 注册即可。
**提交**：`fix(plugin): 插件投影按项目池化，工具按会话注入`。

### P3. MCP lease 会话模型

> 拆成两步：**P3a 会话视图已落地**；P3b（连接 lease 引用计数/空闲回收）待实施。

#### P3a. MCP 工具按会话视图 ✅ 已完成（2026-12-10）

- 工具不再注册进全局 Registry：`buildMCPTools` 产出的实例按 server 存在
  `Runtime.mcpToolsByServer`，`registryForWorkspace` 只把「用户级 + 本项目」
  的工具注入会话注册表（与插件工具同一出口）。
- 连接仍是「所有启用 server 共享」；切项目不改动连接，也不影响其他会话。
- 刷新 `tools/list`（回合边界）只重建工具实例并推送各会话注册表。
- 新增用例：`TestMCPToolsAreScopedPerProject`、`TestPluginToolsAreScopedPerWorkspace`。

#### P3b. 连接空闲回收 ✅ 已完成（2026-12-10，2026-12-11 对齐原版）

- 工具改为 `mcpToolBinding`：不持有 client，执行时按 server 名
  `acquireMCPClient`（缓存命中直接用，空闲回收后按配置重连）。
- `mcpLastUsed` 记录使用时刻；**独立巡检协程**（`startMCPIdleSweeper`，
  `mcpIdleSweepInterval = 15s`）按 `defaultMCPIdleGrace`（**30 秒**，
  对齐原版 `DEFAULT_IDLE_GRACE_MS = 30_000`）回收空闲连接。
  早先只在回合边界巡检、阈值 10 分钟，用户不发新消息就永远不回收，
  空闲态会一直挂着「会话数 × server 数」套 stdio 子进程（每个约 20MB 匿名页）。
- **catalog 连接不参与回收**：它等价于原版进程级的 `protocol-settings` 租约，
  是设置页/工具目录的常驻视角；空闲态因此稳定收敛到「每个 server 一条
  catalog 连接」。
- 会话提交时（`ensureMCPForSession` 命中已有连接）刷新 `mcpLastUsed`，
  避免巡检在回合中途收掉正在使用的连接——等价于原版「会话持有租约期间不回收」。
- 回收只关连接，不摘工具绑定：工具面不消失，下一次执行自动重连并刷新定义。
- 用例：`TestMCPIdleEvictionReconnectsOnDemand`（evict 后 client 消失、
  再 acquire 触发第二次 initialize、工具仍在）、
  `TestMCPEvictionKeepsCatalogConnection`、
  `TestRuntime_MCPIdleSweeper_StartStop`。

> 说明：没有做「引用计数 lease + 会话级 release」——工具绑定按需重连已经
> 覆盖了资源回收的目标，避免为每个 scope 增加一套易泄漏的引用计数。
> 原版用「租约引用归零 + 30s setTimeout」实现同一效果，Go 侧用定时巡检等价。

**目标**：连接可被同项目会话共享，可见性由会话视图决定。

**改动**：

- 新增 `internal/agent/mcp_session.go` + `mcp_pool.go`（移植原版语义）：
  - `poolKey = configHash + workspaceKey/sessionID + server`；
  - `MCPSession.config` 从项目过滤后的 server 快照生成；
  - `view.tools` 与 `classifyServer` 照原版收敛状态；
- `buildScope` 创建 `MCPSession`（可异步就绪，首轮按需等待/公告）；
- 删除 `mountableMCPServers` 的全量连接与 `registerMCPTools` 的全局注册；
- `RefreshMCPToolsAsync` → `scope.MCP.Refresh()`；
- MCP 状态沿用现有设置页列表；不新增按会话的面板（原版同样只有设置页 MCP 列表）。

**验收**：

- 两个项目各自配置一个 stdio MCP（不同 cwd/脚本），并发执行：各自只看到自己的工具；
- 同项目两个并发会话共享同一连接（pool stats 引用计数 = 2）；
- 删除一个会话不影响另一个的 lease；
- 新增 `internal/agent/mcp_lease_test.go`（httptest/假 stdio 见现有 `mcp_mount_test.go`）。

**风险**：高（连接生命周期）。可保留 P0 的过滤代码作为特性开关，一个版本后删除。
**提交**：`refactor(mcp): 会话视图 + 连接池 lease`。

### P4. 工作区不可变语义 ✅ 已完成（2026-12-10）

**目标**：正式会话创建后工作区不再变化；删除“切回会话需要重绑”的整类逻辑。

已落地：`workspace_binding.go` 删除「引擎忙就跳过重绑」分支（正式会话参数已固定在
SessionScope/TurnRunner，重绑只影响 UI 全局态）；设置→插件、自动化默认工作区
改为跟随当前会话（`resolveCurrentProjectRoot` / `resolveCurrentWorkspaceRoot`）。
新增 `internal/ui/workspace_scope_p4_test.go`。

**改动**：

- `workspace_binding.go`：`rebindWorkspaceForLocked` 只允许草稿/无会话路径调用；
- 删除 `isEngineBusyLocked` 跳过分支与 `boundWorkspacePath` 对正式会话的依赖；
- 会话切换只切显示与会话级模型/权限（`applySessionExecutionLocked` 保留）；
- worktree 分支/编辑重试：新建 scope，而不是改旧 scope；
- UI 中读 `boundWorkspacePath/boundProjectPath` 的地方（插件作用域、技能页等）
  统一改成 `resolveCurrentWorkspaceRoot/ProjectRoot`（技能页已改，插件页待改）。

**验收**：

- 「A 运行中切到 B 再切回 A」不会改变 A 的任何执行参数（新增 UI 层回归）；
- 草稿态仍能按项目/新建任务正确绑定；
- 全量 `-race` 通过。

**风险**：中（UI 行为）。**提交**：`refactor(workspace): 正式会话工作区不可变`。

### P5. 收尾 ✅ 已完成（2026-12-10）

- `syncSessionRunners` 只保留用户级全局更新（用户 AGENTS、全局模型默认），
  项目相关内容全部走 scope；
- 文档：更新 `runtime-flow-spec.md` 的“工作区绑定”一节，删掉旧的全局切换描述；
- 删除过渡代码：`MountableMCPServers`、`ScopedTool` 在 MCP 的用法、`boundWorkspacePath` 的正式会话分支。

**提交**：`chore(agent): 清理工作区全局态与过渡代码`。

---

### P6. 复审修复（原版对照）✅ 已完成（2026-12-10）

复审发现三个 P2/P3 之后的真实回归，均已修复：

1. **子代理工具面**：`tools.ContextWithRegistry` + `SpawnOptions.Registry`（`json:"-"`）。
   `AgentTool` 从父轮 ctx 取会话注册表（含插件/MCP 工具），
   `buildScopedRegistryFrom` 以它为 base 再套 spec 的 allow/deny；
   `SendMessage` 续跑同理。原版 child `AgentRuntime` 正是继承父 runtime 工具面。
2. **Skill 工具按会话**：新增 `skillsRegistryFor`，`sessionScope` 注入一个
   项目专属的 `skills.SkillTool`；`pushScopeRegistries` 与技能重扫后同样重建，
   不再出现「提示词列 A 的技能、Skill 工具从 B 加载」。
3. **工具清单**：`Runtime.Tools()` 返回「基础 + 所有插件 target + 所有 MCP 工具」
   的并集（去重、排序），WebAPI 改用 `runtime.Tools()`；设置页/能力接口不再漏项。

顺带修复的 minor：空闲重连回填 `mcpScopes/fingerprint`；插件 target 按
`lastUsed` 回收（10 分钟）；MCP 刷新只推一次注册表；删除悬空的 `PluginPool`
字段；`memoryEnabled` 加锁；草稿态的插件作用域跟随 `DraftProjectID/DraftWorkspacePath`。

回归用例：`TestBuildScopedRegistry_InheritsParentPluginTools`、
`TestSessionScopeSkillToolIsPerProject`、`TestRuntimeToolsIncludesScopedTools`、
`TestStalePluginTargetsArePruned`、`TestUIScopeFollowsDraftTarget`。

### P7. 二次复审修复 ✅ 已完成（2026-12-10）

1. **停用 MCP 后旧工具残留**：`reloadMCPServersLocked` 在「只有下线、没有新连接」
   时会提前 return，跳过了注册表推送。现在记录 `detached` 并在该分支推送一次，
   已创建会话不再看到调用必失败的工具（`TestDisablingMCPServerUpdatesRunningSessionRegistry`）。
2. **`pluginTarget.lastUsed` 数据竞争**：改为 `atomic.Int64` + `touch/idleFor`；
   touch 来自提交/推注册表，回收扫描在插件变更路径，两者可并发
   （`TestPluginTargetLastUsedConcurrent` 配合 `-race`）。
3. **子代理 `skills:` 按项目解析**：Manager 增加 `SetSkillRegistryResolver`，
   Runtime 注入 `skillsRegistryFor`；Spawn 用父轮的 `WorkspacePath/ProjectRoot`
   取技能正文，不再读最后切换项目的全局表
   （`TestSpawnPreloadsSkillsFromParentProject`）。

仍记录在案（未修，属下一轮）：插件提供的子代理定义（plugin agent dirs）仍按
活动项目加载；空闲回收与超长 MCP 调用的时间窗口；`force=true` 重投影会关闭
所有项目的插件池。

### P8. 三轮复审修复 ✅ 已完成（2026-12-10）

1. **MCP 在途调用保护**：`acquireMCPClientLease` 登记 `mcpInFlight`，
   工具执行结束释放；空闲回收跳过有在途调用的连接，避免一次超过 10 分钟的
   MCP 调用被回合边界中断（`TestMCPEvictionSkipsInFlightCalls`）。
2. **插件提供的子代理定义按项目**：`Store.LoadAllAt(workspacePath, pluginDirs)`
   按指定执行目录与插件目录加载规格；Manager 增加 `SetPluginAgentDirsResolver`，
   Spawn/Resume 用父轮的 `WorkspacePath/ProjectRoot` 解析；实例记录这两个字段
   供续跑使用（`TestSpawnResolvesPluginAgentPerProject`）。

明确不做：`force=true` 的插件重投影仍会重建全部执行目录的 target。
曾尝试「工具名相同就复用旧 target」，但插件选项/env 变化时工具名可能不变，
复用会让新配置不生效；宁可按现有行为整体重建，记在这里避免以后误改。

### P9. 四轮复审修复 ✅ 已完成（2026-12-10）

- **Agent 工具的类型描述按会话项目**：`ListEnabledSpecsFor(exec, project)`；会话注册表
  注入 `NewAgentToolForProject`，Metadata 不再读全局规格。子代理/插件 agent 只在
  所属项目的会话里出现在模型可见的 `subagent_type` 说明中
  （`TestSpawnResolvesPluginAgentPerProject` 增加 Metadata 断言）。
- **按项目规格缓存**：`projectSpecs` 以 exec+project 为键缓存；Reload、RegisterSpec、
  插件目录解析器变更时清空，避免每轮构建工具面都扫 agents 目录。

### P10. 对照原版补齐（2026-12-10）

读原版实现后按同一机制调整（不再用工具 schema 承载类型清单）：

- **子代理定义每轮加载**：原版 `createTurnAgentDefinitions` + `turn.ts:815` 每轮
  `prepareAgentDefinitions`；我们改为 `turnStart` 里 `InvalidateProjectSpecs`，
  下一轮第一次使用时重读。
- **类型清单走 ambient note**：原版 `subagent/listing.ts` 把
  `Available agent types for the Agent tool` 作为本轮上下文注入（不进工具 schema）；
  CoFellow 用 `TurnLoopOptions.AgentListing` 在每轮请求前注入一条 wire-only
  system note，Agent 工具描述恢复为通用文案。
  差异：原版持久化 synthetic user notice 并只发增量；我们每轮注入完整清单，
  不写入 transcript（简化，模型可见内容等价）。
- **未知类型报错列表**按父轮项目取（`availableTypeNamesFor`），对应原版
  `runner.ts` 用本 runtime profiles 的 `availableAgentTypes`。
- **background 预检**按父轮项目解析（`SpecBackgroundFor`），对应原版在
  subagent runner 内用 profile.background 决策。
- **MCP 配置移除延迟关闭**：原版 pool 在 refs（租约）归零后才 closeEntry；
  CoFellow 用 `mcpInFlight` + `mcpRetired`，最后一个在途调用释放后再关闭。

### P11. 复审回归修复（2026-12-10）

复审对 P0–P10 做原版对照与复现，修掉四处真实回归 + 两处隔离残留：

1. **ambient listing 注入顺序**（`internal/core/loop/loop.go`）：原版 agent listing
   是用户消息之后的 attachment。旧实现插在幂等追加用户消息之前，导致同一份
   用户内容每轮发两遍（图片双倍计费），且 `isFirstSessionTurn` 把 note 当成
   历史，SessionStart hook 永不触发。现在移到 `needAppend` / pre-turn hooks
   之后，标 `Synthetic`，不写入 transcript。
   （`TestAgentListingDoesNotDuplicateUserMessage`、
   `TestAgentListingKeepsSessionStartHook`）
2. **子代理规格跨项目泄漏**（`internal/core/subagent/manager.go`）：`Reload()` 改为只
   加载内置 + 用户级（`LoadAllAt("", nil)`），项目级规格完全由 `specsFor` 按
   exec+project 叠加。原先全局快照带上「最后活动项目」的 workspace/插件 agents，
   A 会话能看到并派生 B 的 agent。
   （`TestProjectSpecsDoNotLeakFromActiveProject`）
3. **CLI 丢失插件/MCP 工具**（`cmd/cli/main.go`）：`RunnerFactory` 改用
   `NewSessionRunner`；相位监听挂到每个新 runner（按指针去重）。
4. **TodoStore 会话隔离**（`internal/tools/builtin/todo.go`）：按 sessionID 分桶，
   会话删除时 `RemoveSession`；子代理仍被 blockedChildTools 挡住（它们与父会话
   共享 SessionFromContext）。
5. **MCP 连接默认 session 隔离**（`internal/agent/mcp_runtime.go`）：
   `config.MCPServerConfig` 新增 `Isolation`，连接池键改为
   `server + isolation scope`；默认每会话一条连接，`workspace` 才按项目共享。
   catalog 池只服务工具目录/状态；工具绑定按会话池键执行。
   （`TestMCPConnectionsAreSessionIsolatedByDefault`、
   `TestMCPWorkspaceIsolationSharesByProject`）
6. **插件投影按会话 + 在途保护**（`internal/agent/plugin_targets.go`）：插件 target
   按 `执行目录 + sessionID` 分池；force 重投影关闭旧 target 时等
   `pluginTargetDrainTimeout` 让在途工具调用退出。
   （`TestPluginTargetsAreScopedPerSession`、`TestPluginTargetCloseDrainsInFlight`）

## 8. 全局不变量（每一步都要满足）

1. **会话隔离**：任一时刻执行中的 turn，其 workspace/AGENTS/技能/插件/MCP/hooks
   只来自自己的 scope，不随其他会话的创建/切换变化。
2. **连接默认不共享**：MCP/插件连接默认按会话隔离；只有显式
   `isolation: "workspace"` 的无状态 server 按项目共享。“可见性”永远按会话视图。
3. **禁止广播项目态**：`syncSessionRunners` 不得写 workspace/project/技能/插件/MCP。
4. **草稿例外**：无会话路径可以继续使用全局默认工作区，但不得污染已有 scope。
5. **可解释状态**：设置页展示的 workspace/插件/MCP 状态必须与当前活动项目一致；不为此新增按会话面板。

由测试锁住：

- `internal/agent/workspace_isolation_test.go`
- `internal/agent/scope_test.go`
- `internal/agent/reproject_test.go`（插件按项目/会话、target 回收与在途保护）
- `internal/agent/mcp_mount_test.go`（MCP 作用域、session/workspace isolation、在途保护）
- `internal/agent/mcp_refresh_test.go`
- `internal/tools/registry_snapshot_test.go`
- `internal/core/loop/agent_listing_test.go`
- `internal/core/subagent/manager_inject_test.go`
- `internal/tools/builtin/todo_test.go`

---

## 9. 测试矩阵

| 层 | 命令 | 频率 |
| --- | --- | --- |
| 单包 | `go test ./internal/agent/... ./internal/plugin/... ./internal/tools/...` | 每次提交 |
| 门禁 | `CGO_ENABLED=0 go build ./... && go vet ./... && go test ./test/arch/` | 每次提交 |
| 并发 | `CGO_ENABLED=1 go test -race ./internal/agent/... ./internal/tools/...` | 每次提交 |
| 全量 | `go test ./...` | 每阶段 |
| 人工 | 桌面双项目并发 + Web/手机各开一个会话 | 每阶段 |

人工验收脚本（建议固化为 E2E）：

1. 项目 A、B 各写一份不同 `AGENTS.md`、各放一个 `.cofellow/skills/<name>/SKILL.md`；
2. A、B 各配一个 workspace 级 MCP（stdio，回显 cwd）；
3. 同一插件在 A、B 都启用；
4. 同时发起两个 turn，断言：
   - 各自系统提示词的 Working Directory / AGENTS 正确；
   - 各自工具清单只含自己项目的 MCP/插件工具；
   - 插件工具执行回显的 cwd 是各自项目；
   - 任一 turn 结束/停止不影响另一个。

---

## 10. 非目标

- 不引入每项目独立安装/缓存/卸载插件（沿用现有「全局安装 + 项目启停覆盖」模型）。
- 不改变 `shared/theme`、UI 组件、Web/Mobile 契约。
- 不把 `AgentRuntime` 整个照搬成 Go 结构；只复用它的**边界划分**。
- 不在本迁移里改动压缩/召回/自动化的业务语义。

---

## 11. 术语对照

| 原版 | CoFellow 目标 |
| --- | --- |
| `AgentRuntime`（每会话） | `SessionScope` + 现有 `TurnRunner` |
| `ToolRegistry`（每 runtime） | `SessionScope.Registry` |
| `createMcpSession` / `McpSessionView` | `SessionScope.MCP` |
| `MCPConnectionPool` + lease | `MCPPool`（workspace/session 维度） |
| plugin `workingDirectory` | `ProjectRoot` / `WorkspacePath` 分离 |
| `plugin:<name>:<server>` | 保持现有 `mcp__<server>__<tool>`，按 scope 注入 |
| `new AgentRuntime`（子代理） | 子 scope（继承父 ProjectRoot，独立工具视图） |
