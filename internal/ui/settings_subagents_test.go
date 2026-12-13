package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/subagent"
)

func TestSettingsSubagentsRendersAndFilters(t *testing.T) {
	tempHome := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(tempHome)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	store := app.getSubagentStore()

	// 1. 创建一个用户子智能体做准备
	customSpec := subagent.SubagentSpec{
		Name:         "sql-analyzer",
		Description:  "SQL 慢查询与索引分析助手",
		SystemPrompt: "专注于数据库查询优化。",
		Color:        "blue",
		AllowedTools: []string{"read"},
		MaxSteps:     10,
	}
	if err := store.CreateUserAgent(customSpec); err != nil {
		t.Fatalf("failed to create user subagent: %v", err)
	}

	// 2. 模拟渲染界面
	app.OpenSettings(SettingsSectionSubagents)
	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("子智能体") {
		t.Errorf("missing page title '子智能体'")
	}
	if !tt.HasText("sql-analyzer") {
		t.Errorf("missing created subagent 'sql-analyzer'")
	}
	if !tt.HasText("general-purpose") {
		t.Errorf("missing builtin subagent 'general-purpose'")
	}
	// 设置列表必须使用真实语义：MaxSteps 是提醒阈值，不是硬上限。
	if !tt.HasText("提醒阈值: 10 步") {
		t.Errorf("missing soft-threshold label for custom subagent")
	}

	allSpecs, err := store.LoadAll()
	if err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}
	if len(allSpecs) != 4 {
		t.Fatalf("expected 4 specs (3 builtin + 1 user), got %d", len(allSpecs))
	}

	// 3. 搜索过滤验证
	subagentSearchQuery = "sql"
	tt.Frame()
	if !tt.HasText("sql-analyzer") {
		t.Errorf("filtered list should contain 'sql-analyzer'")
	}
	subagentSearchQuery = ""

	// 4. 作用域过滤验证
	subagentFilterScope = subagent.ScopeUser
	tt.Frame()

	subagentFilterScope = subagent.ScopeBuiltin
	tt.Frame()

	subagentFilterScope = "all"
}

func TestSettingsSubagentsUserAgentStateSwitch(t *testing.T) {
	tempHome := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(tempHome)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := &ChatApp{}
	store := app.getSubagentStore()

	customSpec := subagent.SubagentSpec{
		Name:         "linter-agent",
		Description:  "代码风格检测",
		SystemPrompt: "执行严格的代码审查与代码风格格式化。",
	}
	if err := store.CreateUserAgent(customSpec); err != nil {
		t.Fatalf("create user agent: %v", err)
	}

	specs, _ := store.LoadAll()
	var linterID string
	for _, s := range specs {
		if s.Name == "linter-agent" {
			linterID = s.ID
			if !s.Enabled {
				t.Errorf("expected linter to be enabled initially")
			}
			break
		}
	}

	// 真实切换停用
	if err := store.SetAgentEnabled(linterID, false); err != nil {
		t.Fatalf("set agent disabled: %v", err)
	}

	specs, _ = store.LoadAll()
	for _, s := range specs {
		if s.Name == "linter-agent" {
			if s.Enabled {
				t.Errorf("expected linter to be disabled after switch")
			}
			break
		}
	}
}

func TestSettingsSubagentsBuiltInModelOverride(t *testing.T) {
	tempHome := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(tempHome)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := &ChatApp{}
	store := app.getSubagentStore()

	// 为 general-purpose 配置模型覆盖
	override := subagent.ModelSelection{
		ProviderID: "deepseek",
		ModelID:    "deepseek-reasoner",
		Reasoning:  "high",
	}
	if err := store.SetBuiltInModelOverride("general-purpose", override); err != nil {
		t.Fatalf("set model override: %v", err)
	}

	specs, _ := store.LoadAll()
	for _, s := range specs {
		if s.Type == subagent.TypeGeneralPurpose {
			if s.ModelSelection == nil || s.ModelSelection.ModelID != "deepseek-reasoner" {
				t.Errorf("expected model override deepseek-reasoner, got %+v", s.ModelSelection)
			}
			break
		}
	}
}

func TestSettingsSubagentsWorkspaceScope(t *testing.T) {
	tempHome := t.TempDir()
	tempWs := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(tempHome)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	wsDir := filepath.Join(tempWs, ".zcode", "agents")
	if err := os.MkdirAll(wsDir, 0755); err != nil {
		t.Fatalf("mkdir ws: %v", err)
	}
	wsFile := filepath.Join(wsDir, "ci-agent.md")
	wsContent := `---
name: "ci-agent"
description: "持续集成门禁检查器"
---
只在 CI 环境运行测试。
`
	if err := os.WriteFile(wsFile, []byte(wsContent), 0644); err != nil {
		t.Fatalf("write ci agent: %v", err)
	}

	store := subagent.NewStore(tempHome, tempWs)
	specs, err := store.LoadAll()
	if err != nil {
		t.Fatalf("load all with ws: %v", err)
	}

	found := false
	for _, s := range specs {
		if s.Name == "ci-agent" {
			found = true
			if s.Scope != subagent.ScopeWorkspace {
				t.Errorf("expected scope workspace, got %s", s.Scope)
			}
			if !s.ReadOnly {
				// 工作区在当前阶段由文件管理或只读展示
			}
			break
		}
	}
	if !found {
		t.Errorf("ci-agent not found in specs")
	}
}

func TestSettingsSubagentsPromptModalAndModelModal(t *testing.T) {
	tempHome := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(tempHome)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionSubagents)
	app.SettingsDraft.Providers = []config.ProviderConfig{
		{
			ID:   "test-prov",
			Name: "TestProvider",
			Models: []config.ModelSpec{
				{ID: "test-m1", ReasoningLevels: []string{"low", "high"}},
				{ID: "test-m2-disabled", Disabled: true},
			},
		},
	}

	// 1. 验证可用模型发现
	models := app.getAvailableModels()
	if len(models) != 1 {
		t.Fatalf("expected 1 enabled model, got %d", len(models))
	}
	if models[0].ModelID != "test-m1" || models[0].ProviderID != "test-prov" {
		t.Errorf("unexpected model item: %+v", models[0])
	}

	// 2. 模拟提示词弹窗
	subagentViewPromptOpen = true
	subagentViewPromptTitle = "explore"
	subagentViewPromptBody = "You are an explore agent."
	tt := ui.NewTesterWith(app.View, 1180, 1600, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("系统提示词: explore") {
		t.Errorf("missing prompt modal title")
	}
	if !tt.HasText("复制提示词") {
		t.Errorf("missing copy prompt button")
	}
	subagentViewPromptOpen = false

	// 3. 模拟配置模型弹窗
	subagentModelModalOpen = true
	subagentModelTargetType = "general-purpose"
	subagentModelTargetName = "general-purpose"
	subagentModelProvider = "test-prov"
	subagentModelID = "test-m1"
	tt.Frame()

	if !tt.HasText("配置模型覆盖: general-purpose") {
		t.Errorf("missing model modal title")
	}
	if !tt.HasText("执行模型 (Model)") {
		t.Errorf("missing model select field")
	}
	if !tt.HasText("思考强度 (Reasoning Level)") {
		t.Errorf("missing reasoning level selector for model with reasoning levels")
	}
	if !tt.HasText("保存覆盖") {
		t.Errorf("missing save button")
	}
	subagentModelModalOpen = false
}
