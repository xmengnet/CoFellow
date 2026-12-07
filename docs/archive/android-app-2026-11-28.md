# CoFellow Android 客户端设计与实施（mygo 壳 + WebView + Go 离线缓存）

> 日期：2026-11-28
> 目标：安卓客户端，**离线能打开**，**离线能看历史记录**，技术栈统一（Go + React），**UI 随时可改**
> 状态：**Phase A/B/C 主体已完成并在模拟器与浏览器实测**；剩附件 LRU、热更下载、扫码配对
> 前置：`remote-control-implementation-plan-2026-11-27.md`（capability 网关）、`remote-control-gap-analysis-2026-11-27.md`

---

## 0. 一句话结论

**用 mygo 做 Android 壳，WebView 加载现有 React 前端，Go 侧做「本地 `/api` 反代 + SQLite 离线缓存」。**
技术栈只有 Go 与 React（零 Kotlin/Swift），前端几乎不改，UI 改动走「HMR → 热更 bundle → 重装 APK」三档。

对标 cindy 手机端（`~/VSCode/cindy/apps/mobile`，RN + Expo SDK 58，约 28 万行 `src`）：那是**从零做新产品**的架构；
CoFellow 是**已有 Web 再包壳**，两者的成本结构不同一个数量级。真正必须原生的只有四件事——扫码、Keychain/Keystore、推送、后台保活——
恰好就是 `remote-control-implementation-plan-2026-11-27.md` §5.1 已经判定的范围。

**已交付并实测的三块**（详见 §10 与 §10.2）：
1. Go 侧反代 + SQLite 离线缓存（Phase A/B）——APK 装上，配对、进 WebView、断网冷启动可用。
2. 手机形态适配层（Phase C 样式）——安全区、16px 输入、44pt 热区、按压反馈、窄屏浮层不溢出。
3. 手机两页壳（Phase C 结构）——列表页与内容页平级，**系统返回键能回列表**（此前会直接退出 App）。

---

## 1. 需求与验收

| # | 需求 | 验收方式 |
|---|---|---|
| 1 | 安卓客户端 | `mygo build -platform android` 产出可安装 APK |
| 2 | 离线能打开 App | 飞行模式下冷启动，UI 完整渲染，不白屏 |
| 3 | 离线能看历史 | 飞行模式下打开缓存过的会话，消息、图片完整 |
| 4 | 技术栈方便 | 只写 Go + React；不引入 Kotlin/Swift |
| 5 | UI 随时可改 | 改 CSS/TSX 后：dev 秒级热更 / 手机热更 bundle / 重装 APK |

非目标（本阶段不做）：推送（FCM 国内不可靠）、扫码配对（先用粘贴链接）、离线发消息、多账号。

---

## 2. 为什么不是别的方案

| 方案 | 离线启动 | 离线看历史 | UI 改动成本 | 判定 |
|---|---|---|---|---|
| **mygo + WebView（本方案）** | 内嵌 dist，离线可用 | Go 侧 SQLite 缓存 | 改 React，秒级 | **选** |
| RN / Expo（cindy 路线） | ✅ | ✅ | 要 RN 重写第二套 UI | 成本高一个数量级 |
| PWA（添加到主屏） | 首次必须联网 | IndexedDB 会被系统低存储回收 | ✅ | 无 Keystore、capability 进 URL/history、卸载即丢 |
| 原生 Kotlin / Compose | ✅ | ✅ | 写两遍 | 违背「UI 随时可改」 |

### 2.1 关键前提：mygo 已原生处理手机形态

`internal/mobile/android/mygo/.../WebWindow.kt:79-90` —— WebView 按 `insetsChanged()` 把系统栏与键盘作为 **layout margin** 让出：

```kotlin
override fun insetsChanged() {
    val c = covered()
    lp.setMargins(c[1], c[0], c[3], maxOf(c[2], c[4]))   // 左右 / 上 / 下(含键盘)
    ...
}
```

manifest 已声明 `android:windowSoftInputMode="adjustResize"`（`internal/mobile/android/app/src/main/AndroidManifest.xml`）。

**推论**：上一轮 Web 端报告里标为 P0 的「iOS 输入框放大」「软键盘遮挡」「安全区缺失」在这个 App 内**不存在**——
那三条只对「手机浏览器访问 web」成立。它们仍应在 Web 端修（浏览器用户受益），但不是本 App 的阻塞项。

---

## 3. 架构

```
┌──────────────────────────────────────────────────────────┐
│  APK (mygo, Go 全权控制)                                   │
│                                                           │
│  Go 侧                                                     │
│   ├─ Protocol.Handle("mygo", router)                       │
│   │    ├─ /api/*    → 反代网关 + SQLite 缓存（network-first）│
│   │    └─ 其他路径   → 静态前端（PathUserData 热更 > 内嵌 FS） │
│   ├─ Secrets        → capability（AndroidKeyStore AES-GCM） │
│   └─ PathUserData   → cache.db、frontend/（热更 bundle）     │
│                                                           │
│  WebView                                                   │
│   └─ https://mygo.localhost/  （Android 上 scheme 映射）    │
└──────────────────────────────────────────────────────────┘
              │ 在线时 HTTPS
              ▼
   https://cofellow-gateway.your-domain.example/c/<cap>/api/...
              │ 隧道（桌面出站长连）
              ▼
        桌面 CoFellow（同一份 Runtime/Service）
```

### 3.1 为什么 Go 侧反代，而不是让前端直连网关

网关**本来允许直连**：桌面 `internal/web/server.go:312-317` 的 `corsMiddleware` 是 `Access-Control-Allow-Origin: *`，
网关 `internal/gateway/phone.go:157` 会把响应头原样透传。所以「前端 fetch 直连 `https://…/c/<cap>/api/…`」技术上可行。

仍然选反代，因为多赚四件事：

1. **离线性更硬**——SQLite 缓存不会被 WebView 存储回收清掉（Android 低存储时会清 IndexedDB/localStorage）。
2. **capability 不出现在页面 URL 里**——不进 history、不进 DOM、不进 XSS 可达面。
3. **前端零改动**——它以为在跟同源服务器说话，`BASE_PATH` 保持空串。
4. **后续有落点**——离线发送队列、推送回调、后台同步都需要一个 Go 层。

副作用好处：同一个 APK 也能直连局域网桌面（`http://192.168.x.x:5735`），不依赖网关。

### 3.2 scheme 与 origin

Android 的 WebView **不支持自定义 scheme**，mygo 将其映射为 `https://<scheme>.localhost/`
（`internal/schemehost/schemehost.go`、`internal/mobile/window.go:12-17`），再由 `shouldInterceptRequest` 交给 Go
（`WebWindow.kt:236-239`，`appHost()` 判定 `https` + `.localhost` 后缀）。

因此页面的 origin 是 `https://mygo.localhost`——**secure context**，满足 Service Worker / Clipboard / WebCrypto 等要求。
`Protocol.Handle` 的 handler 以标准 `http.Handler` 运行，`schemeWriter` 支持 `Flush()`（`protocol.go:300-345`），
**SSE 可以流式工作**（这是在线对话能实时显示的前提）。

---

## 4. 三个核心决策

### 决策 1：前端从哪来 —— 内嵌 + 可热换

`mygo build` 用 `go build -overlay` 把 `frontendDist` 编进二进制（`cmd/mygo/embed.go`），运行期经
`mygo.SetFrontend` 以 `mygo://localhost/` 提供，**自带 SPA 回退**（`protocol.go:354-373`：无扩展名的未知路径返回 `index.html`）。

复用已构建产物，一次 build 同时服务桌面 web 与 Android：

```json
{
  "frontendDist": "internal/web/static",
  "buildCommand": "pnpm --dir web build"
}
```

`internal/web/static` 当前 6.5MB，压进 APK 约增 2MB，可接受。

**热更换**：Go 的前端处理器优先使用 `<PathUserData>/frontend/`，不存在才回落内嵌 FS。
更新流程：检查版本 → 下载 zip → 解压到 `<PathUserData>/frontend.tmp` → `rename` 原子替换。
坏 bundle 永远不会变砖（目录不存在即回落内置），另设「重置为内置版本」入口兜底。

### 决策 2：离线缓存 —— network-first + 失败回落

按前端实际调用面（`web/src/store/useAppStore.ts:286-367,454`）定白名单：

| 接口 | 缓存 | 说明 |
|---|---|---|
| `GET /api/sessions` | ✅ 覆盖写 | 任务列表 |
| `GET /api/projects` | ✅ 覆盖写 | 分组 |
| `GET /api/sessions/{id}/snapshot` | ✅ 按会话 | **历史消息，核心** |
| `GET /api/attachments/{id}` | ✅ LRU（上限 200MB） | 图片 |
| `GET /api/config`、`models`、`skills`、`tools` | ✅ | 抽屉与选择器离线可用 |
| `POST/PATCH/DELETE` | ❌ | 本阶段只读 |
| `GET .../events`（SSE） | ❌ | 离线无流；前端已有 `console.warn` 兜底 |

```go
func (r *router) api(w http.ResponseWriter, req *http.Request) {
    if req.Method == http.MethodGet && r.cacheable(req.URL.Path) {
        if resp, err := r.fetch(req); err == nil {
            r.cache.store(key(req), resp)     // 成功即写
            writeThrough(w, resp)
            return
        }
        if cached, ok := r.cache.load(key(req)); ok {
            w.Header().Set("X-CoFellow-Offline", "1")
            writeThrough(w, cached)
            return
        }
    }
    r.passthrough(w, req)   // 写操作 / 无缓存：直连，失败让前端照常报错
}
```

**前端不需要改**：所有 `loadXxx` 已各自 try/catch 并维护 error 态，反代只要给出响应，UI 就正常渲染。

缓存的失效边界必须写清楚，否则会出现「离线看到已删除的任务」这类困惑：

- `POST/PATCH/DELETE` 成功后，**清空同资源族的 GET 缓存**（例如删会话 → 清 `/api/sessions` 与该项目快照）。
- 缓存带 `cachedAt`，超过 30 天标记 stale（仍可显示，但 UI 可加提示，本阶段仅记录）。
- 切换 capability（重配对）时清空整个缓存库。

### 决策 3：配对 —— 本阶段粘贴链接

mygo **没有二维码解码能力**（`grep -rn "Barcode\|QrCode" ~/VSCode/mygo` 只命中 Windows 右菜单文案）。

| 方案 | 成本 | 阶段 |
|---|---|---|
| 粘贴配对链接 | 零原生代码；桌面 UI 已有「复制链接」（`internal/ui/remote_control.go:230`） | **A 阶段采用** |
| 扫码 | `plugins/camera` 截帧 + 纯 Go QR 解码（如 `liyue201/goqr`），仍无 Kotlin | P1 |

配对链接形态：`https://cofellow-gateway.your-domain.example/c/<capability>/`
（`internal/remotehost/controller.go:197-209` 的 `PairingURL`）。

解析规则（必须宽容，用户会从各处复制）：

- 接受 `http://` / `https://`，接受带或不带尾斜杠。
- 接受整段粘贴（含前后空白、换行）。
- 从路径里取出 `/c/<cap>/` 段；cap 形如 43 字符 base64url（32 字节，
  `internal/remote/CapabilityBytes = 32`，`capability.go:50`）。
- 同时接受 `wss://host/agent` 形式的网关端点（老用户可能复制这个），换算成 `https://host`。
- 校验失败给出**可操作**的提示（「链接里找不到 capability 段，请从桌面『手机访问』里复制完整链接」），
  不要只显示「无效」。

capability 存 `mygo.Secrets`（Android 侧：AndroidKeyStore 的 AES-GCM 密钥 + SharedPreferences，
`internal/mobile/android/mygo/.../Secrets.kt`），单条上限 2560 字节，32 字节绰绰有余。

---

## 5. 目录与接口

```
cmd/mobile/                  # 新增：Android/iOS App 入口
  main.go                    # App 生命周期、窗口、配对页分流
  mygo.json                  # mygo 构建配置（frontendDist / identifier / permissions）
  pair.go                    # 原生配对 UI（粘贴链接）
  router.go                  # scheme handler：/api 反代 + 静态前端
  proxy.go                   # 反代实现（网关 / 局域网桌面两种目标）
  cache.go                   # SQLite 离线缓存
internal/mobileapp/          # 可测试的非 UI 逻辑（不依赖 mygo）
  link.go                    # 配对链接解析（纯函数，重点单测）
  cache/                     # 缓存层（SQLite，可注入路径）
web/                         # 现有前端，本阶段不改（P0/P1 另立任务）
```

放 `internal/mobileapp` 的理由与 `internal/remote` 拆 `store_path.go` 一致：**纯函数与副作用分开**，
让链接解析这类核心逻辑能在 `go test ./internal/mobileapp` 里直接测，不牵扯 WebView 与 App 生命周期。

### 5.1 反代的两种目标

App 需要同时支持「走网关（公网）」与「直连桌面（局域网）」：

```go
type target struct {
    base      string // 形如 https://gw.example 或 http://192.168.1.5:5735
    prefix    string // 网关为 /c/<cap>，直连为空
    capability string // 直连时为空
}
```

- **网关**：`https://host` + prefix `/c/<cap>`，`/api/x` → `https://host/c/<cap>/api/x`
- **直连**：`http://lan-ip:5735`，`/api/x` → `http://lan-ip:5735/api/x`

界面给一个「连接方式」切换，默认网关。直连的价值：家里 WiFi 下不经公网、延迟低、网关挂了也能用。

### 5.2 静态资源的边界

`/api/*` 之外的路径**一律交给前端 FS**，包括网关改写才会出现的 `/c/<cap>/...` —— 在 App 内不存在这个前缀
（`BASE_PATH` 为空串，`web/src/lib/basePath.ts:19-20` 读 `window.__COFELLOW_BASE__`，App 不注入，自然为空）。

---

## 6. 离线能力分级

| 级别 | 能力 | 依赖 | 阶段 |
|---|---|---|---|
| **L1** | App 启动、UI 渲染、显示缓存的任务列表 | 内嵌 dist + 列表缓存 | A |
| **L2** | 打开缓存过的会话，读完整历史 + 图片 | snapshot + 附件缓存 | B |
| **L3** | 离线发消息，联网后自动补发 | 写队列（约 150 行） | P2 |

L3 之所以代价低：事件环与 `IdempotencyKey`（`internal/agent/service/submit.go:34`）已保证重投不产生重复轮次，
前端只需一个持久化 outbox。

---

## 7. UI 可改动的三档

| 场景 | 做法 | 生效 |
|---|---|---|
| 日常改 UI | `mygo dev -platform android`，WebView 指向 Vite dev server（`devUrl`），`adb reverse` 已由 mygo 处理 | HMR 秒级 |
| 推给手机 | `pnpm build` → 上传 `dist.zip` → App 启动检查版本 | 重启 App |
| 兜底 | 内嵌 dist | 重装 APK |

---

## 8. 风险与应对

| # | 风险 | 应对 | 状态 |
|---|---|---|---|
| 1 | 自定义 scheme 上 WebSocket 行为未验证（仅终端功能用到） | 终端在手机主层本就应隐藏（对齐 cindy：手机版无终端）；需要时再验证 `shouldInterceptRequest` 是否覆盖 WS | 待验证 |
| 2 | `mygo.Updater` 不支持 Android（`updater.go` 仅处理 darwin/windows/linux） | APK 自更新自己实现（下载 APK + FileProvider + `REQUEST_INSTALL_PACKAGES`）；UI 热更不受影响 | 已知 |
| 3 | FCM 在国内不可靠 | 推送放到最后；先做「后台定时拉 + 本地通知」（`plugins/background` → WorkManager） | 延后 |
| 4 | 签名密钥丢失则无法覆盖安装 | keystore 自行保管，不进仓库 | 流程约定 |
| 5 | 模拟器键盘行为 ≠ 真机 | `adjustResize` 已在 manifest；上真机验证 | 待验证 |
| 6 | 网关 CORS 是 `*`，桌面 web 无鉴权 | App 内走反代不暴露 capability；但公网直连网关时**任何知道 cap 的人都能连**——这是既有设计（capability 即凭据），不是本方案引入的 | 既有 |

---

## 9. 分阶段实施

| 阶段 | 内容 | 估算 | 出口标准 |
|---|---|---|---|
| **A. 骨架** | `cmd/mobile` + `mygo.json` + 配对页 + 静态资源出图 + 裸反代 | 1–2 天 | ✅ **已完成**：模拟器装上，粘贴链接配对，看到完整对话界面，断网可启动 |
| **B. 离线** | SQLite 缓存 + network-first 回落 + 附件 LRU | 2–3 天 | ✅ **缓存与回落已完成并有单测**；附件 LRU 策略已定（200MB 按年龄淘汰）但未在真机跑过大图 |
| **C. 手机 UI** | 两页壳、44pt、`:active`、窄屏浮层、隐藏终端与面板 | 3–5 天 | ✅ **已完成并实测**（见 §9.1）；字号/圆角阶梯收敛仍未做 |
| **D. 热更** | bundle 版本检查 + 原子替换 + 重置入口 | 1–2 天 | 目录优先级已实现（`PathUserData/frontend` 优先于内嵌），缺下载与校验 |
| **E. 可选** | 扫码配对 / 离线发送队列 / 推送 | 按需 | — |

**A/B 阶段的实测结论**：整条链路（内嵌前端 → scheme handler → /api 反代 → 桌面 → SQLite 缓存）
已在 Pixel_10_Pro 模拟器上跑通。具体证据见 §10 的验证表与 §10.1 的五个坑。

C 阶段有一个额外收益：那批手机 UI 改动是**桌面 Web 与 Android App 共享的**，改一次两边都受益。

### 9.1 Phase C 已完成的两块与实测数据

**（1）适配层 `web/src/ui/mobile.css`**——只写「桌面不需要、手机必须」的规则，
全部收在项目既有的 900px 断点内，桌面样式零改动。

390×844 视口下逐条量过：

| 项 | 修复前 | 修复后 |
|---|---|---|
| 输入卡工具行溢出 | **18px**（换成两行） | **0** |
| 权限按钮宽度 | 77px（带文字） | 47px（只留图标，文字在展开面板里仍可选） |
| 模型按钮宽度 | 205px | 164px + 省略号（`max-width: 42vw`） |
| 输入框字号 | 14px（iOS 聚焦会放大整页） | 16px |
| 列表行高 | 32px | 44px |
| 终端/面板按钮 | 显示（手机上不可用） | 窄屏隐藏 |
| 状态栏配色 | 固定 | 随主题切换（`dark/#000000` ↔ `light/#f8f8f8`） |

**（2）两页壳 `web/src/lib/useMobilePage.ts` + `App.tsx`**

手机上没有「侧栏」，只有两个平级页面。页面身份写进 `history.state`，
因此 Android 返回键 / iOS 返回手势能从内容页**回到列表页**，而不是直接退出 App。

| 操作 | 结果 | 实测 |
|---|---|---|
| 列表点任务 | → 内容页，`pushState` | ✅ `history.length` 3 |
| Android 返回键 | → **回列表页** | ✅ 长度不变（3） |
| 内容页返回按钮 | → 回列表页 | ✅ 长度不变（3），消费自己压的条目 |
| 切到桌面宽度 | 桌面布局完全恢复 | ✅ 侧栏 280px、`data-mobile-page` 清除、history key 清除 |

**Sidebar 零改动**：它的 `onClose`（原本关抽屉）在手机上正好就是「进入内容页」，
语义与原生的「点一项就走」一致。

**关键取舍**：聊天视图不另起导航栏。它自带的 `.chat-header` 已有真实会话标题，
再加一层会变成 93px 双层 chrome（首版踩到，实测后压回 48px 单行，返回按钮浮在 header 左侧）。

---

## 10. 待验证清单

实施中必须实测、不可仅靠静态推断的项：

| # | 项 | 结果 |
|---|---|---|
| 1 | 内嵌前端能否离线启动 | ✅ 已验证（关掉桌面后冷启动，界面完整） |
| 2 | WebView 内 React 前端能否正常渲染 | ✅ 已验证（对话界面、侧栏、建议胶囊、输入框全渲染） |
| 3 | 反代链路（含 SSE） | ✅ 已验证（`/api/*` 全部转发成功；SSE 有单测覆盖流式行为） |
| 4 | 离线缓存回落 | ✅ 已验证（桌面关闭后 `demo` 模型名等仍来自缓存） |
| 5 | APK 体积 | 82.8MB（含三个 ABI；单独 arm64 会更小） |
| 6 | 模拟器软键盘遮挡 | 未见遮挡（mygo 的 `insetsChanged` 按键盘改 layout margin） |
| 7 | 手机两页壳与系统返回键 | ✅ 已验证（390×844 与 1280×900 互转，返回键回列表、桌面完全恢复） |
| 8 | 输入卡工具行不溢出 | ✅ 已验证（溢出 18px → 0） |

### 仍未验证（需真机，桌面浏览器无法覆盖）

| 项 | 为什么桌面测不了 |
|---|---|
| **安全区 `env(safe-area-inset-*)`** | 桌面浏览器全部返回 0，规则写了但触发不了。刘海与手势条的避让必须在有刘海的设备上确认。 |
| 真实中文输入法粘贴 | 自动化用 `input text`，与真机输入法的全角/候选行为不同（§10.1 坑 4 就是这样发现的）。 |
| 深色/浅色系统级切换 | 已验证应用内切换，未验证跟随系统 `prefers-color-scheme` 变化。 |
| 长时间后台后恢复 | 真机 App 被杀/恢复、内存压力下的表现。 |
| 大图附件离线 | 附件 LRU（200MB 按年龄淘汰）逻辑有单测，未在真机跑过大图缓存与淘汰。 |

---

## 10.1 实施中踩到的五个真实坑（都已修，务必记住）

这些不是假想的边界情况，是本次从「构建成功」到「真机可用」之间实际撞上的全部障碍。
按撞上的顺序排列，每一条都附了症状与修法。

### 坑 1：`modernc.org/sqlite` 在 Android 上被 seccomp 杀掉

**症状**：APK 装上后点图标，进程立刻消失，logcat 只有一行：

```
Fatal signal 31 (SIGSYS), code 1 (SYS_SECCOMP), syscall 6
Cause: seccomp prevented call to disallowed x86_64 system call 6
```

**定位方式**（值得复用）：用 mygo 官方示例 `examples/mobile` 在**同一台模拟器**上构建运行，
它正常存活 → 证明不是 mygo 环境问题，而是我引入的某个依赖。

**根因**：纯 Go 的 `modernc.org/sqlite` 会碰被 Android seccomp 禁止的 syscall。
mygo 之所以自己用 Zig 把 SQLite 编成原生模块（`plugins/sqlite`），正是为此——
它的 `mygo-plugin.json` 为每个 Android ABI 提供预编译 `.so`。

**修法**：缓存层改成 `Store` 接口 + 按平台分文件：
- `store_sqlite_desktop.go`（`//go:build !android`）：`modernc.org/sqlite`，供桌面/测试
- `store_sqlite_android.go`（`//go:build android`）：`mygo/plugins/sqlite` 原生模块
- `store_memory.go`：测试用内存实现，与 SQL 实现跑**同一份**测试

**顺带教训**：`import` 了 `plugins/sqlite` 就会把它的 `.so` 打进 APK
（mygo 按包依赖收集原生模块）。所以这个 import 必须藏在 build tag 下，
否则桌面构建也会要求那个 `.so`。

### 坑 2：`Page.LoadHTML` 的页面不能调用 Go 方法

**症状**：配对页点「连接」报
`this page is not allowed to call Go methods (see PageOptions.TrustedOrigins)`。

**根因**：`LoadHTML(html, baseURL)` 若 baseURL 给的是普通路径（我最初传 `"/"`），
页面 origin 会退化成 `about:blank`，不在 mygo 的受信列表里。

**修法**：baseURL 传 `"mygo://localhost/"`——前端 scheme 的根地址天然受信。

### 坑 3：桥的调用形式是 `mygo.call("服务.方法")`，不是命名空间对象

**症状**：`Cannot read properties of undefined (reading 'Connect')`。

**根因**：我以为 `mygo.Bind(&Pairing{})` 会生成 `window.mygo.Pairing.Connect(...)`。
实际 mygo 的原始桥是按名字符串寻址：`window.mygo.call("Pairing.Connect", value)`；
驼峰化的对象形式只有 `mygo generate` 生成的 TypeScript 客户端才有，
而配对页没有构建步骤。

**修法**：直接用 `window.mygo.call`。返回值是 Go 方法的返回值——
注意这里方法签名是 `Connect(raw string) string`（返回原因而非 error），
避免"用户输错链接"走异常路径。

### 坑 4：中文输入法把 `:` 和 `/` 打成全角

**症状**：用户输入 `http://localhost:5735`，点连接报「请粘贴以 http:// 开头的链接」——
而他明明打的就是 http。

**根因**：实测从 UI dump 读出的真实文本是
`HTTP：／／localhost：5735`（全角冒号与斜杠）。中文输入法在手动输入时
打全角标点是**常态**，不是意外。

**修法**：`ParseLink` 入口做一次针对 URL 标点的归一化
（`：／．。？＝＃＆－＿％` → ASCII）。刻意不做通用全角转半角——
那会把用户误粘的中文也「修」掉，掩盖真正的问题。

**这条对任何面向中文用户的输入框都适用**，不只是配对页。

### 坑 5：x86_64 模拟器报「不符合 16 KB 对齐」

**症状**：每次安装后弹系统对话框，列出 `libsqlitecore.so`、`libmygoapp.so`
「LOAD 区段未对齐」。

**性质**：这不是崩溃，是 Android 15+ 对 16KB 页大小设备的**兼容性警告**，
App 仍以「页面大小兼容模式」运行。仅 x86_64 模拟器上出现（arm64 真机不受此警告影响）。
它每次重装都会再弹一次，是自动化测试的主要噪音来源。

**当前处置**：不阻塞功能，记为已知项。根治需要 mygo 与 sqlitecore 的构建
按 16KB 对齐（重新链接 `.so`），不属于本仓库能改的范围。

---

## 10.2 Phase C 踩到的三个坑

### 坑 6：改完前端不改后端没用——前端是 `//go:embed` 进二进制的

**症状**：改完 CSS 重新 `vite build`，浏览器里样式还是旧的。查构建产物确认新规则在，
查元素确认没被覆盖，查特异性、查顺序——全都正常，就是没生效。

**根因**：`internal/web` 用 `//go:embed all:static` 把前端**编进二进制**。
`go run ./cmd/web` 起的进程持有的是**启动那一刻**的静态资源；
`vite build` 只改了磁盘上的文件，进程里的副本没变，于是返回的 `index.html`
仍然引用旧的哈希文件名（`index-<旧hash>.css`）。

**修法**：改完前端必须重启 web 服务。判断依据很简单——比对两处哈希：

```sh
ls -t internal/web/static/assets/index-*.css | head -1   # 磁盘上最新的
curl -s http://127.0.0.1:5741/ | grep -o 'assets/index-[^"]*\.css'   # 服务实际返回的
```

两者不一致就是没重启。**这个坑会把「CSS 没生效」误判成样式问题**，
白白花时间查特异性与层叠顺序。

### 坑 7：内容页加了导航栏 → 93px 双层 chrome

**症状**：手机上聊天页顶部有两条横栏：一条是我新加的「← CoFellow」，
另一条是聊天自带的会话标题。可用高度白少了 45px。

**根因**：`.chat-header` 本身已经有真实会话标题、工作区、生成状态。
我在它上面又叠了一条通用导航栏，信息重复且浪费垂直空间。

**修法**：聊天视图不另起导航栏，把返回按钮**浮进 `.chat-header` 左侧同一行**
（`position: absolute` + 给 header 加 `padding-left: 44px`）。
其余视图（设置、用量等）自带标题栏的不多，才保留独立 `mobile-nav`。

**通用教训**：手机上每一像素都紧张，加 chrome 前先确认那一层是否已经存在。

### 坑 8：`setViewportSize` 不派发 `resize` 也不派发 media `change`

**症状**：自动化把视口从 1280 改到 390，`window.matchMedia('(max-width: 900px)').matches`
已经是 `true`，但 React 没重渲染，仍是桌面形态。

**根因**：某些环境（WebView、自动化工具的后端视口调整）直接改渲染尺寸，
**不派发任何 DOM 事件**。只监听 `matchMedia` 的 `change` 就收不到。

**修法**：`useMediaQuery` 同时监听 `change` 与 `resize`，两者都读 `mql.matches`
（`setMatches` 传相同值不引起重渲染，重复触发无害）。

**副作用提醒**：在自动化里验证手机形态时，改完视口要补一次
`window.dispatchEvent(new Event("resize"))`，否则测的是旧形态。

---

## 11. 与既有文档的关系

| 文档 | 关系 |
|---|---|
| `remote-control-implementation-plan-2026-11-27.md` | 本文实施其中 §5「手机 App 设计」的路线（mygo 壳 + WebView），并把「原生只做四件事」落到具体 CLI 与代码结构 |
| `remote-control-gap-analysis-2026-11-27.md` | 其 §2.3「移动端形态」的 P2 项（两页壳、PWA/推送）在本方案中由 App 壳层解决；Web 端仍需单独修 |
| `gateway-deployment-2026-11-27.md` | 网关部署事实（域名、Nginx、日志脱敏）是本文 §3.1 的前提 |
| `docs/ui/ui-reference/08-web-mobile.md` | 原版 ZCode 手机 UI 的源码级规格，是 C 阶段的视觉参照 |

---

## 12. 接手清单（新会话从这里开始）

### 代码在哪

| 位置 | 内容 |
|---|---|
| `internal/mobileapp/link.go` | 配对链接解析（网关/局域网/全角标点容错）→ 有单测 |
| `internal/mobileapp/policy.go` | 哪些响应可离线缓存（白名单）→ 有单测 |
| `internal/mobileapp/proxy.go` | `/api` 反代（双目标、SSE 流式、写后失效）→ 有端到端单测 |
| `internal/mobileapp/cache/` | SQLite 缓存，`Store` 接口 + 三实现（桌面纯 Go / Android 原生 / 测试内存） |
| `cmd/mobile/` | App 入口、配对页、scheme router、路径常量 |
| `web/src/ui/mobile.css` | 手机适配层（唯一入口，规则全在 900px 断点内） |
| `web/src/lib/useMediaQuery.ts` | 媒体查询订阅（含 resize 兜底） |
| `web/src/lib/useMobilePage.ts` | 两页壳的页面身份与 history |
| `web/src/App.tsx` | 桌面/手机两个分支 |

### 怎么跑

```sh
# 1) 改前端后必须重建（前端是 embed 进二进制的，见 §10.2 坑 6）
pnpm --dir web build

# 2) 起点
go run ./cmd/web -port 5741 -open=false     # 浏览器调试
cd cmd/mobile && go run github.com/egoist/mygo/cmd/mygo build -platform android   # 出 APK

# 3) 模拟器（需要时）
$ANDROID_HOME/emulator/emulator -avd Pixel_10_Pro -no-snapshot-load &
adb reverse tcp:5735 tcp:5735              # 让模拟器能连宿主机上的假桌面
adb install -r dist-mobile/android/cofellow-0.1.0.apk
```

### 测试

```sh
go test ./internal/mobileapp/...     # 17 个用例，含缓存三实现的行为契约
go build ./... && go vet ./internal/mobileapp/... ./cmd/mobile/
```

前端没有测试框架（沿用现状），验证靠浏览器实测。

### 下一步按这个顺序做

1. **附件 LRU 真机验证**（Phase B 收尾）——逻辑有单测，缺真机大图缓存与淘汰的实测。
2. **Phase D 热更**——`PathUserData/frontend` 优先级已实现，缺「下载 zip → 校验 → 原子替换」与「重置为内置版本」入口。
3. **任务行滑动操作**（右滑置顶/已读、左滑归档）——手机上的主要交互缺口，参考 `docs/ui/ui-reference/08-web-mobile.md` 与 cindy 的 `SwipeableSessionRow.tsx` 契约。
4. **真机验证安全区**——桌面浏览器 `env()` 恒为 0，只在有刘海的设备上才能确认。

### 三个容易重复踩的坑（详见 §10.1 / §10.2）

1. `modernc.org/sqlite` 在 Android 上被 seccomp 杀掉 → 必须用 mygo 的 Zig 原生 SQLite（分 platform 文件）。
2. 改完前端不重启 web 服务 → 看到的是旧 embed 副本，会误判成 CSS 问题。
3. 中文输入法打出全角 `：／` → 所有面向中文用户的 URL/命令输入框都该做归一化。
