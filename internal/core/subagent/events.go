package subagent

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件定义「子代理执行过程如何被父界面看见」的事件契约（parity spec §10.4）。
//
// 为什么需要：子代理跑在自己的 child loop 里，父轮次只能看到一次 Agent 工具调用的
// 开始与结束。没有事件镜像时，用户在子代理运行期间只看到一张停在 Running 的卡，
// 完全不知道它在读什么文件、跑到第几步。
//
// 线程模型：事件由子代理的执行协程发出，订阅方（UI）必须自行切回 UI 线程。
// Manager 不做合并/丢弃——一轮几十条事件，不值得引入额外队列。

// SubagentEventKind 子代理事件类型
type SubagentEventKind string

const (
	// EventStarted 实例开始执行（含 SendMessage 触发的后续轮次）。
	EventStarted SubagentEventKind = "started"
	// EventText 子代理流式正文增量。
	EventText SubagentEventKind = "text"
	// EventToolStart 子代理开始执行一个工具。
	EventToolStart SubagentEventKind = "tool_start"
	// EventToolEnd 子代理的一个工具执行完成。
	EventToolEnd SubagentEventKind = "tool_end"
	// EventFinished 实例结算（completed / failed / killed）。
	EventFinished SubagentEventKind = "finished"
	// EventSteered 一条引导消息被投递给运行中的实例（运行中 SendMessage）。
	// Text 是投递的正文；它不产生新的轮次，只会在当前轮的下一个模型步生效。
	EventSteered SubagentEventKind = "steered"
)

// SubagentEvent 一条子代理执行事件。
//
// AgentID 是关联键：UI 用它把事件挂到「派生该子代理的那张 Agent 工具卡」。
// ParentCallID 是派生它的父级工具调用 ID，只在 Started 事件里可靠
// （来自 tools.CallIDFromContext，见 internal/tools/call.go）。
type SubagentEvent struct {
	Kind    SubagentEventKind
	AgentID string
	// ParentSessionID 是派生它的父会话；ChildSessionID 是子代理自己的子会话。
	// 两者都由 Manager 在 observe 时补齐，订阅方不需要自己反查。
	ParentSessionID string
	ChildSessionID  string
	ParentCallID    string
	Subagent        SubagentType
	Description     string
	// Step 当前步数（从 1 开始）；只有 tool_start/tool_end 有值。
	Step int
	// MaxSteps 是该规格的步数提醒阈值（不是硬上限）。Started/ToolStart/ToolEnd
	// 会带上它，UI 据此渲染「已跑/阈值」进度；超过阈值后只显示已跑步数。
	MaxSteps int
	// Prompt 是父会话交给子代理的任务描述（只在 EventStarted 时有值）。
	Prompt string
	Text   string
	Tool   string
	Input  string
	Output string
	Err    string
	// Status 在 EventFinished 时是终态。
	Status SubagentStatus
}

// AddSink 注册一个子代理事件订阅者，返回取消函数。
//
// 为什么从「单槽 SetObserver」改成多订阅（kernel-ui-decoupling-spec.md §3）：
// 单槽下后注册者会覆盖先注册者，而分屏/日志/网关一旦同时想观察子代理，
// 就会出现「谁最后接谁生效」的隐式依赖。改为列表后各订阅方互不影响。
//
// 返回的取消函数是幂等的：重复调用只会移除一次。
// 事件串行投递（在锁外按注册顺序逐个调用），保证各订阅方看到的顺序一致。
func (m *Manager) AddSink(fn func(SubagentEvent)) (remove func()) {
	if fn == nil {
		return func() {}
	}
	m.mu.Lock()
	m.observers = append(m.observers, fn)
	idx := len(m.observers) - 1
	m.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			// 按下标置 nil 而不是切片删除：删除会让其它持有者的下标失效。
			if idx < len(m.observers) {
				m.observers[idx] = nil
			}
		})
	}
}

// subagentEventPayload 把内部事件转成对外的可序列化负载。
//
// 只带展示与诊断需要的字段：正文/工具入参可能很大，但父会话的订阅方
// （协议适配层）需要它们才能画出「子代理在干什么」。
func subagentEventPayload(ev SubagentEvent) types.SubagentEventPayload {
	return types.SubagentEventPayload{
		AgentID:        ev.AgentID,
		ChildSessionID: ev.ChildSessionID,
		ParentCallID:   ev.ParentCallID,
		Subagent:       string(ev.Subagent),
		Description:    ev.Description,
		Kind:           string(ev.Kind),
		Prompt:         ev.Prompt,
		Step:           ev.Step,
		MaxSteps:       ev.MaxSteps,
		Text:           ev.Text,
		Tool:           ev.Tool,
		Input:          ev.Input,
		Output:         ev.Output,
		Err:            ev.Err,
		Status:         string(ev.Status),
	}
}

// observe 发布一条事件；没有订阅者时是空操作。
// 在 Manager 锁内做快照后调用，避免订阅方回调时再次进锁造成死锁。
//
// 单个订阅者 panic 被隔离：一条渲染链路的 bug 不能让其它订阅方也失去事件。
//
// 除了本地订阅者，这里还负责把事件镜像成子会话的 TurnEvent（见 turn_events.go）：
// 放在 observe 一处，是因为所有事件（含 SendMessage 续跑、后台完成）都从这里发出，
// 分散到各发射点会漏掉后续新增的事件类型。
func (m *Manager) observe(ev SubagentEvent) {
	m.mu.RLock()
	sinks := make([]func(SubagentEvent), len(m.observers))
	copy(sinks, m.observers)
	turnSink := m.turnSinks[ev.AgentID]
	parentSink := m.parentSinks[ev.AgentID]
	inst := m.instances[ev.AgentID]
	m.mu.RUnlock()

	// 补齐归属字段：订阅方（含协议适配层）不需要自己反查。
	if inst != nil {
		ev.ParentSessionID = inst.ParentSessionID
		// 描述与类型从实例补齐：finished 等事件本身不带它们，
		// 订阅方（协议适配层）需要一致的标题才能把多次更新归到同一个子代理。
		if ev.Description == "" {
			ev.Description = inst.Description
		}
		if ev.Subagent == "" {
			ev.Subagent = inst.Type
		}
	}
	if turnSink != nil {
		ev.ChildSessionID = turnSink.sessionID
	}

	// 镜像到父轮次事件流：子代理进度原本只进子会话，父会话看不到，
	// 协议适配层（ACP 的 subagent_update）也就无法告诉用户「子代理在跑」。
	// 旁路：映射失败不能影响本地订阅者。
	if parentSink != nil {
		func() {
			defer func() { _ = recover() }()
			if raw, err := json.Marshal(subagentEventPayload(ev)); err == nil {
				parentSink.Emit(types.TurnEvent{Kind: types.EventSubagent, Payload: raw})
			}
		}()
	}

	if turnSink != nil {
		// 子会话事件是旁路：映射失败不能影响本地订阅者。
		func() {
			defer func() { _ = recover() }()
			turnSink.emit(ev)
		}()
	}

	for _, fn := range sinks {
		if fn == nil {
			continue
		}
		func() {
			defer func() { _ = recover() }()
			fn(ev)
		}()
	}
}

// OnScopedText 由模型层的 StreamHandler.OnScopedText 调用：
// 把子代理的正文增量转发为事件。scope 即 agent ID。
func (m *Manager) OnScopedText(scope, chunk string) {
	if scope == "" || chunk == "" {
		return
	}
	if inst, ok := m.Get(scope); ok {
		// 流式正文/思考增量也是真实进度：长时间流式输出不该被判成停滞。
		inst.noteProgress()
		inst.appendStreamedText(chunk)
	}
	m.observe(SubagentEvent{Kind: EventText, AgentID: scope, Text: chunk})
}

// InstanceSnapshot 是给 UI / TaskOutput 用的只读实例快照。
// 不直接暴露 *SubagentInstance：调用方拿到指针会绕过 mu 读字段（data race）。
type InstanceSnapshot struct {
	ID          string
	Type        SubagentType
	Description string
	Status      SubagentStatus
	Prompt      string
	FinalReport string
	Error       string
	CreatedAt   string
	FinishedAt  string
	// Steps 已执行步数，仅用于展示。
	Steps int
	// RecentTools 最近几个工具名，新的在前。
	RecentTools []string
	// RecentText 最近的流式正文尾部，供「查看进度」时给出去到哪了的线索。
	RecentText string
	// Usage 是跨续跑累加的用量。
	Usage SubagentUsage
	// LastActivity 是距最后一次真实进度的可读时长（如 "12s"、"3m"）；
	// 停滞排查时判断「它是不是卡住了」的第一手线索。
	LastActivity string
	// WaitingForPermission 表示正在等用户审批（此时空闲不算停滞）。
	WaitingForPermission bool
}

// Snapshot 读取实例的只读快照（内部加锁）。
func (inst *SubagentInstance) Snapshot() InstanceSnapshot {
	inst.mu.RLock()
	defer inst.mu.RUnlock()
	snap := InstanceSnapshot{
		ID:          inst.ID,
		Type:        inst.Type,
		Description: inst.Description,
		Status:      inst.Status,
		Prompt:      inst.Prompt,
		FinalReport: inst.FinalReport,
		Error:       inst.Error,
		CreatedAt:   inst.CreatedAt.Format("15:04:05"),
		Steps:       inst.Steps,
		RecentTools: append([]string(nil), inst.RecentTools...),
		RecentText:  inst.StreamedText,
	}
	if inst.FinishedAt != nil {
		snap.FinishedAt = inst.FinishedAt.Format("15:04:05")
	}
	snap.Usage = inst.Usage
	snap.WaitingForPermission = inst.permissionWaiting
	last := inst.lastProgressAt
	if last.IsZero() {
		last = inst.CreatedAt
	}
	if !last.IsZero() {
		snap.LastActivity = subagentIdleLabel(time.Since(last))
	}
	return snap
}

// subagentIdleLabel 把空闲时长渲染成紧凑的 "45s" / "3m12s" / "2h5m"。
func subagentIdleLabel(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

// maxRecentTools 是「最近工具」保留条数：卡上只显示最近一行，多存几条给侧栏。
const maxRecentTools = 5

// maxStreamedText 是单个实例保留的流式正文上限，避免长跑子代理把快照无限撑大。
const maxStreamedText = 4000

// noteToolActivity 记录步数与最近工具（内部加锁，供事件回调更新）。
func (inst *SubagentInstance) noteToolActivity(step int, name string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if step > inst.Steps {
		inst.Steps = step
	}
	if name == "" {
		return
	}
	inst.RecentTools = append([]string{name}, inst.RecentTools...)
	if len(inst.RecentTools) > maxRecentTools {
		inst.RecentTools = inst.RecentTools[:maxRecentTools]
	}
}

// appendStreamedText 保留最近一段流式正文（尾部），供快照展示。
func (inst *SubagentInstance) appendStreamedText(chunk string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.StreamedText += chunk
	if len(inst.StreamedText) > maxStreamedText {
		inst.StreamedText = inst.StreamedText[len(inst.StreamedText)-maxStreamedText:]
	}
}
