package ui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestSettingsContentScrollReachesBottom 回归「设置页最下面内容滚不上来」。
//
// 2026-12-01 的现象：常规页滚到底后，「关闭主窗口时」这一行仍被面板底边裁掉，
// 不论怎么继续滚动都看不到卡片下沿。原因是内容列的滚动区用了 Fill()——
// Fill 把高度设成父容器的 100%，而父列还带着 48px 面包屑，滚动区实际比可用
// 空间高 48px，底部这一段落在面板裁剪区外。
//
// 断言滚到底后，最后一行的标题必须落在「面板底边减去页面内边距」之上，
// 即整行和它下面的留白都在可视区内。
func TestSettingsContentScrollReachesBottom(t *testing.T) {
	for _, tc := range []struct{ w, h int }{{1180, 800}, {900, 620}} {
		tc := tc
		t.Run(fmt.Sprintf("%dx%d", tc.w, tc.h), func(t *testing.T) {
			withTempHome(t)
			app := NewChatApp(nil, nil, nil, nil)
			app.OpenSettings(SettingsSectionGeneral)

			tt := ui.NewTesterWith(app.View, tc.w, tc.h, ui.TesterOptions{Dark: true})
			tt.Frame()
			// 多滚几帧，确保到达滚动上限而不是只滚了一屏。
			for i := 0; i < 20; i++ {
				tt.Move(float32(tc.w)/2, float32(tc.h)/2)
				tt.Scroll(float32(tc.w)/2, float32(tc.h)/2, 0, 300)
				tt.Frame()
			}

			last, ok := tt.Find("关闭主窗口时")
			if !ok {
				t.Fatalf("常规页没有渲染「关闭主窗口时」")
			}
			_, panelH := settingsPanelSize(float32(tc.w), float32(tc.h))
			panelBottom := (float32(tc.h)-panelH)/2 + panelH
			if got := last.Y + last.H; got > panelBottom-settingsPagePadding {
				t.Fatalf("最后一行被裁切：标题底边 %.1f，面板底边 %.1f（至少应留 %.0f 内边距）",
					got, panelBottom, settingsPagePadding)
			}
		})
	}
}
