package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// TestSideChatModelTriggerFitsToolbar 守住辅助对话工具栏的模型触发器不溢出：
// 长模型 ID 在窄侧栏里必须随可用宽度截断（省略号），不能撑破触发器压住右侧语音/发送按钮；
// 拖到很窄时收成图标（压缩态），默认宽度仍显示截断后的模型名。
//
// 回归背景：侧栏辅助对话复用了主对话的模型选择器，但压缩态判定被 `targetSessionID == ""`
// 排除，导致长模型名（如 mistral/deepseek-v4-1-flash-1017）在 380~420 宽侧栏里溢出，
// 把后面的语音按钮盖住（用户截图反馈）。
func TestSideChatModelTriggerFitsToolbar(t *testing.T) {
	withTempHome(t)
	cfg := config.DefaultConfig()
	cfg.Voice = config.VoiceConfig{Model: "whisper-1", BaseURL: "https://api.example.com/v1", APIKey: "k"}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	const modelID = "mistral/deepseek-v4-1-flash-1017"

	render := func(paneW float32) (*ui.Tester, *ChatApp) {
		t.Helper()
		app := NewChatApp(nil, nil, nil, nil)
		app.refreshVoiceEnabled()
		app.SidePaneOpen = true
		app.SidePaneWidth = paneW
		app.MenuProviders = []config.ProviderConfig{{
			ID: "mistral", Name: "Mistral", APIKey: "k", BaseURL: "https://example.com",
			Models: []config.ModelSpec{{ID: modelID}},
		}}
		tab := &SidePaneTab{
			ID: SidePaneTabSideChatID("c1"), Kind: SidePaneTabSideChat, Title: "辅助对话 1", Closable: true,
			Data: &SideChatTabData{
				SessionID: "c1", ParentSessionID: "p1",
				SideModelProviderID: "mistral", SideModelID: modelID,
				SideReasoningLevel: "high", SidePermissionMode: "yolo", SideModelMetaLoaded: true,
			},
		}
		app.OpenSidePaneTab(tab)
		tt := ui.NewTesterWith(app.View, 1280, 820, ui.TesterOptions{Dark: true})
		tt.Frame()
		tt.Frame()
		return tt, app
	}

	// 语音按钮在发送按钮左侧 4px 间隔、宽 28；用发送按钮（标签唯一）反推语音左缘。
	voiceLeft := func(tt *ui.Tester) float32 {
		t.Helper()
		send, ok := tt.Find(locales.SideChatSend())
		if !ok {
			t.Fatal("side chat send button not found")
		}
		return send.X - 4 - 28
	}

	// 默认宽度（420）与偏窄（380）：模型名截断显示，右缘不得越过语音按钮。
	for _, paneW := range []float32{380, 420} {
		tt, _ := render(paneW)
		txt, ok := tt.Find(modelID)
		if !ok {
			t.Fatalf("pane %.0f: model name should still show (truncated), but it is hidden", paneW)
		}
		if txt.W >= 190 {
			t.Errorf("pane %.0f: model name not truncated (W=%.1f), it will overflow the toolbar", paneW, txt.W)
		}
		if vl := voiceLeft(tt); txt.X+txt.W > vl+0.5 {
			t.Errorf("pane %.0f: model name right edge %.1f overlaps voice button left edge %.1f", paneW, txt.X+txt.W, vl)
		}
	}

	// 很窄（240）：收成图标（压缩态），模型名不再渲染，语音/发送按钮仍在。
	tt, _ := render(240)
	if _, ok := tt.Find(modelID); ok {
		t.Error("pane 240: model name should collapse to an icon in compact mode")
	}
	if _, ok := tt.Find(locales.SideChatSend()); !ok {
		t.Error("pane 240: send button must stay reachable in compact mode")
	}
	if _, ok := tt.Find(locales.ComposerVoiceInput()); !ok {
		t.Error("pane 240: voice button must stay reachable in compact mode")
	}

	// 宽侧栏（700）：模型名完整显示，不截断。
	tt, _ = render(700)
	txt, ok := tt.Find(modelID)
	if !ok {
		t.Fatal("pane 700: model name not found")
	}
	if txt.W < 190 {
		t.Errorf("pane 700: model name should show in full, got W=%.1f", txt.W)
	}
}
