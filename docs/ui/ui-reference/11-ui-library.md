# Lobe MyGo 组件库评估与采用方案

> 调研对象：
> - `github.com/lobehub/lobe-mygo`（Lobe UI 的 MyGo 原生实现，commit `d88b4ad`，2026-11-16）
> - `github.com/yldm-tech/ai-logo/mygo`（AI 品牌图标，v1.22.0，MIT，lobe-icons 分支）
>
> 结论先行：**可以作为基础控件层采用**，但它不是完整的 AI Chat UI——聊天时间线、ChatItem、MessageInput、CodeDiff、EditorSlashMenu 在库的 `TODO.md` 里仍标为「Not started」。原版 ZCode 的聊天/工具卡/diff/tab 条等需要我们用 Lobe 原语组合或自研。

## 0. 已确定决策（2026-11-17）

| 问题 | 决策 |
| --- | --- |
| 整体视觉 | **Lobe 默认视觉**：`theme.Apply(c)`，全应用统一 Lobe token；`00-design-tokens.md` 仅作原版布局/状态色参考 |
| 左侧栏收起 | **264px ↔ 完全隐藏**：用 `layout.DraggablePanel`(Left) 或自研 split，不用 `DraggableSideNav` 的 64px rail |
| 缺失的聊天组件 | **自研组合**：在 `internal/ui/{chat,composer,panes}` 用 Lobe 原语实现，不 fork 上游 |
| 窗口顶部 | **无工作区 tab 条**：保留原版结构，48px `WorkspaceHeader` 在会话列内 |
| 图标 | UI 用 `lucide`；provider/model 用 ai-logo，**只嵌入实际用到的品牌子集**（避免 29MB 全量） |

下面 §10 保留原始问题清单供追溯，均已按上表回答。

## 1. 编译兼容性（已实测）

在 `/tmp/lobe-compat` 建了一个独立 module，用 `replace` 指向本机 `~/VSCode/mygo`（v0.9.2），同时 import lobe-mygo 全部包 + ai-logo/mygo：

```go
require (
    github.com/lobehub/lobe-mygo v0.0.0
    github.com/yldm-tech/ai-logo/mygo v0.0.0
)
replace github.com/egoist/mygo => ../mygo   // 仅本地调试用，仓库依赖官方版本
```

`go build ./...` **退出码 0**。说明 lobe-mygo 虽然 `go.mod` 声明 mygo v0.8.4-pseudo，但 API 与 v0.9.2 兼容（至少本次 import 的全部组件）。

注意：lobe-mygo **没有版本 tag**（截至调研），`go get github.com/lobehub/lobe-mygo` 需要 pin commit 或使用 pseudo-version。建议：

```bash
go get github.com/lobehub/lobe-mygo@d88b4ad7f238950ed04a3be6a82501540330dbd6
go get github.com/yldm-tech/ai-logo/mygo@v1.22.0
```

若不想依赖未发版的库，可 vendor 到 `apps/zcode-go/third_party/lobe-mygo`，再按需修改（见 §6 自研建议）。

## 2. 它能提供什么

### 2.1 组件清单（79 个 catalog 条目）

| 分类 | 组件 |
| --- | --- |
| General | `action.Button`、`action.ActionIcon`、`action.ActionIconGroup`、`action.Segmented`、`action.CopyButton`、`layout.Block`、`display.Icon` |
| Layout | `layout.Divider`、`layout.DraggablePanel`、`layout.DraggableSideNav`、`layout.Grid`、`layout.GuideCard`、`layout.Header`(64)、`layout.Layout`、`layout.ScrollArea`、`layout.SideNav`(58 rail)、`layout.SortableList` |
| Navigation | `nav.Breadcrumb`、`nav.Burger`、`nav.ContextMenu`、`overlay.DropdownMenu`、`display.List`、`nav.Pagination`、`nav.Steps`、`nav.Tabs` |
| Data Display | `display.Accordion`、`display.AgentAvatar`、`display.Avatar`、`display.Empty`、`display.GroupAvatar`、`code.Highlighter`、`display.Hotkey`、`display.Image`、`markdown.Markdown`、`overlay.Popover`、`code.QRCode`、`display.Skeleton`、`code.Snippet`、`layout.SortableList`、`display.Tag`、`overlay.Tooltip` |
| Data Entry | `field.AutoComplete`、`field.Checkbox`、`field.ColorPicker`、`field.ColorSwatches`、`field.CopyButton`、`field.DatePicker`、`field.EditableText`、`form`、`field.HotkeyInput`、`field.ImageSelect`、`field.Input`、`field.InputNumber`、`field.InputOTP`、`field.InputPassword`、`field.Radio`、`field.Rate`、`field.SearchBar`、`action.Segmented`、`field.Select`、`field.Slider`、`field.Switch`、`field.TextArea`、`field.ToggleGroup`、`field.Upload` |
| Feedback | `feedback.Alert`、`feedback.Badge`、`feedback.Drawer`、`feedback.FloatingPanel`、`feedback.FloatingSheet`、`feedback.Modal`、`feedback.Progress`、`feedback.Result`、`feedback.Spin`、`feedback.Toast` |
| Typography | `display.Text` |
| Foundation | `theme`（`theme.Apply`、`theme.NewConfig`、`theme.TokensOf`）、`motion`（spring/transition 预设）、`lucide`（2300+ 图标） |

### 2.2 与「原版 UI」重合度高的部分

- **通用控件**：Button/ActionIcon/Input/TextArea/Select/Switch/Checkbox/Radio/Slider/Tag/Badge/Tooltip/Popover/DropdownMenu/ContextMenu/Modal/Drawer/Toast/Alert/Skeleton/Empty/Progress/Spin/Result——覆盖设置页、弹窗、表单、任务卡、状态徽标等大量场景。
- **AI 展示层**：`markdown.Markdown`（含 chat variant、`Animated` 流式逐字动画、代码块用 Highlighter）、`AgentAvatar`（按名字生成形状/颜色/眼睛状态）、`GroupAvatar`、`Highlighter`/`Snippet`——正好对应消息渲染。
- **布局**：`DraggableSideNav`（可拖拽/收起，280→64 rail）、`DraggablePanel`（右/左/上/下贴边面板，可拖拽/折叠）、`ScrollArea`（Lobe 细滚动条 + 边缘渐隐）、`Block`/`Grid`——覆盖外壳、侧栏、Side Pane、卡片网格。
- **窗口 chrome**：lobe-mygo 本身不做窗口按钮，但 MyGo 原生 `WindowOptions{TitleBarStyle: TitleBarHidden}` + `c.TitleBar()` + `Element.DragWindow()` 已支持隐藏标题栏、macOS 红绿灯内缩、Windows/Linux 系统窗控覆盖页面；lobe 的 `examples/desktop/titlebar.go` 是现成范例（38px 标题栏 + tab 条 + 导航）。
- **主题**：`theme.NewConfig(light, dark)` 允许用 ZCode 自己的 token 值替换 Lobe 默认值；`theme.Apply(c)` 跟随系统明暗。

### 2.3 它没有的（关键缺口）

`lobe-mygo/TODO.md` 明确列出：

- **Not started**：`CodeEditor`、`CodeDiff`、`HtmlPreview`、`EditorSlashMenu`、`chat` 子包（`ChatItem`、`MessageInput`、`ChatList`）。
- `DraggablePanel` 的 `top`/`bottom` placement 在 TODO 里标 P2 未完成（源码已有分支，需实测）。
- `Tabs` 只有 index 选中、无关闭/新增/溢出收缩；不能直接做 Side Pane tab 条。
- `DraggableSideNav` 收起后是 64px icon rail，不是「完全隐藏」；默认展开 280px，不是 264px。
- `DraggablePanel` 的 size 是 DIP 绝对值，不支持百分比（原版 Side Pane 45% / terminal 30%）。
- 无文件树、无终端、无内嵌浏览器（浏览器由 MyGo `webview` 提供，不在 Lobe 层）。
- 无「命令面板」专用组件（可用 Modal + SearchBar + List 组合）。
- 无 mention/slash 的内联 chip 编辑器；`TextArea` 是纯文本，需要自己叠 popover + 高亮层。

## 3. 覆盖矩阵（对照本仓库 00–10 文档）

| 原版 UI 需求 | 对应文档 | Lobe 组件 | 覆盖度 | 处理方式 |
| --- | --- | --- | :--: | --- |
| 窗口壳 / 标题栏 / 拖拽区 | 01 | MyGo `TitleBar` + `DragWindow` + 示例 titlebar | ✅ | 直接复用示例模式 |
| 左侧栏（264px、可拖、可收起） | 01/02 | `layout.DraggableSideNav` 或 `layout.DraggablePanel`(Left) | ⚠️ | 要精确 264→0 用 DraggablePanel；要 Lobe 风格 rail 用 DraggableSideNav |
| 主区三栏（会话/侧栏/终端） | 01 | `ui.SplitPercent` + `layout.DraggablePanel` | ⚠️ | 百分比用 MyGo Split；侧栏折叠用 DraggablePanel 或自研 |
| 会话时间线（虚拟滚动、turn 分组、回到底部） | 03 | 无；MyGo `ui.List`（虚拟）+ `layout.ScrollArea` | ❌ | 自研 `ChatTimeline` |
| 消息行（user/assistant/reasoning/tool） | 03 | `markdown.Markdown` + `display.AgentAvatar` + `action.ActionIconGroup` | ⚠️ | 自研 `MessageRow`，内部用 Lobe 展示件 |
| 工具调用卡（状态/折叠/输出） | 03 | `display.Accordion` + `layout.Block` + `code.Highlighter` | ⚠️ | 自研 `ToolCallCard` |
| Diff 查看器 | 03/05 | 无（CodeDiff 未开始） | ❌ | 自研/沿用 `internal/ui/components/diff.go` |
| 推理链 | 03 | `display.Accordion` + `markdown.Markdown` | ⚠️ | 组合 |
| Composer 输入卡 | 04 | `field.TextArea` + `action.ActionIcon` + `overlay.DropdownMenu` | ⚠️ | 示例 `examples/desktop/composer.go` 已给骨架 |
| @ 提及 / / 斜杠面板 | 04 | `field.AutoComplete` / `field.SearchBar` + `display.List` + `overlay.Popover` | ⚠️ | 自研 `ComposerPopover`；无内联 chip |
| 附件 / 图片 | 04 | `field.Upload` + `display.Image` + `display.Tag` | ✅ | 直接用 |
| 语音输入 | 04 | 无 | ❌ | 自研（P2） |
| 侧栏任务列表 | 02 | `display.List`（非虚拟）或 MyGo `ui.List` | ⚠️ | 自研行组件 + MyGo 虚拟列表 |
| 项目树 / 文件树 | 02 | `display.Accordion` + `display.List` | ⚠️ | 自研缩进树 |
| Side Pane tab 条（关闭/新增/收缩） | 05 | `nav.Tabs` 不够 | ❌ | 自研 `TabStrip`（参考示例 `tab.go`） |
| 代码/图片预览 | 05 | `code.Highlighter` / `display.Image` | ✅ | 直接用（行号/文件树另做） |
| PDF / Office 预览 | 05 | 无 | ❌ | 平台/自研（P2） |
| Git Review | 05 | 无 | ❌ | 自研（P1） |
| 终端 | 05 | 无 | ❌ | 自研（P1） |
| 内嵌浏览器 | 05 | MyGo `webview` | ✅ | 平台层 |
| 设置页 | 06 | `form` + `field.*` + `display.List` + `layout.Block` | ✅ | 直接用，按文档调间距 |
| 弹窗 / 确认 / 抽屉 / Toast | 07 | `feedback.*` | ✅ | 直接用 |
| 命令面板 | 07 | `feedback.Modal` + `field.SearchBar` + `display.List` | ⚠️ | 组合 + 键盘 glue |
| Automations / 插件商店 | 09 | `layout.Block/Grid` + `display.Tag` + `overlay.DropdownMenu` + `display.Empty/Skeleton` | ✅ | 直接用 |
| 手机远控 | 08 | `feedback.Drawer` + `nav.Burger` + `feedback.FloatingSheet` | ⚠️ | 布局可；连接链路 P2 |
| 图标 | 全部 | `lucide`（2300+）+ `ai-logo/mygo`（1320 品牌） | ✅ | 直接用 |

图例：✅ 直接可用；⚠️ 需组合/少量自研；❌ 库内没有，需自研。

## 4. 主题与视觉策略

### 4.1 Lobe 默认 token 已经很接近 Zai

Lobe 默认值（`pkg/theme/tokens_gen.go`）：

- Light：`BgLayout #f8f8f8`、`BgContainer #ffffff`、`Text #1f1f1f`、`Primary #222222`、`BorderRadius 8`、`FontSize 14`
- Dark：`BgLayout #0d0d0d`、`BgContainer #0d0d0d`、`Text` 接近白、`Primary` 接近白

对比 ZCode Zai（`00-design-tokens.md`）：Light `#f8f8f8`、Dark `#161616`、brand `#000/#fff`。**色系同为中性黑白**，直接采用 Lobe 默认不会明显跑偏；差异主要在圆角（Lobe 8/12 vs ZCode 面板 6/12、composer 16）和控件高度（Lobe 24/32/40 vs ZCode 28/32/36）。

### 4.2 两种接法

**方案 A（推荐）：Lobe 默认视觉 + 局部映射**
- 直接用 `theme.Apply(c)`，全应用统一 Lobe 观感。
- 需要精确复刻的地方（面板圆角、状态色、diff 色）用显式 token/颜色覆盖。
- 工作量最小，组件内部比例最协调。

**方案 B：把 Zai 色板映射进 `theme.NewConfig`**
- 用 `theme.NewConfig(lightTokens, darkTokens)` 把 ZCode 的 `background/panel/sidebar/foreground/border/brand/success/warning/destructive` 映射到 Lobe 的 `BgLayout/BgContainer/Text/Border/Primary/...`。
- 保留原版颜色，但 Lobe 组件的间距/圆角/字号仍是 Lobe 的，需要逐项调 `BorderRadius/ControlHeight/FontSize` 才能完全贴合 00 文档。
- 适合「必须视觉 1:1 复刻」的要求。

映射示例（方案 B）：

```go
cfg := theme.NewConfig(light, dark)
cfg.Apply(c) // root view 顶部

light.BgLayout = ui.RGB(0xf8, 0xf8, 0xf8)   // --color-background
light.BgContainer = ui.RGB(0xff, 0xff, 0xff) // --color-panel
light.Text = ui.RGB(0x17, 0x17, 0x17)       // --color-foreground
light.TextSecondary = ui.RGBA(0x17, 0x17, 0x17, 0x99)
light.BorderSecondary = ui.RGBA(0x0d, 0x0d, 0x0d, 0x1a)
light.Primary = ui.RGB(0, 0, 0)
light.PrimaryForeground = ui.RGB(0xff, 0xff, 0xff)
light.BorderRadius = 8
light.BorderRadiusLG = 12
light.ControlHeight = 32 // ZCode 控件 h-8=32 为主
```

## 5. 建议的依赖与包结构

```
apps/zcode-go/
├─ go.mod                     // + lobe-mygo (pin commit) + ai-logo/mygo v1.22.0
├─ internal/ui/
│  ├─ theme/                  // theme.NewConfig(Zai tokens)、几何常量（264/48/45%）
│  ├─ shell/                  // 标题栏、四区布局、侧栏、Side Pane 槽位
│  ├─ chat/                   // ChatTimeline、MessageRow、ToolCallCard、ReasoningCard
│  ├─ composer/               // ComposerShell、MentionPanel、SlashPanel、AttachmentBar
│  ├─ panes/                  // TabStrip、PreviewPane、DiffView、FileTree
│  └─ dialogs/                // Confirm、CommandPalette、PermissionCard
└─ internal/ui/legacy/        // 现有 chat.go/components 逐步迁移
```

原则：

- **通用控件不重写**：Button/Input/Select/Modal/Toast/Dropdown/Popover/Tooltip/List/Tag/Skeleton 全部用 Lobe。
- **AI 展示件用 Lobe**：Markdown、AgentAvatar、Highlighter、Snippet、Image。
- **工作区结构自研**：四区 shell、聊天时间线、composer、Side Pane tab 条、文件树、diff、终端。
- **图标**：UI 图标用 `lucide`；provider/model 图标用 ai-logo。

## 6. 必须自研的 8 个组件（按优先级）

| 优先级 | 组件 | 组合方式 | 工作量 |
| :--: | --- | --- | :--: |
| P0 | `ChatTimeline` | `layout.ScrollArea`（MVP）→ `ui.List`（虚拟化）+ turn 分组 + FollowEnd | 中 |
| P0 | `MessageRow` | `markdown.Markdown` + `AgentAvatar` + `ActionIconGroup` + `Block` | 小 |
| P0 | `ToolCallCard` | `Accordion` + `Block` + `Highlighter`/`Snippet` + `Tag` | 中 |
| P0 | `ComposerShell` | `field.TextArea` + `ActionIcon` + `DropdownMenu`（参考 examples/desktop/composer.go） | 中 |
| P0 | `TabStrip` | 自绘 row + `ActionIcon(X)` + `DropdownMenu`（参考 examples/desktop/tab.go） | 小 |
| P1 | `DiffView` | 沿用 `internal/ui/components/diff.go`，外层套 `Block`/`ScrollArea` | 小 |
| P1 | `FileTree` | `display.List`/`Accordion` + 缩进 + 图标 | 中 |
| P1 | `Terminal` | MyGo 自绘/伪终端（无 Lobe 对应） | 大 |

`CodeDiff`/`CodeEditor`/`EditorSlashMenu` 在 lobe-mygo 的 TODO 里未开始；如果希望「都用他的」，可以考虑给上游提 PR 或在本地 `third_party` 里补这三个组件，但这会引入维护成本。

## 7. 图标与品牌 logo

### 7.1 lucide

`pkg/lucide` 暴露全部 2300+ Lucide 图标为 Go 函数，例如：

```go
action.ActionIcon(c, lucide.PanelLeftClose(), action.ActionIconProps{
    Size: theme.Small, Title: "Toggle sidebar",
})
```

### 7.2 ai-logo

`github.com/yldm-tech/ai-logo/mygo`：

```go
import ailogo "github.com/yldm-tech/ai-logo/mygo"

svg, err := ailogo.Parse("OpenAI", ailogo.Color) // Mono/Color/Text/TextColor/Brand/BrandColor
if err == nil {
    ui.Icon(c, svg).FontSize(20)
}
```

- 1320 个品牌；126 providers / 67 models / 149 apps / 978 services。
- **注意体积**：`icons.zip` 约 29 MB，被 `//go:embed` 进包。只要引用该包，最终二进制可能增加约 29 MB（当前 app 约 15 MB）。
- 建议：只嵌入项目实际用到的 provider（OpenAI/Anthropic/Gemini/DeepSeek/Qwen/Mistral/Grok/Ollama 等 10–20 个），用 `ailogo.Read` 在构建期生成子集，或直接从 `packages/static-svg` 拷 SVG 到本仓库 `resources/providers/` 后 `ui.MustParseSVG`。

## 8. 可复用的示例代码（lobe-mygo/examples/desktop）

MIT 许可，可直接参考/改写：

- `titlebar.go`：38px 标题栏 + 拖拽区 + 红绿灯 inset + tab 条 + 前进后退 + 新建 tab。
- `tab.go`：可关闭 tab 的完整交互（hover 显示关闭、激活态阴影、宽度 40–200、min 150）。
- `sidebar.go` / `navitem.go`：侧栏导航 + 折叠。
- `content.go`：内容卡片 + 路由。
- `composer.go`：输入卡（rounded 20、TextArea、模式/模型 chip、发送按钮）。
- `page_settings.go`：设置表单（Form + Input/Switch/Select）。
- `workspacepanel.go`：Popover 工作区切换面板。

这些示例基本就是「Lobe 风格的 AI 桌面 app 骨架」，比我们现有 `internal/ui/chat.go` 完整得多。

## 9. 风险与待确认

1. **无版本 tag**：只能 pin commit；上游 API 仍在 Unreleased 变更中。
2. **DraggablePanel 只有 DIP**：Side Pane 45% / terminal 30% 需要自己按窗口尺寸换算，或用 MyGo `SplitPercent` 重写拖拽。
3. **DraggableSideNav 收起为 64px rail**：与原版「完全隐藏」不一致；需要选一种行为。
4. **聊天专用组件缺失**：库的「AI UI」目前主要是展示层（Markdown/Avatar/代码高亮），不是 ChatList/MessageInput。
5. **ai-logo 29MB 内嵌**：二进制体积。
6. **Lobe 控件高度 24/32/40**：与原版 28/32/36 有差异，需 token 覆盖或接受 Lobe 比例。
7. **`DraggablePanel` Top/Bottom** 在 TODO 中标未完成，终端面板需实测。
8. **许可证**：lobe-mygo MIT；ai-logo MIT（lobe-icons 分支，保留版权声明）。

## 10. 需要产品决策的问题

1. **主题**：全量 Lobe 默认视觉，还是把 Zai 色板映射进 Lobe token 保留原版观感？
2. **侧栏行为**：Lobe `DraggableSideNav`（280→64 图标 rail）还是原版 264px→完全隐藏？
3. **缺失的聊天组件**：在 `internal/ui` 自研（推荐，快），还是 fork/vendor lobe-mygo 补齐 ChatList/CodeDiff/EditorSlashMenu（统一但维护成本高）？
4. **ai-logo**：接受 +29MB 内嵌全量图标，还是只嵌入当前 provider 子集（推荐）？
5. **顶部 tab 条**：保留原版「无顶部工作区 tab」结构，还是采用 Lobe 示例的标题栏 tab 条（更像 Lobe 桌面 app）？
