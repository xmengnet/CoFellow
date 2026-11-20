package ui

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 本文件回归「草稿态问候语未居中」。
//
// 用户截图（窗口 919px 宽）：输入卡左右边缘 32/899（中心 466），
// 而问候语文字块在 48..401（中心 230）——文字贴着列左边写，整块明显偏左。
// 根因：外层 Column 只是把固定宽度 cardWidth 的块居中，
// 块内 Text 默认铺满列宽后左对齐；缺的是文本行自身居中对齐。

// TestDraftGreetingIsHorizontallyCentered 用实际渲染帧测量问候语的水平中心，
// 断言它与输入卡中心基本重合。
func TestDraftGreetingIsHorizontallyCentered(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	// 草稿态：无消息、非流式；输入框留空以渲染空态。
	app.Messages = nil
	clearSessionRunning(app)
	app.Input = ""

	const width, height = 919, 380
	tester := ui.NewTesterWith(app.View, width, height, ui.TesterOptions{Dark: false})
	// 首帧建立布局，次帧稳定测量。
	tester.Frame()
	time.Sleep(30 * time.Millisecond)
	tester.Frame()

	img := tester.Image()
	if img == nil {
		t.Fatal("expected a rendered frame")
	}
	bounds := img.Bounds()

	// 只量会话列：侧栏与右侧面板也会画出内容，整窗扫描会被它们带偏。
	// 会话列 = 窗口宽 − 侧栏（打开时）− 右侧面板（打开时）。
	colLeft, colRight := conversationColumnBounds(app, float32(width))

	// 问候语在窗口上部（截图里 y ≈ 55..100，窗口高 380）。
	// 用同一纵向区间做检测，避免把输入卡内的文字算进来。
	gx0, gx1, found := inkExtentIn(img, 40, 130, colLeft, colRight)
	if !found {
		t.Fatal("greeting text not found in the top region")
	}

	// 输入卡按纵向区间在中部（截图 y ≈ 165..320）取样。
	cx0, cx1, cardFound := inkExtentIn(img, 160, 320, colLeft, colRight)
	if !cardFound {
		t.Fatal("composer card not found")
	}

	// 居中基准是会话列中心，不是整窗中心（侧栏占据左侧）。
	screenCenter := float64(colLeft+colRight) / 2
	greetingCenter := float64(gx0+gx1) / 2
	cardCenter := float64(cx0+cx1) / 2

	// 允许多行文本/阴影带来的几像素误差。
	const tolerance = 24.0
	if abs(greetingCenter-screenCenter) > tolerance {
		t.Fatalf("greeting center = %.1f (extent %d..%d), want ≈ %.1f (tolerance %.0f); "+
			"card center = %.1f", greetingCenter, gx0, gx1, screenCenter, tolerance, cardCenter)
	}
	if abs(greetingCenter-cardCenter) > tolerance {
		t.Fatalf("greeting center %.1f must align with card center %.1f", greetingCenter, cardCenter)
	}
	_ = bounds
}

// conversationColumnBounds 返回会话列的左右边界（像素）。
//
// 草稿态居中的基准是这一列，不是整窗：左侧还有 264px 侧栏。
// 侧栏/右侧面板是否可见由 ChatApp 的 *Open 字段决定，
// 与 View() 里的布局计算保持同一口径。
func conversationColumnBounds(app *ChatApp, windowWidth float32) (int, int) {
	left := float32(0)
	if app.SidebarOpen && app.SidebarWidth > 0 {
		left = app.SidebarWidth
	}
	right := windowWidth
	if app.SidePaneOpen && app.SidePaneWidth > 0 {
		right = windowWidth - app.SidePaneWidth
	}
	if right <= left {
		right = windowWidth
	}
	return int(left), int(right)
}

// inkExtent 返回 [y0,y1) 区间内「非背景像素」的最小/最大 x 坐标。
// 以局部左上角像素为背景色，避免依赖主题具体配色。
func inkExtent(img image.Image, y0, y1 int) (int, int, bool) {
	b := img.Bounds()
	return inkExtentIn(img, y0, y1, b.Min.X, b.Max.X)
}

// inkExtentIn 与 inkExtent 相同，但把横向扫描限制在 [x0,x1)：
// 只测会话列，避免侧栏/右侧面板的内容把包围盒撑开。
func inkExtentIn(img image.Image, y0, y1, x0, x1 int) (int, int, bool) {
	b := img.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	bgR, bgG, bgB, _ := img.At(b.Min.X, b.Min.Y).RGBA()
	minX, maxX := b.Max.X, -1
	for y := y0; y < y1 && y < b.Max.Y; y++ {
		for x := x0; x < x1; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			// 与背景色差异明显才算「有内容」。
			dr, dg, db := diff16(r, bgR), diff16(g, bgG), diff16(bl, bgB)
			if dr+dg+db > 60 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				break // 每行只需最左命中，后面继续扫最右
			}
		}
		// 从右往左找该行最右命中。
		for x := x1 - 1; x >= x0; x-- {
			r, g, bl, _ := img.At(x, y).RGBA()
			dr, dg, db := diff16(r, bgR), diff16(g, bgG), diff16(bl, bgB)
			if dr+dg+db > 60 {
				if x > maxX {
					maxX = x
				}
				break
			}
		}
	}
	if maxX < 0 {
		return 0, 0, false
	}
	return minX, maxX, true
}

func diff16(a, b uint32) int {
	if a > b {
		return int((a - b) >> 8)
	}
	return int((b - a) >> 8)
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}
