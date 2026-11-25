# 设计令牌与视觉基线

> **实现口径（2026-11-17 决策）**：Go 版采用 **Lobe MyGo 默认 token**（`theme.Apply(c)`），不再逐项复刻 Zai 色板；本文件保留为原版布局、状态色、圆角/字号规则的参考，凡是 Lobe 组件内部样式以 Lobe token 为准。详见 [11-ui-library.md](11-ui-library.md) 与 [README.md](README.md)「已确定的技术决策」。

> 用途：给用纯 Go + mygo 原生框架重写 GUI 的会话直接照抄。
> 数值来源仅限本仓库源码/文档；`packages/ui/src/styles.css` 中引用的 Tailwind 默认色阶
> （`--color-neutral-*`、`--color-sky-*`、`--color-green-*` 等）在本仓库没有覆写，括号内
> oklch 为其实际解析值（Tailwind v4 默认主题），hex 为近似换算，均标 `≈`。

## 1. 主题体系

### 1.1 可选模式与解析顺序

| 项目 | 规则 | 源码 |
| --- | --- | --- |
| 用户可见选项 | System / Light / Dark | `DESIGN.md:61-66` |
| 持久化枚举 | `light`、`dark`、`zai-light`、`zai-dark`、`system` | `packages/ui/src/useTheme.ts:3` |
| 规范化 | `light` → `zai-light`，`dark` → `zai-dark`；旧值只做兼容 | `packages/ui/src/useTheme.ts:21-25` |
| System | 读 `prefers-color-scheme`，解析成 `zai-light` / `zai-dark` | `packages/ui/src/useTheme.ts:9-19,58-70` |
| 默认值 | 无持久化值时默认 `zai-dark` | `packages/ui/src/useTheme.ts:86`、`packages/ui/src/store/index.ts:314`、`docs/ui/default-theme.md:5` |
| 应用方式 | 根节点加 `.dark`（仅深色）并加 `.theme-zai-light` / `.theme-zai-dark` | `packages/ui/src/useTheme.ts:66-68` |

### 1.2 CSS 层叠顺序（决定最终值）

```
:root 基础变量 + @theme（默认 light，fallback）   styles.css:89-96,175-375
  ↓ .dark（默认 dark，fallback）                  styles.css:377-552
  ↓ .theme-zai-light（Light 主题覆盖）             styles.css:554-718
  ↓ .theme-zai-dark（Dark 主题覆盖）               styles.css:720-884
```

- Zai Dark 同时带 `.dark` 与 `.theme-zai-dark`，未在 Zai 块声明的 token 继承 `.dark`。
  已确认只继承 3 个：`--color-resize-handle`、`--color-voice-input-surface`、`--color-voice-input-wave`。
- Zai Light 不带 `.dark`，未在 Zai 块声明的 token 继承 `@theme` 默认值；已确认只有
  `--color-icon-blue`、`--color-icon-purple`、`--color-markdown-inline-code`、`--color-resize-handle`、
  `--color-voice-input-*` 及字体/字号 token 继承。
- 组件层只看语义 token，不依赖 primitive 色阶（`docs/ui/zai-themes.md:13`）。

## 2. 颜色令牌

### 2.1 语义色总表（Zai Light / Zai Dark 优先）

| token | Zai Light | Zai Dark | 用途 | 源码行 |
| --- | --- | --- | --- | --- |
| `--color-background` | `#f8f8f8` | `#161616` | 页面/工作区底色 | `styles.css:558` / `styles.css:723` |
| `--color-background-alt` | `color-mix(#f8f8f8 70%, transparent)` = `rgba(248,248,248,.7)` | `color-mix(#2b2b2b 60%, transparent)` = `rgba(43,43,43,.6)` | 次级页面区域（macOS 窗口根） | `styles.css:560` / `styles.css:725` |
| `--color-background-win-alt` | `#ececee` | `#2b2b2b` | Windows/Linux/Web 窗口根 | `styles.css:559` / `styles.css:724` |
| `--color-header` | `#ffffff` | `#202020` | 顶栏结构面 | `styles.css:577` / `styles.css:742` |
| `--color-panel` | `#ffffff` | `#202020` | 面板结构面 | `styles.css:578` / `styles.css:743` |
| `--color-sidebar` | `#f0f0f0` | `#161616` | 侧栏结构面 | `styles.css:579` / `styles.css:744` |
| `--color-surface` | `rgba(13,13,13,.03)` | `rgba(255,255,255,.05)` | 低层级容器 | `styles.css:580` / `styles.css:745` |
| `--color-surface-hover` | `rgba(13,13,13,.05)` | `rgba(255,255,255,.10)` | 低层级容器 hover | `styles.css:582` / `styles.css:747` |
| `--color-hover` | `rgba(13,13,13,.05)` | `rgba(255,255,255,.05)` | 通用 hover 背景 | `styles.css:575` / `styles.css:740` |
| `--color-selected` | `rgba(13,13,13,.05)` | `rgba(255,255,255,.10)` | 列表/tab 选中 | `styles.css:576` / `styles.css:741` |
| `--color-card` | `#ffffff` | `#2b2b2b` | 标准卡片 | `styles.css:583` / `styles.css:748` |
| `--color-card-selected` | `var(--color-input)` = `#ffffff` | `var(--color-input)` = `#2b2b2b` | 选中卡片 | `styles.css:584` / `styles.css:749` |
| `--color-card-border` | `var(--color-border)` | `var(--color-border)` | 卡片边框 | `styles.css:585` / `styles.css:750` |
| `--color-popover` | `#ffffff` | `#2b2b2b` | 弹窗/浮层背景 | `styles.css:586` / `styles.css:751` |
| `--color-popover-border` | `var(--color-border)` | `var(--color-border)` | 浮层边框 | `styles.css:589` / `styles.css:754` |
| `--color-popover-header` | `#f8f8f8` | `#202020` | 浮层头部 | `styles.css:588` / `styles.css:753` |
| `--color-menu` | `#ffffff` | `#2b2b2b` | 下拉/上下文菜单 | `styles.css:638` / `styles.css:803` |
| `--color-menu-hover` | `#f0f0f0` | `#363636` | 菜单项 hover | `styles.css:639` / `styles.css:804` |
| `--color-input` | `#ffffff` | `#2b2b2b` | 输入框背景 | `styles.css:590` / `styles.css:755` |
| `--color-input-focused` | `var(--color-input)` = `#ffffff` | `var(--color-input)` = `#2b2b2b` | 聚焦输入框背景 | `styles.css:591` / `styles.css:756` |
| `--color-input-border` | `var(--color-border)` | `var(--color-border)` | 输入框边框 | `styles.css:592` / `styles.css:757` |
| `--color-input-border-hover` | `var(--color-border-hover)` | `var(--color-border-hover)` | 输入框 hover 边框 | `styles.css:593` / `styles.css:758` |
| `--color-input-border-focused` | `var(--color-border-hover)` = `rgba(13,13,13,.15)` | `var(--color-border-hover)` = `rgba(255,255,255,.15)` | 输入框聚焦边框（Zai 下弱化，不用品牌色） | `styles.css:594` / `styles.css:759` |
| `--color-foreground` | `var(--color-neutral-900)` ≈ `#171717`（oklch 20.5% 0 0） | `var(--color-neutral-100)` ≈ `#f5f5f5`（oklch 97% 0 0） | 主阅读文字 | `styles.css:652` / `styles.css:817` |
| `--color-foreground-subtle` | `color-mix(neutral-900 70%, transparent)` ≈ `rgba(23,23,23,.7)` | `color-mix(neutral-300 60%, transparent)` ≈ `rgba(212,212,212,.6)` | 元数据、说明 | `styles.css:653` / `styles.css:818` |
| `--color-foreground-subtlest` | `color-mix(neutral-900 40%, transparent)` ≈ `rgba(23,23,23,.4)` | `color-mix(neutral-300 30%, transparent)` ≈ `rgba(212,212,212,.3)` | 占位、弱提示 | `styles.css:655` / `styles.css:820` |
| `--color-foreground-inverse` | `#ffffff` | `#000000` | 深底/状态色上的文字 | `styles.css:657` / `styles.css:822` |
| `--color-border` | `rgba(13,13,13,.10)` | `rgba(255,255,255,.10)` | 默认边框/分隔线 | `styles.css:573` / `styles.css:738` |
| `--color-border-hover` | `rgba(13,13,13,.15)` | `rgba(255,255,255,.15)` | 边框 hover | `styles.css:574` / `styles.css:739` |
| `--color-accent` | `#ebf4ff` | `#001d3d` | 弱强调块/选中高亮 | `styles.css:570` / `styles.css:735` |
| `--color-brand` | `#000000` | `#ffffff` | 关键强调、链接、活动指示 | `styles.css:561` / `styles.css:726` |
| `--color-primary` | `#000000` | `#ffffff` | 主按钮底色 | `styles.css:640` / `styles.css:805` |
| `--color-primary-foreground` | `#ffffff` | `#000000` | 主按钮文字 | `styles.css:641` / `styles.css:806` |
| `--color-secondary` | `#e6e6e6` | `#363636`（继承 `.dark:472`） | 次按钮底色 | `styles.css:642` / `styles.css:807` |
| `--color-success` | `#1e8a3e` | `#46bf72` | 成功语义 | `styles.css:658` / `styles.css:823` |
| `--color-success-foreground` | `#ffffff` | `#000000` | 成功填充上的文字 | `styles.css:659` / `styles.css:824` |
| `--color-success-surface` | `#eaf7ee` | `rgba(70,191,114,.16)` | 成功 chip/banner | `styles.css:648` / `styles.css:813` |
| `--color-success-surface-foreground` | `#166b32` | `#87d9a4` | 成功 chip 文字 | `styles.css:649` / `styles.css:814` |
| `--color-warning` | `#e07b00` | `#ff8a30` | 警告语义 | `styles.css:664` / `styles.css:830` |
| `--color-warning-foreground` | `#ffffff` | `#000000` | 警告填充上的文字 | `styles.css:666` / `styles.css:832` |
| `--color-warning-surface` | `color-mix(srgb, #e07b00 12%, transparent)` = `rgba(224,123,0,.12)` | `rgba(255,138,48,.16)` | 警告 chip/banner | `styles.css:667` / `styles.css:833` |
| `--color-warning-surface-foreground` | `#914e00` | `#ffa159` | 警告 chip 文字 | `styles.css:668` / `styles.css:834` |
| `--color-destructive` | `#e03131` | `#ff5c5c` | 危险/错误语义 | `styles.css:662` / `styles.css:827` |
| `--color-destructive-foreground` | `#ffffff` | `#ffffff`（显式修正，不用 inverse） | 危险填充上的文字 | `styles.css:663` / `styles.css:828-829` |
| `--color-destructive-surface` | `rgba(224,49,49,.10)` | `rgba(255,92,92,.16)` | 危险 chip/banner | `styles.css:669` / `styles.css:835` |
| `--color-destructive-surface-foreground` | `#b42020` | `#ff8585` | 危险 chip 文字 | `styles.css:670` / `styles.css:836` |
| `--color-diff-added` | `#1e8a3e` | `#46bf72` | Diff 新增 | `styles.css:671` / `styles.css:837` |
| `--color-diff-added-foreground` | `#ffffff` | `#000000` | Diff 新增文字 | `styles.css:672` / `styles.css:838` |
| `--color-diff-removed` | `#e03131` | `#ff5c5c` | Diff 删除 | `styles.css:673` / `styles.css:839` |
| `--color-diff-removed-foreground` | `#ffffff` | `#000000` | Diff 删除文字 | `styles.css:674` / `styles.css:840` |
| `--color-interaction-ask-surface` | `#ebf4ff` | `#001d3d` | AskUserQuestion 旧兼容面 | `styles.css:643` / `styles.css:808` |
| `--color-interaction-ask-foreground` | `#0066dd` | `#80beff` | AskUserQuestion 旧兼容文字 | `styles.css:644` / `styles.css:809` |
| `--color-interaction-ask-fill` | `rgba(70,191,114,.20)` | `rgba(70,191,114,.24)` | 倒计时进度填充 | `styles.css:645` / `styles.css:810` |
| `--color-interaction-confirmation-surface` | `#eaf7ee` | `rgba(70,191,114,.16)` | 所有等待徽标（统一绿色） | `styles.css:646` / `styles.css:811` |
| `--color-interaction-confirmation-foreground` | `#166b32` | `#87d9a4` | 等待徽标文字 | `styles.css:647` / `styles.css:812` |
| `--color-progress-surface` | `var(--color-blue-50)` oklch(97% .014 254.604) | `rgba(70,130,240,.16)` | 进行中（连接/恢复/更新） | `styles.css:650` / `styles.css:815` |
| `--color-progress-surface-foreground` | `var(--color-blue-700)` oklch(48.8% .243 264.376) | `var(--color-blue-300)` oklch(80.9% .105 251.813) | 进行中文字/指示 | `styles.css:651` / `styles.css:816` |
| `--color-idle-task` | `#9e77ed` | `#7b5ce5` | 空闲时段任务标签 | `styles.css:660` / `styles.css:825` |
| `--color-idle-task-surface` | `#f5f3ff` | `#160d38` | 空闲任务标签底 | `styles.css:661` / `styles.css:826` |
| `--color-remote-foreground-muted` | `#595959` | `#b3b3b3` | 远程向导/设备卡辅助文字 | `styles.css:654` / `styles.css:819` |
| `--color-resize-handle` | 继承 `@theme` = `var(--color-sky-500)` oklch(68.5% .169 237.323) | 继承 `.dark` = `var(--color-sky-400)` oklch(74.6% .16 232.661) | 桌面拖动指示线 | `styles.css:205` / `styles.css:384` |
| `--color-user-message-bubble` | `rgba(13,13,13,.05)` | `rgba(255,255,255,.08)` | 用户消息气泡 | `styles.css:581` / `styles.css:746` |
| `--color-tag` | `#e6e6e6` | `#363636` | 胶囊标签；行内代码背景也复用它 | `styles.css:688` / `styles.css:854` |
| `--color-markdown-inline-code` | `var(--color-tag)` = `#e6e6e6` | 继承 `@theme` → `var(--color-tag)` = `#363636` | Markdown 行内代码背景 | `styles.css:235`、`docs/design/markdown-inline-code-token.md:7` |

### 2.2 默认 fallback 主题（仅作底层兜底）

| token | 默认 light（`@theme`） | 默认 dark（`.dark`） | 源码行 |
| --- | --- | --- | --- |
| `--color-background` | `neutral-50` oklch(98.5% 0 0) | `neutral-900` oklch(20.5% 0 0) | `styles.css:201` / `377-380` |
| `--color-background-alt` | `color-mix(neutral-100 60%, transparent)` | `color-mix(neutral-800 60%, transparent)` | `styles.css:202` / `381` |
| `--color-header` / `panel` / `sidebar` | `neutral-100` / `neutral-100` / `neutral-100` | `neutral-900` / `neutral-900` / `neutral-950` | `styles.css:229-231` / `403-405` |
| `--color-surface` | `color-mix(neutral-950 3%, transparent)` | `color-mix(white 5%, transparent)` | `styles.css:232` / `406` |
| `--color-card` / `popover` / `menu` / `input` | `white` | `neutral-800` / `neutral-800` / `neutral-950` / `neutral-800` | `styles.css:236-245,295` / `409-416,468` |
| `--color-foreground` | `neutral-700` oklch(37.1% 0 0) | `neutral-200` oklch(92.2% 0 0) | `styles.css:309` / `486` |
| `--color-border` | `color-mix(neutral-950 10%, transparent)` | `color-mix(neutral-50 10%, transparent)` | `styles.css:225` / `399` |
| `--color-accent` | `sky-50` oklch(97.7% .013 236.62) | `color-mix(sky-950 50%, transparent)` | `styles.css:222` / `396` |
| `--color-brand` | `sky-400` oklch(74.6% .16 232.661) | `sky-500` oklch(68.5% .169 237.323) | `styles.css:204` / `383` |
| `--color-success` / `warning` / `destructive` | `green-600` / `yellow-600` / `red-600` | `green-500` / `yellow-500` / `red-500` | `styles.css:315-321` / `492-498` |
| `--color-idle-task` | `violet-600` oklch(54.1% .281 293.009) | `violet-400` oklch(70.2% .183 293.541) | `styles.css:317` / `494` |
| `--color-progress-surface` | `blue-50` oklch(97% .014 254.604) | `blue-950` oklch(28.2% .091 267.935) | `styles.css:307` / `484` |
| `--color-progress-surface-foreground` | `blue-700` oklch(48.8% .243 264.376) | `blue-300` oklch(80.9% .105 251.813) | `styles.css:308` / `485` |

### 2.3 其他常被重写的 token

| token | Zai Light | Zai Dark | 说明 | 源码 |
| --- | --- | --- | --- | --- |
| `--color-toast` | `#ffffff` | `#2b2b2b` | Toast 底 | `styles.css:683` / `849` |
| `--color-tooltip` | `#f0f0f0` | `#2b2b2b` | Tooltip 底 | `styles.css:684` / `850` |
| `--color-tooltip-foreground` | `#0d0d0d` | `#f8f8f8` | Tooltip 文字 | `styles.css:685` / `851` |
| `--color-tooltip-tag` | `#e6e6e6` | `#363636` | Tooltip 内 Kbd | `styles.css:686` / `852` |
| `--color-tab` / `--color-tab-active` | `#f0f0f0` / `#ffffff` | `#202020` / `#161616` | Tab 默认/激活 | `styles.css:635-636` / `800-801` |
| `--color-find-highlight` | `#fff4eb` | `#542500` | 查找命中 | `styles.css:571` / `736` |
| `--color-find-highlight-active` | `#ffb26b` | `#ff8a30` | 当前命中 | `styles.css:572` / `737` |
| `--color-lucide-subtlest-opacity` | `0.4` | `0.3` | 三级图标不透明度 | `styles.css:656` / `821` |

### 2.4 颜色使用硬规则

- 页面根 `bg-background + text-foreground`；普通容器 `bg-card` 或 `bg-surface`；浮层 `bg-popover` / `bg-menu`；通用 hover `bg-hover`，选中 `bg-selected`（`DESIGN.md:238-247`）。
- 禁止用 `text-white/60`、`border-white/10`、裸十六进制等一次性值（`DESIGN.md:247`）。
- `*-surface` 必须配对应 `*-surface-foreground`，surface 前景在四套主题下至少 4.5:1 对比（`DESIGN.md:152`）。
- 等待徽标统一用 confirmation 绿色，不要用 `--color-success` 代替（`DESIGN.md:161`）。
- Diff 必须用 `--color-diff-*`，不能借用 success/destructive（`DESIGN.md:553`）。
- Lucide 次级/三级前景：浅色 40%、深色 30%，整图标不透明描边后整体混色（`DESIGN.md:254`、`styles.css:313,490,656,821`）。

## 3. 字体与字号

### 3.1 字体栈

| 用途 | 值 | 源码 |
| --- | --- | --- |
| UI Sans | 仓库未定义 `--font-sans`，使用 Tailwind v4 默认：`-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", "Noto Sans", Arial, sans-serif, "Apple Color Emoji", "Segoe UI Emoji", "Segoe UI Symbol", "Noto Color Emoji"` | `packages/ui/src/styles.css` 无 `--font-sans`；Tailwind v4 默认 |
| UI Mono | `ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", "Microsoft YaHei UI", "Microsoft YaHei", "PingFang SC", "Noto Sans CJK SC", monospace` | `packages/ui/src/styles.css:178-180` |
| 日文界面 Mono | 在通用栈前插 `Hiragino Sans`、`Hiragino Kaku Gothic ProN`、`Yu Gothic UI`、`Meiryo`、`Noto Sans CJK JP`、`Noto Sans JP` | `packages/ui/src/styles.css:159-164` |
| 韩文界面 Mono | 插 `Apple SD Gothic Neo`、`Malgun Gothic`、`Noto Sans CJK KR`、`Noto Sans KR` | `packages/ui/src/styles.css:166-171` |
| 终端字体（独立） | `ui-monospace, SFMono-Regular, "SF Mono", Menlo, Monaco, Consolas, "Cascadia Mono", "JetBrains Mono", "MesloLGS NF", "Hack Nerd Font", monospace` | `packages/ui/src/terminal/TerminalSession.tsx:41-42` |

### 3.2 `--ui-font-size` 与 `text-ui-*` 公式

`--ui-font-size` 默认 `14px`，可设 12–20px（`packages/ui/src/styles.css:91`、`packages/ui/src/lib/uiFontSize.ts:3-5`、`docs/ui/settings-appearance.md`）。

| 工具类 | 公式 | 14px 时 | 源码 |
| --- | --- | ---: | --- |
| `text-ui-settings-title` | `--ui-font-size + 10px`，行高 `4/3` | 24px / 32px | `styles.css:182-183`、`DESIGN.md:289-293` |
| `text-ui-settings-title-lg` | `--ui-font-size + 16px`，行高 `1.2` | 30px / 36px | `styles.css:184-185` |
| `text-ui-xl` | `--ui-font-size + 4px` | 18px | `styles.css:186`、`DESIGN.md:276` |
| `text-ui-lg` | `--ui-font-size + 2px` | 16px | `styles.css:187`、`DESIGN.md:277` |
| `text-ui-base` | `--ui-font-size` | 14px | `styles.css:188`、`DESIGN.md:278` |
| `text-ui-caption` | `--ui-font-size - 1px` | 13px | `styles.css:189`、`DESIGN.md:279` |
| `text-ui-sm` | `--ui-font-size - 2px` | 12px | `styles.css:190`、`DESIGN.md:280` |
| `text-ui-xs` | `--ui-font-size - 4px` | 10px | `styles.css:191`、`DESIGN.md:281` |
| `text-ui-2xs` | `--ui-font-size - 5px` | 9px | `styles.css:194`、`DESIGN.md:282` |
| `text-mobile-input-safe` | 固定 `16px`，不随设置缩放 | 16px | `styles.css:198`、`DESIGN.md:296-298` |

约束：
- 只改 `--ui-font-size`，绝不改 `html` / `document.documentElement.style.fontSize`（`DESIGN.md:22,300`）。
- `text-ui-2xs` 仅限工作流图轴面（刻度、通道码、单位后缀），其他用途视为缺陷（`DESIGN.md:284-287`）。
- 图标、间距、圆角等 `rem` 几何不随字号缩放（`DESIGN.md:301`）。

### 3.3 语义角色与 Markdown 字号

| 角色 | 令牌/字重 | 源码 |
| --- | --- | --- |
| 正文、常用按钮、工作区/区块标题 | `text-ui-base font-normal` | `DESIGN.md:313,319` |
| 次级说明、Tooltip 正文、Markdown 行内代码 | `text-ui-sm` | `DESIGN.md:315,321-322` |
| 徽标、计数、极弱元数据、Tooltip 快捷键 | `text-ui-xs` | `DESIGN.md:316,321` |
| Markdown 正文/链接/表格/消息容器 | `text-ui-base` | `DESIGN.md:329-335` |
| Markdown 行内代码 | `font-mono text-ui-sm` | `DESIGN.md:332` |
| 代码块正文 | 默认 14px，可由代码预览设置覆盖 | `DESIGN.md:333` |
| 代码块头部 | `text-ui-base` | `DESIGN.md:334` |
| Markdown h1 | `text-ui-xl font-semibold` | `packages/ui/src/components/ai-elements/message.tsx:454` |
| Markdown h2 | `text-ui-lg font-semibold` | `message.tsx:455` |
| Markdown h3 / h4 | `text-ui-base font-semibold` | `message.tsx:456-457` |
| Markdown h5 | `text-ui-base font-medium` | `message.tsx:458` |
| Markdown h6 | `text-ui-base font-normal` | `message.tsx:459` |
| Markdown 标题间距 | 统一 `mt-6 mb-4`（24px / 16px） | `docs/design/markdown-heading-spacing.md:5-6` |
| Markdown 阅读行高 | `leading-[1.75]`，`tracking-wide` | `message.tsx:2003` |
| 按钮默认行高 | `text-ui-base/relaxed`（Tailwind `leading-relaxed` 1.625） | `button.tsx:10,29` |

### 3.4 三套独立字号来源（不要混用）

| 内容 | 来源 | 默认 / 范围 | 源码 |
| --- | --- | --- | --- |
| 界面文字 | `--ui-font-size` | 14px / 12–20px | `packages/ui/src/lib/uiFontSize.ts:3-5` |
| 代码块、文件预览、完整 Diff | `codePreviewSettings.fontSizePx` → `--diffs-font-size` | 12px / 12–20px | `packages/ui/src/lib/codePreviewSettings.ts:18-24`、`store/index.ts:112-115`、`code-viewer.tsx:721-722`、`diff-viewer.tsx:72-73` |
| 集成终端 | xterm `fontSize`（不归 Appearance 管） | 13px / 6–72 | `TerminalSession.tsx:417,62-66`、`docs/ui/settings-appearance.md` |

Diff/代码字体族必须复用 `--diffs-font-family: var(--font-mono)`（`code-viewer.tsx:721`、`diff-viewer.tsx:72`、`docs/design/markdown-inline-code-token.md:11`）。

## 4. 间距 / 圆角 / 尺寸

### 4.1 间距：4px 基准

| 场景 | 值 | 源码 |
| --- | --- | --- |
| 基准单位 | `4px`（Tailwind `--spacing: 0.25rem`） | `DESIGN.md:354` |
| 图标与文字紧贴 | 4px | `DESIGN.md:358` |
| 紧凑控件内边距、行内 gap | 8px | `DESIGN.md:359` |
| 密集列表项、菜单行 | 12px | `DESIGN.md:360` |
| 标准卡片/面板内边距 | 16px | `DESIGN.md:361` |
| 大区块、对话框内部 | 20–24px | `DESIGN.md:362` |
| 主卡片横向内边距 | 16px | `DESIGN.md:502` |
| 菜单外壳内边距 | 通常 `p-1`（4px） | `DESIGN.md:513` |
| 菜单选项垂直间距 | 固定 2px（`gap-0.5`） | `DESIGN.md:515` |
| Side Header tab 间距 | 4px（`gap-1`） | `docs/design/workspace-independent-panels.md:50` |
| 底部终端 tab 左内边距 | 8px（`pl-2`） | `docs/design/workspace-independent-panels.md:51` |

### 4.2 圆角层级

Tailwind 默认半径（仓库未覆写 `--radius-*`）：`rounded-sm` 4px、`md` 6px、`lg` 8px、`xl` 12px、`2xl` 16px。
其中 md=6px、xl=12px 在仓库文档中被明确引用（`docs/design/workspace-independent-panels.md:7`）。

| 层级 | 半径 | 适用 | 源码 |
| --- | --- | --- | --- |
| 内容容器第一层 | `rounded-xl` (12px) | 卡片、聊天气泡、工具块、组合输入外壳 | `DESIGN.md:378-382` |
| 容器第二层 | `rounded-lg` (8px) | 嵌套容器 | `DESIGN.md:380` |
| 容器第三层 | `rounded-md` (6px) | 再嵌套 | `DESIGN.md:380` |
| 最小容器 | `rounded-sm` (4px) | 最低层级，不再下降 | `DESIGN.md:380` |
| 基础控件 | `rounded-lg` (8px) | Button、菜单触发器、Input、Textarea、Select 触发器 | `DESIGN.md:400` |
| 控件在 `lg` 父容器内 | `rounded-md` (6px) | 按最近圆角父容器降级 | `DESIGN.md:402-407` |
| 控件在 `md`/`sm` 父容器内 | `rounded-sm` (4px) | 同上 | `DESIGN.md:406` |
| 对话框外壳 | `rounded-2xl` (16px) | Dialog/Alert/Confirm | `DESIGN.md:412` |
| 预览类对话框 | `rounded-xl` (12px) | 仅聊天附件、反馈截图、CUA 截图预览 | `DESIGN.md:413` |
| 菜单/选项浮层 | `rounded-lg` (8px) | Dropdown、ContextMenu、Select 面板、`@`/`/` 建议面板 | `DESIGN.md:419` |
| 菜单项 hover/选中 | `rounded-md` (6px) | 选项行 | `DESIGN.md:420` |
| 菜单项内嵌套控件 | `rounded-sm` (4px) | 子控件 | `DESIGN.md:421` |
| 子菜单 | `rounded-lg` (8px) | 每个子菜单独立重开层级 | `DESIGN.md:422` |
| 独立 Popover（非菜单） | `rounded-xl` (12px) | 普通浮层 | `DESIGN.md:424` |
| 胶囊/圆形 | `rounded-full` | 仅限刻意胶囊或圆点 | `DESIGN.md:427-429` |

**`rounded-2xl` 白名单例外**（不得外扩）：主聊天输入壳及其拖拽覆盖层、会话状态浮层、Side Pane 全视图浮动 composer/抽屉/答案气泡、Toast、品牌图标底板（`DESIGN.md:386-394`）。
主聊天输入壳在支持 `corner-shape: squircle` 时用 `border-radius: 32px`，用户气泡用 `24px`（`styles.css:2346-2370`）。

### 4.3 尺寸基线

| 项目 | 值 | 源码 |
| --- | --- | --- |
| 图标尺寸档位 | `size-3` 12px、`size-3.5` 14px、`size-4` 16px、`size-5` 20px、`size-6` 24px | `DESIGN.md:438` |
| 默认 UI 图标 | `size-4` (16px) | `DESIGN.md:444` |
| 控件高度档位 | `h-6` 24px、`h-7` 28px、`h-8` 32px、`h-9` 36px | `DESIGN.md:439` |
| 方形图标按钮 | `size-6` / `size-7` / `size-8` / `size-9` | `DESIGN.md:440` |
| 常规输入框 | 倾向 `h-9`；紧凑过滤/内联可用 `h-7` / `h-8` | `DESIGN.md:450` |
| Lucide 线宽 | 全局 `1.5` | `docs/ui/lucide-stroke-width.md:5-7` |
| 滚动条 | 宽/高 `14px`，thumb 最小 `32px`，`border: 3px transparent`，`border-radius: 9999px`，底色 `--color-border` | `styles.css:891-916` |

**Button `size` 变体实际值**（`packages/ui/src/components/ui/button.tsx:27-38`）：

| size | 高度/尺寸 | 圆角 | 默认图标 |
| --- | --- | --- | --- |
| `xs` | `h-5` (20px) | `rounded-sm` | `size-2.5` |
| `sm` | `h-6` (24px) | 继承外壳 | `size-3` |
| `default` | `h-7` (28px) | 继承外壳 | `size-3.5` |
| `lg` | `h-8` (32px) | `rounded-lg` | `size-4` |
| `icon-xs` | `size-5` | `rounded-sm` | `size-2.5` |
| `icon-sm` | `size-6` | 继承外壳 | `size-3` |
| `icon` / `icon-md` | `size-7` | `icon-md` 为 `rounded-lg` | `size-4` |
| `icon-lg` | `size-8` | `rounded-lg` | `size-4` |

> 注意：Button 基础类默认写的是 `rounded-md`（`button.tsx:10`），但设计规范要求基础控件默认 `rounded-lg`（`DESIGN.md:400`）。`lg`/`icon-md`/`icon-lg` 已显式 `rounded-lg`；重写时应以设计规范为准。

**Input `size` 变体实际值**（`packages/ui/src/components/ui/input.tsx:8-17`）：

| size | 高度 | 圆角 |
| --- | --- | --- |
| `xs` | `h-5` | `rounded-sm` |
| `sm` | `h-6` | `rounded-md` |
| `default` | `h-7` | `rounded-md` |
| `lg` | `h-8` | `rounded-lg` |

**Select 触发器**与 Input 同构：`xs h-5`、`sm h-6`、`default h-7`、`lg h-8`（`select.tsx:30-34`）。
菜单/选项行最小高度 `min-h-7`（`select.tsx:154`）。

> 注意：DESIGN 建议常规输入框优先 `h-9`（36px，`DESIGN.md:450`），但 `Input` 组件默认是 `h-7`（28px，`input.tsx:13-14`）；实际业务里大量表单显式写 `h-9`（如 `DirectoryBrowser.tsx:239`、`RemoteConnectionFields.tsx:623`）。重写时建议：表单主输入 36px，工具条/过滤器 28px。

## 5. 阴影、层级与动效

### 5.1 阴影层级

| 层级 | 用法 | 源码 |
| --- | --- | --- |
| Base | 无阴影，靠背景对比 | `DESIGN.md:578` |
| Surface | 极弱边框分隔 | `DESIGN.md:579` |
| Overlay | 菜单、Popover、Dialog 用 `shadow-md` | `DESIGN.md:580`、`dropdown-menu.tsx:45`、`popover.tsx:30`、`dialog.tsx:69` |
| Attention | `shadow-lg` 仅 Toast、重要浮动卡、少量强调面板 | `DESIGN.md:581` |
| 低层级卡片 | `shadow-xs` / `shadow-sm` 用于工具卡/紧凑卡 | `ToolCallBlocks/renderers/switch-mode.tsx:78`、`AnimatedSidePanePanel.tsx:976` |
| 组合输入柔光 | `--shadow-composer-soft: 0 1px 3px rgb(0 0 0 / 4%), 0 6px 18px rgb(0 0 0 / 4%)` | `styles.css:555` |
| Toast 壳 | `bg-toast/60` + 背景模糊 + `rounded-2xl` | `DESIGN.md:188` |

### 5.2 z-index 约定（从组件归纳，无集中 token）

| 层 | z-index | 示例 | 源码 |
| --- | --- | --- | --- |
| 工作区拖动把手 | `z-10` | Sidebar resize handle | `WorkspaceShellLayout.tsx:2734` |
| 对话框关闭按钮 | `z-20` | Dialog close | `dialog.tsx:80` |
| Dialog 遮罩/内容 | `z-50` | `fixed inset-0 z-50`、内容 `z-50` | `dialog.tsx:40,69` |
| Tooltip | `z-50` | Tooltip content | `tooltip.tsx:64` |
| Popover / Dropdown / Select | `z-[60]`（必须高于 Tooltip） | `popover.tsx:30`、`dropdown-menu.tsx:45,253`、`select.tsx:106` |
| Toast | `z-[9999]` | 四种定位分支 | `toast.tsx:61-67` |

规则：可交互浮层（菜单/Select/Popover）必须高于被动 Tooltip，Tooltip 不得覆盖选项（`DESIGN.md:522`）。

### 5.3 动效时长与缓动

| 名称/用途 | 值 | 源码 |
| --- | --- | --- |
| 逐词/逐字浮现 | `300ms ease-out`（`--zcode-reveal-duration` / `--zcode-reveal-ease`） | `styles.css:1117-1122,1132-1135` |
| 整块入场 | `260ms cubic-bezier(0.16,1,0.3,1)` | `styles.css:1120-1121,1160-1168` |
| 折叠收起 | `300ms ease-in-out` | `styles.css:1174-1180` |
| Turn navigator 入场 | `180ms ease-out` | `styles.css:1030-1046` |
| 草稿提示 waterfall | `260ms cubic-bezier(0.22,1,0.36,1)` | `styles.css:1058-1075` |
| 工具进度 indeterminate | `1.2s ease-in-out infinite` | `styles.css:1008-1020` |
| 渐变扫光 | `4s linear infinite` | `styles.css:972` |
| 图片加载 shimmer | `1.8s linear infinite` | `styles.css:1102` |
| 点赞/点踩回弹 | `450ms cubic-bezier(0.34,1.56,0.64,1)`；粒子 `560ms cubic-bezier(0.16,1,0.3,1) 60ms` | `styles.css:1224,1239` |
| 远程连接呼吸 | `1.8s ease-in-out infinite` | `styles.css:1344-1345` |
| 更新进度扫光 | `1.15s cubic-bezier(0.65,0,0.35,1) infinite` | `styles.css:1366` |
| Browser Use 呼吸 | `900ms ease-in-out infinite` | `styles.css:1413` |
| 通用交互过渡 | 以 `duration-100/150/200` 为主（组件统计），`transition-colors` 最多 | `packages/ui/src/components/ui/*`、`styles.css:1132` |
| 浮层进出 | `duration-100` + `fade-in-0` / `zoom-in-95` | `dialog.tsx:40,69`、`dropdown-menu.tsx:45` |
| reduced-motion | 所有动画均有 `prefers-reduced-motion` 关闭分支 | `styles.css:1022-1028,1077-1081,1202-1214` |

设计原则：快、低戏剧化，只做淡入、缩放、方向滑入；避免长时/弹簧/玩趣动画（`DESIGN.md:589-594`）。

## 6. 断点与响应式

仓库没有 `tailwind.config.*`，断点为 Tailwind v4 默认值；`compact-web` 为仓库自定义 variant。

| 断点 | 值 | 角色 | 源码 |
| --- | --- | --- | --- |
| `sm:` | `40rem` / 640px | 对话框宽度、按钮排列、小屏修正 | `DESIGN.md:617` |
| `md:` | `48rem` / 768px | 网格列数、表单布局扩展 | `DESIGN.md:618` |
| `lg:` | `64rem` / 1024px | 桌面工具栏显隐、次级信息密度 | `DESIGN.md:619` |
| `xl:` | `80rem` / 1280px | 聊天与复杂内容排布 | `DESIGN.md:620` |
| `2xl:` | `96rem` / 1536px | 宽屏阅读宽度上限，不改变常规页面行为 | `DESIGN.md:621` |
| `compact-web` | `< 40rem` 且根节点无任何 desktop 平台类 | 手机/窄 Web 布局修正；仅 CSS，不复制条件到 JS | `styles.css:47-55`、`DESIGN.md:621` |
| 手机远控 | `< 767px`（JS 查询） | 移动远控导航折叠 | `WorkspaceShellLayout.tsx:145` |

规则：从无前缀布局开始，只加最少断点；优先改 `max-width`/`grid`/`flex`/可见性，不改组件语义；核心操作在所有断点可用（`DESIGN.md:604-628`）。

## 7. 工作区布局专用变量

### 7.1 运行时注入的 CSS 变量

| 变量 | 含义 | 取值 | 源码 |
| --- | --- | --- | --- |
| `--workspace-sidebar-width` | 侧栏用户宽度（展开值，持久化） | 默认/最小 264px，最大 50% 容器宽 | `WorkspaceShellLayout.tsx:152-157,1394` |
| `--workspace-sidebar-panel-width` | 侧栏实际占位宽度 | 展开=用户宽度；收起=4px（Windows 6px） | `WorkspaceShellLayout.tsx:1392-1393,508` |
| `--workspace-panel-radius` | 工作区面板圆角 | Windows 6；macOS ≥26 为 12，其余 macOS/未知 6；Linux/Web 12 | `WorkspaceShellLayout.tsx:1395`、`workspaceShellWindowChrome.ts:15-25` |
| `--workspace-resize-handle-inset` | 拖动指示线端点内缩 | 面板圆角 + 4px（Windows +6px） | `WorkspaceShellLayout.tsx:1396`、`workspaceShellWindowChrome.ts:27-31` |
| `--web-remote-navigation-height` | 手机远控导航高度 | 运行时像素值 | `WorkspaceShellLayout.tsx:1378-1384` |

### 7.2 工作区几何常量

| 项目 | 值 | 源码 |
| --- | --- | --- |
| 桌面外层留白 | 4px（Windows 6px） | `WorkspaceShellLayout.tsx:496-508`、`docs/design/workspace-independent-panels.md:13` |
| Sidebar 默认/最小宽度 | 264px / 264px | `WorkspaceShellLayout.tsx:153-154` |
| Sidebar 最大宽度 | 容器宽度 50% | `WorkspaceShellLayout.tsx:155` |
| Sidebar 键盘调整步长 | 16px | `WorkspaceShellLayout.tsx:158` |
| 会话与 Side Pane 间距 | 3px，承载拖动热区；关闭 Side Pane 不保留 | `docs/design/workspace-independent-panels.md:192-196` |
| Sidebar / Terminal 拖动热区 | 4px | `docs/design/workspace-independent-panels.md:38,60` |
| 拖动指示线 | 2px、`rounded-full`、`foreground-subtlest/50`；桌面用 `bg-resize-handle` | `WorkspaceShellLayout.tsx:2735-2737`、`docs/design/workspace-independent-panels.md:38,60` |
| 指示线沿面板边延伸 | `inset-y-[var(--workspace-panel-radius)]`；桌面用 `--workspace-resize-handle-inset` | `WorkspaceShellLayout.tsx:2735-2737` |
| 面板外框 | `bg-background` + `border-border` + `rounded-[var(--workspace-panel-radius)]` | `WorkspaceShellLayout.tsx:2818,3122`、`docs/design/workspace-independent-panels.md:33-36` |
| 会话/Side Pane 自动收起阈值 | 会话宽 < 480px 收起 Side Pane；< 360px 收起 Sidebar | `WorkspaceShellLayout.tsx:153,159` |
| 自动收起防抖 | 300ms | `WorkspaceShellLayout.tsx:160` |
| 终端默认展开占比 | 30% | `WorkspaceShellLayout.tsx:851` |

### 7.3 平台差异

| 平台 | 窗口/面板圆角 | 外层留白 | 窗口根背景 |
| --- | --- | --- | --- |
| Windows | 6px（`rounded-md`；非原生圆角时 `rounded-l-md`） | 6px | `bg-background-win-alt` |
| macOS Sequoia 及更早 / 未知版本 | 6px | 4px | `bg-background-alt` |
| macOS Tahoe 26+ | 12px | 4px | `bg-background-alt` |
| Linux | 12px（`rounded-xl`） | 4px | `bg-background-win-alt` |
| Web / 手机 | 12px | 0 | `bg-background-win-alt` |

源码：`workspaceShellWindowChrome.ts:20-24,41-44`、`docs/design/workspace-independent-panels.md:7,13-16,34`、`DESIGN.md:249-250`。

补充：Linux 桌面窗口外沿 shell 圆角为 `16px`（最大化 `0px`），内部工作区面板仍是 12px，二者不是同一层（`DESIGN.md:250`）。

## 8. Go/mygo 落地建议

### 8.1 建议文件结构

```text
internal/ui/components/
  theme_colors.go      // Color* 语义色
  theme_space.go       // Space* 间距
  theme_radius.go      // Radius* 圆角
  theme_type.go        // FontSize* / FontFamily / LineHeight
  theme.go             // 聚合入口 + Markdown 主题
```

### 8.2 建议常量分层（Go）

```go
// 颜色：语义名与 CSS token 一一对应，禁止在组件里写裸 RGB。
var (
    ColorBackground        = ui.RGB(0x16, 0x16, 0x16) // --color-background / Zai Dark
    ColorBackgroundAlt     = ui.RGBA(0x2b, 0x2b, 0x2b, 0.60)
    ColorHeader            = ui.RGB(0x20, 0x20, 0x20)
    ColorPanel             = ui.RGB(0x20, 0x20, 0x20)
    ColorSidebar           = ui.RGB(0x16, 0x16, 0x16)
    ColorSurface           = ui.RGBA(0xff, 0xff, 0xff, 0.05)
    ColorSurfaceHover      = ui.RGBA(0xff, 0xff, 0xff, 0.10)
    ColorHover             = ui.RGBA(0xff, 0xff, 0xff, 0.05)
    ColorSelected          = ui.RGBA(0xff, 0xff, 0xff, 0.10)
    ColorCard              = ui.RGB(0x2b, 0x2b, 0x2b)
    ColorCardSelected      = ui.RGB(0x2b, 0x2b, 0x2b)
    ColorPopover           = ui.RGB(0x2b, 0x2b, 0x2b)
    ColorMenu              = ui.RGB(0x2b, 0x2b, 0x2b)
    ColorMenuHover         = ui.RGB(0x36, 0x36, 0x36)
    ColorInput             = ui.RGB(0x2b, 0x2b, 0x2b)
    ColorForeground        = ui.RGB(0xf5, 0xf5, 0xf5)
    ColorForegroundSubtle  = ui.RGBA(0xd4, 0xd4, 0xd4, 0.60)
    ColorForegroundSubtlest= ui.RGBA(0xd4, 0xd4, 0xd4, 0.30)
    ColorBorder            = ui.RGBA(0xff, 0xff, 0xff, 0.10)
    ColorBorderHover       = ui.RGBA(0xff, 0xff, 0xff, 0.15)
    ColorAccent            = ui.RGB(0x00, 0x1d, 0x3d)
    ColorBrand             = ui.RGB(0xff, 0xff, 0xff)
    ColorPrimary           = ui.RGB(0xff, 0xff, 0xff)
    ColorPrimaryForeground = ui.RGB(0x00, 0x00, 0x00)
    ColorSuccess           = ui.RGB(0x46, 0xbf, 0x72)
    ColorWarning           = ui.RGB(0xff, 0x8a, 0x30)
    ColorDestructive       = ui.RGB(0xff, 0x5c, 0x5c)
    ColorDiffAdded         = ui.RGB(0x46, 0xbf, 0x72)
    ColorDiffRemoved       = ui.RGB(0xff, 0x5c, 0x5c)
    ColorIdleTask          = ui.RGB(0x7b, 0x5c, 0xe5)
    ColorIdleTaskSurface   = ui.RGB(0x16, 0x0d, 0x38)
    ColorRemoteMuted       = ui.RGB(0xb3, 0xb3, 0xb3)
    ColorResizeHandle      = ui.RGB(0x38, 0xbd, 0xf8) // Zai Dark = sky-400
)

// 间距：4px 基准。
const (
    Space1 = 4
    Space2 = 8
    Space3 = 12
    Space4 = 16
    Space5 = 20
    Space6 = 24
)

// 圆角：与 Tailwind 默认一致。
const (
    RadiusSm  = 4
    RadiusMd  = 6
    RadiusLg  = 8
    RadiusXl  = 12
    Radius2Xl = 16
    RadiusFull = 9999
)

// 字号：界面字号可调，代码/终端独立。
const (
    UIFontSizeDefault = 14
    UIFontSizeMin     = 12
    UIFontSizeMax     = 20
    FontSizeCodeDefault     = 12
    FontSizeTerminalDefault = 13
)
```

> 上面颜色示例按 Zai Dark 写；若重写目标只做单一深色主题，直接照抄这一组即可。若要做双主题，
> 建议用 `type Palette struct { ... }` + `ZaiLight` / `ZaiDark` 两个实例，而不是散落全局变量。

### 8.3 与现状 `theme.go` 的差异

现状：`apps/zcode-go/internal/ui/components/theme.go`，只定义一套 GitHub Dark 风格常量，无主题层。

| 类别 | 现状 | 问题 | 建议 |
| --- | --- | --- | --- |
| 背景 | `ColorBackground #0d1117`、`ColorSidebar #161616`、`ColorSurface #21262d` | 与 Zai Dark `#161616` / `#161616` / `rgba(255,255,255,.05)` 不一致 | 改用 Zai Dark 值 |
| 边框 | `ColorBorder #30363d`、`ColorBorderSubtle #24292f` | Zai Dark 是白色 10% / 15% 透明，不是固定灰 | 换成 `ui.RGBA` |
| 文字 | `ColorText #f0f6fa`、`ColorTextMuted #8b949e`、`ColorTextDim #6e7681` | Zai Dark `foreground = neutral-100`、subtle = neutral-300 60%、subtlest = 30% | 按语义重命名 |
| 品牌/主色 | `ColorPrimary #3b82f6`、`ColorPrimaryHover #2563eb` | Zai Light/Dark 的 brand 是纯黑/纯白，主按钮是 `primary`；`#3b82f6` 不对应任何 token | 拆成 `ColorBrand` / `ColorPrimary` / `ColorAccent` |
| 语义色 | `ColorSuccess #22c55e`、`ColorWarning #eab308`、`ColorDanger #ef4444`、`ColorInfo #0ea5e9` | 与 Zai `#46bf72` / `#ff8a30` / `#ff5c5c` 不一致；`Info` 无对应 token | 改为 success/warning/destructive，删除 Info 或映射到 progress |
| 缺失 token | 无 | `background-alt`、`header`、`panel`、`popover`、`menu`、`menu-hover`、`input`、`card-selected`、`surface-hover`、`hover`、`selected`、`border-hover`、`accent`、`brand`、`interaction-ask-*`、`interaction-confirmation-*`、`progress-*`、`idle-task-*`、`remote-foreground-muted`、`resize-handle`、`diff-*-foreground`、terminal 16 色、trajectory 5 色、git 状态色均缺失 | 按第 2 节补齐 |
| 间距/圆角/字号 | 无集中常量；`diff.go` 用 `Radius(6)`、`tool_card.go` 用 `Radius(8)`；字号硬编码 10–15 | 无统一节奏 | 新增 `theme_space.go` / `theme_radius.go` / `theme_type.go` |
| Markdown | `MarkdownDarkTheme` `FontSize: 13`，h1 1.4 / h2 1.25 | 与 `text-ui-base 14`、h1 18/h2 16、标题 `mt-6/mb-4` 不一致 | 正文 14，h1 18 semibold，h2 16 semibold，h3–h6 14 |
| 终端 | 无终端 token 结构 | 无法复用 16 色主题 | 按 `styles.css:760-781` 的 Zai Dark terminal 值建 `TerminalPalette` |

### 8.4 mygo 移植注意

- mygo 的 `ui.Radius(int)` 接受像素值，可直接使用 `RadiusXl = 12` 等常量；`ui.RGBA` 已存在于现状代码（`theme.go:29-33`），透明色可直接表达。
- `color-mix(... transparent)` 的结果是「原 RGB + 降低 alpha」；在自绘引擎里不需要真的做混色，直接设 alpha 即可（前提是绘制在已知背景上）。
- 图标建议统一 16px（`size-4`）与 1.5 线宽；紧凑按钮用 14px（`size-3.5`），小徽标用 12px（`size-3`）。
- 控件高度先落 `h-7 = 28px`（Button default / Input default），表单主输入可用 36px（`h-9`）。
- 对话框 `16px`、菜单 `8px`、容器第一层 `12px`、嵌套逐级 `8/6/4px`。
- 阴影优先级低于背景和边框：先用 `bg` + `border` 分层，再给浮层加阴影。

## 9. 未确认项

1. `--radius-sm/md/lg/xl/2xl` 在仓库内没有定义，第 4.2 节的 4/6/8/12/16px 来自 Tailwind v4 默认主题；仓库只通过 `docs/design/workspace-independent-panels.md:7` 明确确认 md=6px、xl=12px。sm/lg/2xl 的像素值未在仓库文档中确认。
2. `--font-sans` 未在仓库定义，第 3.1 节使用 Tailwind v4 默认栈；仓库只覆写了 `--font-mono`。
3. `--color-ring`、`--color-muted-foreground` 被组件引用（`styles.css:1691`、`badge.tsx:8`、`tabs.tsx:57`、`radio-group.tsx:28`），但仓库内没有定义。可能是上游 shadcn 主题应提供而当前缺失，属于潜在缺陷，未确认最终计算值。
4. 代码字号存在三处口径：DESIGN 说代码块正文默认 14px（`DESIGN.md:333`），`codePreviewSettings` 默认 12px（`codePreviewSettings.ts:23`），`CodeViewer`/`DiffViewer` 默认 prop 12px（`code-viewer.tsx:452`、`diff-viewer.tsx:61`）、`CodeBlock` 默认 14px（`code-block.tsx:258`）。实际产品以设置值 12px 为准，但文档未统一。
5. 默认 light/dark（fallback）大量颜色是 `var(--color-neutral-*)` 等 Tailwind 默认 oklch；第 2.2 节的 hex 是近似换算，精确值以 oklch 为准。
6. z-index 没有集中 token 或文档表格，第 5.2 节由组件实际类名归纳；`z-[60]`、`z-[9999]` 属于魔法数。
7. Side Pane 3px 间距只在 `docs/design/workspace-independent-panels.md:192-196` 有文字说明，未在 `WorkspaceShellLayout.tsx` 找到直接对应的 `3px` 类名；可能由 resizable 面板库内部尺寸产生。
8. 全局动画时长没有统一 token（只有 reveal/enter 两个变量）。第 5.3 节的 100/150/200ms 是组件 `duration-*` 使用统计，不是强制规范。
9. `text-ui-base/relaxed` 的 1.625 行高按 Tailwind `leading-relaxed` 推断；仓库只为 `text-ui-settings-title*` 定义了 `--line-height`，其余 `text-ui-*` 未定义行高变量。
10. 主题默认值存在两处入口：`docs/ui/default-theme.md:5` 写默认 `dark`，而代码统一规范化为 `zai-dark`（`useTheme.ts:86`、`store/index.ts:314`）。按代码为准。
11. 工作区面板圆角依赖运行时查询的 macOS 版本（`workspaceShellWindowChrome.ts:23`），未知版本按 6px；真实 macOS Tahoe 的 12px 未在本环境验证。
