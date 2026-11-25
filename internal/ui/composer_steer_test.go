package ui

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	agentsession "zcode-go/internal/agent/session"
	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/types"
	"zcode-go/internal/session"
)

type mockSteerRunner struct {
	steeredMsg types.ModelMessageContent
	isSteered  bool
}

func (m *mockSteerRunner) ExecuteTurnWithContent(ctx context.Context, content types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	return history, nil
}
func (m *mockSteerRunner) TurnAddedMessages() []types.ModelMessage     { return nil }
func (m *mockSteerRunner) TurnCompactBoundary() *types.CompactBoundary { return nil }
func (m *mockSteerRunner) Steer(content types.ModelMessageContent) error {
	m.isSteered = true
	m.steeredMsg = content
	return nil
}
func (m *mockSteerRunner) LastTurnDetail(status types.TurnUsageStatus) types.TurnUsageRecord {
	return types.TurnUsageRecord{}
}
func (m *mockSteerRunner) LastTurnUsage() types.TokenUsage { return types.TokenUsage{} }
func (m *mockSteerRunner) LastPromptTokens() int           { return 0 }
func (m *mockSteerRunner) LastContextBreakdown() types.ContextBreakdown {
	return types.ContextBreakdown{}
}
func (m *mockSteerRunner) SetModel(loop.ModelClient)                            {}
func (m *mockSteerRunner) SetModelInfo(p, mName string)                         {}
func (m *mockSteerRunner) UpdateOptions(func(*loop.TurnLoopOptions))            {}
func (m *mockSteerRunner) SetMemory(loop.MemoryRetriever, loop.MemoryExtractor) {}
func (m *mockSteerRunner) HasMemory() bool                                      { return false }
func (m *mockSteerRunner) ModelIdentity() (string, string)                      { return "", "" }
func (m *mockSteerRunner) ResetMachine()                                        {}

var _ agentsession.TurnRunner = (*mockSteerRunner)(nil)

// TestComposerSteerOrStopButtons 验证流式运行时有内容和无内容时的按钮状态
func TestComposerSteerOrStopButtons(t *testing.T) {
	runner := &mockSteerRunner{}
	app := NewChatApp(runner, nil, nil, nil)
	sess := &session.Session{ID: "sess_stream_1"}
	app.CurrentSession = sess
	app.RunningSessionID = sess.ID

	// 模拟 seat 正在运行
	seat, _ := app.Seats.Seat(sess.ID)
	_, _ = seat.Submit(agentsession.Submission{SessionID: sess.ID})
	seat.SetActiveRunner(runner)

	if !app.isStreamingLocked() {
		t.Fatal("expected session to be in streaming state")
	}

	// 1. 输入框无内容：应渲染单一 Stop 按钮
	app.Input = ""
	tt1 := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt1.Frame()
	if _, ok := tt1.Find("Stop"); !ok {
		t.Errorf("expected Stop button when input is empty during streaming")
	}

	// 2. 输入框有内容：应同时渲染 Stop Turn 与 Steer or Queue 按钮
	app.Input = "改变方向，优先修复单元测试"
	tt2 := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt2.Frame()
	if _, ok := tt2.Find("Stop Turn"); !ok {
		t.Errorf("expected Stop Turn button when input is present during streaming")
	}
	if _, ok := tt2.Find("Steer or Queue"); !ok {
		t.Errorf("expected Steer or Queue button when input is present during streaming")
	}

	// 3. 提交引导消息，确认 runner.Steer 收到且界面追加用户消息
	app.SubmitSteerOrPrompt("改变方向，优先修复单元测试")
	if !runner.isSteered {
		t.Fatal("expected runner.Steer to be called")
	}
	if runner.steeredMsg.PlainText() != "改变方向，优先修复单元测试" {
		t.Fatalf("unexpected steered message: %s", runner.steeredMsg.PlainText())
	}
	if len(app.Messages) == 0 || app.Messages[len(app.Messages)-1].Text != "改变方向，优先修复单元测试" {
		t.Fatal("expected steered user message to be appended to Messages list")
	}
}
