# 平板与横屏适配（2026-12-08）

> 状态：已实现（待真机验收）
> 范围：`mobile/`（React Native 客户端）；服务端零改动。

---

## 1. 改动前的问题

| 现象 | 根因 |
| --- | --- |
| 平板上只能竖屏，系统把应用塞进中间一条窄列 | `app.json` 的 `orientation: "portrait"`，Expo 会写成 `android:screenOrientation="portrait"` |
| 即使解锁旋转，界面会被拉扁 | 全工程只有 3 处 `useWindowDimensions`，且都是算弹窗高度；列表/聊天/设置都是全宽单列 |
| 底弹层横贯整个平板 | 各弹层 `maxHeight: 70~88%` 贴底铺满宽度 |

## 2. 判定规则（单一事实来源）

`src/ui/breakpoints.ts` 是纯逻辑模块，被 vitest 直接覆盖：

| 常量/函数 | 值 | 说明 |
| --- | --- | --- |
| `TABLET_MIN_DP` | 600 | Android Material 的 compact / medium 分界 |
| `isTabletSize(w, h)` | `min(w,h) >= 600` | **短边判定**：平板竖屏（800×1280）与横屏（1280×800）都算平板；手机横屏（844×390）仍算手机 |
| `LIST_PANE_WIDTH` | 340 | 双栏左栏宽度 |
| `CONTENT_MAX_WIDTH` | 820 | 正文最大可读宽度 |
| `SHEET_MAX_WIDTH` | 560 | 宽屏浮卡最大宽度 |
| `centeredPadding(w, base)` | `max(base, (w-820)/2)` | 用**内边距**实现限宽，而不是固定宽度容器 |
| `activeSessionFromPath(p)` | `/chat/<id>` → id | 双栏左栏高亮当前会话 |

为什么用内边距而不是固定宽度容器：聊天气泡、附件格都按父容器**百分比**算宽。换成固定宽度容器会让这些百分比按新容器重算，观感突变；加内边距等价于「内容变窄、百分比仍相对内容宽度」，与手机排版一致。

## 3. 结构

```
app/_layout.tsx          根布局
└── <AdaptiveShell>      双栏仅在 isTablet && status==='ready' 时启用
    ├── 左栏 SessionsPanel docked   （常驻会话列表，自己吃安全区）
    └── 右栏 <Stack>                （聊天 / 设置 / 配对）

app/index.tsx            列表路由页：双栏下只画占位（避免两份列表）
src/sessions/sessions-screen.tsx  列表主体（受控面板，两种形态共用）
src/ui/sheet-layout.ts   弹层容器：窄屏贴底抽屉 / 宽屏居中浮卡
```

左栏渲染在导航屏**之外**，因此：

- 不能用 `useFocusEffect` 判断可见性（无 navigation 上下文）→ 面板改为接收 `focused` 属性；
- 不能自己 `Redirect` 整页 → 配对/连接态仍由导航栈内的页面处理；
- 行点击：**首次进会话 push，之后切换会话 replace**。全用 replace 会让栈里只剩聊天页，Android 返回键直接退出应用。

## 4. 各处适配

| 位置 | 处理 |
| --- | --- |
| `app.json` | `orientation: "default"`（Android 写 `unspecified`），`ios.supportsTablet: true` |
| 会话列表 | 抽成 `SessionsPanel`，`docked` 模式下去掉自己的 `SafeAreaView`（安全区由左栏吃）；当前会话行高亮 |
| 聊天页 | 双栏下隐藏返回键（只读详情页除外，它是 push 进来的独立一层）；正文与输入区按 `centeredPadding` 限宽 |
| 聊天页键盘 | 视口尺寸变化（旋转/分屏）时清零 `keyboardHeight`，否则横屏底部残留一块竖屏键盘高度的空白 |
| 设置页 | 正文限到可读宽度并居中 |
| 弹层 | 新增 `useSheetLayout()`：宽屏（`w>=600` 或 `w>h`）时居中浮卡 + 四角圆角 + 底部留白收敛；窄屏保持原贴底抽屉 |

## 5. 已知限制

- **手机横屏未做专门优化**：解锁后手机横屏也能用，但键盘会占掉大半高度，聊天体验不如竖屏。这是「全部解锁」选项的既定代价（用户明确选择零依赖方案，不引入 `expo-screen-orientation`）。
- **双栏下右栏不保留滚动位置**：切换会话用 `replace`，回到上一个会话时列表从最新处重新开始。
- **未做「列表折叠」**：平板上左栏始终占 340dp，没有加折叠按钮。

## 6. 验证

```bash
cd mobile
pnpm typecheck                       # 通过
pnpm test                            # 480 个用例通过（含 breakpoints 新增 15 个）
./scripts/build-android.sh release   # 需要真机/模拟器验收
```

真机验收要点：

1. 平板竖屏：应显示左右双栏，左栏常驻；
2. 平板转横屏：布局随旋转重排，无残留键盘空白；
3. 手机横屏：不出现左栏（短边判定），聊天页仍可正常输入；
4. 点左侧会话：右栏切换；系统返回键回到列表而不是退出应用；
5. 任选一个弹层（如模型选择）：平板上应为居中浮卡，不是整屏抽屉。

---

## 2026-12-11 补：为什么「已经改了 orientation 还是被塞进竖屏窄列」

小米平板用户报障的截图是典型的 **portrait 锁 + 系统 letterbox**：应用被系统塞进中间
一条竖屏窗口，两侧留出桌面背景；窗口短边刚好 ≥600dp，于是里面又开了双栏，看起来像
「横屏没适配」。

根因不在 JS：`app.json` 早已改成 `orientation: "default"`，但 **CNG 生成的
`mobile/android/` 是旧 prebuild 的产物**，`build-android.sh` 只在目录不存在时才跑
`expo prebuild`。于是复用的 `AndroidManifest.xml` 一直保留
`android:screenOrientation="portrait"`，之后所有 release APK（包括修复当天的构建）
仍然锁竖屏。

修复：

1. `mobile/scripts/build-android.sh` 每次构建前对照 `app.json` 校验
   `android:screenOrientation`；不一致先 `expo prebuild -p android --no-install`，
   仍未更新就直接改 manifest 兜底。以后改 orientation 不会再被旧 CNG 工程吞掉。
2. 已把本机构建目录里的旧值修正为 `unspecified`；重新出包即可。

结论：`orientation: "default"` 是必要条件，但**必须重新 prebuild / 重新出包**才生效；
只改 app.json 不改生成物，装上的 APK 仍然是旧行为。
