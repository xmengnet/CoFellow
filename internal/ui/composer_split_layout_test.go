package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"

	"liyp.cc/cofellow/internal/config"
)

// TestComposerSplitLayoutAndCustomIcon 验证模型选择弹窗左右分栏布局及自定义供应商图标。
func TestComposerSplitLayoutAndCustomIcon(t *testing.T) {
	withTempHome(t)

	cfg := config.DefaultConfig()
	// 配置一个自定义供应商和一个官方供应商
	cfg.Providers = []config.ProviderConfig{
		{
			ID:       "custom-1",
			Name:     "自定义供应商",
			Logo:     "custom",
			Protocol: "openai",
			BaseURL:  "http://127.0.0.1:3425/v1",
			Models: []config.ModelSpec{
				{ID: "custom-gpt-4o", Name: "Custom GPT 4o", ReasoningLevels: []string{config.ReasoningLow, config.ReasoningHigh}},
			},
		},
		{
			ID:       "zai",
			Name:     "Z.ai",
			Logo:     "zai",
			Protocol: "anthropic",
			BaseURL:  "https://api.z.ai/api/anthropic",
			Models: []config.ModelSpec{
				{ID: "glm-4.6", Name: "GLM 4.6"},
			},
			Builtin: true,
		},
	}
	cfg.Selection = config.Selection{ProviderID: "custom-1", ModelID: "custom-gpt-4o", ReasoningLevel: config.ReasoningHigh}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.SyncSelectionToComposer()

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 1. 打开模型选择弹窗
	if err := tt.Click("选择模型"); err != nil {
		t.Fatalf("click '选择模型' failed: %v", err)
	}
	tt.Frame()

	// 2. 验证左右分栏的标题均已渲染
	supplierHeader, ok := tt.Find("供应商")
	if !ok {
		t.Fatal("left column '供应商' header missing")
	}
	modelHeader, ok := tt.Find("模型")
	if !ok {
		t.Fatal("right column '模型' header missing")
	}

	// 3. 验证左栏在右栏的左侧（X 坐标更小）
	if supplierHeader.X >= modelHeader.X {
		t.Errorf("left column header x=%v should be to the left of model header x=%v", supplierHeader.X, modelHeader.X)
	}

	// 4. 验证左栏包含「全部」、各个供应商选项
	if !tt.HasText("全部") || !tt.HasText("自定义供应商") || !tt.HasText("Z.ai") {
		t.Errorf("expected provider items, got texts: %v", tt.Texts())
	}

	// 5. 验证右栏包含当前已有的模型，且 hover 后浮显完整名称 Tooltip
	row, ok := tt.Find("选择模型 custom-gpt-4o")
	if !ok {
		t.Error("right column should render 'custom-gpt-4o'")
	}
	tt.Move(row.X+row.W/2, row.Y+row.H/2)
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("custom-gpt-4o (Custom GPT 4o)") {
		t.Errorf("expected tooltip 'custom-gpt-4o (Custom GPT 4o)' on hover; texts=%v", tt.Texts())
	}

	// 5.1 验证模型行末尾不再渲染堆叠换行的思考等级文本，且推理强度区无重置按钮
	if tt.HasText("重置推理强度") {
		t.Error("reset reasoning effort button should be removed")
	}

	// 6. 验证自定义供应商的图标不是 Z.ai 的图标
	customLogo := providerConfigLogo(&cfg.Providers[0])
	if customLogo != lucide.Cpu() {
		t.Errorf("custom provider logo must be lucide.Cpu(), got %v", customLogo)
	}

	// 7. 测试左侧点击切换供应商筛选
	if err := tt.Click("筛选供应商 Z.ai"); err != nil {
		t.Fatalf("click provider Z.ai: %v", err)
	}
	tt.Frame()

	// 此时右栏应只展示 glm-4.6，不展示 custom-gpt-4o
	if _, ok := tt.Find("选择模型 glm-4.6"); !ok {
		t.Error("after filtering to Z.ai, glm-4.6 should be visible")
	}
	if _, ok := tt.Find("选择模型 custom-gpt-4o"); ok {
		t.Error("after filtering to Z.ai, custom-gpt-4o should be filtered out")
	}
}
