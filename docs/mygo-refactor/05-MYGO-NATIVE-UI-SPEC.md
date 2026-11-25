# 05 - 基于 MyGo 原生自绘 UI（package ui）的客户端规格

## 1. 为什么采用 MyGo 原生自绘 UI 替代 Webview？

MyGo 原生 UI（`package ui`）并非简单的 Webview 外壳，而是用纯 Go 编写、通过 GPU 原生着色器（macOS Metal、Windows Direct3D 11、Linux OpenGL）直接光栅化的**高性能即时/保留混合模式自绘 UI 系统**。

| 评估项 | 传统 Electron / Webview | MyGo 原生 UI (`package ui`) |
|---|---|---|
| **常驻内存** | 500MB ~ 1.5GB | **30MB ~ 60MB**（下降 90%+） |
| **冷启动时间** | 2 ~ 5 秒 | **< 30 毫秒**（瞬间打开） |
| **可执行文件** | 150MB+ (含 Chromium) | **15MB ~ 25MB**（单个静态可执行文件） |
| **构建依赖** | 复杂 Node/C++ 编译链 | **`CGO_ENABLED=0 go build` 纯 Go 编译** |
| **流式 Markdown** | 需手写 AST 修复防闪烁 | **内置 `ui/markdown` 流式投机闭合与平滑淡入** |
| **代码 Diff** | 需接入 Monaco Editor | **内置 `ui/editor` Zed 架构的高性能 DiffView** |

---

## 2. 界面布局与交互系统设计

```text
+-----------------------------------------------------------------------------------+
| [Window TitleBar: 自定义沉浸式标题栏]                                              |
|  ZCode Go ── [Workspace: /home/user/project] ── [Model: Claude 3.7 / R1] ── 4.2k Tk|
+-----------------------------------------------------------------------------------+
|                                                                                   |
|  +-----------------------------------------------------------------------------+  |
|  | 会话历史流水线 (ui.List 虚拟化长列表，FollowEnd 自动平滑滚动)                |  |
|  |                                                                             |  |
|  | [User Message Bubble]                                                      |  |
|  | "请帮我重构一下 memory/dream.ts，优化文件锁的争抢逻辑"                       |  |
|  |                                                                             |  |
|  | [Assistant Turn Box]                                                        |  |
|  | ┌─ 思考折叠区 (Reasoning Block) ──────────────────────────────────────────┐  |  |
|  | │ > 已思考 4 秒: 正在定位 dreamLockPath 并分析 flock 与原子写入语义...    │  |  |
|  | └─────────────────────────────────────────────────────────────────────────┘  |  |
|  |                                                                             |  |
|  | ┌─ 工具调用卡片 (Tool Badge) ─────────────────────────────────────────────┐  |  |
|  | │ ⚙ Read: apps/zcode-cli/.../dream.ts (24ms) [✓ 成功]                     │  |  |
|  | └─────────────────────────────────────────────────────────────────────────┘  |  |
|  |                                                                             |  |
|  | ┌─ 流式 Markdown 呈现 (markdown.Stream / markdown.View) ──────────────────┐  |  |
|  | │ 我已分析了现有的文件锁实现，建议使用以下原子操作替代轮询...             │  |  |
|  | └─────────────────────────────────────────────────────────────────────────┘  |  |
|  |                                                                             |  |
|  | ┌─ 代码审查 Diff 组件 (ui/editor DiffView) ────────────────────────────────┐  |  |
|  | │ - lockPath = join(root, ".lock")                                        │  |  |
|  | │ + lockPath = filepath.Join(root, ".consolidate-lock")                    │  |  |
|  | └─────────────────────────────────────────────────────────────────────────┘  |  |
|  +-----------------------------------------------------------------------------+  |
|                                                                                   |
+-----------------------------------------------------------------------------------+
| [底部输入区 Composer (ui.Row)]                                                    |
|  [输入框: ui.TextInput (支持多行回车，Ctrl+Enter 发送)]               [停止 / 发送] |
+-----------------------------------------------------------------------------------+
```

---

## 3. 核心视图实现机制（Go 代码蓝图）

### 3.1 顶层 App 状态与视图挂载
```go
package ui

import (
	"strings"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

type MessageItem struct {
	ID        int
	Role      string // "user" | "assistant"
	Reasoning string // 思考流内容
	Text      string // Markdown 回复正文
	Done      bool   // 是否已结束流式输出
	Tools     []ToolCallView
}

type AgentWindow struct {
	win      *mygo.Window
	messages []*MessageItem
	input    string
	list     ui.ListState
	mdOpt    markdown.Options
}

func (app *AgentWindow) View(c *ui.Context) {
	t := c.Theme()
	app.list.Key = func(i int) any { return app.messages[i].ID }
	app.list.FollowEnd = true
	app.list.FollowAnimation = &ui.Smooth // 随着打字机输出平滑上滑

	ui.Column(c).Fill().Children(func() {
		// 1. 顶层状态指示栏
		ui.Row(c).Padding(8, 16).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
			ui.Text(c, "ZCode Agent (Pure Go Native)").Bold()
			ui.Spacer(c)
			ui.Text(c, "Memory System: Ready").TextColor(t.TextMuted)
		})

		// 2. 虚拟化消息流
		ui.List(c, &app.list, len(app.messages), func(i int) {
			app.renderMessage(c, app.messages[i])
		}).Grow(1).Padding(16, 20).Gap(16)

		// 3. 底部输入框
		ui.Row(c).Padding(12, 16).BorderWidth(1, 0, 0, 0).BorderColor(t.Border).Children(func() {
			in := ui.TextInput(c, &app.input).Placeholder("Ask ZCode anything...").Grow(1).AutoFocus()
			isStreaming := len(app.messages) > 0 && !app.messages[len(app.messages)-1].Done

			if isStreaming {
				if ui.Button(c, "Stop").Clicked() {
					app.stopCurrentTurn()
				}
			} else {
				canSend := strings.TrimSpace(app.input) != ""
				if (in.Submitted() || ui.PrimaryButton(c, "Send").Disabled(!canSend).Clicked()) && canSend {
					app.submitPrompt(strings.TrimSpace(app.input))
					app.input = ""
				}
			}
		})
	})
}
```

### 3.2 平滑流式渲染与工具调用呈现
```go
func (app *AgentWindow) renderMessage(c *ui.Context, m *MessageItem) {
	t := c.Theme()
	if m.Role == "user" {
		ui.Row(c).Children(func() {
			ui.Spacer(c)
			ui.Text(c, m.Text).Selectable().Padding(10, 14).Radius(8).Background(t.Surface).MaxWidth(600)
		})
		return
	}

	ui.Column(c).MaxWidth(850).Gap(8).Children(func() {
		// 渲染思考流 (折叠样式)
		if m.Reasoning != "" {
			ui.Row(c).Padding(6, 10).Radius(4).Background(t.Surface).Children(func() {
				ui.Text(c, "Thinking: "+m.Reasoning).TextColor(t.TextMuted)
			})
		}

		// 渲染工具卡片
		for _, tool := range m.Tools {
			ui.Row(c).Padding(6, 10).Radius(4).Border(1, t.Border).Children(func() {
				ui.Text(c, "⚙ "+tool.Name).Bold()
				ui.Text(c, " - "+tool.Status).TextColor(t.TextMuted)
			})
		}

		// Markdown 流式渲染核心：未完成用 Stream，已完成用 View
		if m.Done {
			markdown.View(c, m.Text, &app.mdOpt)
		} else {
			markdown.Stream(c, m.Text, &app.mdOpt)
		}
	})
}
```

### 3.3 跨 Goroutine 安全推送（UI 线程与后台解耦）
```go
// 后台 Agent Loop 向 UI 发送数据时，调用 win.Update()
func (app *AgentWindow) OnStreamToken(msgID int, token string) {
	app.win.Update(func() {
		if msg := app.findMessage(msgID); msg != nil {
			msg.Text += token
		}
	})
}

func (app *AgentWindow) OnTurnComplete(msgID int) {
	app.win.Update(func() {
		if msg := app.findMessage(msgID); msg != nil {
			msg.Done = true
		}
	})
}
```
- **机制安全**：所有实际修改内存与触发重绘的操作均闭包调度在主事件循环中，彻底避免数据竞争和画面撕裂。
