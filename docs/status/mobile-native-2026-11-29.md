# 原生手机客户端：可用性结论、设备准入鉴权与进展

> 日期：2026-11-29（初版同日更新：IME 问题已定位并解决）
> 状态：**输入可用（含中文输入法）；设备准入鉴权已实现**
> 前置：`layering-refactor-2026-11-29.md`（目录分层）、`android-app-2026-11-28.md`（WebView 版）

---

## 0. 结论先行

| 问题 | 答案 |
|---|---|
| 输入法能用吗？ | **能用。** 键盘正常弹出，拼音输入法（中文）实测可用 |
| 现在能用吗？ | 能用，见下面的「怎么测」 |
| 之前为什么不通？ | 是我在模拟器上 `input tap` 点错了坐标，不是代码问题 |

---

## 1. IME 问题的真相

### 1.1 曾经的误判

排查过程中一度认为「自绘输入框拿不到 IME 焦点」，并列出九条已排除的假设。
**那个结论是错的**，代价是多花了不少时间。

### 1.2 实际原因

`adb shell input tap X Y` 用的是**物理像素**，而我的布局按 DIP 计算。
这台模拟器 `wm density = 480`，即 1 DIP = 3 像素：

- 输入框在 DIP 坐标 `Y:144..192`（由无头 tester 的 `Find` 打印得出）；
- 对应像素 `Y:432..576`；
- 我却一直在点 `Y:355` —— 那是**标题文字**的位置。

点标题自然没有焦点，`inputType` 就是 `0x0`。这不是程序缺陷，是点错了地方。

### 1.3 正确的排查方法

真机盲试很慢。**用 mygo 的 `ui.NewTester` 在本机无头复现**只要零点几秒：

```go
tt := ui.NewTesterWith(app.View, 400, 800, ui.TesterOptions{Dark: true})
tt.Frame()
if err := tt.Click("配对链接"); err != nil { ... }  // 按标签点击，不猜坐标
tt.Type("hello")
// 断言 app.pairingInput == "hello"
```

`internal/chat/android/ime_test.go` 就是这条用例，它现在**长期看住**输入链路。

### 1.4 顺带修掉的真实易用性问题

- 输入框加了 `Label`：屏幕阅读器与无头测试都能定位它；
- 输入框显式 `Height(52)`：默认行高太小，手指容易点偏；
- 加了「从剪贴板粘贴」按钮：手机配对最自然的方式是粘贴，
  手打一条 43 字符的 capability 链接不现实。

---

## 2. 设备准入鉴权（你提的「首次连接 PC 端同意」）

### 2.1 为什么值得做

原设计里 **capability 是唯一凭据**：知道串就等于拿到控制权。
而串可能泄露——截图、日志、剪贴板、转发的聊天记录。
泄露之后桌面无法分辨「本人」与「捡到串的人」。

准入机制把两件事分开：

- **知道串** → 能发出请求；
- **被允许** → 请求才会被转发进桌面。

### 2.2 数据模型

`internal/remote/capability.go` 的 `Device` 增加三个字段：

| 字段 | 含义 |
|---|---|
| `Approved` | 是否已在本机被批准 |
| `ApprovedAt` | 批准时间 |
| `ApprovedFrom` | 批准时的来源（仅展示） |

判定统一走 `Device.IsApproved()`，它同时接受：

- `Approved == true`；
- **或者** `CreatedAt` 早于 `ApprovalCutover`（2026-11-29）。

第二条是**升级兼容**：没有它，升级的那一刻所有在用手机都会被锁在门外。

### 2.3 链路

```text
手机请求 → 网关 /c/<cap>/…
              │
              ├─ lookupAgentState(cap)  ── ac == nil      → 404（不透露串是否存在）
              │                          ── pending == true → 403 + device-pending-approval
              │                          ── 否则             → 转发进桌面
              │
桌面 register 帧上报 Pending ── 用户在桌面点「允许」
                                  │
                                  └─ Controller.ApproveDevice → 重启隧道 → 重新 register
```

### 2.4 三个关键决定

**① 上报「未批准」而不是「已批准」。**
字段是 `Pending bool`。旧版桌面不发这个字段，缺省 `false` 即视为已批准——
升级网关不会打断还在跑旧版桌面的用户。

**② 403 与 404 的分工。**
- 404：这个 capability 没有任何桌面声明——不告诉扫描者「串存在」；
- 403：设备**已证明持有有效串**，只是没被批准。此时隐藏「串存在」已无意义，
  而用户真正需要的是「去电脑上点允许」这条指引。

**③ 批准要重启隧道。**
网关的 register 帧是全量声明，只有重连才会把 `Pending` 从 true 变成 false。
不重启的话，手机会一直收到 403 直到隧道自然重连——那可能几小时之后。

### 2.5 两端的界面

| 端 | 表现 |
|---|---|
| 桌面 | 设备行标题下多一行「等待你允许 · 允许后才能控制这台电脑」，右侧是 Primary 变体的「允许」按钮 |
| 手机 | 列表页整屏显示「等待你允许」+ 操作指引 + 「我已允许，重新检查」按钮 |

手机的识别靠 `api.IsPendingApproval(err)`：它认 403 或
`code == "device-pending-approval"`，据此切到待批准界面而不是普通错误页。

### 2.6 测试

| 测试 | 钉住的行为 |
|---|---|
| `remote.TestNewDeviceIsPendingApproval` | 新设备默认未批准 |
| `remote.TestLegacyDeviceIsApproved` | 分界时间前的设备视为已批准（升级兼容） |
| `remote.TestApproveIsIdempotent` | 重复批准保留首次时间与来源 |
| `remote.TestApprovedDeviceStaysApprovedAfterRotate` | 轮换串不撤销批准 |
| `gateway.TestGatewayBlocksPendingDevice` | 未批准设备的请求**到不了桌面**（同时断言桌面收到 0 次） |
| `gateway.TestGatewayAllowsApprovedDevice` | 已批准设备照常转发（防止「一律 403」也能过测试） |
| `gateway.TestGatewayUnknownCapabilityStill404` | 未知串仍 404，且不带待批准头 |
| `api.TestIsPendingApproval` / `TestIsNotPendingApprovalForOtherErrors` | 手机端识别与不误判 |

---

## 3. 怎么测（给你）

### 3.1 出包

```bash
make mobile-native     # → dist-mobile-native/android/cofellow-native-0.1.0.apk
```

### 3.2 局域网直连（最快）

1. 电脑上跑桌面端（或 `make web` 后跑 `dist/cofellow-web`）；
2. 手机与电脑同一网段；
3. 手机上打开 App → 点「从剪贴板粘贴」或手输 `http://<电脑IP>:5735` → 「连接」。

> 直连**不经过网关**，因此没有准入鉴权——鉴权只在走网关时生效。
> 这是因为直连时凭据就是「能访问到那台机器的网络」，网关无从介入。

### 3.3 经网关（会触发准入流程）

1. 电脑上开启「手机访问」；
2. 如果这台电脑上已经有**分界时间之前**配对的旧设备，它被**自动视为已批准**
   （升级兼容，见 §2.2），扫码不会触发准入。要看到准入流程，先在
   「已配对设备」里点「添加一台设备」——二维码会自动切到这台新设备；
3. 手机粘贴新链接 → 连接；
4. **首次会看到「等待你允许」**；
5. 电脑上 CoFellow →「手机访问」→ 找到那台设备 → 点「允许」；
6. 手机点「我已允许，重新检查」→ 进入会话列表。

### 3.4 一个真机特性：首次点击可能只激活窗口

在这台模拟器（Pixel 10 Pro / API 37 / swiftshader）上实测到一个规律：

> **App 启动后的第一次点击只让窗口获得焦点，不会传给自绘元素。**
> 表现为「点输入框没反应、键盘不弹」；先点一下任意按钮（如「从剪贴板粘贴」），
> 再点输入框就正常。

这与 mygo 的 `surface.back()` 把返回键转成按键事件的机制同源——
Android 宿主的 SurfaceView 需要先拿到窗口焦点。**不是本项目的缺陷**，
但首次使用的观感不好，值得在上游确认是否可改为启动即请求焦点。

手动测试时若遇到「点输入框没反应」，先点一下旁边的按钮即可。

---

## 4. 已交付清单

| 层 | 包 | 测试 |
|---|---|---|
| 连接 | `internal/mobile/api` | 17 个用例（HTTP、SSE、错误码） |
| 状态 | `internal/chat/android` | 17 个用例（含 IME 回归、返回键） |
| 界面 | `internal/chat/android` | 手工验证（配对/列表/聊天/待批准） |
| 入口 | `cmd/mobile-native` | APK 构建 |
| 鉴权 | `internal/remote` + `internal/gateway` + `internal/remotehost` | 8 个用例 |
| 链接容错 | `internal/mobile/link` | 含「键盘插入空格」的容错用例 |

依赖边界：`cmd/mobile-native` 的内部依赖 8 个包，不含 `internal/ui`、
`internal/agent`、`internal/core/*`——原生端不背桌面外壳。

---

## 5. 已知限制

1. **网关 WS 直通仍是 501**（`internal/gateway/phone.go`）——终端用不了；SSE 不受影响。
2. **网关可丢 SSE 分片**（`pendingRequest.ch` 容量 8、满即丢）——弱网下可能掉字。
3. **`SeqSink` 换轮归零**：续订必须按 `(turnID, seq)`，不能假设会话级单调。
4. **历史无分页**：`Snapshot` 一次返回全部消息，长会话在手机上是几 MB JSON。
5. **APK 65.6MB**：大头是 `chat/view` 的数学字体与 Mermaid；
   只含一个输入框的探针包是 33MB，说明可裁，但要改 `chat/view` 的接口。
6. **待批准的设备不会主动出现在桌面列表里**：必须先由手机发起一次请求，
   桌面才知道有这么一台设备。要做「手机一发起就推送提醒」需要网关向桌面
   发一个事件帧，本轮没做。

---

## 6. 当晚发现并修复的三个缺陷（2026-11-29 晚）

真机联调时暴露了三件「功能看起来实现了，实际没跑起来」的问题。
它们的共同点是：**单测与本地假服务都是绿的**，因为每个组件单独看都对，
错在跨组件的时序与来源。

### 6.1 「网关离线」：旧隧道的断开回调覆盖了新隧道

`RestartTunnel`（轮换凭据、改网关、批准设备都会调它）先 cancel 旧隧道再起新的。
旧隧道的 goroutine 晚一拍退出，它的 `defer setConnected(false)` 落在了一个
**已经由新隧道置 true** 的 Manager 上。之后没有任何事件会把它改回来。

- 现象：手机能正常用（请求经网关转发成功），桌面红字「网关离线」；
- 修法：`Manager.connStateHook(tunnel)` 让回调带上身份，只有当前隧道的状态才作数；
- 测试：`remotehost.TestManager_IgnoresStaleTunnelConnState`。

### 6.2 取消不断连：`cancel()` 关不掉已建立的 WebSocket

`websocket.Dialer.DialContext` 的 ctx 只在**握手**期间生效。握手成功后再 cancel
不会关闭 socket，`ReadMessage` 会一直阻塞（直到 60 秒读超时）。于是
Stop / RestartTunnel 之后旧隧道仍在转发、仍会回写状态。

- 修法：`context.AfterFunc(ctx, func() { conn.Close() })`；
- 测试：`remote.TestTunnelRunStopsWhenContextCancelled`（去掉修法后会卡满 2 秒超时）。

### 6.3 「从未连接」：LastSeenAt 没有任何写入方

`Device.LastSeenAt` 的注释写着「由桌面在收到网关 connected 事件时回写」，
但网关从来没有发过这种事件，`TouchDevice` 也**没有任何调用点**。

- 修法：网关在 `http.request` 帧里带上 `deviceId`（它从 register 的能力表反查），
  桌面收到请求时回调 `Controller.touchDevice` 回写，按 30 秒节流落盘；
- 兼容：旧网关不发这个字段 → 空值跳过，不影响转发；
  旧桌面不认识这个字段 → JSON 忽略，不影响网关；
- 测试：`gateway.TestGateway_ForwardedRequestCarriesDeviceID`、
  `remotehost.TestControllerTouchDeviceUpdatesLastSeen`；
- **部署要求**：这一条需要桌面与网关**都**升级。只升桌面时「最后活跃」仍不更新。

### 6.4 顺带补上的入口：设置页「添加一台设备」

准入流程此前没有可达入口：已有设备都创建于分界时间之前（自动批准），
轮换又按设计不撤销批准（`TestApprovedDeviceStaysApprovedAfterRotate`），
所以单设备用户永远看不到「允许」。

新增 `Controller.AddDevice` + 设置页「添加一台设备」按钮：
新设备从未批准开始，隧道立刻重连把它声明给网关（否则新链接在网关侧是 404），
二维码自动切到这台设备（`pairingTarget`：优等待批准，其次最新）。

### 6.5 手机端界面打磨

- 列表：自绘单行标题（长标题不再折成两三行）、项目首字头像、
  置顶/未读标记、行间分隔线、会话计数；
- 聊天：消息流贴底跟随（`ScrollState` 的推荐写法，用户上翻即停止跟随）、
  等待首个增量时显示「正在回复…」、历史加载失败横幅；
- 输入区：占位文案与 Primary 变体的发送按钮。

### 6.6 附带：endpoint.json 可能被上一个进程删掉

桌面重启时旧进程的 `deferred Shutdown` 可能晚于新进程的 `Start`。
`removeEndpoint` 原来无条件删除，于是新进程刚写好的发现文件被旧进程删掉
（现场：远控开着、隧道在跑，`~/.cofellow/endpoint.json` 却不存在）。

修法：按 `Endpoint.PID` 判归属，只删自己写的那个。
测试：`remotehost.TestRemoveEndpointKeepsOtherProcessesFile`。
