package ui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

// recordingModel 记录模型实际收到的消息，并返回一句固定正文。
//
// 用它验证「模型看到展开后的技能指令、界面只看到命令原文」这对不变量：
// 只看气泡无法证明展开内容真的发给了模型，只看请求又无法证明气泡被缩短。
type recordingModel struct {
	mu   sync.Mutex
	msgs []types.ModelMessage
}

func (m *recordingModel) Chat(_ context.Context, msgs []types.ModelMessage, _ []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.mu.Lock()
	m.msgs = append([]types.ModelMessage(nil), msgs...)
	m.mu.Unlock()
	return &loop.ModelStepResponse{Text: "done"}, nil
}

// lastUserText 返回最近一次请求里最后一条用户消息的纯文本。
func (m *recordingModel) lastUserText() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.msgs) - 1; i >= 0; i-- {
		// 日期/指令等 synthetic 公告也占 user role，取真实用户输入时跳过。
		if m.msgs[i].Role == types.RoleUser && !m.msgs[i].Synthetic {
			return m.msgs[i].Content.PlainText()
		}
	}
	return ""
}

// newSkillDisplayApp 建一个真正跑内核轮次的 UI 应用（技能/插件目录由用例注入）。
func newSkillDisplayApp(t *testing.T, model *recordingModel) (*ChatApp, session.Store) {
	t.Helper()
	withTempHome(t)

	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	turnLoop := loop.NewTurnLoop(tools.NewRegistry(), model, loop.TurnLoopOptions{MaxSteps: 2})
	app := NewChatApp(turnLoop, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	return app, store
}

// waitTurnIdle 等待提交的轮次跑完（SubmitPrompt 是异步的）。
func waitTurnIdle(t *testing.T, app *ChatApp) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		hasSession := app.CurrentSession != nil
		app.mu.Unlock()
		if hasSession && !app.IsStreamingSnapshot() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("turn did not finish in time")
}

// TestSkillSubmitKeepsShorthandInBubble 技能展开只发生在模型输入上：
// 用户气泡、标题与落盘历史里的展示文本都必须是 `/review check auth`。
func TestSkillSubmitKeepsShorthandInBubble(t *testing.T) {
	model := &recordingModel{}
	app, store := newSkillDisplayApp(t, model)
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{{
			Name:        "review",
			Description: "审查当前改动",
			Path:        "/skills/review/SKILL.md",
			Content:     "do review carefully",
		}}
	}

	app.SubmitPrompt("/review check auth")
	waitTurnIdle(t, app)

	const shorthand = "/review check auth"

	app.mu.Lock()
	bubble := app.Messages[0].Text
	title := ""
	var sessID string
	if app.CurrentSession != nil {
		title = app.CurrentSession.Title
		sessID = app.CurrentSession.ID
	}
	app.mu.Unlock()

	if bubble != shorthand {
		t.Fatalf("live bubble = %q, want %q", bubble, shorthand)
	}
	if title != shorthand {
		t.Fatalf("session title = %q, want %q", title, shorthand)
	}

	// 模型必须拿到展开后的技能正文与参数。
	got := model.lastUserText()
	if !strings.Contains(got, "do review carefully") || !strings.Contains(got, "check auth") {
		t.Fatalf("model did not receive the expanded skill prompt: %q", got)
	}

	// 落盘：Content 仍是模型内容，DisplayText 记住命令原文。
	loaded, err := store.LoadSession(sessID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.Messages) == 0 || loaded.Messages[0].Role != types.RoleUser {
		t.Fatalf("persisted messages = %+v, want a leading user message", loaded.Messages)
	}
	if !strings.Contains(loaded.Messages[0].Content.PlainText(), "do review carefully") {
		t.Fatalf("persisted content lost the expanded skill: %q", loaded.Messages[0].Content.PlainText())
	}
	if loaded.Messages[0].DisplayText != shorthand {
		t.Fatalf("persisted DisplayText = %q, want %q", loaded.Messages[0].DisplayText, shorthand)
	}

	// 切走再切回来：气泡仍显示命令原文，而不是整份技能正文。
	app.SelectSession(sessID)
	if len(app.Messages) == 0 {
		t.Fatal("no messages after re-activating the session")
	}
	if got := app.Messages[0].Text; got != shorthand {
		t.Fatalf("bubble after reload = %q, want %q", got, shorthand)
	}
}

// TestSlashPanelEnterKeepsShorthandInBubble 复现用户操作路径：
// `/` 打开面板 → 输入技能名 → 回车选中 → 再回车发送。
// 第一次回车只补全命令；发送后的气泡必须显示 `/review`，不能是技能正文。
func TestSlashPanelEnterKeepsShorthandInBubble(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{{
			Name:        "review",
			Description: "审查当前改动",
			Path:        "/skills/review/SKILL.md",
			Content:     "do review carefully",
		}}
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Type("/")
	tt.Frame()
	tt.Type("review")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Input != "/review " {
		t.Fatalf("first Enter should complete the command, input = %q", app.Input)
	}
	if app.SlashMenuOpen {
		t.Fatal("menu should close after completing the command")
	}

	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	app.mu.Lock()
	defer app.mu.Unlock()
	if len(app.Messages) == 0 {
		t.Fatal("no user message rendered after send")
	}
	if got := app.Messages[0].Text; got != "/review" {
		t.Fatalf("bubble = %q, want /review (expanded skill body must stay out of the bubble)", got)
	}
	if strings.Contains(app.Messages[0].Text, "do review carefully") {
		t.Fatal("bubble leaked the expanded skill body")
	}
}

// TestPluginCommandSubmitKeepsShorthandInBubble 插件命令模板展开后同样只影响
// 模型输入，气泡显示 `/plugin:command args`。
func TestPluginCommandSubmitKeepsShorthandInBubble(t *testing.T) {
	model := &recordingModel{}
	app, store := newSkillDisplayApp(t, model)
	app.PluginCommandCatalog = func() []plugin.ProjectedCommand {
		return []plugin.ProjectedCommand{{
			Name:        "greet",
			FullName:    "demo:greet",
			Description: "打招呼",
			Path:        "/plugins/demo/commands/greet.md",
			Prompt:      "Say hello to $ARGUMENTS",
		}}
	}

	app.SubmitPrompt("/demo:greet bob")
	waitTurnIdle(t, app)

	const shorthand = "/demo:greet bob"
	app.mu.Lock()
	bubble := app.Messages[0].Text
	sessID := ""
	if app.CurrentSession != nil {
		sessID = app.CurrentSession.ID
	}
	app.mu.Unlock()

	if bubble != shorthand {
		t.Fatalf("live bubble = %q, want %q", bubble, shorthand)
	}
	if got := model.lastUserText(); !strings.Contains(got, "Say hello to bob") {
		t.Fatalf("model did not receive the expanded plugin command: %q", got)
	}

	loaded, err := store.LoadSession(sessID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.Messages) == 0 || loaded.Messages[0].DisplayText != shorthand {
		t.Fatalf("persisted DisplayText = %+v, want %q", loaded.Messages, shorthand)
	}
}
