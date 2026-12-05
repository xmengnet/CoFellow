package loop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// flakyStreamModel 前 N 次调用返回「流中途断开」的半截响应 + 错误，
// 之后正常返回。用来验证内核会丢弃半截输出并重发同一请求。
type flakyStreamModel struct {
	mu sync.Mutex
	// failures 依次返回的错误；用完后返回成功。
	failures []error
	// partials 与 failures 一一对应的半截响应（可为 nil）。
	partials []*ModelStepResponse
	// success 最后一次成功响应。
	success *ModelStepResponse
	// seen 记录每次调用看到的历史，用于验证「重发的是同一个请求」。
	seen [][]types.ModelMessage
	// calls 总调用次数。
	calls int
	// emitEvents 为真时，成功那次调用会模拟真实的流式增量
	// （正文分块 emit text.delta），供验证丢弃事件与增量的先后顺序。
	emitEvents bool
}

func (m *flakyStreamModel) Chat(ctx context.Context, messages []types.ModelMessage, _ []tools.ToolMetadata) (*ModelStepResponse, error) {
	m.mu.Lock()
	idx := m.calls
	m.calls++
	m.seen = append(m.seen, append([]types.ModelMessage(nil), messages...))
	emitEvents := m.emitEvents
	m.mu.Unlock()

	if idx < len(m.failures) {
		var partial *ModelStepResponse
		if idx < len(m.partials) {
			partial = m.partials[idx]
		}
		return partial, m.failures[idx]
	}
	if emitEvents {
		// 模拟真实 adapter：正文是分块到达并即时 emit 的。
		for _, chunk := range []string{"新", "内容"} {
			types.EmitTurnEvent(ctx, types.EventText, types.DeltaPayload{Text: chunk})
		}
	}
	if m.success != nil {
		return m.success, nil
	}
	return &ModelStepResponse{Text: "recovered"}, nil
}

func (m *flakyStreamModel) counts() (calls int, seen [][]types.ModelMessage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls, m.seen
}

// captureSink 收集事件，供断言 stream.discarded 的发出顺序与内容。
type captureSink struct {
	mu   sync.Mutex
	evs  []types.TurnEvent
	ctx  context.Context
	once sync.Once
}

func newCaptureSink() *captureSink { return &captureSink{} }

func (s *captureSink) Emit(ev types.TurnEvent) {
	s.mu.Lock()
	s.evs = append(s.evs, ev)
	s.mu.Unlock()
}

func (s *captureSink) events() []types.TurnEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]types.TurnEvent(nil), s.evs...)
}

// kinds 返回事件类型序列，便于断言「discarded 出现在新增量之前」。
func (s *captureSink) kinds() []types.EventKind {
	out := make([]types.EventKind, 0, len(s.evs))
	for _, ev := range s.events() {
		out = append(out, ev.Kind)
	}
	return out
}

func (s *captureSink) countOf(kind types.EventKind) int {
	n := 0
	for _, ev := range s.events() {
		if ev.Kind == kind {
			n++
		}
	}
	return n
}

// TestTurnLoop_StreamRecovery_RetriesPartialFailure 验证流中途断线会被恢复，
// 而不是像改造前那样直接结束整轮。
func TestTurnLoop_StreamRecovery_RetriesPartialFailure(t *testing.T) {
	partial := &ModelStepResponse{Text: "半截输出", Reasoning: "半截思考"}
	networkErr := errors.New("model read stream failed: unexpected EOF")
	m := &flakyStreamModel{
		failures: []error{networkErr, networkErr},
		partials: []*ModelStepResponse{partial, partial},
		success:  &ModelStepResponse{Text: "完整输出"},
	}

	sink := newCaptureSink()
	ctx := types.WithTurnSink(context.Background(), sink)
	reg := tools.NewRegistry()
	tl := NewTurnLoop(reg, m, TurnLoopOptions{MaxSteps: 20, SystemPrompt: "sys"})

	history, err := tl.ExecuteTurn(ctx, "hello", nil)
	if err != nil {
		t.Fatalf("断流应被恢复，实际返回错误: %v", err)
	}

	calls, seen := m.counts()
	if calls != 3 {
		t.Fatalf("模型调用次数 = %d, want 3（两次断流 + 一次成功）", calls)
	}
	// 恢复必须是「重发同一个请求」：三次请求看到的历史完全一致。
	for i := 1; i < len(seen); i++ {
		if len(seen[i]) != len(seen[0]) {
			t.Fatalf("第 %d 次请求历史长度 = %d, want %d（不应追加半截输出）", i+1, len(seen[i]), len(seen[0]))
		}
		for j := range seen[i] {
			if seen[i][j].Content.PlainText() != seen[0][j].Content.PlainText() {
				t.Fatalf("第 %d 次请求的历史与首次不一致（第 %d 条）", i+1, j)
			}
		}
	}
	// 半截输出绝不能留在历史里：唯一一条助手消息应是成功那次。
	for _, msg := range history {
		if msg.Role == types.RoleAssistant && strings.Contains(msg.Content.PlainText(), "半截输出") {
			t.Fatalf("半截输出被写进了历史: %q", msg.Content.PlainText())
		}
	}
	if got := sink.countOf(types.EventStreamDiscarded); got != 2 {
		t.Fatalf("stream.discarded 事件数 = %d, want 2", got)
	}
	// 丢弃事件必须带半截输出的字符数，UI 才能精确撕掉。
	for _, ev := range sink.events() {
		if ev.Kind != types.EventStreamDiscarded {
			continue
		}
		var p types.StreamDiscardedPayload
		if err := ev.DecodePayload(&p); err != nil {
			t.Fatalf("解析 payload 失败: %v", err)
		}
		if p.DiscardedTextChars != len([]rune("半截输出")) {
			t.Fatalf("DiscardedTextChars = %d, want %d", p.DiscardedTextChars, len([]rune("半截输出")))
		}
	}
}

// TestTurnLoop_StreamRecovery_ExhaustsBudget 验证恢复预算耗尽后仍会失败，
// 不会把持续故障变成无限重试。
func TestTurnLoop_StreamRecovery_ExhaustsBudget(t *testing.T) {
	failures := make([]error, streamRecoveryMaxAttempts+2)
	for i := range failures {
		failures[i] = errors.New("stream interrupted")
	}
	m := &flakyStreamModel{failures: failures}

	reg := tools.NewRegistry()
	tl := NewTurnLoop(reg, m, TurnLoopOptions{MaxSteps: 20})

	_, err := tl.ExecuteTurn(context.Background(), "hello", nil)
	if err == nil {
		t.Fatal("恢复预算耗尽后应返回错误")
	}
	calls, _ := m.counts()
	// 首次 + 预算次恢复，之后转致命失败。
	if want := streamRecoveryMaxAttempts + 1; calls != want {
		t.Fatalf("模型调用次数 = %d, want %d", calls, want)
	}
}

// TestTurnLoop_StreamRecovery_DoesNotRetryUserCancel 验证用户主动停止不会被当成抖动重试。
func TestTurnLoop_StreamRecovery_DoesNotRetryUserCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	m := &flakyStreamModel{failures: []error{context.Canceled}}
	reg := tools.NewRegistry()
	tl := NewTurnLoop(reg, m, TurnLoopOptions{MaxSteps: 20})

	cancel()
	_, err := tl.ExecuteTurn(ctx, "hello", nil)
	if err == nil {
		t.Fatal("取消后应返回错误")
	}
	if !errors.Is(err, ErrInterrupted) && !errors.Is(err, context.Canceled) {
		t.Fatalf("错误应保留中断语义, got %v", err)
	}
	calls, _ := m.counts()
	if calls > 1 {
		t.Fatalf("用户取消不应重试，实际调用 %d 次", calls)
	}
}

// TestIsRetryableStreamError 覆盖分类边界：哪些该恢复、哪些该直接失败。
func TestIsRetryableStreamError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"用户取消", context.Canceled, false},
		{"调用方超时", context.DeadlineExceeded, false},
		{"连接层失败", errors.New("model read stream failed: unexpected EOF"), true},
		{"上游失败语义收尾", &types.StreamAbortError{ProviderID: "magpie", FinishReason: "error"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isRetryableStreamError(c.err); got != c.want {
				t.Fatalf("isRetryableStreamError = %v, want %v", got, c.want)
			}
		})
	}
}

// statusErr 是带状态码的假错误，模拟 model.APIError 的结构化接口。
type statusErr struct {
	code int
}

func (e *statusErr) Error() string        { return "api error" }
func (e *statusErr) StatusCodeValue() int { return e.code }

// streamRecoverableErr 模拟 adapter 的 ProviderStreamError/NetworkError：
// 只有它显式声明 true 时才允许恢复。
type streamRecoverableErr struct {
	recoverable bool
	message     string
}

func (e *streamRecoverableErr) Error() string { return e.message }
func (e *streamRecoverableErr) StreamRecoverable() bool {
	return e.recoverable
}

// TestIsRetryableStreamError_HTTPStatus 验证 HTTP 级失败不进入流恢复：
// 401/429/5xx 已在 adapter 层处理过，重开只会把明确失败变成十次无用重试。
// 状态码 0 的未知流内错误也必须 fail-closed：provider 会用它表达循环保护、
// 内容策略、配额终止等业务错误，不能一律当成抖动。
func TestIsRetryableStreamError_HTTPStatus(t *testing.T) {
	for _, code := range []int{400, 401, 429, 500, 502} {
		if isRetryableStreamError(&statusErr{code: code}) {
			t.Fatalf("HTTP %d 不应进入流恢复", code)
		}
	}
	if isRetryableStreamError(&statusErr{code: 0}) {
		t.Fatal("未知 status 0 流内错误必须 fail-closed")
	}
	// 显式声明可恢复（限流/过载/网络）才重试。
	if !isRetryableStreamError(&streamRecoverableErr{recoverable: true, message: "rate limited"}) {
		t.Fatal("显式可恢复的流内错误应当重试")
	}
	// 显式声明不可恢复优先，即使文本里带 timeout 也不能翻案。
	if isRetryableStreamError(&streamRecoverableErr{recoverable: false, message: "provider stopped after timeout"}) {
		t.Fatal("显式不可恢复的流内错误不得被文本兜底翻案")
	}
}

// TestTurnLoop_StreamRecovery_EventOrder 验证 stream.discarded 先于后续增量发出，
// 否则 UI 会先拼上新内容、再撕掉旧尾巴。
func TestTurnLoop_StreamRecovery_EventOrder(t *testing.T) {
	networkErr := errors.New("unexpected EOF")
	m := &flakyStreamModel{
		failures:   []error{networkErr},
		partials:   []*ModelStepResponse{{Text: "旧"}},
		success:    &ModelStepResponse{Text: "新内容"},
		emitEvents: true,
	}
	sink := newCaptureSink()
	ctx := types.WithTurnSink(context.Background(), sink)
	tl := NewTurnLoop(tools.NewRegistry(), m, TurnLoopOptions{MaxSteps: 20})

	if _, err := tl.ExecuteTurn(ctx, "hi", nil); err != nil {
		t.Fatalf("应恢复成功: %v", err)
	}
	kinds := sink.kinds()
	discardedAt := -1
	for i, k := range kinds {
		if k == types.EventStreamDiscarded {
			discardedAt = i
			break
		}
	}
	if discardedAt < 0 {
		t.Fatal("缺少 stream.discarded 事件")
	}
	// 丢弃事件之后才允许出现本步的新正文增量。
	for i := discardedAt + 1; i < len(kinds); i++ {
		if kinds[i] == types.EventText {
			return // 正确：先丢弃再吐新内容
		}
	}
	t.Fatal("stream.discarded 之后没有新的 text.delta，无法验证顺序")
}

// TestStreamRecoveryPayload_Fields 桩住 payload 契约：字段名是协议的一部分，
// 手机端按 JSON key 解析，改名必须同步两端。
func TestStreamRecoveryPayload_Fields(t *testing.T) {
	p := types.StreamDiscardedPayload{
		Step:                    3,
		Attempt:                 2,
		MaxAttempts:             streamRecoveryMaxAttempts,
		DiscardedTextChars:      12,
		DiscardedReasoningChars: 34,
		Reason:                  "read_stream_failed",
	}
	ev := types.TurnEvent{Kind: types.EventStreamDiscarded, At: time.Now()}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("序列化 payload 失败: %v", err)
	}
	ev.Payload = raw
	var back types.StreamDiscardedPayload
	if err := ev.DecodePayload(&back); err != nil {
		t.Fatalf("往返解析失败: %v", err)
	}
	if back != p {
		t.Fatalf("payload 往返不一致: %+v != %+v", back, p)
	}
}

// nonRecoverableStreamErr 模拟 ProviderStreamError 的业务停止分支：
// 显式声明不可恢复，内核必须立刻失败，不能再做 10 次流恢复。
type nonRecoverableStreamErr struct{ message string }

func (e *nonRecoverableStreamErr) Error() string           { return e.message }
func (e *nonRecoverableStreamErr) StreamRecoverable() bool { return false }

// TestTurnLoop_ProviderBusinessStopDoesNotRetry 钉住 fail-closed：
// provider 主动停止（循环保护/内容策略）只调用一次模型，半轮输出标
// Incomplete 留给 UI，不能反复重发同一段上下文。
func TestTurnLoop_ProviderBusinessStopDoesNotRetry(t *testing.T) {
	m := &flakyStreamModel{
		failures: []error{&nonRecoverableStreamErr{message: "provider stopped: repetition loop"}},
		partials: []*ModelStepResponse{{Reasoning: "repeated thought"}},
	}

	tl := NewTurnLoop(tools.NewRegistry(), m, TurnLoopOptions{MaxSteps: 20})
	history, err := tl.ExecuteTurn(context.Background(), "hello", nil)
	if err == nil {
		t.Fatal("provider business stop must fail the turn")
	}
	calls, _ := m.counts()
	if calls != 1 {
		t.Fatalf("model calls = %d, want 1（业务停止不得流恢复）", calls)
	}
	if len(history) == 0 || !history[len(history)-1].Incomplete {
		t.Fatalf("partial assistant should be marked Incomplete: %+v", history)
	}
}
