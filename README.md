# CoFellow

基于纯 Go（`CGO_ENABLED=0`）构建的跨端 AI Coding Partner。桌面端采用 MyGo 原生自绘 UI 与 Lobe UI 组件体系，同时提供 Web 端、终端 CLI、无头远程宿主机与移动远控中继网关。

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
- **自动化任务与生命周期钩子（Hooks）**
  - **自动化**：支持定时任务（每 N 周期 / Cron 表达式 / 延迟一次）与闲时任务（低峰队列自动消费），带执行记录与系统桌面通知。
  - **Hooks**：支持 `PreToolUse`、`PostToolUse`、`PostToolUseFailure`、`SessionStart`、`UserPromptSubmit`、`Stop` 全生命周期外部脚本拦截、放行与上下文注入。
- **移动远程控制**
  - 内置无状态中继网关（`./cmd/gateway`）与加密隧道客户端，支持通过配对二维码在移动端远程控制本地桌面或无头服务器上的 CoFellow。
- **长期记忆与生态扩展**
  - 两阶段记忆召回、后台异步提取与闲时整理，兼容 `~/.zcode/cli/memories/` 格式与原生 ZCode 数据导入。
  - 支持 MCP 扩展（`stdio` / `http` / `sse`）、Skills 技能与插件市场。

---

## 学习与贡献

第一次接手这个仓库，不建议直接读 `internal/ui`（44k 行）。先走这三步：

- **十分钟跑通**：[docs/learn/README.md](docs/learn/README.md)（构建、测试、三条阅读路线）
- **代码放哪 / 怎么写 / 怎么验证**：[docs/learn/project-conventions.md](docs/learn/project-conventions.md)
- **Agent 内核课程**：[docs/learn/learning-guide.md](docs/learn/learning-guide.md)（状态机 → 主循环 → 护栏 → 接线）

提交前至少跑：`CGO_ENABLED=0 go build ./...`、`go test ./test/arch/`，
以及你改动包的单元测试。分层规则见 `test/arch/arch_test.go`。

---

## 环境要求

- **Go**：`1.27.3` 及以上（参见 [`go.mod`](./go.mod)）
- **MyGo CLI**：构建或开发桌面端（`./cmd/app`）需要安装 `mygo` 命令（`go.mod` 中已配置 `tool github.com/egoist/mygo/cmd/mygo`）
- **Node.js / npm**（可选）：仅在修改 [`web/`](./web) React 前端源码并重新编译内嵌静态资源时需要
- **nfpm**（可选）：仅在使用 `make gateway-pkg` 打包网关 `.deb` / `.rpm` 时需要

---

## 快速开始

项目根目录已提供 [`Makefile`](./Makefile) 统一管理构建与测试目标。

### 1. 构建与运行桌面端

[`mygo.json`](./mygo.json) 已将桌面主包指向 `./cmd/app`：

```bash
# 使用默认网关地址构建桌面端（输出至 build/）
make app

# 构建时自定义内嵌远控网关地址与版本号
make app GATEWAY_URL=wss://your-domain.com/agent VERSION=0.2.0

# 启动桌面端开发模式
make dev
```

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

### 3. 移动远程控制与中继网关部署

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

### 4. 重新构建 Web 前端静态资源（可选）

如果修改了 [`web/`](./web) 下的 React + TypeScript 代码，需先打包前端再重新构建 Go 二进制：

```bash
cd web
npm install
npm run build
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
│   ├── remote/         # 无头远程宿主机入口
│   └── web/            # Web 服务入口（内嵌静态资源）
├── internal/
│   ├── agent/          # 运行时装配、服务层与自动化执行器
│   ├── automation/     # 定时任务与闲时任务调度台账
│   ├── buildinfo/      # 编译期注入的 Version 与 GatewayURL
│   ├── chat/           # 聊天表现层：model（消息片段与顺序推导）、view（Markdown/代码/公式/Mermaid）
│   ├── config/         # 配置加载、热更新与权限/行为设置
│   ├── core/           # Agent 执行内核（loop, machine, hooks, permission, plan, subagent, context）
│   ├── gateway/        # 网关路由与 Capability 鉴权
│   ├── hostnotify/     # 桌面通知与系统托盘适配
│   ├── legacy/         # 待淘汰的实现（目前只有 webview 手机客户端）
│   ├── memory/         # 记忆存储、两阶段召回、提取与闲时整理
│   ├── mobile/         # 手机侧可复用层：配对链接、离线缓存、缓存策略
│   ├── model/          # 多协议 LLM 客户端（OpenAI / Responses / Anthropic）
│   ├── plugin/         # 插件系统与生态兼容
│   ├── powermgr/       # 防休眠策略管理
│   ├── remote/         # 远控隧道与设备配对协议
│   ├── remotehost/     # 桌面端远控宿主控制器
│   ├── session/        # 会话持久化与事件归约
│   ├── skills/         # Skills 发现与注册
│   ├── terminal/       # 伪终端（PTY）封装
│   ├── tools/          # 内置工具（文件/搜索/网页）、Bash AST 审计、DAG 调度与 MCP 客户端
│   ├── ui/             # 桌面外壳：MyGo 窗口、顶栏、侧栏、设置与模态
│   ├── webapi/         # HTTP/SSE 接口服务
│   └── webstatic/      # 前端产物的 embed 与静态托管（internal/webstatic/static/）
├── web/                # React 19 + TypeScript + Vite Web 前端源码
├── docs/               # 架构、内核、UI 与进度文档（索引见 docs/README.md）
├── scripts/            # 打包与文档检查脚本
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

# 3. 运行全量单元测试
make test
```

更多架构设计、开发红线与进度状态请查阅：
- 开发规范与系统不变式：[`AGENTS.md`](./AGENTS.md)
- 文档总索引：[`docs/README.md`](./docs/README.md)
- 当前进度看板：[`docs/status/PROGRESS.md`](./docs/status/PROGRESS.md)
