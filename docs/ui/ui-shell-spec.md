# Spec：原生 GUI 外壳接入 Lobe MyGo（P0-0）

> 状态：**P0-0 已完成**（2026-11-18，验证见 [ui-shell-handoff.md](ui-shell-handoff.md)）｜ 关联：[ui-reference/README.md](ui-reference/README.md)
> 后续步骤 P0-4（会话时间线）的 spec 见本文件 §8。
>
> **2026-12-09 复核**：本文是逐次增补的规格合集（§8–§18），除 **§10 的 IME 部分、
> §11 的滚轮回看、§17 的终端选区**随终端插件化（换 `github.com/egoist/mygo/plugins/terminal`）
> 移交 libghostty-vt 之外，其余（侧栏拖拽、终端抽屉布局归属、字号阶梯、窗口圆角、
> 导航历史、按会话右侧面板与逐题澄清）仍是当前实现。作废部分已在对应小节标注。

## 1. 背景

`apps/zcode-go` 当前 GUI 由 `internal/ui/chat.go` 手写：左侧 `components.Sidebar`（240px）、顶部一行内嵌 `ui.Tabs("💬 Chat","📑 Files & Changes","⏱ Automations")`、消息 `MaxWidth(650/850)`、单行 `TextInput`。与 `packages/ui` 原版结构差距见 [ui-reference/10-go-roadmap.md](../archive/go-roadmap-2026-11.md)。

已决策（2026-11-17，见 [ui-reference/README.md](ui-reference/README.md)）：通用控件采用 `github.com/lobehub/lobe-mygo`，视觉用 Lobe 默认 token，侧栏 264px ↔ 完全隐藏，聊天组件自研组合，窗口顶部无 tab 条。

## 2. 本步目标（P0-0）

只做「底座可跑通」，不改业务逻辑：

1. `go.mod` 引入 `lobe-mygo`（pin commit）与 `ai-logo/mygo`；两者均不改变现有 agent/session/tool 包。
2. 新增 `internal/ui/theme`（或等价文件）：统一 `theme.Apply(c)`，只保留布局几何常量（264 / 48 / min 360）与进程级 Lobe 外观配置。
3. 重写 `ChatApp.View` 外壳：
   - 窗口标题栏：`c.TitleBar()` + `Element.DragWindow()`，macOS 红绿灯让位，Win/Linux 窗控让位；
   - 主体 `ui.Split`（264px 侧栏，可拖拽、可收起至 0）；
   - 主区：48px Header（工作区/任务标题 + 右侧动作）+ 会话区 + 输入区（暂沿用当前消息渲染，仅换容器）；
   - 移除顶部三个内嵌 Tab，改为 Header 右侧视图切换（Chat / Files / Automations），保持 `ActiveTab` 语义与测试入口。
4. `cmd/app/main.go` 与根 `main.go` 的 `WindowOptions` 对齐 Lobe 示例：`TitleBarHidden`、`TrafficLightPosition`、`MinWidth/MinHeight`、`BackgroundColor`、`StateKey`。
5. 现有 `internal/ui` 测试保持通过；必要时只更新与布局相关的断言（控件标签/容器），不降低覆盖。

## 3. 非目标

- 不改消息渲染、工具卡、composer 业务行为（P0-4/P0-5）。
- 不引入 ai-logo 图标（仅登记依赖，provider 图标在模型菜单接入时使用）。
- 不做 Side Pane / 设置页 / 弹窗（P0-6 起）。

## 4. 状态与所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| `sidebarOpen` / `sidebarWidth` | `ChatApp` | 264 默认；收起 0；拖拽写入，双击复位 264 |
| `ActiveTab` | `ChatApp` | 0 Chat / 1 Files / 2 Automations，语义不变 |
| Lobe 主题 | 进程级 `theme.Apply` | 跟随系统明暗，无第二份色板 |
| `Input` / `Messages` / 流式状态 | `ChatApp` | 不变 |

## 5. 接口

```go
// internal/ui/chat.go
type ChatApp struct {
    SidebarOpen  bool
    SidebarWidth float32   // 264..480
    // 其余字段不变
}

func (app *ChatApp) View(c *ui.Context) // 外壳：TitleBar + Split(sidebar, main)
```

## 6. 验收场景

1. `go build ./...` 通过；`CGO_ENABLED=0`。
2. `go test ./internal/ui/...` 通过（含既有 headless 点击用例）。
3. headless 快照：1180×800 下渲染出「标题栏 + 264px 侧栏 + Header + 会话 + 输入区」，无 panic。
4. 点击侧栏开关：宽度 264 → 0；再点恢复。
5. 点击发送：消息进入列表（行为同现状）。
6. 切换 Chat/Files/Automations：内容区切换，`ActiveTab` 正确。

## 7. 已知风险

- `lobe-mygo` 无版本 tag，`go.mod` 使用 pseudo-version；上游 API 变动需重新 pin。
- Lobe `display.List` 不虚拟化，侧栏任务列表后续改用 `ui.List`（P0-3）。
- `DraggablePanel` 仅接受 DIP；本步侧栏用 `ui.Split` + 自绘收起，不动 45% 面板。
- Lobe 组件文案走 `lobe` 库目录（en/zh-Hans）；应用未注册 catalog 时回落英文。

---

## 8. P0-4：会话时间线（本次新增）

### 8.1 目标

把 `renderMessage` 从「user 气泡 650px / assistant 850px + 自绘卡片」改为原版结构（依据 [ui-reference/03-conversation.md](ui-reference/03-conversation.md) §5–6）：

1. **消息列居中限宽**：草稿/空态 672px（`max-w-2xl`）；会话态按容器宽度取 96px/384px 收窄 + 896/1152 上限。mygo 无容器查询，改用 `c.Bounds()` 换算。
2. **assistant 平铺 Markdown**：`markdown.Markdown{Variant: Chat, Animated: !done}` 承载流式；不再用固定 850px。
3. **推理默认收起**：`ReasoningCard` 的 `ReasoningOpen` 初值改为 `false`，流式期间也不自动展开；展开态由用户点击决定。
4. **工具卡五态 + 折叠**：`pending / running / success / error / denied`（现有 `ToolState` 只有三值，新增映射不改变枚举）；摘要行 hover 显示展开箭头，详情 `max-h` 限制。
5. **user 气泡规格**：右对齐，`px-4 py-3`（16/12px），圆角 12/2px（`rounded-xl rounded-tr-xs`），最小宽度不撑满。

### 8.2 状态所有者

| 状态 | 所有者 | 变化 |
| --- | --- | --- |
| `ChatMessageItem.ReasoningOpen` | 消息项自身 | 初值 `false`（原 `true`） |
| `ToolDisplayItem.Expanded` | 工具项自身 | 不变；摘要行点击切换 |
| 消息列宽度 | `ChatApp.conversationWidth(c)` | 只读计算，不落状态 |
| 流式跟随 | `app.ListState.FollowEnd` | 不变 |

### 8.3 接口

```go
// 只读：按当前窗口宽度换算消息列宽度（原版 conversationLayout.ts 的等价实现）
func conversationContentWidth(c *ui.Context) float32

// 新增工具状态映射（不扩展 types.ToolState，避免影响 runtime）
func toolStateLabel(state types.ToolState, hasOutput bool) (label string, tone badgeTone)
```

### 8.4 验收场景

1. `go build ./... && go vet ./... && go test ./...` 全绿。
2. 快照：assistant 正文用 Lobe Markdown 排版（标题/列表/代码块齐全），消息列在 1180px 窗口下不超过 896px 且居中。
3. 推理卡片默认收起；点击后展开；重新进入会话仍按默认收起。
4. 工具卡：成功/失败徽标正确；点击摘要行切换详情；长输出可滚动。
5. 流式时 `FollowEnd` 跟随；用户向上滚动后停止跟随（沿用现有 `ListState` 行为）。

### 8.5 非目标

- 不做 turn 分组（原版 `ConversationTurnGroup`）与左侧 turn navigator。
- 不做 tool 批量聚合、不做 diff 内联渲染升级（沿用 `components.DiffView`）。
- 不做消息操作栏（复制/重试/fork）。

---

## 9. P0-2：侧栏拖拽调宽（本次新增）

### 9.1 目标

把 `SidebarWidth` 从「只读常量」变成可交互的用户宽度，依据
[ui-reference/01-app-shell.md](ui-reference/01-app-shell.md) §6.1–6.3：

1. **拖拽把手**：侧栏右缘 4px 全高命中区（原版 `w-1`），指示线 2px 圆角（`w-0.5`），上下端点内缩 12px；默认不显色，hover / 聚焦 / 拖动时显色（桌面端取 `tk.Blue`，对应原版 `bg-resize-handle` 的 sky-500/400）。
2. **宽度约束**：`min = 264`，`max = min(SidebarMaxWidth, 容器宽 × 50%)`；窗口变窄时按上限收敛渲染宽度，但**不改写**用户偏好值。
3. **键盘**：把手可聚焦，`←/→` 步进 16px，`Home` 回 264，`End` 到当前上限。
4. **双击复位 264**：原版没有该行为（同文档 §6.2 明确标注），这里作为桌面端增强，并在文档中标注为「新增」。
5. **越界记账**：指针拖过宽度上下限后，多走的那段距离记在 `sidebarOvershoot` 里；回拖时先抵消它再移动把手，避免把手在边界处抖动（与 mygo `ui.Split` 的处理一致）。

### 9.2 状态所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| `SidebarWidth`（用户偏好） | `ChatApp` | 唯一写入口 `setSidebarWidth`；264..480（且不超过容器 50%） |
| `sidebarDragging` / `sidebarOvershoot` | `ChatApp` | 拖拽瞬时量，松手即清零，不持久化 |
| 渲染宽度 | `ChatApp.sidebarWidth(c)` | 只读换算，窗口变窄时收敛 |
| 收起/展开 | `ChatApp.SidebarOpen` | 不变；收起时宽度偏好保留，重新展开即恢复 |

### 9.3 接口

```go
// internal/ui/sidebar_resize.go
func sidebarWidthLimits(windowWidth float32) (lo, hi float32)
func clampSidebarWidth(width, windowWidth float32) float32
func (app *ChatApp) sidebarWidth(c *ui.Context) float32      // 渲染宽度（收起为 0）
func (app *ChatApp) setSidebarWidth(w, windowWidth float32)  // 唯一写入口
func (app *ChatApp) sidebarResizeHandle(c *ui.Context)       // 4px 把手（覆盖在侧栏右缘）
```

### 9.4 验收场景

1. `go build ./... && go vet ./... && go test ./...` 全绿。
2. 1180×800 下把手位于侧栏右缘（x=260..264），宽度 4px。
3. 向右拖 100px：`SidebarWidth = 364`；顶栏品牌区与会话列左边界同步移动，消息列宽度按新列宽重算。
4. 向左拖过 264、向右拖过 480 均被夹住；越界后回拖，先抵消越界距离再移动。
5. 双击把手复位 264；聚焦后 `←/→` ±16、`Home` 264、`End` 480。
6. 侧栏收起时把手不渲染；重新展开恢复用户宽度。

### 9.5 非目标

- 不做宽度持久化（原版写 `localStorage`）：本步不改 `~/.cofellow/config.json` 结构，重启回落 264。
- 不做收起后的 4px 留白与「从留白拖出侧栏」（仍在待办）。
- 不做窗口变窄时的自动收起（原版 §6.4 的 `conversation < 360 → 收起侧栏`）。

---

## 10. 终端抽屉：分界线可见性与输入法接入（本次新增）

> **2026-12-09 复核**：分界线（`terminalDividerColor`）仍是本仓库的代码；
> IME 组字已随终端插件化移交 libghostty-vt（`plugins/terminal/view.go` 自己声明
> `TextCaret` 并画 preedit），`TerminalTab.preedit` 一级已不存在。本文 10.2 的
> 「声明 TextCaret」做法现在由插件完成，保留作原理记录。

### 10.1 背景

用户报障（2026-11-18，图一为本项目、图二为原版 ZCode）：

1. **分界线看不清**：聊天区与底部终端抽屉之间没有可辨识的分隔。抽屉底板是固定深色 `#14161b`，顶边用的是 `tk.BorderSecondary`，暗色下是 `#1a1a1a`，与底板只差 6 级；原版抽屉顶边约 `#323232` 对 `#1c1c1c` 内容区，差 22 级。
2. **输入法打不进去**：在终端里用拼音输入法打不出中文。根因不是 mygo 缺陷，而是**终端网格没有声明自己是文本输入目标**：mygo 只在元素的 `TextCaret` 被调用过（`takesText`）时才把 GTK 的 `IMContext` 接进来并把组字作为 `InputCompose` 投递；否则 IME 完全不介入，拼音字母原样写进 PTY。

### 10.2 目标

1. 抽屉顶边改用**固定**的浅色发丝线（`#32343A`），两套主题下都与 `#14161b` 的底板保持 ≥20 级对比。
2. 终端网格每帧调用 `TextCaret(caret)` 声明组字位置（`padding + 光标格 × 列宽/行高`），使系统输入法接管按键。
3. 组字（`InputCompose`）只更新 `TerminalTab.preedit`，画在光标格上并带下划线，**绝不写进 PTY**；提交（`InputText`）时才清空预编辑并写入 PTY；`InputKeyDown` 落键（回车/控制键）同样丢弃未上屏的组字。

### 10.3 状态所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| 组字文本 | `TerminalTab.preedit` | 仅 UI 渲染用；不持久化、不进 PTY |
| 组字光标 | 每帧由 `snap.CursorX/Y` + `terminalCellWidth` 计算 | 同时喂给 `TextCaret` 与预编辑元素，保证落点一致 |
| 分界线颜色 | `terminalDividerColor`（包级常量） | 不随主题切换，底板恒深色 |

### 10.4 验收场景

1. `go test ./internal/ui/ -run TestTerminalDrawerDividerVisible`：暗/亮主题下抽屉顶边都等于 `RGB(50,52,58)`，与底板对比 ≥20 级。
2. `go test ./internal/ui/ -run TestTerminalGridTakesIME`：`Tester.TextCaret()` 返回 ok；`Compose("nihao")` 后 `preedit=="nihao"` 且 PTY 屏幕不含该串，预编辑元素的落点与组字光标相差 ≤1px；`Type("你好")` 后预编辑清空、PTY 收到该文本。
3. 已有终端用例（真实 shell 起停、按键序列、标签生命周期、拖拽改高）保持通过。

### 10.5 非目标

- 不做 IME 候选框样式定制/内嵌候选列表（交给 fcitx5 自己的候选窗）。
- 不做终端方向的输入法开关（`InputMethod(false)`），终端需要能打中文。

---

## 11. 终端抽屉：滚轮回看 + 上拉时的布局归属（本次新增）

> **2026-12-09 复核**：抽屉布局归属（草稿态覆盖层 / 会话态占位、拖拽条、封顶到
> `composerBottom`）仍是当前实现。**滚轮回看已改由终端插件维护**：桌面终端的
> 历史缓冲在 libghostty-vt 里，UI 只把滚轮事件转交给它；`internal/terminal`
> （自研 vt10x + `SnapshotAt`）现在只服务 Web 终端的 PTY。`TerminalTab.scroll`
> 一级已不存在。

### 11.1 背景

用户报障（2026-11-18）：

1. **没法用鼠标滚动**：终端没有历史缓冲，滚轮无反应。
2. **上拉把输入框顶跑了**：草稿态（没有消息、输入卡居中）拖动终端抽屉，输入卡跟着上移。原版 ZCode 在草稿态是「抽屉上拉、输入框与欢迎区不动，抽屉最多拉到输入卡下沿」；只有会话态（有消息、输入卡贴底）才允许把输入卡顶上去。

### 11.2 目标

1. **滚动回溯**（`internal/terminal`）：
   - vt10x 没有滚动缓冲也不报滚动事件，因此按换行切块喂解析器：光标已在末行时，写这一块之前先取下屏幕顶行，写完若顶行变了就说明它被顶出去了 → 记入 `history`（上限 4000 行）。
   - 全屏程序（`ModeAltScreen`）不记历史；清屏/原地重画因顶行未变而自然不入历史。
   - 新增 `SnapshotAt(offset)`：内容 = `history ++ 实时屏幕`，窗口取 `[len(history)-offset, +rows)`；回看态隐藏光标。`Snapshot()` = `SnapshotAt(0)`。
2. **滚轮**（UI）：`InputScroll` 按行高换算回看行数写进 `TerminalTab.scroll`；任何按键/上屏都把 `scroll` 归零回到实时屏幕；回看时头部出现「↑ 历史 N 行 · 回到最新」提示。
3. **布局归属**（`chat.go`）：
   - 草稿态：抽屉改为**绝对定位覆盖层**（不参与布局），输入卡与欢迎区完全不动；高度由 `terminalDrawerCap` 封顶到「输入卡下沿 - 12px」。
   - 会话态：抽屉仍占位（`[内容][拖拽条][抽屉]`），上拉把消息区与贴底输入卡一起顶上去。
   - 两种形态共用 4px 拖拽条（`Resize terminal`），支持拖拽、双击复位 260、`↑/↓` ±16、`Home` 复位；越界里程在 `terminalOvershoot`。

### 11.3 状态所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| 历史行 | `terminal.Session.history` | 仅由 PTY 读协程在持锁时写入 |
| 回看 offset | `TerminalTab.scroll` | UI 独占；按键/上屏归零 |
| 抽屉高度偏好 | `ChatApp.TerminalDrawerHeight` | 拖拽/双击/键盘写 |
| 草稿态封顶基准 | `ChatApp.composerBottom` | `composerCard` 每帧记录输入卡底边（窗口坐标） |
| 拖拽瞬时量 | `terminalDragging` / `terminalOvershoot` / `terminalPressY` | 松手清零 |

### 11.4 验收场景

1. `go test ./internal/terminal/ -run TestScrollbackKeepsScrolledLines`：打印 60 行后 `Scrollback() >= 40`，`SnapshotAt(30)` 里的最大行号明显小于实时屏幕，回看态光标隐藏。
2. `go test ./internal/ui/ -run TestTerminalWheelScrollsBack`：滚轮上翻后 `scroll >= 4` 且出现「回到最新」提示；敲键后 `scroll == 0` 且提示消失。
3. `go test ./internal/ui/ -run TestTerminalDrawerDragResize`：草稿态上拉时抽屉变高、`composerBottom` 一个像素不变、抽屉顶边不高于输入卡下沿。
4. `go test ./internal/ui/ -run TestTerminalDockPushesComposer`：会话态上拉把抽屉拉高、顶边上移（输入卡被顶上去）。

### 11.5 非目标

- 不做滚动条、鼠标上报（`mouse reporting`）。（「选中复制」原先也在此列，已由 §17 落地，不再是非目标。）
- 不做回看时的「锚定当前内容」（新输出到来时保持视野位置），目前是保持 offset。
- 不做终端内搜索。

---

## 12. 消息内联编辑、按会话草稿与分支到新聊天（本次新增）

### 12.1 背景

用户报障（2026-11-18，图一为本项目，图二为历史会话加载后，图三为原版 ZCode 的分支入口）：

1. 用户消息的「编辑」按钮把文本写回底部 Composer，而不是在消息位置原地修改；Composer 中的草稿随后被当成新消息发送，原消息仍留在列表里。
2. `ChatApp.Input` 是应用级单字段，所有会话共用；切换会话时既不会保存上一个会话的草稿，也不会恢复目标会话的草稿，输入内容会跨会话串用。
3. 加载历史会话时，持久化的 `user → assistant(toolCalls) → tool → assistant(text)` 被逐条扁平成独立的 UI 消息，并且 `role=tool` 会走 assistant 渲染分支。于是一个用户回合里出现多份「已完成本轮工作 / 复制 / 重置」，工具结果还被当成助手正文。
4. 消息操作按钮只有无障碍 `Label`，没有可见 tooltip；Retry 只修改 `StatusMessage`，是空操作；没有原版「分支到新聊天」。

本步同时补齐原版 ZCode 的分支能力，并明确偏离原版的一点：原版编辑消息复用底部 Composer 编辑态（`docs/ui/composer-edit-mode.md`），本步按用户要求改为**气泡内联编辑**。

### 12.2 目标与产品规则

1. **历史分组**：hydrate 时跳过 `system`；把每个 user 之后连续的 assistant/tool 合并为一个 `ChatMessageItem`；assistant 文本按 `\n\n` 合并，tool 结果按 `ToolCallID` 回填到 `ToolDisplayItem.Output`，不再渲染为正文。每轮只渲染一份 TurnHeader 与一份操作栏。
2. **内联编辑**：只允许编辑最后一条用户消息。点击编辑后气泡原地变成 `TextArea`；`Enter`/`Cmd+Enter` 保存，`Esc` 取消。保存表示「用新文本替换该消息，截断它之后的全部回复，并重新执行一轮」；取消不改历史。
3. **按会话草稿**：`ChatApp.InputDrafts` 以 sessionId 为键保存 Composer 草稿，新任务草稿态使用 `__new_task__`。切换会话、新建任务、发送、窗口关闭时写入 `~/.cofellow/ui-state.json`；重启后恢复每个会话自己的草稿。编辑/重试提交不清空 Composer 草稿。
4. **操作栏**：复制（整轮 assistant 文本，1.2s 勾选反馈）、重新生成（仅最后一轮）、分支到新聊天；三个按钮都有中文 tooltip，并保留测试用的英文 `Label`。
5. **分支**：按消息/轮次复制 fork 点及之前的全部历史到新会话；最后一条 assistant 上点击等价于复制整个会话。新会话写入 `parentSessionId`，标题为「分支 · 源标题」，继承 Workspace/Project/Group，并立即切换过去。源会话不被修改。
6. **重新生成**：截断到最后一轮用户消息之前，保留同一提问并重新执行一轮；只在本轮是最后一轮时显示。

### 12.3 状态所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| `ChatMessageItem.Editing` / `EditText` | 消息项自身 | 内联编辑态；不持久化，切换会话即消失 |
| `ChatMessageItem.SourceIndex` | hydrate / `SubmitPrompt` | 指向 `CurrentSession.Messages` 的下标；`-1` 表示尚未落盘 |
| `ChatApp.InputDrafts` | `ChatApp` | 唯一写入口为 stash/restore/clear helper；持久化到 `ui-state.json` |
| 分支来源 | `Session.ParentSessionID` | 只由 `SessionStore.ForkSession` 写入 |
| fork 点 | `ChatMessageItem.SourceIndex` | 由历史分组或本轮成功提交维护；不新增消息 ID |
| 会话激活 | `ChatApp.activateSessionLocked` | `SelectSession` 与分支共用；负责草稿、hydrate、工作区重绑与状态机复位 |

### 12.4 接口

```go
// internal/session/session.go
func (s *SessionStore) ForkSession(sourceID string, throughMessage int, title string) (*Session, error)

// internal/ui/chat.go
func (app *ChatApp) hydrateMessagesLocked(history []types.ModelMessage)
func (app *ChatApp) commitMessageEdit(m *ChatMessageItem)
func (app *ChatApp) retryLastTurn()
func (app *ChatApp) BranchFromMessage(m *ChatMessageItem)
func (app *ChatApp) activateSessionLocked(sess *session.Session, stashCurrent bool)
```

`ForkSession` 在同一把 `SessionStore.mu` 内 `loadLocked` + `saveLocked`，用 JSON 往返深拷贝消息；拒绝越界 `throughMessage`，拒绝以仍带 `ToolCalls` 的 assistant 结尾的前缀（否则子会话会带着悬空工具调用继续请求）。

### 12.5 事件时序

```text
内联编辑：
  click Edit(m) ──▶ m.Editing=true, m.EditText=m.Text
  click Save ─────▶ 校验最后一条 user / SourceIndex / 非流式
                    truncate CurrentSession.Messages[:m.SourceIndex]
                    truncate app.Messages[:index(m)]
                    TurnLoop.Machine().Reset()
                    submitPrompt(newText, fromComposer=false)
                    ──▶ 新 user + assistant 占位；成功后 newHistory 覆盖落盘并回填 SourceIndex

重新生成：
  click Retry ────▶ 找最后一条 user
                    truncate history 到该 user 之前；UI 同步截断
                    Reset + submitPrompt(原文本, fromComposer=false)

分支：
  click Branch(m) ▶ 流式中拒绝
                    SessionStore.ForkSession(currentID, m.SourceIndex)（磁盘原子写子会话）
                    activateSessionLocked(child)：stash 当前草稿 → hydrate(child.Messages)
                    → 恢复 child 草稿 → rebind workspace → Reset → 滚动到末尾
```

### 12.6 验收场景

1. `go build ./...`、`go vet ./...`、`go test ./...` 全绿。
2. 加载 `system → user → assistant(toolCalls) → tool → assistant(text)` 的会话：列表只有 user + 一个 assistant 轮次；TurnHeader 与操作栏各一份；正文不含工具输出，工具输出在工具卡详情中。
3. 最后一条用户消息点击编辑：气泡原地出现输入框，Composer 内容不变；保存后旧回复消失、按新文本重新请求；Esc/取消不改变历史。
4. 会话 A/B 各自保留 Composer 草稿；切换 A→B→A 能恢复；重启后仍恢复；发送成功后该会话草稿清空。
5. 在任意已完成 assistant 轮次点「分支到新聊天」：新会话包含 fork 点及之前的消息，`parentSessionId` 正确，标题以「分支 · 」开头；界面切到新会话，源会话消息数不变；在最后一条上点击时复制整个会话。
6. 最后一轮点 Retry：该轮用户提问保留并重新执行；非最后一轮不显示 Retry。
7. 三个操作按钮均可通过 `Label` 定位（`Copy response` / `Retry` / `Branch to new chat`），tooltip 文案存在；`Tester.Texts()` 计数证明同一轮只有一份。
8. 用户消息正文支持 MyGo 原生拖选、双击选词与 `Cmd/Ctrl+C`，选中不触发内联编辑（见 §18）。

### 12.7 非目标

- 不做文件 rewind（原版 `workspaceMode=rewind`），不恢复本轮被修改的文件。
- 不做排队消息编辑，不支持编辑历史较早的用户消息（可先分支再编辑）。
- 不做 worktree 分叉目的地菜单，不跨工作区重建 system prompt。
- 不把源会话的 Side Pane Tabs 复制到分支；分支会话按 §18 从空面板开始。
- 进程被强制杀死时不保证草稿落盘；自绘窗口关闭按钮与切换会话会保存。

---

## 13. 顶栏前进/后退与独立任务上下文条（本次新增）

### 13.1 背景

用户报障（2026-11-18）：

1. 顶栏左侧的 ← / → 一直以 `Disabled(true)` 渲染，既没有历史，也没有点击处理，是纯装饰。
2. 只有任务的对话（不属于任何项目）仍显示项目名称与 Git 分支。根因有两条：
   - `composerContextHeader` 对所有草稿无条件渲染项目/Git chip；
   - `draftProjectContext` 在没有项目归属时回退到进程 cwd，把启动目录当成项目名展示。
   空会话（`len(Messages)==0`）也会走居中草稿布局，因此独立任务的空会话同样中招。

### 13.2 产品规则

1. **导航历史只记录路径级位置**：`ActiveTab` + 当前会话 ID，或草稿归属（`DraftProjectID` /
   `DraftProjectName` / `DraftWorkspacePath`）。弹窗、输入内容、滚动位置、侧栏与面板开关
   都不进历史。
2. **集中记录**：每帧 `View` 开头比较当前路由与历史游标；不同则入栈。不在每个
   `ActiveTab` 写入点手工 push，避免漏掉插件市场、侧栏入口等路径。
3. **前进历史截断**：从历史中间发生新导航时，丢弃游标之后的历史。
4. **草稿提交换位**：草稿提交首条 Prompt 并创建会话后，栈顶草稿路由原地替换为会话路由，
   后退不会回到已经发送过的空草稿。
5. **恢复复用既有入口**：后退/前进分别调用 `enterDraft` / `SelectSession`，再恢复 `ActiveTab`；
   不新增第二条会话激活或草稿写入路径。
6. **独立任务不展示项目/Git 信息**：草稿 `DraftProjectID` 与 `DraftProjectName` 均为空、且当前
   会话 `ProjectID` 为空时，不渲染 Composer context header。线程详情浮层同样不拿工作区
   目录名冒充项目名，统一显示「独立任务」（路径仍用于打开目录）。项目任务保持原样。
7. 历史上限 50 条；不持久化，重启后从当前位置重新开始。

### 13.3 状态所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| `navHistory` / `navIndex` | `ChatApp` | 仅 UI 会话内，不写磁盘 |
| `navSuppressSync` / `navReplaceDraft` | `ChatApp` | 历史恢复与草稿换位的帧内标记 |
| `ActiveTab` | `ChatApp` | 现有写入点不变，由帧首比较统一记录 |
| 草稿归属 | `DraftProjectID/Name/WorkspacePath` | `enterDraft` / `SetDraftProject` 维护 |
| 会话归属 | `Session.ProjectID` | 磁盘唯一事实源 |

### 13.4 接口

```go
// internal/ui/nav_history.go
type navRoute struct {
    Tab           int
    Draft         bool
    SessionID     string
    ProjectID     string
    ProjectName   string
    WorkspacePath string
}

func (app *ChatApp) syncNavigationHistory()
func (app *ChatApp) canGoBack() bool
func (app *ChatApp) canGoForward() bool
func (app *ChatApp) goBack()
func (app *ChatApp) goForward()
func (app *ChatApp) applyNavRoute(r navRoute)

// internal/ui/composer.go
func (app *ChatApp) composerHasProject() bool
```

事件时序：

```text
用户切会话 / 切 tab / 新建任务
  → 状态写入（现有入口）
  → 下一帧 View
      syncNavigationHistory：route != navHistory[navIndex] → 截断前进历史 → 入栈

点击 Back
  → goBack：navIndex--
  → applyNavRoute：enterDraft / SelectSession → ActiveTab = r.Tab，navSuppressSync = true
  → 下一帧 View：sync 抑制一次入栈，游标保持

草稿提交首条 Prompt
  → ensureSessionForSubmitContent：Draft=false，navReplaceDraft=true
  → 下一帧 View：栈顶草稿路由替换为新会话路由
```

### 13.5 验收场景

1. 启动后 ← / → 均为禁用态；进入另一个会话后 ← 可用。
2. 会话 A → 会话 B：点 ← 回到 A 且消息/草稿正确恢复；点 → 回到 B。
3. 从 B 再切到 C：→ 变为禁用（B 之后的前进历史已被截断）。
4. 会话页切到「自动化」/「插件市场」后点 ←：回到切 tab 前的会话与 tab。
5. 独立任务（`新建任务`，无项目）草稿与空会话：不出现项目名与「Git 分支」/
   「未初始化 Git」chip；线程详情浮层显示「独立任务」而不是工作区目录名；
   项目内新建任务仍显示项目与分支。
6. 在独立任务草稿发送首条消息后点 ←：回到上一个界面位置，而不是空草稿。
7. `go test ./internal/ui/` 覆盖以上场景。

### 13.6 非目标

- 不做同页内锚点/滚动位置的历史；不持久化历史。
- 不在独立任务里提供「选择项目」入口（后续如需可加，但不能回落到 cwd 冒充项目）。

---

## 14. 统一字号阶梯与表单尺寸（本次新增）

### 14.1 背景

用户反馈（2026-11-18）：整个 GUI 字号看起来乱，设置里最近实现的几个功能（插件市场、项目管理、
归档管理、外观/模型设置）尤其大；每个页面各自写 10–26 的裸字号，没有统一口径。

根因：

- `display.TextProps.FontSize` 在 20 多个文件里直接写数字，同一角色（正文、区块标题、页面标题）
  在不同页面取不同值（例如页面标题有 17、18、20 三种）。
- 设置表单用 `field.Input/Select` 的 `theme.Large`（40px 高 / 16px 字），比正文 13px 大 3px，
  在 13px 标签旁边显得突兀。
- 全局缩放（`Appearance.UIScale` → `c.SetZoom`）本身是统一的，但字号比例不一致会被原样放大。

### 14.2 产品规则

1. **唯一字号来源**：`internal/ui/typography` 定义语义阶梯，`ui` 与 `ui/components` 通过
   `FontCaption` / `FontSmall` / `FontBody` / `FontInput` / `FontTitle` / `FontPage` / `FontHero`
   别名引用；页面不得再写裸数字。

   | 角色 | 值 | 用途 |
   | --- | --- | --- |
   | Caption | 11 | 徽标、计数、极弱说明 |
   | Small | 12 | 次级正文、表格元数据、紧凑控件 |
   | Body | 13 | 默认正文、标签、按钮、列表项 |
   | Input | 14 | Composer 等输入区正文（与 Lobe 输入控件对齐） |
   | Title | 15 | 区块标题、卡片标题、弹窗标题 |
   | Page | 18 | 页面标题 |
   | Hero | 26 | 空态问候语 |

2. **会话正文与代码独立**：`chatFontSize()` / `codeFontSize()` 仍由「外观」设置单独控制，
   不进入 UI 阶梯；用户消息气泡、Markdown 正文与行内编辑共用 `chatFontSize()`。
3. **表单尺寸统一**：设置、插件市场、项目管理、归档管理里的输入框与下拉框统一
   `formFieldSize = theme.Middle`（32px 高 / 14px 字）；不再使用 `theme.Large`（40px / 16px）。
4. **全局缩放唯一入口**：外观 →「界面缩放」（`c.SetZoom`）是唯一的整体缩放配置，
   所有页面（含设置弹窗、插件市场、自动化）一起缩放；不新增按页面或按控件的缩放开关。
5. **回归门禁**：`TestNoHardcodedTextFontSizes` 扫描 `internal/ui` 与 `internal/ui/components`
   的非测试源码，出现 `FontSize: <数字>` 即失败。

### 14.3 验收场景

1. 设置各页：页面标题 18、区块/卡片标题 15、正文 13、说明 12/11；输入框/下拉框 32px 高、14px 字。
2. 插件市场、自动化页与设置页使用同一套标题/正文比例；插件市场页面标题由 20 降到 18。
3. 「外观 → 界面缩放」调到 80% / 150% 时，所有页面（含弹窗）同步缩放，没有某个页面保持原大小。
4. `grep -rn "FontSize: [0-9]" internal/ui` 无结果；`go test ./internal/ui/...` 全绿。
5. 视觉快照（设置外观/常规/模型、插件市场、主对话）人工核对无字号突兀的控件。

### 14.4 非目标

- 不引入第二套「界面字号 px」配置；统一缩放继续使用百分比。
- 不统一图标尺寸（图标仍用 `display.IconProps.Size` 与各控件自身尺寸）。
- 不改 Markdown 标题字号；标题层级由 Markdown 渲染器主题管理。



---

## 15. 右侧面板拖拽调宽与草稿态快捷建议下线（本次新增）

### 15.1 背景

用户反馈（2026-11-19，附截图）：

1. **右侧面板不能调宽**：三栏里左侧栏和底部终端都能拖拽改宽，右侧面板宽度是固定值，
   长 diff / 宽代码文件被挤成窄条，用户无法自己让位。
2. **草稿态快捷建议胶囊多余**：输入卡下方那排「架构进展汇报 / 探索代码库 /
   自动化工作流 / 架构门禁检查」是开发者视角的示例提示词，与真实工作无关，
   又正好卡在问候语与输入卡正下方抢注意力。

根因（右侧面板）：

- `side_pane_view.go` 直接把 `ChatApp.SidePaneWidth` 当渲染宽度，没有渲染宽度换算，
  也没有把手，因此既不能拖也不能在窗口变窄时收敛；
- 会话列宽度公式 `conversationContentWidthOf(windowWidth, sidebarWidth)` 只扣左侧栏，
  右侧面板占位被忽略，面板一开消息列就溢出到面板下面；
- 终端列数换算里直接读 `SidePaneWidth`，与面板真实渲染宽度可能不一致。

### 15.2 产品规则

1. **与左侧栏同一套交互契约**（见 §9），差别只有把手方位：
   - 把手 4px 全高贴面板**左缘**，指示线 2px 圆角、上下内缩 12px，默认不显色，
     hover / 聚焦 / 拖动时显色（`tk.Blue`）。
2. **宽度约束**：`min = SidePaneMinWidth (240)`，
   `max = 窗口宽 − 左侧栏渲染宽度 − ConversationMinWidth (360)`。
   上限必须给会话列留位，否则拖到底会把消息列压没；窗口本身放不下时按下限收敛。
3. **不做 100% 撑满**：原版 `maxSize: "100%"` 允许面板吃掉整个会话列，
   本实现复用 `ConversationMinWidth` 作为下限保护（三栏共存是本项目的布局前提）。
4. **窗口变窄只收敛渲染宽度**：`SidePaneWidth` 保留用户偏好，窗口恢复后回到原值
   （与 `sidebarWidth` 同一处理，见 §9.2）。
5. **键盘**：把手可聚焦，`←` 变宽 / `→` 变窄（方向跟随把手位置），步进 16px；
   `Home` 复位 420、`End` 到当前上限。
6. **双击复位 420**：与左侧栏双击复位 264 同源，属桌面端增强。
7. **越界记账**：`sidePaneOvershoot` 记录指针拖过上下限的距离，回拖先抵消再移动。
8. **会话列宽度公式纳入右侧面板**：`conversationContentWidthOf(w, sidebarW, paneW)`
   三档限宽不变，只把列宽改成 `w − sidebarW − paneW`；终端列数换算同样改用
   `sidePaneWidth(c)` 的收敛值。
9. **草稿态不再挂快捷建议胶囊**：删除 `SuggestedPrompt` / `defaultSuggestedPrompts` /
   `renderSuggestionChips`。草稿态只保留「问候语 + 输入卡」，不做替代性的示例提示。

### 15.3 状态所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| `SidePaneWidth`（用户偏好） | `ChatApp` | 唯一写入口 `setSidePaneWidth`；240 起，上限随窗口与侧栏浮动 |
| `sidePaneDragging` / `sidePaneOvershoot` | `ChatApp` | 拖拽瞬时量，松手清零，不持久化 |
| 渲染宽度 | `ChatApp.sidePaneWidth(c)` | 只读换算，窗口变窄时收敛，不改写偏好 |
| 展开/收起 | `ChatApp.SidePaneOpen` | 不变；收起时宽度偏好保留 |
| 草稿态结构 | `renderDraftCenter` | 问候语 + Composer；示例提示词不再是 UI 状态 |

### 15.4 接口

```go
// internal/ui/side_pane_resize.go
func sidePaneWidthLimits(windowWidth, sidebarWidth float32) (lo, hi float32)
func clampSidePaneWidth(width, windowWidth, sidebarWidth float32) float32
func (app *ChatApp) sidePaneWidth(c *ui.Context) float32          // 渲染宽度（收起为 0）
func (app *ChatApp) setSidePaneWidth(w, winW, sidebarW float32)   // 唯一写入口
func (app *ChatApp) sidePaneResizeHandle(c *ui.Context)           // 4px 把手（贴面板左缘）

// internal/ui/conversation.go（签名变更）
func conversationContentWidthOf(windowWidth, sidebarWidth, sidePaneWidth float32) float32
```

### 15.5 事件时序

```text
拖动：
  press 把手 ──▶ sidePaneDragging=true
  move  dx=指针横向位移（左为负）
                 want = SidePaneWidth − dx + sidePaneOvershoot
                 got  = clamp(want, min, max)；overshoot = want − got
                 SidePaneWidth = got
                 ──▶ 本帧 sidePaneWidth(c) 重算 → 会话列 / 终端列数同步

双击：SidePaneWidth = clamp(420)
键盘：← / → ±16，Home 420，End 上限（都走 setSidePaneWidth，清 overshoot）
```

`SidePaneWidth` 变化影响三条渲染路径，必须同一帧一致：

```text
ChatApp.SidePaneWidth ──▶ sidePaneWidth(c) ──┬─▶ sidePane 容器宽度
                                             ├─▶ conversationWidth（消息列限宽）
                                             └─▶ terminalBody 列数换算
```

### 15.6 验收场景

1. `go build ./...`、`go vet ./internal/ui/` 通过。
2. 1180×800 下把手位于面板左缘（x = 1180 − 面板宽 + 1px 边框），宽 4px、全高。
3. 向左拖 100px：`SidePaneWidth = 520`；消息列与把手同帧跟随。
4. 向右拖越界夹在 240；向左拖越界夹在 `1180 − 264 − 360 = 556`；
   越界后回拖先抵消再移动。
5. 双击复位 420；聚焦后 `←` +16、`→` −16、`Home` 420、`End` 556。
6. 面板收起时把手不渲染；重新展开恢复用户宽度。
7. 窗口由 1180 缩到 1000：渲染宽度收敛到 376，`SidePaneWidth` 偏好仍是原值。
8. 草稿态不再出现「架构进展汇报 / 探索代码库 / 自动化工作流 / 架构门禁检查」，
   且不会因点击胶囊改写 `Input`。

### 15.7 非目标

- 不做右侧面板宽度的持久化（与 §9.5 同一口径，重启回落 420）。
- 不做「拖到上下限自动收起面板」（原版 collapsedSize=0 的吸附行为）。
- 不提供替代性的示例提示词（例如按工作区动态生成推荐卡）；需求若要恢复需另立 spec。

---

## 16. 无边框窗口圆角、阴影命中与消息编辑表面统一（本次新增）

### 16.1 背景

用户报障（2026-11-20）：

1. 窗口原生阴影范围过大，指针在窗口外仍会被阴影区域截获，点不到下面的窗口。
2. 自绘标题栏已替代系统标题栏，但整个窗口仍是方的，希望外沿有圆角。
3. 用户消息点击编辑后出现的内联输入框与底部 Composer 不是同一套视觉外壳。

Linux Wayland 的无边框窗口若保留系统阴影，MyGo 会让 GTK 绘制 CSD；
CSD 的透明外沿仍属于原生窗口，因此阴影看起来很大，命中区域也随之外扩。
原始 ZCode 的 Linux 桌面窗口使用 `transparent: true`、`hasShadow: false`，
窗口 shell 为 16px 圆角并在最大化时归零（见
[ui-reference/01-app-shell.md](ui-reference/01-app-shell.md) §3、§7.1）。

### 16.2 产品规则

1. **窗口边界就是可见窗口边界**：无边框主窗口关闭系统阴影，并启用透明窗口；
   Linux 不再创建 CSD 阴影，窗口外不再存在额外命中区域。
2. **统一圆角外壳**：普通窗口使用 10px 外壳圆角，并由最后绘制的 1px
   高对比、鼠标穿透覆盖层描绘外轮廓，不占用内容布局；
   `WindowMaximized` 或
   `WindowFullScreen` 为真时归零。根节点本身透明，非 vibrancy 环境由唯一的
   外壳节点铺 `BgLayout` 并裁切子节点；vibrancy 环境保持外壳透明，继续显示材质。
3. **最大化状态由宿主同步**：`cmd/app/main.go` 与根 `main.go` 在窗口创建后同步
   初始最大化/全屏状态，并监听原生 maximize/unmaximize/fullscreen 事件；UI 只读
   这两个快照计算圆角，不自行猜测窗口管理器状态。
4. **内联编辑复用 Composer 表面**：底部 Composer 与消息内联编辑共享
   `composerSurface`：`Radius(16)`、`BgElevated`、1px `BorderSecondary`、
   `Padding(12,14,8,14)`、`Gap(8)`、`0 8 24 rgba(0,0,0,.12)` 阴影。
   内联编辑仍留在原消息位置，Enter 保存、Esc 取消、附件保留等行为不变。

### 16.3 状态所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| `WindowMaximized` / `WindowFullScreen` | `ChatApp` | 宿主窗口事件写入；仅 UI 会话内，不持久化 |
| 外壳圆角与轮廓 | `ChatApp.windowShellRadius()` | 只读派生；普通态 10px + 1px 鼠标穿透轮廓，最大化/全屏均为 0 |
| 窗口原生选项 | 宿主入口 | `DisableShadow`、`Transparent`、`CornerRadius` 由两个入口保持一致 |
| 输入区表面 | `composerSurface` | Composer 与内联编辑共用的唯一外观定义 |
| `ChatMessageItem.Editing` / `EditText` | 消息项自身 | 原有内联编辑状态，不因外观复用而改变 |

### 16.4 接口

```go
// internal/ui/window_shell.go
func (app *ChatApp) windowShellRadius() float32

// internal/ui/composer_surface.go
func composerSurface(card ui.Element, tk *theme.Tokens) ui.Element
```

### 16.5 事件时序

```text
原生窗口创建
  ├─ 读取 IsMaximized / IsFullScreen ──▶ ChatApp 状态快照
  ├─ OnMaximize / OnEnterFullScreen ───▶ true + 重绘
  └─ OnUnmaximize / OnLeaveFullScreen ─▶ false + 重绘

ChatApp.View
  Root.Background(Transparent)
  └─ shell := Column.Fill().Radius(windowShellRadius()).Clip()
       ├─ !Vibrancy：shell.Background(BgLayout)
       ├─ topBar / sidebar / conversation / sidePane / modals
       └─ outline := Box.Absolute().Fill().Border(1).PassThrough()（仅普通态）
```

### 16.6 验收场景

1. `go test ./internal/ui/ -run 'WindowShell|InlineEdit' -count=1` 通过。
2. 普通窗口四角为透明/圆角，标题栏随外壳一起被裁切，外沿存在清晰的 1px
   轮廓；最大化或全屏时四角与轮廓均为 0。
3. Linux 窗口外不再绘制系统阴影；指针在可见窗口外可直接点到下层窗口。
4. 用户消息进入编辑态后，输入框、附件与操作按钮位于同一张 Composer 表面内，
   圆角、底色、边框、内距与底部输入卡一致。
5. 编辑保存、取消、附件和按键行为沿用 §12.6 的既有验收场景。

### 16.7 非目标

- 不重做系统级窗口投影（关闭原生阴影后不在应用内模拟整窗外阴影）。
- 不改变弹窗、菜单、Toast 自身的阴影层级。
- 不把内联编辑改回底部 Composer；位置和交互语义仍按 §12。
- 不为透明圆角区域额外实现异形输入区域；缩放/拖动仍由 MyGo 的窗口边缘处理。

---

## 17. 终端选区复制与粘贴（本次新增）

> **⚠️ 实现已作废（2026-12-09 复核）**：本节描述的是当时自绘网格 + 自管选区的方案
> （`internal/ui/terminal_selection.go`，已随 50e6314 删除）。终端后来换成
> `github.com/egoist/mygo/plugins/terminal`（libghostty-vt），选区、Ctrl+Shift+C/V、
> 右键复制/粘贴、全选都由插件提供，`internal/ui/terminal_view.go` 现在只剩
> `mygoterm.View(...)` 一行接线。下文保留为当时的设计与踩坑记录，**不要再按它改代码**。

### 17.1 背景

用户报障（2026-11-21）：底部终端「只能输入，没有复制粘贴的右键和快捷键」。
根因是三处断线，而不是单点 bug：

1. **没有选区**：终端网格只是逐格渲染字符，既没声明 mygo 的 `Selectable()`，
   也没有自绘选区，文本不可选中，复制无从谈起。§11.5 曾把「选中复制」写进
   非目标，属于当时有意砍掉的能力。
2. **没有右键菜单**：网格没挂 `ContextMenu`；mygo 的右键分发（`menuPress`）
   只对声明了菜单/可编辑/可选中的元素弹菜单，右键于是毫无反应。
3. **快捷键是死键**：`handleTerminalInput` 把 Ctrl+Shift+C/V 放行
   （`return false`，注释「留给应用的复制粘贴」），但 `handleGlobalShortcuts`
   没有 copy/paste 命令；mygo 内置复制只作用于 Selectable/可编辑元素，且终端里
   Ctrl+C 必须保持 SIGINT（`\x03`），本来就不能借用。

### 17.2 目标

终端网格支持与主流终端一致的选区复制/粘贴：

1. **选区**（网格内自绘）：
   - 左键拖选；双击选词、三击选整行（`InputEvent.Clicks`），拖动时按词/行
     粒度扩展；选中格以高亮底色覆盖渲染（含 ANSI 彩色行），光标反色优先，
     保持光标可见；
   - 左键按下即收起旧选区为新锚点；右键点在选区内保持选区，点在选区外收起。
2. **复制**：右键菜单「复制」与 Ctrl+Shift+C。流式语义：首行从起始列到行尾、
   中间整行、末行行首到结束列；每行去尾部空格，行间 `\n`（与 xterm/GNOME 一致）。
   无选区时「复制」禁用、快捷键无操作。
3. **粘贴**：右键菜单「粘贴」与 Ctrl+Shift+V。剪贴板文本写入 PTY，
   `\r\n`/`\n` 归一为 `\r`（回车键发的就是 `\r`，保证「复制→粘贴」往返一致），
   并清预编辑、回到实时屏幕。
4. **全选**：右键菜单「全选」，范围为整个回看缓冲 + 实时屏幕。
5. 菜单键（Shift+F10 / Menu 键）走 mygo 对聚焦元素的同一条菜单路径。

### 17.3 状态所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| 选区 | `TerminalTab.sel`（`terminal_selection.go`） | 内容坐标：L = `Scrollback - scroll + viewY`（`history ++ 实时屏幕` 的行号），X 为列；anchor/caret 双端 + 粒度 + 拖拽中标志 |
| 网格几何 | `TerminalTab.geom`（`terminalBody` 每帧写入） | 单元格宽高、cols/rows、渲染帧的 L 基准（`baseL`），指针事件用它换算格子坐标 |
| 剪贴板 | 系统剪贴板（`ui.Services`） | 复制/粘贴只经 `Services.Read/WriteClipboard` |
| 历史行 | `terminal.Session.history` | 只读取；`internal/terminal` 不改 |

### 17.4 实现要点

- **不用 mygo `Selectable()`**：它的选区以「段落」为单位——终端一行里换色的
  字符段各自成段，默认复制会在色段之间插换行，复制出来会碎行；且段落文本一变
  就清空选区，终端一有输出选区就没了。终端语义（去尾空格、`\n`→`\r`、
  Ctrl+C=SIGINT）也都得自己管，故在网格内自绘选区。
- **坐标稳定性**：内容坐标 L 在「历史追加/屏幕滚动」下不变（同一段内容的行号
  不随滚动移动），选区因此随内容走（同 GNOME Terminal），新输出不清除选区。
  历史截断（>4000 行）会让 L 整体平移：选区记录锚定时的 `Scrollback`，
  查询时按增量重定基并夹取；截断造成的其余极端漂移不另行处理。
- **清除时机**：任何写入 PTY 的输入（上屏文本、按键序列、粘贴）清除选区并把
  `scroll` 归零；复制、滚动回看不清除。
- **复制组装**：`SnapshotAt` 按窗口取行（选区跨屏时逐窗拼接），
  纯函数 `terminalStreamText` 负责流式裁剪与去尾空格，不依赖 shell。
- **按键边界**：Ctrl+Shift+C/V 由 `handleTerminalInput` 消费（不再放行到全局）；
  Ctrl+C 仍是 SIGINT（`\x03`）不复制。macOS 菜单栏的 copy/paste 走
  `InputCommand`（"copy"/"paste"/"selectAll"）落到同一处理。
- **右键不吞事件**：指针手势只接管左键（`InputPointerDown/Move/Up`）；
  右键 `return false`，交给 mygo `menuPress` 打开挂在网格上的 `ContextMenu`。

### 17.5 验收场景

1. `go test ./internal/ui/ -run 'TerminalSel|TerminalCopy|TerminalPaste|TerminalMenu|TerminalWord'`：
   - 纯函数：流式裁剪（首/中/末行、去尾空格、单行、空行）、`\n`/`\r\n`→`\r`
     归一、词边界（字母数字与路径符号为词，空白/标点断词）、选区归一与截断重定基；
   - 集成（真实 shell）：拖选出选区后 Ctrl+Shift+C，剪贴板文本 = 屏幕对应行
     （去尾空格、行间 `\n`）；双击选词、三击选行范围正确；
   - 右键弹出含「复制/粘贴/全选」的菜单，无选区时「复制」禁用；选中后选
     「复制」写入剪贴板；`SetClipboard` 后选「粘贴」，PTY 收到文本（换行已
     归一为 `\r`）；「全选」覆盖整个回看缓冲 + 实时屏幕。
2. 既有终端用例（按键序列、IME、滚轮回看、标签生命周期、拖拽改高）保持通过。
3. 手动验收：明/暗主题下选中高亮可见；选中后直接打字选区消失且回到实时屏幕；
   回看历史中拖选后复制不跳回实时屏幕。

### 17.6 非目标

- 不做 Shift+方向键扩展选区（保持 PTY 按键语义不变）。
- 不做中键粘贴（X11 PRIMARY 选择缓冲）。
- 不做拖选到边缘自动滚动、不做终端内查找。
- 不做宽字符跨格的选区边界吸附（当前 vt10x 无宽字符栅格，字符与格一一对应）。

---

## 18. 用户消息选区、会话级右侧面板与分步澄清问答（本次新增）

### 18.1 背景

用户报障（2026-11-25）：

1. 自己发出的消息只能点「编辑」，正文不能拖选，也不能用系统复制快捷键复制。
2. 右侧面板打开的文件会跨会话保留：在任务 A 打开文件后切到任务 B，B 仍显示 A 的 Tab。
3. `AskUserQuestion` 一次返回多题时，所有题目同时铺在一张卡里，整块高度叠在一起；
   应改为逐题展示，答完当前题再进入下一题。

根因：

- 用户气泡正文直接使用 `display.Text`，没有调用 MyGo 的 `Selectable()`；
  操作栏虽然有复制按钮，但正文段落没有参与引擎的文本选区。
- `SidePaneOpen` / `SidePaneTabs` / `ActiveSidePaneTabID` 只有 `ChatApp` 一份，
  切换会话只换消息与工作区，从未保存或恢复面板状态。
- `components.QuestionCard` 对 `questions` 做整批 `for` 循环渲染，并只有一个统一提交按钮。

### 18.2 产品规则

1. **用户消息可选择**：
   - 用户气泡正文（含历史消息）使用专包正文的 `Selectable()` 容器渲染，支持拖选、双击选词、
     三击选段、`Cmd/Ctrl+C` 与右键「复制 / 全选」；
   - 选区不进入编辑态；任意用户消息具备编辑能力（保存后从该条截断并重新生成），
     UI 编辑入口只画在最新一轮，避免误点早期轮次截掉后续全部对话；
   - 最新一轮同时提供「重新发送」入口（等价于不改文本的编辑保存，用于重跑本轮）；
   - 每条用户消息提供删除入口；删除该条及其之后的全部对话，需二次确认；
     若删的是会话第一条消息，则整个会话一并删除（确认框换成「删除任务」措辞），
     避免留下一个侧栏仍占行、点进去什么都没有的空壳会话；
   - 操作栏的复制按钮保留并提供悬停提示（「复制消息」/「已复制」），作为一键复制整条消息的快捷入口；
   - 图片缩略图与附件按钮仍是独立控件，不并入正文选区。
2. **右侧面板与产物按会话隔离**：
   - 是否展开、Tab 列表、当前激活 Tab 属于会话级 UI 状态；
   - 切换会话时先暂存当前会话的面板状态，再恢复目标会话的状态；
   - 第一次进入某个会话时默认收起且无 Tab，不复用上一个会话的状态；
   - 切回一个用过的会话时恢复它离开前的展开态、Tab 与激活项；
   - 草稿态使用独立所有者键；草稿首次落盘成会话时，把草稿的面板状态转交给新会话；
   - 删除会话时回收它的面板状态并清空 `sidePaneOwnerKey`，避免切到下一会话时把已删会话 ID 回写到 `sidePaneOwners`；若切下一会话失败则退回草稿态；
   - 后台会话执行修改文件工具完成时，不得写入当前展示会话的 `Artifacts`（以免污染侧栏「审查变更」），切回该会话时由 `rebuildArtifactsLocked` 从会话历史重建；
   - 多会话注册表（`PlanReg != nil`）模式下，切会话仅重置 UI 投影（`PlanExpanded`、`SelectedAnswers`、`QuestionFlow`），不误清原会话后台运行中的 `PlanController`；
   - 面板宽度 `SidePaneWidth` 仍是用户全局偏好，不随会话切换；
   - 面板状态只保存在内存，不写入 `ui-state.json`，重启后从收起空面板开始。
3. **交互选择与审批卡单槽逐个展示**：
   - **跨卡片单槽互斥**：输入框上方的 `renderInteractionDock` 同一时刻只渲染**一张**阻塞交互卡，按优先级依次展示：**工具权限审批卡 → 澄清提问卡 → 方案卡片（待审/制定中）**。用户审批或提交当前卡片后，自动显示队列中的下一张，绝不叠在一起；
   - **多条权限审批逐条处理**：`PendingPermissions` 按当前会话优先、同会话内按 `RequestID` 升序排队展示；存在多条待批请求时卡片头部显示「待审批 1 / N」计数徽标；
   - **多批次提问串行排队**：`plan.Controller.AskQuestions` 对同一会话的并发提问按顺序排队等待，上一批答复或取消后才挂出下一批；
   - **单批多题逐题分页**：同一批 `questions` 只渲染当前一题，标题行显示「第 N / 总数 题」；非最后一题显示「上一题 / 下一题」，最后一题显示「上一题 / 提交答案」（首题不显示「上一题」）；
   - 同一 `RequestID` 内保留当前题号与已选答案（多选采用精确切片增删，避免子串误伤与多余逗号）；`RequestID` 变化时题号归零、清空旧答案；
   - 提交仍走 `RespondQuestions(sessionID, requestID, answers)`，提交后清空草稿答案。

### 18.3 状态所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| 用户消息选区 | MyGo 文本引擎 | 由正文段落的 `Selectable()` 声明；不新增应用状态 |
| 当前会话面板状态 | `ChatApp.SidePaneOpen` / `SidePaneTabs` / `ActiveSidePaneTabID` | 当前所有者的工作副本，渲染只读这三项 |
| 非当前会话面板快照 | `ChatApp.sidePaneOwners` | 键为 `sessionID` 或草稿键；切换时整组暂存/恢复 |
| 面板所有者键 | `ChatApp.sidePaneOwnerKey` | 显式记录当前工作副本属于哪个会话/草稿，避免在 `CurrentSession` 清空过程中误存 |
| 面板宽度偏好 | `ChatApp.SidePaneWidth` | 全局偏好，沿用 `setSidePaneWidth` 唯一写入口 |
| 当前题号 | `ChatApp.QuestionFlow.Index` | 仅 UI 投影；由 `QuestionFlow.RequestID` 校验归属 |
| 当前答案草稿 | `ChatApp.SelectedAnswers` | 以问题原文为键；同批提问内跨题保留 |

### 18.4 接口

```go
// internal/ui/components/question.go
func QuestionCard(
    c *ui.Context,
    questions []plan.Question,
    index int,
    selectedAnswers map[string]string,
    onSelect func(questionText, label string, multiSelect bool),
    onIndexChange func(index int),
    onSubmit func(),
)

// internal/ui/side_pane.go
type sidePaneOwnerState struct {
    open        bool
    tabs        []*SidePaneTab
    activeTabID string
}

func (app *ChatApp) switchSidePaneOwnerLocked(ownerKey string)
func (app *ChatApp) promoteDraftSidePaneStateLocked(sessionID string)
func (app *ChatApp) dropSidePaneOwnerLocked(sessionID string)
```

### 18.5 事件时序

```text
切换会话 A → B：
  SelectSession(B)
    → activateSessionLocked(B)
      → switchSidePaneOwnerLocked(B.ID)      // 所有者键仍是 A
          ├─ sidePaneOwners[A.ID] = snapshot(当前 A 面板)
          ├─ sidePaneOwnerKey = B.ID
          └─ 恢复 sidePaneOwners[B.ID]；没有则收起空面板
      → hydrate B 的消息 / 工作区 / 运行态

草稿首次提交：
  ensureSessionForSubmitContent
    → 创建 session S
    → promoteDraftSidePaneStateLocked(S.ID)
        ├─ 将当前草稿面板快照移到 sidePaneOwners[S.ID]
        └─ sidePaneOwnerKey = S.ID
    → CurrentSession = S

多题澄清：
  pendingQuestions + requestID
    → QuestionFlow.RequestID != requestID ? 归零题号 + 清空答案
    → 只渲染 questions[QuestionFlow.Index]
    → 上一题 / 下一题只改 Index
    → 最后一题提交一次 RespondQuestions(requestID, answers)
    → pendingQuestions 清空，卡片消失
```

### 18.6 验收场景

1. `go test ./internal/ui/ -run 'UserMessage.*Select|SidePane.*Session|Question.*Step|InteractionDock'`：
   - 用户消息正文拖选后 `Cmd/Ctrl+C` 得到原文，右键菜单含「Copy / Select All」，点击复制按钮可用且带悬停提示；编辑按钮仍能进入内联编辑；
   - A 会话打开文件 → 切 B 为空且收起 → 切回 A 恢复文件 Tab 与展开态；
   - A 打开文件 → 新建任务为空 → 返回 A 恢复；草稿打开文件后提交，新会话继承该 Tab；
   - 删除 A 后切换到下一会话，`sidePaneOwners` 不再回写 A；后台会话完成写文件工具时不污染当前展示会话的 `Artifacts`；
   - `renderInteractionDock` 同时存在权限审批、澄清提问与计划卡时，一次只渲染最高优先级的一张卡片，审批/提交后依次展示下一张。
2. `go test ./internal/ui/components -run 'QuestionCard'`：
   - 两题时首帧只出现第一题，第二题文本不出现；
   - 点击「下一题」后只出现第二题；「上一题」能回退；
   - 最后一题只显示「提交答案」，点击后 `onSubmit` 恰好调用一次；
   - 同一请求内切题后答案保留，`RequestID` 变化时题号与答案重置。
3. `go test ./internal/core/plan/...`：并发多次 `AskQuestions` 按序排队，互不覆盖。
4. `CGO_ENABLED=0 go build ./...`、`go vet ./...` 与相关既有 UI 用例通过。

### 18.7 非目标

- 不把右侧面板状态持久化到磁盘；跨重启恢复不在本次范围。
- 不把右侧面板 Tab 在会话之间共享或复制。
- 不新增「自定义文本答案」控件；澄清回答仍以现有选项选择为主。

---

## 19. 底部终端抽屉：按工作区隔离（本次新增）

### 19.1 背景与目标

此前 `Terminals` / `ActiveTerminalID` / `TerminalDrawerOpen` 是 `ChatApp` 全局共享字段，切到其它项目的会话会把上一个项目的终端标签和抽屉展开态一并带过去，工作目录也不随项目切换。

对齐原版 ZCode `Terminal.tsx` 的 `workspaceKey` 隔离口径：

1. **按工作区路径隔离**：键为 `terminalWorkspaceKeyForPath`（当前会话工作区绝对路径；草稿态取 `DraftWorkspacePath` / `DraftProjectID` 对应路径，回落默认工作区）。
2. **同项目多会话共享**：同一工作区内切换会话仍看到同一批终端标签和抽屉开关状态。
3. **跨项目切换保活 PTY**：切到别的工作区只把当前标签列表、`activeTabID`、`open` 暂存进 `terminalWorkspaces` 并恢复目标工作区快照，**不调用 `Close()`**；后台工作区的长任务不会被切会话杀掉。只有手动关闭标签（最后一个关闭时收起抽屉）或退出应用（`CloseAllTerminals` 遍历所有工作区快照关闭全部 PTY）才结束进程。
4. **归属入口同步**：View 帧首调用 `syncTerminalWorkspace()`，同时 `ToggleTerminalDrawer` / `StartTerminalSession` / `EnsureTerminalSession` / `StopTerminalSession` 入口先同步，避免同帧时序差把 A 的标签记到 B 名下。
5. **ID 跨工作区唯一**：`nextTerminalID` 在单调计数器上避开当前与所有快照里的 ID，防止隐藏工作区的 PTY 退出回调误关当前工作区的同名标签；后台工作区 PTY 退出时 `StopTerminalSession` 也会清理对应快照里的标签。

### 19.2 状态所有者

| 状态 | 所有者 | 说明 |
| --- | --- | --- |
| 当前工作区终端标签 | `ChatApp.Terminals` / `ActiveTerminalID` | 当前工作区的工作副本 |
| 当前工作区抽屉开关 | `ChatApp.TerminalDrawerOpen` | 随工作区快照暂存/恢复 |
| 各工作区快照 | `ChatApp.terminalWorkspaces` | 键为绝对工作区路径，值为 `terminalWorkspaceState{open, tabs, activeTabID}` |
| 工作副本归属键 | `ChatApp.terminalWorkspace` | 记录当前工作副本属于哪个工作区，防止首次同步误清既有标签 |
