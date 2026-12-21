package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

// countingModelClient 记录每次拿到它的 Runner 执行了多少轮，
// 用于区分「沿用旧客户端」与「按新配置重建客户端」。
type countingModelClient struct {
	name  string
	calls int
}

func (c *countingModelClient) Chat(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	c.calls++
	return &loop.ModelStepResponse{Text: c.name}, nil
}

func newModelEffectApp(t *testing.T) (*ChatApp, *session.SqliteSessionStore) {
	t.Helper()
	home := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(home)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	cfg := config.DefaultConfig()
	cfg.Providers = effectProviders()
	cfg.Selection = config.Selection{ProviderID: "custom-prov1", ModelID: "zz-effect-a", ReasoningLevel: "low"}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	store, err := session.NewSqliteSessionStore(filepath.Join(home, "sessions.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	app := NewChatApp(nil, store, nil, nil)
	app.Dispatcher = func(fn func()) { fn() }
	// 项目偏好/侧栏用后台 goroutine 落盘；测试结束前同步等它写完，
	// 否则 t.TempDir 清理可能与写盘竞争（偶发 directory not empty）。
	t.Cleanup(func() {
		app.mu.Lock()
		projects := append([]*ProjectItem(nil), app.Projects...)
		st := app.captureSidebarState()
		app.mu.Unlock()
		app.persistSidebarState(st)
		if len(projects) > 0 {
			_ = SaveProjects(projects)
		}
	})
	return app, store
}

// 设置页保存必须同步当前会话的模型记忆，否则下一轮 prepareRunner
// 会按会话旧值把 Runner 切回去，表现为「设置保存成功但模型没变」。
func TestSaveSettingsKeepsCurrentSessionOnNewModel(t *testing.T) {
	app, store := newModelEffectApp(t)
	ws := t.TempDir()
	sess, err := store.CreateSessionWithProject(ws, "Task", "", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	sess.ProviderID = "custom-prov1"
	sess.ModelID = "zz-effect-a"
	sess.ReasoningLevel = "low"
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	models := map[string]*countingModelClient{}
	app.ModelClientFactory = func(cfg config.ModelConfig) loop.ModelClient {
		c := &countingModelClient{name: fmt.Sprintf("%s/%s/%s", cfg.ProviderID, cfg.ModelName, cfg.ReasoningLevel)}
		models[c.name] = c
		return c
	}

	app.RunnerFactory = func(sessionID, workspacePath string) agentsession.TurnRunner {
		r := loop.NewTurnLoop(tools.NewRegistry(), &countingModelClient{name: "old"}, loop.TurnLoopOptions{})
		r.SetModelInfo("custom-prov1", "zz-effect-a")
		return r
	}
	app.SelectSession(sess.ID)
	app.OpenSettings(SettingsSectionModelProvider)
	app.SelectDraftModel("custom-prov2", "zz-effect-b")
	app.SettingsDraft.Selection.ReasoningLevel = "high"
	app.SaveSettings()

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if loaded.ProviderID != "custom-prov2" || loaded.ModelID != "zz-effect-b" || loaded.ReasoningLevel != "high" {
		t.Fatalf("current session model memory not synced: %+v", loaded)
	}
	if app.CurrentSession == nil || app.CurrentSession.ProviderID != "custom-prov2" || app.CurrentSession.ModelID != "zz-effect-b" {
		t.Fatalf("app current session not synced: %+v", app.CurrentSession)
	}
}

// 保存设置后，下一轮执行前的 prepareRunner 必须继续用新模型；
// 回归旧缺陷：会话记录未同步时，这里会按旧的 ProviderID/ModelID 把 Runner 切回去。
func TestSavedModelSurvivesNextPrepareRunner(t *testing.T) {
	app, store := newModelEffectApp(t)
	sess, err := store.CreateSessionWithProject(t.TempDir(), "Task", "", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	sess.ProviderID = "custom-prov1"
	sess.ModelID = "zz-effect-a"
	sess.ReasoningLevel = "low"
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	app.ModelClientFactory = func(cfg config.ModelConfig) loop.ModelClient {
		return &countingModelClient{name: cfg.ModelName}
	}
	app.RunnerFactory = func(sessionID, workspacePath string) agentsession.TurnRunner {
		return loop.NewTurnLoop(tools.NewRegistry(), &countingModelClient{name: "old"}, loop.TurnLoopOptions{})
	}
	app.SelectSession(sess.ID)
	app.OpenSettings(SettingsSectionModelProvider)
	app.SelectDraftModel("custom-prov2", "zz-effect-b")
	app.SettingsDraft.Selection.ReasoningLevel = "high"
	app.SaveSettings()

	loaded, err := store.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	runner := loop.NewTurnLoop(tools.NewRegistry(), &countingModelClient{name: "stale"}, loop.TurnLoopOptions{})
	runner.SetModelInfo("custom-prov1", "zz-effect-a")
	app.prepareRunner(loaded, runner)

	prov, modelID := runner.ModelIdentity()
	if prov != "custom-prov2" || modelID != "zz-effect-b" {
		t.Fatalf("next turn reverted to stale model: %s/%s", prov, modelID)
	}
	if got := runner.ModelReasoningLevel(); got != "high" {
		t.Fatalf("next turn reasoning level = %q, want high", got)
	}
}

// 新会话的第一轮：Runner 由 Runtime.NewSessionRunner 用全局模型创建，
// 身份与指纹都和全局一致。prepareRunner 不能因此跳过会话自己记录的模型，
// 否则界面/会话记录显示模型 B，实际请求却发给全局模型 A。
func TestPrepareRunnerAppliesSessionModelForFreshRunner(t *testing.T) {
	app, store := newModelEffectApp(t)
	sess, err := store.CreateSessionWithProject(t.TempDir(), "Task", "", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	sess.ProviderID = "custom-prov2"
	sess.ModelID = "zz-effect-b"
	sess.ReasoningLevel = "high"
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	var built []string
	app.ModelClientFactory = func(cfg config.ModelConfig) loop.ModelClient {
		built = append(built, cfg.ProviderID+"/"+cfg.ModelName)
		return &countingModelClient{name: cfg.ModelName}
	}

	// 模拟 Runtime.NewSessionRunner：客户端、身份与指纹都来自全局模型。
	globalCfg, err := config.LoadConfig()
	if err != nil || globalCfg == nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	global, ok := globalCfg.ResolveSelection()
	if !ok {
		t.Fatal("global selection does not resolve")
	}
	runner := loop.NewTurnLoop(tools.NewRegistry(), &countingModelClient{name: "global"}, loop.TurnLoopOptions{})
	runner.SetModelInfo(global.ProviderID, global.ModelName)
	SetModelFingerprint(runner, global)
	SetModelReasoningLevel(runner, global.ReasoningLevel)

	app.prepareRunner(sess, runner)

	if prov, modelID := runner.ModelIdentity(); prov != "custom-prov2" || modelID != "zz-effect-b" {
		t.Fatalf("fresh runner ignored the session model: got %s/%s, want custom-prov2/zz-effect-b", prov, modelID)
	}
	if got := runner.ModelReasoningLevel(); got != "high" {
		t.Fatalf("session reasoning level = %q, want high", got)
	}
	if len(built) != 1 || built[0] != "custom-prov2/zz-effect-b" {
		t.Fatalf("rebuilt clients = %v, want [custom-prov2/zz-effect-b]", built)
	}
}

// 外部工具（Magpie）热切全局模型后，Runtime 已把跟随全局的会话 Runner 切到新模型；
// 这时 prepareRunner 不能用会话里的旧记录把它切回去。
func TestPrepareRunnerKeepsExternallyRebasedGlobalModel(t *testing.T) {
	app, store := newModelEffectApp(t)
	sess, err := store.CreateSessionWithProject(t.TempDir(), "Task", "", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	// 会话记录是旧全局模型，外部切换后已过期。
	sess.ProviderID = "custom-prov2"
	sess.ModelID = "zz-effect-b"
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	var built int
	app.ModelClientFactory = func(cfg config.ModelConfig) loop.ModelClient {
		built++
		return &countingModelClient{name: cfg.ModelName}
	}

	globalCfg, err := config.LoadConfig()
	if err != nil || globalCfg == nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	global, ok := globalCfg.ResolveSelection()
	if !ok {
		t.Fatal("global selection does not resolve")
	}
	runner := loop.NewTurnLoop(tools.NewRegistry(), &countingModelClient{name: "global"}, loop.TurnLoopOptions{})
	runner.SetModelInfo(global.ProviderID, global.ModelName)
	SetModelFingerprint(runner, global)
	// Runtime.ApplyConfig 在把跟随全局的 Runner 热切到新模型时打上的标记。
	runner.SetModelFollowsGlobal(true)

	app.prepareRunner(sess, runner)

	if prov, modelID := runner.ModelIdentity(); prov != global.ProviderID || modelID != global.ModelName {
		t.Fatalf("prepareRunner reverted the externally switched model: got %s/%s, want %s/%s",
			prov, modelID, global.ProviderID, global.ModelName)
	}
	if built != 0 {
		t.Fatalf("prepareRunner rebuilt %d clients for an externally switched global model, want 0", built)
	}
}

// 会话内切换模型只改当前会话，不得把其他会话的 Runner 一起改写。
func TestApplyModelSelectionDoesNotRewriteOtherSessions(t *testing.T) {
	app, store := newModelEffectApp(t)
	t.Cleanup(func() { SaveProjects(nil) })
	wsA := t.TempDir()
	sessA, _ := store.CreateSessionWithProject(wsA, "A", "", "")
	sessB, _ := store.CreateSessionWithProject(t.TempDir(), "B", "", "")
	for _, sess := range []*session.Session{sessA, sessB} {
		sess.ProviderID = "custom-prov1"
		sess.ModelID = "zz-effect-a"
		if err := store.SaveSession(sess); err != nil {
			t.Fatalf("SaveSession: %v", err)
		}
	}

	runners := make(map[string]*loop.TurnLoop)
	app.ModelClientFactory = func(cfg config.ModelConfig) loop.ModelClient { return &countingModelClient{name: cfg.ModelName} }
	app.RunnerFactory = func(sessionID, workspacePath string) agentsession.TurnRunner {
		if r, ok := runners[sessionID]; ok {
			return r
		}
		r := loop.NewTurnLoop(tools.NewRegistry(), &countingModelClient{name: "old"}, loop.TurnLoopOptions{})
		r.SetModelInfo("custom-prov1", "zz-effect-a")
		runners[sessionID] = r
		return r
	}

	app.SelectSession(sessA.ID)
	// 先取一次当前会话 Runner，模拟真实的「切到会话后执行过一轮」，
	// 否则 runnerFor 尚未创建实例，无法观察串扰。
	_ = app.runnerFor(sessA.ID, sessionWorkspacePath(app.CurrentSession))
	_ = app.runnerFor(sessB.ID, sessB.WorkspacePath)
	app.ApplyModelSelection("custom-prov2", "zz-effect-b", "high")

	if _, modelID := runners[sessA.ID].ModelIdentity(); modelID != "zz-effect-b" {
		t.Fatalf("current runner should follow selection, got %q", modelID)
	}
	if prov, modelID := runners[sessB.ID].ModelIdentity(); prov != "custom-prov1" || modelID != "zz-effect-a" {
		t.Fatalf("other session runner was overwritten: %s/%s", prov, modelID)
	}
}

// 思考档位变化虽然不改 (Provider, Model)，也必须重建客户端；
// 旧客户端不会带上新档位，表现为「切了思考强度但请求没变」。
func TestPrepareRunnerRebuildsOnReasoningOnlyChange(t *testing.T) {
	app, store := newModelEffectApp(t)
	sess, _ := store.CreateSessionWithProject(t.TempDir(), "Task", "", "")
	sess.ProviderID = "custom-prov1"
	sess.ModelID = "zz-effect-a"
	sess.ReasoningLevel = "high"
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	var rebuilt []string
	app.ModelClientFactory = func(cfg config.ModelConfig) loop.ModelClient {
		rebuilt = append(rebuilt, cfg.ReasoningLevel)
		return &countingModelClient{name: cfg.ModelName}
	}

	runner := loop.NewTurnLoop(tools.NewRegistry(), &countingModelClient{name: "old"}, loop.TurnLoopOptions{})
	runner.SetModelInfo("custom-prov1", "zz-effect-a")
	runner.SetModelReasoningLevel("low")

	app.prepareRunner(sess, runner)
	if len(rebuilt) != 1 || rebuilt[0] != "high" {
		t.Fatalf("expected client rebuild with reasoning=high, got %v", rebuilt)
	}
	if got := runner.ModelReasoningLevel(); got != "high" {
		t.Fatalf("runner reasoning level = %q, want high", got)
	}
}

// 执行前热同步会话模型时，上下文预算必须按会话模型重算，
// 而不是保留全局模型（可能没有窗口元数据）推导出的 64000。
//
// 回归的真实症状：会话用 1M 窗口的对话模型，全局选了一个无窗口元数据的
// 图片模型；预算停在 64000，聊几轮就弹「上下文已自动压缩（约 6.4 万）」。
func TestPrepareRunnerFollowsSessionModelBudget(t *testing.T) {
	app, store := newModelEffectApp(t)
	sess, err := store.CreateSessionWithProject(t.TempDir(), "Task", "", "")
	if err != nil {
		t.Fatalf("CreateSessionWithProject: %v", err)
	}
	sess.ProviderID = "custom-prov2"
	sess.ModelID = "zz-effect-b"
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.ModelClientFactory = func(cfg config.ModelConfig) loop.ModelClient {
		return &countingModelClient{name: cfg.ModelName}
	}

	runner := loop.NewTurnLoop(tools.NewRegistry(), &countingModelClient{name: "global"}, loop.TurnLoopOptions{})
	runner.SetModelInfo("custom-prov1", "zz-effect-a")

	app.prepareRunner(sess, runner)

	var budget corecontext.BudgetOptions
	runner.UpdateOptions(func(o *loop.TurnLoopOptions) { budget = o.BudgetOpts })
	// 精确值由预算公式决定（窗口 - 输出预留 - 10%），这里只钉住「按会话模型
	// 的窗口推导」这个不变量：必须远大于全局回落的 64000。
	if budget.MaxTokens <= 64000 {
		t.Fatalf("budget = %d, 不应停在全局回落值 64000", budget.MaxTokens)
	}
}

// 在有项目归属的草稿态保存模型，应同时更新项目偏好，供新任务继承。
func TestSaveSettingsUpdatesProjectExecution(t *testing.T) {
	app, store := newModelEffectApp(t)
	// 项目偏好/侧栏是后台异步写盘；测试结束前等它落完，
	// 否则 t.TempDir 清理会与写盘竞争（偶发 directory not empty）。
	t.Cleanup(func() { SaveProjects(app.Projects) })
	app.AddProject(&ProjectItem{ID: "alpha", Name: "alpha", Path: t.TempDir()})
	_ = store
	app.ModelClientFactory = func(cfg config.ModelConfig) loop.ModelClient { return &countingModelClient{name: cfg.ModelName} }
	app.NewTaskWithProject("alpha", "alpha", "")
	app.OpenSettings(SettingsSectionModelProvider)
	app.SettingsDraft.Providers = effectProviders()
	app.SelectDraftModel("custom-prov2", "zz-effect-b")
	app.SettingsDraft.Selection.ReasoningLevel = "high"
	app.SaveSettings()

	p := app.findProjectLocked("alpha")
	if p == nil || p.Execution == nil {
		t.Fatalf("project execution missing")
	}
	if p.Execution.ProviderID != "custom-prov2" || p.Execution.ModelID != "zz-effect-b" || p.Execution.ReasoningLevel != "high" {
		t.Fatalf("project execution not synced: %+v", p.Execution)
	}
}

// effectProviders 用不会被内置目录补全的模型 ID 构造测试供应商。
// 内置目录会按同 ID 补齐上下文/输出/档位，若夹具恰好撞上内置 ID，
// 断言看到的就不再是测试声明的元数据。
func effectProviders() []config.ProviderConfig {
	return []config.ProviderConfig{
		{
			ID: "custom-prov1", Name: "Provider 1", Protocol: "openai",
			BaseURL: "https://api.example.com/v1", APIKey: "k",
			Models: []config.ModelSpec{{ID: "zz-effect-a", Name: "Model A", ReasoningLevels: []string{"low", "high"}}},
		},
		{
			ID: "custom-prov2", Name: "Provider 2", Protocol: "openai",
			BaseURL: "https://api.example.com/v2", APIKey: "k",
			Models: []config.ModelSpec{{ID: "zz-effect-b", Name: "Model B", ContextWindow: 200000, MaxOutputTokens: 16384, ReasoningLevels: []string{"low", "high"}}},
		},
	}
}

// 点击设置页供应商导航只切换浏览对象，不能顺手改掉当前生效模型。
func TestSettingsRailDoesNotChangeActiveSelection(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft = SettingsFromConfig(config.DefaultConfig(), "/tmp", "guarded")
	app.SettingsDraft.Selection = config.Selection{ProviderID: "custom-prov1", ModelID: "model-a"}
	app.SettingsDraft.SelectedProviderID = "custom-prov1"
	app.SettingsDraft.Providers = []config.ProviderConfig{
		{ID: "custom-prov1", Name: "Provider 1", Models: []config.ModelSpec{{ID: "model-a"}}},
		{ID: "custom-prov2", Name: "Provider 2", Models: []config.ModelSpec{{ID: "model-b"}}},
	}

	app.SettingsDraft.SelectProviderForInspection("custom-prov2")
	if app.SettingsDraft.Selection.ProviderID != "custom-prov1" || app.SettingsDraft.Selection.ModelID != "model-a" {
		t.Fatalf("active selection changed by rail click: %+v", app.SettingsDraft.Selection)
	}
	if app.SettingsDraft.SelectedProviderID != "custom-prov2" {
		t.Fatalf("browsing provider not switched: %q", app.SettingsDraft.SelectedProviderID)
	}
}

// 数值输入的 ▲/▼ 只改浮点镜像、不置 Changed；保存必须仍能拿到新值。
func TestModelDialogNumberStepperPersists(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	cfg := config.DefaultConfig()
	cfg.Providers = effectProviders()
	cfg.Selection = config.Selection{ProviderID: "custom-prov1", ModelID: "zz-effect-a"}
	useTempAppHome(t)
	_ = config.SaveConfig(cfg)
	app.SettingsDraft = SettingsFromConfig(cfg, "/tmp", "guarded")
	app.SettingsDraft.Providers = effectProviders()
	app.OpenSettings(SettingsSectionModelProvider)
	app.OpenModelDialog("custom-prov1", "zz-effect-a")

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	info, ok := tt.AccessByRole(ui.RoleButton, "Increase")
	if !ok {
		// 框架文案跟随界面语言：中文环境下是「增加」。
		info, ok = tt.AccessByRole(ui.RoleButton, "增加")
	}
	if !ok {
		t.Fatal("缺少数值步进按钮")
	}
	tt.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	tt.Frame()
	before := app.SettingsDraft.ModelDialog.ContextValue
	app.CommitModelDialog()

	p := app.SettingsDraft.ProviderByID("custom-prov1")
	if p == nil {
		t.Fatalf("provider missing after commit: selected=%q", app.SettingsDraft.SelectedProviderID)
	}
	m, ok := p.ModelByID("zz-effect-a")
	if !ok {
		t.Fatal("model missing after commit")
	}
	if float64(m.ContextWindow) != before {
		t.Fatalf("stepper value was not committed: model=%d displayed=%v", m.ContextWindow, before)
	}
}

// 编辑模型时若把 ID 改掉，当前选择必须连同思考档位一起收敛到新模型。
func TestCommitModelDialogClampsReasoningLevel(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{
		{
			ID:       "custom-prov1",
			Name:     "Provider 1",
			BaseURL:  "https://api.example.com/v1",
			APIKey:   "k",
			Protocol: "openai",
			Models: []config.ModelSpec{
				{ID: "model-a", Name: "Model A", ReasoningLevels: []string{"low", "medium"}},
			},
		},
	}
	cfg.Selection = config.Selection{ProviderID: "custom-prov1", ModelID: "model-a", ReasoningLevel: "ultra"}
	app.SettingsDraft = SettingsFromConfig(cfg, "/tmp", "guarded")
	app.OpenModelDialog("custom-prov1", "model-a")
	app.SettingsDraft.Selection.ReasoningLevel = "ultra"
	app.CommitModelDialog()

	if got := app.SettingsDraft.Selection.ReasoningLevel; got != "medium" {
		t.Fatalf("reasoning level = %q, want clamped to medium", got)
	}
}
