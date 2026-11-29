# ZCode-Go 插件市场与外部生态（Claude Code / Codex）兼容架构方案

> 目标：在纯 Go 语言（`CGO_ENABLED=0`、MyGo 原生自绘 GUI）单机架构下，设计并落地一套轻量、稳定、低侵入的插件管理体系，高保真兼容 Claude Code 与 ChatGPT (Codex) 插件生态。
> 状态：Phase 1（存储/清单）、Phase 2（安装/投影）、Phase 3（市场 UI）已落地；本轮补齐 UserConfig 表单、运行诊断上屏、版本更新检测与 HTTP/SSE MCP 传输 ｜ 模块归属：`apps/zcode-go` ｜ 分支：`feat/mygo-agent-core`

---

## 1. 背景与核心诉求

原版 ZCode（基于 Electron + Node.js + React）具有庞大的插件生态系统，支持：
1. **ZCode 官方市场**（`zcode-plugins-official`）：内置插件分片 + CDN 动态分片合并；
2. **Claude Code 官方市场兼容**（`claude-plugins-official`）：接入 Anthropic 官方 GitHub 仓库；
3. **本地多 Agent 插件一键导入**：兼容并自动扫描本地 Claude Code（`~/.claude/plugins`）、ChatGPT / Codex CLI（`~/.codex/plugins`）、OpenCode、Continue、Goose 等插件目录。

在 Go 重构版（`zcode-go`）中，我们的核心定位是**脱离重型 Electron，基于纯 Go 构建 15MB 极简单机桌面端**。用户指出：“*我们原生比较麻烦*”。本方案专门剖析 Go 原生环境下的制约与难点，并提出务实高效的纯 Go 落地方案。

---

## 2. Go 原生单机版实现插件市场的难点与现实制约

为什么 Go 原生桌面端做插件生态比 Electron/Node 显著复杂？核心原因有四点：

| 维度 | Electron / Node 原版能力 | Go 原生单机版（zcode-go）现实制约 |
| :--- | :--- | :--- |
| **1. UI Surfaces 呈现** | 插件可包含嵌入式 HTML / React 界面，Electron 提供现成的 DOM、Webview 与 iframe 隔离沙箱。 | **无浏览器内核与 DOM 树**。MyGo 采用 GPU 纯自绘引擎，在 `CGO_ENABLED=0` 下无法动态渲染外部 HTML/JS，不能支持任意外部 UI。 |
| **2. 脚本运行时 (JS/Py)** | 宿主自带 V8 引擎，可直接动态 `eval` 或通过 vm 沙箱运行插件生命周期 Hooks（如 `PreTurn` / `PostTurn` JS 脚本）。 | **无内置 JS 引擎**。Go 二进制是静态编译的，无法原生执行插件自带的 JS/TS 代码，除非依赖宿主已安装的 Node/Python 子进程。 |
| **3. 组件库与布局适配** | 拥有完整的 Tailwind + React 现成生态，有高度完善的弹窗、网格、虚拟列表。 | MyGo 组件库（`lobe-mygo`）目前仅提供基础原语，复杂网格、图片异步加载、动态 Form 渲染必须由纯 Go 手动拼装状态机。 |
| **4. 网络与归档解压** | 依赖 Node 庞大的 npm/git 生态，但跨平台子进程容易出现代理丢失或卡死。 | 需纯 Go 处理 HTTP(S) 代理、GitHub API 速率限制、Zip/Tar.gz 流式解包与原子落盘。不过这在 Go 标准库反而有原生性能优势。 |

---

## 3. 架构设计与裁剪原则：聚焦“Headless Core”

针对上述难点，Go 原生版必须采取**“务实裁剪，能力降级，核心兼容”**的策略，确立 **Headless Core（无界面核心能力）优先** 原则：

```mermaid
flowchart TD
    subgraph PluginMarketplaceSources [多源插件获取]
        ZCodeCDN[ZCode 官方 CDN]
        ClaudeMarketplace[Claude 官方 GitHub]
        CodexLocal[本地扫描 Codex / Claude 目录]
    end

    PluginMarketplaceSources --> Installer[纯 Go 安装与解包器]
    Installer --> LocalStorage[~/.cofellow/plugins/ 目录规范]

    subgraph NativeCapabilities [Go 原生核心能力投影]
        LocalStorage --> SkillsProjection[1. Skills: 自动发现注册至 skills.Registry]
        LocalStorage --> CommandsProjection[2. Commands: 注册至斜杠指令集]
        LocalStorage --> MCPProjection[3. MCP Tools: stdio 子进程发现转为 Tool 接口]
        LocalStorage --> ConfigProjection[4. UserConfig: Lobe Form 渲染并注入进程 Env]
    end

    subgraph DegradedSurfaces [优雅降级与裁剪]
        LocalStorage --> UIDegradation[UI Surfaces: 标记为仅桌面 Web 支持，跳过加载]
        LocalStorage --> HookDegradation[JS Hooks: 仅做诊断展示 Diagnostic-only，不静默执行]
    end
```

### 3.1 明确支持的 4 大核心能力
1. **Skills 完整兼容**：扫描插件包下的 `skills/*/SKILL.md`，完整注册至内核 `skills.Registry`，Prompt 轮次无缝调用。
2. **Commands 完整兼容**：扫描 `commands/*.md` 或 `commands.json`，映射为 `/command-name` 快捷提示词。
3. **MCP Servers 完整支持**：读取 `.mcp.json` 或 manifest 的 `mcpServers` 定义，按 `type` 路由到 stdio 子进程（`npx`, `python`, 可执行二进制）或 HTTP/SSE 远端传输，动态转接为 `tools.Tool` 注入 Agent DAG 并发调度器。
4. **UserConfig 动态表单配置**：解析 manifest 的 `userConfig` 字段（端口、API Key、配置项），在插件详情页以 MyGo 表单渲染并写入 `installed_plugins.json`；投影 MCP 时同时注入环境变量 `PLUGIN_USER_CONFIG_<KEY>`，并展开命令/参数/环境里的 `${user_config.<key>}` 占位符。

### 3.2 明确裁剪与降级策略
- **UI Surfaces（插件自定义界面）**：**不尝试在纯 Go 内嵌入 Webview**。在插件详情页的组件清单中，展示 `[UI 组件: 仅桌面 Web 端支持]` 灰色提示徽标，不影响该插件的 Skills 与 MCP 工具正常使用。
- **动态 JS Hooks**：V1 阶段仅做静态诊断展示（Diagnostic Only），不盲目执行未受信的外部脚本，保障单机运行的极致安全性与轻量。
- **HTTP/SSE MCP 不再降级**：`type: http`（Streamable HTTP）与 `type: sse`（legacy SSE）由 `internal/tools/mcp` 直接实现，配置错误或握手失败会作为诊断上屏，而不是静默跳过。

---

## 4. 统一领域模型与生态兼容规范

统一抽象 ZCode、Claude Code 和 ChatGPT (Codex) 的数据结构差异，在读取层自动归一化：

### 4.1 Manifest 兼容层优先级
当扫描或解压插件目录时，按以下优先级识别清单文件：
1. `.cofellow-plugin/plugin.json`（CoFellow 原生标准；同一目录有多份时优先）
2. `.zcode-plugin/plugin.json`（ZCode 标准，兼容导入）
3. `.claude-plugin/plugin.json`（Claude Code 标准）
4. `.codex-plugin/plugin.json`（ChatGPT / Codex 标准）
5. 根级 `plugin.json`（通用兜底）

### 4.2 统一结构体定义 (`internal/plugin/types.go`)

```go
package plugin

// Manifest 统一插件清单
type Manifest struct {
    Name        string                 `json:"name"`
    Version     string                 `json:"version"`
    Description string                 `json:"description"`
    Author      string                 `json:"author,omitempty"`
    Homepage    string                 `json:"homepage,omitempty"`
    Skills      any                    `json:"skills,omitempty"`      // string 或 []string
    Commands    any                    `json:"commands,omitempty"`    // string 或 []string
    MCPServers  map[string]MCPServer   `json:"mcpServers,omitempty"`  // 或指向 .mcp.json 路径
    UserConfig  map[string]ConfigItem  `json:"userConfig,omitempty"`
    UISurfaces  []UISurface            `json:"ui,omitempty"`          // 降级只读展示
}

// MarketplaceEntry 市场目录项（包含商店展示与能力元数据）
type MarketplaceEntry struct {
    Name        string   `json:"name"`
    Category    string   `json:"category"`
    Description string   `json:"description"`
    Version     string   `json:"version"`
    Source      Source   `json:"source"`
    Listing     *Listing `json:"listing,omitempty"` // 商店展示元数据（图标、官网、示例提示词等）
}

// InstalledRecord 已安装插件持久化记录
type InstalledRecord struct {
    ID          string            `json:"id"`          // 如 "browser-use@zcode-plugins-official"
    Name        string            `json:"name"`
    Marketplace string            `json:"marketplace"`
    Version     string            `json:"version"`
    InstallPath string            `json:"installPath"` // 本地解包路径
    InstalledAt string            `json:"installedAt"`
    Enabled     bool              `json:"enabled"`
    UserConfig  map[string]string `json:"userConfig,omitempty"`
}
```

### 4.3 本地持久化目录规范 (`~/.cofellow/plugins/`)

遵循既有的 ZCode 存储语义，保持单机版自包含：
```text
~/.cofellow/plugins/
  ├── known_marketplaces.json          # 已登记的市场源列表
  ├── installed_plugins.json           # 已安装插件登记表
  ├── marketplaces/
  │   ├── zcode-plugins-official/      # 官方市场 catalog 快照
  │   │   └── marketplace.json
  │   └── claude-plugins-official/     # Claude 官方市场 catalog 快照
  │       └── marketplace.json
  ├── cache/                           # 插件本体文件解压存储区（只读缓存）
  │   └── {marketplace}/{plugin}/{version}/
  │       ├── .claude-plugin/plugin.json
  │       ├── .mcp.json
  │       ├── skills/
  │       └── commands/
  └── data/                            # 插件持久化数据目录（卸载不清理，purge 显式清除）
      └── {pluginId}/
```

---

## 5. 多渠道插件获取与安装机制

### 5.1 ZCode 官方市场（CDN Zip 源）
- **源地址**：`https://cdn-zcode.z.ai/zcode/official-plugin/marketplace.json`
- **下载与解压**：
  1. 通过 Go `net/http` 拉取 zip 归档（自动继承系统 HTTP_PROXY / HTTPS_PROXY）；
  2. 计算 SHA256 校验哈希，杜绝篡改；
  3. 解压至临时目录 `~/.cofellow/plugins/cache/.tmp-xxxx/`；
  4. 验证 manifest 合法性后，**原子重命名**（`os.Rename`）替换到最终版本目录。

### 5.2 Claude Code 官方市场（GitHub 仓库源）
- **源地址**：`anthropics/claude-plugins-official`
- **特点**：很多插件位于 Git 仓库子目录（`git-subdir`）。
- **纯 Go 兼容方案**：
  - 避免依赖本地环境安装 Git 命令行；
  - 目录获取：使用 GitHub Raw CDN 获取 `https://raw.githubusercontent.com/anthropics/claude-plugins-official/main/.claude-plugin/marketplace.json`；
  - 插件安装：使用 GitHub Codeload Tarball/Zip 下载对应仓库的指定 commit/tag，在纯 Go 中解压并提取对应子目录；
  - **网络隔离与超时预算**：为 Claude 目录刷新设置独立 30s 超时预算（不阻断本地离线插件的管理与使用）。

### 5.3 ChatGPT / Codex / 本地外部 Agent 一键导入
- **扫描源**：
  - Claude Code：`~/.claude/plugins/` 及 `<workspace>/.claude/plugins/`
  - ChatGPT / Codex：`~/.codex/plugins/` 及 `<workspace>/.codex/plugins/`
- **导入模式**：
  - **软链导入（Symlink）**（推荐）：`os.Symlink` 指向原目录，外部更新时自动跟随；
  - **复制导入（Copy）**：纯 Go 递归复制目录内容，与外部环境完全解耦。

---

## 6. 原生自绘 GUI 设计与交互流（MyGo 纯自绘）

参考 `apps/zcode-go/docs/ui-reference/09-automations-plugin-store.md` 原型规范，设计三层主视图：

```
主视图容器 (896px 居中限宽，无 WorkspaceHeader，48px 面包屑导航)
 ├── 顶栏动作：[插件市场] 标题 + 刷新 (⟳) + 外部导入 (📥) + 市场源配置 + 插件管理按钮
 ├── 分段切换：(公开) | (社区) | (个人)            [搜索插件…… 🔍]
 └── 内容展示：
      ├── 模式 1: 商店列表 (StoreListView)
      │    ├── Featured 精选卡片大区
      │    └── 分类双列卡片流（开发工具 / 自动化 / 办公协同 等）
      │         └── 卡片：40px 圆角图标 + 名称 + 分类徽标 + 单行描述 + [安装/启用/更新]
      ├── 模式 2: 插件详情 (StoreDetailView)
      │    ├── 顶部大图标 64px + 插件名称 + 版本 + 作者 + 官网链接
      │    ├── 动作按钮：[安装] / [卸载] / [已启用开关] / [配置 UserConfig]
      │    ├── 组件清单明细（展开展示：已包含的 Skills 清单、MCP 服务器、斜杠命令）
      │    └── 示例提示词胶囊（点击可自动新建会话并预填提示词）
      └── 模式 3: 已安装管理 (InstalledManageView)
           └── 已安装插件表格/卡片：启停 Toggle、配置修改、卸载按钮、来源标识。
```

---

## 7. 分阶段落地实施路线图

| 阶段 | 交付核心内容 | 产出物与交付标准 |
| :--- | :--- | :--- |
| **Phase 1: 存储与清单解析内核** | 1. 结构体定义与 JSON-Schema 校验<br>2. 兼容 ZCode / Claude / Codex 格式的 Manifest 解析器<br>3. `known_marketplaces` 与 `installed_plugins` 读写管理 | `internal/plugin/manifest.go`<br>`internal/plugin/store.go`<br>全部单元测试通过 |
| **Phase 2: 纯 Go 下载解包与能力挂载** | 1. 纯 Go HTTP Zip/Tar 下载与原子目录落盘<br>2. 已安装插件的 Skills 投影至 `skills.Registry`<br>3. MCP Servers 配置挂载至 `tools/mcp/client.go`<br>4. 本地 Claude/Codex 插件目录扫描与软链导入 | `internal/plugin/downloader.go`<br>`internal/plugin/projector.go`<br>`internal/plugin/importer.go`<br>端到端安装与工具调用跑通 |
| **Phase 3: MyGo 原生 GUI 界面实现** | 1. 插件商店骨架与 896px 居中容器<br>2. 商店双列卡片网格与搜索/分段切换<br>3. 插件详情页与组件清单展示<br>4. 安装/启用/卸载/配置弹窗交互 | `internal/ui/plugin_store.go`<br>`internal/ui/plugin_detail.go`<br>视觉快照与无头测试通过 |

---

## 8. 总结与建议

在纯 Go 原生桌面端下，**不需要强行模拟 Electron 的 Webview 或嵌入复杂 JS 引擎**。
通过**“降级 UI Surfaces、静态化 Hooks、完整支持 Skills/Commands/MCP Stdio”**的方式，我们不仅能以极小的成本获得 Claude Code 和 ChatGPT (Codex) 的全部生产力插件，还能保持应用 15MB 的纯净轻量，无任何 CGO 与外部重型依赖。

---

## 9. 插件市场来源：没有 ZCode 时从哪里拿数据

### 9.1 三方公开源（实测可用）

| 源 | 地址 | 规模 | 说明 |
| --- | --- | --- | --- |
| ZCode 官方市场 | `https://cdn-zcode.z.ai/zcode/official-plugin/marketplace.json` | 55 个在线条目 | 官方 CDN 目录，条目 `source` 为 `url+zip`（带 sha256）或 `filesystem`（内置，带 `cachePath`） |
| Claude Code 官方市场 | `https://raw.githubusercontent.com/anthropics/claude-plugins-official/main/.claude-plugin/marketplace.json` | 317 个条目 | Anthropic 公开仓库，无需鉴权 |
| 本机 ZCode 存储 | `~/.zcode/cli/plugins/marketplaces/*/marketplace.json` | 按机器而异 | 用户已装 ZCode 时直接复用，含个人添加的市场 |

### 9.2 解析优先级

1. `COFELLOW_PLUGIN_DIR` 显式指定；
2. 已存在的 `~/.zcode/cli/plugins`（有 `marketplaces/` 目录即视为可用）；
3. 回退到 `~/.cofellow/plugins`，此时本地没有快照，走第 4 步拉取。

拉取只写 `<root>/marketplaces/<id>/marketplace.json` 快照，**不覆盖已安装插件**；
网络失败保留旧快照并给出诊断（`RefreshCatalogFailureKeepsSnapshot` 有回归测试）。

### 9.3 安装来源矩阵

| 目录里的 `source` 形态 | 占比（Claude 目录） | 安装方式 |
| --- | --- | --- |
| `url` + `type: zip` | 163 | 下载 zip → SHA256 校验 → 解压 → 原子激活 |
| `git-subdir`（`url` + `path` + `ref`/`sha`） | 98 | 抓 `codeload.github.com/<repo>/tar.gz/<ref>`，解出子目录 |
| 相对路径（`"./plugins/xxx"`） | 55 | 相对市场仓库根，同 `git-subdir` 处理 |
| `filesystem` + `cachePath` | 内置插件 | 直接采用本地目录，不复制不下载 |
| `http` / `sse` MCP | — | 纯 Go 实现：`http` 走 Streamable HTTP（POST JSON-RPC，兼容 `Mcp-Session-Id` 与 SSE 响应流），`sse` 走 legacy SSE（GET 事件流 + endpoint 消息通道） |

安装全程不依赖本机 `git`（原版用 clone + sparse checkout，这里用归档解压等价实现）。

### 9.4 启用态存储

真实 `installed_plugins.json` **不写** `enabled` 字段，启用态在 `<root>/config.json` 的
`plugins.enabledPlugins`。停用必须显式写 `false`（删 key 会被默认启用列表重新拉起）。

内置插件（目录条目带 `cachePath`）不写进 `installed_plugins.json`，靠
`Store.EffectivePlugins()` 统一对外提供「可用插件集合」，UI 与运行时投影共用这一个事实来源。

### 9.5 空态与失败处理

- 无本地快照：进入插件市场时自动后台拉取两个公开源，空态卡片同时提供「拉取市场目录」按钮；
- 拉取失败：提示错误原因，保留旧快照，不伪造条目；
- 插件启动失败：给可执行诊断（缺执行位提示 `chmod +x <path>`、缺 Node/Python 提示安装运行时）。

### 9.6 默认启用策略（2026-11-24）

内置插件的默认启用集合只保留**通用、无需 ZCode 账号或 ZCode 前端协议的本地能力**：

| 插件 | 默认 | 理由 |
| --- | --- | --- |
| `documents` / `pdf` / `presentations` / `spreadsheets` | 开启 | 通用 Office/文档 MCP，可脱离 ZCode 运行 |
| `browser-use` | 关闭 | 技能依赖 `agent.browsers`，Go 版当前没有对应浏览器自动化后端 |
| `skill-creator` | 关闭 | 原版只讲 `~/.zcode/skills`；已由内置插件 `cofellow-skill-creator` 取代并跳过投影 |
| `plugin-creator` | 关闭 | 原版只生成 ZCode 品牌与 `.zcode-plugin` 清单；已由内置 `cofellow-plugin-creator` 取代 |
| `android-emulator` | 关闭 | 依赖 ZCode 桌面端的模拟器宿主，本机无 emulator 时流程不可用 |
| `zcode-guide` | 关闭 | 只讲解 ZCode 的命令、Hooks、MCP、插件与技能配置 |
| `image-search` / `zcode-site` / `computer-use` / `node-repl-host` | 关闭 | 依赖 ZCode 账号、云端服务或 CUA broker |

规则：

1. 默认值只影响“没有显式启用记录”的内置插件；用户在
   `config.json.plugins.enabledPlugins` 的显式 `true/false` 始终优先。
2. 默认关闭不等于从市场删除；用户仍可在插件详情页主动启用，并看到对应诊断。
3. 新增默认可信插件前，必须证明它不依赖 ZCode 账号、Electron 前端、CUA broker
   或 Go 版不存在的宿主工具。

验收：`internal/ui/plugin_icon_test.go::TestDefaultEnabledExcludesZCodeSpecificPlugins`
同时断言 Office 四件套默认开启、其余八个 ZCode/宿主强耦合插件仍关闭。

---

## 10. 运行时增强：配置、诊断、更新与远端 MCP

本节记录本轮补齐的四项能力。四项都遵守「单一事实来源」：安装/启用/配置状态只由
`plugin.Store` 持有，UI 只发命令，运行时投影只读。

### 10.1 UserConfig 表单（`internal/ui/plugin_store_view.go`）

```text
详情页「配置」→ PluginStoreState.UserConfigDraft（内存草稿，唯一编辑态）
                       │ 保存
                       ▼
        Store.SetPluginUserConfig(id, map[string]string)
                       │ 落盘 installed_plugins.json（0600 由 store 保证）
                       ▼
        refreshInstalledIndex() → OnPluginsChanged → Runtime.ReprojectPlugins
```

- 字段来源：manifest `userConfig`，支持 `string` / `number` / `boolean`；`sensitive: true` 使用密码框。
- 默认值：草稿优先取已保存值，其次取 `default`，最后为空。
- 内置插件首次保存时会补一条安装记录再写入配置（与停用内置插件同一路径），避免配置丢失。
- 必填项为空时不保存，提示具体字段名；保存成功后触发重投影，让依赖新配置的 MCP 立即生效。

### 10.2 运行诊断上屏

- 唯一来源：`plugin.Projector.Diagnostics()`；`Runtime.PluginDiagnostics()` 在运行时锁内读取当前投影器，避免重投影并发替换指针。
- 详情页按 `PluginID == "<name>@<marketplace>"` 过滤；插件管理页展示全量诊断。
- 严重级别：`error` 红色、`warning` 橙色、`info` 次要色；覆盖清单解析失败、MCP 启动/握手/列工具失败、缺 Node/Python、UI 面板降级、必填配置缺失、HTTP/SSE 连接失败。

### 10.3 版本更新检测

- 新增 `plugin.CompareVersions(a, b)`：按数字段比较，预发布后缀按字符串兜底；无法解析时视为相等，不误报更新。
- 列表行、详情页、管理页三处使用同一判断：`CompareVersions(目录版本, 已装版本) > 0`。
- 更新复用 `InstallFromCatalog` 同一条安装路径（下载到版本目录 + 原子激活 + 保存记录），不新增并行写入口。
- 只对「目录版本明确更高」的插件显示更新；内置插件（`cachePath`）和版本为空/相等时不显示。

### 10.4 HTTP / SSE MCP 传输（`internal/tools/mcp/client.go`）

```text
manifest.mcpServers[name]
  ├─ command 非空            → stdio 子进程（原有路径）
  ├─ url + type http（默认）  → Streamable HTTP
  └─ url + type sse          → legacy SSE
```

- **Streamable HTTP**：POST JSON-RPC，请求头 `Accept: application/json, text/event-stream`；响应既可能是 JSON，也可能是 SSE 流（按请求 id 匹配）；保存响应头 `Mcp-Session-Id` 并在后续请求回传；通知类请求接受 202。
- **legacy SSE**：先 GET 建立事件流，读取 `event: endpoint` 得到消息 POST 地址（相对地址按 base URL 解析），响应通过 `event: message` 回传并按 JSON-RPC id 匹配；`Close` 取消连接。
- 变量展开：URL 与 stdio 的 command/args/env 使用同一套 `${...}` 展开，并在展开前替换 `${user_config.<key>}`。

### 10.5 事件顺序与失败边界

```text
打开详情/管理页
  → UI 读取 Store.EffectivePlugins（安装/启用/配置的唯一事实）
  → 渲染时读取 Runtime.PluginDiagnostics（只读快照）

保存配置 / 安装 / 启停 / 卸载
  → Store 写盘
  → refreshInstalledIndex()
  → OnPluginsChanged（异步）
  → ReprojectPlugins：关闭旧 MCP → 重建 skills → 重新投影 MCP → 发布新投影器
```

- 重投影期间 UI 仍读取旧投影器的诊断快照，不会读到半成品；投影器指针在运行时锁内替换。
- 网络失败保留已安装记录与旧目录快照，不清空用户数据；诊断信息作为可见失败原因，不伪造成功。
