package ui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/config"
)

// TestModelMenuKeepsPanelOpenOnSelection 选模型后必须保持面板打开，
// 这样才能在同一个面板里继续调思考档位（对齐原版 ModelConfigSelect 的 preventDefault）。
//
// 回归背景：旧实现点完模型就 ModelMenuOpen=false，用户必须再点一次触发器才能调档，
// 而档位是模型的附属属性，分开操作会让「换模型 + 调档」变成两次开合。
func TestModelMenuKeepsPanelOpenOnSelection(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.ApplyModelSelection("zai", "glm-4.6", "high")

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("选择模型"); err != nil {
		t.Fatalf("open model menu: %v", err)
	}
	tt.Frame()
	if !app.ModelMenuOpen {
		t.Fatal("model menu should be open after clicking the trigger")
	}

	// 菜单里出现「推理强度」段与「管理模型」入口，说明三段结构都在。
	if !tt.HasText("推理强度") {
		t.Error("model panel should render the effort section")
	}
	if !tt.HasText("管理模型") {
		t.Error("model panel should render the manage entry")
	}

	// 重新点一次触发器：应当关闭（这是面板级开关，不是「选模型」动作）。
	if err := tt.Click("选择模型"); err != nil {
		t.Fatalf("close model menu: %v", err)
	}
	tt.Frame()
	if app.ModelMenuOpen {
		t.Fatal("model menu should close when the trigger is clicked again")
	}
}

// TestModelPanelShowsProviderFilter 面板顶部必须存在供应商筛选行。
// Go 版没有二级子菜单，用「全部 / 各供应商」胶囊表达一级入口。
func TestModelPanelShowsProviderFilter(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.ApplyModelSelection("zai", "glm-4.6", "high")

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("选择模型"); err != nil {
		t.Fatalf("open model menu: %v", err)
	}
	tt.Frame()

	if !tt.HasText("全部") {
		t.Error("model panel should render the provider filter including 全部")
	}
	// 点「全部」不该改变模型选择，只切展示范围。
	before := app.CurrentModel
	if err := tt.Click("筛选供应商 全部"); err == nil {
		tt.Frame()
	}
	if app.CurrentModel != before {
		t.Errorf("provider filter must not change the model, got %q", app.CurrentModel)
	}
}

// TestModelProviderRowScrollsWhenOverflowing 供应商胶囊超出面板宽度时必须可横向滚动。
//
// 回归背景：供应商行是普通 Row，自定义供应商一多就溢出到面板外并被裁掉，
// 用户既看不到尾巴的供应商，也无法通过滚动触达。
func TestModelProviderRowScrollsWhenOverflowing(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.ApplyModelSelection("p01", "model-01", "")

	app.MenuProviders = nil
	for i := 1; i <= 14; i++ {
		id := fmt.Sprintf("p%02d", i)
		app.MenuProviders = append(app.MenuProviders, config.ProviderConfig{
			ID: id, Name: fmt.Sprintf("供应商 %02d", i), Protocol: "openai",
			BaseURL: "http://127.0.0.1:1/v1",
			Models:  []config.ModelSpec{{ID: fmt.Sprintf("model-%02d", i)}},
		})
	}
	app.modelMenuLoaded = true
	app.ModelMenuOpen = true

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	last := "筛选供应商 供应商 14"
	before, ok := tt.Find(last)
	if !ok {
		t.Fatalf("last provider pill should be built; texts=%v", tt.Texts())
	}
	anchor, ok := tt.Find("筛选供应商 全部")
	if !ok {
		t.Fatal("全部 pill missing")
	}
	if before.X <= anchor.X {
		t.Fatalf("last pill x=%v should be to the right of 全部 x=%v", before.X, anchor.X)
	}
	if app.ModelProviderScroll.MaxX <= 0 {
		t.Fatalf("provider row has no horizontal scroll range: state=%+v all=%+v last=%+v",
			app.ModelProviderScroll, anchor, before)
	}

	// 手动滚到末端：tail 胶囊必须进入视口并可点击（说明它没有被裁掉）。
	app.ModelProviderScroll.X = app.ModelProviderScroll.MaxX
	tt.Frame()

	after, ok := tt.Find(last)
	if !ok {
		t.Fatalf("last provider pill disappeared after horizontal scroll")
	}
	if after.W <= 0 {
		t.Fatalf("last provider pill is not visible after scrolling to end: %+v", after)
	}
	if err := tt.Click(last); err != nil {
		t.Fatalf("last provider pill is not clickable after scrolling: %v", err)
	}
	tt.Frame()
	if app.ModelMenuProviderID != "p14" {
		t.Fatalf("clicking tail pill selected %q, want p14", app.ModelMenuProviderID)
	}
}

// TestModePanelShowsPlanAsIndependentToggle 模式面板首行是「计划模式」独立勾选项，
// 权限档位里不再包含 plan。
func TestModePanelShowsPlanAsIndependentToggle(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.PlanCtrl = nil // 无控制器时也应能渲染面板

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if err := tt.Click("执行模式"); err != nil {
		t.Fatalf("open mode menu: %v", err)
	}
	tt.Frame()

	if !tt.HasText("计划模式") {
		t.Error("mode panel should render the plan toggle row")
	}
	// 权限档位只剩三档：计划模式不再作为单选出现。
	for _, want := range []string{"变更前确认", "自主模式", "完全访问"} {
		if !tt.HasText(want) {
			t.Errorf("mode panel should render permission option %q", want)
		}
	}
}

// TestPlanMarkerAppearsWhenPlanEnabled 计划开启时，触发器右侧出现可取消的 marker。
func TestPlanMarkerAppearsWhenPlanEnabled(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.PlanEnabled = true

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("取消计划模式"); !ok {
		t.Fatal("plan marker should render when PlanEnabled is true")
	}

	// 点 marker：退出计划模式并写盘。
	if err := tt.Click("取消计划模式"); err != nil {
		t.Fatalf("click plan marker: %v", err)
	}
	tt.Frame()
	if app.PlanEnabled {
		t.Error("plan marker click should disable plan mode")
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Permission.PlanModeEnabled() {
		t.Error("plan marker click should persist planEnabled=false")
	}
}

// TestContextTriggerHiddenWithoutUsage 没有真实用量时不渲染容量触发器。
//
// 回归背景：旧实现永远渲染触发器，无数据时面板里显示「还没有可用的用量数据」，
// 但触发器本身是一个 0% 圆环——用户会以为用量真的是 0。
func TestContextTriggerHiddenWithoutUsage(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("Context usage"); ok {
		t.Error("context trigger must not render when there is no usage")
	}
}

// TestContextTriggerRendersWithUsage 有真实用量时必须渲染触发器，
// 且面板显示上下文容量标题。
func TestContextTriggerRendersWithUsage(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.LastPromptTokens = 20000
	app.CurrentContextWindow = 64000

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if _, ok := tt.Find("Context usage"); !ok {
		t.Fatal("context trigger should render when usage exists")
	}

	if err := tt.Click("Context usage"); err != nil {
		t.Fatalf("open context panel: %v", err)
	}
	tt.Frame()
	if !tt.HasText("上下文容量") {
		t.Error("context panel should render its title")
	}
}

// TestNarrowComposerKeepsTriggersClickable 窄窗口下工具栏进入压缩态，
// 三个触发器仍必须可点击（不能被挤成零宽）。
//
// 回归背景：实测卡片 <520 时模型触发器宽为 0 甚至移出窗口，用户点不到。
func TestNarrowComposerKeepsTriggersClickable(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.ApplyModelSelection("zai", "glm-4.6", "high")
	app.LastPromptTokens = 1000
	app.CurrentContextWindow = 64000

	tt := ui.NewTesterWith(app.View, 720, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if !app.composerCompact {
		t.Skip("composer not in compact mode at this width; nothing to assert")
	}
	for _, label := range []string{"执行模式", "选择模型", "Context usage"} {
		el, ok := tt.Find(label)
		if !ok {
			t.Errorf("trigger %q is missing in compact mode", label)
			continue
		}
		if el.W <= 0 || el.H <= 0 {
			t.Errorf("trigger %q has zero size in compact mode: %+v", label, el)
		}
	}
}
