package subagent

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
	// EventFinished 实例结算（completed / failed）。
	EventFinished SubagentEventKind = "finished"
)

// SubagentEvent 一条子代理执行事件。
//
// AgentID 是关联键：UI 用它把事件挂到「派生该子代理的那张 Agent 工具卡」。
// ParentCallID 是派生它的父级工具调用 ID，只在 Started 事件里可靠
// （来自 tools.CallIDFromContext，见 internal/tools/call.go）。
type SubagentEvent struct {
	Kind         SubagentEventKind
	AgentID      string
	ParentCallID string
	Subagent     SubagentType
	Description  string
	// Step 当前步数（从 1 开始）；只有 tool_start/tool_end 有值。
	Step   int
	Text   string
	Tool   string
	Input  string
	Output string
	Err    string
	// Status 在 EventFinished 时是终态。
	Status SubagentStatus
}

// SetObserver 注册子代理事件订阅者。传 nil 表示取消订阅。
// 只允许一个订阅者：父界面是唯一消费方，多订阅者会让事件顺序语义变模糊。
func (m *Manager) SetObserver(fn func(SubagentEvent)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.observer = fn
}

// observe 发布一条事件；未设置订阅者时是空操作。
// 在 Manager 锁内做快照后调用，避免订阅方回调时再次进锁造成死锁。
func (m *Manager) observe(ev SubagentEvent) {
	m.mu.RLock()
	fn := m.observer
	m.mu.RUnlock()
	if fn != nil {
		fn(ev)
	}
}

// OnScopedText 由模型层的 StreamHandler.OnScopedText 调用：
// 把子代理的正文增量转发为事件。scope 即 agent ID。
func (m *Manager) OnScopedText(scope, chunk string) {
	if scope == "" || chunk == "" {
		return
	}
	if inst, ok := m.Get(scope); ok {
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
	return snap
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
