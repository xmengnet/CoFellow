# 00 · Web 设计系统

> 状态：已定稿（2026-11-22）。
>
> 约束范围：`apps/zcode-go/web` 的所有页面与组件。区域文档可以补充本区域的专属尺寸，但不得偏离本文件的 token、字号、间距、圆角、颜色语义和禁止清单。

## 1. 设计立场

LobeHub 的视觉不是“装饰出来的高级感”，而是四件事的收敛：

1. **单色优先**：主色是近黑/近白的单色，颜色只表达状态和层级，不做装饰。
2. **内容优先**：助手正文、思考、工具都不上卡片；只有真正浮起来的面（输入卡、浮层、弹窗）才有背景、边框、阴影。
3. **秩序优先**：4px 间距、12/14/16 三档正文、4/6/8/12 四档圆角，不靠“更小字号 + 更多徽标”制造信息密度。
4. **安静优先**：次要操作 hover 才出现，次要信息用 12px secondary，不用高饱和色、光晕、呼吸灯。

一句话：**先删层次，再加信息**。

## 2. 颜色 token

唯一允许写 HEX 的地方是 `web/src/ui/tokens.css`。组件只允许 `var(--color-*)`。

### 2.1 语义色

| Token | Light | Dark | 用途 |
| --- | --- | --- | --- |
| `--color-primary` | `#222222` | `#eeeeee` | 唯一主操作、焦点、链接 |
| `--color-primary-foreground` | `#ffffff` | `#000000` | 主色上的文字/图标 |
| `--color-success` | `#379d4a` | `#c4f042` | 成功 |
| `--color-warning` | `#ee9e0b` | `#ffb224` | 风险、等待 |
| `--color-error` | `#ec5e41` | `#f4416c` | 错误、危险 |
| `--color-info` | `#0072f5` | `#60b1ff` | 信息 |

状态底：`--color-success-bg`、`--color-warning-bg`、`--color-error-bg`、`--color-info-bg`，统一使用低透明度（浅色 8–12%，深色 14–18%），只用于小面积徽标/图标底，不用于整卡。

### 2.2 文字

| Token | Light | Dark | 用途 |
| --- | --- | --- | --- |
| `--color-text` | `#080808` | `#ffffff` | 主文字 |
| `--color-text-secondary` | `#666666` | `#aaaaaa` | 次级文字、标签 |
| `--color-text-tertiary` | `#999999` | `#6f6f6f` | 占位、说明、元数据 |
| `--color-text-quaternary` | `#bbbbbb` | `#555555` | 禁用 |

### 2.3 表面

| Token | Light | Dark | 用途 |
| --- | --- | --- | --- |
| `--color-bg-layout` | `#f8f8f8` | `#000000` | 页面画布、会话背景 |
| `--color-bg-container` | `#ffffff` | `#0d0d0d` | 主面板 |
| `--color-bg-container-secondary` | `#fbfbfb` | `#070707` | 次级面、代码块 |
| `--color-bg-elevated` | `#ffffff` | `#1a1a1a` | 输入卡、浮层、菜单 |
| `--color-bg-spotlight` | `#dddddd` | `#2d2d2d` | Tooltip |

### 2.4 边框与填充

| Token | Light | Dark | 用途 |
| --- | --- | --- | --- |
| `--color-border` | `#e3e3e3` | `#202020` | 强边 |
| `--color-border-secondary` | `#eeeeee` | `#1a1a1a` | 默认分割线 |
| `--color-fill` | `rgba(0,0,0,.12)` | `rgba(255,255,255,.16)` | 输入卡边框 |
| `--color-fill-secondary` | `rgba(0,0,0,.06)` | `rgba(255,255,255,.10)` | 按下态、选中底色 |
| `--color-fill-tertiary` | `rgba(0,0,0,.03)` | `rgba(255,255,255,.06)` | hover、用户气泡、弱填充 |
| `--color-fill-quaternary` | `rgba(0,0,0,.015)` | `rgba(255,255,255,.02)` | active、极弱底 |

### 2.5 使用硬规则

- 主色只给“发送”“唯一主按钮”“focus ring”“链接”。
- 普通按钮默认透明或 `--color-fill-tertiary`；不要常驻实心胶囊。
- 状态色只给状态徽标/图标；不要用红色描边包裹整张卡。
- 文字层级优先用 `--color-text` → `secondary` → `tertiary`，不要靠字号变大变小来表达层级。
- 禁止渐变、光晕、box-shadow 发光、彩虹色图标。

## 3. 字体与排版

| 角色 | 字号 / 行高 / 字重 |
| --- | --- |
| 正文、UI、Markdown | 14px / 1.5714 / 400 |
| 说明、元数据、标签 | 12px / 1.6667 / 400 |
| 强调、大控件 | 16px / 1.5 / 500–600 |
| 页面标题 | 24px / 1.33 / 600 |
| 区块标题 | 20px / 1.4 / 600 |
| Hero 标题（仅欢迎页） | 38px / 1.2 / 700 |
| 代码块 | 14px / 1.6，等宽 |
| 行内代码 | 12px，等宽 |

规则：

- 正文只有 **12 / 14 / 16** 三档；不要出现 10.5、11.5、12.5、13、13.5、14.5 这类字号。
- 标题只允许 20 / 24 / 30 / 38；区域标题优先 14/16，不要每个区块都 18/20。
- 中文字体回落到 `PingFang SC` / `Microsoft YaHei`；拉丁字体栈以 `Geist` 开头。Web 可选自托管 Geist，不要假设用户已安装。
- 等宽字体用于代码、路径、命令、参数；不要用等宽字体做普通标题。

字体栈：

```css
--font-sans: Geist, -apple-system, BlinkMacSystemFont, "Segoe UI Variable Display",
  "Segoe UI", Roboto, "Helvetica Neue", Arial, "HarmonyOS Sans SC",
  "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei UI", "Microsoft YaHei",
  ui-sans-serif, system-ui, sans-serif;
--font-mono: "Geist Mono", ui-monospace, SFMono-Regular, "SF Mono", Menlo,
  "Cascadia Code", Consolas, "HarmonyOS Sans SC", monospace;
```

## 4. 间距、圆角、尺寸

| 类别 | 允许值 |
| --- | --- |
| 间距 | 4 / 8 / 12 / 16 / 20 / 24 / 32 |
| 圆角 | 4（tag、chip）/ 6（小控件、输入）/ 8（按钮、卡片、行）/ 12（大面、浮层、输入卡） |
| 全圆 | 仅 pill、头像、圆形图标按钮 |
| 控件高度 | 28（小）/ 36（默认）/ 40（大） |
| 图标 | 12 / 14 / 16 / 18 / 20 |

禁止：

- gap 2/3/5/6/10/13/14；需要更紧时用 4，需要更松时用 8。
- 16px 圆角用于消息/工具/思考。
- 同一视图混用圆角和直角。
- 给每个控件都加 `border-radius: 9999px`。

## 5. 高度与阴影

| 层级 | 规则 |
| --- | --- |
| 画布 | 无边框、无阴影 |
| 普通内容（消息、思考、工具行） | 无背景、无边框、无阴影 |
| 次级面（代码块、展开详情） | `--color-bg-container-secondary`，无边框 |
| 输入卡 | `--color-bg-elevated` + 1px `--color-fill` + 12px 圆角 + `--shadow-composer` |
| 浮层/菜单 | `--color-bg-elevated` + 1px `--color-border-secondary` + 12px 圆角 + `--shadow-secondary` |
| 弹窗 | `--color-bg-elevated` + 12px 圆角 + `--shadow-modal` |

阴影值：

```css
--shadow-composer: 0 4px 4px rgba(0, 0, 0, 0.04);
--shadow-secondary: 0 8px 16px -4px rgba(0, 0, 0, 0.2);
--shadow-modal: 0 20px 20px -8px rgba(0, 0, 0, 0.24);
```

深色主题的 `--shadow-composer` 使用 `0 4px 4px rgba(0, 0, 0, 0.4)`；`--shadow-secondary` / `--shadow-modal` 与浅色一致。

## 6. 布局 token

| Token | 值 | 说明 |
| --- | --- | --- |
| `--nav-width` | 56px | 左侧全局导航 |
| `--sidebar-width` | 280px | 会话侧栏 |
| `--header-height` | 48px | 会话/侧栏共用头部高度（LobeHub 原版 44，Go Web 统一 48） |
| `--content-width` | 960px | 消息列与输入卡同轴宽度 |

消息列与输入卡必须使用同一个 `--content-width` 和同一套左右内边距（16px），保证左边界严格对齐。

## 7. 原语契约

新组件优先放在 `web/src/ui/primitives/`，使用 CSS Modules，不写内联样式。

| 原语 | 必须支持 |
| --- | --- |
| `ui-button` | `ui-button--primary` / `--ghost` / `--danger`；`--sm` 28 / 默认 36；pill 由区域样式补充 |
| `IconButton` | 24/28 方形；`ghost` / `active`；`aria-label` + `title`（已存在） |
| `ProductAvatar` | 28（消息）/ 64（欢迎页）方形圆角；使用 `/cofellow-icon.svg` |
| `Markdown` | GFM、代码高亮、代码复制、表格横滚、链接新窗口、无 raw HTML |
| `Popover` | 外部点击关闭、Esc 关闭、焦点回到触发器（本次输入区菜单先手写同等行为） |

交互原语必须满足：

- 所有可点击元素有 `:focus-visible` 轮廓（2px `--color-primary`，offset 2px）。
- hover 使用 `--color-fill-tertiary`，active 使用 `--color-fill-secondary`。
- 禁用态使用 `--color-text-quaternary` + `cursor: not-allowed`。
- 不在 hover 时改变布局尺寸。

## 8. 禁止清单

- 禁止在 `features/` 下新增内联 `style`；布局与状态样式写进 CSS Module。
- 禁止 `tokens.css` 之外出现 HEX。
- 禁止 12/14/16 之外的正文/UI 字号。
- 禁止 4/6/8/12 之外的圆角（pill/avatar 除外）。
- 禁止给助手正文、思考行、工具行加背景、边框、阴影。
- 禁止常驻彩色胶囊表达普通交互。
- 禁止 emoji 作为产品 logo 或功能图标。
- 禁止 `alert` / `prompt` / `confirm`；新代码使用 `Modal` 原语。
- 禁止用颜色单独表达状态；必须配文字或图标。
- 禁止为了“看起来丰富”增加徽标、描边、光晕、渐变。

## 9. 验收

- 页面只有三类表面：画布、次级面、浮起面。
- 主色为单色；蓝色只出现在 info/链接。
- 正文只有 12/14/16；标题只有 20/24/30/38。
- 所有间距是 4 的倍数。
- 所有控件有 hover、focus-visible、disabled 三态。
- 深色模式没有蓝黑底、没有发光、没有白色文字压在白底上。
- `pnpm --dir apps/zcode-go/web build` 通过，没有新增 TS 错误。
