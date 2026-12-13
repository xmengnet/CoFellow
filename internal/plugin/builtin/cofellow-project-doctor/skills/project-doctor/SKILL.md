---
name: project-doctor
description: 当用户要求项目体检、健康检查、排查「为什么构建不过/测试不过/项目跑不起来」、确认依赖与工具链是否齐全，或想在提交前跑一遍门禁时使用。优先使用项目自己声明的命令，输出按阻塞程度排序的健康报告；默认只读，不自动安装或修改。
---

# 项目体检

目标：用尽量少的命令回答三个问题——**能不能构建、能不能测试、还缺什么**。只报告事实，不替用户做破坏性修复。

## 1. 先读项目约定

- `AGENTS.md` / `CLAUDE.md` / `README` / `CONTRIBUTING` 里写明的命令优先，不要另造一套。
- `Makefile` / `package.json` scripts / `Taskfile.yml` / `justfile` 是项目自己的入口，优先使用。
- 在报告里注明每条命令的来源（AGENTS.md、Makefile、默认推断）。

## 2. 识别项目类型

按存在的标记文件判断，允许多类型共存：

| 标记 | 类型 |
|---|---|
| `go.mod` | Go |
| `package.json` + lockfile | Node（按 lockfile 区分 npm / pnpm / yarn / bun） |
| `Cargo.toml` | Rust |
| `pyproject.toml` / `requirements.txt` | Python |
| `app.json` / `expo` 配置 | React Native / Expo |
| `docker-compose.yml` | 需要外部服务 |

## 3. 检查工具链（只检查，不安装）

```bash
go version
node --version && npm --version
pnpm --version
cargo --version
python3 --version
```

- 缺工具时跳过该语言后续检查，并把它列为阻塞项。
- 不要自作主张安装工具或依赖；只在建议里写「需要安装什么」。

## 4. 按固定顺序检查

顺序：**依赖完整性 → 构建 → 静态检查 → 测试 → 架构/规范 → 其他**。前一项阻塞时，后续项标注「未执行」而不是假装通过。

Go 项目：

```bash
go build ./...
go vet ./...
go test ./...
go test -race ./...   # 涉及并发且本机工具链支持时
```

- 项目有 `Makefile` / `Taskfile.yml` / `justfile` 时，优先用其中声明的 `build` / `test` 入口。
- 项目声明了特殊门禁（无 CGO、架构/分层测试、生成代码校验、特定构建标签等）时，按项目文档或 CI 配置执行，不要套用其他仓库的规则。
- 全量测试过慢时，先跑受影响包，并在报告里写清跳过了什么。
- 竞态检测在部分工具链下需要 CGO；跑不了时如实标「未执行」并说明原因。

Node 项目：

```bash
node_modules 是否存在        # 不存在 → 依赖未安装（阻塞）
<pm> run build
<pm> run lint / typecheck（package.json 有才跑）
<pm> test
```

- 不要为了体检擅自执行 `install`；锁文件与 node_modules 不一致时如实报告。

其他类型按 [命令矩阵](references/health-checks.md) 执行。

## 5. 检查仓库与环境状态

```bash
git status --porcelain
git rev-parse --abbrev-ref HEAD
git submodule status
```

- 未提交改动、冲突标记、detached HEAD 会影响结果解读，要在报告里说明。
- 检查 `.env.example` 与 `.env` 是否同时存在；只报告缺失，不读取内容。
- 外部服务（数据库、网关）只列出依赖，不启动、不探测生产地址。

## 6. 输出健康报告

```text
结论：可运行 / 有阻塞 / 部分通过

通过：
- 构建（go build ./...）
- 项目声明的架构/分层检查（若有）

阻塞：
1. [测试] go test ./... 退出码 1
   关键输出：path/to/pkg/foo_test.go:42: ...
   根因假设：新增字段未在 fixture 中初始化
   验证：go test ./path/to/pkg/ -run TestFoo -v
   建议：补齐 fixture 后再跑全量

警告：
- 工作区有 3 个未提交文件，体检结果包含未提交改动

未执行：
- Node 构建（未检测到 node_modules）
```

- 日志只保留关键 5~10 行，不整段粘贴。
- 先给根因假设，再给一条能证伪它的命令；不确定时标「待确认」。

## 7. 安全边界

- 默认只读：不安装依赖、不改配置、不删缓存、不重启服务。
- 用户要求修复时，按最小改动逐项处理，每步重跑对应检查。
- 不执行清理类破坏命令（`rm -rf`、`git clean -fdx`、`docker system prune`），除非用户明确指定。
