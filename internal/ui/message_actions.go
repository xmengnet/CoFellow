package ui

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	agentsession "zcode-go/internal/agent/session"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
	"zcode-go/internal/ui/components"
)

// 本文件承载「消息内联编辑、按会话草稿、重新生成与分支」的 UI 状态流转。
//
// 关键背景（用户 2026-11-18 报障）：
//   - 持久化的会话是 user → assistant(toolCalls) → tool → assistant(text) 的模型消息序列；
//     旧实现把它逐条平铺成 UI 行，导致一个用户回合出现多份 TurnHeader/操作栏，tool 结果还被当成正文。
//   - ChatApp.Input 是单字段，所有会话共用，切换会话会串草稿。
//
// 因此这里把「轮次」作为 UI 聚合单位，并用 SourceIndex 把 UI 行映射回 CurrentSession.Messages，
// 供编辑截断、重试回退与分支复制使用。

// draftKeyNewTask 是尚未落盘的新任务草稿态使用的草稿键。
const draftKeyNewTask = "__new_task__"

// hydrateMessagesLocked 把持久化的 ModelMessage 序列还原成按轮次聚合的 UI 消息。
// 调用方需持有 app.mu。
func (app *ChatApp) hydrateMessagesLocked(history []types.ModelMessage) {
	app.Messages = nil

	var current *ChatMessageItem
	var textParts []string
	// pending 记录本轮尚未拿到结果的工具调用；结束时非空说明这一轮没有完整落盘，
	// 不展示「已完成」操作栏，也避免分支复制到悬空的 tool call。
	pending := make(map[string]struct{})

	flush := func() {
		if current == nil {
			return
		}
		// Text/Reasoning/Tools 由 parts 派生，是唯一同步点（message_parts.go）。
		// textParts 仍保留：它按「整段原文」保留空行分隔语义，与 rebuildDerived
		// 对 text part 的处理一致，两者结果相同。
		rebuildDerived(current)
		current.Done = len(pending) == 0
		app.Messages = append(app.Messages, current)
		current = nil
		textParts = nil
		pending = make(map[string]struct{})
	}

	for i, m := range history {
		switch m.Role {
		case types.RoleSystem:
			// system prompt 只给模型看，不能当成助手正文渲染。
			flush()
		case types.RoleUser:
			flush()
			plainText := strings.TrimSpace(m.Content.PlainText())
			if plainText == agentsession.InterruptNotice {
				// 中断标记是持久化给底层大模型的上下文提示，不应作为独立用户气泡渲染给用户。
				// 若上一条是助手消息，将其标记为已停止（Failed: true，让折叠标题显示为“已停止”）。
				if len(app.Messages) > 0 {
					last := app.Messages[len(app.Messages)-1]
					if last.Role == types.RoleAssistant {
						last.Failed = true
					}
				}
				continue
			}
			app.nextMsgID++
			app.Messages = append(app.Messages, &ChatMessageItem{
				ID:          app.nextMsgID,
				Role:        types.RoleUser,
				Text:        m.Content.PlainText(),
				Attachments: attachmentsFromContent(m.Content),
				Done:        true,
				SourceIndex: i,
			})
		case types.RoleAssistant:
			if current == nil {
				app.nextMsgID++
				current = &ChatMessageItem{
					ID:          app.nextMsgID,
					Role:        types.RoleAssistant,
					Done:        true,
					SourceIndex: -1,
				}
			}
			// 按持久化顺序还原 parts：先正文、再这一批工具调用。
			// 模型历史本身就是这个顺序（assistant 的 content + tool_calls 属于同一条消息），
			// 所以切走会话再回来，交错关系仍能保住。
			if text := strings.TrimSpace(m.Content.Text); text != "" {
				textParts = append(textParts, text)
				appendText(current, text)
			}
			for _, tc := range m.ToolCalls {
				appendTextlessToolPart(current, tc)
				if tc.ProviderExecuted == nil || !*tc.ProviderExecuted {
					pending[tc.ID] = struct{}{}
				}
			}
			current.SourceIndex = i
		case types.RoleTool:
			if current == nil {
				continue
			}
			if tool := findToolItem(current, m.ToolCallID); tool != nil {
				tool.Output = m.Content.Text
				tool.State = types.ToolStateCompleted
			} else {
				// 旧数据可能把 tool 结果与调用拆到不同轮；补一张卡，避免输出丢失。
				current.Parts = append(current.Parts, MessagePart{
					Kind: PartTool,
					Tool: &ToolDisplayItem{
						ToolCallID: m.ToolCallID,
						ToolName:   "tool",
						Output:     m.Content.Text,
						State:      types.ToolStateCompleted,
					},
				})
			}
			delete(pending, m.ToolCallID)
			current.SourceIndex = i
		}
	}
	flush()
}

// appendTextlessToolPart 把一条历史 ToolCall 追加成 tool part。
// 历史里拿不到运行态，统一标记为 completed；失败信息在 OnToolEnd 路径才有。
func appendTextlessToolPart(m *ChatMessageItem, tc types.ModelToolCall) {
	m.Parts = append(m.Parts, MessagePart{
		Kind: PartTool,
		Tool: &ToolDisplayItem{
			ToolCallID: tc.ID,
			ToolName:   tc.Name,
			Input:      string(tc.Input),
			State:      types.ToolStateCompleted,
		},
	})
}

// lastUserMessageIndex 返回最后一条 user 消息的下标；没有时返回 -1。
func lastUserMessageIndex(history []types.ModelMessage) int {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == types.RoleUser {
			return i
		}
	}
	return -1
}

// assistantTurnText 合并 after 之后所有 assistant 文本。
// 与 hydrateMessagesLocked 的聚合规则一致：步骤之间的旁白保留，用空行分隔。
func assistantTurnText(history []types.ModelMessage, after int) string {
	var parts []string
	for i := after + 1; i < len(history); i++ {
		if history[i].Role != types.RoleAssistant {
			continue
		}
		if text := strings.TrimSpace(history[i].Content.Text); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// lastAssistantTurnText 返回 after 之后最后一条 assistant 消息的单段文本（最终答复）。
// 与 assistantTurnText 不同，它不拼接中间步骤的旁白，用于校准最后一个 text part，
// 防止中间过程的旁白被重复写入折叠区外部。
func lastAssistantTurnText(history []types.ModelMessage, after int) string {
	for i := len(history) - 1; i > after; i-- {
		if history[i].Role == types.RoleAssistant {
			return strings.TrimSpace(history[i].Content.Text)
		}
	}
	return ""
}

// syncTurnPartsFromHistory 在 assistMsg.Parts 为空（无流式事件）时，从历史还原有序 Parts。
func syncTurnPartsFromHistory(assistMsg *ChatMessageItem, history []types.ModelMessage, after int) {
	if assistMsg == nil || len(history) == 0 {
		return
	}
	for i := after + 1; i < len(history); i++ {
		m := history[i]
		switch m.Role {
		case types.RoleAssistant:
			if text := strings.TrimSpace(m.Content.Text); text != "" {
				appendText(assistMsg, text)
			}
			for _, tc := range m.ToolCalls {
				appendTextlessToolPart(assistMsg, tc)
			}
		case types.RoleTool:
			if tool := findToolItem(assistMsg, m.ToolCallID); tool != nil {
				tool.Output = m.Content.Text
				tool.State = types.ToolStateCompleted
			} else {
				assistMsg.Parts = append(assistMsg.Parts, MessagePart{
					Kind: PartTool,
					Tool: &ToolDisplayItem{
						ToolCallID: m.ToolCallID,
						ToolName:   "tool",
						Output:     m.Content.Text,
						State:      types.ToolStateCompleted,
					},
				})
			}
		}
	}
	rebuildDerived(assistMsg)
}

// currentDraftKeyLocked 返回 Composer 草稿槽的键；调用方需持有 app.mu。
func (app *ChatApp) currentDraftKeyLocked() string {
	if app.CurrentSession != nil && app.CurrentSession.ID != "" {
		return app.CurrentSession.ID
	}
	return draftKeyNewTask
}

// stashInputLocked 把当前 Composer 内容存进当前会话的草稿槽。
// 调用方需持有 app.mu。
func (app *ChatApp) stashInputLocked() {
	if app.InputDrafts == nil {
		app.InputDrafts = make(map[string]string)
	}
	key := app.currentDraftKeyLocked()
	if strings.TrimSpace(app.Input) == "" {
		delete(app.InputDrafts, key)
		return
	}
	app.InputDrafts[key] = app.Input
}

// restoreInputLocked 从当前会话的草稿槽恢复 Composer 内容。
// 调用方需持有 app.mu。
func (app *ChatApp) restoreInputLocked() {
	if app.InputDrafts == nil {
		app.InputDrafts = make(map[string]string)
	}
	app.Input = app.InputDrafts[app.currentDraftKeyLocked()]
}

// resetTurnMachineLocked 把上一轮可能遗留的 Error/Completing 状态复位到 Idle。
//
// 只要引擎仍有任何会话在跑（isEngineBusyLocked），绝对不得调用 ResetMachine，
// 否则会强行把后台正在执行轮次的状态机篡改为 PhaseIdle，导致其下一步状态转移失败而整轮崩溃。
// 此外，TurnLoop 入口（ExecuteTurnWithContent）自身已具备自愈复位机制。
func (app *ChatApp) resetTurnMachineLocked() {
	if app.isEngineBusyLocked() || app.Runner == nil {
		return
	}
	app.Runner.ResetMachine()
}

// activateSessionLocked 切换活动会话：暂存/恢复草稿、hydrate、重绑工作区并复位状态机。
// stashCurrent=false 用于删除当前会话后切换，被删会话的输入应直接丢弃。
// 调用方需持有 app.mu。
func (app *ChatApp) activateSessionLocked(sess *session.Session, stashCurrent bool) {
	if sess == nil {
		return
	}
	if stashCurrent {
		app.stashInputLocked()
		app.stashAttachmentsLocked()
	}
	// 计划模式是会话级状态：切到别的会话必须先退出，否则横幅会跟着跑。
	app.resetPlanStateLocked()
	app.CurrentSession = sess
	app.Draft = false
	app.DraftProjectID = ""
	app.DraftProjectName = ""
	app.DraftWorkspacePath = ""
	app.draftPromptRecorded = false
	app.ActiveTab = 0
	app.ShowBackToBottom = false
	// 子代理卡归属是按消息 ID 记的派生状态：切会话后旧 ID 会撞上新消息，
	// 必须清空。后台子代理实例本身属于 Runtime，不受影响。
	app.SubagentOwners = nil
	app.hydrateMessagesLocked(sess.Messages)
	app.rebuildArtifactsLocked(sess.Messages)
	// 该会话若仍在执行一轮，它的活跃 assistant 消息（正在接收增量）不在
	// sess.Messages 里（历史只在轮次结束时写回）。hydrate 会重建整个列表，
	// 若不把它接回去，用户切走再回来会看到「正在跑的内容没了」，
	// 而后续增量会继续写进一个已经不在列表里的对象——表现为有输出但看不见。
	if live := app.activeAssist[sess.ID]; live != nil {
		app.Messages = append(app.Messages, live)
	}
	// 若会话有逐轮用量记录，将最后一轮的指标关联给最后一条完成的助手消息
	if len(sess.TurnUsages) > 0 && len(app.Messages) > 0 {
		for j := len(app.Messages) - 1; j >= 0; j-- {
			msg := app.Messages[j]
			if msg.Role == types.RoleAssistant && msg.Metrics == nil {
				lastUsage := sess.TurnUsages[len(sess.TurnUsages)-1]
				m := types.ComputeTurnMetrics(lastUsage, app.CurrentContextWindow)
				msg.Metrics = &m
				if msg.TurnDurationMs == 0 && lastUsage.DurationMs > 0 {
					msg.TurnDurationMs = time.Duration(lastUsage.DurationMs) * time.Millisecond
				}
				break
			}
		}
	}
	app.LastPromptTokens = estimateContextTokens(sess.Messages)
	if len(sess.TurnUsages) > 0 {
		lastUsage := sess.TurnUsages[len(sess.TurnUsages)-1]
		metrics := types.ComputeTurnMetrics(lastUsage, app.CurrentContextWindow)
		app.LastMetrics = &metrics
		app.LastTotalInputTokens = lastUsage.InputTokens
		app.LastCachedTokens = lastUsage.CachedTokens
	} else {
		app.LastMetrics = nil
		app.LastTotalInputTokens = 0
		app.LastCachedTokens = 0
	}
	app.LastBreakdown = breakdownForSession(sess)
	app.restoreInputLocked()
	app.restoreAttachmentsLocked()
	app.rebindWorkspaceLocked(sess.WorkspacePath)
	app.resetTurnMachineLocked()
	// 切回某会话时恢复它的活跃 assistant 消息：该会话的轮次可能仍在后台跑，
	// 增量要继续写进它自己的那条消息，而不是新会话的。
	app.syncActiveAssistForCurrentLocked()
	// 切换会话必须重算运行态：新会话可能有自己的轮次在跑（后台执行），
	// 也可能什么都没跑。旧实现留着全局 IsStreaming=true，会让新会话的
	// 编辑/重试/分支全部被误禁用。
	app.syncStreamingFlagsLocked()
	// 恢复该会话专属的模型与执行档位偏好（对齐原版各会话配置独立语义）
	callbacks := app.applySessionExecutionLocked(sess)
	for _, cb := range callbacks {
		if cb != nil {
			cb()
		}
	}
	app.ListState.FollowEnd = false
	app.ListState.ScrollToEnd()
}

// rebuildArtifactsLocked 从持久化历史消息中提炼并去重生成本会话的全部代码产物与变更文件。
// 调用方需持有 app.mu。
func (app *ChatApp) rebuildArtifactsLocked(history []types.ModelMessage) {
	toolOutputs := make(map[string]string)
	for _, m := range history {
		if m.Role == types.RoleTool && m.ToolCallID != "" {
			toolOutputs[m.ToolCallID] = m.Content.Text
		}
	}

	var artifacts []*components.ArtifactItem
	indexByPath := make(map[string]int)

	for _, m := range history {
		if m.Role != types.RoleAssistant || len(m.ToolCalls) == 0 {
			continue
		}
		for _, tc := range m.ToolCalls {
			if !isFileModificationTool(tc.Name) {
				continue
			}
			output := toolOutputs[tc.ID]
			filePath := parseFilePath(tc.Name, string(tc.Input), output)
			if filePath == "" || filePath == tc.Name {
				continue
			}

			content := extractFileContent(string(tc.Input))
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
				ID:       tc.ID,
				Path:     filePath,
				Type:     "diff",
				Title:    filepath.Base(filePath),
				Content:  content,
				DiffText: diffText,
			}

			normKey := filepath.Clean(filePath)
			if idx, exists := indexByPath[normKey]; exists {
				artifacts[idx] = item
			} else {
				indexByPath[normKey] = len(artifacts)
				artifacts = append(artifacts, item)
			}
		}
	}

	app.Artifacts = artifacts
	if len(app.Artifacts) > 0 {
		valid := false
		for _, a := range app.Artifacts {
			if a.ID == app.SelectedArtifactID {
				valid = true
				break
			}
		}
		if !valid {
			app.SelectedArtifactID = app.Artifacts[0].ID
		}
	} else {
		app.SelectedArtifactID = ""
	}
}

// messageIndexLocked 按指针找到 UI 消息下标；调用方需持有 app.mu。
func (app *ChatApp) messageIndexLocked(target *ChatMessageItem) int {
	for i, item := range app.Messages {
		if item == target {
			return i
		}
	}
	return -1
}

// isLastUserMessageLocked 判断 idx 之后不再有用户消息。
func (app *ChatApp) isLastUserMessageLocked(idx int) bool {
	for i := idx + 1; i < len(app.Messages); i++ {
		if app.Messages[i].Role == types.RoleUser {
			return false
		}
	}
	return true
}

// commitMessageEdit 提交气泡内联编辑：用新文本替换该用户消息，截断其后的回复并重新执行。
// 支持任意历史轮次截断重发：截断该消息之后的所有轮次，并按新内容重新发起一轮执行。
func (app *ChatApp) commitMessageEdit(m *ChatMessageItem) {
	if m == nil || m.Role != types.RoleUser {
		return
	}
	app.mu.Lock()
	if app.isStreamingLocked() {
		app.StatusMessage = "请先停止当前响应再编辑"
		app.mu.Unlock()
		return
	}
	idx := app.messageIndexLocked(m)
	if idx < 0 {
		app.StatusMessage = "找不到待编辑的消息"
		app.mu.Unlock()
		return
	}
	text := strings.TrimSpace(m.EditText)
	if text == "" {
		app.StatusMessage = "消息内容不能为空"
		app.mu.Unlock()
		return
	}
	// 文本没改也要真的重新生成。
	//
	// 回归背景（用户反馈「点保存并重新生成不生效」）：旧实现在这里直接
	// `m.Editing = false; return`——点保存后除了退出编辑态什么都没发生，
	// 用户会以为按钮坏了。编辑气泡的语义是「按这里的内容重新跑这一轮」，
	// 内容是否变化不该决定是否执行（原版同样无条件重新提交）。
	if app.CurrentSession == nil || m.SourceIndex < 0 || m.SourceIndex >= len(app.CurrentSession.Messages) ||
		app.CurrentSession.Messages[m.SourceIndex].Role != types.RoleUser {
		app.StatusMessage = "这条消息没有可编辑的会话历史"
		app.mu.Unlock()
		return
	}

	// 全切片表达式让后续 append 重新分配，避免和截断前的底层数组共享。
	attachments := append([]*Attachment(nil), m.Attachments...)
	app.CurrentSession.Messages = app.CurrentSession.Messages[:m.SourceIndex:m.SourceIndex]
	app.Messages = app.Messages[:idx:idx]
	m.Editing = false
	m.EditText = ""
	app.resetTurnMachineLocked()
	sessID := app.CurrentSession.ID
	app.mu.Unlock()

	// 截断要同步进内核存储（§10.1 A 表 #2）：service 执行时从存储取历史，
	// 只改内存副本会被旧历史覆盖回去。
	if app.Service != nil {
		_ = app.Service.TruncateAt(sessID, m.SourceIndex)
	}

	// 不动 Composer 草稿：用户是在气泡里提交的；附件随原消息保留。
	app.submitContent(contentWithAttachments(text, attachments), text, attachments, false)
}

// retryLastTurn 重新生成最后一轮：删掉该轮 assistant 回复，保留原用户提问并重新执行。
func (app *ChatApp) retryLastTurn() {
	app.mu.Lock()
	if app.isStreamingLocked() {
		app.StatusMessage = "请先停止当前响应再重试"
		app.mu.Unlock()
		return
	}
	if app.CurrentSession == nil {
		app.StatusMessage = "当前没有可重试的会话"
		app.mu.Unlock()
		return
	}

	idx := -1
	for i := len(app.Messages) - 1; i >= 0; i-- {
		if app.Messages[i].Role == types.RoleUser {
			idx = i
			break
		}
	}
	if idx < 0 {
		app.StatusMessage = "找不到可重试的用户消息"
		app.mu.Unlock()
		return
	}
	user := app.Messages[idx]
	if user.SourceIndex < 0 || user.SourceIndex >= len(app.CurrentSession.Messages) ||
		app.CurrentSession.Messages[user.SourceIndex].Role != types.RoleUser {
		app.StatusMessage = "这条提问没有可重试的会话历史"
		app.mu.Unlock()
		return
	}

	prompt := user.Text
	attachments := append([]*Attachment(nil), user.Attachments...)
	app.CurrentSession.Messages = app.CurrentSession.Messages[:user.SourceIndex:user.SourceIndex]
	app.Messages = app.Messages[:idx:idx]
	app.resetTurnMachineLocked()
	sessID := app.CurrentSession.ID
	app.mu.Unlock()

	// 截断要同步进内核存储（§10.1 A 表 #2）：service 从存储取历史，内存单方面截断会分叉。
	if app.Service != nil {
		_ = app.Service.TruncateAt(sessID, user.SourceIndex)
	}

	// 重试必须恢复原消息的附件，不能只重放文本。
	app.submitContent(contentWithAttachments(prompt, attachments), prompt, attachments, false)
}

// BranchFromMessage 从指定 assistant 轮次分支到新会话：复制 fork 点及之前的全部历史。
// 最后一条完成的 assistant 上点击等价于复制整个会话。
func (app *ChatApp) BranchFromMessage(m *ChatMessageItem) {
	app.mu.Lock()
	if app.isStreamingLocked() {
		app.StatusMessage = "请先停止当前响应再分支"
		app.mu.Unlock()
		return
	}
	if m == nil || m.Role != types.RoleAssistant || app.CurrentSession == nil || app.SessionStore == nil {
		app.StatusMessage = "当前消息不支持分支"
		app.mu.Unlock()
		return
	}
	if m.SourceIndex < 0 || m.SourceIndex >= len(app.CurrentSession.Messages) {
		app.StatusMessage = "这条回复尚未保存，无法分支"
		app.mu.Unlock()
		return
	}

	sourceID := app.CurrentSession.ID
	through := m.SourceIndex
	app.mu.Unlock()

	branch, err := app.SessionStore.ForkSession(sourceID, through, "")
	if err != nil {
		app.mu.Lock()
		app.StatusMessage = "分支失败: " + err.Error()
		app.mu.Unlock()
		return
	}

	app.mu.Lock()
	app.activateSessionLocked(branch, true)
	app.StatusMessage = "已分支到新聊天: " + branch.Title
	app.saveSidebarState()
	app.mu.Unlock()
}
