package buddy

// persona_trigger_test.go：蒸馏必须真的有触发点。
//
// 这条测试存在的理由很直接：dream 包此前就是「有实现、无触发点」的死代码。
// 只验证 DistillPersona 能工作是不够的，必须验证「轮次结束时它会被走到」。

import (
	"context"
	"sync"
	"testing"
	"time"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	memstore "liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/tools"
)

// fakeEventSource 手动脉发事件，避免依赖真实 agent service。
type fakeEventSource struct {
	mu     sync.Mutex
	ch     chan types.TurnEvent
	closed bool
}

func newFakeEventSource() *fakeEventSource {
	return &fakeEventSource{ch: make(chan types.TurnEvent, 8)}
}

func (f *fakeEventSource) SubscribeTurnEvents() (<-chan types.TurnEvent, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ch, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.closed {
			close(f.ch)
			f.closed = true
		}
	}
}

func (f *fakeEventSource) emit(ev types.TurnEvent) { f.ch <- ev }

// recordingModel 记录是否被调用。
type recordingModel struct {
	mu    sync.Mutex
	calls int
	reply string
}

func (m *recordingModel) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.mu.Lock()
	m.calls++
	m.mu.Unlock()
	reply := m.reply
	if reply == "" {
		reply = "## 沟通偏好\n- 使用中文"
	}
	return &loop.ModelStepResponse{Text: reply}, nil
}

func (m *recordingModel) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

func waitForPersona(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for: %s", msg)
}

// 伙伴主会话的终态事件必须触发蒸馏。
func TestPersonaTrigger_CanonicalTurnFinishedDistills(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "小O"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	home := OpenHome(profile.ID)
	if err := home.Ensure("小O"); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	st, err := memstore.NewMemoryStore(config.ProjectMemoryDir(memstore.ComputeProjectHash(home.Workspace)))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	if err := st.SaveMemory(&memstore.MemoryEntry{Name: "u", Type: memstore.TypeUser, Content: "用中文"}); err != nil {
		t.Fatalf("save: %v", err)
	}

	model := &recordingModel{}
	src := newFakeEventSource()
	trigger := NewPersonaTrigger(env.svc, src, func() loop.ModelClient { return model })
	trigger.Start()
	t.Cleanup(trigger.Stop)

	src.emit(types.TurnEvent{Kind: types.EventTurnFinished, SessionID: profile.CanonicalSessionID})

	waitForPersona(t, func() bool { return model.callCount() > 0 }, "distillation to run")
	waitForPersona(t, func() bool {
		got, _ := home.UserProfile()
		return got != ""
	}, "USER.md to be written")
}

// 非伙伴会话的终态不该触发任何模型调用。
func TestPersonaTrigger_IgnoresUnrelatedSession(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	if _, err := env.svc.Create(ctx, CreateInput{DisplayName: "小O"}); err != nil {
		t.Fatalf("create: %v", err)
	}

	model := &recordingModel{}
	src := newFakeEventSource()
	trigger := NewPersonaTrigger(env.svc, src, func() loop.ModelClient { return model })
	trigger.Start()
	t.Cleanup(trigger.Stop)

	src.emit(types.TurnEvent{Kind: types.EventTurnFinished, SessionID: "sess_not_a_buddy"})
	time.Sleep(80 * time.Millisecond)

	if model.callCount() != 0 {
		t.Fatalf("unrelated session must not trigger distillation, got %d calls", model.callCount())
	}
}

// 中途事件（非终态）不触发。
func TestPersonaTrigger_IgnoresNonTerminalEvents(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "小O"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	home := OpenHome(profile.ID)
	_ = home.Ensure("小O")

	model := &recordingModel{}
	src := newFakeEventSource()
	trigger := NewPersonaTrigger(env.svc, src, func() loop.ModelClient { return model })
	trigger.Start()
	t.Cleanup(trigger.Stop)

	src.emit(types.TurnEvent{Kind: types.EventToolStart, SessionID: profile.CanonicalSessionID})
	time.Sleep(80 * time.Millisecond)

	if model.callCount() != 0 {
		t.Fatal("non-terminal events must not trigger distillation")
	}
}

// 模型不可用时要静默跳过，不能 panic 也不能反复重试。
func TestPersonaTrigger_NilModelIsSilent(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "小O"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	src := newFakeEventSource()
	trigger := NewPersonaTrigger(env.svc, src, func() loop.ModelClient { return nil })
	trigger.Start()
	t.Cleanup(trigger.Stop)

	src.emit(types.TurnEvent{Kind: types.EventTurnFinished, SessionID: profile.CanonicalSessionID})
	time.Sleep(80 * time.Millisecond) // 不 panic 即通过
}

func TestPersonaTrigger_StopIsIdempotent(t *testing.T) {
	src := newFakeEventSource()
	trigger := NewPersonaTrigger(&Service{}, src, func() loop.ModelClient { return nil })
	trigger.Start()
	trigger.Stop()
	trigger.Stop() // 不应 panic
}

// NewServiceTurnSource 必须能接上真实的 agent service：这是整条链路里
// 最容易悄悄断掉的一环（类型断言失败会静默返回 nil，蒸馏就永远不跑）。
// 用真实 agent service 验证订阅函数能拿到事件流：宿主接线最容易在这里写错。
func TestNewServiceTurnSource_WorksWithRealService(t *testing.T) {
	agentSvc := agentservice.New(agentservice.Deps{})
	src := NewServiceTurnSource(func() (<-chan types.TurnEvent, func()) {
		stream := agentSvc.SubscribeNotable()
		return stream.C(), stream.Close
	})
	if src == nil {
		t.Fatal("nil source")
	}
	ch, cancel := src.SubscribeTurnEvents()
	if ch == nil {
		t.Fatal("nil event channel")
	}
	cancel()
}

func TestNewServiceTurnSource_NilFunctionYieldsNil(t *testing.T) {
	if src := NewServiceTurnSource(nil); src != nil {
		t.Fatal("nil subscribe func must yield nil so callers can skip")
	}
}
