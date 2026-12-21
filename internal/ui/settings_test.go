package ui

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// mockModelClient 模拟测试用模型客户端
type mockModelClient struct {
	mu        sync.Mutex
	lastQuery string
	callCount int
	respText  string
}

func (m *mockModelClient) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.callCount++
	if len(messages) > 0 {
		m.lastQuery = messages[len(messages)-1].Content.Text
	}
	text := m.respText
	if text == "" {
		text = "OK"
	}
	return &loop.ModelStepResponse{Text: text}, nil
}

// withTempHome 把 COFELLOW_HOME 指向临时目录，隔离配置文件读写。
func withTempHome(t *testing.T) {
	t.Helper()
	tmp, err := os.MkdirTemp("", "cofellow-settings-test-*")
	if err != nil {
		t.Fatalf("failed to create temp home: %v", err)
	}
	orig := os.Getenv("COFELLOW_HOME")
	_ = os.Setenv("COFELLOW_HOME", tmp)
	// AppHome 有进程级缓存：只改环境变量不足以隔离已经缓存过的路径。
	prevHome := config.AppHome()
	config.SetCustomAppHome(tmp)
	_ = config.EnsureDirectories()
	t.Cleanup(func() {
		// 先等本用例触发的后台写盘落完，再还原 AppHome 并删目录。
		// 顺序反了会出现偶发失败：写盘 goroutine 在 SetCustomAppHome(prevHome)
		// 之后才落盘，落到的是 TestMain 的共享隔离目录，而那个目录正在被
		// RemoveAll，表现为 "TempDir cleanup: directory not empty"。
		// 等待本身不依赖时长，写盘快慢都不会误判。
		WaitBackgroundWrites()
		// 还原到调用前的值，而不是 ResetAppHome()：后者会回落到真实 ~/.cofellow，
		// 同一进程里其他用例的写盘就落到用户真实目录（TestMain 已钉住隔离目录）。
		config.SetCustomAppHome(prevHome)
		if orig != "" {
			_ = os.Setenv("COFELLOW_HOME", orig)
		} else {
			_ = os.Unsetenv("COFELLOW_HOME")
		}
		_ = os.RemoveAll(tmp)
	})
}

func TestProviderCatalog(t *testing.T) {
	if len(config.BuiltinProviderPresets) < 10 {
		t.Fatalf("expected at least 10 builtin provider presets, got %d", len(config.BuiltinProviderPresets))
	}

	ids := map[string]bool{}
	for _, preset := range config.BuiltinProviderPresets {
		if ids[preset.ID] {
			t.Errorf("duplicated provider preset id: %s", preset.ID)
		}
		ids[preset.ID] = true
		if preset.Name == "" || preset.Logo == "" {
			t.Errorf("preset %s missing name or logo", preset.ID)
		}
		if preset.Protocol != "openai" && preset.Protocol != "anthropic" {
			t.Errorf("preset %s has unexpected protocol %q", preset.ID, preset.Protocol)
		}
		if len(preset.Models) == 0 {
			t.Errorf("preset %s has no models", preset.ID)
		}
		for _, m := range preset.Models {
			if m.ContextWindow <= 0 {
				t.Errorf("preset %s model %s missing context window", preset.ID, m.ID)
			}
		}
	}

}

func TestLegacyConfigMigratesToProviders(t *testing.T) {
	withTempHome(t)

	cfg := config.DefaultConfig()
	cfg.Providers = nil
	cfg.Model = config.ModelConfig{
		BaseURL:   "https://api.deepseek.com/v1",
		APIKey:    "sk-legacy",
		ModelName: "deepseek-reasoner",
	}
	cfg.EnsureProviders()

	if len(cfg.Providers) == 0 {
		t.Fatalf("expected providers to be provisioned")
	}
	if cfg.Selection.ProviderID != "deepseek" || cfg.Selection.ModelID != "deepseek-reasoner" {
		t.Fatalf("unexpected migrated selection: %+v", cfg.Selection)
	}
	p, ok := cfg.FindProvider("deepseek")
	if !ok || p.APIKey != "sk-legacy" {
		t.Fatalf("legacy api key not migrated: %+v", p)
	}
}

func TestResolveSelectionCarriesModelMetadata(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers = config.DefaultProviders()
	cfg.Selection = config.Selection{ProviderID: "deepseek", ModelID: "deepseek-reasoner"}

	resolved, ok := cfg.ResolveSelection()
	if !ok {
		t.Fatalf("expected selection to resolve")
	}
	if resolved.ModelName != "deepseek-reasoner" {
		t.Fatalf("unexpected model: %s", resolved.ModelName)
	}
	if resolved.ContextWindow != 131072 || resolved.MaxTokens != 65536 {
		t.Fatalf("model metadata not applied: %+v", resolved)
	}
}

func TestSettingsDraftProviderOperations(t *testing.T) {
	draft := SettingsFromConfig(config.DefaultConfig(), "/tmp", "guarded")

	draft.SelectProvider("kimi")
	if draft.Selection.ProviderID != "kimi" || draft.Selection.ModelID == "" {
		t.Fatalf("provider selection not applied: %+v", draft.Selection)
	}

	list := draft.ProviderList()
	seen := map[string]bool{}
	for _, p := range list {
		if seen[p.ID] {
			t.Errorf("duplicated provider %s", p.ID)
		}
		seen[p.ID] = true
	}
	if len(list) == 0 {
		t.Fatalf("expected providers listed")
	}
	if len(draft.EnabledProviders()) != len(list) {
		t.Fatalf("expected all providers enabled by default")
	}
}

func TestSettingsModelDialogCommitsAndDeletes(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft = SettingsFromConfig(config.DefaultConfig(), "/tmp", "guarded")

	app.OpenModelDialog("deepseek", "")
	app.SettingsDraft.ModelDialog.ID = "deepseek-v3"
	app.SettingsDraft.ModelDialog.Context = 65536
	app.SettingsDraft.ModelDialog.Output = 8192
	app.SettingsDraft.ModelDialog.Vision = true
	app.CommitModelDialog()

	p := app.SettingsDraft.ProviderByID("deepseek")
	if p == nil {
		t.Fatalf("deepseek provider missing")
	}
	m, ok := p.ModelByID("deepseek-v3")
	if !ok {
		t.Fatalf("expected model deepseek-v3 to be added")
	}
	if m.ContextWindow != 65536 || !m.SupportsVision {
		t.Fatalf("model metadata not stored: %+v", m)
	}
	if app.SettingsDraft.Selection.ModelID != "deepseek-v3" {
		t.Fatalf("expected selection to move to new model")
	}

	app.DeleteDraftModel("deepseek", "deepseek-v3")
	if _, ok := p.ModelByID("deepseek-v3"); ok {
		t.Fatalf("expected model to be deleted")
	}

	app.OpenModelDialog("deepseek", "")
	app.SettingsDraft.ModelDialog.ID = "  "
	app.CommitModelDialog()
	if app.SettingsDraft.ModelDialog.Error == "" {
		t.Fatalf("expected validation error for blank model id")
	}
	app.CloseModelDialog()
}

func TestClickSettingsIconOpensGeneral(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("应用设置 (Settings)"); err != nil {
		t.Fatalf("could not click settings icon button: %v", err)
	}
	tt.Frame()
	if !app.SettingsOpen {
		t.Fatalf("expected SettingsOpen to be true")
	}
	if app.ActiveSettingsSection != SettingsSectionGeneral {
		t.Fatalf("expected ActiveSettingsSection to be General, got %q", app.ActiveSettingsSection)
	}
}

func TestSettingsUIOpenAndAddProvider(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	app.OpenSettings(SettingsSectionModelProvider)
	if !app.SettingsOpen || app.ActiveSettingsSection != SettingsSectionModelProvider {
		t.Fatalf("expected settings open on model section")
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("添加供应商"); !ok {
		t.Fatalf("expected 添加供应商 button in model section")
	}
	// 测试入口不再是底栏的「测试连接」，改为模型行内的按钮（Title 形如「测试模型 <id>」）。
	// 用 Texts 断言而不是 Access：ActionIcon 的 Title 只渲染成 tooltip 文本，
	// 不参与角色的无障碍名匹配。
	foundTestButton := false
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, "测试模型 ") {
			foundTestButton = true
			break
		}
	}
	if !foundTestButton {
		t.Fatalf("expected per-model test button in model section; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("测试连接"); ok {
		t.Fatalf("底栏的「测试连接」应已移除，测试入口下放到模型行")
	}

	app.SettingsAddProviderOpen = true
	tt.Frame()
	if _, ok := tt.Find("添加 DeepSeek"); !ok {
		t.Fatalf("expected provider preset cards in add-provider panel")
	}

	app.AddProviderFromPreset("openai")
	if app.SettingsAddProviderOpen {
		t.Fatalf("add-provider panel should close after choosing a preset")
	}
	if app.SettingsDraft.SelectedProviderID != "openai" {
		t.Fatalf("expected selected provider openai, got %q", app.SettingsDraft.SelectedProviderID)
	}

	app.CloseSettings()
	tt.Frame()
}

// TestSettings_FooterOnlyInModelSection 底栏（取消 / 保存并生效）只属于模型分区。
//
// 历史用例断言的是「测试连接」按钮；测试入口下放到模型行之后，底栏的可辨识
// 标志改为「保存并生效」——它同样只在模型分区出现。
func TestSettings_FooterOnlyInModelSection(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)

	app.OpenSettings(SettingsSectionModelProvider)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("保存并生效"); !ok {
		t.Fatalf("expected 保存并生效 button in model provider section")
	}

	for _, section := range []SettingsSectionID{SettingsSectionGeneral, SettingsSectionMemory, SettingsSectionUsage} {
		app.ActiveSettingsSection = section
		tt.Frame()
		if _, ok := tt.Find("保存并生效"); ok {
			t.Fatalf("保存并生效 must not appear in %s", section)
		}
	}
}

// TestSettings_NavGroupsCoverAllSections 左栏导航必须覆盖全部已定义分区且不重复。
func TestSettings_NavGroupsCoverAllSections(t *testing.T) {
	seen := map[SettingsSectionID]bool{}
	total := 0
	for _, g := range settingsNavGroups() {
		for _, s := range g.Sections {
			if seen[s.ID] {
				t.Errorf("duplicated nav section: %s", s.ID)
			}
			seen[s.ID] = true
			if s.Label == nil || s.Label() == "" || s.Icon == nil {
				t.Errorf("section %s missing label or icon", s.ID)
			}
			total++
		}
	}
	// 20 = 基础设置 5 + Agent 能力 10 + 数据与统计 5。
	// 「远程设备」于 2026-11-27 加入基础设置组（手机远控落地，见
	// docs/status/remote-control-implementation-plan-2026-11-27.md）；
	// 「行为与工具」于 2026-12-01 加入 Agent 能力组；
	// 「知识库」于 2026-12-05 加入 Agent 能力组（全局嵌入/重排与默认参数上移设置页）；
	// 「语音」于 2026-12-05 加入 Agent 能力组（语音转写模型与识别语言）；
	// 「Worktrees」于 2026-12-14 加入数据与统计组（设备级 worktree 管理）。
	if total != 20 {
		t.Errorf("expected 20 nav sections (5 + 10 + 5), got %d", total)
	}
}

// TestSettingsNavOmitsUnimplementedSections 设置页不再展示没有实现的分区。
func TestSettingsNavOmitsUnimplementedSections(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionGeneral)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 「远程设备」已不再是未实现分区：它现在有真实页面（开关、二维码、
	// 设备列表）。其余四项仍未实现，保持不得渲染。
	for _, removed := range []string{"浏览器控制", "电脑控制", "命令", "数据同步"} {
		if _, ok := tt.Find(removed); ok {
			t.Errorf("unimplemented settings section %q must not be rendered", removed)
		}
	}
}

// TestSettingsSectionTitleHierarchy 页面标题、分组标题与条目必须处于不同字号/字重层级：
// 之前三处都用 13 粗体，导致“每个功能看起来都一样重要”。
func TestSettingsSectionTitleHierarchy(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionSkill)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 页面标题是「技能」：本页只列技能，运行时的工具清单不在这里
	// （见 docs/config/settings-spec.md §12）。
	page, ok := tt.Find("技能")
	if !ok {
		t.Fatal("page title missing")
	}
	group, ok := tt.Find("技能扫描目录")
	if !ok {
		t.Fatal("group title missing")
	}
	row, ok := tt.Find("项目私有")
	if !ok {
		t.Fatal("row title missing")
	}
	if page.H <= group.H || group.H <= row.H {
		t.Fatalf("title heights should descend page > group > row: page=%v group=%v row=%v",
			page.H, group.H, row.H)
	}
}

func TestSettingsSavePersistsAndSwapsModel(t *testing.T) {
	withTempHome(t)

	reg := tools.NewRegistry()
	mock := &mockModelClient{respText: "mock"}
	agentLoop := loop.NewTurnLoop(reg, mock, loop.TurnLoopOptions{})

	var updated config.ModelConfig
	app := NewChatApp(agentLoop, nil, nil, nil)
	app.OnModelConfigUpdated = func(cfg config.ModelConfig) { updated = cfg }

	app.OpenSettings(SettingsSectionModelProvider)
	p := app.SettingsDraft.ProviderByID("deepseek")
	if p == nil {
		t.Fatalf("deepseek provider missing")
	}
	p.APIKey = "sk-settings-test"
	app.SelectDraftModel("deepseek", "deepseek-reasoner")
	app.SaveSettings()

	if !strings.Contains(app.SettingsDraft.SaveResultMessage, "已保存") {
		t.Fatalf("unexpected save result: %s", app.SettingsDraft.SaveResultMessage)
	}
	if app.CurrentModel != "deepseek-reasoner" || app.CurrentProviderName != "DeepSeek" {
		t.Fatalf("state not synced: model=%q provider=%q", app.CurrentModel, app.CurrentProviderName)
	}
	if app.CurrentContextWindow != 131072 {
		t.Fatalf("expected context window synced, got %d", app.CurrentContextWindow)
	}

	saved, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("failed to reload config: %v", err)
	}
	if saved.Selection.ModelID != "deepseek-reasoner" {
		t.Fatalf("selection not persisted: %+v", saved.Selection)
	}
	if saved.Model.APIKey != "sk-settings-test" || saved.Model.ModelName != "deepseek-reasoner" {
		t.Fatalf("resolved model config not persisted: %+v", saved.Model)
	}
	if updated.ModelName != "deepseek-reasoner" {
		t.Fatalf("runtime callback not invoked with resolved model: %+v", updated)
	}
	if agentLoop.GetModel() == nil || agentLoop.GetModel() == loop.ModelClient(mock) {
		t.Fatalf("expected TurnLoop model client to be swapped")
	}
}

// TestComposerModelMenuUsesSavedSelection 聊天页胶囊必须展示已保存的选择，并提供管理模型入口。
func TestComposerModelMenuUsesSavedSelection(t *testing.T) {
	withTempHome(t)

	// 新规则下没有 Key 的供应商模型默认关闭；先给 Kimi 配 Key 与选择，
	// 模拟「用户已配置好并使用中」的状态，再验证菜单展示。
	cfg := config.DefaultConfig()
	if p, ok := cfg.FindProvider("kimi"); ok {
		p.APIKey = "sk-test"
		cfg.UpsertProvider(p)
	}
	cfg.Selection = config.Selection{ProviderID: "kimi", ModelID: "moonshot-v1-128k"}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.ApplyModelSelection("kimi", "moonshot-v1-128k", "")
	if app.CurrentModel != "moonshot-v1-128k" || app.CurrentProviderName != "Kimi" {
		t.Fatalf("selection not applied: model=%q provider=%q", app.CurrentModel, app.CurrentProviderName)
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	app.ModelMenuOpen = true
	tt.Frame()
	if _, ok := tt.Find("管理模型"); !ok {
		t.Fatalf("expected 管理模型 entry in composer model menu")
	}
	if _, ok := tt.Find("选择模型 moonshot-v1-128k"); !ok {
		t.Fatalf("expected current model listed in composer menu")
	}
}

func TestProviderAndModelToggles(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft = SettingsFromConfig(config.DefaultConfig(), "/tmp", "guarded")
	app.SettingsDraft.SelectProvider("deepseek")

	// 供应商开关
	app.ToggleProviderEnabled("deepseek")
	p := app.SettingsDraft.ProviderByID("deepseek")
	if p == nil || !p.Disabled {
		t.Fatalf("expected provider disabled after toggle")
	}
	app.ToggleProviderEnabled("deepseek")
	if p.Disabled {
		t.Fatalf("expected provider enabled after second toggle")
	}

	// 模型开关：关掉当前选择的模型应回落到其它启用模型
	p.Models[0].Disabled = false
	app.SettingsDraft.Selection.ModelID = p.Models[0].ID
	app.ToggleModelEnabled("deepseek", p.Models[0].ID)
	if !p.Models[0].Disabled {
		t.Fatalf("expected model disabled")
	}
	if app.SettingsDraft.Selection.ModelID == p.Models[0].ID {
		t.Fatalf("selection must fall back to an enabled model")
	}
	if len(p.EnabledModels()) == 0 {
		t.Fatalf("expected another enabled model to remain")
	}
}

func TestDisabledModelIsNotResolved(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers = config.DefaultProviders()
	cfg.Selection = config.Selection{ProviderID: "deepseek", ModelID: "deepseek-reasoner"}
	if p, ok := cfg.FindProvider("deepseek"); ok {
		for i := range p.Models {
			if p.Models[i].ID == "deepseek-reasoner" {
				p.Models[i].Disabled = true
			}
		}
		cfg.UpsertProvider(p)
	}

	resolved, ok := cfg.ResolveSelection()
	if !ok {
		t.Fatalf("expected resolution to fall back to an enabled model")
	}
	if resolved.ModelName == "deepseek-reasoner" {
		t.Fatalf("disabled model must not be resolved")
	}
}

func TestFetchProviderModelsRequiresBaseURL(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft = SettingsFromConfig(config.DefaultConfig(), "/tmp", "guarded")
	p := app.SettingsDraft.ProviderByID("deepseek")
	p.BaseURL = ""
	app.FetchProviderModels(p.ID)

	// 空 BaseURL 时请求立即失败；用加锁的读取接口轮询，避免与后台协程竞争
	deadline := time.Now().Add(3 * time.Second)
	loading, success, message := app.SettingsFetchState()
	for time.Now().Before(deadline) && loading {
		time.Sleep(20 * time.Millisecond)
		loading, success, message = app.SettingsFetchState()
	}
	if loading {
		t.Fatalf("expected fetch flag cleared")
	}
	if success || message == "" {
		t.Fatalf("expected fetch failure message, got success=%v msg=%q", success, message)
	}
}
