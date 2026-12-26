package ui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/locales"
)

// TestAskInSideChat_ReusesOnlyActiveSideChatTab 对齐原版 getActiveSelectionSideChatTab：
// 选区提问只复用「当前激活且属于当前主会话」的辅助对话页签；激活的是普通页签或别的辅助对话时不回落到旧 tab。
func TestAskInSideChat_ReusesOnlyActiveSideChatTab(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "parent1"}
	t1 := &SidePaneTab{
		ID: SidePaneTabSideChatID("c1"), Kind: SidePaneTabSideChat, Closable: true,
		Data: &SideChatTabData{SessionID: "c1", ParentSessionID: "parent1"},
	}
	t2 := &SidePaneTab{
		ID: SidePaneTabSideChatID("c2"), Kind: SidePaneTabSideChat, Closable: true,
		Data: &SideChatTabData{SessionID: "c2", ParentSessionID: "parent1"},
	}
	app.SidePaneTabs = []*SidePaneTab{t1, t2}

	// 激活的是 t2：引用进 t2，不会落进 t1。
	app.ActiveSidePaneTabID = t2.ID
	app.askInSideChatWithQuote(nil, "引用片段 A")
	if len(t1.Data.(*SideChatTabData).Quotes) != 0 {
		t.Errorf("inactive side chat t1 must not receive quote")
	}
	if got := len(t2.Data.(*SideChatTabData).Quotes); got != 1 {
		t.Fatalf("expected active side chat t2 to get 1 quote, got %d", got)
	}

	// 激活的是审查页签（非辅助对话）：currentSideChatTab 应返回 nil（交给调用方新建），
	// 而不是把引用塞回 t1 或 t2。
	review := &SidePaneTab{ID: "changes", Kind: SidePaneTabChanges}
	app.SidePaneTabs = append(app.SidePaneTabs, review)
	app.ActiveSidePaneTabID = review.ID
	if got := app.currentSideChatTab(); got != nil {
		t.Errorf("expected nil when active tab is not a side chat, got %v", got.ID)
	}

	// 激活的是另一个主会话的辅助对话：也不复用。
	app.CurrentSession = &session.Session{ID: "parent2"}
	app.ActiveSidePaneTabID = t1.ID
	if got := app.currentSideChatTab(); got != nil {
		t.Errorf("expected nil when active side chat belongs to another parent, got %v", got.ID)
	}
}

// TestAskInSideChat_StashesQuoteWithoutPollutingInput 引用挂进 Quotes 胶囊列表，输入框保持干净。
func TestAskInSideChat_StashesQuoteWithoutPollutingInput(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "p1"}
	tab := &SidePaneTab{
		ID: SidePaneTabSideChatID("c1"), Kind: SidePaneTabSideChat, Closable: true,
		Data: &SideChatTabData{SessionID: "c1", ParentSessionID: "p1", Input: "我正在写的问题"},
	}
	app.SidePaneTabs = []*SidePaneTab{tab}
	app.ActiveSidePaneTabID = tab.ID

	msg := &ChatMessageItem{Role: types.RoleAssistant}
	app.askInSideChatWithQuote(msg, "未提交 commit。")
	data := tab.Data.(*SideChatTabData)
	if data.Input != "我正在写的问题" {
		t.Errorf("quote must not overwrite or pollute input draft, got %q", data.Input)
	}
	if len(data.Quotes) != 1 || !strings.Contains(data.Quotes[0].Text, "未提交 commit。") {
		t.Fatalf("expected 1 stashed quote, got %+v", data.Quotes)
	}
	if !data.FocusInput {
		t.Errorf("expected input to be focused after adding quote")
	}
}

// TestSubmitSideChatPrompt_SendsQuoteInContentAndCleanDisplayText 发送时引用拼给模型 Content，
// DisplayText 只含用户问题。
func TestSubmitSideChatPrompt_SendsQuoteInContentAndCleanDisplayText(t *testing.T) {
	content, display := composeSideChatSubmission(
		[]SideChatQuote{{RoleLabel: "助手回复", Text: "未提交 commit。"}},
		"  这段需要现在提交吗？  ",
	)
	if display != "这段需要现在提交吗？" {
		t.Errorf("display text = %q, want clean question", display)
	}
	if !strings.Contains(content, "未提交 commit。") || !strings.Contains(content, "这段需要现在提交吗？") {
		t.Errorf("model content must include quote block and question, got:\n%s", content)
	}
	if strings.Contains(display, ">") || strings.Contains(display, "引用自") {
		t.Errorf("display text must not contain raw markdown quote header, got %q", display)
	}

	// 只有引用没有问题时也可发送（display 回退引用摘要）。
	c2, d2 := composeSideChatSubmission([]SideChatQuote{{RoleLabel: "助手回复", Text: "未提交 commit。"}}, "   ")
	if strings.TrimSpace(c2) == "" || strings.TrimSpace(d2) == "" {
		t.Errorf("quote-only submission must not produce empty content/display: %q / %q", c2, d2)
	}
}

// TestHydrateSideChatQuotes_RestoresQuoteChipsFromContent 历史回读时把 Content 里的引用块还原为胶囊，
// 用户气泡正文仍显示干净的 DisplayText。
func TestHydrateSideChatQuotes_RestoresQuoteChipsFromContent(t *testing.T) {
	full, display := composeSideChatSubmission(
		[]SideChatQuote{{RoleLabel: "助手回复", Text: "第一行\n第二行"}},
		"这个改动有风险吗？",
	)
	history := []types.ModelMessage{{
		Role:        types.RoleUser,
		Content:     types.NewTextContent(full),
		DisplayText: display,
	}}
	msgs := hydrateMessages(history, hydrateOptions{})
	quotes := extractSideChatQuotesFromHistory(history[0], msgs[0].Text)
	if len(quotes) != 1 || !strings.Contains(quotes[0].Text, "第一行") || !strings.Contains(quotes[0].Text, "第二行") {
		t.Fatalf("expected restored quote chip from history, got %+v", quotes)
	}
}

// TestApplySideChatModelSelection_OnlyTouchesChildSession 辅助对话切模型/思考档位只写 child 会话，
// 不污染主会话与全局默认模型。
func TestApplySideChatModelSelection_OnlyTouchesChildSession(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.SessionStore = store

	child, err := store.CreateSession("/tmp/ws", "辅助对话 1")
	if err != nil {
		t.Fatal(err)
	}
	parent, err := store.CreateSession("/tmp/ws", "主会话")
	if err != nil {
		t.Fatal(err)
	}
	parent.ProviderID = "magpie"
	parent.ModelID = "parent-model"
	parent.ReasoningLevel = "high"
	if err := store.SaveSession(parent); err != nil {
		t.Fatal(err)
	}

	err = app.applySideChatModelSelection(child.ID, "magpie", "child-model", "low")
	if err != nil {
		t.Fatalf("applySideChatModelSelection: %v", err)
	}

	gotChild, err := store.LoadSession(child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotChild.ProviderID != "magpie" || gotChild.ModelID != "child-model" || gotChild.ReasoningLevel != "low" {
		t.Errorf("child model not updated: %+v", gotChild)
	}
	gotParent, _ := store.LoadSession(parent.ID)
	if gotParent.ModelID != "parent-model" || gotParent.ReasoningLevel != "high" {
		t.Errorf("parent model must not change when side chat model changes: %+v", gotParent)
	}
}

// TestApplySideChatPermissionMode_OnlyTouchesChildSession 权限档位同样只作用于 child。
func TestApplySideChatPermissionMode_OnlyTouchesChildSession(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.SessionStore = store
	app.PermissionMode = "guarded"

	child, err := store.CreateSession("/tmp/ws", "辅助对话")
	if err != nil {
		t.Fatal(err)
	}
	child.PermissionMode = "guarded"
	_ = store.SaveSession(child)

	notifiedSession, notifiedMode := "", ""
	app.OnSessionPermissionModeChanged = func(sid, mode string) {
		notifiedSession, notifiedMode = sid, mode
	}

	app.applySideChatPermissionMode(child.ID, "build")

	gotChild, _ := store.LoadSession(child.ID)
	if gotChild.PermissionMode != "build" {
		t.Errorf("child permission mode = %q, want build", gotChild.PermissionMode)
	}
	if app.PermissionMode != "guarded" {
		t.Errorf("main permission mode must stay guarded, got %q", app.PermissionMode)
	}
	if notifiedSession != child.ID || notifiedMode != "build" {
		t.Errorf("expected OnSessionPermissionModeChanged(child, build), got (%q, %q)", notifiedSession, notifiedMode)
	}
}

// TestSideChatComposerLayoutSnapshots 导出辅助对话在窄/中/宽侧栏下的真实渲染图，并断言没有旧横幅文案。
func TestSideChatComposerLayoutSnapshots(t *testing.T) {
	withTempHome(t)
	for _, tc := range []struct {
		name  string
		paneW float32
		dark  bool
	}{
		{"narrow_240_light", SidePaneMinWidth, false},
		{"medium_400_dark", 400, true},
		{"wide_520_light", 520, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := NewChatApp(nil, nil, nil, nil)
			app.SidePaneOpen = true
			app.SidePaneWidth = tc.paneW
			tab := &SidePaneTab{
				ID: SidePaneTabSideChatID("sess_sc_parity"), Kind: SidePaneTabSideChat, Title: "辅助对话 1", Closable: true,
				Data: &SideChatTabData{
					SessionID:           "sess_sc_parity",
					ParentSessionID:     "sess_parent",
					Input:               "这里要一起提交吗？",
					SideModelProviderID: "magpie",
					SideModelID:         "claude-4-6",
					SideReasoningLevel:  "high",
					SidePermissionMode:  "build",
					Quotes: []SideChatQuote{
						{RoleLabel: "助手回复", Text: "未提交 commit。"},
						{RoleLabel: "助手回复", Text: "当前工作区还有两个文件处于未暂存状态，建议在提交前运行一次单元测试。"},
					},
					Messages: []*ChatMessageItem{
						{ID: 1, Role: types.RoleUser, Text: "刚才那个测试失败是什么原因？", Done: true},
						{ID: 2, Role: types.RoleAssistant, Text: "是侧栏缓存的键没有按会话隔离，切回旧会话时读到了前一个会话的快照。", Done: true},
						{ID: 3, Role: types.RoleUser, Text: "修好了吗？", Done: true, SideChatQuotes: []SideChatQuote{{RoleLabel: "助手回复", Text: "未提交 commit。"}}},
						{ID: 4, Role: types.RoleAssistant, Text: "已经修好了，并且补了跨会话隔离的单元测试。", Done: true},
					},
				},
			}
			app.OpenSidePaneTab(tab)

			tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: tc.dark})
			tt.Frame()
			joined := strings.Join(tt.Texts(), "\n")
			if strings.Contains(joined, "继承主对话历史作为背景") || strings.Contains(joined, "还没有消息") {
				t.Errorf("legacy header/empty banner must be gone, got:\n%s", joined)
			}
			if !strings.Contains(joined, locales.ComposerSelectModel()) {
				t.Errorf("expected model selector button rendered, got:\n%s", joined)
			}
			if !strings.Contains(joined, locales.SideChatSend()) {
				t.Errorf("expected send button rendered, got:\n%s", joined)
			}
			p := filepath.Join(os.TempDir(), "cofellow_sidechat_"+tc.name+".png")
			if img := tt.Image(); img != nil {
				savePNG(t, p, img)
				t.Logf("snapshot: %s", p)
			}
		})
	}
}

// TestSideChatModelPopoverSwitchesChildModel 打开模型弹层后点击模型行与思考档位胶囊，
// 验证弹层内真实点击回调只更新 child 会话并落盘。
func TestSideChatModelPopoverSwitchesChildModel(t *testing.T) {
	withTempHome(t)
	cfg := &config.AppConfig{}
	cfg.Selection = config.Selection{ProviderID: "magpie", ModelID: "model-a", ReasoningLevel: "high"}
	cfg.Providers = []config.ProviderConfig{{
		ID: "magpie", Name: "Magpie", APIKey: "test-key", BaseURL: "https://example.com/v1",
		Models: []config.ModelSpec{
			{ID: "model-a", ReasoningLevels: []string{"low", "high"}},
			{ID: "model-b", ReasoningLevels: []string{"low", "medium", "high"}},
		},
	}}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.SessionStore = store
	app.SidePaneOpen = true
	app.SidePaneWidth = 420

	child, err := store.CreateSession(t.TempDir(), "辅助对话")
	if err != nil {
		t.Fatal(err)
	}
	child.ProviderID, child.ModelID, child.ReasoningLevel = "magpie", "model-a", "high"
	_ = store.SaveSession(child)

	tab := &SidePaneTab{
		ID: SidePaneTabSideChatID(child.ID), Kind: SidePaneTabSideChat, Title: "辅助对话 1", Closable: true,
		Data: &SideChatTabData{
			SessionID:           child.ID,
			ParentSessionID:     "parent-x",
			SideModelProviderID: "magpie",
			SideModelID:         "model-a",
			SideReasoningLevel:  "high",
		},
	}
	app.OpenSidePaneTab(tab)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	data := tab.Data.(*SideChatTabData)
	data.ModelMenuOpen = true
	tt.Frame()

	// 点击弹层中的 model-b 行（弹层只挂载一份，直接 Find 即是弹层里的行）。
	bRect, ok := tt.Find("model-b")
	if !ok {
		t.Fatalf("model-b row not found in popover; texts=%v", tt.Texts())
	}
	tt.Press(bRect.X+bRect.W/2, bRect.Y+bRect.H/2)
	tt.Frame()
	tt.Release(bRect.X+bRect.W/2, bRect.Y+bRect.H/2)
	tt.Frame()

	gotChild, _ := store.LoadSession(child.ID)
	if gotChild.ModelID != "model-b" {
		t.Errorf("after clicking model-b in popover, child ModelID = %q, want model-b", gotChild.ModelID)
	}

	// 弹层里渲染的是主对话同款「思考强度滑杆」：点击滑杆靠左位置切到低档，验证档位只写 child。
	slider, ok := tt.Find("思考强度滑杆")
	if !ok {
		t.Fatalf("effort slider not found in reused model menu; texts=%v", tt.Texts())
	}
	tt.Press(slider.X+slider.W*0.15, slider.Y+slider.H/2)
	tt.Frame()
	tt.Release(slider.X+slider.W*0.15, slider.Y+slider.H/2)
	tt.Frame()

	gotChild, _ = store.LoadSession(child.ID)
	if gotChild.ReasoningLevel != "low" {
		t.Errorf("after clicking effort slider, child ReasoningLevel = %q, want low", gotChild.ReasoningLevel)
	}
	if app.ThoughtLevel != "high" || app.CurrentModel != "model-a" {
		t.Errorf("slider in side chat popover leaked to main composer: thought=%q model=%q", app.ThoughtLevel, app.CurrentModel)
	}
}

// TestSideChatVisualCropsForReview 导出右侧面板局部裁剪图，覆盖：带引用气泡、空态、模型弹层展开、引用详情展开。
func TestSideChatVisualCropsForReview(t *testing.T) {
	withTempHome(t)
	writeTestProviderConfig(t)

	saveCrop := func(name string, dark bool, paneW float32, data *SideChatTabData, beforeCrop func(*ChatApp, *SidePaneTab)) {
		t.Helper()
		app := NewChatApp(nil, nil, nil, nil)
		app.SidePaneOpen = true
		app.SidePaneWidth = paneW
		app.MenuProviders = []config.ProviderConfig{{
			ID: "magpie", Name: "Magpie", APIKey: "k", BaseURL: "https://example.com",
			Models: []config.ModelSpec{
				{ID: "gpt-5.2-codex", ReasoningLevels: []string{"low", "medium", "high"}},
			},
		}}
		tab := &SidePaneTab{
			ID: SidePaneTabSideChatID(data.SessionID), Kind: SidePaneTabSideChat, Title: "辅助对话 1", Closable: true, Data: data,
		}
		app.OpenSidePaneTab(tab)
		tt := ui.NewTesterWith(app.View, 1280, 820, ui.TesterOptions{Dark: dark})
		tt.Frame()
		if beforeCrop != nil {
			beforeCrop(app, tab)
			tt.Frame()
		}
		img := tt.Image()
		bounds := img.Bounds()
		x0 := bounds.Max.X - int(paneW) - 8
		sub := img.SubImage(image.Rect(x0, 0, bounds.Max.X, bounds.Max.Y))
		p := filepath.Join(os.TempDir(), "sidechat_crop_"+name+".png")
		savePNG(t, p, sub)
		t.Logf("crop: %s", p)
	}

	msgs := []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "刚才那个测试失败是什么原因？", Done: true},
		{ID: 2, Role: types.RoleAssistant, Text: "是侧栏缓存的键没有按会话隔离，切回旧会话时读到了前一个会话的快照。", Done: true},
		{ID: 3, Role: types.RoleUser, Text: "修好了吗？", Done: true, SideChatQuotes: []SideChatQuote{
			{RoleLabel: "助手回复", Text: "是侧栏缓存的键没有按会话隔离"},
		}},
		{ID: 4, Role: types.RoleAssistant, Text: "已经修好了，并且补了跨会话隔离的单元测试。\n\n- 切换工作区不再串台\n- 切回来保留原终端", Done: true},
	}

	saveCrop("quotes_bubble_380_dark", true, 380, &SideChatTabData{
		SessionID: "c1", ParentSessionID: "p1", Input: "这个改动需要现在提交吗？",
		SideModelProviderID: "magpie", SideModelID: "gpt-5.2-codex", SideReasoningLevel: "high", SidePermissionMode: "build", SideModelMetaLoaded: true,
		Quotes:   []SideChatQuote{{RoleLabel: "助手回复", Text: "未提交 commit。"}, {RoleLabel: "我的提问", Text: "另外帮我把 README 也更新了"}},
		Messages: msgs,
	}, nil)

	saveCrop("quotes_bubble_380_light", false, 380, &SideChatTabData{
		SessionID: "c1", ParentSessionID: "p1", Input: "",
		SideModelProviderID: "magpie", SideModelID: "gpt-5.2-codex", SideReasoningLevel: "high", SidePermissionMode: "guarded", SideModelMetaLoaded: true,
		Messages: msgs,
	}, nil)

	saveCrop("empty_240_light", false, 240, &SideChatTabData{
		SessionID: "c2", ParentSessionID: "p1",
		SideModelProviderID: "magpie", SideModelID: "gpt-5.2-codex", SideReasoningLevel: "high", SidePermissionMode: "build", SideModelMetaLoaded: true,
	}, nil)

	saveCrop("model_menu_open_240_light", false, 240, &SideChatTabData{
		SessionID: "c240", ParentSessionID: "p1",
		SideModelProviderID: "magpie", SideModelID: "gpt-5.2-codex", SideReasoningLevel: "high", SidePermissionMode: "build", SideModelMetaLoaded: true,
	}, func(app *ChatApp, tab *SidePaneTab) {
		sideChatTabData(tab).ModelMenuOpen = true
	})

	saveCrop("model_menu_open_380_dark", true, 380, &SideChatTabData{
		SessionID: "c3", ParentSessionID: "p1",
		SideModelProviderID: "magpie", SideModelID: "gpt-5.2-codex", SideReasoningLevel: "high", SidePermissionMode: "build", SideModelMetaLoaded: true,
	}, func(app *ChatApp, tab *SidePaneTab) {
		sideChatTabData(tab).ModelMenuOpen = true
	})

	saveCrop("quote_popover_380_dark", true, 380, &SideChatTabData{
		SessionID: "c4", ParentSessionID: "p1", Input: "一起看这两处",
		SideModelProviderID: "magpie", SideModelID: "gpt-5.2-codex", SideReasoningLevel: "high", SidePermissionMode: "build", SideModelMetaLoaded: true,
		Quotes: []SideChatQuote{
			{RoleLabel: "助手回复", Text: "未提交 commit。"},
			{RoleLabel: "我的提问", Text: "请把内部队列的超时时间改短一点，现在默认等太久了。"},
		},
	}, func(app *ChatApp, tab *SidePaneTab) {
		sideChatTabData(tab).QuotePopoverOpen = true
	})
}

// TestSideChatModeSelectorReusesMainMenuAndYoloConfirm 验证权限菜单复用主对话样式且不含计划模式行，
// 选「完全访问」时复用主对话 Yolo 二次确认弹窗且确认后只改 child 权限。
func TestSideChatModeSelectorReusesMainMenuAndYoloConfirm(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.SessionStore = store
	app.SidePaneOpen = true
	app.SidePaneWidth = 380
	app.PermissionMode = "guarded"

	child, err := store.CreateSession(t.TempDir(), "辅助对话")
	if err != nil {
		t.Fatal(err)
	}
	child.PermissionMode = "build"
	_ = store.SaveSession(child)

	tab := &SidePaneTab{
		ID: SidePaneTabSideChatID(child.ID), Kind: SidePaneTabSideChat, Title: "辅助对话 1", Closable: true,
		Data: &SideChatTabData{
			SessionID: child.ID, SidePermissionMode: "build",
			SideModelProviderID: "magpie", SideModelID: "m", SideModelMetaLoaded: true,
		},
	}
	app.OpenSidePaneTab(tab)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	data := tab.Data.(*SideChatTabData)
	data.ModeMenuOpen = true
	tt.Frame()

	// 主对话侧栏只渲染这一份权限菜单：描述文字定位到「完全访问」菜单项内部坐标。
	desc, ok := tt.Find("减少确认次数。")
	if !ok {
		t.Fatalf("yolo menu description not found; texts=%v", tt.Texts())
	}
	tt.ClickAt(desc.X+desc.W/2, desc.Y+desc.H/2)
	tt.Frame()

	if !app.YoloConfirmOpen {
		t.Fatalf("expected main Yolo confirm modal to open")
	}
	if err := tt.Click(locales.PlanModeYoloEnable()); err != nil {
		t.Fatalf("click yolo enable: %v", err)
	}
	tt.Frame()

	gotChild, _ := store.LoadSession(child.ID)
	if gotChild.PermissionMode != config.PermissionModeYolo {
		t.Errorf("child permission = %q, want yolo", gotChild.PermissionMode)
	}
	if data.SidePermissionMode != config.PermissionModeYolo {
		t.Errorf("tab cached permission = %q, want yolo", data.SidePermissionMode)
	}
	if app.PermissionMode != "guarded" {
		t.Errorf("main permission changed to %q, want guarded", app.PermissionMode)
	}
}
