# CoFellow 审查清单

按「会怎么坏」组织，而不是按文件类型。每条给一个能触发的问题场景。

## 1. 无 CGO

- 新增依赖是否间接引入 CGO（SQLite 必须是 `modernc.org/sqlite`，不能是 `mattn/go-sqlite3`）。
- 是否出现 `import "C"`、`// #cgo`、需要系统库的图形/剪贴板包。
- 验证：`CGO_ENABLED=0 go build ./...`。

## 2. 工具调用必须闭合

- 模型返回的每个 `ModelToolCall`，在下一轮组装上下文前是否都有对应 `ToolResult`。
- 失败、超时、用户拒绝路径是否也会写入结果；有没有提前 return 漏掉。
- 并发调度里某个工具 panic/取消后，其余调用是否仍然闭合。

## 3. EventSeq 严格单调

- 新事件是否从统一分配器取号，而不是各协程自行 `+1`。
- 重放/快照归约路径是否可能重复或回退序号。
- 是否存在「先落盘后分配」导致两条事件同号。

## 4. 记忆格式互操作

- 路径是否仍是 `~/.zcode/cli/memories/projects/<hash>/memory/`。
- 事实文件是否有 `name` / `description` / `metadata.type` frontmatter。
- 是否误把正文写进 `MEMORY.md`（只能放单行索引）。

## 5. UI 线程安全

- 后台 goroutine 是否直接改 `app` 字段或 `ui.Element`。
- 是否通过 `win.Update` / `Dispatcher` 派发；闭包里是否捕获了仅当前帧有效的 Element。
- 即时模式 Arena 的 Element 是否被存进结构体或跨帧复用。

## 6. 分层依赖

- `pkg/*` 是否导入了 `internal/*`。
- `internal/core/*` 是否导入了 `webapi` / `ui` / `legacy`。
- `internal/chat/model`、`internal/chat/view` 是否导入了 `internal/ui`。
- `internal/webstatic` 是否导入了任何 `internal` 包。
- 验证：`go test ./test/arch/`。

## 7. 常见陷阱

- **Edit 唯一性**：字符串替换必须校验 `old_string` 唯一，不能盲替换第一处。
- **命令审计用 AST**：不能用正则判断危险 Shell 命令，管道、重定向、subshell 都能绕过。
- **错误被吞**：`_ = doSomething()` 出现在关键路径时，确认失败是否可接受。
- **测试只断言成功路径**：新增错误分支时，是否补了失败用例。
- **配置兼容**：新增字段是否会破坏旧配置文件的反序列化；迁移是否幂等。
- **资源泄漏**：`context.WithTimeout` 的 cancel 是否调用；`resp.Body` 是否关闭。
- **日志脱敏**：URL query、token、用户配置是否被原样写进日志。

## 8. 输出纪律

- 先给结论，再给按严重度排序的清单。
- 每条必须有 `文件:行` 和可复现的触发场景；没有场景的猜测标「待确认」。
- 不把「可以更简洁」写成 blocker；不重复同一个根因的多处表现。
