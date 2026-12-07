# 终端 TUI（Terminal UI）架构与分步实施规范 —— ⚠️ 已作废

> **本文已作废（2026-12-07）**，仅作设计溯源保留。请阅读
> [kernel/tui-and-distribution.md](../kernel/tui-and-distribution.md)。
>
> 作废原因（两条，任何一条都足以推翻本文）：
> 1. **选型错了**：本文指定 Bubbletea + Lipgloss + Bubbles，但三个最接近的
>    产品（PiG、原版 ZCode CLI、Claude Code）都是自研渲染器。Bubbletea 在
>    agent 场景有三处硬伤：滚轮与终端原生拖选互斥、看不见 scrollback、
>    全量 `View()` 与流式 token 冲突。详见新文档 §1。
> 2. **接口已过时**：本文用 `Seat.ExecuteTurn` + `types.SeqSink` 直接注入，
>    该方式已被 `service.Subscribe` 的事件流取代（见
>    [kernel-ui-decoupling-spec.md](../kernel/kernel-ui-decoupling-spec.md)）。
>
> 新方案改为：抄 PiG 的**内联差量渲染**（历史进终端原生 scrollback），
> 不引入任何 TUI 框架，只用 `golang.org/x/term` 之类底层库。

---

## 以下为原始设计（已作废，勿照此实施）

> 日期：2026-11-20 ｜ 状态：设计已定（待实施） ｜ 范围：`apps/zcode-go`
> 对应目标：构建类似 Claude Code / Codex CLI 的现代化生产级终端交互界面。
> 关联规范：[kernel-ui-decoupling-spec.md](../kernel/kernel-ui-decoupling-spec.md)（O4 Adapter 规范）、[p1-session-seat-steps.md](../kernel/p1-session-seat-steps.md)

---

## 0. 目标与定位

脱离纯文本行式命令行（`bufio.NewScanner` 刷屏），基于 Go 现代化终端生态 **Bubbletea（Elm 架构）+ Lipgloss（布局渲染）+ Bubbles（基础组件库）** 构建高保真、沉浸式的纯 Go 终端用户界面（Zero Cgo, 跨平台 Linux/macOS/Windows）。

### 核心体验对齐 Claude Code / Codex
1. **行内流式与沉浸视图结合**：支持消息历史平滑滚动，保留终端 scrollback，退出后输出内容依然保留；
2. **结构化工具卡片与思考折叠**：
   - 思考过程（Reasoning）紧凑折叠，带 `⠋ Thinking (1.2s)` 动画，按 `Tab` 键原地展开/收起；
   - 工具调用带外框、参数预览、执行耗时与状态指示（🟡 执行中 / 🟢 成功 / 🔴 失败），代码 diff 高亮着色；
3. **交互式权限与方案审批（彻底解决旧 CLI 死锁）**：
   - 遭遇高危工具（`bash`、`edit` 等）或方案确认时，弹出交互式选择框（`[y] 允许单次` / `[a] 本会话始终允许` / `[n] 拒绝`），支持方向键选择与快捷键直达；
4. **多行输入与 Slash 指令联想**：
   - 输入框支持多行编辑（`Alt+Enter` 换行，`Enter` 发送），上下键浏览历史输入；
   - 键入 `/` 弹出浮动补全菜单（`/skills`, `/model`, `/plan`, `/clear`, `/new` 等）；
5. **常驻状态底栏**：
   - 底部常驻显示：当前模型身份、工作区路径、Token 消耗、上下文容量占比、中断快捷键提示。

---

## 1. 架构定位：核心层的又一等价 Adapter

在内核与 UI 解耦架构中，`internal/tui` 与图形界面 `internal/ui` 处于完全对等的 **O4 Adapter** 地位：

```
                    ┌─────────────────────────┐
                    │      cmd/cli/main.go    │
                    └────────────┬────────────┘
                                 │
                     终端 TTY 检测 (isatty)
                   ┌─────────────┴─────────────┐
        是 (交互终端) │                           │ 否 (管道/批处理重定向)
                   ▼                           ▼
       ┌───────────────────────┐   ┌───────────────────────┐
       │     internal/tui      │   │   Stream Pipe Mode    │
       │ (Bubbletea TUI 模式)  │   │  (纯标准输出流式回显) │
       └───────────┬───────────┘   └───────────┬───────────┘
                   │                           │
                   └─────────────┬─────────────┘
                                 │
                                 ▼
                     ┌───────────────────────┐
                     │   Seat.ExecuteTurn    │  (核心层编排，会话/落盘/用量)
                     └───────────┬───────────┘
                                 │ 订阅 TurnEvent 流
                                 ▼
                     ┌───────────────────────┐
                     │  types.TurnEvent 流   │
                     │ • EventReasoning      │
                     │ • EventText           │
                     │ • EventToolStart/End  │
                     │ • PermissionAsked     │
                     └───────────────────────┘
```

- **数据唯一事实**：所有历史记录、工具执行结果、逐轮 Token 账单与上下文明细，全部由核心层 `Seat.ExecuteTurn` 持久化到 `~/.cofellow/sessions/`；
- **双端无缝互通**：在 TUI 终端中创建或完成的会话，打开桌面 GUI 端可完全无损还原；在桌面端跑一半的会话也可在终端继续进行。

---

## 2. 交互状态机与组件设计 (`internal/tui`)

### 2.1 状态机设计
TUI Model 维护以下离散交互状态：
- `StateIdle`：空闲等待输入，底部输入框处于激活态；
- `StateStreaming`：轮次正在执行，实时打字机渲染正文、动态 Spinner 驱动工具卡与思考动画；
- `StateAwaitingPermission`：工具权限询问，焦点切换到权限选择框；
- `StateAwaitingPlanApproval`：方案落地确认，展示授权 prompt 列表并等待用户审批；
- `StateSlashMenu`：输入以 `/` 开头时激活快捷指令联想。

### 2.2 视觉布局分解

```
┌────────────────────────────────────────────────────────────────────────┐
│ CoFellow CLI • ~/VSCode/ZCode • [feat/mygo-agent-core] • Session: a8f9 │  <- Header
├────────────────────────────────────────────────────────────────────────┤
│ ❯ 用户输入的 Prompt 内容                                               │  <- UserBubble
│                                                                        │
│ • Thinking (1.4s, 按 Tab 展开)                                         │  <- ReasoningCard
│                                                                        │
│ ┌─ ⚙️ [read] apps/zcode-go/main.go ──────────────────────────────────┐ │  <- ToolCard
│ │  42 lines read successfully                                        │ │
│ └───────────────────────────────────────────────────── 18ms • Done ──┘ │
│                                                                        │
│ 正在为您分析入口接线代码...                                            │  <- TextStream
│                                                                        │
│ ┌─ 🛡️ 权限询问: [bash] 申请执行命令 ─────────────────────────────────┐ │  <- PermissionPrompt
│ │  命令: go test ./internal/ui/                                       │ │  (交互状态时弹出)
│ │  ❯ [y] 允许本次 (Allow Once)                                        │ │
│ │    [a] 本会话始终允许 (Always Allow)                                │ │
│ │    [n] 拒绝 (Deny)                                                  │ │
│ └────────────────────────────────────────────────────────────────────┘ │
├────────────────────────────────────────────────────────────────────────┤
│ Claude 3.7 Sonnet • Context: 14.8k / 128k (11%) • [Ctrl+C] 停止轮次    │  <- StatusBar
│ >>> 输入任务或代码需求...                                              │  <- TextArea
└────────────────────────────────────────────────────────────────────────┘
```

---

## 3. 核心机制实现细节

### 3.1 事件桥接与线程安全
`TurnEvent` 来自后台执行协程，Bubbletea 要求所有状态更新必须通过 `tea.Msg` 送入主事件循环。
```go
sink := &types.SeqSink{
    SessionID: sessionID,
    OnEvent: func(ev types.TurnEvent) {
        program.Send(turnEventMsg(ev))
    },
}
ctx = types.WithTurnSink(ctx, sink)
```

### 3.2 交互式权限响应器 (`PermissionBroker`)
彻底替代旧 CLI 的“直接拒绝”逻辑：
```go
type TUIPermissionBroker struct {
    program *tea.Program
    respCh  map[string]chan permission.Decision
}
// 当 Check 遇到 Ask 时，触发 PermissionAskedEvent 并等待用户在 TUI 界面按键
func (b *TUIPermissionBroker) Ask(req permission.Request) permission.Decision {
    ch := make(chan permission.Decision, 1)
    b.program.Send(permissionAskMsg{Request: req, Reply: ch})
    return <-ch
}
```

### 3.3 中断与退出语义
- 当处于 `StateStreaming` 时，按 `Ctrl+C` 触发 `seat.Interrupt()`，保留已接收到的半轮正文并优雅终止当前轮次，**不退出终端**；
- 当处于 `StateIdle` 时，按 `Ctrl+C` 再次确认退出，或输入 `/exit` / `Ctrl+D` 优雅退出。

---

## 4. 分步实施里程碑（Milestones）

| 里程碑 | 目标 | 核心工作 |
| :--- | :--- | :--- |
| **M1: 基础骨架** | TUI 框架跑通 | 建立 `internal/tui`，引入 Bubbletea 循环，实现基础 Header、多行 TextArea 输入框与常驻 StatusBar。 |
| **M2: 流式呈现** | 文本与思考流 | 接入 `TurnEvent` 桥接，实现流式打字机追加渲染、自动滚动跟底与思考过程（Reasoning）折叠组件。 |
| **M3: 工具卡片** | 结构化工具执行卡 | 渲染 `EventToolStart/End`，支持边框卡片、Spinner 旋转动画、执行耗时与代码 Diff 高亮染色。 |
| **M4: 交互审批** | 解决权限卡死痛点 | 实现 `TUIPermissionBroker` 与 `PlanApprovalPrompt`，支持键盘选择放行/拒绝危险工具与计划方案。 |
| **M5: 命令与历史** | 完善周边交互 | 输入 `/` 弹出补全浮窗；`↑`/`↓` 历史翻页；`cmd/cli/main.go` 增加 `isatty` 判定，无缝集成。 |
