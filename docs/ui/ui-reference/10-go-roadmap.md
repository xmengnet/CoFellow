# Go/mygo 复刻路线（现状差距 + 实施顺序）

> 面向 `apps/zcode-go`（mygo 原生自绘 UI）实现会话。布局事实以 00–09 文档为准，本文只做「差距盘点 + 落地顺序 + 验证清单」。
> 单机版裁剪：账号/分享/数据同步/远程链路 P2 暂不实现（见 README「单机版裁剪建议」）。

## 1. Go 侧现状（`apps/zcode-go`）

| 项 | 现状 | 与原版差距 |
| --- | --- | --- |
| 顶层布局 | `internal/ui/chat.go:102` `View()`：`Row` 左侧 `components.Sidebar` + 右侧 `Column`；Header 一行内嵌 `ui.Tabs("💬 Chat","📑 Files & Changes","⏱ Automations")` | 原版是「264px 侧栏 + 48px Header + 会话列/Side Pane 分栏 + 底部终端」四区布局；顶部 3 个 Tab 在原版不存在（原版是 Side Pane tab 条 + 主视图分支） |
| 会话消息 | `renderMessage`：user 右对齐 `MaxWidth(650)` 气泡、assistant 平铺 `MaxWidth(850)`；`ui.List` + `ListState{FollowEnd, FollowAnimation:&ui.Smooth}` | 缺 turn 分组、user 气泡 `rounded-xl rounded-tr-xs`、reasoning 折叠卡（现在默认展开）、工具卡状态机、组聚合、虚拟滚动 turn 粒度、状态面板、turn rail |
| 输入区 | 单行 `ui.TextInput` + Send/Stop（`chat.go:229-245`），placeholder 提示 Shift+Enter 但控件是单行 | 缺输入卡（rounded-2xl 边框容器）、多行 `TextArea`、工具栏（+、模式/模型/思考、附件、语音）、@// 弹层、队列、草稿居中形态 |
| 侧栏 | `components.Sidebar`：品牌 + 新建/导入 + 会话列表 | 缺项目树/任务分组视图、任务行悬浮操作、文件树、底部用量/计划区、拖拽改宽（原版 264px 起） |
| 右侧面板 | 无 | 缺 Side Pane 外壳、tab 条（48px）、26 类 tab、预览/Code/Diff、Git Review、终端、浏览器 |
| 弹窗/覆盖层 | 无统一弹窗层；question/plan 直接内联 | 缺 Dialog 契约（rounded-2xl/遮罩/宽度档）、ConfirmDialog、命令面板、任务搜索 |
| 组件库 | `internal/ui/components/`：artifact, automation, badge, diff, plan, question, reasoning, sidebar, theme, tool_card | 对应原版 00–09 各件；缺共享控件（Button 变体、Switch、Select、Popover、Tabs 自绘版） |
| 设计令牌 | `components/theme.go` 现有色板为 GitHub Dark 风格（如 `RGB(37,99,235)` 蓝） | 原版是 Zai Light/Dark（见 `00-design-tokens.md`），且缺 20+ 语义 token、间距/圆角/字号常量 |

## 2. mygo API 核对（已对照 `~/VSCode/mygo/ui/api_gen.go`）

**存在、可直接用**：

- 布局：`ui.Row/Column`、`Element.Fill/Grow/Width/Height/MinWidth/MaxWidth/Padding/Gap/AlignItems/Background/Border/BorderWidth/Radius/Clip`
- 分割：`ui.Split/SplitPercent/SplitVertical/SplitVerticalPercent(c, size|percent *float32/float32, first, second)`（`api_gen.go:2479-2570`）
- 列表：`ui.List(c, *ListState, n, rowFn)`；`ListState{Key, FollowEnd, FollowAnimation}`（滚动锚定/FollowEnd 可用）
- 折叠：`ui.Collapsible/CollapsibleBase`（工具卡折叠）
- 菜单/浮层：`ui.Popover/PopoverBase/PopoverMenuButton`、`Menu`
- 文本输入：`ui.TextInput/TextArea/TextAreaBuffer`、`Element.OnTextKey(fn TextKey bool)`（可拦 Enter/Shift+Enter）、`OnPaste`
- 交互态：`Element.Hovered/Pressed/Clicked/DoubleClicked/RightClicked/Sticky/KeyShortcuts`

**未找到 / 需自绘或另行确认（标未确认）**：

- 窗口拖拽区（原版 `[app-region:drag]`）：mygo 未见 `DragWindow` 等 API → 标未确认，可能需平台层。
- `Resizable` 面板 + 拖拽手柄：mygo 无现成组件；`Split` 自带拖拽即可覆盖「侧栏/面板」场景，但 3px/4px 手柄样式、键盘调节需自绘。
- `Tabs` 存在（`api_gen.go:2684`）但样式固定；原版 Side Pane tab 条（156→60px 收缩、关闭按钮、拖拽排序）需要自绘 tab 条。
- Sticky（`.Sticky()` 方法存在）在滚动容器内的行为与原版 `sticky bottom-0` dock 是否一致 → 实测确认。

## 3. 差距矩阵（单机版）

| 优先级 | 模块 | 对应文档 | 最小交付 |
| :--: | --- | --- | --- |
| **P0-0** | 组件库接入 | 11 | 引入 `lobe-mygo`（pin commit）+ `ai-logo/mygo`（provider 子集）；根视图 `theme.Apply(c)`；窗口标题栏按示例 `titlebar.go` |
| **P0-1** | 控件基线 | 00/11 | 用 Lobe 默认 token；仅对布局几何（264/48/45%/30%）与状态色做覆盖；禁止裸色值 |
| **P0-2** | App 外壳 | 01 | 264px 侧栏（↔完全隐藏）+ 会话列（min 360）+ Side Pane（45%）+ 终端槽位；4px 外沿；Header 48px；Split 拖拽 + 自动折叠阈值（480/360、300ms） |
| **P0-3** | 侧栏 | 02 | 任务列表（行高/图标/hover/选中）、新建任务、底部区；项目树/分组视图可后置 |
| **P0-4** | 会话时间线 | 03 | turn 分组、user 气泡、assistant markdown、reasoning 折叠、工具卡（pending/running/success/error + 折叠）、FollowEnd 锚定、回到底部 |
| **P0-5** | Composer | 04 | 输入卡、Lobe `TextArea` 多行、工具栏（+、发送/停止）、草稿居中 672px / 会话态宽度公式、队列条 |
| **P0-6** | Side Pane 外壳 | 05 | 48px tab 条（自绘）+ 内容 slot + keep-alive；先做 Code/Diff/Markdown 预览 + new-tab 启动页 |
| **P0-7** | 设置页外壳 | 06 | 左导航（68/268px）+ 内容列（896px）+ Lobe Form/List/Input + General/Appearance |
| **P0-8** | 弹窗契约 | 07 | `feedback.Modal/Drawer/Toast` + ConfirmDialog + 命令面板（Cmd+K） |
| P1-1 | 会话内阻塞卡 | 03/07 | 权限确认、AskUserQuestion、计划退出卡（dock 内非模态） |
| P1-2 | Git Review / 终端 | 05 | Git diff 面板、终端面板（多 tab） |
| P1-3 | Automations / 插件商店 | 09 | 主视图骨架 + 定时任务卡 + 编辑页 |
| P1-4 | 手机远控 Web | 08 | 单列 + 抽屉 + 移动 composer（无鉴权链路） |
| P2 | 账号/分享/数据同步/远程 | 06/07/08 | 单机版暂不实现 |
| P2 | 工作流全家桶/轨迹/Treemap/白板/语音 | 05 | 后置 |

## 4. 建议实施顺序（每步可独立验收）

1. **接入组件库**：按 11 引入 `lobe-mygo`（pin commit）与 `ai-logo/mygo`；根视图调用 `theme.Apply(c)`；先把窗口标题栏/composer/设置页换成示例骨架，验证编译与渲染。
2. **外壳骨架**：`ui.SplitPercent` + `layout.DraggablePanel` 复刻 01 的四区几何（264 / min360-52% / 45% / 30%），加 Header 48px 行与 4px 外沿；把 `View()` 的顶部 3-Tab 换掉。
3. **侧栏**：按 02 的任务行解剖实现列表（MyGo `ui.List` 虚拟化 + Lobe 原语行），加新建任务与底部区。
4. **会话时间线**：按 03 的 turn/消息/工具卡结构重写 `renderMessage`；`markdown.Markdown{Animated}` 流式渲染；推理默认收起；FollowEnd 滚动锚定。
5. **Composer**：按 04 重写输入区（`field.TextArea` + 工具栏 + 发送/停止 + 草稿/会话两形态），修正 Shift+Enter 语义（`OnTextKey` 拦截）。
6. **Side Pane 外壳 + 预览**：按 05 自绘 tab 条，先接 Code/Markdown/Diff 预览与 new-tab 启动页。
7. **设置 + 弹窗**：按 06/07 做设置外壳与弹窗；确认弹窗 + 命令面板。
8. **P1 面板与主视图**：Git、终端、Automations、插件商店、手机远控布局。

## 5. 跨页交互契约（易漏，实现时对照）

- 滚动：**唯一**纵向滚动 owner 是会话时间线视口；composer `sticky bottom-0`；`ListState.FollowEnd` 只在流式时跟随，用户上滚后 DETACHED，显示「回到底部」圆钮。
- 宽度对齐：消息列与 composer dock 必须同宽（草稿 672；会话态 <864 全宽 / ≥864 −96 上限 896 / ≥1280 −384 上限 1152）。
- 自动折叠：窗口 resize 停 300ms → conversation<480 收 Side Pane → <360 收侧栏；只收不放。
- keep-alive：Side Pane 的 browser/bash-output tab 必须保活；tab 关闭才销毁。
- 阻塞卡：权限/AskUserQuestion 在 dock 内渲染于 composer 之前，composer 保留挂载但隐藏。
- 字号：一律用 `text-ui-*` 语义角色（14px 基准）；代码/终端字号独立；不做 rem 缩放。
- 弹窗：`rounded-2xl`、遮罩 `bg-black/60`、Esc=取消、Enter=主操作（destructive/YOLO 除外）；按钮顺序 `[取消][确认]`。

## 6. 验收清单

- [ ] 对照 01 §2 线框图：四区尺寸与拖拽手柄命中区一致（3px/4px/2px 指示线）。
- [ ] 对照 02 §5 行解剖：任务行/项目行高度、图标尺寸、hover/选中/未读/运行中态齐全。
- [ ] 对照 03 §5–6：六类消息行 + 工具卡五态 + 折叠展开；滚动锚定/回到底部行为正确。
- [ ] 对照 04 §2：草稿居中 672px、会话态宽度公式、发送/停止/队列按钮判定。
- [ ] 对照 05 §5：tab 156→60px 收缩、关闭按钮、新增按钮、keep-alive。
- [ ] 对照 06/07：设置 Row 网格、弹窗宽度档与按钮顺序。
- [ ] 明暗两主题（Lobe 默认 / System）可切换，无裸色值；必要时仅在 diff/终端/状态徽标使用显式语义色。
- [ ] 键盘：Cmd/Ctrl+K 命令面板、Cmd/Ctrl+N 新建任务、Cmd/Ctrl+W 关 tab、Esc 关弹层。

## 7. 未确认（需实现侧实测）

- mygo `.Sticky()` 在滚动容器内是否等效 `position: sticky`（composer dock 需要；也可用「时间线 Grow(1) + composer Shrink(0)」的 flex 兄弟替代）。
- `layout.DraggablePanel` 的 Top/Bottom placement 在源码中有分支但上游 TODO 标 P2 未完成，终端面板需实测。
- `layout.DraggablePanel` 只接受 DIP，Side Pane 45%/terminal 30% 需要按窗口尺寸换算；或用 `ui.SplitPercent` 自绘。
- 自绘 tab 条（156→60px 收缩、关闭、新增）与 Lobe `nav.Tabs` 的取舍：建议自绘。
- ai-logo 的 29MB `icons.zip` 体积影响：确认只嵌入 provider 子集后的实际增量。
