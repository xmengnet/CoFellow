package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

// echoModel 只回一句固定文本，用于验证会话落盘链路。
type echoModel struct{ n int }

func (m *echoModel) Chat(ctx context.Context, msgs []types.ModelMessage, defs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.n++
	return &loop.ModelStepResponse{Text: "pong"}, nil
}

// TestConversationPersistsToSessionStore 验证聊天数据真的落盘：
// 一轮对话结束后，SessionStore 里能重新读到用户与助手消息。
func TestConversationPersistsToSessionStore(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	sessStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	turnLoop := loop.NewTurnLoop(tools.NewRegistry(), &echoModel{}, loop.TurnLoopOptions{MaxSteps: 2})

	app := NewChatApp(turnLoop, sessStore, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	app.SubmitPrompt("ping")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		// IsStreamingSnapshot 内部自带锁，不能再套进 app.mu 里调用（会自锁）。
		app.mu.Lock()
		hasSession := app.CurrentSession != nil
		app.mu.Unlock()
		if !app.IsStreamingSnapshot() && hasSession {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	app.mu.Lock()
	id := app.CurrentSession.ID
	app.mu.Unlock()

	loaded, err := sessStore.LoadSession(id)
	if err != nil {
		t.Fatalf("LoadSession(%s): %v", id, err)
	}
	if len(loaded.Messages) < 2 {
		t.Fatalf("persisted messages = %d, want user + assistant", len(loaded.Messages))
	}
	if loaded.Messages[0].Role != types.RoleUser || loaded.Messages[0].Content.Text != "ping" {
		t.Errorf("first persisted message = %+v, want user ping", loaded.Messages[0])
	}
	last := loaded.Messages[len(loaded.Messages)-1]
	if last.Role != types.RoleAssistant || !strings.Contains(last.Content.Text, "pong") {
		t.Errorf("last persisted message = %+v, want assistant pong", last)
	}
}

// TestSettingsFooterKeepsButtonPosition 保存后按钮位置不能移动：
// 结果反馈改为 Toast，不再在按钮左侧插入文字。
func TestSettingsFooterKeepsButtonPosition(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionModelProvider)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	before, ok := tt.Find("保存并生效")
	if !ok {
		t.Fatal("save button not found")
	}

	app.SaveSettings()
	if len(app.toasts) != 1 {
		t.Errorf("toasts queued after save = %d, want 1", len(app.toasts))
	}
	tt.Frame()

	after, ok := tt.Find("保存并生效")
	if !ok {
		t.Fatal("save button missing after save")
	}
	if before.X != after.X || before.Y != after.Y {
		t.Errorf("save button moved: before=(%v,%v) after=(%v,%v)", before.X, before.Y, after.X, after.Y)
	}
}
