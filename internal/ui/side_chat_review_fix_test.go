package ui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/locales"
)

// reviewCountingSessionStore 包装 session.Store 统计 LoadSession 次数并可注入 SaveSession 错误。
type reviewCountingSessionStore struct {
	session.Store
	loads   int
	saveErr error
}

func (s *reviewCountingSessionStore) LoadSession(id string) (*session.Session, error) {
	s.loads++
	return s.Store.LoadSession(id)
}

func (s *reviewCountingSessionStore) SaveSession(sess *session.Session) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	return s.Store.SaveSession(sess)
}

type modelTrackingRunner struct {
	agentsession.TurnRunner
	prov, mod string
	setCount  int
}

func (r *modelTrackingRunner) SetModel(loop.ModelClient) { r.setCount++ }
func (r *modelTrackingRunner) SetModelInfo(p, m string)  { r.prov, r.mod = p, m }
func (r *modelTrackingRunner) ModelIdentity() (string, string) {
	return r.prov, r.mod
}

func writeTestProviderConfig(t *testing.T) {
	t.Helper()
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
}

// TestApplySideChatModelSelection_NeverTouchesSharedOrUnbornRunner 回归 review #1：
// 切模型只写 child 会话记录，绝不回退去改共享的 app.Runner，也不调用 RunnerFactory 预创建 runner。
func TestApplySideChatModelSelection_NeverTouchesSharedOrUnbornRunner(t *testing.T) {
	withTempHome(t)
	writeTestProviderConfig(t)

	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	child, err := store.CreateSession(t.TempDir(), "辅助对话")
	if err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.SessionStore = store
	sharedRunner := &modelTrackingRunner{prov: "magpie", mod: "global-model"}
	app.Runner = sharedRunner
	app.ModelClientFactory = func(cfg config.ModelConfig) loop.ModelClient { return nil }

	// 场景 1：RunnerFactory 为 nil（runnerFor 会回退到 app.Runner）——绝不能改 sharedRunner。
	if err := app.applySideChatModelSelection(child.ID, "magpie", "model-b", "medium"); err != nil {
		t.Fatalf("applySideChatModelSelection: %v", err)
	}
	if sharedRunner.setCount != 0 || sharedRunner.mod != "global-model" {
		t.Errorf("shared app.Runner must not be modified: setCount=%d model=%q", sharedRunner.setCount, sharedRunner.mod)
	}

	// 场景 2：RunnerFactory 存在时，也不得为了热替换而预创建尚未起跑的 child runner。
	factoryCalls := 0
	app.RunnerFactory = func(sid, ws string) agentsession.TurnRunner {
		factoryCalls++
		return sharedRunner // 恶意/异常工厂返回共享 runner 时也绝不能碰
	}
	if err := app.applySideChatModelSelection(child.ID, "magpie", "model-b", "high"); err != nil {
		t.Fatalf("applySideChatModelSelection with factory: %v", err)
	}
	if factoryCalls != 0 {
		t.Errorf("model switch must not eagerly create runner via RunnerFactory (calls=%d)", factoryCalls)
	}
	if sharedRunner.setCount != 0 || sharedRunner.mod != "global-model" {
		t.Errorf("factory-returned shared runner must not be modified: setCount=%d model=%q", sharedRunner.setCount, sharedRunner.mod)
	}

	got, _ := store.LoadSession(child.ID)
	if got.ModelID != "model-b" || got.ReasoningLevel != "high" {
		t.Errorf("child session record not persisted: model=%q reasoning=%q", got.ModelID, got.ReasoningLevel)
	}
}

// TestSideChatModelSelection_LoadsSessionAtMostOnce 回归 review #2：
// 老会话缺少 PermissionMode 等字段时，一帧内多次查询也只加载一次会话，不每帧深拷贝全量历史。
func TestSideChatModelSelection_LoadsSessionAtMostOnce(t *testing.T) {
	withTempHome(t)
	baseStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	child, err := baseStore.CreateSession(t.TempDir(), "辅助对话")
	if err != nil {
		t.Fatal(err)
	}
	child.ProviderID, child.ModelID, child.ReasoningLevel = "magpie", "model-a", ""
	child.PermissionMode = "" // 模拟老记录缺字段
	child.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent(strings.Repeat("历史", 500))},
	}
	_ = baseStore.SaveSession(child)

	cs := &reviewCountingSessionStore{Store: baseStore}
	app := NewChatApp(nil, cs, nil, nil)
	app.SessionStore = cs
	app.PermissionMode = "guarded"
	app.CurrentModel = "fallback-model"
	app.ThoughtLevel = "high"

	data := &SideChatTabData{SessionID: child.ID}
	for i := 0; i < 10; i++ {
		p, m, _, perm := app.sideChatModelSelection(data)
		if p != "magpie" || m != "model-a" || perm != "guarded" {
			t.Fatalf("unexpected selection (%q, %q, perm=%q)", p, m, perm)
		}
	}
	if cs.loads > 1 {
		t.Errorf("expected at most 1 LoadSession for repeated render reads, got %d", cs.loads)
	}
}

// TestApplySideChatPermissionMode_SyncsOpenTabCache 回归补充 major A：
// Yolo 确认弹窗调 applySideChatPermissionMode 后，打开的 tab 权限缓存立即更新。
func TestApplySideChatPermissionMode_SyncsOpenTabCache(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := NewChatApp(nil, store, nil, nil)
	app.SessionStore = store
	child, err := store.CreateSession(t.TempDir(), "辅助对话")
	if err != nil {
		t.Fatal(err)
	}
	child.PermissionMode = "build"
	_ = store.SaveSession(child)

	tab := &SidePaneTab{
		ID: SidePaneTabSideChatID(child.ID), Kind: SidePaneTabSideChat,
		Data: &SideChatTabData{SessionID: child.ID, SidePermissionMode: "build"},
	}
	app.SidePaneTabs = []*SidePaneTab{tab}

	if err := app.applySideChatPermissionMode(child.ID, config.PermissionModeYolo); err != nil {
		t.Fatalf("applySideChatPermissionMode: %v", err)
	}
	if data := sideChatTabData(tab); data.SidePermissionMode != config.PermissionModeYolo {
		t.Errorf("open tab cache not synced after Yolo confirm: %q", data.SidePermissionMode)
	}
}

// TestApplySideChatPermissionMode_SaveFailureDoesNotChangeRuntimeOrCache 回归 minor #10：
// 落盘失败时不触发热生效、不改缓存，并返回错误。
func TestApplySideChatPermissionMode_SaveFailureDoesNotChangeRuntimeOrCache(t *testing.T) {
	withTempHome(t)
	baseStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	child, err := baseStore.CreateSession(t.TempDir(), "辅助对话")
	if err != nil {
		t.Fatal(err)
	}
	child.PermissionMode = "build"
	_ = baseStore.SaveSession(child)

	cs := &reviewCountingSessionStore{Store: baseStore, saveErr: errors.New("disk full")}
	app := NewChatApp(nil, cs, nil, nil)
	app.SessionStore = cs
	notified := false
	app.OnSessionPermissionModeChanged = func(string, string) { notified = true }
	tab := &SidePaneTab{
		ID: SidePaneTabSideChatID(child.ID), Kind: SidePaneTabSideChat,
		Data: &SideChatTabData{SessionID: child.ID, SidePermissionMode: "build"},
	}
	app.SidePaneTabs = []*SidePaneTab{tab}

	err = app.applySideChatPermissionMode(child.ID, config.PermissionModeYolo)
	if err == nil {
		t.Fatal("expected error when SaveSession fails")
	}
	if notified {
		t.Errorf("OnSessionPermissionModeChanged must not fire when save failed")
	}
	if data := sideChatTabData(tab); data.SidePermissionMode != "build" {
		t.Errorf("cache must remain old mode on failure, got %q", data.SidePermissionMode)
	}
}

// TestExtractSideChatQuotes_StripsDisplayTextSuffix 回归 review #3：
// 用户问题本身以「引用头 + > 行」样式开头时，仍只还原真实引用前缀，不吞问题正文。
func TestExtractSideChatQuotes_StripsDisplayTextSuffix(t *testing.T) {
	prompt := locales.SelectionAskQuoteHeader("提问") + "> 用户自己写的第一行引用"
	full, display := composeSideChatSubmission([]SideChatQuote{{RoleLabel: "助手回复", Text: "真实引用原文"}}, prompt)
	m := types.ModelMessage{Role: types.RoleUser, Content: types.NewTextContent(full), DisplayText: display}
	quotes := extractSideChatQuotesFromHistory(m, display)
	if len(quotes) != 1 || quotes[0].Text != "真实引用原文" {
		t.Fatalf("expected exactly the real quote, got %+v", quotes)
	}
	if !strings.Contains(display, "用户自己写的第一行引用") {
		t.Errorf("user question must stay intact in display, got %q", display)
	}
}

// TestAttachSideChatQuotes_UsesSourceIndex 回归 review #3：
// 回读挂引用按 SourceIndex 精确定位，不受中间跳过消息影响。
func TestAttachSideChatQuotes_UsesSourceIndex(t *testing.T) {
	full, display := composeSideChatSubmission([]SideChatQuote{{RoleLabel: "助手回复", Text: "第一条引用"}}, "问题一")
	full2, display2 := composeSideChatSubmission([]SideChatQuote{{RoleLabel: "助手回复", Text: "第二条引用"}}, "问题二")
	history := []types.ModelMessage{
		{ID: "m0", Role: types.RoleUser, Content: types.NewTextContent(full), DisplayText: display},
		{ID: "m1", Role: types.RoleAssistant, Content: types.NewTextContent("回答一")},
		{ID: "m2", Role: types.RoleUser, Content: types.NewTextContent(full2), DisplayText: display2},
	}
	msgs := hydrateMessages(history, hydrateOptions{})
	// 人为打乱 msgs 的顺序（模拟异常顺序），若靠游标会挂错，若靠 SourceIndex 则精准。
	reversed := []*ChatMessageItem{msgs[2], msgs[1], msgs[0]}
	attachSideChatQuotesToHydrated(history, reversed)
	if len(reversed[0].SideChatQuotes) != 1 || reversed[0].SideChatQuotes[0].Text != "第二条引用" {
		t.Errorf("reversed[0] should get quote from m2 (SourceIndex=2), got %+v", reversed[0].SideChatQuotes)
	}
	if len(reversed[2].SideChatQuotes) != 1 || reversed[2].SideChatQuotes[0].Text != "第一条引用" {
		t.Errorf("reversed[2] should get quote from m0 (SourceIndex=0), got %+v", reversed[2].SideChatQuotes)
	}
}

// TestTerminalWorkspace_DraftFlagWithCurrentSession 回归子代理 major #2：
// app.Draft == true 且 CurrentSession 尚未清空时，终端归属仍按草稿工作区而不是旧会话。
func TestTerminalWorkspace_DraftFlagWithCurrentSession(t *testing.T) {
	root := t.TempDir()
	wsA := filepath.Join(root, "projA")
	wsB := filepath.Join(root, "projB")
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	app.CurrentSession = testTerminalSession("sA", wsA)
	app.Draft = true
	app.DraftProjectID = "projB"
	app.DraftWorkspacePath = wsB

	app.mu.Lock()
	key := app.currentTerminalWorkspaceKeyLocked()
	app.mu.Unlock()
	if key != app.terminalWorkspaceKeyForPath(wsB) {
		t.Errorf("draft workspace key = %q, want %q", key, wsB)
	}
	if got := app.terminalWorkdir(); got != wsB {
		t.Errorf("draft terminalWorkdir = %q, want %q", got, wsB)
	}

	// DraftWorkspacePath 为空但有 DraftProjectID 时，key 与 cwd 都必须落到项目路径。
	app.Projects = []*ProjectItem{{ID: "projB", Name: "B", Path: wsB}}
	app.DraftWorkspacePath = ""
	app.mu.Lock()
	key = app.currentTerminalWorkspaceKeyLocked()
	app.mu.Unlock()
	if key != app.terminalWorkspaceKeyForPath(wsB) || app.terminalWorkdir() != wsB {
		t.Errorf("DraftProjectID fallback mismatch: key=%q workdir=%q", key, app.terminalWorkdir())
	}
}

// TestCloseTerminalsForWorkspace_RecyclesInactivePTY 验证移除项目时只回收目标工作区的后台终端。
func TestCloseTerminalsForWorkspace_RecyclesInactivePTY(t *testing.T) {
	root := t.TempDir()
	wsA := filepath.Join(root, "projA")
	wsB := filepath.Join(root, "projB")
	app := NewChatApp(nil, nil, nil, nil)
	defer app.CloseAllTerminals()

	app.CurrentSession = testTerminalSession("sA", wsA)
	app.mu.Lock()
	app.Terminals = []*TerminalTab{{ID: "term-a", Title: "A"}}
	app.ActiveTerminalID = "term-a"
	app.TerminalDrawerOpen = true
	app.mu.Unlock()
	app.syncTerminalWorkspace()

	// 切到 B 后再预置一个 B 的终端，让 A 进入后台快照。
	app.CurrentSession = testTerminalSession("sB", wsB)
	app.syncTerminalWorkspace()
	app.mu.Lock()
	app.Terminals = []*TerminalTab{{ID: "term-b", Title: "B"}}
	app.ActiveTerminalID = "term-b"
	app.TerminalDrawerOpen = true
	app.mu.Unlock()

	app.closeTerminalsForWorkspace(wsA)

	app.mu.Lock()
	_, stillA := app.terminalWorkspaces[app.terminalWorkspaceKeyForPath(wsA)]
	curLen := len(app.Terminals)
	app.mu.Unlock()
	if stillA {
		t.Errorf("snapshot for removed workspace must be deleted")
	}
	if curLen != 1 || app.ActiveTerminalID != "term-b" {
		t.Errorf("current workspace terminals must remain untouched, got len=%d active=%q", curLen, app.ActiveTerminalID)
	}
}
