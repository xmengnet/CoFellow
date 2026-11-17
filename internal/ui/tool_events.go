package ui

import "zcode-go/internal/core/types"

// 本文件承载「工具执行过程可见」能力。
//
// 改造前：工具卡只在整轮结束、从历史里回填时一次性出现，且全部标记为 completed。
// 一个多步 Agent 轮次里，用户全程只能看到 "Thinking..."，无法判断 Agent 到底在做什么。
//
// 改造后：TurnLoop 在每个工具真正执行前后各回调一次（loop.ToolEvent），这里把状态
// 增量写进当前 assistant 消息的 Tools 列表，工具卡会原地经历
// Running → Success / Failed，不需要等整轮结束。
//
// 线程模型：回调来自 Agent 执行协程，所有写入都必须切回 UI 线程（Dispatcher）。

// AppendToolStart 工具开始执行：建立或复用一张 Running 态工具卡。
func (app *ChatApp) AppendToolStart(callID, name, input string) {
	app.dispatchUI(func() {
		app.mu.Lock()
		defer app.mu.Unlock()

		msg := app.activeAssistMsg
		if msg == nil {
			return
		}
		item := findToolItem(msg, callID)
		if item == nil {
			item = &ToolDisplayItem{ToolCallID: callID}
			msg.Tools = append(msg.Tools, item)
		}
		item.ToolName = name
		if input != "" {
			item.Input = input
		}
		item.State = types.ToolStateRunning
	})
}

// AppendToolEnd 工具执行结束：原地结算状态与输出。
func (app *ChatApp) AppendToolEnd(callID, name, output string, failed bool) {
	app.dispatchUI(func() {
		app.mu.Lock()
		defer app.mu.Unlock()

		msg := app.activeAssistMsg
		if msg == nil {
			return
		}
		state := types.ToolStateCompleted
		if failed {
			state = types.ToolStateError
		}
		item := findToolItem(msg, callID)
		if item == nil {
			// 极少数情况下 start 事件没送到（例如轮次刚开始就被取消），这里补建一张卡，
			// 保证结果不丢。
			item = &ToolDisplayItem{ToolCallID: callID}
			msg.Tools = append(msg.Tools, item)
		}
		if name != "" {
			item.ToolName = name
		}
		item.Output = output
		item.State = state
	})
}

// RefreshFromAgent 请求一次界面重绘。
// Agent 协程里发生「需要用户看见」的状态变化（例如提问卡挂起/撤销、计划状态流转）时，
// 用它把帧调度回 UI 线程；本身不修改任何状态。
func (app *ChatApp) RefreshFromAgent() {
	app.dispatchUI(func() {})
}

// dispatchUI 把跨协程更新切回 UI 线程；无头测试没有派发器时直接执行。
func (app *ChatApp) dispatchUI(fn func()) {
	if app.Dispatcher != nil {
		app.Dispatcher(fn)
		return
	}
	fn()
}

// findToolItem 按 ToolCallID 找到对应的工具卡（调用方需持有 app.mu）。
func findToolItem(msg *ChatMessageItem, callID string) *ToolDisplayItem {
	for _, t := range msg.Tools {
		if t != nil && t.ToolCallID == callID {
			return t
		}
	}
	return nil
}
