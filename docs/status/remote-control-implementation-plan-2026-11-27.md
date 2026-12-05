# CoFellow 手机远控实施计划（网关 + 桌面 GUI + MyGo 移动端）

> 日期：2026-11-27 ｜ 仓库：`CoFellow`（Go + React web）
> 域名：`cofellow-gateway.your-domain.example`（用户自有服务器）
> 前置调研：[remote-control-gap-analysis-2026-11-27.md](remote-control-gap-analysis-2026-11-27.md)
>
> 本文是**实施计划**，不是已完成记录。所有涉及 mygo 能力的论断均已核实到源码行，见 §7「能力核实清单」。

---

## 0. 决策摘要（按用户已确认的方向）

| 决策 | 结论 |
| --- | --- |
| 鉴权模式 | **不做账号体系**；用「路径内随机串（Capability URL）」作为唯一凭据 |
| 网关 | 自建，域名 `cofellow-gateway.your-domain.example`，Go 实现，与 CoFellow 同仓 |
| 移动端 | **MyGo 原生 App**（`internal/mobile`），不是 paseo/RN，不基于第三方壳 |
| 移动端 UI | **WebView 加载 CoFellow web**（复用现有 React），原生层只做「外壳 + 设备能力」 |
| 不用 paseo 安卓端 | 协议不兼容（915 个 z.object / 437 个消息 schema vs CoFellow 的 REST+SSE） |
| 不用 zcode-remote-app | 第三方工具，不采用 |

**一句话架构**：

```
手机 MyGo App  ──WSS──>  cofellow-gateway.your-domain.example  ──WS──>  桌面 CoFellow（出站长连）
  (WebView)                  (Go, 你自己的服务器)              (内嵌 web server, 只监听回环)
```

网关不解析业务，只按能力串配对转发（抄 paseo 的三条帧契约）。

---

## 1. 为什么「路径内随机串」可行，以及它的正确形态

### 1.1 不设账号，凭据就是 URL 本身

```
wss://cofellow-gateway.your-domain.example/c/<capability>/ws
https://cofellow-gateway.your-domain.example/c/<capability>/
```

- `<capability>` = 32 字节 crypto-random 的 base64url（43 字符）
- 谁持有这个 URL 谁就能控制这台桌面 —— 这是 **Capability URL** 模型，paseo 的配对链接本质相同
- 桌面生成 → 二维码/链接 → 手机扫码保存 → 手机永久带着它连

### 1.2 但它有几个必须明确处理的点

| 风险 | 处理 |
| --- | --- |
| **URL 进浏览器历史/Referer/日志** | 手机端用原生 App（不会把 URL 发给第三方）；网关**不记录**含 capability 的路径（日志打码） |
| **代理/中间件日志** | Nginx access log 对 `/c/` 打码或关闭；网关自己也不落盘 |
| **一台设备串泄露 = 立即失守** | 桌面 GUI 提供「重新生成」按钮，旧串立刻失效（网关保持世代号） |
| **多设备** | 每个设备一个独立 capability，可单独吊销 |
| **能力串在 WebSocket query 里** | 浏览器 WS 不能设自定义 header，所以**路径带 capability 是唯一可行形态**（Sub-protocol 也可，但 URL 更直观） |

> ⚠️ **不要**把 capability 放 query（`?token=`）：query 更容易进 Referer 与各种日志；路径段配合网关精确匹配更可控。
> 更正：paseo 把公钥放 URL **fragment**（`#offer=`），那是为了不发给服务器；你的场景相反——网关**必须看到** capability 才能路由，所以只能放路径。fragment 在服务端根本收不到。

### 1.3 与 paseo 的关键差异（务必理解）

| 维度 | paseo | 本方案 |
| --- | --- | --- |
| 中继层鉴权 | **无**（URL 只有 `serverId`+`role`） | **有**（capability 即路由键 + 授权键） |
| 机密性 | 端到端 Noise NK 加密 | **靠 TLS**（`wss://` + Let's Encrypt 证书）；网关能看到明文 |
| 信任锚 | 二维码里的 daemon 公钥 | capability 串本身 |
| 网关能否读内容 | 不能（零知识） | **能**（这是简化换来的代价） |

**这个取舍是合理的**：paseo 的 relay 是公共基础设施、不可信；你的网关是自己服务器、可信。用 TLS 把链路保护住就够了，不需要 Noise。

**但如果以后要开放给他人用**，必须补 E2EE —— 那时再参考 `packages/relay/src/secure-channel.ts`。

---

## 2. 组件拆分与目录规划

```
CoFellow/
├── cmd/
│   ├── app/           # 桌面 GUI（mygo）— 新增「手机访问」UI
│   ├── web/           # 独立 web 服务（现状）
│   ├── gateway/       # 【新】网关二进制
│   └── mobile/        # 【新】MyGo 手机 App（cgo 构建目标）
├── internal/
│   ├── web/           # 现状：REST + SSE
│   ├── gateway/       # 【新】网关：capability 路由 + WS 配对转发
│   ├── remote/        # 【新】capability 生成/存储/轮换 + 设备表
│   └── mobile/        # 【新】手机 App 的非 UI 逻辑（连接状态、存储）
└── docs/status/
    └── remote-control-implementation-plan-2026-11-27.md  ← 本文
```

### 2.1 为什么网关独立进程

| 理由 | 说明 |
| --- | --- |
| 桌面不开入站端口 | 桌面只**出站**连网关，家里路由器不用动 |
| 桌面可移动 | 笔记本换网络/换咖啡厅 WiFi，网关仍能转发 |
| 部署简单 | 服务器上只跑一个静态二进制 + Nginx |
| 复用 paseo 契约 | 三条帧的配对模型已在生产验证过 |

---

## 3. 网关设计

### 3.1 进程模型

```
┌─────────────────────────────────────────────────────┐
│  手机 MyGo App                      桌面 CoFellow    │
│       │                                  │          │
│       │ WSS /c/<cap>/ws                   │ WS /agent/ws (出站)
│       ▼                                  ▼          │
│  ┌──────────────────────────────────────────────┐   │
│  │        cofellow-gateway (Go)                  │   │
│  │  capability 表 · 控制连接表 · 数据连接配对       │   │
│  └──────────────────────────────────────────────┘   │
│       ▲                                  ▲          │
│       │ HTTPS /c/<cap>/ (静态 web)        │          │
│       └──────────── Nginx (TLS) ──────────┘          │
└─────────────────────────────────────────────────────┘
```

### 3.2 三条帧的配对契约（抄 paseo `relay-transport.ts:42-44`）

网关 → 桌面（控制连接上推送）：

```jsonc
{ "type": "sync",         "connections": ["c1","c2"] }  // 桌面重连后补发当前所有手机连接
{ "type": "connected",    "connectionId": "c1", "deviceId": "dev_xxx" }
{ "type": "disconnected", "connectionId": "c1" }
```

桌面 ← 网关（数据连接建立）：

```text
桌面收到 "connected" → 用同一 capability 再开一条 role=server&connectionId=c1 的数据连接
网关收到角色匹配 → 双向字节转发，不解析
```

### 3.3 端点清单

| 端点 | 角色 | 用途 |
| --- | --- | --- |
| `GET /c/<cap>/` | 手机 | 静态前端（可反代到桌面，或网关本地 embed） |
| `GET /c/<cap>/api/*` | 手机 | REST 透传（HTTP 反代到桌面） |
| `GET /c/<cap>/ws` | 手机 | 手机侧数据连接（WS 配对） |
| `WS /agent` | 桌面 | 桌面控制连接（出站，长期保持） |
| `WS /agent?connectionId=c1` | 桌面 | 桌面数据连接 |
| `GET /healthz` | 运维 | 健康检查（无 capability，返回 `{ok, agents, version}`） |

### 3.4 网关侧数据结构

```go
type Capability struct {
    Token       string     // base64url 43 chars
    DeviceID    string     // dev_<8>
    Label       string     // "Pixel 9" 等，手机自己上报
    Generation  uint64     // 轮换世代，旧世代立即失效
    CreatedAt   time.Time
    LastSeenAt  time.Time
}

type AgentConn struct {
    Capability  string
    Control     *websocket.Conn            // /agent 控制连接
    DataByID    map[string]*websocket.Conn // connectionId -> /agent?connectionId
    LastPongAt  time.Time
}
```

> 能力串的权威在**桌面**（`~/.cofellow/remote.json` 0600），网关只持有内存副本 + 可选的磁盘快照。
> 理由：桌面是唯一能「生成新串/吊销」的地方；网关重启后靠桌面控制连接重新上报恢复。

### 3.5 心跳与重连（常量照 paseo）

| 项 | 值 | 来源 |
|---|---|---|
| 桌面控制连接心跳 | 10s ping，30s 无 pong 判 stale → 重连 | paseo `CONTROL_*` |
| 控制连接 ready 超时 | 8s | 同上 |
| 重连退避 | `min(30s, 1s × attempt)` | 同上 |
| 手机数据连接空闲超时 | 90s（手机弱网容忍更长） | 自定 |
| 网关 → 桌面 `sync` | 控制连接每次重连后立即发 | paseo |

---

## 4. 桌面 GUI 设计（连接信息生成与展示）

### 4.1 新增入口

`internal/ui` 设置页新增一个分组（对齐现有 `SettingsNavGroups` 风格）：

```text
设置 → 常规
  └─ 手机访问（远程控制）
       ├─ [开关] 允许手机连接
       ├─ 网关地址：cofellow-gateway.your-domain.example      [状态: ● 已连接]
       ├─ [二维码 256×256]        [复制链接]
       ├─ 已配对设备
       │    ├─ dev_a1b2  Pixel 9        最后活跃 2 分钟前   [吊销]
       │    └─ dev_c3d4  iPad          最后活跃 昨天        [吊销]
       └─ [重新生成全部]（二次确认）
```

### 4.2 二维码渲染（mygo 原生）

已核实可用：

```go
// internal/ui/remote_qr.go
src, err := ui.DecodeImage(qrPNG)   // ui/widgets.go:569
ui.Image(c, src).Size(256, 256)     // ui/api_gen.go:1670
```

二维码生成：用纯 Go 库（**不能引 CGO**）。推荐 `github.com/skip2/go-qrcode`（纯 Go，无依赖）或 `rsc.io/qr`（已在 `go.sum` 里作为间接依赖，可直接提为直接依赖）。

> `AGENTS.md` 铁律 1 要求 `CGO_ENABLED=0 go build ./...`，两个库都满足。

### 4.3 桌面侧接线

```
cmd/app/main.go
  ├─ 启动时若 config.Remote.Enabled：起 internal/web（127.0.0.1 + 随机端口，写 ~/.cofellow/endpoint.json）
  ├─ 起 gateway 客户端（internal/remote/agentclient）→ 连 wss://cofellow-gateway.your-domain.example/agent
  ├─ 注册 tray 菜单项「手机访问」
  └─ 把 capability 变更事件通过 win.Update 派发到 UI（铁律 5）
```

**关键约束**：`internal/web` 必须只监听 `127.0.0.1`，端口随机（避免冲突），地址写进 `endpoint.json` 让网关客户端读。

### 4.4 配置文件

`~/.cofellow/remote.json`（0600）：

```json
{
  "enabled": true,
  "gateway": "wss://cofellow-gateway.your-domain.example/agent",
  "devices": [
    {
      "deviceId": "dev_a1b2c3d4",
      "label": "Pixel 9",
      "capability": "<43字符>",
      "generation": 1,
      "createdAt": "2026-11-27T10:00:00Z",
      "lastSeenAt": "2026-11-27T10:05:00Z"
    }
  ]
}
```

> 与 `config.json` 分文件！`config.json` 会被用户/插件频繁改写（热更新监听），
> 而 capability 是敏感凭据，混在一起会让热更新与轮换互相干扰（settings-spec §13）。

---

## 5. 手机 App 设计（MyGo）

### 5.1 为什么是「WebView 壳 + 原生能力」，不是纯原生 UI

| 需求 | 纯原生 UI | WebView 壳 |
|---|---|---|
| 复用现有 `web/src` 全部功能 | ❌ 要重写整个 React 前端 | ✅ 直接加载 |
| 后台保活 / 推送 | ✅ | ✅（原生层做） |
| 开发成本 | 极高（第二套 UI） | 低（只做外壳） |

**结论：WebView 为内容主体，原生只做四件事**（推送、保活、存储、扫码）。

### 5.2 App 结构

```go
// cmd/mobile/main.go
package main

import (
    "github.com/egoist/mygo"
    "github.com/egoist/mygo/ui"
    "github.com/egoist/mygo/plugins/push"
    "github.com/egoist/mygo/plugins/background"
    "github.com/egoist/mygo/plugins/imagepicker"
    "github.com/egoist/mygo/plugins/preferences"
)

func main() {
    mygo.KeepState(&app{})     // 热重载保状态
    mygo.App.WhenReady(func() {
        a := restore()
        if a.Capability == "" {
            a.showPairing()     // 原生配对页（扫码）
        } else {
            a.openWebView()     // 直接进 WebView
        }
    })
    mygo.App.Run()
}
```

### 5.3 三个页面

| 页面 | 实现 | 内容 |
|---|---|---|
| **配对页** | MyGo 原生 UI（`ui`） | 「扫码配对」+「粘贴链接」+ 已保存设备列表 |
| **主页面** | `mygo.NewWindow(WindowOptions{URL: "https://cofellow-gateway.your-domain.example/c/<cap>/"})` | CoFellow web |
| **设置** | 原生 UI | 网关地址、重连、清缓存、退出 |

已核实：`WindowOptions.URL` 可加载远程页面（`window.go:72-75`，注释明确写 "URL is loaded right after the window is created"，且 `https://mail.example.com` 的示例在 `docs/app.md:519`）。

### 5.4 扫码

`plugins/imagepicker` 提供系统相机，但**不内置二维码解码**。两条路：

| 方案 | 做法 | 取舍 |
|---|---|---|
| A | WebView 里用 JS 的 `BarcodeDetector`（Chrome/WebKit 支持不一） | 零原生代码，兼容性差 |
| B | 写 native module（iOS `AVCaptureMetadataOutput` / Android ML Kit） | 兼容好，要写 Swift+Kotlin |

**建议 B**，用 mygo 的 `mygo native new -lang swift,kotlin qr` 生成骨架（`docs/native-modules.md:871`）。这部分参考 `~/VSCode/zcode-remote-app` 的 `RemoteControlUrlPolicy` 思路，但**代码自己写**（不复制该仓库）。

### 5.5 凭据存储

```go
mygo.Secrets.Set("cofellow.capability", []byte(capability))
```

已核实：`secrets.go:19-27` —— iOS 走 Keychain，Android 走 Keystore 加密的应用存储（`docs/mobile/README.md`「Secrets go to the Keychain on iOS...」）。

> **不要**用 `preferences` 存 capability —— 它是明文 JSON 文件（`plugins/preferences/preferences.go:3-10` 明确写「For secrets use mygo.Secrets」）。

### 5.6 推送与保活

| 能力 | 插件 | 触发点 |
|---|---|---|
| 推送 | `plugins/push`（APNs / FCM） | 桌面侧事件 → 网关 → 推送服务 → 手机 |
| 后台刷新 | `plugins/background`（BGTaskScheduler / WorkManager） | 定时拉一次「是否有待审批」（兜底） |

**推送链路必须新增**：CoFellow 现在只有桌面通知（`internal/notify`）与浏览器 Notification API，**没有 APNs/FCM**。

最小实现：
```
桌面 internal/notify 现有策略层（已可表驱动测试）
    ↓ 新增一个 Sender 实现
网关（或桌面直连）→ POST https://exp.host 或 APNs/FCM 直连
```

> 简化建议：**先不做推送**（R3），手机切前台时靠 SSE 恢复即可。推送是体验增量，不影响「能用」。

### 5.7 iOS ATS 注意

`cmd/mygo/ios.go:201-204` 只在 **debug + 真机** 加 `NSAllowsLocalNetworking`。Release 构建默认严格 ATS。

**你的方案正好规避**：`https://cofellow-gateway.your-domain.example` 是真 HTTPS（Let's Encrypt 证书），不需要 ATS 豁免。
如果开发期要连局域网 IP，需在 `mygo.json` 的 `ios.infoPlist` 里加：

```json
{ "ios": { "infoPlist": { "NSAppTransportSecurity": { "NSAllowsLocalNetworking": true } } } }
```

---

## 6. Web 端需要补的最小改动

你说「web 端应该非常初始」——准确。现状：6 个视图能跑，但**手机远控必需的几项是空的**。按必需程度排：

### 6.1 必须在 R1 之前修（否则移动端等于半残）

| # | 问题 | 文件 | 改动 |
|---|---|---|---|
| W1 | **Snapshot 审批卡结构不一致** | `web/src/types/index.ts:81-101` vs `internal/agent/service/service.go:149-155` | 前端加字段映射（最小改动）；冷启动才能看到待审批 |
| W2 | **前端不读 `seq`** | `web/src/store/useAppStore.ts:723` | 维护 `lastSeq`，丢弃 `seq <= lastSeq`；这是弱网去重的前提 |
| W3 | **断线后 `isGenerating` 永久卡住** | `useAppStore.ts:897-912` | Snapshot 加 `status`，前端据此清状态 |
| W4 | **无生命周期恢复** | `web/src` 全仓 0 命中 | 挂 `visibilitychange`/`pageshow`/`online` → 重建 SSE |
| W5 | **IME 组合输入误发送** | `features/ChatInput/index.tsx:278` | 加 `e.nativeEvent.isComposing` 判断 |

### 6.2 移动端体验需要（R3）

| # | 问题 | 改动 |
|---|---|---|
| W6 | 无两页壳（首页/聊天） | 新增 `MobileShell.tsx`：`home` / `chat` 两页 + `history.state` 记录 |
| W7 | 窄屏 SidePane / 终端抽屉无适配 | `chat.css:97-112` 加 `<900` 分支；终端高度用 `dvh` |
| W8 | 无连接状态横幅 | store 加 `connectionState: "connected"\|"reconnecting"\|"offline"` |
| W9 | 无 unread API | 后端 `internal/web` 加 `?unread=`；前端侧栏蓝点 |
| W10 | 文件树 / Git diff 是占位 | `SidePane.tsx:150-188` 接 `api.getWorkspaceTree/getGitStatus` |

### 6.3 明确**不改**的

- 现有 6 个视图的业务逻辑（Settings / Automations / PluginMarket / Memory / Usage）—— 手机端可隐藏入口，不必重写（参考原版 ZCode 的裁剪：远控不承载 Automations / 插件市场）
- 现有 REST 契约 —— 网关只是透传，不改语义

---

## 7. 分期实施计划

### R1：网关 + 桌面宿主（**后端完成，本机联调已通过 2026-11-27**）

**目标**：手机经网关加载 CoFellow 页面，能看会话、发消息、收流式回复。

| 步骤 | 交付物 | 状态 |
|---|---|---|
| R1.1 | `internal/remote/capability.go` — 生成/存储/轮换/吊销（`remote.json` 0600） | ✅ 18 单测 |
| R1.2 | `internal/remote/tunnel_proto.go` + `tunnel_client.go` — 隧道帧协议与桌面出站客户端 | ✅ |
| R1.3 | `internal/gateway/` — capability 路由 + 隧道配对转发 + HTTP/SSE 代理 | ✅ 7 集成测试 |
| R1.4 | `cmd/gateway/main.go` — 网关二进制（10 MB，纯 Go） | ✅ |
| R1.5 | `internal/remotehost/` — 内嵌 web 生命周期 + 随机端口 + endpoint.json + 隧道管理 | ✅ 11 单测 |
| R1.5b | `cmd/remote/main.go` — 无 GUI 桌面远控宿主（联调入口） | ✅ |
| R1.6 | 桌面 GUI：侧栏手机图标（灰/黄）+ 设置「远程设备」+ 配对浮层 | ✅ 2026-11-27 |
| R1.7 | 网关打包（deb + Arch tar.zst）+ Nginx 部署文档 | ✅ 打包完成；部署待执行 |

#### R1.6 实现细节（2026-11-27）

| 位置 | 行为 |
|---|---|
| 侧栏底部（设置齿轮左侧） | `lucide.Smartphone` 图标；**灰色=未开启、黄色=已开启**；点击开配对浮层（已在计划里的「跳设置」被推翻——扫码多跳一步没意义） |
| 设置 → 基础设置 → 远程设备 | 开关、网关地址、连接状态、二维码、配对链接、设备列表（轮换/吊销） |
| 配对浮层 | 左列：状态徽标 + 开/停 + 二维码（白底，避免深色主题降低识别率）+ 复制链接；右列：网关/设备数/本地地址 + 「打开远程设备设置」 |

**状态刷新**：`TickRemoteControl` 节流到 1 秒，**且只在浮层打开或设置页停在「远程设备」时轮询**——其余时候完全静默，不占渲染路径。渲染只读缓存字段（`RemoteStatus`/`RemotePairing`/`RemoteDevices`），不做锁内 IO。

#### 编译期注入网关地址

网关地址不再是运行时配置，而是**编译期常量**（`internal/buildinfo`）：

```bash
go build -ldflags "-X 'liyp.cc/cofellow/internal/buildinfo.GatewayURL=wss://your.domain/agent'" ./cmd/app
```

理由：它是部署事实而非用户偏好；放进 `config.json` 会被插件与热更新频繁改写，
导致「我改了为什么不生效」成为常态。未注入时回落到默认值，保证 `go build ./...` 永远能过。

#### 网关打包（`scripts/package-gateway.sh`）

用 **nfpm** 而不是 mygo 的打包：mygo 打的是桌面 GUI 包（GTK/WebKitGTK 依赖 + 桌面条目 + 图标），
网关是纯服务端二进制、要配 systemd 单元，两者混用一套配置只会互相污染。

```bash
./scripts/package-gateway.sh          # 产出 dist/gateway/
#   cofellow-gateway_<ver>_amd64.deb
#   cofellow-gateway-<ver>-1-x86_64.pkg.tar.zst
```

包内含：二进制、systemd 单元（`DynamicUser=yes` + 最小权限）、
`/etc/cofellow/agent-secret.env.example`、安装后提示脚本。

#### 本机联调实录（真实进程 + 真实 TCP/WS，2026-11-27）

```bash
# 终端 A：先起桌面（生成设备与 capability，打印配对链接）
COFELLOW_HOME=/tmp/e2e/home cofellow-remote \
  -workspace /tmp/e2e/home -gateway ws://127.0.0.1:5745/agent

# 终端 B：起网关（**不需要任何凭据**）
cofellow-gateway
```

| 检查 | 结果 |
|---|---|
| 网关 `/healthz`（桌面连上前后） | `agents:0` → `agents:1`；**两台桌面时为 `agents:2`** |
| `GET /c/<cap>/api/health` | `200 {"appName":"CoFellow","status":"ok",...}` |
| `GET /c/<cap>/api/sessions` | `200 {"count":0,...}` |
| `POST /c/<cap>/api/sessions` | `200` 返回新会话（**写操作经隧道成功**） |
| 错误 capability | `404` |
| **SSE 流式** | 收到 3 条：`turn.started` → `text.delta`（完整正文）→ `turn.finished` |

> 结论：手机 → 网关 → 隧道 → 桌面内嵌 web 的**读写与流式全部打通**。
> 剩余是 GUI 接线（R1.6）与真实域名部署（R1.7）。


### R2：Web 端修复（让「能用」变成「好用」）

| 步骤 | 交付物 |
|---|---|
| R2.1 | W1 Snapshot 审批卡映射（**最高优先，很小**） |
| R2.2 | W2 seq 校验 + W3 status 恢复 + W4 生命周期钩子 |
| R2.3 | 快照字节预算（`messageLimit` + `byteBudget`，参考原版 200KB） |
| R2.4 | W5 IME 保护 |

**R2 完成标志**：手机切后台 30 秒回来，不丢帧、不重复、不卡「生成中」；冷启动能看到待审批卡。

### R3：MyGo 移动端 App

| 步骤 | 交付物 |
|---|---|
| R3.1 | `cmd/mobile/` 骨架 + `mygo.json`（identifier / ios.team / android.keystore） |
| R3.2 | 配对页（原生 UI）+ 扫码 native module |
| R3.3 | WebView 页面 + 凭据存 `mygo.Secrets` |
| R3.4 | 后台保活（`plugins/background` 定时探活） |
| R3.5 | W6 两页壳 + W7 窄屏适配 |

**R3 完成标志**：Android APK 装上，扫码一次后冷启动直连；切后台回来自动恢复。

### R4：推送与多设备

| 步骤 | 交付物 |
|---|---|
| R4.1 | `internal/notify` 新增 push Sender + 网关推送端点 |
| R4.2 | `plugins/push` 注册 token + 通知点击深链回会话 |
| R4.3 | 多设备 capability 管理（吊销、label、lastSeen） |

---

## 8. 安全边界（明确写清，防止方案被误解）

| 项 | 本方案 | 说明 |
| --- | --- | --- |
| **HTTPS** | 必须 | Let's Encrypt 证书；无 HTTPS 时不要上线 |
| **capability 轮换** | 桌面 GUI 按钮 | 轮换后旧串立即失效（网关按 generation 校验） |
| **日志** | 网关**不记录**含 capability 的路径 | Nginx access log 也要对 `/c/*` 打码 |
| **网关能否读内容** | **能**（TLS 终止在网关） | 这是与 paseo 的最大差异，自己服务器可信所以接受 |
| **桌面监听** | 只 `127.0.0.1` | 绝不能 `0.0.0.0` |
| **终端 `?dir=`** | 必须加工作区约束 | 现状 `workspace_helper.go:47-57` 无约束，是当前最危险项 |
| **capability 泄露后果** | 等同于桌面完全控制权 | 所以只存 `mygo.Secrets`，不进 localStorage / 不进 URL 历史 |
| **WebView 的 capability** | 在 URL 路径里 | 会进 WebView 的 history / 可能进 `Referer`（同源请求无妨；跨域请求需注意） |

> ⚠️ **一个必须注意的细节**：capability 在路径里意味着 WebView 的 `location.href` 内含凭据。
> 如果页面里有任何跨域请求（如加载 CDN 字体/图标），`Referer` 会带上完整路径 —— **capability 会泄露给第三方**。
> 缓解：① 全部资源同源；② Nginx 设 `Referrer-Policy: same-origin`；③ 或在 WebView 里注入脚本改 `history.replaceState`（不推荐，复杂）。

---

## 9. 能力核实清单（写计划前逐一验证过）

| 能力 | 结论 | 证据 |
|---|---|---|
| mygo 加载远程 URL | ✅ | `window.go:72-75`；`docs/app.md:519` 有 `https://mail.example.com` 示例 |
| mygo 渲染图片 | ✅ | `ui/api_gen.go:1670` `ui.Image`；`ui/widgets.go:569` `DecodeImage` |
| mygo 安全存 token | ✅ | `secrets.go:19-27`；`docs/mobile/README.md` iOS Keychain |
| mygo 推送 | ✅ | `plugins/push/push.go`（APNs + FCM，含 `Register`/`OnToken`） |
| mygo 后台任务 | ✅ | `plugins/background/background.go`（BGTaskScheduler + WorkManager） |
| mygo 生物识别 | ✅ | `plugins/biometrics/biometrics.go`（可做 App 解锁） |
| mygo 自定义 header WS | ✅ | `plugins/websocket/websocket.go:1-12`（可为 handshake 加 Authorization） |
| mygo 原生模块（扫码） | ✅ | `docs/native-modules.md:871` `mygo native new -lang swift,kotlin` |
| mygo iOS ATS | ⚠️ | `cmd/mygo/ios.go:201-204` 仅 debug 放宽；**用 HTTPS 域名即可规避** |
| mygo 移动端需要 cgo | ⚠️ | `internal/mobile/glue_android.go:14` `import "C"`；需限定在 `cmd/mobile` 构建目标 |
| 纯 Go 二维码 | ✅ | `rsc.io/qr v0.2.0` 已在 `go.sum`；或 `github.com/skip2/go-qrcode` |
| paseo 中继契约 | ✅ | `relay-transport.ts:42-44` 三条帧 |
| paseo 中继无鉴权 | ✅ | `packages/relay/src/types.ts`，URL 只有 serverId+role |

---

## 10. 待确认的开放问题

写实现前需要拍板的几项（我给出推荐，你确认即可）：

| # | 问题 | 推荐 | 理由 |
|---|---|---|---|
| 1 | 静态前端从哪出？ | **网关反代到桌面**（`/c/<cap>/` → 桌面 `127.0.0.1:PORT/`） | 不重复部署；但桌面离线时页面不可用 |
| | 备选 | 网关本地 embed `internal/web/static` | 页面可用但版本要跟桌面同步 |
| 2 | capability 权威在谁？ | **桌面**，网关只内存副本 | 桌面是唯一能生成/吊销的地方 |
| 3 | 网关重启后如何恢复？ | 桌面控制连接重连后重发 `sync` + `register-capability` | 不需要网关持久化 |
| 4 | 手机 App 首发平台？ | **Android**（不需要 Apple 开发者账号，可自签 APK） | iOS 需 $99/年 + Mac |
| 5 | 推送先做吗？ | **不做**（R4） | 不影响「能用」；WebView 前台 SSE 已够验证 |
| 6 | 两页壳（W6）做原生还是 Web？ | **Web**（在 `web/src` 里加 `MobileShell`） | 复用现有视图；原生只做外壳 |
| 7 | 终端要不要共享 PTY？ | **暂不**（现状断开即回收） | 实现复杂（需 PTY 池 + 重放），先不做 |

---

## 11. 与现有文档的衔接

| 文档 | 关系 |
|---|---|
| [remote-control-gap-analysis-2026-11-27.md](remote-control-gap-analysis-2026-11-27.md) | 本文的前置调研（缺什么、为什么） |
| [../kernel/gateway-multi-device-spec.md](../kernel/gateway-multi-device-spec.md) | 2026-11-19 的原始网关设计。**本文在其基础上做了三处修正**：① 鉴权从"设备配对+公钥"简化为 capability URL；② 不做 E2EE（自建可信网关）；③ 移动端从"手机浏览器"改为"MyGo App + WebView" |
| [../kernel/kernel-ui-decoupling-spec.md](../kernel/kernel-ui-decoupling-spec.md) | 其 §6.2 的 revision/lease 在本文中**降级为可选**（R4）——因为单桌面 + 单网关的拓扑下不会出现并发写 |
| [../config/settings-spec.md](../config/settings-spec.md) §13 | `remote.json` 与 `config.json` 分文件的理由 |

---

## 附录：网关最小实现骨架（供确认设计用，非最终代码）

```go
// internal/gateway/server.go（示意）
type Server struct {
    mu       sync.RWMutex
    caps     map[string]*Capability   // token -> cap
    agents   map[string]*AgentConn     // token -> 桌面连接
    phones   map[string]map[string]*PhoneConn // token -> connId -> 手机
}

func (s *Server) handleAgentWS(w http.ResponseWriter, r *http.Request) {
    // 桌面控制连接：长期保持；收 sync/connected/disconnected 的响应
}

func (s *Server) handlePhoneWS(w http.ResponseWriter, r *http.Request) {
    cap := r.PathValue("cap")          // Go 1.22+ 路由
    if _, ok := s.caps[cap]; !ok { http.Error(w, "not found", 404); return }
    // 分配 connectionId，通知桌面 connected，等待桌面数据连接
    // 两侧配对成功后双向转发
}

func (s *Server) handleProxy(w http.ResponseWriter, r *http.Request) {
    // path.Value "cap" 校验 → 反代到该桌面的 endpoint
}
```

---

## 附录：Nginx 配置草案

> 反向代理与证书用 **Nginx**（用户实际环境）。WebSocket 升级必须显式传 `Upgrade`/`Connection` 头，
> Nginx 不像 Caddy 那样自动处理。

```nginx
# /etc/nginx/sites-available/cofellow-gateway

upstream cofellow_gw {
    server 127.0.0.1:5745;
    keepalive 32;
}

# WebSocket 升级所需的 Connection 头映射
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 443 ssl http2;
    server_name cofellow-gateway.your-domain.example;

    ssl_certificate     /etc/letsencrypt/live/cofellow-gateway.your-domain.example/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/cofellow-gateway.your-domain.example/privkey.pem;

    # capability 在路径里：禁止 Referer 泄露完整路径给第三方
    add_header Referrer-Policy same-origin always;

    # SSE / WS 都必须关缓冲，否则流式不实时
    proxy_http_version 1.1;
    proxy_set_header Upgrade    $http_upgrade;
    proxy_set_header Connection $connection_upgrade;
    proxy_set_header Host       $host;
    proxy_set_header X-Real-IP  $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;

    proxy_buffering off;
    proxy_cache off;
    proxy_read_timeout 3600s;   # WS 长连接；网关自己做心跳，这里放宽
    proxy_send_timeout 3600s;

    # 手机侧（capability 路由）：静态页 + REST + WS
    location /c/ {
        proxy_pass http://cofellow_gw;
    }

    # 桌面控制/数据连接
    location /agent {
        proxy_pass http://cofellow_gw;
    }

    location /healthz {
        proxy_pass http://cofellow_gw;
        access_log off;
    }
}
```

### 日志脱敏（必须做）

Nginx 默认 access log 记录 `$request`，会把 `/c/<capability>/` **完整写进磁盘**。两种处理，二选一：

```nginx
# 方案 A：对 /c/ 路径打码（推荐，保留可用性统计）
map $request_uri $loggable_uri {
    "~^/c/"  "/c/[redacted]";
    default  $request;
}
# 然后在 log_format 里用 $loggable_uri 替代 $request

# 方案 B：/c/ 直接不记日志
location /c/ {
    access_log off;
    proxy_pass http://cofellow_gw;
}
```

> ⚠️ **这是本方案最大的运维风险点**：capability 泄露 = 桌面完全控制权。
> 上线前必须实际拉一次 `/c/<cap>/` 然后去看 log 文件确认已打码。
>
> 另外注意：`Referrer-Policy: same-origin` 只能阻止**跨域**请求带 Referer。
> 如果页面里引用了第三方 CDN 资源，capability 仍会通过 Referer 泄露 —— 所以 web 前端必须**全部资源同源**。

### 网关侧桌面端点再校验

`/agent` 目前只靠 capability 认桌面，但手机串与桌面串应是**两套独立凭据**：
手机串泄露不应能让攻击者冒充桌面（那样能劫持手机的所有转发）。

**已定（2026-11-27 实现后修正）**：不再需要独立的桌面凭据。

原计划想让桌面用 `/agent/<agentSecret>` 证明身份，但实现后发现这个门是无效的：
手机连接本来就靠 capability（256 位随机串），攻击者要劫持某台手机的转发
必须先知道那串；而知道串之后直接以手机身份连就够了，「冒充桌面」不多获得
任何能力。预置凭据只是在「已经需要知道串」之上再加一道**无效**的门，
代价却是把网关钉死成只能服务一台桌面。

现在的模型：**capability 就是唯一凭据，网关是哑路由器**。
任何桌面可连 `/agent` 并声明自己持有哪些 capability；未声明的串一律 404。
论证见 `internal/gateway/auth.go` 的包注释。
