package main

import (
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tui"
)

// TUI 与内核之间的桥接层。
//
// 内核通过 `service.Subscribe` 发出 `types.TurnEvent` 流；本层把事件
// 翻译成组件树上的操作（追加正文、开工具卡、结算工具卡）。
//
// 线程模型：事件回调来自内核的 goroutine，App 的渲染在另一个 goroutine。
// App 内部用互斥锁保护状态，RequestRender 只发信号不直接写终端——
// 直接写会让两帧交错，出现半截转义序列。
//
// 工具卡的 CallID → *ToolCard 映射必须保留到本轮结束：tool.start 与
// tool.end 是两条独立事件，中间可能穿插其它工具的开始/结束。

// turnBridge 承接一轮的事件渲染。
type turnBridge struct {
	app *tui.App

	mu sync.Mutex
	// tools 按 CallID 索引运行中的工具卡。
	tools map[string]*tui.ToolCard
	// assistantStarted/thinkingStarted 记录本轮是否已经开过总结块，
	// 避免每个增量都新建组件。
	assistantStarted bool
	thinkingStarted  bool
	// turnStart 是本轮开始时间（状态栏与耗时展示用）。
	turnStart time.Time
	// onInteraction 把审批/提问/方案事件转成浮层。
	// 为 nil 时忽略交互事件（单测与无头场景）。
	onInteraction func(kind tui.OverlayKind, payload any)
}

func newTurnBridge(app *tui.App) *turnBridge {
	return &turnBridge{
		app:       app,
		tools:     make(map[string]*tui.ToolCard),
		turnStart: time.Now(),
	}
}

// Reset 在一轮开始时清掉上一轮的临时状态。
func (b *turnBridge) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tools = make(map[string]*tui.ToolCard)
	b.assistantStarted = false
	b.thinkingStarted = false
	b.turnStart = time.Now()
}

// Handle 把一条事件翻译成 UI 操作。
//
// 未知事件一律忽略：内核会不断新增事件类型（重试、引用、子代理…），
// UI 不该因为不认识某个事件就报错或崩掉。
func (b *turnBridge) Handle(ev types.TurnEvent) {
	switch ev.Kind {
	case types.EventText:
		var p types.DeltaPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		b.mu.Lock()
		if !b.assistantStarted {
			b.assistantStarted = true
			b.app.BeginAssistant()
		}
		b.mu.Unlock()
		b.app.AppendAssistant(p.Text)

	case types.EventReasoning:
		var p types.DeltaPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		b.mu.Lock()
		if !b.thinkingStarted {
			b.thinkingStarted = true
			b.app.BeginThinking()
		}
		b.mu.Unlock()
		b.app.AppendThinking(p.Text)

	case types.EventToolStart:
		var p types.ToolStartPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		// 思考块在工具调用开始时结束：模型已经决定动手了。
		b.mu.Lock()
		hadThinking := b.thinkingStarted
		b.thinkingStarted = false
		b.mu.Unlock()
		if hadThinking {
			b.app.EndThinking()
		}
		card := b.app.StartTool(p.Name, p.Input)
		b.mu.Lock()
		if p.CallID != "" {
			b.tools[p.CallID] = card
		}
		b.mu.Unlock()

	case types.EventToolEnd:
		var p types.ToolEndPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		b.mu.Lock()
		card := b.tools[p.CallID]
		delete(b.tools, p.CallID)
		b.mu.Unlock()
		if card == nil {
			// 对不上的结算：可能是上一轮遗留或事件缺失。
			// 不新建卡片——凭空多一张「已完成但没开始过」的卡会让人困惑。
			return
		}
		b.app.SettleTool(card, p.Output, p.Err != "", time.Duration(p.DurationMs)*time.Millisecond)

	case types.EventPermissionAsked:
		var p types.PermissionAskedPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		if b.onInteraction == nil {
			return
		}
		b.onInteraction(tui.OverlayPermission, &tui.PermissionAskedView{
			RequestID: p.RequestID,
			ToolName:  p.ToolName,
			Risk:      p.Risk,
			Reason:    p.Reason,
			Input:     p.Input,
		})

	case types.EventQuestionAsked:
		var p types.QuestionAskedPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		if b.onInteraction == nil {
			return
		}
		view := &tui.QuestionAskedView{RequestID: p.RequestID}
		for _, q := range p.Questions {
			item := tui.QuestionItem{
				Header:      q.Header,
				Question:    q.Question,
				MultiSelect: q.MultiSelect,
			}
			for _, o := range q.Options {
				item.Options = append(item.Options, tui.QuestionOptionItem{
					Label:       o.Label,
					Description: o.Description,
				})
			}
			view.Questions = append(view.Questions, item)
		}
		b.onInteraction(tui.OverlayQuestion, view)

	case types.EventPlanApprovalAsked:
		var p types.PlanApprovalAskedPayload
		if ev.DecodePayload(&p) != nil {
			return
		}
		if b.onInteraction == nil {
			return
		}
		view := &tui.PlanApprovalView{RequestID: p.RequestID, Plan: p.Plan}
		for _, ap := range p.AllowedPrompts {
			view.AllowedPrompts = append(view.AllowedPrompts, tui.AllowedPromptItem{
				Tool: ap.Tool, Prompt: ap.Prompt,
			})
		}
		b.onInteraction(tui.OverlayPlanApproval, view)

	case types.EventTurnFinished:
		var p types.TurnFinishedPayload
		b.mu.Lock()
		b.assistantStarted = false
		b.thinkingStarted = false
		remaining := b.tools
		b.tools = make(map[string]*tui.ToolCard)
		b.mu.Unlock()
		b.app.EndThinking()

		// 轮次结束时仍标记为运行中的工具卡：说明结算事件丢了。
		// 统一标成失败并写明原因，而不是让它们永远转圈。
		for _, card := range remaining {
			b.app.SettleTool(card, "[未收到结算事件]", true, 0)
		}

		if ev.DecodePayload(&p) == nil && p.ErrMessage != "" {
			title := p.ErrTitle
			if title == "" {
				title = "执行异常"
			}
			detail := p.ErrDetail
			if detail == "" {
				detail = p.ErrMessage
			}
			b.app.AppendAssistant("\n" + tui.FgRed + "❌ " + title + ": " + detail + tui.Reset)
		}
		b.app.SetState(tui.StateIdle)
		b.app.SetStatus("")
	}
}

// toolInputSummary 把工具入参压成一行摘要（过长的 JSON 截断）。
//
// 工具卡只显示一行，完整参数由 Ctrl+O 展开。
func toolInputSummary(input string) string {
	flat := strings.Join(strings.Fields(input), " ")
	if flat == "" {
		return ""
	}
	return tui.Truncate(flat, 100)
}
