# 体检命令矩阵与排障

## 1. 各生态默认命令

### Go

```bash
go build ./...
go vet ./...
go test ./...
go test -race ./...          # 涉及并发且工具链支持时
# 项目声明的额外门禁（如 make test、架构/分层测试、生成代码校验）
```

优先 `make build` / `make test` 等项目自己的入口。检查 `go.mod` 的 `go` 版本与本机 `go version` 是否匹配。项目若要求 `CGO_ENABLED=0` 等特殊构建约束，按项目文档/CI 执行。

### Node

```bash
node --version
# 按 lockfile 选择包管理器
pnpm install --frozen-lockfile   # 仅用户同意时
pnpm run build
pnpm run lint
pnpm run typecheck
pnpm test
```

- `package.json` 里不存在的 script 不要硬跑。
- `node_modules` 缺失是阻塞项，不是「测试失败」。

### React Native / Expo

- 检查 JDK、Android SDK、`adb` 是否在 PATH；缺任何一个都直接影响出包。
- 优先用项目脚本（`package.json` scripts、`scripts/` 下的构建脚本），不要手拼 Gradle 命令。

### Rust

```bash
cargo check --all-targets
cargo clippy --all-targets -- -D warnings   # 项目启用了 clippy 时
cargo test
```

### Python

```bash
python3 --version
# 虚拟环境是否激活/存在
python3 -m pytest        # 或项目声明的命令
python3 -m mypy .        # 项目启用时
```

### 多语言仓库

按「底层库 → 服务/后端 → 前端 → 移动端」的依赖顺序逐块检查，每块单独给结论；不要因为一块失败就跳过其余块。

## 2. 常见失败与判定

| 现象 | 先确认 | 常见根因 |
|---|---|---|
| Go 构建报缺模块 | `go mod tidy` 是否需要（只建议，不自动跑） | 新 import 未入 `go.sum` |
| Go 构建报 CGO | 项目是否要求 `CGO_ENABLED=0`，该值是否生效 | 间接依赖了 CGO 库 |
| vet 报错 | 是否新代码引入 | 格式化字符串/锁拷贝/未使用变量 |
| 测试随机失败 | 是否 `-race` 下复现 | 共享状态未同步、map 并发写 |
| Node 构建失败 | Node 版本、lockfile 与 node_modules 是否一致 | 版本不匹配、依赖未装 |
| RN 出包失败 | JDK/SDK/网络 | 工具链缺失、Gradle 缓存损坏 |
| Python 导入失败 | 是否在正确 venv | 依赖装在全局环境 |
| 架构测试失败 | 报错里的 import 路径 | 反向依赖、分层越界 |

## 3. 报告纪律

- 每条失败都给出：**命令、退出码、关键输出、根因假设、验证命令**。
- 不要把「未执行」写成「通过」。
- 体检不修改任何文件；修复是用户确认后的独立动作。
- 涉及网络（拉依赖、下载工具链）时先说明会做什么，得到同意再执行。
