# 手机远控能力差距调研（对标 paseo / 原版 ZCode）

> 日期：2026-11-27 ｜ 对象：CoFellow（`/home/user/.zcode/worktrees/0a27/CoFellow`）
> 对标：paseo v0.17.6（`~/VSCode/paseo`）、原版 ZCode（`~/VSCode/ZCode`）的 Web 远控
> 结论定位：**内核已经到位，缺的全在「接入层」——鉴权、配对、传输、恢复语义、移动端壳**
>
> 本文只做调研与差距判定，不含实施承诺。所有「已有」项均由源码/文档核实并给出路径。

---

## 0. 一句话结论

CoFellow 的 `AgentService + SessionSeat + 可序列化 TurnEvent + 事件环` 已经把「内核 / UI 解耦」做完了，
这正是 paseo 远控架构的前置条件（原版 ZCode 文档把这一步列为远控的硬性前置）。

但**从「本机 web 页面」到「手机远控」之间的整条接入层是空的**：

- 没有鉴权（现在端口一旦暴露就是无密码 RCE）
- 没有配对（二维码 / 设备身份 / 一次性凭据）
- 没有中继（出门只能靠 VPN/Tailscale/端口转发）
- 桌面端不跑 Web 服务（手机连不到「桌面正在用的那个会话」）
- 恢复语义是半成品（`seq` 轮内单调、换轮归零；前端根本不读 `seq`；无生命周期恢复钩子）
- 移动端 UI 只有一条 900px 侧栏抽屉，没有两页式手机壳、没有 PWA/推送

按 paseo 的 13 项最小远控能力清单对照，CoFellow **完成 3 项、部分完成 4 项、完全缺失 6 项**。

---

## 1. 已有能力（可直接复用，不要重造）

| # | 能力 | 位置 | 说明 |
| --- | --- | --- | --- |
| 1 | **SessionSeat 单写者编排** | `internal/agent/session/seat.go` | 一个会话的全部可变状态挂在一个 seat；轮次准入/队列/中断/落盘只在 seat 里 |
| 2 | **Delivery Queue / StartNow** | `seat.go:41-49`、`service/submit.go:137` | 已有 busy 投递策略，语义与 paseo `activeTurnBehavior` / 原版 `CommandInbox` 对齐 |
| 3 | **IdempotencyKey 去重** | `service/submit.go:34` | 平台重投只产生一轮；paseo 靠 `messageId` 做同一件事 |
| 4 | **可序列化 TurnEvent + Seq** | `internal/core/types/events.go:58` | `{SessionID, TurnID, Seq, At, Kind, Payload}`，Kind 即 SSE `event:` 名 |
| 5 | **每会话事件环 + 断点续订** | `service/events.go:15`（ringCap=512） | `Subscribe(sessionID, fromSeq)` 先重放环内事件再切实时 |
| 6 | **Snapshot 带续订点** | `service/service.go:166` | 返回 `Session + PendingInteractions + LastTurnID + LastSeq` |
| 7 | **交互按 requestID 路由** | `core/permission/broker.go:133` | `RespondPermission(requestID)` 未知/过期返回 false，不会串答案 |
| 8 | **跨会话 notable 事件流** | `service/service.go:145` | 只扇出终态 + 三类交互请求，供通知/未读/角标 |
| 9 | **通知策略层（纯函数）** | `internal/notify/policy.go` | 「弹不弹、弹什么」已可表驱动测试；3 秒去重对齐原版常量 |
| 10 | **PTY 终端（纯 Go）** | `internal/terminal/session.go` | `creack/pty + vt10x`，4000 行 scrollback，`Snapshot()` 可取帧 |
| 11 | **终端双入口 WS** | `internal/web/handlers_terminal.go` | `/api/sessions/{id}/terminal` 与 `/api/terminal/ws` |
| 12 | **Web REST + SSE 全套** | `internal/web/routes.go` | 会话 CRUD/提交/打断/重试/分叉/截断、项目、Git、文件树、插件、自动化、记忆、用量 |
| 13 | **跨会话浏览器通知** | `handlers_notable.go` + `web/src/lib/webNotifications.ts` | 已复刻 Go 侧策略：可见性抑制、3 秒去重、同 tag 替换 |
| 14 | **配置热更新** | `internal/config/watch.go` + `ApplyConfig` | 外部改写 config.json 立即生效，三入口一致 |

> 这些是「远控后端 80% 的活」——paseo 需要单独造 daemon + 协议包 + 序列化层，CoFellow 已经有等价内核。

---

## 2. 缺失能力（按 paseo 13 项清单对照）

### 2.1 🔴 P0 阻断项（不做就无法「手机远程控制」）

#### ① 鉴权：当前**零鉴权**

- 现状：`internal/web/server.go:223` 只在 CORS 里声明 `Access-Control-Allow-Headers: Authorization`，**从不校验**。
- 终端 WS 更彻底：`handlers_terminal.go:19-21` `Handshake: return nil`，注释写「允许所有 Origin（对齐全局 CORS）」。
- 后果：`cmd/web --host 0.0.0.0` 一旦生效，同一网络（或公网）任何客户端可执行任意 shell、读写任意文件、跑掉你的模型额度。
- paseo 的做法：`auth.ts` —— 可选 daemon 密码（bcrypt cost 12）+ `hello.auth`（`password` / `localCredential`）+ HTTP `Authorization: Bearer` + WS subprotocol `paseo.bearer.<token>`；`local-credential` 是 `$PASEO_HOME/local-credential` 的 0600 随机 32 字节，只给回环用。
- 原版 ZCode 的做法：`relay-v2-pairing.md` —— JWT 换**一次性** 22 字符 token，60 秒有效，WS Upgrade 前原子消费，失败不恢复。

**缺什么**：任何形式的凭据校验、token 生命周期、回环 vs 远程的分级。

#### ② 配对：完全没有

- 现状：仓库无二维码生成、无 device ID、无一次性邀请（`rsc.io/qr` 只在 go.sum 里作为间接依赖，无任何 import）。
- paseo：`ConnectionOfferV2 {v:2, serverId, daemonPublicKeyB64, relay:{endpoint,useTls}, minimumSecurityMode?}` → base64url → 放在 URL **fragment**（`#offer=`）里，保证 app 站点看不到公钥；手机扫码后保存 `HostProfile`。
- 原版 ZCode：二维码 = `/remote/v4?app_version&sid&mid&name`，**不含 JWT/token**（凭据另走 OAuth 登录门禁）。
- 关键教训：**公钥放 fragment 而不是 query**——这不是审美问题，是防止配对链接在服务端日志/Referer 里泄露。

**缺什么**：设备身份、配对 offer 编解码、二维码渲染、手机侧保存的 host registry。

#### ③ 中继 / 隧道：完全没有

- 现状：只有 `cmd/web` 单进程 HTTP 监听，默认 `127.0.0.1:5735`；出门必须 VPN/Tailscale/端口转发。
- paseo：daemon **出站**连 relay，手机**入站**连同一 relay，按 `serverId + connectionId` 配对转发；两端再跑端到端加密（Noise NK / legacy NaCl box）。
- 关键设计：**relay 零知识**——只看到 IP/时序/大小/会话 id，看不到内容。信任锚是二维码里的 daemon 公钥。
- 原版 ZCode：外部 relay `wss://zcode.z.ai/api/v1/remote/ws2`，桌面 main 每轮申请一次性 `role=device` token，心跳 4~6 秒 + 15 秒 ACK watchdog。

**缺什么**：出站控制连接、按 session 配对的转发、加密通道、断线退避。

#### ④ 桌面端不内嵌 Web 服务

- 现状：`cmd/app/main.go` 只 `mygo.NewWindow(...)`，全仓搜不到 `internal/web` 被桌面引用。
- 后果：做不到「手机连到桌面正在用的那个会话」——而这正是 paseo/原版远控的核心价值。
- paseo 等价物：desktop app 自动启动并管理 local daemon；`Settings → your host → Pair Device`。
- 原版 ZCode 等价物：Desktop main 承载 device transport，窗口 Host 提供 workspace scope，手机 attach 到**已有** scope。

**缺什么**：桌面进程内启动 `internal/web`（或等价的 seat 暴露层）、端口/生命周期与窗口绑定、关闭桌面时的处理。

#### ⑤ 恢复语义不成立（`seq` 跨轮失效）

- 现状：`service/events.go:145-150` 明确写「`seq` 在轮内单调、换轮归零」；`subscribe` 靠 `baseTurn` 过滤。
- SSE 侧：`handlers_events.go:82` 发 `id: <seq>`。**浏览器把 `Last-Event-ID` 当全局游标**，换轮后 seq 从 1 重来，会与本轮已见 id 冲突 → 客户端去重逻辑会误丢事件。
- 前端侧：`web/src/store/useAppStore.ts:723 handleIncomingEvent` **完全不读 `event.seq`**；`TurnEvent.seq` 在 `web/src/types/index.ts:146` 有定义但无消费。
- paseo：`{seq, epoch}` 双键——`epoch` 标识一次运行代次，`seq` 在 epoch 内单调；epoch 变化视为 rewind，触发 reset tail。
- 原版 ZCode：`logEpoch` + `logicalFrameOrdinal` + `toSeq <= localSeq` 丢弃 / `fromSeq != localSeq` 触发单一 resync flight。

**缺什么**：跨轮全局单调的游标（或 paseo 式 epoch+seq 双键）、前端 seq 校验与缺口检测、resync flight。

### 2.2 🟠 P1 体验必需（能连上之后，决定「能用」还是「难用」）

#### ⑥ 无生命周期恢复钩子

- 现状：`web/src` 全仓搜 `visibilitychange` / `pageshow` / `online` / `offline` **零命中**。
- 后果：手机切后台再回来，SSE 已经死了但 UI 仍显示「运行中」——这正是原版 ZCode 稳定性分析里点名的头号问题。
- paseo：`DaemonClient` 有 `foreground` ping probe 角色（resume 后短窗口 + 立即二次校验 + 立刻重连）；心跳 10 秒，漏 2 次即拆连。
- 原版 ZCode：明确要求「前台实时、后台可恢复」，`recoverConnection()` 挂在 `visibilitychange` / `pagehide` / `pageshow` / `online` / Chrome `freeze`/`resume`。

#### ⑦ 事件环是内存态，重启即丢

- 现状：`service/events.go` ringCap=512，纯内存；进程重启后 `Subscribe(fromSeq)` 无法补任何东西，只能靠 Snapshot 重读整份会话。
- paseo：in-memory projected rows（也是内存），但**权威 transcript 在 provider/磁盘**，resume 时从持久化重建投影；分页 `tail|before|after` 保证「有界但完整」。
- 原版 ZCode：`replayable` 语义要求 snapshot/gap 恢复；CLI restart 时未进 transcript 的输入写入 discarded ledger。

#### ⑧ 没有任务列表的实时同步

- 现状：`/api/notable-events` 只推终态 + 三类交互，**不含会话列表增量**。手机首页要「N 个任务工作中/等输入/失败」只能靠轮询 `GET /api/sessions`。
- paseo：`directory-sync` 给 projects/workspaces/agents 三类实体各自的单调序列 + 共享 generation 游标；缺失/过期游标 → 全量 snapshot。
- 原版 ZCode：`sessions-index` topic 独立水位 + 独立 recovery flight。

#### ⑨ 没有快照字节预算

- 现状：`service.Snapshot()` 返回完整 `session.Session`，含全部 `Messages`。一个长会话可能几十 MB JSON,手机首屏直接卡死。
- paseo：每个 timeline item 入协议前先裁剪——tool call 64 KiB、其他 256 KiB，超限替换为 `…[truncated N]`。
- 原版 ZCode：远控首屏 `messageLimit=10` + `byteBudget=200KB`，裁剪 `content/thought/tool.input/output/raw`，用 `bodyRefs {hash, fullBytes, previewBytes, refId}` 支持补拉。

#### ⑨.5 🔴 Snapshot 的待审批卡片前后端结构不一致（真 bug）

- 后端：`service.PendingInteraction{Kind, RequestID, SessionID, Payload json.RawMessage}`
  （`internal/agent/service/service.go:149-155`，组装在 `:186-242`）
- 前端：读的是**扁平字段** `type: 'permission'|'question'|'plan-approval'` + `toolName/risk/questions/plan`
  （`web/src/types/index.ts:81-101`、`features/Interactions/index.tsx:69-77`）
- `api.ts:99-101` 无任何字段映射；`useAppStore.ts:452-468` 直接 `set({activeSnapshot: snapshot})`

后果：**SSE 实时推送的审批卡能显示**（走另一条扁平构造路径 `useAppStore.ts:828-895`），
但**冷启动 / 断线重连后由 Snapshot 恢复的审批卡完全不会渲染**。

对手机远控这是致命的：手机切后台被杀 → 重进会话 → Agent 明明卡在等审批，屏幕上什么都没有。
「手机审批」是远控的核心价值之一，这条不修等于一半功能是假的。

#### ⑩ 审批没有超时/自动策略

- 现状：`core/permission/broker.go` 把请求挂在 map 里等答复，**无超时**。手机没看到通知 → Agent 永久卡住。
- paseo：同样**没有超时**（`pendingPermissions` 一直在，直到答复/取消/agent 关闭）。
- 原版 ZCode：Bot 交互卡片建议 5 分钟超时后按「拒绝」收尾并回写卡片状态。

**结论**：这一项 paseo 也没做，可以做也可以不做；但至少要有「请求已过期」的可见状态，否则用户体验是「卡住不动」。

#### ⑪ 终端不跨连接存活

- 现状：`handlers_terminal.go:56 defer termSess.Close()`——WS 断开即回收 PTY，注释也写了「defer 会回收 PTY」。
- paseo：PTY 在**独立 worker 进程**里，daemon 重启/升级都不影响；worker 用 `@xterm/addon-serialize` 保存 10000 行，重连时 begin/data/end 重放。
- 对手机场景很致命：切后台 → WS 断 → 正在跑的 `npm build` 被 SIGHUP 杀掉。

### 2.3 🟡 P2 移动端形态（决定「像不像一个 App」）

#### ⑫ 没有手机两页式壳层

- 现状：`web/src/App.tsx` 只有一个 `mobile-header`（44px）+ 900px 断点侧栏抽屉（`ui.css:1024`）。
- paseo / 原版 ZCode：`home`（任务列表）+ `chat`（会话）两页，页面身份写进浏览器 history，`popstate` 决定页面；窄屏隐藏「桌面专属」入口（动作区、终端开关、帮助菜单）。
- 原版 ZCode 明确写的裁剪：远控**不承载** Automations / 插件市场，窄屏隐藏「在文件管理器中打开」「前往 Provider 配置」。

#### ⑬ 无 PWA / 推送

- 现状：`web/index.html` 无 `manifest`，无 Service Worker；`find web -name "*.webmanifest" -o -name "sw.*"` 零命中。
- 现有推送能力：只有浏览器 `Notification` API（`webNotifications.ts`），**依赖 HTTPS/localhost**，Android Chrome 后台基本收不到。
- paseo：Expo push（`https://exp.host/--/api/v2/push/send`），token 48 小时 lease，按 token 过滤偏好。
- 原版 ZCode：服务端 HTTP 上报五类事件（question/approval/plan/task_completed/task_failed），走 agent-im 推送。

#### ⑭ 没有多设备写仲裁

- 现状：`internal/session/session.go:419 saveLocked` 是「读-改-写 + temp/rename」，只有**进程内 mutex**。
- 后果：如果按 paseo 路线做「独立 daemon 与桌面共享 `~/.cofellow`」，两端并发写同一会话 = last-write-wins，静默丢更新。
- paseo 的解法：单 daemon per home（`paseo.pid` 锁 + supervisor），**从根上避免并发写**；多客户端只是同一 daemon 的多条连接。
- 原版 ZCode 的解法：owner/lease/stale-run 做跨 host 命令路由，CLI `CommandInbox` 是唯一 FIFO。

**这是选型的关键分水岭**：要么「单 daemon 独占」（paseo 式，简单），要么「桌面 + 网关并存」（要给存储加 revision/lease，成本高一个量级）。

---

### 2.4 补充确认（第二轮代码审计新增，均已核实到行）

这些是前文未展开、但对手机场景同样致命的项：

| # | 问题 | 证据 | 手机场景后果 |
| --- | --- | --- | --- |
| ① | **终端 `?dir=/` 无约束** | `internal/web/workspace_helper.go:47-57` 直接采用绝对路径，不做工作区校验 | 任何能连上端口的客户端可开 `?dir=/` 的 root shell |
| ② | **CORS `*` + 零鉴权 = CSRF 面** | `server.go:221` | 任意网页可跨域驱动本机 Agent（浏览器允许带 `Authorization` 却没有校验，说明预留了入口未实现） |
| ③ | **`seat.go:164-168` 对 `startNow` 抛 "not implemented yet"** | `internal/agent/session/seat.go` | Bot adapter 的核心投递语义在 seat 层没落地，只有 service 层用「打断后仍按 Queue 提交」绕开 |
| ④ | **notable 流无 `id:`、无重放** | `handlers_notable.go:18-20,66-68` | 手机后台被杀后，"任务跑完/等审批"这段窗口的通知永久丢失 |
| ⑤ | **事件环永不按会话回收** | `events.go` 的 `h.sessions` 只增不删（`DropSession` `submit.go:358-374` 不清理 hub） | 长时间运行内存缓慢上涨；手机上万个会话后不可忽视 |
| ⑥ | **`CanStartAnother()` 实现了但无调用方** | `registry.go:14-39`；`web/server.go:84` 等全部传 0 | `maxRunning` 上限形同虚设，也没有"设备级并发视图" |
| ⑦ | **`CancelQueued` 有实现但无路由** | `service/submit.go:328-353`，仅 `internal/ui/composer_queue.go:60` 用 | 手机会话排队后**无法取消**（这是很常见的手机操作） |
| ⑧ | **Web 端无 unread 读写** | `internal/web` grep `unread` 0 命中；`Session.Unread` 已在 `session.go:26` | 手机侧"哪些会话有未读"无从同步，侧栏蓝点不可能有 |
| ⑨ | **文件树 / Git diff 是占位 UI** | `features/SidePane/SidePane.tsx:150-188` 两个 tab 静态空态；`api.getWorkspaceTree/getGitStatus` 定义了但**无组件调用** | 手机上想看 diff 完全没得看 |
| ⑩ | **提交/中断/重试/分叉绕过 service 直接写 store** | `PATCH /api/sessions/{id}` `handlers_session.go:200-289`、`POST .../model` `handlers_models.go:79-130`、`fork` `:441-515`、`/api/config` `handlers_config.go:25-35` | 与执行协程落盘互不串行，多端并发下更易覆盖 |
| ⑪ | **`Step.started` 事件前端注册了但后端没有** | `api.ts:466-481` 列了 `step.started`；`internal/core/types/events.go:27-51` 无该 Kind | 前端有一个永远收不到的空监听 |
| ⑫ | **IME 组合输入无保护** | `features/ChatInput/index.tsx:278` 只有 `onKeyDown Enter`，全仓 grep `composition` 0 命中 | 中日韩手机输入法选词时会误发送（手机端实际可用性缺陷） |
| ⑬ | **窄屏 SidePane / 终端抽屉无适配** | `chat.css:97-112` 固定 split；终端高度上限 800（`useAppStore.ts:236`） | 手机上 800px 可能超视口；SidePane 开启后无小屏策略 |
| ⑭ | **断线后 `isGenerating` 永久卡住** | 只有 `turn.finished` 才清（`useAppStore.ts:897-912`） | 手机错过终态事件 → 永远显示"生成中…"，且 Snapshot 无 `status` 无法自愈 |

---

## 3. 与 paseo 13 项清单的逐项打分

| # | paseo 最小能力 | CoFellow | 备注 |
| --- | --- | --- | --- |
| 1 | Daemon + 单实例锁 | 🟡 部分 | 有 `cmd/web` 但无 pid 锁；桌面不跑服务 |
| 2 | 共享协议包 + 显式握手 | 🔴 缺 | 无 `hello` / `server_info` / 能力协商 |
| 3 | WS 双向（请求响应 + 推送） | 🟡 部分 | 有 SSE + PTY WS，但「命令」走 REST、事件走 SSE，非单通道 |
| 4 | Relay + E2EE | 🔴 缺 | 完全没有 |
| 5 | 配对 + 鉴权 + 权限 | 🔴 缺 | **零鉴权**是硬阻断 |
| 6 | Directory 序列化同步 | 🟡 部分 | 有 REST 列表，无 `{generation, afterSeq}` |
| 7 | Timeline 流 + 权威 fetch + resume | 🟡 部分 | 有环重放，但 seq 跨轮失效、前端不读 seq |
| 8 | Prompt/控制 RPC + 幂等 | ✅ 有 | Submission + IdempotencyKey + Queue/StartNow |
| 9 | 审批路由 | ✅ 有 | requestID 路由 + Snapshot 带 pendingInteractions |
| 10 | 通知（presence + push） | 🟡 部分 | 有 notify 策略层，无 push、无 presence |
| 11 | 终端（进程外 + 重放） | 🟡 部分 | 有 PTY + 快照，但断开即回收、无进程外 |
| 12 | 移动端 UI | 🔴 缺 | 只有基础响应式，无两页壳/PWA/推送 |
| 13 | 辅助路径（Tailscale/host 路由） | 🔴 缺 | 无 |

**合计：完成 2、部分 6、缺失 5。**

---

## 4. 三条可选路线（含取舍）

### 路线 A：手机浏览器 + 本机 Web 服务 + 自建 relay（最接近 paseo，成本最低可行）

```text
桌面进程内启动 internal/web（127.0.0.1 + 随机端口）
        ↓  出站 WS
   relay（你的服务器，零知识转发）
        ↑  入站 WS
   手机浏览器（复用 web/src，加两页壳）
```

- 复用：全部 CLI/REST/SSE 协议、`service.Service`、`SessionSeat`、`notify` 策略
- 新增：`internal/remote` 包（offer/鉴权/relay 客户端/加密通道）、桌面接线、手机壳层
- 优点：改动面最小；`web/src` 现成，加两页壳即可；Go 侧 crypto 纯库齐备（`golang.org/x/crypto` 已在依赖，X25519 + ChaCha20-Poly1305 + HMAC 都有）
- 风险：手机浏览器后台必断（这是 Web 平台硬边界，paseo 自己也承认）；需要 PWA + 推送补足

### 路线 B：MyGo 原生 App（iOS/Android）

`~/VSCode/mygo` 已支持 `internal/mobile`（iOS/Android 原生 UI + WebView），并且**内置 `push` 插件（APNs/FCM）和 `background` 插件（BGTaskScheduler/WorkManager）**。

- 优点：后台保活、原生推送、系统导航/返回手势、无浏览器 UI 占空间 —— 正好补上路线 A 的三个硬缺陷
- 成本：需要 cgo（MyGo 的 `internal/mobile` 用了 `import "C"`），这与 CoFellow 的「绝对无 CGO」铁律冲突
- 解法：**把「无 CGO」约束限定在 `cmd/app` / `cmd/cli` / `cmd/web` 和服务端内核**；手机 App 是独立构建目标（`cmd/mobile`），可接受 cgo + Xcode/NDK
- 或者：手机端走「MyGo + WebView 壳」（`webview` 加载远程页面），UI 仍复用 `web/src`，只借原生层的推送/保活
- 参考：`~/VSCode/zcode-remote-app` 就是这个思路的实测版（Android WebView 壳 + 前台服务保活 + 超级岛常驻通知），只是它是被动适配原版页面

### 路线 C：Bot 接入（Telegram / 飞书）先跑通

`docs/kernel/gateway-multi-device-spec.md` 已经把这条路定得很细（Bot 独立会话、`startNow` 投递、交互卡片带 requestId、平台重投幂等）。

- 优点：不需要 UI、不需要 relay；TG 的 long-poll 走不通就换 webhook
- 缺点：聊天式交互体验远不如专用 App；能力受平台限制（大文件、富文本、权限审批）
- 定位：适合「不在电脑前时确认一下进度、答个审批」，不适合日常用

---

## 5. 建议分期

| 期 | 目标 | 必做项 | 验收 |
| --- | --- | --- | --- |
| **R0** | 先把门锁上 | ① 鉴权（token + 回环/远程分级）② 终端 `?dir` 加工作区约束 ③ WS `Origin`/`Host` 校验 ④ 端口随机化 + 只监听回环 | 未持 token 的请求一律 401；终端 WS 也校验；`?dir=/` 被拒 |
| **R1** | 局域网能用 | ⑤ 桌面内嵌 Web 服务 ⑥ 配对 offer（二维码 + 公钥）+ 手机 host registry ⑦ **修 Snapshot 审批卡结构不一致** ⑧ `seq` 改 epoch+seq 双键 ⑨ 前端 seq 校验 + 缺口 resync ⑩ 生命周期恢复钩子 + Snapshot `status` | 手机同 Wi-Fi 扫码即用；切后台 30 秒回来无丢帧；**冷启动能看到待审批卡**；换轮后游标不冲突；断线后 `isGenerating` 能自愈 |
| **R2** | 出门能用 | ⑪ relay 客户端 + 加密通道 ⑫ 快照字节预算 + 分页 ⑬ 任务列表序列化同步 + unread API ⑭ 事件持久化（events 表） | 手机 4G 连上桌面；长会话首屏 < 200KB；离线改动重连后一致；重启后仍有可重放窗口 |
| **R3** | 像个 App | ⑮ 手机两页壳层 ⑯ PWA + 推送（或走 MyGo 原生壳）⑰ 终端跨连接存活 ⑱ IME 保护 + 窄屏 SidePane/终端适配 ⑲ 取消排队路由 | 从桌面图标启动；切后台收到「任务完成」推送；终端命令跑完不被杀；中文输入不误发 |
| **R4** | 多设备/多工作区 | ⑳ 存储 revision/lease ㉑ remote workspace 身份键 ㉒ `Origin` 落盘与"谁打断"广播 | 两端并发写不丢更新；SSH workspace 可被手机访问 |

**R0 是绝对前置**：现在这套服务加上 `--host 0.0.0.0` 等于公开一台任意命令执行机器——
而且 `?dir=/` 让它连"只能在你工作区里跑命令"这层伪约束也没有。在 R0 之前不要做任何「让它能从外部访问」的工作。

---

## 6. 明确不建议做的事

1. **不要照抄 paseo 的 Noise 实现细节** —— 除非确实要和 paseo 互通。自己实现的话，用 `golang.org/x/crypto/nacl/box`（X25519 + XSalsa20-Poly1305）已经够，且在 Go 里是纯 Go、无 CGO。paseo 上 Noise NK 是因为它在 Node/浏览器两端都要跑且要防重放；你两端都是自己可控的。
2. **不要在 `internal/session` 加 revision/lease 之前做「桌面 + 独立 daemon 共享 `~/.cofellow`」** —— 这就是 gateway spec §6 警告的 last-write-wins。要么单 daemon（paseo 式），要么先补仲裁。
3. **不要把桌面链路（`desktop-continuous`）暴露给手机** —— 原版 ZCode 文档写得最清楚：手机网络抖动会出现「流断了但 UI 以为还在跑」。两条链路必须分开实现。
4. **不要复用 SSE 的 `Last-Event-ID` 做跨轮游标** —— 它现在是 `id: <seq>`，而 `seq` 换轮归零，语义上已经错了。要么改 `id:` 编码成 `epoch:seq`，要么换成 WS 单通道自己管游标。
5. **不要给手机另起 Agent / Host / 会话运行时** —— paseo 与原版都是「attach 到已有的」，另起一套就是第四套编排。

---

## 7. 关键源码索引

**CoFellow（现状）**
- `internal/agent/session/seat.go` — Delivery 枚举与准入；`:164-168` 对 running 状态下 `startNow` 抛 "not implemented yet"
- `internal/agent/service/service.go:109,145,166` — Subscribe / SubscribeNotable / Snapshot
- `internal/agent/service/service.go:149-155,186-242` — PendingInteraction 结构（与前端扁平结构不一致）
- `internal/agent/service/events.go:15,145` — ringCap=512、轮内 seq 语义、sessions 只增不删
- `internal/agent/service/submit.go:358-374` — DropSession 不清理 hub
- `internal/agent/service/submit.go:328-353` — CancelQueued 有实现但无路由
- `internal/web/server.go:223` — CORS 声明 Authorization 但不校验
- `internal/web/handlers_terminal.go:19` — `Handshake: return nil`
- `internal/web/handlers_terminal.go:56` — `defer termSess.Close()`（断开即回收 PTY）
- `internal/web/workspace_helper.go:47-57` — `?dir` 绝对路径直接采用，无工作区约束
- `internal/web/handlers_events.go:82` — `id: <seq>` SSE 帧
- `internal/web/handlers_notable.go:18-20,66-68` — notable 流无 id、无重放
- `internal/web/handlers_session.go:200-289,441-515`、`handlers_models.go:79-130`、`handlers_config.go:25-35` — 绕过 service 直接写 store
- `web/src/store/useAppStore.ts:723` — `handleIncomingEvent` 不读 seq
- `web/src/store/useAppStore.ts:897-912` — 只有 turn.finished 才清 isGenerating
- `web/src/services/api.ts:445-500` — SSE 订阅，无 seq 校验
- `web/src/types/index.ts:81-101` vs `service.go:149-155` — 审批卡前后端结构不一致
- `web/src/features/SidePane/SidePane.tsx:150-188` — 文件树/Git diff 是静态占位
- `web/src/features/ChatInput/index.tsx:278` — 无 isComposing 保护
- `internal/session/session.go:419` — `saveLocked` 仅进程内 mutex
- `internal/session/sqlite_store.go:366-397` — 每次保存全量 DELETE + 重插所有消息

**paseo（对标）**
- `packages/server/src/server/pairing-offer.ts` — offer v2 生成
- `packages/server/src/server/connection-offer.ts` — 公钥放 URL fragment
- `packages/server/src/server/auth.ts` — bcrypt + bearer + WS subprotocol
- `packages/server/src/server/local-credential.ts` — 0600 随机回环凭据
- `packages/relay/src/secure-channel.ts` — 两种加密模式与协商
- `packages/protocol/src/messages.ts` — `hello` / `server_info` / features
- `docs/timeline-sync.md` — live stream + authoritative fetch + 分页恢复
- `docs/permissions.md` — 9 种语义权限 + 衰减
- `packages/server/src/server/push/` — Expo push + 48h token lease
- `docs/terminal-worker.md` — PTY 在进程外，跨 daemon 重启

**原版 ZCode（中文，最贴近你的场景）**
- `docs/web-remote-control/web-remote-control-architecture.md` — 全链路与能力边界
- `docs/web-remote-control/relay-v2-pairing.md` — 一次性 token / 心跳 / 状态机
- `docs/web-remote-control/task-realtime-sync.md` — 两条链路分离、resync flight
- `docs/web-remote-control-task-command-queue.md` — 跨端权威 FIFO
- `docs/web-remote-control/snapshot-byte-budget.md` — 200KB 首屏预算
- `docs/web-remote-control/mobile-stability-analysis.md` — 手机浏览器的硬边界（**必读**）
- `docs/ui/ui-reference/08-web-mobile.md` — 两页壳层线框（注意：描述的是原版 React 实现，非 CoFellow 现状）
