package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// TestModelDialogImageOutputRoundTrip 验证「支持生成图片」是模型能力的一部分：
// 打开弹窗能读回、保存能落进目录、模型卡有徽标。
//
// 为什么需要手动开关：目录/远端 `/models` 都认不出的自定义模型（或中转把
// output 模态字段吞了）没有别的入口声明出图能力，否则永远不会下发 modalities。
func TestModelDialogImageOutputRoundTrip(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID:       "p1",
		Name:     "P1",
		BaseURL:  "https://api.example.com/v1",
		Protocol: "openai",
		Models: []config.ModelSpec{
			{ID: "image-model", SupportsImageOutput: true},
			{ID: "text-model"},
		},
	}}
	cfg.Selection = config.Selection{ProviderID: "p1", ModelID: "image-model"}

	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft = SettingsFromConfig(cfg, "/tmp", "guarded")

	app.OpenModelDialog("p1", "image-model")
	if !app.SettingsDraft.ModelDialog.ImageOutput {
		t.Fatal("编辑现有模型时未读入 SupportsImageOutput")
	}

	// 新增模型的默认值必须是 false：下拉框默认勾选等于凭空声明能力，
	// 会让请求层给不支持的模型下发 modalities。
	app.OpenModelDialog("p1", "")
	if app.SettingsDraft.ModelDialog.ImageOutput {
		t.Fatal("新增模型默认不应勾选支持生成图片")
	}

	app.OpenModelDialog("p1", "text-model")
	app.SettingsDraft.ModelDialog.ImageOutput = true
	app.CommitModelDialog()

	p := app.SettingsDraft.ProviderByID("p1")
	if p == nil {
		t.Fatalf("provider missing after commit: selected=%q", app.SettingsDraft.SelectedProviderID)
	}
	m, ok := p.ModelByID("text-model")
	if !ok {
		t.Fatal("model missing after commit")
	}
	if !m.SupportsImageOutput {
		t.Fatal("勾选后未写入 SupportsImageOutput")
	}

	var hasBadge bool
	for _, badge := range modelBadges(m) {
		if badge.Label == "回复中可生成图片" {
			hasBadge = true
		}
	}
	if !hasBadge {
		t.Fatalf("模型卡缺少图片生成徽标: %v", modelBadges(m))
	}
}

// TestModelDialogImageGenerationRoundTrip 验证「纯图片模型」是独立的模型能力：
// 打开弹窗能读回、保存能落进目录、模型卡有徽标。它与「支持生成图片」互斥，
// 决定运行时是否改走 /images/generations。
func TestModelDialogImageGenerationRoundTrip(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID:       "p1",
		Name:     "P1",
		BaseURL:  "https://api.example.com/v1",
		Protocol: "openai",
		Models: []config.ModelSpec{
			{ID: "gpt-image-1", ImageGeneration: true},
			{ID: "text-model"},
		},
	}}
	cfg.Selection = config.Selection{ProviderID: "p1", ModelID: "gpt-image-1"}

	app := NewChatApp(nil, nil, nil, nil)
	app.SettingsDraft = SettingsFromConfig(cfg, "/tmp", "guarded")

	app.OpenModelDialog("p1", "gpt-image-1")
	if !app.SettingsDraft.ModelDialog.ImageGeneration {
		t.Fatal("编辑现有模型时未读入 ImageGeneration")
	}

	app.OpenModelDialog("p1", "")
	if app.SettingsDraft.ModelDialog.ImageGeneration {
		t.Fatal("新增模型默认不应勾选纯图片模型")
	}

	app.OpenModelDialog("p1", "text-model")
	app.SettingsDraft.ModelDialog.ImageGeneration = true
	app.CommitModelDialog()

	p := app.SettingsDraft.ProviderByID("p1")
	if p == nil {
		t.Fatalf("provider missing after commit: selected=%q", app.SettingsDraft.SelectedProviderID)
	}
	m, ok := p.ModelByID("text-model")
	if !ok {
		t.Fatal("model missing after commit")
	}
	if !m.ImageGeneration {
		t.Fatal("勾选后未写入 ImageGeneration")
	}

	var hasBadge bool
	for _, badge := range modelBadges(m) {
		if badge.Label == "纯图片模型（独立图片端点）" {
			hasBadge = true
		}
	}
	if !hasBadge {
		t.Fatalf("模型卡缺少纯图片模型徽标: %v", modelBadges(m))
	}
}

// TestModelBadges_IconSpecs 验证能力徽标都有图标与悬停说明：
// 图标缺一个会渲染成空白，说明缺一个则悬停后什么也看不到。
func TestModelBadges_IconSpecs(t *testing.T) {
	m := config.ModelSpec{
		ContextWindow:       1000000,
		MaxOutputTokens:     232000,
		SupportsVision:      true,
		SupportsImageOutput: true,
		SupportsTools:       true,
		ReasoningLevels:     []string{"low", "medium", "high"},
		ReasoningSource:     config.ReasoningSourceProvider,
	}
	badges := modelBadges(m)
	if len(badges) != 5 {
		t.Fatalf("expected 5 badges, got %d: %+v", len(badges), badges)
	}
	for _, b := range badges {
		if b.Icon == nil {
			t.Errorf("badge %q missing icon", b.Label)
		}
		if b.Label == "" {
			t.Errorf("badge with icon %v missing label", b.Icon)
		}
	}
}
