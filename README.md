# CoFellow

基于纯 Go（`CGO_ENABLED=0`）构建的跨端 AI Coding Partner。桌面端采用 MyGo 原生自绘 UI 与 Lobe UI 组件体系，同时提供 Web 端、终端 CLI、无头远程宿主机与移动远控中继网关。

![CoFellow 桌面端与移动端界面展示](assets/cofellow-showcase.jpg)

*界面内容为虚拟演示数据。*

> **学习项目**：CoFellow 是个人学习性质的开源项目，目的是从零理解一个 AI Coding Agent
> 到底怎么跑起来。它的能力形态与大量设计决策参考了 [ZCode](https://z.ai)、
> [Cindy](https://github.com/makecindy/cindy)、
> [Cherry Studio](https://github.com/CherryHQ/cherry-studio) 等成熟产品，代码是用 Go
> 独立重写的，与这些项目的官方团队没有任何隶属关系，详见[关于本项目](#关于本项目)。

---

## 核心特性

- **纯 Go 零 CGO 原生架构**
  - 全仓库严格遵循 `CGO_ENABLED=0`，使用纯 Go SQLite（`modernc.org/sqlite`）与无 C 依赖系统调用。
  - 桌面端基于 `github.com/egoist/mygo` 与 `github.com/lobehub/lobe-mygo` 自绘渲染，内置流畅文本流式输出、代码块 Diff 审查与内置终端。
- **多端统一内核**
  - 桌面端（`./cmd/app`）、Web 端（`./cmd/web`）、终端交互端（`./cmd/cli`）与无头远控端（`./cmd/remote`）共享同一套 `agent.Runtime` 与会话状态机。
- **Agent 编排与工具安全**
  - 支持 `TurnMachine` 状态机、DAG 工具调度（只读并发、写入串行）、子代理并发执行与上下文分级压缩。
  - 基于 `mvdan.cc/sh/v3/syntax` 对 Shell 命令进行 AST 级安全审计，配合权限档位（`yolo` / `guarded` / `build` / `edit`）与独立计划模式（Plan Mode）。
  - 后台子智能体与后台 Bash 任务不会随父轮结束被取消，完成后自动唤醒空闲会话。
- **多模型与多模态**
  - OpenAI / Responses / Anthropic 三种协议方言，支持思考档位、模型级自定义 Headers/Body、服务端内置工具（联网搜索）与正文引用角标。
  - 支持模型直出图片（含独立 `/images/generations` 端点）、附件缩略图与视口级预览、语音输入（麦克风采集转文本）。
- **知识库**
  - 纯 Go 实现的资料库：FTS5 全文检索 + 向量嵌入混合排序、可选 rerank 与相关性阈值，支持 PDF / DOCX / Markdown 导入、异步导入任务与崩溃恢复。
- **伙伴（Buddy）**
  - 独立于普通会话的主助手：Profile、Home、canonical 会话与受控跨会话工具，三端（桌面 / Web / 手机）都有入口与来源标记。
- **自动化任务与生命周期钩子（Hooks）**
  - **自动化**：支持定时任务（每 N 周期 / Cron 表达式 / 延迟一次）与闲时任务（低峰队列自动消费），带执行记录与系统桌面通知。
  - **Hooks**：支持 `PreToolUse`、`PostToolUse`、`PostToolUseFailure`、`SessionStart`、`UserPromptSubmit`、`Stop` 全生命周期外部脚本拦截、放行与上下文注入。
- **移动远程控制**
  - 内置无状态中继网关（`./cmd/gateway`）与加密隧道客户端，支持通过配对二维码在移动端远程控制本地桌面或无头服务器上的 CoFellow。
  - 手机端为 React Native 原生实现（`mobile/`），含离线缓存、断线对账、审批卡与计划审批、Diff / 文件预览与系统通知。
- **长期记忆与生态扩展**
  - 两阶段记忆召回、后台异步提取与闲时整理，兼容 `~/.zcode/cli/memories/` 格式与原生 ZCode 数据导入。
  - 支持 MCP 扩展（`stdio` / `http` / `sse`）、Skills 技能、插件市场与自定义插件。

### 界面预览

<table>
  <tr>
    <td width="50%" valign="top">
      <img src="assets/features/chat.jpg" alt="对话、工具调用与 Diff 审查" width="100%">
      <br>
      <sub>对话、工具调用与 Diff 审查</sub>
    </td>
    <td width="50%" valign="top">
      <img src="assets/features/knowledge.jpg" alt="知识库多资料库与全文检索" width="100%">
      <br>
      <sub>知识库：多资料库与全文检索</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="assets/features/automation.jpg" alt="定时任务与闲时任务队列" width="100%">
      <br>
      <sub>自动化：定时任务与闲时任务队列</sub>
    </td>
    <td width="50%" valign="top">
      <img src="assets/features/plugins.jpg" alt="插件市场、Skills 与 MCP" width="100%">
      <br>
      <sub>插件市场：Skills、MCP 与插件管理</sub>
    </td>
  </tr>
</table>

*截图内容为虚构数据；每张图沿对角线分别使用 Catppuccin Mocha / Latte 渲染。
界面还内置 Lobe 与 Catppuccin Macchiato / Frappé，并支持自定义主题。*

---

## 参与贡献

第一次接手这个仓库，不建议直接读 `internal/ui`（10 万行）。建议顺序：

- **先跑通**：`make build`，再按 [docs/README.md](docs/README.md) 的索引挑领域文档读。
- **代码放哪 / 怎么写**：目录分层见 [AGENTS.md](AGENTS.md) §4，门禁命令见 §3。
- **Agent 内核**：从 `docs/kernel/runtime-flow-spec.md` 与状态机规范读起。

提交前至少跑：`CGO_ENABLED=0 go build ./...`、`go test ./test/arch/`，
以及你改动包的单元测试。分层规则见 `test/arch/arch_test.go`。

---

## 环境要求

- **Go**：`1.27.3` 及以上（参见 [`go.mod`](./go.mod)）
- **MyGo CLI**：构建或开发桌面端（`./cmd/app`）需要 `mygo` 命令。
  `go.mod` 已通过 `tool` 指令声明依赖，直接 `go tool mygo --help` 即可；`make app` 已按这种方式调用，无需全局安装。
- **Bun**（可选）：仅在构建 [`web/`](./web) React 前端或 [`mobile/`](./mobile)
  React Native 手机端时需要。两端都用 `bun.lock`（`bun install` / `bun run build`）。
- **Node.js**：仅在运行 `scripts/check-doc-links.mjs` 等纯 Node 工具时需要（`bun` 也能直接跑）。
- **nfpm**（可选）：仅在使用 `make gateway-pkg` 打包网关 `.deb` / `.rpm` 时需要

---

## 快速开始

项目根目录已提供 [`Makefile`](./Makefile) 统一管理构建与测试目标。

### 1. 构建与运行桌面端

[`mygo.json`](./mygo.json) 已将桌面主包指向 `./cmd/app`：

```bash
# 构建桌面端（输出至 build/）
make app

# 构建时自定义内嵌远控网关地址与版本号
make app GATEWAY_URL=wss://your-domain.com/agent VERSION=0.2.0

# 启动桌面端开发模式
make dev
```

网关地址默认留空：不自建远控时界面显示「未配置」，手机远控不可用，
其余功能不受影响。需要长期保留自己的部署参数，可以复制
[`.env.example`](./.env.example) 为 `.env.local`（已 gitignore），
`make` 与打包脚本都会读取它。

构建期注入的只是**初值**：首次开启手机远控时它被写进
`~/.cofellow/remote.json`，之后可直接在「设置 → 远程设备 → 网关地址」
里修改并立即生效（无需重新构建）。只需填域名，会自动补成
`wss://域名/agent`；留空表示只起本机服务、不连网关。
改过之后那一行会出现「恢复默认」，点它即可回到构建时注入的地址。

### 2. 运行 Web 端或 CLI 端

```bash
# 构建所有单端二进制到 dist/
make web
make cli

# 或直接运行 Web 端（默认监听 127.0.0.1:5735 并自动打开浏览器）
go run ./cmd/web -workspace /path/to/repo

# 直接运行终端 CLI
go run ./cmd/cli
```

`cofellow-web` 常用参数与环境变量：
- `-host`（默认 `127.0.0.1`）、`-port`（默认 `5735`，可用环境变量 `COFELLOW_PORT` 或 `PORT` 覆盖）
- `-workspace`（默认 `.`）、`-static-dir`（外部前端目录，为空时使用内嵌资源）、`-open`（是否自动打开浏览器）

### 3. 在编辑器里用 CoFellow（ACP）

CoFellow 实现了 [Agent Client Protocol](https://agentclientprotocol.com) v1，
可以被 Zed、JetBrains 等支持 ACP 的编辑器直接驱动。入口是**子命令**，
不需要额外二进制：

```bash
make cli                          # → dist/cofellow-cli
./dist/cofellow-cli acp --login   # 首次：在终端里选供应商、填 API Key、选模型
```

在 `~/.config/zed/settings.json` 里登记：

```json
{
  "agent_servers": {
    "CoFellow": {
      "command": "/绝对路径/dist/cofellow-cli",
      "args": ["acp"]
    }
  }
}
```

装了桌面端的话也可以直接用桌面二进制，不必再装 CLI：

```json
{ "command": "/opt/cofellow/cofellow", "args": ["acp"] }
```

Zed 会把项目根目录作为子进程的 cwd 启动，所以不需要 `--cwd`；
需要固定工作目录时加 `"args": ["acp", "--cwd", "/path/to/project"]`。

能做什么：对话与流式输出、工具卡与 diff、审批（允许一次/本会话始终允许/拒绝）、
取消、`/` 斜杠命令、子代理进度与正文、上下文压缩提示、会话恢复、会话级 MCP。
完整说明（能力矩阵、登录流程、排错、已知限制）见
[docs/kernel/acp-adapter-spec.md](./docs/kernel/acp-adapter-spec.md)。

### 4. 移动远程控制与中继网关部署

```bash
# 构建无头远程宿主机（无 GUI 服务器使用，输出 dist/cofellow-remote）
make remote

# 构建中继网关（输出 dist/cofellow-gateway）
make gateway

# 打包网关 deb / rpm 安装包
make gateway-pkg GATEWAY_URL=wss://your-domain.com/agent VERSION=0.2.0
```

运行示例：

```bash
# 服务端启动网关（默认监听 127.0.0.1:5745，可用 COFELLOW_GATEWAY_ADDR 覆盖；建议前置 Nginx 终止 TLS）
./dist/cofellow-gateway -addr 127.0.0.1:5745

# 无头宿主机启动远控端（桌面端则自带远控开关，二者共用 ~/.cofellow 时请勿同时运行）
./dist/cofellow-remote -workspace /path/to/repo -gateway wss://your-domain.com/agent
```

### 5. 重新构建 Web 前端静态资源（可选）

如果修改了 [`web/`](./web) 下的 React + TypeScript 代码，需先打包前端再重新构建 Go 二进制：

```bash
cd web
bun install
bun run build
```

---

## 配置与数据目录

- **用户配置与会话数据**：默认位于 `~/.cofellow/`（支持通过环境变量 `COFELLOW_HOME` 重定向），支持配置变更热加载。
- **长期记忆存储**：位于 `~/.zcode/cli/memories/projects/<project-hash>/memory/`，与原版 ZCode 记忆规范保持兼容。

---

## 目录结构

```text
.
├── cmd/
│   ├── app/            # 桌面端入口（MyGo 原生 UI + 托盘 + 通知 + 防休眠 + 远控）
│   ├── cli/            # 终端交互式 CLI 入口
│   ├── gateway/        # 移动远控无状态中继网关
│   ├── pluginmarket/   # 云端插件市场静态站生成器
│   ├── remote/         # 无头远程宿主机入口
│   └── web/            # Web 服务入口（内嵌静态资源）
├── internal/
│   ├── agent/          # 运行时装配、服务层与自动化执行器
│   ├── automation/     # 定时任务与闲时任务调度台账
│   ├── buddy/          # 伙伴：Profile / Home / canonical 会话 / 跨会话工具
│   ├── buildinfo/      # 编译期注入的 Version 与 GatewayURL
│   ├── chat/           # 聊天表现层：model（消息片段与顺序推导）、view（Markdown/代码/公式/Mermaid）
│   ├── composer/       # 输入框触发符（/ @ $）的共享规则
│   ├── config/         # 配置加载、热更新与权限/行为设置
│   ├── core/           # Agent 执行内核（loop, machine, hooks, permission, plan, subagent, context）
│   ├── filecheckpoint/ # 写文件前的原样镜像，支撑轮次级撤销
│   ├── gateway/        # 网关路由与 Capability 鉴权
│   ├── hostnotify/     # 桌面通知与系统托盘适配
│   ├── importer/       # 原生 ZCode 会话与配置导入
│   ├── knowledge/      # 知识库：FTS5 + 向量混合检索、导入任务
│   ├── logging/        # 按天 JSONL 运行日志
│   ├── memory/         # 记忆存储、两阶段召回、提取与闲时整理
│   ├── model/          # 多协议 LLM 客户端（OpenAI / Responses / Anthropic）
│   ├── notify/         # 内核事件到桌面/手机通知的策略层
│   ├── plugin/         # 插件系统与生态兼容
│   ├── powermgr/       # 防休眠策略管理
│   ├── profiling/      # 由 COFELLOW_PPROF 开关的本地 pprof 端点
│   ├── project/        # 项目登记与排序
│   ├── remote/         # 远控隧道与设备配对协议
│   ├── remotehost/     # 桌面端远控宿主控制器
│   ├── session/        # 会话持久化与事件归约
│   ├── sessiontitle/   # 会话标题生成
│   ├── skills/         # Skills 发现与注册
│   ├── sqliteutil/     # SQLite 打开与迁移工具
│   ├── terminal/       # 伪终端（PTY）封装
│   ├── tools/          # 内置工具、Bash AST 审计、DAG 调度与 MCP 客户端
│   ├── ui/             # 桌面外壳：MyGo 窗口、顶栏、侧栏、设置与模态
│   ├── usage/          # 用量统计
│   ├── voice/          # 语音输入（麦克风 PCM → 文本）
│   ├── webapi/         # HTTP/SSE 接口服务
│   ├── webstatic/      # 前端产物的 embed 与静态托管（internal/webstatic/static/）
│   └── worktree/       # Git worktree 管理
├── pkg/                # 可独立复用的纯内核（不依赖 internal）
│   ├── gitgraph/       # Git 提交图谱
│   ├── modelcatalog/   # 内嵌模型能力目录（models.dev 快照）
│   ├── shell/          # 跨平台 shell 方言解析
│   └── sysproc/        # 跨平台子进程启动属性
├── mobile/             # React Native 手机端（Expo，独立 Node 工程）
├── web/                # React 19 + TypeScript + Vite Web 前端源码
├── docs/               # 架构、内核、UI 与进度文档（索引见 docs/README.md）
├── scripts/            # 打包与文档检查脚本
├── assets/             # 图标与字体资源
├── packaging/          # 网关 deb/rpm 打包配置
├── patches/            # 尚未进入上游的 mygo 补丁存档
├── AGENTS.md           # AI 开发规范与核心系统不变式
├── Makefile            # 构建、测试与打包快捷命令
└── mygo.json           # MyGo 桌面应用清单
```

---

## 开发与验证

提交代码前请确保纯 Go 编译与全量测试通过：

```bash
# 1. 纯 Go 强制编译检查（CGO_ENABLED=0）
make build

# 2. 静态检查
go vet ./...

# 3. 运行全量单元测试（-race 需要 CGO）
make test

# 4. 改了文档时检查相对链接
make doc-links
```

CI 在 GitHub Actions 上跑同一组门禁，外加 Web 构建、手机端 typecheck/vitest
与打包脚本语法检查，见 `.github/workflows/ci.yml`。

---

## 发布

推送 `v*` 形式的 tag 即自动出包并发版（也可在 Actions 页手动触发，见
`.github/workflows/release.yml`）：

```bash
git tag v0.1.0 && git push origin v0.1.0
```

一次发布产出的产物：

| 类别 | 内容 | 平台 |
| --- | --- | --- |
| 纯 Go 二进制 | `cofellow-bin-<os>-<arch>.tar.gz/zip`（cli / web / remote / gateway） | linux、darwin、windows × amd64、arm64 |
| 桌面安装包 | `.deb`、`.rpm`、`tar.gz`+`install.sh`、PKGBUILD | Linux amd64 / arm64 |
| 桌面安装包 | `cofellow-setup-<ver>-<arch>.exe` | Windows amd64 / arm64 |
| 桌面镜像 | `.dmg` | macOS arm64 / amd64（未签名、未公证，首次打开需右键→打开） |
| 网关服务包 | `cofellow-gateway_<ver>_<arch>.deb`、Arch 包 ×2 | Linux amd64 / arm64 |
| 安卓 APK | `cofellow-<ver>-android.apk`（release keystore 签名） | Android arm64 + x86_64 |

所有产物附带 `SHA256SUMS.txt`。

安卓包**必须**用 release keystore 签名：流水线在缺签名材料时直接失败，
并在发布前用 `apksigner` 校验，发现 `CN=Android Debug` 就拒绝上传。
签名材料放在仓库 secrets（Settings → Secrets and variables → Actions）：

| Secret | 内容 |
| --- | --- |
| `ANDROID_KEYSTORE_BASE64` | keystore 文件的 base64（`base64 -w0 release.keystore`） |
| `ANDROID_KEYSTORE_PASSWORD` | keystore 密码 |
| `ANDROID_KEY_ALIAS` | 密钥别名 |
| `ANDROID_KEY_PASSWORD` | 密钥密码 |

本地出包同理：把 `key.store` / `key.alias` / `key.storePassword` /
`key.keyPassword` 写进 `mobile/keystore.properties`（已被 `.gitignore` 忽略），
`make mobile-rn` 会自动带进构建；没有这份文件时 release 构建会直接报错，
不会悄悄用 debug key 签名。

发布包里的**默认远控网关地址**来自仓库变量 `COFELLOW_GATEWAY_URL`
（Settings → Secrets and variables → Actions → Variables）：

```bash
gh variable set COFELLOW_GATEWAY_URL --body "wss://your-domain.example/agent"
```

不设该变量时产物不含网关地址，界面显示「未配置」；下载者可在
「设置 → 远程设备 → 网关地址」里自行填写。

更多架构设计、开发红线与进度状态请查阅：
- 开发规范与系统不变式：[`AGENTS.md`](./AGENTS.md)
- 文档总索引：[`docs/README.md`](./docs/README.md)
- 当前进度看板：[`docs/status/PROGRESS.md`](./docs/status/PROGRESS.md)

---

## 关于本项目

CoFellow 的出发点很简单：想搞清楚一个 AI Coding Agent 从「用户按下回车」到「工具执行完把结果回填上下文」中间到底发生了什么，于是把它用纯 Go（零 CGO）重写了一遍——边写边对照成熟产品的实际行为，而不是照着论文从零设计。

所以，**本项目的大量能力、交互手势与默认参数都是从下面这些项目学来的**，在此明确致谢：

| 参考项目 | 本项目的借鉴点 | 上游许可 |
| --- | --- | --- |
| **ZCode**（z.ai 的 Agent 客户端） | 对照基准：Agent 运行时主链、Turn 状态机、上下文压缩、记忆系统、工具调度与审批、UI 信息架构。`docs/` 下的多份规范直接以它为准（代码注释里的「原版 ZCode」即指它） | Apache-2.0 |
| **Cindy**（`makecindy/cindy`） | 伙伴（Buddy）机制与 canonical 会话、跨会话消息来源卡与 wire 前缀、手机端 RN/Expo 形态、`/clear` 等命令别名口径 | Apache-2.0 |
| **Cherry Studio** | 知识库的结构感知分块与重叠参数、FTS + 向量混合检索的融合与阈值口径；语音输入交互形态；模型列表的能力展示规范 | AGPL-3.0 |
| **MyGo**（`egoist/mygo`）与 **lobe-mygo**（`lobehub`） | 桌面端自绘 UI 引擎与组件体系，是本项目的渲染基础 | MIT |
| **LobeHub / Lobe UI** | 设置页与对话区的视觉语言、Markdown 排版与主题 token 口径 | MIT |

需要说清的边界：

- 本仓库**不是**上述任何项目的官方分支、衍生发布或分发渠道，与它们的作者和团队没有隶属关系，也不代表它们的质量背书。
- 上游代码不随本仓库分发。对上游的借鉴体现为 Go 代码中的独立实现，以及注释里的出处标注（如 `移植自原版 ZCode …`、`对齐 Cherry Studio …`），方便读者回溯对照。
- 上游许可并不一致（Apache-2.0 / AGPL-3.0 / MIT）。若你要把本项目用于商业或闭源场景，请自行核对相关条款；若上游作者认为某处借鉴方式不妥，欢迎开 Issue，我会及时调整或移除。
- 这是一个学习项目：接口、数据格式与存储布局仍在演进，不承诺向后兼容，也不提供商业支持。把它当成「一个 Agent 是怎么被造出来的」的阅读材料会更合适。

---

## 许可证

本项目自有代码采用 [MIT](./LICENSE) 许可证。第三方组件与素材的许可见
[`LICENSES/`](./LICENSES)（如 Noto Sans Math 的 OFL、Material Icon Theme 的 MIT）；
从上游项目学习而来的行为与参数口径仍遵循各自上游许可，见上一节。
