# 交接：原生 GUI 重构进展（P0-0 外壳 + P0-3 侧栏 + P0-4 会话时间线 + P0-5 Composer + P0-6 Side Pane + P0-2 侧栏拖拽 + P0-8 消息操作/分支 已完成）

> 日期：2026-11-18 ｜ 分支：`feat/mygo-agent-core` ｜ 范围：当时的 `apps/zcode-go`
>
> **历史记录（2026-12 复核）**：本文是外壳重构过程中的交接笔记，其中的
> `pkg/code`、`internal/linux/surface.go`、`pkg/markdown` 等路径是当时 mygo 仓库内的模块，
> 现已不在本仓库；mygo 也改为官方模块依赖（见 `go.mod`）。保留作为踩坑记录，不再更新。
> 状态：**P0-0、P0-2（侧栏拖拽调宽）、P0-3、P0-4、P0-5、P0-6（Side Pane）与 P0-8（消息内联编辑、按会话草稿、Retry、分支到新聊天）已完成并验证**。下一步可做宽度持久化、侧栏收起留白或通用弹窗。
> 相关文档：[ui-shell-spec.md](ui-shell-spec.md)（P0-2 见 §9，P0-4 见 §8，P0-8 见 §12）、[ui-reference/README.md](ui-reference/README.md)（原版 UI 全量参考）、[ui-reference/10-go-roadmap.md](../archive/go-roadmap-2026-11.md)（后续路线）

---

## 0. 落地阶段概览

| 步骤 | 内容 | 关键文件 |
| --- | --- | --- |
| P0-0 | 标题栏 + 264px 侧栏 + 48px Header 外壳，接入 Lobe MyGo | `shell.go`、`shell_view.go`、`chat.go`、两个 `main.go` |
| P0-3 | 侧栏视觉对齐：品牌区、多项目折叠树、右键菜单、相对时间与标题推断 | `shell_view.go`、`session.go`、`assets/icon/` |
| P0-4 | 消息列限宽、assistant 平铺 Markdown 流式、推理默认收起、工具卡五态可折叠 | `conversation.go`、`conversation_layout_test.go`、`components/diff.go` |
| P0-5 | 原版输入卡片（Composer）：16px 圆角卡片、多行编辑、模式切换弹窗、容量指示与模型胶囊 | `composer.go`、`chat.go`、`snapshot_test.go` |
| P0-6 | 右侧面板（Side Pane）：三栏布局、48px TabStrip、Diff 审查、代码预览、终端输出与对话深度联动 | `side_pane.go`、`side_pane_view.go`、`side_pane_test.go`、`chat.go` |
| P0-7 | 设置面板：19 个分区导航、模型供应商双栏配置（目录/模型元数据）、连接测试与保存热生效 | `settings.go`、`settings_view.go`、`settings_test.go`、`settings_snapshot_test.go` |
| P0-7b | 供应商与模型目录：15 个内置供应商预设、上下文窗口/输出上限/视觉/思考档位元数据、聊天页模型菜单双栏 | `internal/config/providers.go`、`provider_logo.go`、`composer.go` |
| P0-2 | 侧栏拖拽调宽：4px 命中区 + 2px hover 指示线、264..480 夹取、越界记账、`←/→` 16px、`Home/End`、双击复位 264 | `sidebar_resize.go`、`sidebar_resize_test.go`、`shell_view.go`、`chat.go` |
| P0-8 | 消息内联编辑、按会话 Composer 草稿、真正 Retry、按轮次「分支到新聊天」、操作按钮 tooltip | `message_actions.go`、`conversation.go`、`chat.go`、`session.go`、`sidebar_state.go`、`shell_view.go`、两个 `main.go` |

---

## 1. 改动清单

### 1.1 依赖（`go.mod` / `go.sum`）

```go
github.com/lobehub/lobe-mygo v0.0.0-20261116124832-d88b4ad7f238 // indirect
github.com/yldm-tech/ai-logo/mygo v1.22.0                        // indirect
```

- `lobe-mygo` 上游**没有版本 tag**，必须 pin commit；升级时 `go get github.com/lobehub/lobe-mygo@<commit>` 后重新跑测试。
- `ai-logo/mygo` 本步只登记依赖，**尚未使用**（模型菜单接 provider 图标时才用）。注意其 `icons.zip` 约 29MB 会内嵌进二进制，接入时只取实际用到的品牌。
- 两者都能与本地 `~/VSCode/mygo`（v0.9.2，通过 `replace`）正常编译。

### 1.2 新增文件

| 文件 | 作用 |
| --- | --- |
| `internal/ui/shell.go` | 外壳几何常量（`SidebarDefaultWidth=264`、`SidebarMaxWidth=480`、`HeaderHeight=48`、`ConversationMinWidth=360`、`TitleBarHeight=38`）+ `ApplyTheme(c)`、`Tokens(c)` 门面 |
| `internal/ui/shell_view.go` | 外壳渲染：`titleBar` / `sidebarToggle` / `header` / `sidebar` / `sidebarBody` |
| `docs/ui/ui-shell-spec.md` | 本步 spec（状态所有者、接口、验收场景、风险） |
| `docs/ui-reference/*` | 原版 UI 全量布局参考（13 份，见 README） |
| `docs/ui/ui-shell-handoff.md` | 本文件 |
| `internal/ui/conversation.go`（P0-4） | 会话体：`conversationContentWidthOf` 三档限宽、`renderConversationRow`（支持 Turn Group 聚合与用户气泡编辑）、`reasoningCard`（思考 · 持续了几秒 + 弱色左导线展开） |
| `internal/ui/tool_cards.go`（P0-4 高保真） | 原版专属高保真工具卡：待办卡（0/N 进度与状态清单）、编辑 Diff 卡（-GO 语言徽标与增删统计）、查阅卡（目录路径预览）、终端卡（拟真深色窗口与执行代码） |
| `internal/ui/empty_state.go`（P0-4 草稿态） | 新建/空会话草稿态：时间仪式感问候语 + 居中欢迎文案 + Composer（示例提示词胶囊已于 2026-11-19 下线，见 `ui-shell-spec.md` §15） |
| `internal/ui/conversation_layout_test.go`（P0-4） | 布局回归：用 `Tester.Find` 断言工具摘要行宽度，防止消息列再次塌成窄条 |
| `internal/ui/conversation_tools_snapshot_test.go`（P0-4） | 高保真工具卡全景渲染快照测试，确保思考、待办、查阅、编辑、终端五大组件对齐 |
| `internal/ui/composer.go`（P0-5） | 底部输入卡片：16px 圆角卡片、多行编辑、模式切换弹窗、容量指示与模型胶囊 |
| `internal/ui/sidebar_resize.go`（P0-2） | 侧栏拖拽调宽：`sidebarWidthLimits` / `clampSidebarWidth` / `sidebarWidth(c)` / `setSidebarWidth` / `dragSidebar`（越界记账）/ `nudgeSidebar`（键盘）/ `sidebarResizeHandle`（4px 命中区 + 2px 指示线） |
| `internal/ui/sidebar_resize_test.go`（P0-2） | 8 个回归：把手几何、拖拽、上下限、越界回拖、双击复位、键盘 ←/→/Home/End、收起隐藏、窄窗口只收敛渲染宽度、hover 指示线像素校验 + 视觉快照 |
| `internal/ui/side_pane_resize.go`（2026-11-19） | 右侧面板拖拽调宽：`sidePaneWidthLimits` / `clampSidePaneWidth` / `sidePaneWidth(c)` / `setSidePaneWidth` / `dragSidePane` / `nudgeSidePane` / `sidePaneResizeHandle`（4px 命中区贴面板左缘 + 2px 指示线） |
| `internal/ui/side_pane_resize_test.go`（2026-11-19） | 9 个回归：把手几何、拖拽、上下限（240 / 窗口−侧栏−会话列 360）、越界回拖、双击复位 420、键盘 ←/→/Home/End、收起隐藏、窄窗口只收敛渲染宽度、面板宽度驱动消息列 + hover 指示线像素校验 + 视觉快照 |
| `internal/ui/message_actions.go`（P0-8） | 历史轮次聚合 `hydrateMessagesLocked`、`SourceIndex`、按会话草稿 stash/restore、`commitMessageEdit`、`retryLastTurn`、`BranchFromMessage`、`activateSessionLocked` |
| `internal/ui/message_actions_test.go`（P0-8） | 历史分组去重、未完成轮次、按会话草稿持久化、Retry、分支、每轮一份操作栏、tooltip hover |
| `internal/ui/message_actions_snapshot_test.go`（P0-8） | 操作栏与内联编辑视觉快照导出（`/tmp/cofellow_message_actions.png`、`/tmp/cofellow_message_edit.png`） |

### 1.3 修改文件

| 文件 | 改动 |
| --- | --- |
| `internal/ui/chat.go` | 接入 `renderComposer` 替换原单行文本框；新增模式选择与弹窗显隐状态；初始化模型配置与思考等级 |
| `internal/ui/chat.go`（P0-2） | 新增 `sidebarDragging` / `sidebarOvershoot` 瞬时状态；`conversationWidth` 改用 `sidebarWidth(c)`（渲染宽度） |
| `internal/ui/shell_view.go`（P0-2） | `sidebar()` 用 `sidebarWidth(c)` 定宽并挂载 `sidebarResizeHandle`；`topBarBrand` 同源取宽，拖拽时顶栏品牌区与会话列左边界同步移动 |
| `internal/ui/terminal_view.go`（P0-2） | 终端列数换算改用 `sidebarWidth(c)`，拖宽后 PTY 网格按真实列宽重算 |
| `internal/ui/terminal_view.go`（IME/分界） | 抽屉顶边改固定色 `terminalDividerColor`；网格每帧 `TextCaret(caret)` 接系统输入法；`InputCompose` → `TerminalTab.preedit`（画在光标格、带下划线、不写 PTY）；`InputText`/落键时清空预编辑 |
| `internal/ui/terminal_ime_test.go`（新增） | 分隔线像素回归（明/暗主题 + 对比度）、IME 接线回归（`TextCaret` ok / 组字不上屏 / 落点与组字光标一致 / 上屏进 PTY）、滚轮回看与「回到最新」提示、组字视觉快照 |
| `internal/terminal/session.go`（回看） | 新增 `history` 滚动缓冲（按行切块喂解析器检测顶行被顶出）、`SnapshotAt(offset)`、`Scrollback()`；`Snapshot()` = `SnapshotAt(0)` |
| `internal/ui/terminal_view.go`（抽屉布局） | 4px 拖拽条 `terminalResizeBar`（`HandleInput` 实现拖拽、双击复位、↑/↓/Home）；`terminalDrawerCap`/`terminalDrawerHeight`/`terminalDock`/`terminalDrawerOverlay`；滚轮 → `TerminalTab.scroll`，按键归零 |
| `internal/ui/chat.go`（抽屉布局） | 草稿态抽屉改绝对覆盖层（输入框不动），会话态占位（顶起输入框）；新增 `terminalDragging/terminalOvershoot/terminalPressY/composerBottom` |
| `internal/ui/composer.go`（抽屉布局） | 草稿态每帧记录输入卡底边 `composerBottom`（`LayoutBounds()`），供抽屉封顶 |
| `internal/session/session.go`（P0-8） | `Session/SessionMeta` 新增 `parentSessionId`；新增 `ForkSession(sourceID, throughMessage, title)`（同锁 load/save、JSON 深拷贝、拒绝悬空 tool call 前缀） |
| `internal/ui/chat.go`（P0-8） | `ChatMessageItem` 新增 `SourceIndex/Editing/EditText`；`ChatApp` 新增 `InputDrafts`；`NewChatApp/SelectSession/enterDraft/DeleteSession` 接入 hydrate 与草稿；`SubmitPrompt` 捕获本轮会话/历史快照、只回填本轮工具/产物、首轮 system 插入后平移 `SourceIndex` |
| `internal/ui/conversation.go`（P0-8） | 用户气泡原地 `TextArea` 编辑（Enter 保存/Esc 取消）、编辑与复制 tooltip、复制 1.2s 勾选反馈、助手操作栏新增分支按钮；`role=tool/system` 渲染兜底跳过 |
| `internal/ui/sidebar_state.go`（P0-8） | `ui-state.json` 增加 `drafts`（sessionId → Composer 原文），新增 `SaveDrafts()` 供窗口关闭时落盘 |
| `internal/ui/shell_view.go`（P0-8） | 任务行对 `ParentSessionID != ""` 显示 fork 图标 + tooltip |
| `main.go` / `cmd/app/main.go`（P0-8） | 启动时不再直接覆盖 `CurrentSession`，改为 `SelectSession(sess.ID)` 保持 UI/历史一致；关闭前 `SaveDrafts()` |
| `internal/ui/snapshot_test.go` | 增加 Popover 展开态的快照导出验证 |
| `internal/ui/components/diff.go` | `DiffView` 外层补 `AlignSelf(ui.Stretch)`，否则 diff 块比详情框窄一截 |
| `main.go` | 窗口选项：`MinWidth/MinHeight=960/600`、`TrafficLightPosition{12,12}`、`Vibrancy: VibrancySidebar`、`BackgroundColor: light-dark(#f8f8f8,#161616)`、`StateKey: "main-window"`，尺寸 1180×800 |
| `cmd/app/main.go` | 同上（与根 `main.go` 统一，原来 1050×720 无其余选项） |

### 1.4 未改动（保持原样）

plan/question 卡片、agent/session/tool 全部包，以及 `View` 的 `switch app.ActiveTab` 三分支逻辑。P0-0 后 `components.ReasoningCard` / `ToolCard` 不再被调用（逻辑已迁入 `conversation.go`），但文件保留，等侧栏/面板重构完一并清理。

## 2. 当前界面结构（与代码一一对应）

```
ui.Column.Fill()（c.Vibrancy() 时透明，否则 tk.BgLayout）
├─ titleBar()                                  internal/ui/shell_view.go:26
│  └─ Row.Height(bar.Height 或 38).DragWindow()
│     ├─ 侧栏开关 + Back + Forward（Small ActionIcon）
│     ├─ Spacer（拖拽区）
│     └─ StatusMessage（Secondary 12px）
└─ Row.Grow(1).Basis(0).MinHeight(0).AlignItems(Stretch)
   ├─ sidebar()                                shell_view.go:403
   │  └─ Column.Width(sidebarWidth(c)).Clip().BgContainer + 右侧 border
   │     ├─ sidebarBody()                      shell_view.go:415
   │     │  ├─ 导航：New task / Automations（Block Borderless Clickable，高 32）
   │     │  ├─ 列表头：Tasks + Search + ListFilter（ActionIcon Small）
   │     │  ├─ 会话列表：display.List{Compact: true}（唯一纵向滚动区）
   │     │  └─ 底部：CGO_ENABLED=0
   │     └─ sidebarResizeHandle()               sidebar_resize.go:92（Absolute 覆盖右缘 4px）
   │        ├─ Dragged() → dragSidebar(dx)（越界记 sidebarOvershoot）
   │        ├─ DoubleClicked() → 复位 264；Shortcut ←/→/Home/End
   │        └─ Draw：hover/聚焦/拖动时画 2px 内缩蓝线（tk.Blue）
   └─ Column.Grow(1).MinWidth(360).BgContainer
      ├─ header(title, sessionID)              shell_view.go:74
      │  ├─ 左：标题（14 Strong）+ sessionID（11 Code）
      │  └─ 右：action.Segmented(Chat / Files & Changes / Automations)
      └─ switch app.ActiveTab → renderChatWorkflow / ArtifactViewer / AutomationView

renderChatWorkflow（P0-4 后的会话体）
├─ PlanCard（若处于计划模式）
├─ ui.List(Grow(1)) → 每行 Row[ Spacer | renderMessage(m, contentWidth) | Spacer ] 居中
│  └─ renderConversationRow                  internal/ui/conversation.go:54
│     ├─ user：右对齐气泡 Width≤min(content*0.85, 576)，Radius(12,2,12,12)，FillSecondary
│     └─ assistant：Column.Width(contentWidth).AlignItems(Stretch).Gap(12)
│        ├─ reasoningCard → 摘要行（Brain + "Thought process · N words" + chevron）默认收起
│        ├─ toolCard × N → 摘要行（状态图标 + 工具名 + 五态 Tag + chevron），展开显示 toolOutput
│        └─ markdown.Markdown{Variant: Chat, Animated: !done}（Lobe，流式逐字淡入）
└─ QuestionCard（若有待答问题）+ 底部输入行
```

消息列宽度（`conversationContentWidthOf`，等价原版 `conversationLayout.ts`）：

| 会话列宽度 | 消息列宽度 |
| --- | --- |
| < 864px | 全宽 |
| ≥ 864px | `min(列宽 - 96, 896)` |
| ≥ 1280px | `min(列宽 - 384, 1152)` |

保留的测试契约：`ui.NewTester` 通过控件 `Label` 定位，`"+ New Task"`、`Send`、`Stop`、`Expand` / `Collapse`（工具卡摘要行）标签都必须存在（见 §4 坑 1、坑 9）。

## 3. 验证结果（实测，非推断）

| 命令 | 结果 |
| --- | --- |
| `go build ./...` | ✅ |
| `go vet ./...` | ✅ |
| `go test ./...` | ✅ 全部包通过（`internal/ui` 0.74s、`test/e2e` 0.012s） |
| `go test ./internal/ui/ -run TestConversationRowSpansContentWidth` | ✅ 布局回归（消息列宽度断言） |
| `go test ./internal/ui/ -run TestChatApp_ExportVisualSnapshot` | ✅ 输出 3 张 PNG |
| `gofmt -l`（改动文件） | ✅ 无输出 |

P0-2（侧栏拖拽）的实测结果：

| 命令 | 结果 |
| --- | --- |
| `go test ./internal/ui/ -run 'TestSidebarResize\|TestSidebarWidthClamp'` | ✅ 9 个用例全通过（含 hover 指示线像素校验与快照导出） |
| `CGO_ENABLED=0 go build -o /tmp/cofellow-app ./cmd/app` | ✅ 26MB（含 Lobe + 字体资源） |
| `CGO_ENABLED=0 go build -o /tmp/cofellow-cli ./cmd/cli` | ✅ 12MB |
| `go test ./...` | ✅ 全包通过（`internal/ui` 8.25s 含全部无头快照） |

P0-2 快照：`/tmp/cofellow_sidebar_resized.png` — 侧栏拖到 380px、指针停在把手上，可见 2px 蓝色指示线；顶栏品牌区宽度同步 380，会话列从 380 起排。

终端抽屉（分界线 + 输入法）的实测结果：

| 命令 | 结果 |
| --- | --- |
| `go test ./internal/ui/ -run 'TestTerminalDrawerDividerVisible\|TestTerminalGridTakesIME'` | ✅ 分隔线在明暗主题下都是 `RGB(50,52,58)`、与底板差 30 级；`Tester.TextCaret()` 返回 ok |
| `go test ./internal/ui/ -run 'TestTerminal\|TestSidePaneTerminal'` | ✅ 真实 shell 起停、按键序列、标签生命周期、拖高、组字上屏全通过 |
| `go test ./...` | ✅ 全包通过 |
| 组字快照 | `/tmp/cofellow_terminal_ime.png`（`nihao` 画在光标格） |

> IME 根因已用 mygo 源码 + 运行态证据确认：不是 mygo 缺陷，是本项目终端网格没声明 `TextCaret`。另外实测 `GTK_IM_MODULE` 未设置时 GTK3 在 Wayland 下用内置 `wayland` 模块（本机 fcitx5 可用），Composer 的中文输入因此一直是正常的。

终端抽屉（滚轮回看 + 上拉布局）的实测结果：

| 命令 | 结果 |
| --- | --- |
| `go test ./internal/terminal/ -run TestScrollbackKeepsScrolledLines` | ✅ 10 行屏打印 60 行后 `Scrollback()>=40`，`SnapshotAt(30)` 回看到更早行且光标隐藏 |
| `go test ./internal/ui/ -run TestTerminalWheelScrollsBack` | ✅ 滚轮上翻 `scroll>=4` + 出现「回到最新」，敲键归零且提示消失 |
| `go test ./internal/ui/ -run 'TestTerminalDrawerDragResize\|TestTerminalDockPushesComposer'` | ✅ 草稿态上拉：抽屉长高、`composerBottom` 不变、顶边不越过输入卡；会话态上拉：抽屉长高、顶边上移 |
| `go test ./...` / `go vet ./...` | ✅ 全绿（期间其他会话在改 settings/plugin，多次重跑后确认） |
| `CGO_ENABLED=0 go build ./cmd/app` | ✅ 26MB |

快照：`/tmp/cofellow_terminal_draft.png`（草稿态：输入卡居中不动 + 抽屉贴底）、`/tmp/cofellow_terminal_session.png`（会话态：抽屉把输入卡顶上去）。

消息内联编辑 / 按会话草稿 / 分支（P0-8）的实测结果（2026-11-18）：

| 命令 | 结果 |
| --- | --- |
| `go build ./...` / `go vet ./...` | ✅ |
| `go test ./internal/session/` | ✅ 含 `TestSessionStore_ForkSession`（前缀复制、深拷贝、`parentSessionId`、悬空 tool call/越界拒绝） |
| `go test ./internal/ui/ -run 'TestChatApp_Hydrate\|TestChatApp_PerSessionComposerDrafts\|TestChatApp_Retry\|TestChatApp_Branch\|TestChatApp_ActionBars\|TestChatApp_MessageActionTooltips\|TestChatApp_BackToBottom'` | ✅ 历史分组每轮一份操作栏、草稿隔离与重启恢复、Retry、分支、tooltip hover、Esc 取消、内联编辑保存重发 |
| `go test ./...` | ✅ 全包通过（`internal/ui` 约 10.3s，`test/e2e` 约 1.3s） |
| `CGO_ENABLED=1 go test -race ./internal/ui/ -run <新增用例>` | ✅ 新增用例 race-clean |
| `CGO_ENABLED=1 go test -race ./internal/ui/ ./internal/session/` | ⚠️ `internal/session` ✅；`internal/ui` 的 `TestTerminalDrawerIsResizable` 报既有 race（`internal/terminal/session.go:134` PTY 读协程 vs `terminal_view.go:84`），不是本步引入 |

快照：`/tmp/cofellow_message_actions.png`（一个用户回合 = 一份 TurnHeader + 一份复制/重试/分支操作栏，工具结果只进工具卡）、`/tmp/cofellow_message_edit.png`（气泡原地变编辑框 + 「保存并重新生成/取消」）。

快照路径与内容（P0-4 后）：

- `/tmp/cofellow_chat_snapshot.png` — 标题栏 + 264px 侧栏 + 48px Header + 计划卡 + user 气泡（右对齐、居中列）+ 推理摘要行 + 工具摘要行 + 展开的 diff 详情（铺满）+ Lobe Markdown 正文 + 提问卡 + 输入行
- `/tmp/cofellow_artifacts_snapshot.png`、`/tmp/cofellow_automations_snapshot.png`

> 注：`gofmt -l .` 会列出仓库里**既有的**未格式化文件（`internal/agent/runtime.go` 等 10 个），不是本次改动引入的，未擅自格式化。

## 4. 开发过程中踩到的坑（按发现顺序）

### 坑 1｜无头测试靠 Label 定位，改文案即炸

- **现象**：重写侧栏后 `TestChatApp_NewTaskAndSessionPersistence` 报 `ui: no element shows "+ New Task"`。
- **原因**：`ui.NewTester.Click(name)` 用元素 `Label` 查找，原 `ui.PrimaryButton(c, "+ New Task")` 的文案就是 Label；我换成 `layout.Block` + `display.Text("New task")` 后标签消失。
- **修复**：给 `layout.Block` 显式 `.Label("+ New Task")`（同时服务辅助技术），视觉文案仍是 "New task"。
- **教训**：**任何被测试点击的控件都必须显式设 `Label`，不要依赖子文本自动推导**。后续加控件（发送/停止/展开）同样处理。

### 坑 2｜`tk.BgSolid` 在暗色下是白色实底

- **现象**：第一版快照里选中的会话行是一整块**纯白**，非常刺眼。
- **原因**：Lobe 的 `BgSolid` 是「反色浮层」专用（light `RGB(0,0,0)` / dark `RGBA(255,255,255,.95)`），不是列表选中态。
- **修复**：改用 `display.List`，它内部用 `FillSecondary` 作选中、`FillTertiary` 作 hover，语义正确。
- **教训**：**Lobe 的 `Bg*` 是容器层级，`Fill*` 才是叠加填充**。手写 hover/选中一律用 `FillSecondary/FillTertiary/FillQuaternary`；`BgSolid` 只用于 tooltip、反色按钮这类需要盖住底层的地方。
- 顺带发现：`BgLayout` 在 Lobe 暗色是**纯黑** `RGB(0,0,0)`、`BgContainer` 是 `#0d0d0d`；若觉得过于纯黑，用 `theme.NewConfig` 覆盖，不要改组件内部取值。

### 坑 3｜Lobe token 名与直觉不一致（编译期暴露）

- `display.Secondary` 不存在 → 是 `display.TextSecondary`（`TextType` 枚举）。
- `display.Markdown` 不存在 → Markdown 在 `pkg/markdown`，不在 `display`。
- 建议：用 IDE 补全或先看 `pkg/<x>/*.go` 的 `type ...Props` 再写，不要按 React 版 API 猜。

### 坑 4｜lobe-mygo 无版本 tag

- `go get github.com/lobehub/lobe-mygo@latest` 拿不到稳定版；必须用 commit：
  ```bash
  go get github.com/lobehub/lobe-mygo@d88b4ad7f238950ed04a3be6a82501540330dbd6
  ```
- `go.mod` 里会写成 `v0.0.0-20261116124832-d88b4ad7f238`，属正常 pseudo-version。
- ai-logo 有 tag，用 `@v1.22.0` 即可（下载耗时较长，约 2 分钟，29MB）。

### 坑 5｜Shell 里删了变量但别处还在用

- 把 `sidebarBody` 里的 `tk := theme.TokensOf(c)` 当成未使用删掉后，底部状态行仍在用 `tk.BorderSecondary` → `undefined: tk`。
- **教训**：删局部变量前先 grep 整个函数体；改完必须 `go build`，不要靠肉眼。

### 坑 6｜`ApplyTheme` 必须每帧调用

- Lobe 的 `theme.Apply(c)` 是「把当前 frame 切到对应明暗 token 的 `ui.Theme`」，不是一次性初始化。
- 必须放在 `View` 函数**第一行**（`ChatApp.View` 已如此）。放在 `main` 或懒加载一次会导致组件取到默认主题。

### 坑 7｜`c.Vibrancy()` 决定根是否涂背景

- 开启 `Vibrancy: VibrancySidebar` 后，根容器若自己 `Background(tk.BgLayout)` 会**盖掉**毛玻璃。
- 现行写法：`if !c.Vibrancy() { root.Background(tk.BgLayout) }`。
- macOS 上窗口左下角会出现材质透视；Windows 11 22H2+ 同样支持，其他平台自动退化为纯色。

### 坑 8｜侧栏宽度：收起靠 `sidebar()` 早返回

- `sidebar()` 判 `!app.SidebarOpen || app.SidebarWidth <= 0` 后直接 return，`Row` 里只剩会话列。
- 会话列 `Grow(1)` 自动撑满，即是「收起后完全隐藏」，无需再渲染占位 View。
- 若要还原原版「收起后保留 4px/6px 拖拽留白」，得在 `sidebar()` 返回前渲染一个 `ui.Box(c).Width(4)`（当前未做，见 §7 欠账）。
- 注意：拖拽改宽还没接，`SidebarWidth` 目前只被读、不被写。

### 坑 9｜mygo 布局里 `MaxWidth` 不能撑开，`Grow` 在 Column 里是纵向的（P0-4 最大坑）

这是 P0-4 花了最多轮次的问题，快照连续四版都不对，务必记住：

| 想做的事 | 无效写法 | 正确写法 |
| --- | --- | --- |
| 让子块横向铺满父列 | `MaxWidth(n)`（只能封顶，内容仍按自身收缩） | 父 `Column.AlignItems(ui.Stretch)` |
| 固定消息列宽度 | 只用 `MaxWidth(contentWidth)` | `Column.Width(contentWidth)`（在 `Row` 里必须给确定宽度） |
| 让块纵向铺满 | `Grow(1).Basis(0)` 放在 Column 里会把高度压成 0 | 用 `AlignItems(Stretch)` 或显式 `Height` |
| `ScrollBoth` 内部铺满 | 直接挂子元素（coreBox 按内容布局） | 避免给它 `FillWidth` 后仍期望子元素拉伸；diff 这类改为不套 Scroll，靠父级裁切 |

另外：`Scroll` / `ScrollBoth` 都是 `coreBox`，子元素按内容宽度布局；`ScrollHorizontal` 是 `coreRow`。要整行背景色铺满（diff 的 `+/-` 行），必须让 `DiffView` 外层 `AlignSelf(ui.Stretch)` 且不套 Scroll。

### 坑 10｜改渲染结构会连带打断既有测试

工具卡从「显式 Expand 按钮」改成「整行可点」后，`TestChatApp_ToolCardExpandCollapse` / `TestChatApp_DiffRenderingAndExpand` 立刻失败（找不到 `Expand` 标签）。
处理方式：摘要行 `.Label("Expand"/"Collapse")` 动态标签——既保留辅助技术动作名，又维持测试契约。**不要为了让测试过而保留冗余按钮**，也不要改测试去适配退化实现。

### 坑 11｜`ToolState` 已够用，不要扩展枚举

`internal/core/types/types.go:84-93` 已有 `pending / running / completed / error` 四态，对应原版五态（denied/stopped 可后续映射）。扩展枚举会波及 runtime 与持久化，P0-4 只在 UI 侧做 `toolStatePresentation` 映射。

### 坑 12｜Lobe 组件要先 `go mod tidy` 才拿到间接依赖

只 import `pkg/markdown` 时一切正常；一旦 import `pkg/code`，`rsc.io/qr` 等间接依赖缺 `go.sum` 条目，编译报 `missing go.sum entry`。解决：

```bash
GOFLAGS=-mod=mod go get github.com/lobehub/lobe-mygo/pkg/code
GOFLAGS=-mod=mod go mod tidy
```

### 坑 13｜用户气泡未定宽会在外层 Row 中居中坍缩

- **现象**：User 消息（如「你好」）未靠右对齐，而是居中显示在屏幕正中央。
- **原因**：外层 `List` item 使用 `Row[ Spacer | renderMessage | Spacer ]` 居中消息列。Assistant 消息指定了 `Column.Width(contentWidth)`，因此占据完整列宽；而 User 消息的外层 `Row` 未定宽，按文本内容收缩（仅约几十像素宽），被外层两个 `Spacer` 当作短内容直接居中摆放。
- **修复**：给 User 消息的外层 `Row` 显式设置 `Width(contentWidth)`，内层的 `Spacer(c)` 即可将气泡推至整列的最右侧边缘对齐。

### 坑 14｜草稿态与会话态输入框宽度硬编码差异导致跳变

- **现象**：空会话草稿态输入框为 672px，发送第一条消息后输入框突然跳宽到 820px+。
- **原因**：草稿态硬编码了 `cardWidth = 672`，与非空会话时的 `contentWidth` 不一致。
- **修复**：统一使用 `contentWidth`，草稿态与会话态输入框保持同轴等宽，彻底消除新建/开始会话时的宽度跳变抖动。

### 坑 15｜回到底部悬浮小圆钮居中必须依托全宽 Spacer 轴线
- **现象**：悬浮圆钮 `[v]` 偏向输入框左侧，未居中。
- **原因**：外层 Column 里直接渲染 `ui.Row(c).Width(contentWidth).Justify(ui.Center)`，由于该 Row 本身在全宽父容器中靠左摆放，导致内部居中也相对于整个视口偏左。
- **修复**：改用 `ui.Row(c).FillWidth().Children(func() { ui.Spacer(c); btn; ui.Spacer(c) })`，与底部的 `renderComposer` 居中逻辑完全同轴，实现像素级正中悬浮。

### 坑 16｜一轮对话中连续多条 Assistant 消息状态与操作栏泛滥
- **现象**：在包含中间步骤/工具调用/最终答复的多条连续 Assistant 消息中，每条消息上方都画了 `✓ 已完成本轮工作`，尾部都画了 `[复制] [重新生成]`，极为杂乱。
- **原因（两层）**：① 实时轮次里连续的 assistant 行被逐行当作独立轮次；② 更关键的是**加载历史会话**时把持久化的 `user → assistant(toolCalls) → tool → assistant(text)` 逐条扁平成 UI 行，`role=tool` 还走 assistant 分支，所以每个模型步骤都触发一次 TurnHeader/操作栏，工具结果也被当成正文。
- **修复**：实时渲染保留 `isFirstAssistant/isLastAssistant` 门控；加载历史统一走 `hydrateMessagesLocked`（`message_actions.go`）：跳过 system、把每个 user 之后连续的 assistant/tool 聚合成一个 `ChatMessageItem`、tool 结果回填到 `ToolDisplayItem.Output`。每轮因此只有一份 TurnHeader 与一份操作栏。

### 坑 17｜用户消息气泡缺少「编辑」操作
- **现象（旧实现）**：用户气泡的编辑按钮只把文本塞回底部 `app.Input`，下一次发送会追加一条新消息，原消息仍在，而且 Composer 草稿会跨会话串用。
- **修复（P0-8）**：改为**气泡原地内联编辑**——点击后 `m.Editing=true`、`TextArea` 自动聚焦；Enter/Cmd+Enter 或「保存并重新生成」会把该消息替换为新文本、截断其后历史并重跑本轮；Esc/「取消」恢复原文。仅最后一条用户消息可编辑，流式中禁用。

### 坑 18｜Lobe-MyGo 的 display.Tag 签名与属性定义
- **现象**：跨包调用 `display.Tag(c, display.TagProps{Text: "...", Type: ...})` 报编译错误。
- **原因**：在 Lobe-MyGo 中，`display.Tag` 的签名是 3 参数：`display.Tag(c *ui.Context, text string, props display.TagProps)`，颜色枚举为 `display.TagColor`（如 `display.TagSuccess`、`display.TagGray`），没有 `Text` 和 `Type` 字段。
- **修复**：调用必须严格遵循 `display.Tag(c, "v"+ver, display.TagProps{Size: theme.Small, Color: display.TagGray})`。

### 坑 19｜`Absolute` 的 `Right(0)` 相对 **padding box**，不是边框外沿

- **现象**：侧栏 264px 时把手 `Find` 出来的 `X=259`，期望的 260 差 1px。
- **原因**：侧栏列有 `BorderWidth(0,1,0,0)` 的 1px 右边框，mygo 的 `Absolute` 文档写明「相对父级 padding box，在边框内侧」，所以 `Right(0)` 少掉边框那 1px。
- **修复**：测试用 `sidebarHandleX(width) = width - 4 - 1` 表达这个约束，而不是硬编码 260；视觉上指示线落在 260..262，正好贴住 263 的分割线，不需要额外补偿。

### 坑 20｜自绘拖拽不需要 `HandleInput`

- **现象**：一度以为要给 `ui.Box` 挂 `HandleInput` 才能收到指针。
- **原因**：`rt.handler` 只挑带 `input` 的元素，但 `rt.pressed` 取的是命中链上第一个 **interactive** 元素（`flagDraggable`/`flagFocusable`/`flagClickable` 都算），`state.drag` 照常累计位移。
- **结论**：build 里直接调 `Dragged()` / `Hovered()` / `DoubleClicked()` / `Shortcut()` 即可，mygo 自己的 `ui.Split` 也是这样做的（`ui/split.go:200-260`），不需要 `HandleInput`。
- 因此 `ui.Split` 虽然现成，但它的 `minPane` 固定为 `theme.Space(10)`、无法表达「最小 264」，且会额外占 1px 分割线并和侧栏自带右边框叠成双线；侧栏因此改为自绘把手。

### 坑 21｜终端网格不调 `TextCaret`，输入法永远不介入（用户报障「打不出中文」）

- **现象**：在终端抽屉里用拼音输入法打不进中文，拼音字母被原样写进 PTY。
- **原因**：mygo 的 IME 是「按元素」开启的。`updateTextInput`（`ui/input.go:1518-1545`）只有在聚焦元素 **有 textClient**（`TextInput`/`TextArea`）**或** `takesText`（`TextCaret(r)` 调过）时才把 `TextInputState{Active:true}` 交给平台；`internal/linux/surface.go` 只在 `s.textInput` 为真时走 `gtk_im_context_filter_keypress`，并把组字回投为 `InputCompose`。终端网格只调了 `HandleInput`，所以 IME 全程没参与。
- **修复**：每帧 `grid.TextCaret(ui.Rect{X: paddingX+col*adv, Y: paddingY+row*cellH, W: adv, H: cellH})`（相对元素边框盒）；`InputCompose` 存进 `TerminalTab.preedit` 并画在光标格（带下划线、底色取终端默认底色），`InputText` 才清空预编辑并写 PTY。
- **教训**：自绘的「文本型」控件（终端、Canvas 式编辑器）必须显式声明 `TextCaret`，否则在这套框架里等同于 `InputMethod(false)`。

### 坑 22｜深色固定底板上的分隔线不能直接用 `tk.BorderSecondary`

- **现象**：聊天区与终端抽屉之间看不出分界。
- **原因**：抽屉底板固定在 `#14161b`（终端在明暗主题下都保持深色），而 `tk.BorderSecondary` 暗色是 `#1a1a1a`，两者只差 6 级；原版 ZCode 这条线是 `#323232` 对 `#1c1c1c`（差 22 级）。
- **修复**：新增包级常量 `terminalDividerColor = ui.RGB(50,52,58)`，明暗主题都用它；测试 `TestTerminalDrawerDividerVisible` 直接采样像素断言「找到这条固定色行且与底板差 ≥20 级」（注意顶边可能落在半像素上被抗锯齿摊到两行，只能按固定色匹配，不能取最亮行——亮色主题上面那行是纯白）。
- **教训**：**底色不跟随主题的容器（终端、代码块、视频封面），分隔线/边框也不能跟随主题 token**，否则总有一套配色下糊掉。

### 坑 23｜4px 分隔条用 `Dragged()` 拿不到位移，`HandleInput` 可以

- **现象**：抽屉顶边自绘的 4px 拖拽条，`Dragged()` 一直返回 `(0,0,true)`——按下状态有，位移恒为 0，抽屉怎么拖都不动（Absolute 覆盖层与普通列两种挂载都一样）。同一套写法在侧栏把手上正常。
- **修法**：改用 `bar.HandleInput(...)` 自己处理 `InputPointerDown/Move/Up`，按下位置存 `ChatApp.terminalPressY`（闭包每帧重建，不能放局部变量），move 时 `delta = 上次Y - 当前Y`。
- **教训**：自绘交互件优先用 `HandleInput` 显式处理 pointer 三件套；`Dragged()` 出问题别硬调。

### 坑 24｜草稿态「上拉顶动输入框」的根因是抽屉参与了布局

- **现象**：没有消息时（输入卡垂直居中），拖动终端抽屉会把输入卡一起顶上去；原版 ZCode 草稿态是输入框不动、抽屉最多拉到输入卡下沿。
- **原因**：抽屉和聊天内容在同一个 `Column` 里当兄弟（`ui.SplitVertical` 或 `[内容][抽屉]`），抽屉长高就压缩内容高度，而草稿内容块是 `Justify(Center)` → 整块跟着上移。
- **修法**：草稿态把抽屉改成 `Absolute().Bottom(0)` 覆盖层（不参与布局），高度由 `terminalDrawerCap` 封顶到「输入卡下沿 - 12px」；会话态保持占位式，继续把输入框顶上去。
- **注意**：cap 依赖 `composerBottom`（`composerCard` 用 `LayoutBounds()` 记录），而它是**上一帧**的盒子，切换草稿/会话后会滞后一帧，所以只能用来限上限，不能用来定位。

### 坑 25｜vt10x 没有滚动缓冲，回看要自己攒历史

- **现象**：滚轮没有任何反应——`vt10x` 只维护当前屏幕，没有 scrollback，也不暴露滚动事件。
- **失败的尝试**：靠「帧间快照比对整屏偏移」来检测滚动。UI 每帧才取一次快照，而 `for i in $(seq 1 60)` 这种突发输出会一次滚掉十几行，超过一屏就无法回推，历史永远是 0。
- **修法**：在 PTY 读协程里**按 `\n` 切块**喂解析器；写这一块之前若光标已在末行，先取屏幕顶行，写完顶行变了就把它收进 `history`。检测成本是「每行一次 O(cols) 拷贝」，与输出量线性相关，不依赖刷新频率。全屏程序（`ModeAltScreen`）直接不记。

### 坑 26｜历史消息没有稳定 ID，编辑/分支只能靠 `SourceIndex`，首轮 system 插入会整体错位

- **现象**：编辑或分支时拿 UI 下标去截断 `CurrentSession.Messages`，第一轮之后定位偏移一位。
- **原因**：`ModelMessage` 没有消息 ID；`ExecuteTurn` 在首轮会把 system prompt **插到 history[0]**，于是此前所有消息的绝对下标 +1。另外执行中切换会话时，旧实现从 `app.CurrentSession` 读历史，可能把旧轮结果写进新会话。
- **修复**：`ChatMessageItem.SourceIndex` 统一指向 `CurrentSession.Messages`；`SubmitPrompt` 捕获 `sessionAtStart/history/uiTurnMessages` 快照，首轮 system 插入后平移快照内所有 `SourceIndex`，并把本轮 assistant 设为 `len(newHistory)-1`。分支/编辑/重试在动作前校验 `SourceIndex` 的 role，失配就拒绝而不是猜。

### 坑 27｜无头测试里 `Tester.Click` 自带 settle 帧，和后台轮次协程并发读写

- **现象**：`CGO_ENABLED=1 go test -race` 下，点击 Retry/保存按钮后立刻 `Frame()` 会报 race（`View` 读 `assistMsg.Text` vs 协程写同字段）。
- **原因**：无头测试的 `Dispatcher` 是直接执行（生产由 `win.Update` 串行化）；`Tester.Click` 内部在点击后立即 settle 一帧，恰好与 TurnLoop 协程的 UI 回填重叠。
- **修法**：race 用例里把「按钮可定位性」和「动作语义」分开——先用 `tt.Find` 断言按钮存在，再直接调用 `app.retryLastTurn()` / `app.commitMessageEdit()`，`waitForTurnIdle` 等到 `!IsStreaming && activeAssistMsg == nil` 后再 `Frame()`。不要为了过 race 而改生产 Dispatcher。


## 5. 已确认的 library 事实（供后续会话直接用）

| 事实 | 依据 |
| --- | --- |
| `lobe-mygo` 与 mygo v0.9.2 编译兼容 | 本步 `go build ./...` 通过 |
| `theme.Apply(c)` = 应用明暗 token；`theme.TokensOf(c)` = 取当前 token | `pkg/theme/apply.go:33-70` |
| `theme.NewConfig(light, dark)` 可用自己的色板替换 Lobe 默认 | `pkg/theme/apply.go:28-46`（本步未用，视觉决策为 Lobe 默认） |
| `layout.DraggablePanel` 只接受 DIP，不支持百分比 | `pkg/layout/panel.go:20-49` |
| `layout.DraggableSideNav` 默认 280px、收起为 64px rail | `pkg/layout/draggablesidenav.go:57-60`（决策：不采用） |
| `display.List` **不虚拟化**，行数多要改用 `ui.List` | `pkg/display/list.go`；MyGo 的 `ui.List` 是虚拟列表（`list_builder.go:46`） |
| `nav.Tabs` 只有 index 选中，无关闭/新增/收缩 | `pkg/nav/tabs.go:28-50`（Side Pane tab 条必须自绘） |
| `overlay.DropdownMenu` 无 radio/子菜单（上游 TODO P1） | `lobe-mygo/TODO.md:65-73` |
| `markdown.Markdown{Animated: true}` 支持流式逐字动画 | `pkg/markdown/markdown.go:43-73`（P0-4 主力） |
| `code.Highlighter` / `Snippet` 可直接做工具卡输出 | `pkg/code/highlighter.go`、`snippet.go` |
| `feedback.Modal/Drawer/Toast/FloatingPanel/FloatingSheet` 齐全 | `pkg/feedback/*` |
| `code.CodeDiff`、`CodeEditor`、`EditorSlashMenu`、`chat` 子包**未实现** | `lobe-mygo/TODO.md:309-320` |
| `layout.DraggablePanel` 的 Top/Bottom 在 TODO 标 P2 未完成 | `lobe-mygo/TODO.md:285`（终端面板需实测） |
| ai-logo 提供 `Parse(id, variant) (*ui.SVG, error)`，variant = Mono/Color/Text/Brand… | `ai-logo/mygo/icons.go:30-45,144-166` |
| `ui.Split` / `SplitVertical` / `SplitPercent` 均存在，`SplitReset(v)` 提供双击复位 | `ui/split.go:5-70`；但 `minPane = theme.Space(10)`，无法表达「最小 264」 |
| 普通 `ui.Box` 调 `Dragged()/Hovered()/DoubleClicked()` 即受指针拖拽与悬停重建，无需 `HandleInput` | `ui/input.go:531-625`（`interactive` 与 `rt.pressed`）、`ui/split.go:200-260`（实战） |
| `Element.Absolute()` 相对父级 **padding box** 定位（边框内），且盖在兄弟之上 | `ui/api_gen.go:3410-3420` |
| `Element.Shortcut(mods, key)` 可在 build 中直接调用；只在元素获得焦点时命中 | `ui/input.go:1385-1395`、`ui/split.go:186-200` |
| `Dragged()` 返回的是**上一帧到这一帧**的位移，越界需要自己记账（否则回拖会立刻跳） | `ui/input.go:1922-1940`、`ui/split.go:222-245` |
| IME 按元素开启：`TextCaret(rect)` 让 GTK `IMContext` 接管按键，组字以 `InputCompose` 投递到 `HandleInput`；不调用等同 `InputMethod(false)` | `ui/handler.go:179-200`、`ui/input.go:1518-1545`、`internal/linux/surface.go:1040-1070,1392-1435` |
| Linux 下 GTK3 的 IM 模块：`GTK_IM_MODULE` 未设置时 Wayland 走内置 `wayland` 模块、X11 走 `xim`；设 `GTK_IM_MODULE=fcitx` 则走 `im-fcitx5.so`（本机实测三种环境分别得到 `wayland` / `xim` / `fcitx`） | 用 PyGObject 建 `Gtk.IMMulticontext` 后 `get_context_id()` 实测，2026-11-18 |
| `Tester.TextCaret()` 能直接断言「IME 是否接到元素上」，`Tester.Compose(text, caret)` 可模拟组字 | `ui/headless.go:1099-1110,1085-1090` |

## 6. 下一步建议（按依赖顺序）

| 顺序 | 任务 | 参照 | 关键点 |
| --- | --- | --- | --- |
| 1 | **侧栏宽度持久化** | `01-app-shell.md` §6.1 | 原版写 `localStorage["zcode:workspace-shell:sidebar-width-px"]`；Go 侧建议在 `AppConfig` 加 `ui.sidebarWidth`，拖拽结束（`DragEnded`）时原子写入 |
| 2 | **P0-2b 侧栏收起留白** | `01-app-shell.md` §3 | 收起后保留 4px 留白（Windows 6px），可从留白拖出侧栏；注意同步 `conversationWidth` 与终端列数换算 |
| 3 | **P0-8 通用弹窗** | `07` | 确认框、命令面板、媒体预览；设置页已用 `ui.DialogBase` 自绘，不再叠加 `ui.Modal` 默认面板 |

## 7. 待办 / 已知欠账

- [x] P0-5 原生输入卡片（Composer）：多行自适应、Enter/Shift+Enter、模式切换浮窗、容量圆环与模型胶囊（已完成）
- [x] 消息列同轴对齐与用户气泡靠右贴齐（已完成）
- [x] 草稿态空状态居中欢迎区（问候语 + 输入卡；2x2 快捷提示词卡片已于 2026-11-19 下线，见 `ui-shell-spec.md` §15）
- [x] 回到底部悬浮圆钮（ConversationBackToBottomButton，已完成）
- [x] 助手消息轮次耗时状态横条（Turn Header）与消息纯图标操作栏（复制、重新生成、分支到新聊天、tooltip，已完成）
- [x] 用户消息气泡内联编辑（保存并重新生成本轮 / Esc 取消）与按会话 Composer 草稿持久化（P0-8，已完成）
- [x] 历史会话按轮次聚合（`hydrateMessagesLocked`），修复 tool 结果当正文、TurnHeader/操作栏重复（P0-8，已完成）
- [x] 侧栏拖拽改宽、双击复位 264（P0-2，已完成；越界记账 + 键盘 ←/→/Home/End）
- [x] 右侧面板拖拽改宽（4px 左缘把手、240..窗口−侧栏−360、双击复位 420）与草稿态示例提示词胶囊下线（2026-11-19，见 `ui-shell-spec.md` §15）
- [ ] 侧栏 / 右侧面板宽度持久化（原版写 localStorage；当前重启回落 264 / 420）
- [ ] 侧栏收起后保留 4px 拖拽留白（原版行为，当前完全消失）
- [x] 终端抽屉顶边分界线可见性 + 输入法（中文）接入（已完成，见 §4 坑 21/22）
- [x] 终端滚轮回看历史（`SnapshotAt` + 「回到最新」提示）与草稿态上拉不顶动输入框（已完成，见 §4 坑 23–25）
- [x] P0-6 Side Pane（右侧变更面板与抽屉，已完成）
- [x] P0-7 设置面板与模型配置闭环（已完成）
- [ ] 左侧 turn navigator、工具批量聚合、完整 TurnGroup 虚拟化（历史消息按轮次聚合已在 P0-8 完成）
- [ ] 只允许编辑最后一条用户消息；较早消息需先「分支到新聊天」再编辑。文件 rewind / 排队消息编辑仍未做。
- [ ] `components.Sidebar` / `ReasoningCard` / `ToolCard` 已无调用方（文件仍在），后续统一清理
- [ ] `ai-logo` 依赖已登记但未使用；接入时只嵌入实际 provider 子集
- [ ] 标题栏 Back/Forward 目前 `Disabled(true)` 占位，导航历史未接
- [ ] Windows/Linux 自绘窗控未做；当前依赖系统窗控（`TitleBarHidden`）
- [ ] 手机远控/Web 布局未接（P1）
