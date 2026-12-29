package adapter

import (
	"encoding/json"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/types"
)

// maxToolContentBytes 是单个工具内容块的文本上限。
//
// 客户端渲染的是「工具卡里的输出」，不是给模型看的上下文；几十 KB 的
// 文件内容塞进去只会让编辑器卡顿。完整输出仍在 rawOutput 里。
const maxToolContentBytes = 8 << 10

// defaultContextWindow 是窗口未知时的兜底值（与桌面端 contextUsage 一致）。
const defaultContextWindow = 64000

// project 把一条内核事件投影成 ACP 的 session/update。
//
// 只投影客户端能理解、且我们声明了能力的变体；其余事件（重试、断流、
// 记忆召回等）属于 CoFellow 内部观测，ACP 没有对应语义，直接忽略。
func (a *Agent) project(st *sessionState, ev types.TurnEvent) {
	switch ev.Kind {
	case types.EventTurnStarted:
		var p types.TurnStartedPayload
		_ = ev.DecodePayload(&p)
		st.beginTurn(ev.TurnID)

	case types.EventText:
		var p types.DeltaPayload
		if ev.DecodePayload(&p) != nil || p.Text == "" {
			return
		}
		a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateAgentMessageChunk, st.agentMessageID(), acp.TextBlock(p.Text)))

	case types.EventReasoning:
		var p types.DeltaPayload
		if ev.DecodePayload(&p) != nil || p.Text == "" {
			return
		}
		a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateAgentThoughtChunk, st.thoughtMessageID(), acp.TextBlock(p.Text)))

	case types.EventToolStart:
		var p types.ToolStartPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		a.sendToolCall(st, p)

	case types.EventToolEnd:
		var p types.ToolEndPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		a.sendToolResult(st, p)

	case types.EventProviderToolStart:
		// 服务端内置工具（联网搜索等）由上游执行，客户端不参与审批，
		// 但它确实发生了一次「取外部数据」的动作，值得给用户一张卡。
		var p types.ProviderToolPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		a.sendProviderTool(st, p)

	case types.EventModelStep:
		var p types.StepUsage
		if ev.DecodePayload(&p) != nil {
			return
		}
		a.sendUsage(st, p)

	case types.EventContextCompacting:
		var p types.ContextCompactingPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		a.noticeForCompacting(st, p)

	case types.EventStreamDiscarded:
		var p types.StreamDiscardedPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		a.noticeForStreamDiscarded(st, p)

	case types.EventRetrying:
		var p types.RetryingPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		a.noticeForRetrying(st, p)

	case types.EventSubagent:
		var p types.SubagentEventPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		a.handleSubagentEvent(st, p)

	case types.EventQuestionAsked:
		var p types.QuestionAskedPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		a.handleQuestionAsked(st, p)

	case types.EventPlanApprovalAsked:
		var p types.PlanApprovalAskedPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		a.handlePlanApprovalAsked(st, p)

	case types.EventPlanApprovalSettled:
		var p types.InteractionSettledPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		a.cancelElicitation(p.RequestID)

	case types.EventQuestionSettled:
		var p types.InteractionSettledPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		a.handleQuestionSettled(p)

	case types.EventCitations:
		var p types.CitationsPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		st.addCitations(p.Citations)

	case types.EventTurnFinished:
		var p types.TurnFinishedPayload
		_ = ev.DecodePayload(&p)
		// 引用角标在正文之后统一附上：ACP 没有「角标」概念，正文已经
		// 流式发完了，只能补一段来源列表（比丢掉引用好）。
		a.flushCitations(st)
		st.finishTurn(stopReasonOfPayload(p))
	}
}

// flushCitations 把本轮累积的引用角标作为来源列表附在正文后。
func (a *Agent) flushCitations(st *sessionState) {
	citations := st.takeCitations()
	if len(citations) == 0 {
		return
	}
	var b strings.Builder
	b.WriteString("\n\n参考来源：\n")
	seen := make(map[string]bool, len(citations))
	n := 0
	for _, c := range citations {
		if c.URL == "" || seen[c.URL] {
			continue
		}
		seen[c.URL] = true
		n++
		title := c.Title
		if title == "" {
			title = c.URL
		}
		b.WriteString(fmt.Sprintf("%d. [%s](%s)\n", n, title, c.URL))
	}
	if n == 0 {
		return
	}
	a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateAgentMessageChunk, st.agentMessageID(), acp.TextBlock(b.String())))
}

// sendUpdate 发一条 session/update 通知。
func (a *Agent) sendUpdate(st *sessionState, update any) {
	if err := a.conn.Notify("session/update", acp.SessionUpdateParams{
		SessionID: st.id,
		Update:    update,
	}); err != nil {
		a.logf("acp: 发送 session/update 失败（会话 %s）：%v", st.id, err)
	}
}

// sendToolCall 发 tool_call（建卡）或把已存在的卡推进到 in_progress。
//
// 内核的 tool.start 在权限检查**之后**发出（loop.go: checkPermissions →
// EventToolStart），所以它天然就是「开始执行」的信号：
//   - 需要审批的调用：权限桥先建了 pending 卡，这里补一条 in_progress；
//   - 自动放行的调用：这里直接建 in_progress 卡。
func (a *Agent) sendToolCall(st *sessionState, p types.ToolStartPayload) {
	if st.hasCard(p.CallID) {
		a.sendUpdate(st, acp.NewToolCallUpdate(p.CallID, acp.ToolStatusInProgress))
		return
	}
	call := a.toolCard(st, p.CallID, p.Name, p.Input, acp.ToolStatusInProgress)
	st.markCard(p.CallID)
	a.sendUpdate(st, call)
}

// toolCard 构造一张工具卡（标题/分类/位置/入参/执行前 diff）。
func (a *Agent) toolCard(st *sessionState, callID, name, input, status string) acp.ToolCallUpdate {
	spec := specFor(name)
	in := parseInput(input)
	call := acp.NewToolCall(callID, spec.title(in), name, spec.kind, status)
	if spec.locs != nil {
		call.Locations = spec.locs(in)
	}
	call.RawInput = rawOrNil(input)
	call.Content = a.previewContent(st, name, input, false)
	return call
}

// previewContent 返回执行前可展示的内容块。
//
// edit 类给 proposed diff（编辑器据此画原生 diff 卡，用户先看再批）；
// execute 在审批请求里额外给完整命令（规范要求审批时展示完整命令）。
func (a *Agent) previewContent(st *sessionState, name, input string, forPermission bool) []acp.ToolCallContent {
	var out []acp.ToolCallContent
	if a.cfg.PreviewDiff != nil && isEditTool(name) {
		if path, oldText, newText, ok := a.cfg.PreviewDiff(st.cwd, name, input); ok && path != "" {
			out = append(out, acp.DiffToolContent(path, oldText, newText))
		}
	}
	if forPermission && specFor(name).kind == acp.ToolKindExecute {
		if cmd := strField(parseInput(input), "command"); cmd != "" {
			out = append(out, acp.TextToolContent(cmd))
		}
	}
	return out
}

// sendToolResult 发 tool_call_update（结算）。
func (a *Agent) sendToolResult(st *sessionState, p types.ToolEndPayload) {
	// 兜底：正常情况下 tool.start 一定先到（内核在权限检查之后、执行之前发），
	// 但事件环容量有限，极端情况下可能只看到 end。先补建卡，
	// 否则客户端会丢弃这条孤儿更新，工具卡永远停在「进行中」。
	if !st.hasCard(p.CallID) {
		a.sendToolCall(st, types.ToolStartPayload{CallID: p.CallID, Name: p.Name})
	}

	status := acp.ToolStatusCompleted
	if p.Err != "" {
		status = acp.ToolStatusFailed
	}
	up := acp.NewToolCallUpdate(p.CallID, status)
	up.Content = a.toolContent(st, p)
	up.RawOutput = rawOutput(p)
	a.sendUpdate(st, up)

	// TodoWrite 的结果就是计划本身：顺手推一次 plan，客户端侧栏才会实时更新。
	if p.Name == "TodoWrite" && p.Err == "" {
		a.sendPlan(st)
	}
}

// toolContent 生成工具内容块。
func (a *Agent) toolContent(st *sessionState, p types.ToolEndPayload) []acp.ToolCallContent {
	// 写文件类工具优先给 diff：编辑器能直接展示「改了什么」。
	if a.cfg.Diff != nil && isEditTool(p.Name) {
		if path, oldText, newText, ok := a.cfg.Diff(st.id, p.CallID); ok && path != "" {
			return []acp.ToolCallContent{acp.DiffToolContent(path, oldText, newText)}
		}
	}

	text := p.Output
	if p.Err != "" {
		if text != "" {
			text += "\n\n"
		}
		text += "错误：" + p.Err
	}
	if text == "" {
		return nil
	}
	return []acp.ToolCallContent{acp.TextToolContent(truncateBytes(text, maxToolContentBytes))}
}

// isEditTool 判断工具是否会改文件（决定是否尝试生成 diff）。
//
// diff 工具是只读比较，不写文件，不能算进来：它没有写前镜像，
// 按 edit 处理只会白查一次。
func isEditTool(name string) bool {
	switch name {
	case "write", "edit":
		return true
	}
	return false
}

// rawOutput 把工具输出包成合法 JSON。
func rawOutput(p types.ToolEndPayload) json.RawMessage {
	if p.Err != "" {
		raw, err := json.Marshal(map[string]string{"error": p.Err, "output": p.Output})
		if err != nil {
			return nil
		}
		return raw
	}
	if p.Output == "" {
		return nil
	}
	raw, err := json.Marshal(p.Output)
	if err != nil {
		return nil
	}
	return raw
}

// sendProviderTool 把服务端内置工具的调用投影成工具卡。
//
// 与普通工具的区别：没有权限请求、没有耗时，start 与 done 可能在同一事件里
// （Done=true 表示已经结束）。
func (a *Agent) sendProviderTool(st *sessionState, p types.ProviderToolPayload) {
	if !st.hasCard(p.ID) {
		call := acp.NewToolCall(p.ID, providerToolTitle(p.Name), p.Name, acp.ToolKindFetch, acp.ToolStatusPending)
		call.RawInput = rawOrNil(p.Input)
		st.markCard(p.ID)
		a.sendUpdate(st, call)
	}
	if !p.Done {
		return
	}
	up := acp.NewToolCallUpdate(p.ID, acp.ToolStatusCompleted)
	if p.Output != "" {
		up.Content = []acp.ToolCallContent{acp.TextToolContent(truncateBytes(p.Output, maxToolContentBytes))}
	}
	a.sendUpdate(st, up)
}

// providerToolTitle 给服务端内置工具一个可读标题。
func providerToolTitle(name string) string {
	switch name {
	case "web_search", "web_search_preview", "search":
		return "联网搜索"
	case "code_interpreter":
		return "代码解释器"
	case "file_search":
		return "检索文件"
	case "image_generation":
		return "生成图片"
	}
	if name == "" {
		return "服务端工具"
	}
	return "服务端工具 " + name
}

// sendUsage 发上下文用量更新。
func (a *Agent) sendUsage(st *sessionState, p types.StepUsage) {
	// used 与桌面端同一口径：分类占用之和，缺失时回落到本步输入。
	used := 0
	if p.Breakdown != nil {
		used = p.Breakdown.Total
	}
	if used <= 0 {
		used = p.ContextTokens
	}
	if used <= 0 {
		used = p.InputTokens
	}
	if used <= 0 {
		return
	}
	// size 是**模型上下文窗口**，不是本步用量。
	// 用 Breakdown.Total 当 size 会让 used==size，客户端永远显示 100%。
	size := 0
	if a.cfg.ContextWindow != nil {
		size = a.cfg.ContextWindow(st.id)
	}
	if size <= 0 {
		// 窗口未知：用桌面端同一个兜底值，至少比例是合理的。
		size = defaultContextWindow
	}
	a.sendUpdate(st, acp.NewUsageUpdate(uint64(used), uint64(size)))
}

// sendPlan 把会话待办推成 plan 更新。
func (a *Agent) sendPlan(st *sessionState) {
	if a.cfg.PlanEntries == nil {
		return
	}
	entries := a.cfg.PlanEntries(st.id)
	if len(entries) == 0 {
		return
	}
	a.sendUpdate(st, acp.NewPlanUpdate(entries))
}

// stopReasonOfPayload 把内核的轮次终态翻译成 ACP 的 stopReason。
//
// 优先级：取消 > 内核给的细分原因（max_tokens / refusal）> 正常结束。
// 内核只在「被截断」与「拒答」两种情况下给 StopReason，其余一律 end_turn。
func stopReasonOfPayload(p types.TurnFinishedPayload) acp.StopReason {
	if strings.EqualFold(strings.TrimSpace(p.Status), "cancelled") {
		return acp.StopCancelled
	}
	switch strings.ToLower(strings.TrimSpace(p.StopReason)) {
	case "max_tokens":
		return acp.StopMaxTokens
	case "refusal":
		return acp.StopRefusal
	}
	return acp.StopEndTurn
}

// truncateBytes 按字节截断并保证不切坏 UTF-8。
func truncateBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut] + "\n…（输出已截断）"
}
