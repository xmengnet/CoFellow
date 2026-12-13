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
