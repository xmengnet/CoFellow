package ui

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 主视图（自动化 / 插件市场 / 知识库）的页面底色必须与会话列一致。
//
// 会话列铺的是 BgContainer；这几页如果自己再铺一层 BgLayout，在「容器色与
// 布局色差很大」的浅色主题里会被割成两块（Dracula Alucard：
// BgContainer #fffbeb 奶油 vs BgLayout #dedccf 灰米，正文整块发灰）。
func TestMainTabs_MatchConversationBackground(t *testing.T) {
	// 采样点选在会话列最左侧的页面留白：距侧栏 12px，位于各页 24px 内边距内，
	// 不会被卡片、空状态或右侧滚动条覆盖。
	const sampleX = int(SidebarDefaultWidth) + 12
	const sampleY = 400

	sample := func(app *ChatApp) (color.RGBA, bool) {
		tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: false})
		tt.Frame()
		img := tt.Image()
		if img == nil {
			return color.RGBA{}, false
		}
		return img.RGBAAt(sampleX, sampleY), true
	}

	want, ok := sample(NewChatApp(nil, nil, nil, nil))
	if !ok {
		t.Fatal("会话页没有可采样的帧缓冲")
	}

	tabs := []struct {
		name string
		open func(*ChatApp)
	}{
		{"自动化", func(app *ChatApp) { app.ActiveTab = 1 }},
		{"插件市场", func(app *ChatApp) { app.OpenPluginStore() }},
		{"知识库", func(app *ChatApp) { app.OpenKnowledgePage() }},
	}
	for _, tab := range tabs {
		app := NewChatApp(nil, nil, nil, nil)
		tab.open(app)
		got, ok := sample(app)
		if !ok {
			t.Fatalf("%s：没有可采样的帧缓冲", tab.name)
		}
		if got != want {
			t.Errorf("%s 页面底色 %v 与会话列 %v 不一致（应统一走 BgContainer）",
				tab.name, got, want)
		}
	}
}
