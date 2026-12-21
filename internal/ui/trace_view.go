package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件实现「模型调用轨迹」侧栏：参考原版 ZCode 的 Model Trajectory Viewer，
// 把一轮对话拆成逐次模型调用，展示每次调用的来源、模型、IN/OUT、耗时、时间，
// 以及输入消息（用户 / 工具结果）和输出（思考 / 正文 / 工具调用）。
//
// 数据来源刻意不做磁盘快照：CurrentSession.Messages 提供已落盘的完整输入输出，
// ChatMessageItem.UsageSteps 提供逐步用量，app.Messages 提供运行中的实时 Parts。
// 投影结果按 200ms 短缓存复用，列表只建可见行；流式计时仍每帧更新，
// 不需要额外订阅或轮询。

// traceCall 是一次模型调用在界面上的投影。
type traceCall struct {
	// Key 是展开态的稳定键（按全局序号，调用只追加不重排）。
	Key   string
	Index int
	Live  bool
	// Active 表示这是运行中轮次里「当前正在等模型」的那一次调用；
	// 同一轮更早的 live 调用已经返回，只是用量要等整轮结算。
	Active bool

	Model      string
	StartedAt  time.Time
	CreatedAt  time.Time
	DurationMs int64
	TTFTMs     int64

	InputTokens  int
	OutputTokens int
	CachedTokens int
	TotalTokens  int
	Estimated    bool

	Inputs    []traceInput
	Reasoning string
	Text      string
	Tools     []traceTool
}

// traceInput 是模型输入侧的一条消息。
type traceInput struct {
	Role       types.RoleType
	Text       string
	ToolCallID string
	ToolName   string
	CreatedAt  time.Time
}

// traceTool 是一次工具调用及其结果。
type traceTool struct {
	ID     string
	Name   string
	Input  string
	Output string
}

// buildTraceCalls 把当前会话折叠成按时间顺序的模型调用列表。
// 已完成的轮次读会话历史 + UsageSteps；运行中的轮次读 UI Parts，因此能实时增长。
func (app *ChatApp) buildTraceCalls() []traceCall {
	var calls []traceCall
	var lastUser *ChatMessageItem
	for _, m := range app.Messages {
		if m == nil {
			continue
		}
		if m.Role == types.RoleUser {
			lastUser = m
			continue
		}
		if m.Role != types.RoleAssistant {
			continue
		}
		calls = append(calls, app.traceCallsForAssistant(m, lastUser)...)
		lastUser = nil
	}
	for i := range calls {
		calls[i].Index = i + 1
		calls[i].Key = fmt.Sprintf("%d", i+1)
	}
	return calls
}

// traceCallsForAssistant 生成一条 assistant 消息对应的模型调用。
//
// 已完成的轮次里，session.Messages 记录的是模型真实收发：
//   - 每次模型调用产生一条 assistant 消息（正文 / 思考 / toolCalls）；
//   - 工具结果以 tool 消息插在两次调用之间；
//
// 因此按 assistant 消息切分调用，输入取「上一条 assistant 之后到本条之前」的
// 非 assistant 消息（首条从本轮 user 开始），正好就是模型这一轮收到的 delta。
func (app *ChatApp) traceCallsForAssistant(m *ChatMessageItem, user *ChatMessageItem) []traceCall {
	assistIdx := app.transcriptIndexOf(m)
	if assistIdx < 0 || !m.Done {
		return app.liveTraceCalls(m, user)
	}
	msgs := app.CurrentSession.Messages
	end := min(assistIdx+1, len(msgs))
	start := 0
	if userIdx := app.transcriptIndexOf(user); userIdx >= 0 && userIdx < end {
		start = traceTurnStart(msgs, userIdx)
	}

	var assistants []int
	for i := start; i < end; i++ {
		if msgs[i].Role == types.RoleAssistant {
			assistants = append(assistants, i)
		}
	}

	fallbackModel := formatTraceModel(app.CurrentSession.ProviderID, app.CurrentSession.ModelID)
	if len(assistants) == 0 {
		// 本轮没有落盘的 assistant（首个请求就失败）：仍展示模型收到的输入，
		// 但没有可配对的输出/用量。
		call := traceCall{Model: fallbackModel}
		if user != nil && strings.TrimSpace(user.Text) != "" {
			call.Inputs = append(call.Inputs, traceInput{Role: types.RoleUser, Text: user.Text})
		}
		return []traceCall{call}
	}

	steps := m.UsageSteps
	// 步数与可见 assistant 消息数是两个独立序列，不能互相索引。
	//
	// 长会话里二者会不相等：轮中插话（steer）之后 UI 把一轮切成两段，而
	// UsageSteps 记的是整轮；重试/断流恢复也可能让某一步没留下 assistant 消息
	// （Incomplete 段只进 transcript）。此前 `from = assistants[i-1] + 1` 直接
	// 用 i 索引 assistants，steps 多于 assistants 时必然越界——
	// Windows 用户的 crash.log 就是 `index out of range [16] with length 16`。
	count := max(len(steps), len(assistants))
	calls := make([]traceCall, 0, count)
	cursor := start // 已经归入前一次调用的下一条消息
	for i := 0; i < count; i++ {
		outIdx := -1
		if i < len(assistants) {
			outIdx = assistants[i]
		}
		from := cursor
		to := end
		if outIdx >= 0 {
			to = outIdx
		}
		if from > to {
			from = to
		}
		cursor = to
		if outIdx >= 0 {
			cursor = outIdx + 1
		}

		call := traceCall{Model: fallbackModel}
		if i < len(steps) {
			applyTraceStep(&call, steps[i])
		}
		call.Inputs = traceInputs(msgs, from, to)
		if outIdx >= 0 {
			applyTraceOutput(&call, msgs[outIdx])
		}
		if i > 0 && len(calls) > 0 {
			// 工具结果消息只带 callId；工具名在上一条调用的输出里。
			names := make(map[string]string, len(calls[i-1].Tools))
			for _, tool := range calls[i-1].Tools {
				names[tool.ID] = tool.Name
			}
			for j := range call.Inputs {
				if call.Inputs[j].Role == types.RoleTool {
					call.Inputs[j].ToolName = names[call.Inputs[j].ToolCallID]
				}
			}
		}
		calls = append(calls, call)
	}
	return calls
}

// liveTraceCalls 从运行中的 UI Parts 生成调用列表。
// Part 是「思考/正文/工具」按到达顺序排列的；一次工具调用之后若又出现
// 思考或正文，就说明模型被工具结果重新调用了一次，因此这样切分调用。
func (app *ChatApp) liveTraceCalls(m *ChatMessageItem, user *ChatMessageItem) []traceCall {
	groups := splitTraceParts(m.Parts)
	model := formatTraceModel(app.CurrentProviderID, app.CurrentModel)
	if model == "" && app.CurrentSession != nil {
		model = formatTraceModel(app.CurrentSession.ProviderID, app.CurrentSession.ModelID)
	}

	userText := ""
	if user != nil {
		userText = strings.TrimSpace(user.Text)
	}

	var calls []traceCall
	var previousTools []traceTool
	for gi, group := range groups {
		call := traceCall{Live: true, Model: model, StartedAt: group.start}
		if gi == 0 && call.StartedAt.IsZero() {
			call.StartedAt = m.TurnStartedAt
		}
		if gi == 0 {
			// 运行中的历史还没落盘，但系统提示词在首轮之后已保存在会话里；
			// 补上它，实时轨迹才有和已完成轮次一样的「系统提示词」输入。
			if app.CurrentSession != nil {
				call.Inputs = append(call.Inputs, traceSystemInputs(app.CurrentSession.Messages)...)
			}
			if userText != "" {
				createdAt := time.Time{}
				if user != nil {
					createdAt = user.CreatedAt
				}
				call.Inputs = append(call.Inputs, traceInput{Role: types.RoleUser, Text: userText, CreatedAt: createdAt})
			}
		}
		if gi > 0 {
			for _, tool := range previousTools {
				call.Inputs = append(call.Inputs, traceInput{
					Role: types.RoleTool, ToolCallID: tool.ID, ToolName: tool.Name, Text: tool.Output,
				})
			}
		}
		call.Reasoning = strings.Join(group.reasoning, "\n\n")
		call.Text = strings.Join(group.text, "\n\n")
		call.Tools = group.tools
		previousTools = group.tools
		if gi < len(m.UsageSteps) {
			// 这一步的模型请求已经返回：用内核结算的真实耗时/用量，
			// 不再靠「首次出现时间」估算，也不显示「待结算」。
			applyTraceStep(&call, m.UsageSteps[gi])
			call.Live = false
		}
		calls = append(calls, call)
	}
	if len(calls) == 0 {
		call := traceCall{Live: true, Model: model, StartedAt: m.TurnStartedAt}
		if app.CurrentSession != nil {
			call.Inputs = append(call.Inputs, traceSystemInputs(app.CurrentSession.Messages)...)
		}
		if userText != "" {
			createdAt := time.Time{}
			if user != nil {
				createdAt = user.CreatedAt
			}
			call.Inputs = append(call.Inputs, traceInput{Role: types.RoleUser, Text: userText, CreatedAt: createdAt})
		}
		calls = append(calls, call)
	}
	return calls
}

type tracePartGroup struct {
	start     time.Time
	reasoning []string
	text      []string
	tools     []traceTool
}

// splitTraceParts 把一条运行中 assistant 消息的 Parts 切成若干次模型调用。
func splitTraceParts(parts []MessagePart) []tracePartGroup {
	var groups []tracePartGroup
	var current tracePartGroup
	afterTool := false
	flush := func() {
		if len(current.reasoning) > 0 || len(current.text) > 0 || len(current.tools) > 0 {
			groups = append(groups, current)
			current = tracePartGroup{}
		}
	}
	for _, part := range parts {
		switch part.Kind {
		case PartReasoning:
			if afterTool {
				flush()
				afterTool = false
			}
			if current.start.IsZero() && part.Reasoning != nil && !part.Reasoning.StartedAt.IsZero() {
				current.start = part.Reasoning.StartedAt
			}
			current.reasoning = append(current.reasoning, part.Text)
		case PartText:
			if afterTool {
				flush()
				afterTool = false
			}
			current.text = append(current.text, part.Text)
		case PartTool:
			if part.Tool == nil {
				continue
			}
			current.tools = append(current.tools, traceTool{
				ID:     part.Tool.ToolCallID,
				Name:   part.Tool.ToolName,
				Input:  part.Tool.Input,
				Output: part.Tool.Output,
			})
			afterTool = true
		}
	}
	flush()
	return groups
}

// traceSystemInputs 取会话开头的系统提示词，用于运行中轮次的输入展示。
// 首轮请求尚未落盘时返回空，轨迹仍会从用户消息开始。
func traceSystemInputs(msgs []types.ModelMessage) []traceInput {
	var inputs []traceInput
	for _, m := range msgs {
		if m.Role != types.RoleSystem {
			if len(inputs) > 0 {
				break
			}
			continue
		}
		inputs = append(inputs, traceInput{Role: types.RoleSystem, Text: m.Content.PlainText(), CreatedAt: m.CreatedAt})
	}
	return inputs
}

// traceTurnStart 找到本轮真正的起点：第一条用户消息，并带上紧挨着它的 system。
func traceTurnStart(msgs []types.ModelMessage, userIdx int) int {
	start := userIdx
	for start > 0 && msgs[start-1].Role == types.RoleSystem {
		start--
	}
	return start
}

// traceInputs 取 [from,to) 里模型可见的输入消息；assistant 由上一条调用输出承担。
func traceInputs(msgs []types.ModelMessage, from, to int) []traceInput {
	if from < 0 {
		from = 0
	}
	if to > len(msgs) {
		to = len(msgs)
	}
	if from >= to {
		return nil
	}
	inputs := make([]traceInput, 0, to-from)
	for i := from; i < to; i++ {
		m := msgs[i]
		switch m.Role {
		case types.RoleSystem, types.RoleUser:
			inputs = append(inputs, traceInput{Role: m.Role, Text: m.Content.PlainText(), CreatedAt: m.CreatedAt})
		case types.RoleTool:
			inputs = append(inputs, traceInput{
				Role: types.RoleTool, ToolCallID: m.ToolCallID,
				Text: m.Content.PlainText(), CreatedAt: m.CreatedAt,
			})
		}
	}
	return inputs
}

func applyTraceStep(call *traceCall, step types.StepUsage) {
	if model := formatTraceModel(step.ProviderID, step.ModelID); model != "" {
		call.Model = model
	}
	call.StartedAt = step.StartedAt
	call.DurationMs = step.DurationMs
	call.TTFTMs = step.TTFTMs
	call.InputTokens = step.InputTokens
	call.OutputTokens = step.OutputTokens
	call.CachedTokens = step.CachedTokens
	call.TotalTokens = step.TotalTokens
	if call.TotalTokens == 0 {
		call.TotalTokens = step.InputTokens + step.OutputTokens
	}
	call.Estimated = step.Estimated
}

func applyTraceOutput(call *traceCall, m types.ModelMessage) {
	call.CreatedAt = m.CreatedAt
	call.Reasoning = m.Reasoning
	call.Text = m.Content.PlainText()
	for _, tc := range m.ToolCalls {
		call.Tools = append(call.Tools, traceTool{
			ID: tc.ID, Name: tc.Name, Input: string(tc.Input),
		})
	}
}

func formatTraceModel(providerID, modelID string) string {
	providerID = strings.TrimSpace(providerID)
	modelID = strings.TrimSpace(modelID)
	switch {
	case providerID != "" && modelID != "" && !strings.HasPrefix(modelID, providerID+"/"):
		return providerID + "/" + modelID
	case modelID != "":
		return modelID
	default:
		return providerID
	}
}

// traceCallsCacheTTL 是调用轨迹投影的刷新间隔。
//
// 轨迹是诊断视图，不需要每帧重建整条会话（含全部工具输入输出）；
// 200ms 足够让流式正文与计时看起来连续，又把投影次数从 60 次/秒
// 降到 5 次/秒。计时本身仍由 applyLiveTraceTimings 每帧更新。
const traceCallsCacheTTL = 200 * time.Millisecond

// traceStaleRowKey 是 List 行数比 calls 短时的占位行身份。
//
// 与会话列表的 staleRowKey 同理：mygo 的 List 在行数变短后仍会用旧下标
// 回调 ItemKey，直接索引 calls[i] 会越界 panic；独立类型保证它不会
// 误命中任何真实 key。
type traceStaleRowKey int

// traceCallsSignature 是轨迹投影的廉价版本号：只哈希身份与长度，
// 不复制、也不哈希大段正文。运行中的正文/片段/工具输出一旦增长，
// 同一帧就会变化；时间戳等纯数值变化仍由 TTL 兜底。
func traceCallsSignature(app *ChatApp) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := uint64(offset64)
	add := func(v uint64) {
		h ^= v
		h *= prime64
	}
	addString := func(s string) {
		add(uint64(len(s)))
		for i := 0; i < len(s); i++ {
			add(uint64(s[i]))
		}
	}
	if app.CurrentSession != nil {
		addString(app.CurrentSession.ID)
		add(uint64(len(app.CurrentSession.Messages)))
	}
	add(uint64(len(app.Messages)))
	for _, m := range app.Messages {
		if m == nil {
			add(0)
			continue
		}
		add(uint64(m.ID))
		add(uint64(len(m.Text)))
		add(uint64(len(m.Reasoning)))
		add(uint64(len(m.Parts)))
		add(uint64(len(m.UsageSteps)))
		if m.Done {
			add(1)
		}
		for _, p := range m.Parts {
			addString(string(p.Kind))
			add(uint64(len(p.Text)))
			if p.Tool != nil {
				addString(p.Tool.ToolCallID)
				add(uint64(len(p.Tool.Input)))
				add(uint64(len(p.Tool.Output)))
				addString(string(p.Tool.State))
			}
		}
	}
	return h
}

// renderTraceView 渲染调用轨迹侧栏。
func (app *ChatApp) renderTraceView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	data, _ := tab.Data.(*TraceTabData)
	if data == nil {
		data = &TraceTabData{}
		tab.Data = data
	}
	if data.Expanded == nil {
		data.Expanded = make(map[string]bool)
	}

	sessionID := ""
	if app.CurrentSession != nil {
		sessionID = app.CurrentSession.ID
	}
	now := time.Now()
	sig := traceCallsSignature(app)
	if data.CallsAt.IsZero() || data.CallsSession != sessionID ||
		data.CallsSig != sig || now.Sub(data.CallsAt) >= traceCallsCacheTTL {
		data.Calls = app.buildTraceCalls()
		data.CallsAt = now
		data.CallsSig = sig
		if data.CallsSession != sessionID {
			// 展开态按调用序号作 key；换会话后序号会从头开始，必须清掉，
			// 否则上一会话展开的第 3 条会把新会话第 3 条也展开。
			data.Expanded = make(map[string]bool)
			data.List = ui.ListState{}
		}
		data.CallsSession = sessionID
	}
	calls := data.Calls
	applyLiveTraceTimings(data, calls, now)
	title := ""
	if app.CurrentSession != nil {
		title = strings.TrimSpace(app.CurrentSession.Title)
	}
	if title == "" {
		title = strings.TrimSpace(tab.Subtitle)
	}
	if title == "" {
		title = locales.TraceViewTitle()
	}

	totalTokens := 0
	var models []string
	seenModel := make(map[string]bool)
	for _, call := range calls {
		totalTokens += call.TotalTokens
		if call.Model != "" && !seenModel[call.Model] {
			seenModel[call.Model] = true
			models = append(models, call.Model)
		}
	}
	summaryParts := []string{locales.TraceViewCallCount(len(calls))}
	if totalTokens > 0 {
		summaryParts = append(summaryParts, formatTraceTokenCount(totalTokens)+" tok")
	}
	if len(models) > 0 {
		summaryParts = append(summaryParts, strings.Join(models, ", "))
	}

	allExpanded := len(calls) > 0
	for _, call := range calls {
		if !traceCallExpanded(data, call) {
			allExpanded = false
			break
		}
	}
	toggleLabel := locales.TraceViewExpandAll()
	if allExpanded {
		toggleLabel = locales.TraceViewCollapseAll()
	}

	ui.Column(c).Fill().Children(func() {
		ui.Row(c).FillWidth().Shrink(0).Padding(10, 16).Gap(8).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
				display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
				display.Text(c, strings.Join(summaryParts, " · "), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				})
			})
			if len(calls) > 0 {
				btn := ui.ButtonBase(c).Height(24).PaddingX(8).Radius(tk.BorderRadiusSM).
					Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label(toggleLabel)
				btn.Children(func() {
					display.Text(c, toggleLabel, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
				})
				if btn.Clicked() {
					target := !allExpanded
					for _, call := range calls {
						data.Expanded[call.Key] = target
					}
				}
			}
		})

		if len(calls) == 0 {
			ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
				display.Icon(c, lucide.Route(), display.IconProps{Size: 28}).TextColor(tk.TextTertiary)
				display.Text(c, locales.TraceViewEmptyTitle(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
				display.Text(c, locales.TraceViewEmptyHint(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
			})
			return
		}

		// 只建可见的调用行：长会话（141 条消息、几十次调用）全量构建时
		// 单帧元素状态可达十几 MB，而且每帧重建。List 的 key 用调用序号，
		// 与 Expanded 的 key 一致；行数变短时用独立类型兜住旧下标。
		//
		// 尺寸用 Grow+Basis(0) 而不是 Fill：同列上方还有固定高度的标题行，
		// Fill 会把列表撑成「父容器 100% 高」，整体溢出标题行那么多，底部
		// 被外层 Clip 裁掉且永远滚不到最后那条调用的尾巴（与计划视图同一个坑）。
		ui.List(c, &data.List, len(calls), func(i int) {
			if i < 0 || i >= len(calls) {
				return
			}
			app.renderTraceCall(c, tk, data, calls[i])
			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)
		}).ItemKey(func(i int) any {
			if i < 0 || i >= len(calls) {
				return traceStaleRowKey(i)
			}
			return calls[i].Key
		}).FillWidth().Grow(1).Basis(0).MinHeight(0)
	})
}

// applyLiveTraceTimings 给运行中的调用分配独立计时。
//
// 运行中的调用没有 StepUsage：第一次出现时记下开始时间；上一次调用的结束
// 时间取下一次调用的开始时间，最后一次才用 now。这样早先返回的调用会冻结
// 在自己的耗时上，不会跟着整轮一起继续累加。
func applyLiveTraceTimings(data *TraceTabData, calls []traceCall, now time.Time) {
	if data == nil {
		return
	}
	if data.LiveStarts == nil {
		data.LiveStarts = make(map[string]time.Time)
	}
	for i := range calls {
		if !calls[i].Live {
			continue
		}
		if start, ok := data.LiveStarts[calls[i].Key]; ok {
			calls[i].StartedAt = start
		} else {
			if calls[i].StartedAt.IsZero() {
				calls[i].StartedAt = now
			}
			data.LiveStarts[calls[i].Key] = calls[i].StartedAt
		}
	}
	for i := range calls {
		if !calls[i].Live {
			continue
		}
		end := now
		if i+1 < len(calls) && calls[i+1].Live {
			end = calls[i+1].StartedAt
		}
		if !calls[i].StartedAt.IsZero() && end.After(calls[i].StartedAt) {
			calls[i].DurationMs = end.Sub(calls[i].StartedAt).Milliseconds()
		}
		calls[i].Active = i == len(calls)-1
	}
}

// traceCallExpanded 决定一次调用是否展开：用户手动状态优先，未记录时默认展开。
// 与原版一致——打开轨迹先看到输入/输出；载荷行另有预览/全文两级折叠，避免长内容拖慢布局。
func traceCallExpanded(data *TraceTabData, call traceCall) bool {
	if v, ok := data.Expanded[call.Key]; ok {
		return v
	}
	return true
}

func (app *ChatApp) renderTraceCall(c *ui.Context, tk *theme.Tokens, data *TraceTabData, call traceCall) {
	expanded := traceCallExpanded(data, call)

	header := ui.ButtonBase(c).FillWidth().Padding(6, 10).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(fmt.Sprintf("Toggle call %d", call.Index))
	if header.Hovered() {
		header.Background(tk.FillQuaternary)
	}
	header.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			// 序号：与标题、标签首行居中。
			idxBox := ui.Row(c).Size(20, 20).Shrink(0).Radius(4).
				AlignItems(ui.Center).Justify(ui.Center).Background(tk.FillTertiary)
			idxBox.Children(func() {
				display.Text(c, fmt.Sprintf("%02d", call.Index), display.TextProps{
					FontSize: FontCaption, Code: true, Strong: true, Rows: 1,
				}).TextColor(tk.TextSecondary)
			})

			display.Text(c, locales.TraceViewMainSession(), display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1})
			switch {
			case call.Active:
				display.Tag(c, locales.TraceViewInProgress(), display.TagProps{Size: theme.Small, Color: display.TagProcessing})
			case len(call.Tools) > 0:
				display.Tag(c, locales.TraceViewToolCalls(), display.TagProps{Size: theme.Small, Color: display.TagGray})
			case call.Live:
				display.Tag(c, locales.TraceViewPendingSettlement(), display.TagProps{Size: theme.Small, Color: display.TagGray})
			}

			ui.Spacer(c)

			display.Text(c, traceCallMetrics(call), display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
			}).FontFeatures("tnum")

			chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).
				TextColor(tk.TextTertiary)
			if expanded {
				chevron.Rotate(90)
			}
		})
	})
	if header.Clicked() {
		data.Expanded[call.Key] = !expanded
	}

	if !expanded {
		return
	}

	ui.Column(c).FillWidth().Padding(4, 10, 12, 10).Gap(8).Children(func() {
		if len(call.Inputs) > 0 {
			display.Text(c, locales.TraceViewInput(), display.TextProps{
				FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
			})
			for i, input := range call.Inputs {
				app.renderTraceInput(c, tk, data, call, i, input)
			}
		}
		if call.Reasoning != "" || call.Text != "" || len(call.Tools) > 0 {
			display.Text(c, locales.TraceViewOutput(), display.TextProps{
				FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
			})
			app.renderTraceOutputRow(c, tk, data, call, "out/reasoning", locales.TraceViewReasoning(), tk.Purple, call.Reasoning, false)
			app.renderTraceOutputRow(c, tk, data, call, "out/text", locales.TraceViewAssistantMessage(), tk.Text, call.Text, false)
			for i, tool := range call.Tools {
				app.renderTraceTool(c, tk, data, call, i, tool)
			}
		}
		if call.Live && !call.Active && call.Reasoning == "" && call.Text == "" && len(call.Tools) == 0 {
			display.Text(c, locales.TraceViewAwaitingSettlement(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		}
		if call.Active && call.Reasoning == "" && call.Text == "" && len(call.Tools) == 0 {
			display.Text(c, locales.TraceViewWaitingModel(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		}
	})
}

func (app *ChatApp) renderTraceInput(c *ui.Context, tk *theme.Tokens, data *TraceTabData, call traceCall, index int, input traceInput) {
	label, color := locales.TraceViewUserMessage(), tk.InfoText
	switch input.Role {
	case types.RoleSystem:
		label, color = locales.TraceViewSystemPrompt(), tk.TextSecondary
	case types.RoleTool:
		label, color = locales.TraceViewToolResult(), tk.Success
	}
	meta := input.ToolName
	if input.Role == types.RoleTool && input.ToolCallID != "" {
		if id := strings.TrimPrefix(input.ToolCallID, "call_"); id != "" {
			if meta != "" {
				meta += " · "
			}
			meta += id
		}
	}
	app.renderTraceMessageRow(c, tk, data, call,
		fmt.Sprintf("%s/in/%d", call.Key, index), label, color, meta,
		input.Text, input.Role == types.RoleTool, input.CreatedAt)
}

// renderTraceOutputRow 渲染输出中的思考/正文消息行。
func (app *ChatApp) renderTraceOutputRow(c *ui.Context, tk *theme.Tokens, data *TraceTabData, call traceCall, keySuffix, label string, color ui.Color, text string, mono bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	app.renderTraceMessageRow(c, tk, data, call, call.Key+"/"+keySuffix, label, color,
		"", text, mono, call.CreatedAt)
}

// renderTraceTool 渲染一次工具调用（工具名/ID + 入参 JSON）。
func (app *ChatApp) renderTraceTool(c *ui.Context, tk *theme.Tokens, data *TraceTabData, call traceCall, index int, tool traceTool) {
	meta := tool.Name
	if id := strings.TrimPrefix(tool.ID, "call_"); id != "" {
		if meta != "" {
			meta += " · "
		}
		meta += id
	}
	app.renderTraceMessageRow(c, tk, data, call,
		fmt.Sprintf("%s/out/tool/%d", call.Key, index), locales.TraceViewToolCalls(), tk.Warning,
		meta, prettyTraceJSON(tool.Input), true, call.CreatedAt)
}

// renderTraceMessageRow 是输入/输出消息的统一行：
// 头部是角色、本次调用耗时/时间、复制与展开箭头；默认展开，正文先给 600 字预览，
// 内容更长时再按需切到全文（最多 12k），避免几十次调用的长工具输出拖垮布局。
func (app *ChatApp) renderTraceMessageRow(c *ui.Context, tk *theme.Tokens, data *TraceTabData, call traceCall, key, label string, color ui.Color, meta, text string, mono bool, createdAt time.Time) {
	if strings.TrimSpace(text) == "" && meta == "" {
		return
	}
	if data.Collapsed == nil {
		data.Collapsed = make(map[string]bool)
	}
	if data.Full == nil {
		data.Full = make(map[string]bool)
	}
	collapsed := data.Collapsed[key]
	full := data.Full[key]

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
		toggle := ui.ButtonBase(c).Grow(1).Basis(0).MinWidth(0).Padding(3, 4).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("Toggle " + label)
		toggle.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Column(c).Width(64).Shrink(0).Children(func() {
					display.Text(c, label, display.TextProps{
						FontSize: FontCaption, Strong: true, Rows: 1,
					}).TextColor(color)
				})
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					switch {
					case collapsed:
						display.Text(c, traceSingleLine(text), display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
						})
					case meta != "":
						display.Text(c, meta, display.TextProps{
							FontSize: FontCaption, Code: true, Type: display.TextSecondary, Rows: 1,
						})
					}
				})
				if m := traceRowMeta(call, createdAt); m != "" {
					display.Text(c, m, display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
					}).FontFeatures("tnum")
				}
				chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).
					TextColor(tk.TextTertiary)
				if !collapsed {
					chevron.Rotate(90)
				}
			})
		})
		if toggle.Clicked() {
			data.Collapsed[key] = !collapsed
		}

		copyBtn := iconButton(c, lucide.Copy(), iconButtonProps{
			Label: "Copy trace message", Tip: locales.TraceViewCopyThis(), Size: iconBtnSmall,
		})
		if copyBtn.Clicked() {
			c.WriteClipboard(text)
			app.StatusMessage = locales.TraceViewCopied()
		}
	})

	if collapsed {
		return
	}

	ui.Column(c).FillWidth().Padding(0, 8, 6, 72).Gap(4).Children(func() {
		box := ui.Column(c).FillWidth().Padding(6, 8).Radius(tk.BorderRadiusSM).
			Background(tk.FillQuaternary)
		box.Children(func() {
			el := ui.Text(c, traceTextForDisplay(text, full)).
				FontSize(FontSmall).TextColor(tk.Text).Selectable()
			if mono {
				el.Font("monospace").FontSize(app.codeFontSize()).LineHeight(1.6)
			}
		})
		if traceNeedsFull(text) {
			label := locales.TraceViewExpandFull()
			if full {
				label = locales.TraceViewCollapseFull()
			}
			btn := ui.ButtonBase(c).Height(22).PaddingX(8).Radius(tk.BorderRadiusSM).
				Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label(label)
			btn.Children(func() {
				display.Text(c, label, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
			})
			if btn.Clicked() {
				data.Full[key] = !full
			}
		}
	})
}

// traceRowMeta 复刻原版消息行右侧的「本次调用耗时 · 完整日期时间」。
func traceRowMeta(call traceCall, createdAt time.Time) string {
	var parts []string
	if d := formatTraceDuration(call.DurationMs); d != "" {
		parts = append(parts, d)
	}
	t := call.StartedAt
	if t.IsZero() {
		t = createdAt
	}
	if !t.IsZero() {
		parts = append(parts, t.Local().Format("2006/01/02 15:04:05"))
	}
	return strings.Join(parts, " · ")
}

// traceBytePrefix 返回 s 的前缀：至少覆盖 n 个 rune（若有足够内容），
// 且最多 4n 字节。UTF-8 每个 rune 最多 4 字节，所以大工具输出不需要
// 整段转 []rune 就能安全截断；返回值总落在 rune 边界上。
func traceBytePrefix(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	cut := n * 4
	if cut > len(s) {
		cut = len(s)
	}
	for cut > 0 && cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// traceSingleLine 把多行内容压成单行摘要。
func traceSingleLine(text string) string {
	// 先按字节取足以覆盖 120 rune 的前缀：1.4MB 的工具输出不能整段
	// Fields/Split 再截断，那是每帧数 MB 的纯浪费。
	prefix := traceBytePrefix(text, 120)
	line := strings.Join(strings.Fields(prefix), " ")
	if runes := []rune(line); len(runes) > 120 {
		return string(runes[:120]) + "…"
	}
	if len(prefix) < len(text) {
		return line + "…"
	}
	return line
}

const tracePreviewRunes = 600

// traceNeedsFull 判断正文是否超过预览长度，需要「展开全文」。
func traceNeedsFull(text string) bool {
	text = strings.TrimSpace(text)
	// 大于 4×limit 字节时必然超过 limit 个 rune（UTF-8 每 rune 至多 4 字节），
	// 直接返回，避免为了一个判定把整段大输出转成 []rune。
	if len(text) > tracePreviewRunes*4 {
		return true
	}
	return utf8.RuneCountInString(text) > tracePreviewRunes
}

// traceTextForDisplay 按预览/全文返回展示文本；全文仍受 12k 总上限保护。
func traceTextForDisplay(text string, full bool) string {
	text = strings.TrimSpace(text)
	if full {
		return truncateTraceText(text)
	}
	if len(text) <= tracePreviewRunes*4 {
		runes := []rune(text)
		if len(runes) <= tracePreviewRunes {
			return text
		}
		return string(runes[:tracePreviewRunes]) + "…"
	}
	prefix := traceBytePrefix(text, tracePreviewRunes)
	runes := []rune(prefix)
	if len(runes) <= tracePreviewRunes {
		// 非法 UTF-8 等极端情况：仍然只展示前缀。
		return prefix + "…"
	}
	return string(runes[:tracePreviewRunes]) + "…"
}

// traceCallMetrics 生成调用摘要右侧的 IN/OUT/耗时/时间。
func traceCallMetrics(call traceCall) string {
	var parts []string
	if call.Active {
		parts = append(parts, locales.TraceViewInProgress())
		if d := formatTraceDuration(call.DurationMs); d != "" {
			parts = append(parts, d)
		}
		return strings.Join(parts, " · ")
	}
	if call.Live {
		// 已经返回、但整轮尚未结算：只展示这次调用自己的耗时。
		if d := formatTraceDuration(call.DurationMs); d != "" {
			return d
		}
		return locales.TraceViewPendingSettlement()
	}
	if call.InputTokens > 0 || call.OutputTokens > 0 {
		parts = append(parts,
			"IN "+formatTraceTokenCount(call.InputTokens),
			"OUT "+formatTraceTokenCount(call.OutputTokens))
	}
	if call.DurationMs > 0 {
		parts = append(parts, formatTraceDuration(call.DurationMs))
	}
	if !call.StartedAt.IsZero() {
		parts = append(parts, call.StartedAt.Local().Format("15:04:05"))
	}
	if len(parts) == 0 {
		parts = append(parts, locales.TraceViewNoUsage())
	}
	return strings.Join(parts, " · ")
}

func formatTraceDuration(ms int64) string {
	if ms <= 0 {
		return ""
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.2fs", float64(ms)/1000)
}

// formatTokenCount 插入千分位逗号，与调用轨迹头部的可读性要求一致。
func formatTraceTokenCount(n int) string {
	if n <= 0 {
		return "0"
	}
	s := strconv.Itoa(n)
	var b strings.Builder
	lead := len(s) % 3
	if lead == 0 {
		lead = 3
	}
	b.WriteString(s[:lead])
	for i := lead; i < len(s); i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// prettyTraceJSON 把工具入参格式化成缩进 JSON；不是 JSON 就原样展示。
func prettyTraceJSON(src string) string {
	trimmed := strings.TrimSpace(src)
	if trimmed == "" {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(trimmed), "", "  "); err == nil {
		return buf.String()
	}
	return src
}

// truncateTraceText 防止单条工具输出把侧栏布局撑成几十万行。
// 截断只影响展示，复制/原始数据仍在会话历史里。
func truncateTraceText(text string) string {
	const limit = 12000
	if len(text) <= limit {
		return text
	}
	prefix := traceBytePrefix(text, limit)
	runes := []rune(prefix)
	if len(runes) <= limit {
		// 字节超限但 rune 没超（多字节文本），或前缀已经覆盖全文。
		if len(prefix) >= len(text) {
			return text
		}
		return prefix + locales.TraceViewTruncated()
	}
	return string(runes[:limit]) + locales.TraceViewTruncated()
}
