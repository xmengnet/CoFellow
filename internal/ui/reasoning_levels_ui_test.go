package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// TestComposerRendersProviderDeclaredWideLevels 验证设置页与 Composer 都按模型真实档位渲染。
//
// 回归背景：opendesign/deepseek-v4.1-flash 在 /v1/models 返回 low/high/max，
// 旧实现把 max 折叠成 high 后只剩两档，且选择 max 时不会下发 reasoning_effort。
func TestComposerRendersProviderDeclaredWideLevels(t *testing.T) {
	withTempHome(t)

	cfg := config.DefaultConfig()
	p, ok := cfg.FindProvider("custom-1")
	if !ok {
		p = config.ProviderConfig{ID: "custom-1", Name: "自定义供应商", Protocol: "openai", BaseURL: "http://127.0.0.1:3425/v1"}
	}
	p.Models = []config.ModelSpec{{
		ID:   "opendesign/deepseek-v4.1-flash",
		Name: "DeepSeek V4.1 Flash",
		ReasoningLevels: []string{
			config.ReasoningLow,
			config.ReasoningHigh,
			config.ReasoningMax,
		},
	}}
	cfg.Providers = []config.ProviderConfig{p}
	cfg.Selection = config.Selection{ProviderID: p.ID, ModelID: p.Models[0].ID, ReasoningLevel: config.ReasoningMax}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.SyncSelectionToComposer()

	if len(app.CurrentReasoningLevels) != 3 {
		t.Fatalf("composer levels = %v, want low/high/max", app.CurrentReasoningLevels)
	}
	if app.ThoughtLevel != config.ReasoningMax {
		t.Fatalf("thought level = %q, want %q", app.ThoughtLevel, config.ReasoningMax)
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("选择模型"); err != nil {
		t.Fatalf("open model menu: %v", err)
	}
	tt.Frame()

	if !tt.HasText("最高") {
		t.Errorf("model menu should render max level label 最高; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("思考强度滑杆"); !ok {
		t.Error("model menu should render the effort slider for three levels")
	}
}

// TestSettingsModelPageHasNoSecondReasoningPicker 验证设置页不再提供第二份档位选择。
//
// 思考强度属于会话输入意图，唯一入口是对话页模型面板；设置页只保留能力元数据。
func TestSettingsModelPageHasNoSecondReasoningPicker(t *testing.T) {
	withTempHome(t)

	cfg := config.DefaultConfig()
	p := config.ProviderConfig{
		ID: "custom-1", Name: "自定义供应商", Protocol: "openai",
		BaseURL: "http://127.0.0.1:3425/v1",
		Models: []config.ModelSpec{{
			ID:              "opendesign/deepseek-v4.1-flash",
			ReasoningLevels: []string{config.ReasoningLow, config.ReasoningHigh, config.ReasoningMax},
		}},
	}
	cfg.Providers = []config.ProviderConfig{p}
	cfg.Selection = config.Selection{ProviderID: p.ID, ModelID: p.Models[0].ID, ReasoningLevel: config.ReasoningHigh}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionModelProvider)

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	for _, level := range []string{"低", "中", "高", "最高"} {
		if _, ok := tt.Find("思考 " + level); ok {
			t.Errorf("settings page must not render second reasoning picker %q", level)
		}
	}
	if tt.HasText("档位越高，模型在回答前思考得越久") {
		t.Error("settings page must not render the reasoning description row")
	}
}
