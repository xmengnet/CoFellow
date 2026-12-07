# 分层重构：把移动端从 WebView 里分出来

> 日期：2026-11-29
> 状态：**Phase 1–3 已完成**（编译、全量测试、解耦断言均通过）
> 前置：`docs/archive/android-app-2026-11-28.md`（WebView 客户端）、
> `docs/archive/remote-control-implementation-plan-2026-11-27.md`（远控架构）。
> 文中的 `internal/legacy/webview` 与 `cmd/mobile-*` 已在 RN 手机端上线后删除，
> 现在手机端只有 `mobile/` 一个工程。

---

## 0. 一句话结论

手机端的长期方向是 **mygo + lobe-mygo 原生界面**，不再加载 WebView。
本轮**不写原生客户端**，只把目录分到位：让「原生端要复用的东西」不再和「桌面外壳」缠在一起，
并顺手修掉一处真实缺陷——APK 曾为读一个 `embed.FS` 链进整套 Agent 内核。

---

## 1. 为什么动这个目录

### 1.1 一处真实缺陷：APK 链进了整个内核

`cmd/mobile/router.go` 原先只为一件事导入 `internal/web`：拿 `web.StaticFS()` 读内嵌前端产物。
而 `internal/web/server.go` 导入 `agent`、`agent/service`、`agent/session`、`core/permission`、
`core/plan`、`project`、`session`——整套 Agent 内核。

结果是：**一个只显示 WebView 的 App，二进制里带着完整的工具系统、模型客户端与会话存储。**

修复后实测：内部依赖包 **34 → 6**。差集 32 个包全是内核，新增的只有本轮的
`webstatic` 与 `mobile/{link,policy,cache}`：

```
# 重构前：手机入口经 web.StaticFS 间接链入（等价于 webapi 的依赖面）
$ go list -deps ./internal/webapi | grep -c liyp.cc/cofellow/internal
34
# 重构后
$ go list -deps ./cmd/mobile-webview | grep -c liyp.cc/cofellow/internal
6
# 差集：只在内核路径上的包
$ comm -23 <(go list -deps ./internal/webapi     | grep liyp.cc/cofellow/internal | sort) \
           <(go list -deps ./cmd/mobile-webview | grep liyp.cc/cofellow/internal | sort) | wc -l
32
```

```
$ go list -deps ./cmd/mobile-webview | grep liyp.cc/cofellow/internal/
liyp.cc/cofellow/internal/legacy/webview
liyp.cc/cofellow/internal/mobile/cache
liyp.cc/cofellow/internal/mobile/link
liyp.cc/cofellow/internal/mobile/policy
liyp.cc/cofellow/internal/sqliteutil
liyp.cc/cofellow/internal/webstatic
```

少掉的部分包含 `agent`、`agent/service`、`agent/session`、
`core/{context,hooks,loop,machine,permission,plan,subagent,types}`、
`model`、`modelcatalog`、`plugin`、`automation`、`memory/{store,recall,extraction}`、
`project`、`session`、`tools/*` 等。

### 1.2 原生端要复用的部分埋在 44k 行的桌面外壳里

`internal/ui` 有 100 个非测试文件 / 44,164 行，其中两类东西本来就不属于「桌面」：

- **消息片段模型**：`MessagePart` 家族一个 `ChatApp` 方法都没有，只依赖 `core/types`。
  它定义「思考 → 工具 → 正文」的真实到达顺序，手机端必须用同一份，否则两边对同一条消息的理解会漂移。
- **Markdown 渲染**：版式、代码块外观、公式、Mermaid 都只依赖设计令牌，与窗口无关。

抽出来之后：

```
$ go list -deps ./internal/chat/view  | grep liyp.cc/cofellow/internal/
liyp.cc/cofellow/internal/chat/view                       # 零内部依赖
$ go list -deps ./internal/chat/model | grep liyp.cc/cofellow/internal/
liyp.cc/cofellow/internal/chat/model
liyp.cc/cofellow/internal/core/types                      # 只依赖协议类型
```

---

## 2. 目标结构与迁入位置

| 新位置 | 原位置 | 说明 |
| --- | --- | --- |
| `internal/webstatic/` | `internal/web/{routes.go 静态块, static_fs.go}` | 新增包：embed + 静态托管 + SPA 回退，零业务依赖 |
| `internal/webapi/` | `internal/web/` | 改名：只剩 JSON/SSE 接口，静态托管改为委托 `webstatic` |
| `internal/mobile/link/` | `internal/mobileapp/link.go` | 配对链接解析（纯函数） |
| `internal/mobile/cache/` | `internal/mobileapp/cache/` | 离线缓存（SQLite） |
| `internal/mobile/policy/` | `internal/mobileapp/policy.go` | 缓存白名单（纯函数） |
| `internal/legacy/webview/` | `cmd/mobile/{main,pair,router,paths}.go` + `internal/mobileapp/proxy.go` | WebView 客户端全部实现 |
| `cmd/mobile-webview/` | `cmd/mobile/` | 只留 `main.go`（10 行）+ `mygo.json` |
| `internal/chat/model/` | `internal/ui/message_parts.go` + 类型定义 | 片段模型与顺序推导 |
| `internal/chat/view/` | `internal/ui/markdown_*.go` | Markdown / 代码 / 公式 / Mermaid 渲染 |

`internal/mobileapp` 已删除。

### 2.1 为什么 WebView 端进 `legacy`

它承载的东西——HTML 配对页、scheme 静态托管、SPA 回退——原生客户端一样都不需要。
收进 `internal/legacy/webview` 之后，原生版可用时删一个目录即可，不会牵动别的包。

它**不是**废弃代码：在原生版完成前，手机端仍靠它工作，全量测试也覆盖着。

### 2.2 为什么用类型别名而不是全量改名

`internal/ui` 里 103 处调用 `rebuildDerived` / `appendText` / `upsertToolStart` 等函数。
把模型搬到 `chat/model` 时，`internal/ui` 保留同名薄包装与类型别名：

```go
type MessagePart = model.MessagePart
func appendText(m *ChatMessageItem, chunk string) { model.AppendText(m, chunk) }
```

好处是**100 个外壳文件一行未改**，重构风险集中在少数几个文件；
代价是 `internal/ui` 里多一层间接——但那些包装都只有一行，读起来不费劲。

---

## 3. 三条必须守住的依赖方向

| 规则 | 违反后果 | 怎么查 |
| --- | --- | --- |
| `chat/model`、`chat/view` 不导入 `internal/ui` | 原生端会被迫链进 44k 行桌面外壳 | `go list -deps ./internal/chat/view \| grep internal/ui` 应为空 |
| `webstatic` 不导入 `webapi` 或任何内核包 | WebView APK 会重新带上整个 Agent | `go list -deps ./internal/webstatic \| grep -c liyp.cc/cofellow/internal` 应为 1 |
| 内核层不导入 `webapi` / `ui` / `legacy` | CLI 与无头部署被迫带 GUI 或 HTTP | `go list -deps ./internal/core/... \| grep -E 'webapi\|internal/ui'` 应为空 |

---

## 4. 原生客户端的落点（下一轮）

本轮只落目录，不写实现。已经确定的部分：

| 关注点 | 决定 | 依据 |
| --- | --- | --- |
| 技术栈 | Go + mygo + lobe-mygo，**不引入 Flutter/Kotlin** | 内核、连接层、渲染层都是 Go，换语言等于重写三遍 |
| 入口 | 新增 `cmd/mobile-native/` | 与 `cmd/mobile-webview` 平级，两者可共存 |
| 页面 | 新增 `internal/chat/android/`（两页壳 + 底部输入区） | 复用 `chat/model` 与 `chat/view`，不碰 `internal/ui` |
| 连接层 | 复用 `internal/mobile/{link,cache,policy}` | 已与 WebView 解耦 |
| 与桌面的关系 | 瘦客户端：手机连桌面/网关，不跑 agent | 手机上无法提供 shell/文件系统工具环境 |
| 本地构建 | Android 目标需 `CGO_ENABLED=1` + NDK | mygo 的 Android 后端走 EGL/cgo；桌面/web/CLI 保持零 CGO |

---

## 5. 已知缺口（原生端开工前要补）

按「原生客户端一定会撞上」的顺序：

1. **直连/隧道缺鉴权**——`cmd/web` 只有 `-host`/`-port`，`internal/webapi/server.go` 没有 token 中间件；
   安全依赖「绑 127.0.0.1」与网关的 capability。原生端经网关没问题，但局域网直连没有凭据校验。
2. **排队项没有 REST**——`Seat.RemoveQueued` / `QueueLen` 在内核里，`webapi` 未暴露。
   手机端看不到「排队中的消息」也删不掉（dsh-Go 有 `session/updateQueue`）。
3. **todos 未投影**——`TodoWrite` 工具存在，但会话快照里没有 todos 字段。
4. **历史无分页**——`Snapshot` 一次返回全部 `Messages`，长会话在手机上是几 MB 的 JSON。
5. **网关 WS 直通是 501**——`internal/gateway/phone.go` 的 `handlePhoneWS`。
   终端用不了；SSE 不受影响（`isStreamingRequest` 按 `Accept` 放行长连接）。
6. **`SeqSink` 换轮归零**——`internal/core/types/events.go` 里轮次变化时 `seq` 重置。
   客户端续订必须按 `(turnID, seq)`，不能假设会话级单调。
7. **网关可丢 SSE 分片**——`internal/gateway/server.go` 的 `pendingRequest.ch` 容量 8 且满时丢弃。
   原生端依赖增量而非仅快照时会掉字。
8. **离线缓存白名单对不上真实路径**——`internal/mobile/policy` 只缓存以 `/snapshot` 结尾的路径，
   而真实端点是 `GET /api/sessions/{id}`。离线看历史目前实际不生效。

---

## 6. 本轮的验收记录

```bash
CGO_ENABLED=0 go build ./...          # 通过
go test ./...                          # 全绿，无失败包
gofmt -l internal/webapi internal/webstatic internal/mobile \
        internal/legacy internal/chat cmd/mobile-webview   # 仅既有未格式化文件
```

新增测试：

| 文件 | 覆盖 |
| --- | --- |
| `internal/webstatic/handler_test.go` | 外部目录优先、SPA 回退、带扩展名 404、长缓存、未构建提示页 |
| `internal/chat/model/parts_test.go` | 片段顺序、末尾合并规则、派生投影、中断兜底、nil 安全 |
| `internal/chat/view/code_test.go` | 单行短代码判定、高亮主题缓存上限 |
| `internal/chat/view/mathguard_test.go` | 单美元公式消毒（随文件迁入） |
