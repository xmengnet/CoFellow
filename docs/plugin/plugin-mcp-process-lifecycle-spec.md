# 插件 MCP 子进程生命周期与内存占用优化规范

> 日期：2026-11-19 ｜ 范围：`apps/zcode-go` ｜ 关联：[plugin-marketplace-arch-and-compat-spec.md](plugin-marketplace-arch-and-compat-spec.md)、[runtime-flow-spec.md](../kernel/runtime-flow-spec.md)
>
> 本文是「插件 MCP 子进程何时启动、怎么启动、何时回收」的**唯一事实文档**。
> 它自带全部外部约束（插件清单形态、跨进程协议常量、实测数据），
> 修改这部分行为时**不需要再回查原版 TypeScript 仓库**。
> 改动前先改本文，再改实现。
>
> **实现状态（2026-12-04）**：P0（启动命令归一化）、P1（懒启动 + 引用计数 + 空闲回收）、
> P2 的 env 合并 / cwd / 进程收尸已落地，见 §5 与 §9；Windows 的隐藏控制台与 `.cmd` 启动见 §5.4。
> P2 的 node shim 与官方鉴权尚未实现。

---

## 1. 问题与实测证据

### 1.1 现象

`mygo dev` 启动后，进程树 RSS 约 800 MB。观测方法（Linux）：

```bash
ps -eo pid,ppid,rss,etime,args | grep -E 'cofellow-dev|mygo dev'
# 逐进程真实独占内存（PSS 才是跨进程去重后的口径）
for p in <pid...>; do awk '/Rss|Pss|Anonymous/{print FILENAME, $1, $2}' /proc/$p/smaps_rollup; done
```

### 1.2 实测拆解（2026-11-19，四插件默认启用，静置状态）

| 进程 | RSS | PSS | 私有 anon | 身份 |
| --- | --- | --- | --- | --- |
| `cofellow-dev` 主进程 | 193 MB | 154 MB | 78 MB | Go 应用本体 |
| documents 宿主 | 151 MB | 71 MB | 65 MB | `zcode-cli`（Electron 二进制跑 node） |
| spreadsheets 宿主 | 152 MB | 75 MB | 69 MB | 同上 |
| presentations 宿主 | 151 MB | 75 MB | 69 MB | 同上 |
| zcode-site 宿主 | 151 MB | 71 MB | 65 MB | 同上 |
| **合计** | **801 MB** | **452 MB** | 351 MB | |

结论：**约 600 MB RSS / 300 MB PSS 来自四个插件 MCP 宿主，不是 Go 主进程泄漏。**
主进程在空闲时 anon 在 52–110 MB 之间锯齿回落，无单调增长，无泄漏。

### 1.3 同一插件宿主的三种启动方式对比（握手 + `tools/list` 完成后静置）

| 启动方式 | RSS | PSS | 私有 anon | 握手耗时 |
| --- | --- | --- | --- | --- |
| A. 现状：`/opt/ZCode/zcode` + `zcode.cjs __zcode-plugin-host` + `ELECTRON_RUN_AS_NODE=1` | 153 MB | 76 MB | 69 MB | 570 ms |
| B. Electron-as-node 直接跑 `dist/server.mjs` | 110 MB | 35 MB | 31 MB | ~120 ms |
| C. 系统 node + `zcode.cjs __zcode-plugin-host` | 202 MB | 179 MB | 159 MB | 600 ms |
| D. **系统 node 直接跑 `dist/server.mjs`** | **75 MB** | **53 MB** | 33 MB | **110 ms** |

四插件合计：

| 方案 | RSS | PSS |
| --- | --- | --- |
| A（现状） | 601 MB | 293 MB |
| B（Electron 直跑） | 439 MB | 138 MB |
| D（系统 node 直跑） | **302 MB** | **163 MB** |
| 懒启动（应用空闲） | **0** | **0** |

三种运行的 Node 版本：Electron-as-node = v24.21.0，系统 node = v22.23.5。
方案 B/D 的官方四件套全部握手成功并返回工具清单（documents/spreadsheets/presentations 各 15 个工具，zcode-site 2 个），
`get_view` 实际调用返回正常业务响应。四个 `dist/server.mjs` 是自包含 bundle（`ajv` 已内联，
只 import `node:crypto`/`node:fs`/`node:module`/`node:path`/`node:process`/`node:url`），
**不依赖 `zcode.cjs` 即可运行**。

---

## 2. 外部约束（不需要回查原版仓库的部分）

### 2.1 插件的 MCP 声明形态

`<插件缓存>/.cofellow-plugin/plugin.json`（由 `internal/plugin/manifest.go` 的 `LoadManifestFromDir` 解析；
`.zcode-plugin` / `.claude-plugin` / `.codex-plugin` 与根级 `plugin.json` 作为兼容格式同样识别）：

```json
{
  "name": "documents",
  "version": "0.2.1",
  "mcpServers": {
    "documents": {
      "type": "stdio",
      "command": "/opt/ZCode/zcode",
      "args": [
        "/opt/ZCode/resources/glm/zcode.cjs",
        "__zcode-plugin-host",
        "/home/user/.zcode/cli/plugins/cache/zcode-plugins-official/documents/0.2.1/dist/server.mjs"
      ],
      "cwd": "${ZCODE_PROJECT_DIR}",
      "env": { "ELECTRON_RUN_AS_NODE": "1", "ZCODE_PLUGIN_ID": "documents@zcode-plugins-official" }
    }
  }
}
```

两个关键事实：

1. **`args` 的形态是 wrapper 特征**：`[<宿主 JS>, "__zcode-plugin-host", <server 入口>, ...附加参数]`。
   常量：`__zcode-plugin-host`（原版 `ZCODE_PLUGIN_HOST_COMMAND`）。
2. **`args[2]` 就是可直接执行的 MCP server 入口**（`dist/server.mjs` 或旧版的 `dist/mcp/server.js`），
   它导出 `main()` 并自己接管 stdin/stdout 的 `StdioServerTransport`。

`cwd` 字段：原版会 `resolve(workingDirectory, config.cwd)` 后传给 transport；Go 版声明了但从未生效。

### 2.2 哪些插件必须保留 wrapper

| 插件 ID | 原因 | 处置 |
| --- | --- | --- |
| `computer-use@zcode-plugins-official` | wrapper 负责从进程内快照恢复 CUA broker socket/authority 凭据并校验 plugin id 与 node_repl 标志，任一不符在 import 前拒绝 | **必须保留 wrapper**，不参与直跑改写 |
| 其他官方/第三方 | 直跑无副作用（`process.argv` 差异不影响 server 行为，实测已验证） | 可直跑，握手失败再回退 wrapper |

> 判定白名单按 `ZCODE_PLUGIN_ID` 精确匹配（大小写不敏感），不要按插件名模糊匹配。

### 2.3 官方鉴权（与内存优化无关，但影响是否值得常驻）

`auth: { "type": "zcode_official", "provider": "jwt_token" }` 的 server（`zcode-site`、`image-search`）
要求宿主在每条 JSON-RPC 消息的 `params._meta["com.zcode/official-mcp-auth"]` 上带身份头，
值为 `{ ok: true, headers: {...} }` 或 `{ ok: false, reason: "official_auth_unavailable" | ... }`。

Go 版当前**没有登录态**，因此这类插件即便进程起来，工具调用也恒返回 `official_auth_unavailable`
（已实测）。在实现 P2 的鉴权前，这类插件属于**纯占内存**，P1 的懒启动会自动把它们赶到空闲不占内存。

### 2.4 运行环境探测的现状

- `internal/plugin/projector.go:96-147` 的 `DetectSystemEnvironment` 已探测 `node`/`npx`/`python3`/`uvx`/`bun` 的绝对路径，
  但结果**只用于打诊断**，没有参与启动决策。
- 宿主 PATH 里有 node（本机 v22.23.5）。官方四件套实测不需要 Node ≥ 24（`zcode-site` 的
  `package.json engines: node>=24` 只是声明，bundle 未使用任何 Node 24+ API）。

---

## 3. 根因（按影响排序，含精确锚点）

| # | 根因 | 锚点 | 后果 |
| --- | --- | --- | --- |
| R1 | **启动即同步拉起全部插件 MCP** | `internal/agent/runtime.go:311-319`（`NewRuntime` 内 `pluginProj.ProjectAll(ctx)`） | 应用一打开就有 4 个常驻宿主，与是否用插件无关 |
| R2 | **无空闲回收**，只在重投影/退出时关闭 | `internal/plugin/projector.go:527`（`mcpClients` 常驻）、`projector.go:544-557`（`Close`）、`runtime.go:805-823` | 空闲数小时仍占 300 MB PSS |
| R3 | **原样执行 wrapper 命令**，不归一化 | `internal/plugin/projector.go:445-450`（`srvCfg.Command/args` 直接 `StartSubprocessClient`） | 每个宿主多背 219 MB Electron 二进制 + `zcode.cjs` 的 160 MB anon |
| R4 | **子进程不继承宿主 env** | `internal/tools/mcp/client.go:136-142`（只 `append` 插件 env，未 merge `os.Environ()`） | 只有 9–10 个变量，缺 `PATH`/`HOME`/`LANG`；任何调 `npx`/读 `$HOME` 的插件直接失败 |
| R5 | **`cwd` 解析后从未应用** | `internal/plugin/types.go:10-15` 有 `Cwd`，`client.go:136` 无 `cmd.Dir` | 依赖相对路径的插件在错误目录启动 |
| R6 | **没有 `cmd.Wait()`**，只 `Kill` | `internal/tools/mcp/client.go:276-297` | 子进程退出后留 `Z` 态僵尸直到父进程退出（已用最小 Go 程序复现） |
| R7 | **工具在启动期就全量注册** | `projector.go:490-530`（握手 + `ListTools` + `NewToolAdapter`） | 工具清单与进程绑定，无法「先有清单、后起进程」 |
| R8 | **官方鉴权未实现** | `types.go` 的 `MCPServerConfig` 无 `Auth`/`Official` 字段 | `zcode-site`/`image-search` 恒不可用却照常拉起 |

---

## 4. 目标设计

### 4.1 状态所有者

| 关注点 | 唯一所有者 | 不负责 |
| --- | --- | --- |
| 插件启用态 / 用户配置 | `plugin.Store`（`~/.zcode/cli/plugins` 或 `~/.cofellow/plugins` 存储 + `<storageRoot>/config.json`） | 不管进程 |
| **MCP 子进程生命周期**（启动/引用计数/空闲回收） | **`plugin.MCPPool`**（P1 新增） | 不管工具语义 |
| 工具元数据（名称/描述/schema） | `tools.Registry` | 不管进程 |
| 工具调用路由 | `mcp.ToolAdapter`（持有 pool 句柄，不直接持有进程） | 不管何时回收 |
| Skills 投影与诊断 | `plugin.Projector` | 不管 MCP 进程 |

关键约束：**`mcp.Client` 不再作为长期字段挂在 Projector 上**，
而是由 `MCPPool` 以 `(pluginID, serverName, configHash)` 为键持有，引用计数归零后按 idle grace 回收。

### 4.2 进程生命周期状态机

```mermaid
stateDiagram-v2
    [*] --> Declared: ProjectAll 读到 mcpServers（不 spawn）
    Declared --> Starting: 首次 Execute / EnsureReady
    Starting --> Ready: initialize + tools/list 成功
    Starting --> Failed: 握手失败或启动失败
    Failed --> Starting: 下次调用（指数退避，上限 1 次重试）
    Ready --> Ready: 每次 Execute 刷新 lastUsedAt，refCount++
    Ready --> Idle: refCount == 0
    Idle --> Ready: 新调用在 grace 内（不重建进程）
    Idle --> Closing: 超过 idleGrace
    Closing --> Declared: 进程已 Wait 回收
    Closing --> [*]: Runtime.Close
```

### 4.3 事件顺序（一次完整往返）

```
启动 Main
  └─ NewRuntime
       ├─ plugin.Projector.ProjectAll()          # 只做：扫 skills、解析清单、构造 LaunchSpec、缓存工具元数据
       │    └─ 不 spawn 任何进程
       └─ MCPPool 构造（空）

用户发第一条消息
  └─ TurnLoop.ExecuteTurn
       ├─ (可选) EnsureMCPReady(ctx)             # 预热：并行起所有会用到工具集的宿主
       └─ model 请求带 tools = Registry.List()   # 元数据来自启动期缓存，无需进程

模型调 plugin 工具
  └─ ToolAdapter.Execute
       ├─ pool.Acquire(pluginID, server)        # refCount++ / 进程已 Ready 则直接复用
       ├─ client.Call("tools/call", params)
       └─ pool.Release(...)                     # refCount--，归零后开始 grace 计时

闲置超过 idleGrace（默认 5 分钟）
  └─ pool 关闭 client：stdin close → SIGTERM → 3s 后 SIGKILL → cmd.Wait()

退出
  └─ Runtime.Close → pool.Close()（忽略 refCount，全部回收）
```

### 4.4 默认参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `plugins.lazyStart` | `true` | 关掉即回到「启动期同步拉起」，用于对照与回退 |
| `plugins.idleGraceMinutes` | `5` | 原版是 30 秒；对话中连续提问间隔通常 > 30s，过早回收会让每轮多付一次握手 |
| `plugins.runtime` | `"auto"` | `auto` / `"system-node"` / `"electron"` / `"wrapper"` |
| 握手超时 | 沿用 `mcpHandshakeTimeout = 8s`（`projector.go:95`） | 直跑失败 → 用原命令重试一次，仍失败才记诊断 |

---

## 5. 实施方案

### 5.1 P0：启动命令归一化（先降单进程成本，不动生命周期）

**新增文件** `internal/plugin/launch.go`：

```go
// LaunchMode 决定 stdio MCP 子进程用哪种运行时启动。
type LaunchMode string

const (
    LaunchAuto       LaunchMode = "auto"
    LaunchSystemNode LaunchMode = "system-node"
    LaunchElectron   LaunchMode = "electron"
    LaunchWrapper    LaunchMode = "wrapper"   // 原样执行 manifest 里的 command/args
)

// LaunchSpec 是归一化后的启动参数；命令与 env 都不含未展开的占位符。
type LaunchSpec struct {
    Command string
    Args    []string
    Env     map[string]string   // 插件声明的 env（不含宿主 env，宿主 env 在 client 层合并）
    Cwd     string
    Mode    LaunchMode
    // Fallback 是直跑失败后要用的原始 wrapper 规格（Mode == LaunchWrapper 时为空）。
    Fallback *LaunchSpec
    // RequiresWrapper 为真表示该插件必须走 wrapper（CUA 等），禁止改写。
    RequiresWrapper bool
}

// ResolveLaunchSpec 把 manifest 里的 command/args 归一化为可直接执行的入口。
func ResolveLaunchSpec(pluginID, command string, args []string, env map[string]string,
    cwd string, mode LaunchMode, runtimePath string) LaunchSpec
```

判定规则（务必按顺序，缺一不可）：

1. `args` 中不含 `__zcode-plugin-host` → 原样返回 `Mode: LaunchWrapper`（非官方插件、npx/python 型插件都走这里）。
2. `pluginID` 命中 CUA 白名单（`computer-use@zcode-plugins-official`）→ 原样返回 `Mode: LaunchWrapper`，`RequiresWrapper = true`。
3. 取出 `serverEntry := args[idxOfHostCommand+1]`；若它不像文件路径（无 `.js`/`.mjs`/`.cjs` 后缀或含其他子命令）→ 原样返回 wrapper。
4. 选择运行时（`mode == LaunchAuto` 时）：
   - 系统 node 存在且 `>= 20` → `Command: <node 绝对路径>`, `Args: [serverEntry, extraArgs...]`
   - 否则若 manifest 的 `Command` 本身是 Electron/Helper 且支持 `ELECTRON_RUN_AS_NODE` →
     `Command: <原 command>`, `Args: [serverEntry, ...]`, `Env` 加 `ELECTRON_RUN_AS_NODE=1`
   - 否则 → wrapper
5. 直跑时 `Env` 保留插件 `env`（含 `ZCODE_PLUGIN_ID`），**删除 `ELECTRON_RUN_AS_NODE`**（系统 node 下无意义）；
   `Fallback` 填原 wrapper 规格。

node 版本探测不要每次 `exec node -v`：在 `DetectSystemEnvironment` 里一次性跑 `node -v` 并解析
（`projector.go:96` 的 `EnvCapabilities` 增加 `NodeVersion string` 字段）。

**改造点** `internal/plugin/projector.go:445-450`：

```go
spec := ResolveLaunchSpec(inst.ID, command, args, env, expandVariables(srvCfg.Cwd, vars, env),
    p.runtimeMode, p.runtimePath)

client, err = mcp.StartSubprocessClient(mcp.SubprocessSpec{
    Command: spec.Command, Args: spec.Args, Env: spec.Env, Cwd: spec.Cwd,
})
if err == nil && spec.Fallback != nil {
    // 直跑握不上手时回退原 wrapper：行为不劣于现状。
    if initErr := client.Initialize(srvCtx); initErr != nil { ... 关闭并重试 spec.Fallback ... }
}
```

失败统计写诊断（`DiagnosticItem{Severity:"info", Message:"launched via system-node"}`），
让设置页能看到每个宿主实际用的运行时，便于用户自查。

**验收**：四个官方插件在 `LaunchAuto` 下 `Mode == "system-node"`；
`ps` 里宿主 `exe` 指向 `/usr/bin/node`；四插件合计 PSS ≤ 170 MB。

### 5.2 P1：懒启动 + 引用计数 + 空闲回收（核心）

#### 5.2.1 新增 `internal/plugin/mcp_pool.go`

```go
type PoolKey struct{ PluginID, Server string }

type pooledServer struct {
    key        PoolKey
    spec       LaunchSpec
    client     *mcp.Client     // nil 表示未启动
    refs       int
    starting   chan struct{}   // 并发首次调用共享一次启动
    lastUsedAt time.Time
    timer      *time.Timer     // 空闲回收
    failedUntil time.Time      // 退避
}

type MCPPool struct {
    mu       sync.Mutex
    servers  map[PoolKey]*pooledServer
    idle     time.Duration
    runtime  LaunchMode
    runtimePath string
    diag     func(DiagnosticItem)
}

func (p *MCPPool) Acquire(ctx context.Context, key PoolKey) (*mcp.Client, error)
func (p *MCPPool) Release(key PoolKey)
func (p *MCPPool) EnsureReady(ctx context.Context, keys []PoolKey)   // 可选预热，并行
func (p *MCPPool) Close() error
```

`Acquire` 的并发语义（必须与现有 `ReprojectPlugins` 的替换语义一致）：

- 已 `Ready` → `refs++`、取消 pending 的 idle timer，直接返回。
- 正在 `Starting` → 等待 `starting` 关闭后复用同一个 client（不要二次 spawn）。
- `Declared` / `Idle` / `Failed(退避已过)` → 启动一次；`starting` 保证只 spawn 一次。
- `Refs` 计数是全局的，子代理复用同一 adapter 时自然共享（`subagent/manager.go:584-600`
  的 `buildScopedRegistry` 拷贝的是 adapter 指针，不需要额外处理）。

`Release`：`refs--`；归零时 `timer = time.AfterFunc(idle, ...)`，到点且 `refs == 0` 才 `closeClient`。
`closeClient` 顺序：关 stdin → `SIGTERM` → 3 秒后 `SIGKILL` → `cmd.Wait()`。

#### 5.2.2 工具注册改为「元数据先注册，进程后启动」

`internal/tools/mcp/client.go:649-700` 的 `ToolAdapter` 改为：

```go
// LazyToolAdapter 持有工具元数据与启动规格；进程在首次 Execute 时才启动。
type LazyToolAdapter struct {
    meta  tools.ToolMetadata
    pool  *MCPPool
    key   PoolKey
    tool  string   // 服务端真实工具名（不带命名空间前缀）
}

func (a *LazyToolAdapter) Execute(ctx context.Context, input json.RawMessage) (string, error) {
    client, err := a.pool.Acquire(ctx, a.key)
    if err != nil {
        return "", fmt.Errorf("mcp server unavailable: %w", err)
    }
    defer a.pool.Release(a.key)
    return callTool(ctx, client, a.tool, input)
}
```

保留现有 `NewToolAdapter`（给定 client 的同步版本）用于测试与「已经持有 client」的场景。

#### 5.2.3 元数据缓存（已落地）

懒启动的代价是启动期没有进程可查 `tools/list`。已采用并落地的方案：

- 缓存文件：`~/.cofellow/plugin-mcp-tools.json`（`config.AppHome()` 下，与会话/记忆同级），
  结构 `{version:1, entries:{"plugin:<name>:<server>": {configHash, tools:[...]}}}`。
- `configHash` = `sha256(installPath + version + LaunchSpec(command/args/cwd/env))`，
  任一变化即视为缓存失效（插件升级、配置改动、运行时切换都不会沿用旧 schema）。
- **冷启动种子采集**：`MCPPool.SeedMissing` 在所有 `configHash` 未命中的 server 上
  并行起一次子进程（sem=4），抓 `tools/list` 落盘后**立即关闭进程**；随后重投影，
  工具才进注册表。这只发生在首次安装/升级后，常态启动零采集、零进程。
- 命中缓存时直接构造 `LazyToolAdapter`，**不 spawn**。
- 进程因真实调用启动后，`refreshToolCache` 再拉一次 `tools/list` 校正缓存，
  防止「版本号没变但内容变了」的漂移。

已否决的两条路：**B** 占位工具会破坏 schema 校验；**C** 后台预热等于进程常驻，没做懒启动。

#### 5.2.4 接线改动（已落地）

| 位置 | 实际改动 |
| --- | --- |
| `runtime.go` `NewRuntime` | 构造 `MCPPool`（`NewMCPPool(launchMode, DetectSystemEnvironment(), cfg.Plugins.MCPIdleGrace(), nil)`）；`ProjectAll` 走懒启动；`projectToolsWithSeed` 负责冷启动种子 + 重投影 |
| `runtime.go` `ReprojectPlugins` | 先 `pool.Reset()` 丢弃登记与进程，再重建 projector 并重新登记；同样经 `projectToolsWithSeed` |
| `runtime.go` `Runtime.Close` | 追加 `pool.Close()`，且在 projector 关闭之后 |
| `runtime.go` `SetWorkspace` | 改用新工作区后调用 `ReprojectPlugins`（池随之重建，插件 cwd/`ZCODE_PROJECT_DIR` 跟着换） |
| `config.go` `AppConfig` | 新增 `Plugins PluginRuntimeConfig`（`lazyStart` / `idleGraceMinutes` / `runtime`），`LoadConfig`/`SaveConfig` 均 `Normalize` |
| `projector.go` | 新增 `LaunchMode`、`LazyStart`、`pool` 字段与 `EnableLazyMCP`；`projectMCPLocked` 抽出 `dialStdioServer`/`startAndHandshake` |

**HTTP/SSE 不参与懒启动**：远程传输没有子进程成本，`registerLazyMCP` 直接复用
`projectMCPLocked` 的远程分支连上并入清单。此前误把它一起跳过，导致远程 MCP 工具消失，
已由 `TestProjectorProjectsHTTPMCPServer` 回归覆盖。
| `main.go:149-158` 的 `OnPluginsChanged` | 保持调用 `ReprojectPlugins`，语义变成「失效 + 重建元数据」 |
| `config.go:235` `AppConfig` | 增加 `Plugins PluginRuntimeConfig`：`lazyStart`、`idleGraceMinutes`、`runtime`。缺失字段按默认值收敛（照 `MemoryConfig.Normalize` 的写法） |

### 5.3 P2：正确性补齐（第三方插件必需，官方四件套也受益）

按顺序做，每项都要有回归测试。**1–3 已落地，4–5 待做。**

1. **env 合并（已落地）** —— `StartSubprocessClientSpec` 用
   `cmd.Env = append(os.Environ(), formatEnv(spec.Env)...)`。同名的 key 追加在末尾，
   exec 层后者生效（POSIX 语义），不要用 map 覆盖后拼装。
   回归：`TestStartSubprocessClientSpec_AppliesEnvAndCwd`。
2. **cwd（已落地）** —— `if spec.Cwd != "" { cmd.Dir = spec.Cwd }`，同用例覆盖。
3. **进程回收（已落地）** —— `StartSubprocessClientSpec` 启动后立即起 `cmd.Wait()` 协程并
   关闭 `waitDone`；`Close` 走「关 stdin → 等自行退出 → 超时 `Kill` → 等收尸」，
   `closeGrace = 3s`。回归：`TestClientClose_ReapsProcess`、`TestClientClose_StdinEOFExitsQuickly`。
4. **node 兜底 shim（待做）**：宿主 PATH 无 node/npx 时，写一份静态 shim 目录（`node`/`npm`/`npx`
   三个脚本，全部路径经环境变量传入，不写死机器路径），并把该目录追加到子进程 PATH 末尾。
   参考语义：优先用系统 node；没有则用 `ELECTRON_RUN_AS_NODE` 直跑；再没有才报诊断。
   现状：`ResolveLaunchSpec` 在系统 node 缺失/版本不足时会回退 Electron 直跑或 wrapper，
   因此官方四件套本身可用；缺的是让 `npx` 型第三方插件也能启动。
5. **官方鉴权（待做）**：在 `MCPServerConfig` 增加 `Auth *MCAuthConfig`（`type`/`provider`）；
   `Client` 发送时把 `params._meta` 注入 `com.zcode/official-mcp-auth`。
   在拿到登录态（JWT / Coding Plan 凭据）之前，`ok:false, reason:"official_auth_unavailable"` 也必须显式下发，
   不要静默省略——插件侧会把它翻译成可给用户看的原因。

### 5.4 Windows：控制台窗口与批处理启动（已落地）

桌面端在 Windows 上以 `-H=windowsgui` 构建，进程**没有控制台**。这类进程再启动任何控制台程序
（`node`、`git`、`npx`、`sh`……）时 Windows 会为其新分配一个可见 console 窗口，
用户看到的就是「MCP 服务器一启动就弹出一个黑色窗口」，以及 Composer 的 Git 统计
（每秒读一次 `git status --porcelain`）持续闪窗。

两个必须同时处理的问题：

| 问题 | 现象 | 修复 |
| --- | --- | --- |
| 无控制台宿主拉起控制台程序 | 每次启动/重连 MCP server、每次 git 轮询都闪黑窗 | `pkg/sysproc.HideConsole(cmd)` 给子进程加 `CREATE_NO_WINDOW`；Unix 上是空操作 |
| `npx`/`uvx` 实际是 `.cmd` 脚本 | `CreateProcess` 不能直接执行批处理，Start 直接失败 | 解析 `LookPath` 后若扩展名为 `.cmd`/`.bat`，改经 `cmd.exe /d /s /c <命令行>` 执行 |

批处理的命令行**必须自己拼**，不能写 `exec.Command("cmd.exe", "/c", script, args...)`：
Go 按 `CommandLineToArgvW` 规则加引号，而 `cmd.exe` 在 `/c` 后会剥掉最外层引号，
参数含空格/引号时命令被拼坏（CVE-2024-24576 同类问题）。
实现见 `internal/tools/mcp/cmdline.go` 的 `buildCmdExeLine`（cross-spawn 口径）：
参数整体加引号后前置 `^` 转义 cmd 元字符，脚本路径作为命令只转义元字符，
经 `SysProcAttr.CmdLine` 传给 `CreateProcess`。

`HideConsole` 的调用点（全部是「桌面宿主不直接显示输出」的子进程）：
`internal/tools/mcp/subprocess_windows.go`、`internal/plugin/launch.go`（`node -v` 探测）、
`internal/worktree/worktree.go`、`internal/webapi/handlers_git.go`、`internal/ui/gitinfo.go`、
`pkg/gitgraph/gitgraph.go`、`internal/ui/shell_view.go`（explorer / `cmd start`）、
`internal/tools/bash/background_proc_windows.go`（`taskkill`）。

**执行用户命令文本**的路径不逐个调用 `HideConsole`，而是收敛在 `pkg/shell`：
`shell.NewCommand` / `NewCommandContext` / `Spec.Cmd` / `Spec.CmdContext` 内部统一打标，
Bash 工具与 Hook runner 都走它。这样后续新增的「跑命令文本」调用点自动继承该属性，
不会再出现漏加。`internal/tools/bash/{bash,background}.go` 与 `internal/core/hooks/hooks.go`
因此不含 `sysproc` 导入。

**明确不做**：不尝试 `AllocConsole`/`AttachConsole` 给宿主补一个控制台——
这会把「闪窗」换成「常驻一个空窗口」，且与 GUI 构建的意图冲突。

回归测试：

| 文件 | 覆盖 |
| --- | --- |
| `pkg/sysproc/sysproc_windows_test.go` | 必须加 `CREATE_NO_WINDOW`；不覆盖调用方已设的 `CreationFlags` |
| `pkg/sysproc/sysproc_other_test.go` | 非 Windows 上不改动 `SysProcAttr`（不破坏后台命令的 `Setpgid`） |
| `pkg/shell/console_windows_test.go` / `console_test.go` | `NewCommand` 与 `Spec.Cmd` 带 `CREATE_NO_WINDOW`；非 Windows 不改 `SysProcAttr` |
| `internal/tools/mcp/cmdline_test.go` | 脚本路径与参数含空格/引号/结尾反斜杠时的命令行拼装 |

---

## 6. 验收场景

每条都要能独立执行，不依赖人工观感。

### S1 空闲零宿主

```bash
# 启动后静置 60 秒，进程树里不应出现任何 zcode-cli / node 插件宿主
ps -eo pid,ppid,args | grep -E 'zcode-cli|__zcode-plugin-host' | grep -v grep
# 期望：只有主进程与终端 shell
```

### S2 首次调用才起进程

在 UI 里触发一次 `get_view`（documents 插件），然后：

```bash
P=$(pgrep -f cofellow-dev | head -1)
ls -l /proc/$P/task/*/children          # 应只多出 1 个宿主
readlink /proc/<child-pid>/exe          # 期望 /usr/bin/node
```

### S3 空闲回收

调用后静置 `idleGraceMinutes + 1` 分钟 → 宿主消失；再调用一次 → 重新出现且调用成功。

### S4 单进程成本

四个官方插件全部调用一次后，宿主合计 PSS ≤ 170 MB（方案 D 实测 163 MB），RSS ≤ 320 MB（实测 302 MB）。
对照基线：现状 601 MB RSS / 293 MB PSS。

### S5 CUA 不被改写

`computer-use@zcode-plugins-official` 的 `LaunchSpec.Mode == LaunchWrapper` 且 `RequiresWrapper == true`；
单测断言其 `Command`/`Args` 与 manifest 一致。

### S6 握手失败回退

把 `runtime` 设为 `system-node` 并注入一个必然失败的 node 路径 → 诊断里出现
`system-node launch failed; fell back to wrapper`，且进程实际仍能起来（若 wrapper 可用）；
两者都失败时诊断里要有可执行原因（沿用 `describeStartError`，`projector.go:74-88`）。

### S7 并发首次调用只 spawn 一次

两个 goroutine 同时 `Acquire` 同一个 `PoolKey` → 子进程数 == 1，两个调用都成功。

### S8 僵尸零残留

关闭宿主后 5 秒内 `ps -eo stat | grep Z` 计数为 0（`cmd.Wait()` 已回收）。

### S9 工作区切换

`SetWorkspace` 后首次调用使用新 cwd（插件侧读到的 `ZCODE_PROJECT_DIR` 与当前工作区一致）。

### S10 回归：现有功能不退化

- 插件页装/卸/启停 → `OnPluginsChanged` → 元数据与工具清单正确刷新（`plugin_store.go:648`）。
- 子代理调用插件工具成功（`subagent/manager.go:584` 的 scoped registry 拿到的是同一 lazy adapter）。
- `PluginDiagnostics`（`runtime.go:443`）仍能列出每个宿主的启动方式与失败原因。

### 工程门禁

```bash
cd apps/zcode-go
go build ./...            # 或 go vet ./internal/...
gofmt -l internal/
go test ./internal/plugin/ ./internal/tools/mcp/
```

仓库根目录仍需 `node scripts/check-workspace-freshness.mjs` 与相关架构检查
（本模块不涉及 `packages/*`，无需跑前端 lint）。

---

## 7. 风险与回退

| 风险 | 影响 | 处置 |
| --- | --- | --- |
| 直跑后 `process.argv` 与 wrapper 下不同 | 个别 server 若依赖 `argv[1]` 判断入口会异常 | 握手失败自动回退 wrapper（S6）；官方四件套已实测无影响 |
| 丢失 wrapper 的 CUA 凭据恢复 | computer-use 不可用 | 白名单强制 wrapper（S5） |
| 元数据缓存与真实清单漂移 | 模型拿到过期 schema | `configHash` 比对 + 首次成功后校正缓存 |
| 懒启动导致首轮变慢（多了握手） | 每插件 ~110–600 ms，四插件并行 ≈ 0.6 s | `EnsureMCPReady` 在提交首条消息时并行预热；后续轮次复用进程 |
| 回收后仍有 in-flight 调用 | 调用失败 | 回收前检查 `refs == 0`；`Acquire` 期间取消 timer，`Release` 后才计时 |
| 自定义 `runtime` 写坏 | 插件全部不可用 | 非法值回退 `auto`；设置页显示实际生效模式 |

回退开关：`plugins.lazyStart=false` + `plugins.runtime="wrapper"` 即回到当前行为，
不需要回滚代码。

---

## 8. 明确不做

- **不为对齐原版而保留强依赖 ZCode 的插件默认启用**。（早期版本本节写的是「不关默认插件」，
  现按 §10 的产品取舍修订）纯本地插件保留；依赖 ZCode 账号/前端的插件默认关闭，
  手动开启时给诊断说明原因。
- **不做 ZCode 账号鉴权**（`com.zcode/official-mcp-auth` 的 JWT / Coding Plan 凭据下发）。
  只有 `zcode-site` / `image-search` 需要它，而这两个插件在我们的定位里不需要。
- **不为省内存去调 `GOMEMLIMIT`/`GOGC`**。主进程 anon 的锯齿是正常 GC 行为，不是本问题。
  45 MB Go heap 相对于 300 MB 的宿主是次要项。
- **不在 Go 里内嵌 JS 引擎**。插件 server 是 Node bundle，纯 Go 无法执行；
  方案是「复用系统 node / Electron-as-node」而不是自建运行时。
- **不新增 App 业务单测**；只补 `internal/plugin`、`internal/tools/mcp` 与插件中心渲染的
  工程测试（pool 生命周期、LaunchSpec 归一化、env/cwd 合并、僵尸回收、图标与能力清单渲染）。

---

## 9. 实现结果（2026-11-19 落地）

### 9.1 新增/改动文件

| 文件 | 内容 |
| --- | --- |
| `internal/plugin/launch.go`（新增） | `LaunchMode`、`NormalizeLaunchMode`、`LaunchSpec`、`ResolveLaunchSpec`、`PluginHostCommand`、CUA 白名单、`nodeMajor`、`detectNodeVersion` |
| `internal/plugin/mcp_pool.go`（新增） | `MCPPool`（Register/Acquire/Release/Close/Invalidate/SeedMissing）、`LazyToolAdapter`、`configHash` |
| `internal/plugin/lazy_mcp.go`（新增） | `registerLazyMCP`、`MCPToolCache`（读写 `plugin-mcp-tools.json`）、`varsFor`/`envFor` |
| `internal/plugin/projector.go`（改） | 新增 `LaunchMode`/`LazyStart`/`pool` 字段、`EnableLazyMCP`；spawn 路径改为 `dialStdioServer`；`handshakeAndList`/`startAndHandshake` 抽出 |
| `internal/tools/mcp/client.go`（改） | `SubprocessSpec`+`StartSubprocessClientSpec`（env 继承、cwd、Wait 收尸）、`Close` 宽限终止、`ProcessID`、`NewToolAdapterAs` |
| `internal/agent/runtime.go`（改） | 构造 `MCPPool`、`projectToolsWithSeed`、`ReprojectPlugins` 重建、`Close` 顺序、`SetWorkspace` 重投影 |
| `internal/config/config.go`（改） | `PluginRuntimeConfig`（`lazyStart`/`idleGraceMinutes`/`runtime`）+ `Normalize` |

### 9.2 顺带修掉的真实缺陷

1. **插件工具名发错**：`tools/call` 过去发送的是带命名空间前缀的注册名
   （`documents__get_view`），服务端只认 `get_view`。`ToolAdapter` 现在分离
   `meta.Name`（注册名）与 `serverName`（服务端名）。
2. **cwd 从未生效**：`MCPServerConfig.Cwd` 解析后没有任何代码使用，插件都在宿主目录启动。
3. **子进程变僵尸**：只 `Kill` 不 `Wait`，进程退出后保持 `Z` 态。现由 `StartSubprocessClientSpec`
   统一 `Wait`，`Close` 走「关 stdin → 等自行退出 → 超时强杀 → 等收尸」。
4. **HTTP/SSE 被懒启动误跳过**：远程 MCP 无进程成本，现直接连接并入清单。

### 9.3 实测结果（真实四插件，同一台机器）

| 阶段 | RSS | PSS | 宿主进程数 |
| --- | --- | --- | --- |
| 改造前（wrapper 常驻） | 601 MB | 293 MB | 4 |
| P0 后（system-node 直跑，常驻） | 300 MB | 151 MB | 4 |
| P1 后（懒启动，空闲） | **0** | **0** | **0** |
| P1 后（对话中单插件调用） | ~75 MB | ~53 MB | 1 |

生命周期验证（`TestE2E_LazyMCPLifecycle`，临时用例已删）：

```
P1 cold   tools=0  hosts=0     # 冷启动无缓存
P2 seeded tools=0  hosts=0     # 种子采集后立即关进程
P3 cached tools=47 hosts=0     # 重投影后工具可用，仍零进程
P4 call   hosts=1              # 首次真实调用起 1 个进程
P5 idle   hosts=0              # 空闲回收归零
```

### 9.4 新增回归测试

| 文件 | 覆盖 |
| --- | --- |
| `internal/plugin/launch_test.go` | wrapper 剥离、CUA 强制保留、非 wrapper 命令不动、node 版本门槛、强制模式与回退、cwd/附加参数透传 |
| `internal/plugin/mcp_pool_test.go` | 并发 Acquire 只起一个进程、空闲回收与复用、有引用不回收、configHash 变化失效、重复 Close 幂等、lazy adapter 名字分离 |
| `internal/tools/mcp/subprocess_test.go` | 宿主 env 继承、env+cwd 生效、Close 收尸无僵尸、stdin EOF 快速退出、ProcessID |

### 9.5 尚未实现（下一步）

- **node 兜底 shim**：宿主 PATH 无 node/npx 时自动生成 shim 目录（P2 第 4 项）。
- **官方鉴权**：按 §10 的产品取舍已**明确不做**。

---

## 10. 产品取舍：只保留能脱离 ZCode 运行的插件

### 10.1 决策

不做 ZCode 账号/企业端能力的兼容。凡是离开 ZCode 运行时就没有意义的插件，
不放进默认启用集合；用户手动开启时，诊断里必须说清「为什么不可用」。

理由：为兼容而牺牲原生版的低内存、零外部依赖优势并不划算。用户真正的诉求是
**有完整的 MCP 配置能力 + Claude Code / Codex 技能生态 + 系统 node/npx/python**，
这些都和 ZCode 账号无关。

### 10.2 分类与依据（实测）

| 插件 | 启动形态 | 能否脱离 ZCode | 处置 |
| --- | --- | --- | --- |
| `documents` / `spreadsheets` / `presentations` / `pdf` | `dist/server.mjs` 自包含 bundle | **能**（系统 node 22 实测 47 工具全部列举成功，`get_view` 返回真实业务响应；无外部二进制依赖） | 默认启用 |
| `browser-use` | 无 MCP，6 个 skills | 能 | 默认启用 |
| `skill-creator` / `plugin-creator` | 无 MCP，纯 skills | 能，但只讲 ZCode 口径 | 跳过投影；改用内置 `cofellow-skill-creator` / `cofellow-plugin-creator` |
| `zcode-guide` | 无 MCP，纯 skills | 能，但只讲 `~/.zcode` | 跳过投影；改用内置 `cofellow-guide` |
| `zcode-site` | `zcode.cjs __zcode-plugin-host` + `auth: zcode_official` | **不能**：调用恒返回 `official_auth_unavailable` | 默认关闭 + 诊断 |
| `image-search` | 纯 HTTP 指向 `zcode.z.ai` + `auth: zcode_official` | 不能：同上 | 默认关闭 + 诊断 |
| `computer-use` | wrapper 需恢复 CUA broker 凭据并校验 plugin id | 不能：且纯原生版无 CUA 执行入口 | 默认关闭 + 诊断 |
| `node-repl-host` | `node_repl` 宿主，与 CUA 共用 broker | 不能 | 默认关闭 + 诊断 |

实现位置：`internal/plugin/effective.go` 的 `DefaultEnabledOfficialPlugins`
与 `zcodeCoupledPluginNames`（只用于诊断文案）。

### 10.3 保留的核心能力（这才是原生版的优势）

| 能力 | 实现 |
| --- | --- |
| 通用 MCP 配置 | `~/.cofellow/config.json` 的 `mcpServers`；插件目录的 `.mcp.json` / `mcp.json` |
| 运行时 | 系统 `node` / `npx` / `python3` / `uvx` / `bun`（`DetectSystemEnvironment`） |
| Claude Code / Codex 生态 | `internal/plugin/importer.go` 扫描 `~/.claude/plugins`、`~/.codex/plugins` 及工作区内同名目录 |
| 技能生态 | `.agents/skills`、`~/.cofellow/skills`、插件自带 skills |

### 10.4 后续可研究：原生实现

Office 四件套目前依赖插件自带的 `dist/server.mjs`（Node bundle）。如果之后想彻底摆脱 Node：

1. **DOCX/XLSX/PPTX 解析**：Go 生态已有 `archive/zip` + OOXML 直接解析（读正文、表格、图片），
   足以覆盖 `read_document` / `search_document`。
2. **创建/编辑**：OOXML 是可写格式，但样式继承、修订与图表重建的复杂度远高于读；
   这是「原生实现」的主要成本，需要单独评估。
3. **预览面板**：`show_in_viewer` 依赖前端渲染，纯 Go 自绘端需要另建 viewer，
   与「只读文件内容」是两条独立路线。

结论：优先保持 plugins 路径（已有完整能力）；原生实现只在「完全去掉 Node 依赖」
成为硬要求时启动，且应只做读取与文本提取。

### 10.5 面板绑定 MCP 的处置（2026-11-30）

清单 `ui.surfaces[].server` 指向的 MCP 在 CoFellow 中**跳过投影**，配套的
`*-viewer` 技能也不注册，只保留制作类技能（pdf/docx/pptx/xlsx）。

原因：这类 server 只服务侧栏面板，而 CoFellow 没有面板宿主；它们的 `command`
通常是 ZCode 桌面端二进制（`/opt/ZCode/zcode … __zcode-plugin-host`），保留就会把
「没装 ZCode 就用不了」变成隐性运行依赖。实测制作类技能不调用这些 MCP：它们用
技能目录内的 Python 脚本 + 系统 LibreOffice，`zcode-python` / `zcode-soffice`
只是可选入口，缺失时自动回落 `python3` / `soffice`。

诊断给 `info`（不是失败）：说明跳过几个面板 MCP、制作类技能不受影响。未来若做
原生 viewer，按 surface 的 `server` 字段与 `resourceUri` 反向接回即可。

### 10.6 已知的 ZCode 前端语法残留

Office 插件的 `SKILL.md` 里含 `::zcode-file-citation{path=...}` 这类内联指令
（ZCode 前端用来渲染文件卡片）。原生 markdown renderer 会把它当字面文本显示，
功能不受影响但观感粗糙。处理方向：渲染层识别并剥离该指令，
只保留 `path` 对应的文件名作为普通引用。

---

## 11. 插件中心 UI：图标与能力清单

### 11.1 图标

目录条目只提供 CDN 的 png 地址，而 mygo 的 `ui.Image` 只能吃本地 `Bitmap`/`SVG`。
实现（`internal/ui/plugin_icon.go`）：

1. 渲染帧内只查内存缓存与磁盘缓存（`<AppHome>/plugin-icons/<sha256(url)>.png`），
   **不做同步网络请求**；
2. 未命中则后台下载（并发上限 4），成功后写磁盘 + 内存，并 `Dispatcher` 触发一次重绘；
3. 失败记 `pluginIconMiss[key] = now()`，**冷却 10 分钟后允许重试**（不只永久失败，
   否则一次断网会让本次会话的图标永远缺失）；
4. 内存缓存上限 120 个（约 8MB），超限淘汰最早装入的，再需要时从磁盘重新解码；
5. 没有图标 URL / 还没下载完时，用**首字母**兜底（`initialOf`）而不是统一语义图标——
   几十个条目都画同一个 Puzzle 无法辨认。

### 11.2 能力清单

详情页此前只列技能目录名（`skills/docx`），用户看不出插件能干什么。现在：

| 行类型 | 内容 |
| --- | --- |
| 技能 | `SKILL.md` frontmatter 的 `name` + `description`（`renderSkillCapabilityRow`），技能目录是集合时逐个列出 |
| MCP 服务 | 名称 + 启动命令或 URL |
| 斜杠命令 | `manifest.Commands` |
| 界面组件 | 声明 `ui.surfaces` 时提示「当前无面板宿主 · 面板 MCP 与 *-viewer 技能已跳过」 |

技能清单不缓存：文件很小且只在详情页读取，用户改完 `SKILL.md` 刷新就能看到。

### 11.3 验收（真实渲染树）

| 用例 | 断言 |
| --- | --- |
| `TestPluginListRendersNameAndDescription` | 列表渲染出插件名与目录描述 |
| `TestPluginDetailListsSkillDescriptions` | 详情页含「能力清单」、技能名与 `SKILL.md` 描述 |
| `TestPluginIconFallsBackToInitial` | 无效 URL 返回 nil 且首字母兜底生效 |
| `TestPluginIconKeyStable` / `TestIconURLOf` / `TestPluginIconDirUnderAppHome` | 缓存键稳定、URL 优先级、缓存目录在应用数据目录下 |
| `TestDefaultEnabledExcludesZCodeCoupled` | 默认启用集合排除强耦合插件、保留纯本地插件 |
| `TestSkillCollectionParsesDescriptions` | 技能集合能解析出 name/description |

---

## 12. 关键符号速查

行号会随改动漂移，按**符号名**检索。

| 文件 | 符号 | 作用 |
| --- | --- | --- |
| `internal/plugin/launch.go` | `ResolveLaunchSpec` / `LaunchSpec` | 启动命令归一化（wrapper 剥离 + 运行时选择） |
| `internal/plugin/launch.go` | `PluginHostCommand` / `cuaPluginIDs` | wrapper 识别与 CUA 白名单 |
| `internal/plugin/mcp_pool.go` | `MCPPool.Acquire` / `Release` / `SeedMissing` / `Reset` | 子进程生命周期唯一所有者 |
| `internal/plugin/mcp_pool.go` | `LazyToolAdapter` / `configHash` | 元数据先注册、进程后启动 |
| `internal/plugin/lazy_mcp.go` | `registerLazyMCP` / `MCPToolCache` / `varsFor` / `envFor` | 懒启动登记与工具缓存 |
| `internal/plugin/projector.go` | `ProjectAll` / `projectMCPLocked` / `dialStdioServer` | 投影入口与 stdio 启动（含回退） |
| `internal/plugin/projector.go` | `EnableLazyMCP` / `LaunchMode` / `LazyStart` | 懒启动开关 |
| `internal/plugin/projector.go` | `mcpHandshakeTimeout` | 8s 握手/采集预算 |
| `internal/plugin/projector.go` | `DetectSystemEnvironment` / `EnvCapabilities.NodeVersion` | 运行时探测（含 node 版本） |
| `internal/tools/mcp/client.go` | `StartSubprocessClientSpec` / `SubprocessSpec` | 进程启动（env 继承、cwd、Wait 收尸） |
| `internal/tools/mcp/client.go` | `Close` / `closeGrace` / `ProcessID` | 宽限终止与收尸 |
| `internal/tools/mcp/client.go` | `NewToolAdapterAs` / `serverName` | 注册名与服务端工具名分离 |
| `internal/agent/runtime.go` | `NewRuntime` 的 `pluginPool` / `projectToolsWithSeed` | 池构造与冷启动种子 |
| `internal/agent/runtime.go` | `ReprojectPlugins` / `SetWorkspace` / `Close` | 重投影、换工作区、退出回收顺序 |
| `internal/config/config.go` | `PluginRuntimeConfig` | `lazyStart` / `idleGraceMinutes` / `runtime` |
| `internal/plugin/effective.go` | `DefaultEnabledOfficialPlugins` | 内置插件默认启用集合 |
| `internal/plugin/types.go` | `MCPServerConfig` | 插件 MCP 声明（P2 待加 `Auth`） |
| `main.go` | `NewRuntime` / `OnPluginsChanged` | 应用接线 |
