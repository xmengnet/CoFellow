package subagent

import (
	"strings"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// fakeRecorder 记录落盘调用的顺序与内容，用来验证生命周期语义。
type fakeRecorder struct {
	mu        sync.Mutex
	started   []SubagentSessionInfo
	appended  [][]types.ModelMessage
	finished  int
	sessionID string
	startErr  error
}

func (r *fakeRecorder) Start(info SubagentSessionInfo) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.started = append(r.started, info)
	if r.startErr != nil {
		return "", r.startErr
	}
	if r.sessionID == "" {
		r.sessionID = "sess_sub_1"
	}
	return r.sessionID, nil
}

func (r *fakeRecorder) Append(sessionID string, messages []types.ModelMessage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.appended = append(r.appended, append([]types.ModelMessage(nil), messages...))
	return nil
}

func (r *fakeRecorder) Finish(sessionID string, status SubagentStatus, messages []types.ModelMessage, report, errText string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.finished++
	return nil
}

func (r *fakeRecorder) snapshot() (int, int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.started), len(r.appended), r.finished
}

// appendedBatches 返回已写入的稳定前缀快照（用于断言内容）。
func (r *fakeRecorder) appendedBatches() [][]types.ModelMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]types.ModelMessage(nil), r.appended...)
}

// TestSubagentTurnSink_MapsEventsToTurnEvents 锁定事件映射的字段口径：
// 客户端靠这些字段渲染工具卡与终态，映射错了会让子会话看起来「只说了话、没干活」。
func TestSubagentTurnSink_MapsEventsToTurnEvents(t *testing.T) {
	var got []types.TurnEvent
	sink := &subagentTurnSink{
		sessionID: "sess_sub",
		seqSink: &types.SeqSink{
			SessionID: "sess_sub",
			OnEvent:   func(ev types.TurnEvent) { got = append(got, ev) },
		},
	}

	sink.emit(SubagentEvent{Kind: EventStarted, AgentID: "agent_1"})
	sink.emit(SubagentEvent{Kind: EventText, AgentID: "agent_1", Text: "正在读取文件"})
	sink.emit(SubagentEvent{Kind: EventToolStart, AgentID: "agent_1", Step: 2, Tool: "read", Input: `{"path":"a.go"}`})
	sink.emit(SubagentEvent{Kind: EventToolEnd, AgentID: "agent_1", Step: 2, Tool: "read", Output: "package a"})
	sink.emit(SubagentEvent{Kind: EventFinished, AgentID: "agent_1", Status: StatusCompleted, Output: "报告"})

	want := []types.EventKind{
		types.EventTurnStarted,
		types.EventText,
		types.EventToolStart,
		types.EventToolEnd,
		types.EventTurnFinished,
	}
	if len(got) != len(want) {
		t.Fatalf("got %d events, want %d: %+v", len(got), len(want), got)
	}
	for i, kind := range want {
		if got[i].Kind != kind {
			t.Errorf("event %d kind = %q, want %q", i, got[i].Kind, kind)
		}
		if got[i].SessionID != "sess_sub" {
			t.Errorf("event %d sessionId = %q, want sess_sub", i, got[i].SessionID)
		}
	}

	// turn.started 与 turn.finished 必须带同一个 TurnID（同一轮），
	// 否则客户端的 Seq 会被重置两次，重放时后半段事件会被当成新轮丢掉。
	if got[0].TurnID == "" || got[0].TurnID != got[4].TurnID {
		t.Errorf("turn id must be stable within a turn: %q vs %q", got[0].TurnID, got[4].TurnID)
	}

	var start types.ToolStartPayload
	if err := got[2].DecodePayload(&start); err != nil {
		t.Fatalf("decode tool.start: %v", err)
	}
	if start.Name != "read" || start.Step != 2 || start.Input == "" || start.CallID == "" {
		t.Errorf("tool.start payload = %+v", start)
	}

	var end types.ToolEndPayload
	if err := got[3].DecodePayload(&end); err != nil {
		t.Fatalf("decode tool.end: %v", err)
	}
	// 关键：start 与 end 的 CallID 必须一致，客户端才能把结果挂回同一张工具卡。
	if end.CallID != start.CallID {
		t.Errorf("tool call id mismatch: start=%q end=%q", start.CallID, end.CallID)
	}
	if end.Output != "package a" {
		t.Errorf("tool.end output = %q", end.Output)
	}
}

// TestSubagentTurnSink_ResumesAsNewTurn 验证 SendMessage 续跑会产生新 TurnID：
// 续跑在子会话里是新一轮对话，客户端据此插入新的用户/助手行。
func TestSubagentTurnSink_ResumesAsNewTurn(t *testing.T) {
	var got []types.TurnEvent
	sink := &subagentTurnSink{
		sessionID: "sess_sub",
		seqSink:   &types.SeqSink{SessionID: "sess_sub", OnEvent: func(ev types.TurnEvent) { got = append(got, ev) }},
	}

	sink.emit(SubagentEvent{Kind: EventStarted, AgentID: "agent_1"})
	sink.emit(SubagentEvent{Kind: EventText, AgentID: "agent_1", Text: "第一轮"})
	sink.emit(SubagentEvent{Kind: EventFinished, AgentID: "agent_1", Status: StatusCompleted})
	sink.emit(SubagentEvent{Kind: EventStarted, AgentID: "agent_1"}) // 续跑
	sink.emit(SubagentEvent{Kind: EventText, AgentID: "agent_1", Text: "第二轮"})

	if len(got) != 5 {
		t.Fatalf("got %d events, want 5", len(got))
	}
	if got[0].TurnID == got[3].TurnID {
		t.Fatalf("resumed run must use a new turn id, both %q", got[0].TurnID)
	}
	// 换轮后 Seq 必须归零重来，否则客户端按 (turnId, seq) 去重会丢事件。
	if got[3].Seq != 1 {
		t.Errorf("new turn must restart seq at 1, got %d", got[3].Seq)
	}
	if !strings.HasSuffix(got[0].TurnID, "#1") || !strings.HasSuffix(got[3].TurnID, "#2") {
		t.Errorf("turn ids should carry the ordinal: %q / %q", got[0].TurnID, got[3].TurnID)
	}
}

// TestSubagentTurnSink_NoSinkIsNoop 验证没有订阅者时不 panic、不丢本地功能。
func TestSubagentTurnSink_NoSinkIsNoop(t *testing.T) {
	sink := &subagentTurnSink{sessionID: "sess_sub"}
	sink.emit(SubagentEvent{Kind: EventText, AgentID: "agent_1", Text: "x"})

	var nilSink *subagentTurnSink
	nilSink.emit(SubagentEvent{Kind: EventText, AgentID: "agent_1", Text: "x"})
}

// TestStablePrefix_DropsDanglingToolCall 锁定落盘边界的核心规则：
// 未闭合的工具调用不能写进子会话，否则下次加载会带着悬空 tool call 请求模型。
func TestStablePrefix_DropsDanglingToolCall(t *testing.T) {
	msgs := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("调研")},
		{
			Role:      types.RoleAssistant,
			ToolCalls: []types.ModelToolCall{{ID: "call_1", Name: "read"}},
		},
	}
	if got, want := types.StablePrefix(msgs), 1; got != want {
		t.Fatalf("StablePrefix = %d, want %d", got, want)
	}

	msgs = append(msgs, types.ModelMessage{Role: types.RoleTool, ToolCallID: "call_1"})
	if got, want := types.StablePrefix(msgs), 3; got != want {
		t.Fatalf("StablePrefix after closing = %d, want %d", got, want)
	}
}

// TestManager_PersistLifecycle 验证 Start/Append/Finish 的调用次序：
// 运行中至少有一次增量写，终态恰好写一次。
func TestManager_PersistLifecycle(t *testing.T) {
	rec := &fakeRecorder{}
	m := &Manager{
		instances: make(map[string]*SubagentInstance),
		specs:     make(map[SubagentType]SubagentSpec),
		turnSinks: make(map[string]*subagentTurnSink),
		recorder:  rec,
	}
	inst := &SubagentInstance{ID: "agent_p1", Status: StatusRunning}
	m.instances[inst.ID] = inst

	if id := m.bindSubagentSession(SubagentSessionInfo{AgentID: inst.ID, SubagentType: TypeExplore}); id != "sess_sub_1" {
		t.Fatalf("bindSubagentSession = %q, want sess_sub_1", id)
	}

	stop := m.startSubagentPersist(inst, func() []types.ModelMessage {
		inst.mu.RLock()
		defer inst.mu.RUnlock()
		return append([]types.ModelMessage(nil), inst.History...)
	})
	inst.mu.Lock()
	inst.History = []types.ModelMessage{{Role: types.RoleUser, Content: types.NewTextContent("任务")}}
	inst.mu.Unlock()
	// 直接把节奏缩短不现实（常量），这里只验证 stop 之后终态写一定发生。
	stop()

	m.finishSubagentSession(inst.ID, inst, StatusCompleted, inst.History, "报告", "")

	starts, _, finishes := rec.snapshot()
	if starts != 1 {
		t.Errorf("Start called %d times, want 1", starts)
	}
	if finishes != 1 {
		t.Errorf("Finish called %d times, want 1", finishes)
	}
	// 间隔 3s 内 stop，不保证有 Append；但只要发生过，就必须是稳定前缀。
	for _, batch := range rec.appendedBatches() {
		if types.StablePrefix(batch) != len(batch) {
			t.Errorf("append must only carry stable prefix: %+v", batch)
		}
	}
}

// TestSubagentInstance_LiveSnapshotKeepsPromptAndTrimsDangling 是运行中落盘
// 数据源的回归：快照必须包含「system + 本轮 prompt + 已产生消息」，而不是
// ExecuteTurn 返回前恒为 [system] 的 inst.History；悬空工具调用仍由
// StablePrefix 裁掉。
func TestSubagentInstance_LiveSnapshotKeepsPromptAndTrimsDangling(t *testing.T) {
	inst := &SubagentInstance{
		ID: "agent_live",
		History: []types.ModelMessage{
			{Role: types.RoleSystem, Content: types.NewTextContent("spec")},
		},
	}
	added := []types.ModelMessage{
		{Role: types.RoleAssistant, Content: types.NewTextContent("先读一下"), ToolCalls: []types.ModelToolCall{
			{ID: "call_open", Name: "read"},
		}},
	}
	got := inst.liveSnapshot("调研团队功能", func() []types.ModelMessage { return added })

	if len(got) != 3 {
		t.Fatalf("snapshot len = %d, want 3 (system + prompt + added): %+v", len(got), got)
	}
	if got[0].Role != types.RoleSystem {
		t.Errorf("got[0].Role = %q, want system", got[0].Role)
	}
	if got[1].Role != types.RoleUser || got[1].Content.PlainText() != "调研团队功能" {
		t.Errorf("got[1] = %+v, want the task prompt as a user message", got[1])
	}
	// 悬空工具调用不得落盘：稳定前缀只到 prompt。
	if cut := types.StablePrefix(got); cut != 2 {
		t.Errorf("StablePrefix(snapshot) = %d, want 2 (dangling tool call trimmed)", cut)
	}
}

// TestManager_BindSkipsWhenRecorderFails 验证落盘失败不影响执行：
// 返回空串即视为「这次不可回看」，后续 Append/Finish 都跳过。
func TestManager_BindSkipsWhenRecorderFails(t *testing.T) {
	rec := &fakeRecorder{startErr: errFake}
	m := &Manager{
		instances: make(map[string]*SubagentInstance),
		turnSinks: make(map[string]*subagentTurnSink),
		recorder:  rec,
	}
	if id := m.bindSubagentSession(SubagentSessionInfo{AgentID: "agent_x"}); id != "" {
		t.Fatalf("bindSubagentSession must return empty on recorder error, got %q", id)
	}
	if got := m.subagentSessionID("agent_x"); got != "" {
		t.Fatalf("subagentSessionID = %q, want empty", got)
	}

	// 没有绑定就不应写终态。
	m.finishSubagentSession("agent_x", &SubagentInstance{ID: "agent_x"}, StatusCompleted, nil, "", "")
	if _, _, finishes := rec.snapshot(); finishes != 0 {
		t.Errorf("Finish must not be called without a bound session, got %d", finishes)
	}
}

// TestManager_ObserveForwardsToTurnSink 验证事件镜像接在 observe 一处：
// 新增事件类型无需在多个发射点重复接线。
func TestManager_ObserveForwardsToTurnSink(t *testing.T) {
	var got []types.TurnEvent
	m := &Manager{
		instances: make(map[string]*SubagentInstance),
		turnSinks: map[string]*subagentTurnSink{
			"agent_1": {
				sessionID: "sess_sub",
				seqSink:   &types.SeqSink{SessionID: "sess_sub", OnEvent: func(ev types.TurnEvent) { got = append(got, ev) }},
			},
		},
	}

	m.observe(SubagentEvent{Kind: EventStarted, AgentID: "agent_1"})
	m.observe(SubagentEvent{Kind: EventText, AgentID: "agent_1", Text: "hi"})
	// 未登记的实例不产生子会话事件。
	m.observe(SubagentEvent{Kind: EventText, AgentID: "agent_unknown", Text: "ignored"})

	if len(got) != 2 {
		t.Fatalf("got %d turn events, want 2: %+v", len(got), got)
	}
}

// errFake 是测试用的固定错误。
var errFake = &fakeError{}

type fakeError struct{}

func (e *fakeError) Error() string { return "fake recorder failure" }

// TestSubagentPersistIntervalSane 守住节奏上限：间隔过长会让「实时看输出」
// 名不副实，过短则会造成高频整份重写。
func TestSubagentPersistIntervalSane(t *testing.T) {
	if subagentPersistInterval <= 0 || subagentPersistInterval > 5*time.Second {
		t.Fatalf("persist interval = %v, want (0, 5s]", subagentPersistInterval)
	}
}
