package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestModelDialogScrollsInShortWindow 回归「窗口一矮就够不到底部按钮」。
//
// 旧实现里 appModal 的面板高度完全由内容决定：屏幕短于模型表单时，
// 保存/取消按钮被裁到窗口下沿之外，既点不到也没有任何滚动入口。
// 现在面板限高 90% 且内容区可滚动，滚到底就能看到底部按钮。
func TestModelDialogScrollsInShortWindow(t *testing.T) {
	app, providerID := reasoningTestProviders(t)
	app.OpenModelDialog(providerID, "m1")

	const (
		winW = 1180
		winH = 520
	)
	tt := ui.NewTesterWith(app.View, winW, winH, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	before, ok := tt.Find("保存")
	if !ok {
		t.Fatal("弹窗里找不到「保存」按钮")
	}
	if before.Y+before.H <= winH {
		// 内容没超过视口说明这个窗口尺寸不足以复现问题，测试前提不成立。
		t.Fatalf("窗口 %d 高时内容未溢出（保存按钮已在 y=%.0f 处），无法验证滚动",
			winH, before.Y)
	}

	// 在弹窗内容区滚动到底（Scroll 即时生效，Wheel 则要点时间让它滑过去）。
	tt.Move(winW/2, winH/2)
	tt.Scroll(winW/2, winH/2, 0, 6000)
	tt.Frame()

	after, ok := tt.Find("保存")
	if !ok {
		t.Fatal("滚动后找不到「保存」按钮")
	}
	if after.Y+after.H > winH {
		t.Fatalf("滚动到底后「保存」仍在视口外：y=%.0f h=%.0f 窗口=%d",
			after.Y, after.H, winH)
	}
	if after.Y >= before.Y {
		t.Fatalf("滚动后「保存」没有上移：before y=%.0f after y=%.0f", before.Y, after.Y)
	}
}
