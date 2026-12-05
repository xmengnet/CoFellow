package ui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

// TestSessionIndependentExecutionPreferences 验证同一个项目下的会话各自独立保存与恢复模型和模式
func TestSessionIndependentExecutionPreferences(t *testing.T) {
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	defer config.SetCustomAppHome(prev)

	dbPath := filepath.Join(home, "sessions.db")
	store, err := session.NewSqliteSessionStore(dbPath)
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	// 准备包含两个可用供应商与模型的配置
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{
		{
			ID:   "prov1",
			Name: "Provider 1",
			Models: []config.ModelSpec{
				{ID: "model-a", Name: "Model A"},
			},
		},
		{
			ID:   "prov2",
			Name: "Provider 2",
			Models: []config.ModelSpec{
				{ID: "model-b", Name: "Model B"},
			},
		},
	}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.SessionStore = store
	// 切会话会异步把偏好落盘；等它写完再交回测试析构，
	// 否则 t.TempDir 清理与写盘竞争，报 "directory not empty"。
	defer WaitBackgroundWrites()

	// 创建属于同一项目 project1 的两个会话
	sessA, err := store.CreateSessionWithProject("/tmp/proj1", "Task A", "proj1", "")
	if err != nil {
		t.Fatalf("CreateSession A: %v", err)
	}
	sessB, err := store.CreateSessionWithProject("/tmp/proj1", "Task B", "proj1", "")
	if err != nil {
		t.Fatalf("CreateSession B: %v", err)
	}

	// 1. 激活会话 A，切换为 build 模式与模型 A
	app.SelectSession(sessA.ID)
	app.selectPermissionMode(config.PermissionModeBuild)
	app.ApplyModelSelection("prov1", "model-a", "high")

	if app.PermissionMode != config.PermissionModeBuild {
		t.Fatalf("sessA: expected build, got %s", app.PermissionMode)
	}
	if app.CurrentModel != "model-a" {
		t.Fatalf("sessA: expected model-a, got %s", app.CurrentModel)
	}

	// 验证会话 A 已持久化自身偏好
	loadedA, _ := store.LoadSession(sessA.ID)
	if loadedA.PermissionMode != config.PermissionModeBuild || loadedA.ModelID != "model-a" {
		t.Fatalf("loadedA execution preference mismatch: %+v", loadedA)
	}

	// 2. 切换到会话 B，切换为 guarded 模式与模型 B
	app.SelectSession(sessB.ID)
	app.selectPermissionMode(config.PermissionModeGuarded)
	app.ApplyModelSelection("prov2", "model-b", "")

	if app.PermissionMode != config.PermissionModeGuarded {
		t.Fatalf("sessB: expected guarded, got %s", app.PermissionMode)
	}
	if app.CurrentModel != "model-b" {
		t.Fatalf("sessB: expected model-b, got %s", app.CurrentModel)
	}

	// 3. 再次切回会话 A，验证准确恢复为 build 与 model-a，绝不被会话 B 串扰！
	app.SelectSession(sessA.ID)
	if app.PermissionMode != config.PermissionModeBuild {
		t.Fatalf("returned sessA: expected build, got %s", app.PermissionMode)
	}
	if app.CurrentModel != "model-a" {
		t.Fatalf("returned sessA: expected model-a, got %s", app.CurrentModel)
	}

	// 4. 切回会话 B，验证恢复为 guarded 与 model-b
	app.SelectSession(sessB.ID)
	if app.PermissionMode != config.PermissionModeGuarded {
		t.Fatalf("returned sessB: expected guarded, got %s", app.PermissionMode)
	}
	if app.CurrentModel != "model-b" {
		t.Fatalf("returned sessB: expected model-b, got %s", app.CurrentModel)
	}
}

// TestSwitchModeFromPlanWithoutApproval 验证底栏从计划模式切换到自主模式时自动解除计划模式，无需审批
func TestSwitchModeFromPlanWithoutApproval(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	planCtrl := plan.NewController()
	app.PlanCtrl = planCtrl

	// 开启计划模式并进入计划制定态
	app.setPlanEnabled(true)
	if !planCtrl.IsInPlanMode() {
		t.Fatal("expected to be in plan mode")
	}

	// 模拟在底栏模式菜单中用户直接点击选择「自主模式」
	app.requestSwitchMode(config.PermissionModeGuarded)

	// 验证底栏模式跟随切换为 guarded，且计划模式自动解除
	if app.PermissionMode != config.PermissionModeGuarded {
		t.Fatalf("expected PermissionMode guarded, got %s", app.PermissionMode)
	}
	if planCtrl.IsInPlanMode() {
		t.Fatal("plan mode should be disabled after switching to guarded mode from composer menu")
	}
	if app.PlanEnabled {
		t.Fatal("PlanEnabled should be false after switching to guarded mode")
	}
}

// TestInteractionDockAboveComposer 验证方案审批卡片与权限审批条均渲染在输入框上方
func TestInteractionDockAboveComposer(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	planCtrl := plan.NewController()
	app.PlanCtrl = planCtrl

	// 进入计划模式并调用 ExitPlanMode 进入待审状态
	_ = planCtrl.EnterPlanMode()
	_ = planCtrl.ExitPlanMode("# 重构方案\n1. 步骤一\n2. 步骤二", []plan.AllowedPrompt{
		{Tool: "bash", Prompt: "npm run build"},
	})

	// 添加一条消息进入非草稿态
	app.Messages = append(app.Messages, &ChatMessageItem{
		Role: types.RoleAssistant,
		Text: "方案制定完成，等待您审批",
	})

	tt := ui.NewTester(app.View, 900, 600)
	tt.Frame()

	// 验证输入框上方出现了「实施计划」卡片和「批准方案」按钮
	if _, ok := tt.Find("实施计划"); !ok {
		t.Fatal("expected 实施计划 card to be visible above composer")
	}
	if _, ok := tt.Find("npm run build"); !ok {
		t.Fatal("expected allowed prompts to be rendered in plan card")
	}

	// 点击批准方案
	if err := tt.Click("批准方案"); err != nil {
		t.Fatalf("click 批准方案 failed: %v", err)
	}
	if planCtrl.GetStatus() != plan.StatusApproved {
		t.Fatalf("expected StatusApproved after approval, got %v", planCtrl.GetStatus())
	}

	// 验证工具权限审批条也是渲染在 Dock 中。
	// 走真实的内核请求表（AskPermission 委托 permission.RequestBroker），
	// 展示态经 OnAsked 自动登记——与生产路径完全一致。
	// 审批卡只展示当前显示会话的请求，因此要让 sess_test 成为当前会话。
	app.mu.Lock()
	app.CurrentSession = &session.Session{ID: "sess_test"}
	app.refreshPendingPermissionLocked()
	app.mu.Unlock()
	app.PermissionRisk = permission.RiskClassifier(func(string, json.RawMessage) permission.Risk {
		return permission.RiskDangerous
	})
	askDone := make(chan permission.Decision, 1)
	go func() {
		d, _ := app.AskPermission(context.Background(), permission.Request{
			ToolName:  "bash",
			Meta:      tools.ToolMetadata{Name: "bash"},
			SessionID: "sess_test",
			Input:     json.RawMessage(`{"command": "rm -rf /tmp/test"}`),
		})
		askDone <- d
	}()

	// 等请求表登记完（展示态由 OnAsked 同步投影）。
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		n := len(app.PendingPermissions)
		app.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	tt.Frame()

	if _, ok := tt.Find("权限确认：Agent 请求执行 bash"); !ok {
		t.Fatal("expected permission prompt dock to be visible above composer")
	}
	if err := tt.Click("允许执行"); err != nil {
		t.Fatalf("click 允许执行 failed: %v", err)
	}

	select {
	case dec := <-askDone:
		if dec.Kind != permission.Allow {
			t.Fatalf("expected decision Allow, got %v", dec.Kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected AskPermission to be resolved by clicking 允许执行")
	}
}

// TestManualSwitchSessionModeInstantEffect 验证手动切换模式立即同步通知会话级权限服务
func TestManualSwitchSessionModeInstantEffect(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	sess := &session.Session{ID: "sess_test", PermissionMode: config.PermissionModeBuild}
	app.CurrentSession = sess

	var notifiedSessionID string
	var notifiedMode string
	app.OnSessionPermissionModeChanged = func(sid, mode string) {
		notifiedSessionID = sid
		notifiedMode = mode
	}

	// 用户在底栏手动切换到自主模式 (guarded)
	app.selectPermissionMode(config.PermissionModeGuarded)

	if sess.PermissionMode != config.PermissionModeGuarded {
		t.Fatalf("session permission mode not updated: %s", sess.PermissionMode)
	}
	if notifiedSessionID != "sess_test" || notifiedMode != config.PermissionModeGuarded {
		t.Fatalf("expected OnSessionPermissionModeChanged(sess_test, guarded), got (%s, %s)", notifiedSessionID, notifiedMode)
	}
}

type fakeTestModelClient struct{}

func (f *fakeTestModelClient) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	return &loop.ModelStepResponse{Text: "ok"}, nil
}

// TestSessionModelSwitchNextRoundEffective 验证在当前会话中切换模型后，专属 Runner 立即同步，下一轮执行立即生效
func TestSessionModelSwitchNextRoundEffective(t *testing.T) {
	home := useTempAppHome(t)

	dbPath := filepath.Join(home, "sessions.db")
	store, err := session.NewSqliteSessionStore(dbPath)
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{
		{
			ID:   "prov1",
			Name: "Provider 1",
			Models: []config.ModelSpec{
				{ID: "model-a", Name: "Model A"},
			},
		},
		{
			ID:   "prov2",
			Name: "Provider 2",
			Models: []config.ModelSpec{
				{ID: "model-b", Name: "Model B"},
			},
		},
	}
	cfg.Selection = config.Selection{ProviderID: "prov1", ModelID: "model-a"}
	_ = config.SaveConfig(cfg)

	sess, err := store.CreateSessionWithProject("/tmp/proj", "Task", "proj", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.SessionStore = store
	app.Dispatcher = func(fn func()) { fn() }

	runners := make(map[string]agentsession.TurnRunner)
	app.RunnerFactory = func(sessionID, workspacePath string) agentsession.TurnRunner {
		if r, ok := runners[sessionID]; ok {
			return r
		}
		r := loop.NewTurnLoop(tools.NewRegistry(), &fakeTestModelClient{}, loop.TurnLoopOptions{})
		r.SetModelInfo("prov1", "model-a")
		runners[sessionID] = r
		return r
	}

	app.SelectSession(sess.ID)
	r1 := app.runnerFor(sess.ID, "")
	prov, mod := r1.ModelIdentity()
	if prov != "prov1" || mod != "model-a" {
		t.Fatalf("expected prov1/model-a, got %s/%s", prov, mod)
	}

	// 用户在当前会话中切换模型为 prov2 / model-b
	app.ApplyModelSelection("prov2", "model-b", "")

	// 验证当前活动会话、持久化记录以及会话专属 runner 均已被更新
	if app.CurrentSession.ProviderID != "prov2" || app.CurrentSession.ModelID != "model-b" {
		t.Fatalf("current session model not updated: prov=%s, model=%s", app.CurrentSession.ProviderID, app.CurrentSession.ModelID)
	}
	loaded, _ := store.LoadSession(sess.ID)
	if loaded.ProviderID != "prov2" || loaded.ModelID != "model-b" {
		t.Fatalf("loaded session model not updated: prov=%s, model=%s", loaded.ProviderID, loaded.ModelID)
	}
	provAfter, modAfter := r1.ModelIdentity()
	if provAfter != "prov2" || modAfter != "model-b" {
		t.Fatalf("sessRunner ModelIdentity not updated: prov=%s, model=%s", provAfter, modAfter)
	}
}
