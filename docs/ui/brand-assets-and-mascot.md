# 品牌素材与吉祥物（mascot）规范

> 状态：已落地（2026-12-05）
> 适用：桌面 / Web / 手机三端

## 1. 素材来源

一套独立的设计交付，共三组：

| 目录 | 内容 | 用途 |
| --- | --- | --- |
| `icon/` | App 图标（圆角 / 方形 / favicon） | 桌面、Web、手机主图标 |
| `avatar/` | 吉祥物头像，6 状态 + 5 配色 | 默认伙伴头像 |
| `mascot/` | 透明底角色本体 | 托盘、可浮在任意界面上的装饰 |

统一色值：

- 珊瑚 `#FF6B4A`（主色 / 底板）
- 奶油 `#FFF4E6`（身体 / 眼睛）
- 墨 `#1B1A17`（眼睛 / 描边）
- 腮红 `#FF9E86`
- 反色版（butter）身体 `#1B1A17`、眼睛 `#FFD24A`

## 2. 素材的确切规格

所有 SVG 共用 `viewBox="0 0 1024 1024"`，结构固定：

```
<g transform="translate(512 500) scale(1.12) translate(-512 -500)">
  <g transform="rotate(-6 512 540)">
    <circle cx="650" cy="290" r="92"/>       <!-- 耳朵 -->
    <rect x="222" y="290" w="580" h="500" rx="210"/>  <!-- 身体 -->
    <ellipse cx="322" cy="660" rx="42" ry="27"/>      <!-- 左腮红 -->
    <ellipse cx="702" cy="660" rx="42" ry="27"/>      <!-- 右腮红 -->
    <!-- 眼睛 + 状态附属图形 -->
  </g>
</g>
```

**6 个状态之间只有眼睛与附属图形不同**，底板、身体、腮红完全一致。这意味着新增一个状态只需要改这几行，身体不用重画。

| 状态 | 眼睛 | 附属 |
| --- | --- | --- |
| `idle` | 竖长条 62×130 @ y=468 | 无 |
| `work` | 压扁 66×74 @ y=518 | 无 |
| `think` | 上移变细 62×120 @ y=445 | 右上三颗气泡 |
| `wow` | 拉长 62×170 @ y=440 | 嘴巴（圆形描边） |
| `happy` | 弯月眼 `M367 570 Q415 490 463 570` | 无 |
| `sleep` | 横线 88×24 @ y=545 | 右上「Z」 |

`avatar/` 目录下的是**带底板**版本（整块 1024×1024 珊瑚/配色底），`mascot/` 是**透明底**版本，两者角色本体完全一致。

## 3. 三端如何消费

### 3.1 token 语法

```
mascot:<palette>          省略状态 = idle
mascot:<palette>:<state>
```

- `palette`：1 珊瑚 / 2 森林 / 3 天空 / 4 丁香 / 5 奶油（反色）
- `state`：`idle` / `work` / `think` / `wow` / `happy` / `sleep`

规则唯一真源在 `internal/buddy/avatar_mascot.go` 的 `ParseMascot` / `MascotToken`。三端都必须与它逐条对齐（手机 `mobile/src/chat/buddies.ts`、Web `web/src/features/Sidebar/BuddySection.tsx`）。

### 3.2 素材如何分发

| 端 | 存放位置 | 渲染方式 |
| --- | --- | --- |
| 桌面 | `internal/ui/assets/mascot/*.svg`（`go:embed`） | 预光栅化成 256px Bitmap 后 `Painter.Image` |
| 手机 | `mobile/src/chat/mascot-assets.ts`（内嵌字符串） | `react-native-svg` 的 `SvgXml` |
| Web | `web/src/lib/mascot-assets.ts`（内嵌字符串） | 转 `data:image/svg+xml` 给 `<img>` |

三份素材由同一批文件生成，**不要手改其中任何一份**：改素材 → 重跑生成脚本 → 三端一起更新。

桌面预光栅化的理由：SVG 每帧按 40px 重画要跑一遍解析、路径扁平化与裁剪；侧栏同时出现几十个伙伴时不可忽略。缓存见 `internal/ui/buddy_mascot_avatar.go` 的 `mascotBitmap`。

### 3.3 状态与动效

**桌面**（`renderMascotBuddyAvatar`）：

- token 里写了具体状态（非 idle）就尊重它；
- 只写了配色时按运行态推导：running → `work`，未读/空闲 → `idle`，阻塞 → `wow`，完成 → `happy`；
- 动效只动整体（以底边中点为轴心做轻微的缩放/位移/旋转），节奏按状态区分，定义在 `mascotTransform`。

**手机**（`MascotView`）：同一套状态映射，动效改用 `Animated` 的 `translateY` + `scale`。

**Web**：静态显示（侧栏 18px，动效没有意义）。

### 3.4 与 AgentAvatar 的关系

两套预设并存、互不干扰：

- `mascot:*` → 官方吉祥物，完整插画，表情画在图里；
- `agent:<shape>:<color>` → LobeHub 程序化头像，单色剪影 + 引擎实时画眼睛。

`DefaultAvatar` 已改为 `mascot:1`（珊瑚色）。老数据里的 `agent:*` 仍原样解析，不做迁移。

## 4. App 图标的落点

| 位置 | 说明 |
| --- | --- |
| `assets/icon/cofellow-icon.png` | 桌面主图标源（1024×1024，内容占 92%） |
| `assets/icon/cofellow-icon.svg` | 矢量源 |
| `assets/icon/tray-16.png` / `tray-32.png` | 托盘图标（单色剪影，非彩色） |
| `internal/hostnotify/tray-32.png` | `go:embed` 的托盘图标副本 |
| `resources/icon.png` | 打包用 256×256 |
| `web/public/cofellow-icon.svg` | Web 端 / 内嵌前端引用 |
| `web/public/favicon*.{svg,png}` | favicon |
| `internal/webstatic/static/cofellow-icon.svg` | 内嵌前端产物（gitignore，构建时生成） |
| `mobile/assets/icon.png` | 手机主图标（满铺方形） |
| `mobile/assets/adaptive-icon.png` | Android 自适应前景（内容占 66%） |
| `mobile/assets/notification-icon.png` | 通知栏单色剪影（透明底 + 挖空眼睛） |
| `mobile/android/.../mipmap-*/*.webp` | 已生成的 Android 图标（不入库，由脚本同步） |

### 4.1 为什么托盘用单色剪影而不是完整图标

托盘图标在 32px 下，完整插画的眼睛只有 4px，糊成一团。用整只角色的实心剪影（珊瑚色、透明底）在任何面板主题下轮廓都清楚。

### 4.2 Android 图标不会自动更新

Expo CNG 只在首次生成 `android/` 时跑 prebuild，之后改了 `assets/icon.png` 不会反映到 mipmap。`mobile/scripts/build-android.sh` 每次构建前调用 `sync-android-icons.sh` 同步，避免「以为换了、实际还是旧的」。

`iconBackground` 也已从旧深蓝 `#0b0b0d` 改为珊瑚 `#FF6B4A`。

## 5. 如何新增一个 mascot 状态

1. 在原始素材里改眼睛与附属图形，保持 `viewBox` 与身体部分不变；
2. 重跑素材生成（`internal/ui/assets/mascot/` 的 30 个文件）；
3. 重跑 `mobile/src/chat/mascot-assets.ts` 与 `web/src/lib/mascot-assets.ts` 的生成脚本；
4. 在 `internal/buddy/avatar_mascot.go` 的 `MascotStates` 里加上新状态；
5. 手机 `MASCOT_STATES`、Web 的 `MASCOT_STATES` 同步；
6. 桌面 `mascotTransform` 加对应动效；手机 `MASCOT_ANIMATION` 同步；
7. 跑 `TestMascotAssetsCoverAllCombinations` —— 它会检查每个（配色, 状态）组合都有素材，漏了直接失败。

### 如何新增一个配色

1. 素材里加一套色值（底板/身体/腮红/眼睛）；
2. `internal/buddy/avatar_mascot.go` 的 `MascotPalettes` 与 `MascotPalette` 常量扩展，同步改 `MascotPaletteMax`；
3. `mascotAssetName`（桌面）、`PALETTE_NAMES`（手机/Web 两份）加上新名字；
4. 手机/Web 的 `parseMascot` 上界一起改。

## 6. 验证

```bash
# 桌面
CGO_ENABLED=0 go build ./...
CGO_ENABLED=1 go test ./internal/buddy/ ./internal/webapi/ ./internal/ui/ ./test/arch/

# 手机
npm --prefix mobile run typecheck
npm --prefix mobile test

# Web
cd web && npx tsc -b
```

离屏验收图（人工看一眼）：

```bash
CGO_ENABLED=1 go test ./internal/ui/ -run TestMascotGridRenders -v
# /tmp/cofellow_mascot_grid.png：5 配色 × 6 状态
```
