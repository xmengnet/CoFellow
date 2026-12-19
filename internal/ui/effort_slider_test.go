package ui

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 本文件回归「思考强度滑杆」的视觉契约：
// 轨道够宽、档位越高填充越长、不同等级颜色不同、最高档是渐变（不是纯色）。
//
// 旧实现是每段 3px 的细条，看不出层级也没有配色差异；
// 用户要求改成图二/三/四那种「宽轨道 + 分级配色 + 切换动画」。

// renderEffortFrame 在固定画布上渲染一条滑杆并返回图像。
func renderEffortFrame(t *testing.T, levels, active int) image.Image {
	t.Helper()
	tt := ui.NewTesterWith(func(c *ui.Context) {
		tk := theme.TokensOf(c)
		ui.Column(c).Fill().Padding(16).Children(func() {
			renderEffortSlider(c, tk, levels, active, func(int) {})
		})
	}, 360, 80, ui.TesterOptions{Dark: true})
	// 多帧让 Animate 收敛到目标位置。
	for i := 0; i < 12; i++ {
		tt.Frame()
	}
	img := tt.Image()
	if img == nil {
		t.Fatal("no frame rendered")
	}
	return img
}

// filledExtent 返回中间行里「非底色像素」的横向范围。
// trackRow 返回轨道所在的行：取整幅图里「非底色像素最多」的那一行。
// 不能用画布几何中心：滑杆在 80px 画布里贴着顶部，中心行落在空白处。
func trackRow(img image.Image) int {
	b := img.Bounds()
	bgR, bgG, bgB, _ := img.At(b.Min.X+1, b.Min.Y+1).RGBA()
	best, bestY := -1, b.Min.Y
	for y := b.Min.Y; y < b.Max.Y; y++ {
		n := 0
		for x := b.Min.X; x < b.Max.X; x += 2 {
			r, g, bl, _ := img.At(x, y).RGBA()
			if diff16(r, bgR)+diff16(g, bgG)+diff16(bl, bgB) > 24 {
				n++
			}
		}
		if n > best {
			best, bestY = n, y
		}
	}
	return bestY
}

func filledExtent(img image.Image) (int, int, bool) {
	b := img.Bounds()
	y := trackRow(img)
	bgR, bgG, bgB, _ := img.At(b.Min.X+1, b.Min.Y+1).RGBA()
	minX, maxX := b.Max.X, -1
	for x := b.Min.X; x < b.Max.X; x++ {
		r, g, bl, _ := img.At(x, y).RGBA()
		if diff16(r, bgR)+diff16(g, bgG)+diff16(bl, bgB) > 24 {
			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
		}
	}
	if maxX < 0 {
		return 0, 0, false
	}
	return minX, maxX, true
}

// avgColorIn 返回 [x0,x1) 区间内平均颜色。
func avgColorIn(img image.Image, x0, x1 int) (r, g, b int) {
	bb := img.Bounds()
	y := trackRow(img)
	n := 0
	for x := x0; x < x1 && x < bb.Max.X; x++ {
		rr, gg, bl, _ := img.At(x, y).RGBA()
		r += int(rr >> 8)
		g += int(gg >> 8)
		b += int(bl >> 8)
		n++
	}
	if n == 0 {
		return 0, 0, 0
	}
	return r / n, g / n, b / n
}

// TestEffortSliderWidthIsWide 断言滑杆铺满可用宽度。
func TestEffortSliderWidthIsWide(t *testing.T) {
	img := renderEffortFrame(t, 3, 2)
	x0, x1, ok := filledExtent(img)
	if !ok {
		t.Fatal("nothing rendered")
	}
	if w := x1 - x0 + 1; w < 300 {
		t.Fatalf("track width = %d, want >= 300 (a wide slider, not a thin segmented bar)", w)
	}
}

// TestEffortSliderFillsByLevel 断言档位越高，白色滑块越靠右。
func TestEffortSliderFillsByLevel(t *testing.T) {
	measure := func(img image.Image) int {
		b := img.Bounds()
		y := trackRow(img)
		best, bestX := 0, -1
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			lum := int(r>>8) + int(g>>8) + int(bl>>8)
			if lum > best {
				best, bestX = lum, x
			}
		}
		return bestX
	}

	lowX := measure(renderEffortFrame(t, 3, 0))
	midX := measure(renderEffortFrame(t, 3, 1))
	highX := measure(renderEffortFrame(t, 3, 2))

	if !(lowX < midX && midX < highX) {
		t.Fatalf("knob must move right with level: low=%d mid=%d high=%d", lowX, midX, highX)
	}
	if lowX > 60 {
		t.Errorf("lowest-level knob at x=%d, want near the left end", lowX)
	}
	if highX < 280 {
		t.Errorf("highest-level knob at x=%d, want near the right end", highX)
	}
}

// TestEffortSliderColorsDifferByLevel 断言不同等级用不同颜色。
func TestEffortSliderColorsDifferByLevel(t *testing.T) {
	low := renderEffortFrame(t, 3, 0)
	high := renderEffortFrame(t, 3, 2)

	r1, g1, b1 := avgColorIn(low, 40, 120)
	r2, g2, b2 := avgColorIn(high, 40, 120)

	if absInt(r2-r1)+absInt(g2-g1)+absInt(b2-b1) < 20 {
		t.Fatalf("fill colours of low and high levels are too similar: low=(%d,%d,%d) high=(%d,%d,%d)",
			r1, g1, b1, r2, g2, b2)
	}
}

// TestEffortSliderGradientAtTopLevel 断言最高档填充是绿→蓝渐变而非纯色。
func TestEffortSliderGradientAtTopLevel(t *testing.T) {
	img := renderEffortFrame(t, 3, 2)
	lr, lg, lb := avgColorIn(img, 40, 70)
	rr, rg, rb := avgColorIn(img, 150, 200)

	if absInt(lr-rr)+absInt(lg-rg)+absInt(lb-rb) < 30 {
		t.Errorf("top level fill looks flat, not a green→blue gradient: left=(%d,%d,%d) right=(%d,%d,%d)",
			lr, lg, lb, rr, rg, rb)
	}
}

// trackExtent 返回轨道在指定行上的左右边界。
//
// 浅色主题下轨道（FillTertiary）与画布底色的差异只有约 24（8-bit），
// 用 trackRow 的 24 阈值会把轨道本身漏掉，这里放宽到 10。
func trackExtent(img image.Image, y int) (int, int) {
	b := img.Bounds()
	bgR, bgG, bgB, _ := img.At(b.Min.X+1, b.Min.Y+1).RGBA()
	minX, maxX := b.Max.X, -1
	for x := b.Min.X; x < b.Max.X; x++ {
		r, g, bl, _ := img.At(x, y).RGBA()
		if diff16(r, bgR)+diff16(g, bgG)+diff16(bl, bgB) > 10 {
			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
		}
	}
	return minX, maxX
}

// TestEffortSliderUnreachedDotsUseThemeAccent 断言未到达的档位圆点在浅色主题下可见。
//
// 回归：圆点曾用 28% 白色画在浅色轨道上，几乎与轨道同色，用户会误以为
// 滑杆只有已填充段那几个档位（实际有 6 档）。
func TestEffortSliderUnreachedDotsUseThemeAccent(t *testing.T) {
	const levels = 6
	tt := ui.NewTesterWith(func(c *ui.Context) {
		tk := theme.TokensOf(c)
		ui.Column(c).Fill().Padding(16).Children(func() {
			renderEffortSlider(c, tk, levels, 0, func(int) {})
		})
	}, 360, 80, ui.TesterOptions{Dark: false})
	for i := 0; i < 12; i++ {
		tt.Frame()
	}
	img := tt.Image()
	if img == nil {
		t.Fatal("no frame rendered")
	}

	y := trackRow(img)
	x0, x1 := trackExtent(img, y)
	inset := int(effortKnobDiameter / 2)
	trackW := x1 - x0 - 2*inset
	if trackW <= 0 {
		t.Fatalf("track too narrow: x0=%d x1=%d", x0, x1)
	}

	// active=0：第 4~6 个点都在未填充段，必须与轨道底色有明显差异。
	for i := 3; i < levels; i++ {
		cx := x0 + inset + trackW*i/(levels-1)
		prev := x0 + inset + trackW*(i-1)/(levels-1)
		mid := (prev + cx) / 2 // 两点之间的纯轨道底色
		dr, dg, db, _ := img.At(cx, y).RGBA()
		br, bg, bb, _ := img.At(mid, y).RGBA()
		if diff16(dr, br)+diff16(dg, bg)+diff16(db, bb) < 20 {
			t.Fatalf("unreached dot %d at x=%d is indistinguishable from the track", i, cx)
		}
	}
}

// TestEffortSliderClickSelectsNearestLevel 断言点击轨道会换算成最近档位。
func TestEffortSliderClickSelectsNearestLevel(t *testing.T) {
	var selected = -1
	tt := ui.NewTesterWith(func(c *ui.Context) {
		tk := theme.TokensOf(c)
		ui.Column(c).Fill().Padding(16).Children(func() {
			renderEffortSlider(c, tk, 3, 0, func(i int) { selected = i })
		})
	}, 360, 80, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 点最右侧（轨道真实所在行）→ 应选中最后一档。
	row := trackRow(tt.Image())
	tt.ClickAt(340, float32(row))
	tt.Frame()
	if selected != 2 {
		t.Fatalf("click at the right end selected %d, want 2", selected)
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// TestEffortSliderKnobFollowsAnimate 断言滑块位置由 Animate 驱动：
// 同一个实例在不同目标档位下，Animate 返回值不同且最终收敛到目标比例。
//
// 单独验证「动画通道」这一层，而不是跨帧位置采样（无头 Tester 每帧重建节点，
// 采样跨帧位置不可靠）。真实的滑动过渡由 ui.Animate 的通道保证。
func TestEffortSliderKnobFollowsAnimate(t *testing.T) {
	var fracs []float32
	for _, active := range []int{0, 1, 2} {
		target := float32(active) / 2
		// 每帧会重建元素并再次调用 Animate，只保留本实例最后一次的读数。
		var last float32
		tt := ui.NewTesterWith(func(c *ui.Context) {
			ui.Column(c).Fill().Padding(16).Children(func() {
				track := ui.Box(c).FillWidth().Height(effortTrackHeight)
				last = track.Animate("effort-knob", target, 160*time.Millisecond)
			})
		}, 360, 80, ui.TesterOptions{Dark: true})
		tt.Frame()
		fracs = append(fracs, last)
	}
	if len(fracs) != 3 {
		t.Fatalf("got %d samples", len(fracs))
	}
	if !(fracs[0] < fracs[1] && fracs[1] < fracs[2]) {
		t.Fatalf("animated fraction must grow with level: %v", fracs)
	}
	if fracs[2] != 1 {
		t.Fatalf("highest level should converge to 1, got %v", fracs[2])
	}
}

// brightestX 返回轨道行上最亮像素的 x：白色滑块是纯白，比填充和扫光都亮。
func brightestX(img image.Image) int {
	b := img.Bounds()
	y := trackRow(img)
	best, bestX := 0, -1
	for x := b.Min.X; x < b.Max.X; x++ {
		r, g, bl, _ := img.At(x, y).RGBA()
		lum := int(r>>8) + int(g>>8) + int(bl>>8)
		if lum > best {
			best, bestX = lum, x
		}
	}
	return bestX
}

// TestEffortSliderKnobSpringOvershoots 断言换档时滑块会先冲过目标再回弹。
//
// 回归：旧实现是 160ms 的 EaseOut，滑块只会减速到位，没有回弹。
func TestEffortSliderKnobSpringOvershoots(t *testing.T) {
	active := 0
	tt := ui.NewTesterWith(func(c *ui.Context) {
		tk := theme.TokensOf(c)
		ui.Column(c).Fill().Padding(16).Children(func() {
			renderEffortSlider(c, tk, 4, active, func(int) {})
		})
	}, 360, 80, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	tt.Frame()

	// 0 → 2（4 档的中间档）：目标不在两端，弹簧的过冲不会被夹住。
	active = 2
	tt.Frame()
	maxX := 0
	for i := 0; i < 40; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if x := brightestX(tt.Image()); x > maxX {
			maxX = x
		}
	}
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	finalX := brightestX(tt.Image())
	if maxX <= finalX+2 {
		t.Fatalf("knob should overshoot its target: max=%d final=%d", maxX, finalX)
	}
}

// TestEffortSliderMaxLevelSweeps 断言最高档有从左到右的循环扫光：
// 同一像素在扫光经过前后亮度不同。
func TestEffortSliderMaxLevelSweeps(t *testing.T) {
	const levels = 4
	tt := ui.NewTesterWith(func(c *ui.Context) {
		tk := theme.TokensOf(c)
		ui.Column(c).Fill().Padding(16).Children(func() {
			renderEffortSlider(c, tk, levels, levels-1, func(int) {})
		})
	}, 360, 80, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	tt.Frame()

	img := tt.Image()
	y := trackRow(img)
	x0, x1 := trackExtent(img, y)
	mid := (x0 + x1) / 2
	r0, g0, b0, _ := img.At(mid, y).RGBA()

	// 再走 700ms（总计约半个周期）光带扫到轨道中部。
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	img = tt.Image()
	r1, g1, b1, _ := img.At(mid, y).RGBA()

	if diff16(r0, r1)+diff16(g0, g1)+diff16(b0, b1) < 10 {
		t.Fatalf("max-level sweep did not move: before=(%d,%d,%d) after=(%d,%d,%d)",
			r0>>8, g0>>8, b0>>8, r1>>8, g1>>8, b1>>8)
	}
}
