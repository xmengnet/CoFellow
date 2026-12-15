package ui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
)

// TestSubagentModelDropdownScrollSnapshot 写出「配置模型覆盖」下拉展开态快照。
//
// 2026-12-13 报障：模型一多，下拉列表越过弹窗边界且无法滚动——限高被加在
// 浮层面板上，而面板只是绝对定位的层，不会给内部 ScrollArea 一个可视高度。
// 这里用 20 个模型把列表撑到可视区之外，人工核对：面板高度受
// subagentModelMenuMaxHeight 约束，列表在内部滚动。
func TestSubagentModelDropdownScrollSnapshot(t *testing.T) {
	tempHome := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(tempHome)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionSubagents)
	models := make([]config.ModelSpec, 0, 20)
	for i := 0; i < 20; i++ {
		models = append(models, config.ModelSpec{ID: fmt.Sprintf("model-%02d", i)})
	}
	app.SettingsDraft.Providers = []config.ProviderConfig{{
		ID:     "scroll-prov",
		Name:   "ScrollProvider",
		Models: models,
	}}

	subagentModelModalOpen = true
	subagentModelTargetType = "general-purpose"
	subagentModelTargetName = "general-purpose"
	subagentModelProvider = ""
	subagentModelID = ""
	subagentModelDropdownOpen = true
	t.Cleanup(func() {
		subagentModelModalOpen = false
		subagentModelDropdownOpen = false
	})

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("配置模型覆盖: general-purpose") {
		t.Fatalf("模型覆盖弹窗未渲染; texts=%v", tt.Texts())
	}
	if !tt.HasText("model-00") {
		t.Fatalf("下拉列表未展开; texts=%v", tt.Texts())
	}
	savePNG(t, "/tmp/cofellow-subagent-model-dropdown.png", tt.Image())

	// 列表必须在面板内部滚动，而不是把整块面板撑高：在列表上滚一轮，
	// 已经露出的行应当上移。
	before, ok := tt.Find("model-05")
	if !ok {
		t.Fatalf("找不到下拉行 model-05")
	}
	tt.Scroll(before.X+before.W/2, before.Y+before.H/2, 0, 120)
	tt.Frame()
	tt.Frame()
	after, ok := tt.Find("model-05")
	if !ok {
		t.Fatalf("滚动后 model-05 丢失")
	}
	if after.Y >= before.Y {
		t.Fatalf("下拉列表没有滚动：before=%+v after=%+v", before, after)
	}
}

// TestSubagentModelPickerMatchesModelListConventions 锁定「子智能体配置模型」
// 与「设置 → 模型设置」的显示口径一致：
//   - 主标签一律模型 ID，展示名只作副标题（旧实现只显示 DisplayName，
//     同一个模型在两页名字对不上）；
//   - 能力展示复用模型设置的图标徽标（不再只有一枚「思考」文字标签）；
//   - 思考档位按 ReasoningMode 渲染（toggle 不再露出 none/enabled 原值，
//     always 只给只读提示）。
func TestSubagentModelPickerMatchesModelListConventions(t *testing.T) {
	tempHome := t.TempDir()
	prev := config.AppHome()
	config.SetCustomAppHome(tempHome)
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	app := NewChatApp(nil, nil, nil, nil)
	app.OpenSettings(SettingsSectionSubagents)
	app.SettingsDraft.Providers = []config.ProviderConfig{{
		ID:   "magpie",
		Name: "magpie",
		Models: []config.ModelSpec{
			{
				ID:              "auto/gpt-6-luna",
				Name:            "GPT-6 Luna · routing group",
				ContextWindow:   200000,
				SupportsTools:   true,
				ReasoningLevels: []string{"none", "enabled"},
				ReasoningMode:   config.ModelReasoningModeToggle,
			},
			{
				ID:              "always-model",
				Name:            "Always Thinker",
				ReasoningLevels: []string{"enabled"},
				ReasoningMode:   config.ModelReasoningModeAlways,
			},
		},
	}}

	subagentModelModalOpen = true
	subagentModelTargetType = "general-purpose"
	subagentModelTargetName = "general-purpose"
	subagentModelProvider = ""
	subagentModelID = ""
	subagentModelReasoning = ""
	subagentModelDropdownOpen = true
	t.Cleanup(func() {
		subagentModelModalOpen = false
		subagentModelDropdownOpen = false
		subagentModelQuery = ""
	})

	tt := ui.NewTesterWith(app.View, 1180, 1000, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("auto/gpt-6-luna") {
		t.Fatalf("下拉行应以模型 ID 为主标签; texts=%v", tt.Texts())
	}
	if !tt.HasText("GPT-6 Luna · routing group") {
		t.Fatalf("展示名应作为辅助说明保留; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("支持工具调用"); !ok {
		t.Fatalf("缺少能力图标徽标（支持工具调用）; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("思考开关"); !ok {
		t.Fatalf("缺少思考开关能力徽标; texts=%v", tt.Texts())
	}

	// 搜索过滤：按模型 ID / 展示名匹配，无结果给出空态。
	subagentModelQuery = "luna"
	tt.Frame()
	tt.Frame()
	if !tt.HasText("auto/gpt-6-luna") {
		t.Fatalf("搜索命中模型未显示; texts=%v", tt.Texts())
	}
	if tt.HasText("always-model") {
		t.Fatalf("搜索未过滤掉不匹配的模型; texts=%v", tt.Texts())
	}
	subagentModelQuery = "不存在的模型"
	tt.Frame()
	tt.Frame()
	if !tt.HasText("没有匹配的模型") {
		t.Fatalf("搜索无结果缺少空态提示; texts=%v", tt.Texts())
	}
	subagentModelQuery = ""

	// toggle 模型：档位显示「关闭 / 开启」，不能露出 none/enabled 原值。
	subagentModelProvider = "magpie"
	subagentModelID = "auto/gpt-6-luna"
	subagentModelReasoning = "enabled"
	subagentModelDropdownOpen = false
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"思考强度 (Reasoning Level)", "关闭", "开启"} {
		if !tt.HasText(want) {
			t.Fatalf("toggle 模型缺少文案 %q; texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("enabled") {
		t.Fatalf("toggle 模型不应把 enabled 原值当档位展示; texts=%v", tt.Texts())
	}

	// always 模型：只给只读说明，不给可选档位。
	subagentModelID = "always-model"
	subagentModelReasoning = ""
	tt.Frame()
	tt.Frame()
	if !tt.HasText("该模型始终思考，无法关闭或调节强度") {
		t.Fatalf("always 模型缺少只读提示; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("默认 (继承)"); ok {
		t.Fatalf("always 模型不应渲染可选档位; texts=%v", tt.Texts())
	}
}
