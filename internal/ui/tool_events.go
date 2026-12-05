package ui

import (
	"os"
	"path/filepath"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/ui/components"
)

// 本文件承载「工具执行过程可见」能力。
//
// 改造前：工具卡只在整轮结束、从历史里回填时一次性出现，且全部标记为 completed。
// 一个多步 Agent 轮次里，用户全程只能看到 "Thinking..."，无法判断 Agent 到底在做什么。
//
// 改造后：TurnLoop 在每个工具真正执行前后各回调一次（loop.ToolEvent），这里把状态
// 增量写进当前 assistant 消息的 parts 列表，工具卡会原地经历
// Running → Success / Failed，不需要等整轮结束。
//
// 写入目标是 Parts 而不是 Tools：工具与旁白的先后顺序必须保留
// （见 message_parts.go 与 docs/ui/message-stream-rendering-spec.md §3.2）。
// Tools 是 rebuildDerived 产出的派生视图，不在这里直接写。
//
// 线程模型：回调来自 Agent 执行协程，所有写入都必须切回 UI 线程（Dispatcher）。

// AppendToolStart 工具开始执行：建立或复用一张 Running 态工具卡。
func (app *ChatApp) AppendToolStart(callID, name, input string) {
	app.AppendToolStartFor("", callID, name, input)
}

// AppendToolStartFor 把工具开始事件写入指定会话的活跃 assistant 消息。
// sessionID 为空表示「当前显示会话」。
//
// 多会话并行后必须按会话路由：TurnLoop 的 OnToolStart 回调属于「那个 loop 的宿主」，
// 若统一写到 activeAssistMsg，A 会话的工具卡会画到 B 会话的消息里。
func (app *ChatApp) AppendToolStartFor(sessionID, callID, name, input string) {
	app.dispatchUI(func() {
		app.mu.Lock()
		defer app.mu.Unlock()

		msg := app.activeAssistFor(sessionID)
		if msg == nil {
			return
		}
		upsertToolStart(msg, callID, name, input)
		rebuildDerived(msg)
	})
}

// AppendProviderToolStart 服务端内置工具开始执行（兼容入口，sessionID 为空）。
func (app *ChatApp) AppendProviderToolStart(callID, name, input string) {
	app.AppendProviderToolFor("", callID, name, input, "", false)
}

// AppendProviderToolFor 建立或合并一张服务端内置工具卡（联网搜索/开页/出图）。
//
// 与客户端工具的三点差异，决定了它不能直接复用 AppendToolStartFor：
//   - 由模型客户端在流式过程中发出，早于正文增量，因此卡片必须插在正文之前
//     （insertToolPartByKind）；UpsertToolStart 只会追加，实时路径会把搜索卡
//     排到回答后面，与历史重建的顺序不一致；
//   - 调用方不执行任何操作，没有 Running 态可展示：call_started 时还没有结果，
//     给 Running 状态；call_completed 已带输出，直接结算为 Completed；
//   - call_started 与 call_completed 各带一半字段（名字/输入/输出/来源），
//     两次都要合并到同一张卡上，不能建成两张。
func (app *ChatApp) AppendProviderToolFor(sessionID, callID, name, input, output string, done bool) {
	if callID == "" {
		return
	}
	app.dispatchUI(func() {
		app.mu.Lock()
		defer app.mu.Unlock()

		msg := app.activeAssistFor(sessionID)
		if msg == nil {
			return
		}
		state := types.ToolStateRunning
		if done {
			state = types.ToolStateCompleted
		}
		if part := findToolPart(msg, callID); part != nil && part.Tool != nil {
			// 第二次事件（call_completed）只补齐字段，不重建卡片：
			// 调用 ID 相同就是同一次搜索，重复建卡会让同一轮出现两张。
			if name != "" {
				part.Tool.ToolName = name
			}
			if input != "" {
				part.Tool.Input = input
			}
			if output != "" {
				part.Tool.Output = output
			}
			part.Tool.State = state
		} else {
			// ProviderExecuted 只用于让 insertToolPartByKind 把它插到正文之前，
			// 与历史重建（hydrateMessages）用到的是同一个判据。
			providerExecuted := true
			insertToolPartByKind(msg, MessagePart{
				Kind: PartTool,
				Tool: &ToolDisplayItem{
					ToolCallID: callID,
					ToolName:   name,
					Input:      input,
					Output:     output,
					State:      state,
				},
			}, types.ModelToolCall{ID: callID, Name: name, ProviderExecuted: &providerExecuted})
		}
		rebuildDerived(msg)
	})
}

// AppendToolEnd 工具执行结束：原地结算状态与输出。
func (app *ChatApp) AppendToolEnd(callID, name, output string, failed bool) {
	app.AppendToolEndFor("", callID, name, output, failed)
}

// AppendToolEndFor 把工具结算事件写入指定会话的活跃 assistant 消息。
func (app *ChatApp) AppendToolEndFor(sessionID, callID, name, output string, failed bool) {
	app.AppendToolEndWithArtifactsFor(sessionID, callID, name, output, nil, failed)
}

// AppendToolArtifactsFor 给已结算的工具卡补产物元数据（截图/文件）。
// tool.end 事件与历史回填共用；没有活跃消息时静默忽略。
func (app *ChatApp) AppendToolArtifactsFor(sessionID, callID string, artifacts []types.ToolArtifact) {
	app.AppendToolEndWithArtifactsFor(sessionID, callID, "", "", artifacts, false)
}

// AppendToolEndWithArtifactsFor 一次写入结算状态与产物，避免两帧闪烁。
// name/output 为空时保留工具卡已有值（产物补写路径）。
func (app *ChatApp) AppendToolEndWithArtifactsFor(sessionID, callID, name, output string, artifacts []types.ToolArtifact, failed bool) {
	app.dispatchUI(func() {
		app.mu.Lock()
		defer app.mu.Unlock()

		msg := app.activeAssistFor(sessionID)
		if msg == nil {
			return
		}
		if name != "" || output != "" || failed {
			upsertToolEnd(msg, callID, name, output, failed)
		}
		setToolArtifacts(msg, callID, artifacts)
		rebuildDerived(msg)

		// 实时将代码修改或新建文件增量同步到 Artifacts：
		// 仅当事件属于当前正在展示的会话时才更新工作副本；后台会话切回时由 rebuildArtifactsLocked 重建。
		if name != "" && !failed && isFileModificationTool(name) && app.isCurrentDisplaySessionLocked(sessionID) {
			input := ""
			if t := findToolItem(msg, callID); t != nil {
				input = t.Input
			}
			app.upsertArtifactFromToolLocked(callID, name, input, output)
		}
	})
}

// isCurrentDisplaySessionLocked 判断 sessionID 是否对应当前界面正在展示的会话。
// sessionID 为空表示无会话路由的兼容直调，视为当前会话；调用方需持有 app.mu。
func (app *ChatApp) isCurrentDisplaySessionLocked(sessionID string) bool {
	if sessionID == "" {
		return true
	}
	return app.CurrentSession != nil && app.CurrentSession.ID == sessionID
}

// upsertArtifactFromToolLocked 在工具完成时实时更新或添加代码产物
func (app *ChatApp) upsertArtifactFromToolLocked(callID, name, rawInput, output string) {
	filePath := parseFilePath(name, rawInput, output)
	if filePath == "" || filePath == name {
		return
	}

	content := extractFileContent(rawInput)
	resolvedPath := filePath
	ws := app.resolveCurrentWorkspaceRoot()
	if !filepath.IsAbs(resolvedPath) && ws != "" {
		resolvedPath = filepath.Join(ws, resolvedPath)
	}
	if content == "" {
		if data, err := os.ReadFile(resolvedPath); err == nil {
			content = string(data)
		} else if data, err := os.ReadFile(filePath); err == nil {
			content = string(data)
		}
	}

	diffText := output
	if !isUnifiedDiff(diffText) && content != "" {
		diffText = buildNewFileDiff(filePath, content)
	}

	item := &components.ArtifactItem{
		ID:       callID,
		Path:     filePath,
		Type:     "diff",
		Title:    filepath.Base(filePath),
		Content:  content,
		DiffText: diffText,
	}

	normKey := filepath.Clean(filePath)
	updated := false
	for i, existing := range app.Artifacts {
		if filepath.Clean(existing.Path) == normKey {
			app.Artifacts[i] = item
			updated = true
			break
		}
	}
	if !updated {
		app.Artifacts = append(app.Artifacts, item)
	}
	if app.SelectedArtifactID == "" {
		app.SelectedArtifactID = callID
	}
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
//
// 它是 Parts 的只读视图查询：历史回填与中断落盘仍按 ToolCallID 定位。
func findToolItem(msg *ChatMessageItem, callID string) *ToolDisplayItem {
	if part := findToolPart(msg, callID); part != nil {
		return part.Tool
	}
	// 兼容尚未填充 Parts 的手工构造消息（测试与旧路径）。
	for _, t := range msg.Tools {
		if t != nil && t.ToolCallID == callID {
			return t
		}
	}
	return nil
}
