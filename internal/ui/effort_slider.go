package ui

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/locales"
)

// 本文件实现「思考强度」的宽滑杆（docs/ui-reference/13-composer-model-switch.md §4.5）。
//
// 原版语义（对照文档，此前未完成）：
//   - 轨道 + 圆点 + 白色滑块；
//   - 不同档位不同颜色；
//   - 最高档（最高思考强度）用绿→蓝渐变；
//   - 切换时有过渡动画。
//
// 旧实现是窄面板里的分段细条（每段一个 3px 短棒），既看不出层级，也没有配色与动效。
// 这里改成自绘轨道：一次绘制圆角宽轨 + 分级填充 + 轨道上的档位圆点 + 白色滑块，
// 位置变化走弹簧动画，因此拖动/点击切换都有回弹过渡。

const (
	// effortTrackHeight 是轨道高度；原版 h-8 ≈ 32px，这里取更紧凑的 24px。
	effortTrackHeight float32 = 24
	// effortKnobDiameter 是白色滑块的直径。
	effortKnobDiameter float32 = 18
	// effortDotDiameter 是轨道上档位圆点的直径（比滑块小一圈）。
	effortDotDiameter float32 = 6
	// effortSweepPeriod 是最高档扫光的循环周期。
	effortSweepPeriod = 2600 * time.Millisecond
)

// effortKnobSpring 是滑块换档的弹簧：比原来的 160ms 缓动更有回弹感，
// 快速连点时保留速度，不会每次从零起步。
var effortKnobSpring = ui.Animation{Spring: ui.SpringOptions{
	Duration: 360 * time.Millisecond,
	Bounce:   0.2,
}}

// effortDotKey 是每个档位圆点缩放动画的键。
type effortDotKey int

// effortLevelTextWidth 是档位文字的固定宽度：最宽是「最高」「关闭」两个汉字。
const effortLevelTextWidth float32 = 30

// renderEffortLevelText 渲染档位文字，切换时做从上到下的滚动动画。
//
// 固定宽度 + 右对齐：档位名长短不一（低/最高），不固定宽度会让标题行左右跳动。
// ContentTransition 的 Numeric 模式只滚动变化的字符，Down 让新文字从上方滑入。
func renderEffortLevelText(c *ui.Context, tk *theme.Tokens, label string) {
	ui.Row(c).Width(effortLevelTextWidth).Justify(ui.End).Clip().Children(func() {
		display.Text(c, label, display.TextProps{FontSize: FontSmall, Strong: true}).
			SingleLine().
			TextColor(tk.Text).
			ContentTransition(ui.ContentTransition{Numeric: true, Down: true})
	})
}

// effortPalette 返回某一档位对应的强调色。
//
// 配色梯度：低 → 冷灰蓝，中 → 青绿，高 → 亮绿，最高 → 渐变终点蓝。
// 用色相递进而不是明度递进，方便一眼看出「更强的思考」。
func effortPalette(index, total int) (ui.Color, ui.Color, bool) {
	// 最高档返回渐变两端（第二个返回值是渐变终点），third 为 true 表示渐变。
	if total > 1 && index == total-1 {
		return ui.RGB(52, 199, 123), ui.RGB(38, 154, 255), true
	}
	switch {
	case total <= 1:
		return ui.RGB(52, 199, 123), ui.Color{}, false
	case index == 0:
		return ui.RGB(138, 148, 168), ui.Color{}, false
	case index*2 < total:
		return ui.RGB(96, 176, 200), ui.Color{}, false
	default:
		return ui.RGB(52, 199, 123), ui.Color{}, false
	}
}

// renderEffortSlider 渲染一条宽滑杆。
//
// levels 是档位列表（已按强度排序），active 是当前档位下标。
// onSelect(index) 在用户点选某档时回调；调用方负责落盘与刷新。
func renderEffortSlider(c *ui.Context, tk *theme.Tokens, levels int, active int, onSelect func(index int)) {
	if levels <= 1 {
		return
	}
	if active < 0 {
		active = 0
	}
	if active >= levels {
		active = levels - 1
	}

	// 目标位置比例（0..1）：弹簧会在档位切换时把滑块平滑移过去。
	fracTarget := float32(0)
	if levels > 1 {
		fracTarget = float32(active) / float32(levels-1)
	}

	track := ui.Box(c).FillWidth().Height(effortTrackHeight).Radius(effortTrackHeight / 2).
		Cursor(ui.CursorPointer).Label(locales.EffortSliderLabel()).Focusable().Role(ui.RoleSlider)
	// 滑块位置：弹簧动画，换档时带一点回弹；快速连点保留速度。
	animFrac := track.AnimateTo("effort-knob", fracTarget, effortKnobSpring)
	// 填充色同样做过渡，避免换档时颜色突跳。
	fillFrom, gradTo, isGradient := effortPalette(active, levels)
	animFrom := track.AnimateColor("effort-fill", fillFrom, ui.Animation{
		Duration: 220 * time.Millisecond,
		Ease:     ui.EaseOut,
	})
	// 每个圆点的缩放：越过它时放大到 1.5 倍，退回时缩回。
	dotScales := make([]float32, levels)
	for i := range dotScales {
		target := float32(0)
		if animFrac >= float32(i)/float32(levels-1) {
			target = 1
		}
		dotScales[i] = track.Animate(effortDotKey(i), target, 180*time.Millisecond)
	}
	// 最高档：从左到右循环扫光。sweep < 0 表示不画。
	sweep := float32(-1)
	if active == levels-1 {
		sweep = track.Loop("effort-sweep", effortSweepPeriod, ui.EaseInOut)
	}

	track.Draw(func(p *ui.Painter, r ui.Rect) {
		// Draw 每帧都会拿到本帧的盒子，用它把宽度缓存给点击换算使用
		// （不能在点击回调里读 Element.LayoutBounds，句柄已过期）。
		effortLastTrackWidth = r.W
		radius := effortTrackHeight / 2
		knobRadius := effortKnobDiameter / 2
		inset := knobRadius
		trackW := r.W - 2*inset

		// 1. 底轨：弱填充，让未到达的部分保持可读。
		p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H}, tk.FillTertiary, radius)

		// 2. 已到达的部分：按档位着色；最高档用绿→蓝渐变。
		knobX := r.X + inset + trackW*animFrac
		// 弹簧会过冲：把滑块夹在轨道内，避免滑出面板。
		knobX = max(r.X+inset, min(knobX, r.X+r.W-inset))
		if filled := knobX - r.X; filled > 0 {
			fillRect := ui.Rect{X: r.X, Y: r.Y, W: filled, H: r.H}
			if isGradient {
				p.FillGradient(fillRect, ui.LinearGradient{
					From:  effortGradientFrom,
					To:    gradTo,
					Angle: 90, // 从左到右
				}, radius)
			} else {
				p.Fill(fillRect, animFrom, radius)
			}
		}

		// 3. 最高档扫光：一条柔和的白色光带从左到右循环，裁在轨道内。
		if sweep >= 0 {
			bandW := r.W * 0.55
			x := r.X - bandW + (r.W+bandW)*sweep
			p.Clip(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H}, radius, func() {
				p.FillGradient(ui.Rect{X: x, Y: r.Y, W: bandW, H: r.H}, ui.LinearGradient{
					Angle: 90,
					Stops: []ui.GradientStop{
						{Color: ui.RGBA(255, 255, 255, 0), At: 0},
						{Color: ui.RGBA(255, 255, 255, 0.5), At: 0.5},
						{Color: ui.RGBA(255, 255, 255, 0), At: 1},
					},
				}, 0)
			})
		}

		// 4. 档位圆点：两端及各等分刻度位置均绘制小圆点，越过它时用白色提高对比。
		// 未到达的圆点用主题强调色（tk.Blue）半透明绘制：之前是 28% 白色，
		// 在浅色主题的浅色轨道上几乎不可见，用户会误以为滑杆只有已填充段那几个档位。
		for i := 0; i < levels; i++ {
			dotFrac := float32(i) / float32(levels-1)
			cx := r.X + inset + trackW*dotFrac
			cy := r.Y + r.H/2
			dot := tk.Blue.Alpha(0.6)
			if animFrac >= dotFrac {
				dot = ui.RGBA(255, 255, 255, 0.75)
			}
			d := effortDotDiameter * (1 + 0.5*dotScales[i])
			p.Fill(ui.Rect{
				X: cx - d/2, Y: cy - d/2,
				W: d, H: d,
			}, dot, d/2)
		}

		// 5. 白色滑块：带一圈柔和阴影，让它从轨道上浮起来。
		cy := r.Y + r.H/2
		p.Fill(ui.Rect{
			X: knobX - knobRadius, Y: cy - knobRadius - 1,
			W: effortKnobDiameter, H: effortKnobDiameter,
		}, ui.RGBA(0, 0, 0, 0.18), knobRadius)
		p.Fill(ui.Rect{
			X: knobX - knobRadius, Y: cy - knobRadius,
			W: effortKnobDiameter, H: effortKnobDiameter,
		}, ui.RGB(255, 255, 255), knobRadius)
	})

	// 点击任一点换算成最近的档位（含首尾，便于点轨道两端）。
	//
	// 关键：InputEvent 的 X/Y 已经是「相对于元素盒」的坐标（见 mygo handler.go），
	// 因此这里不需要（也不能）调用 track.LayoutBounds()——
	// Element 只在构建帧内有效，回调触发时句柄已过期（mygo 会 panic）。
	// 宽度通过下面的稳定常量推算：轨道铺满父列，用事件 X 配合首帧测得的宽度即可。
	track.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputPointerDown || ev.Button != 0 {
			return false
		}
		// 累计宽度：本帧若还没排版（首帧），用上一帧缓存值兜底。
		w := effortLastTrackWidth
		const knobR = effortKnobDiameter / 2
		if w <= 0 {
			return false
		}
		usable := w - effortKnobDiameter
		if usable <= 0 {
			return false
		}
		frac := (ev.X - knobR) / usable
		idx := int(math.Round(float64(frac) * float64(levels-1)))
		if idx < 0 {
			idx = 0
		}
		if idx > levels-1 {
			idx = levels - 1
		}
		if idx != active {
			onSelect(idx)
		}
		return true
	})
}

// effortLastTrackWidth 缓存最近一帧测得的轨道宽度，供点击换算。
// mygo 的 InputEvent 只给相对坐标，不给元素尺寸，因此需要这里补一个宽度来源。
var effortLastTrackWidth float32

// effortGradientFrom 是最高档渐变起点（与 effortPalette 的起点保持一致）。
var effortGradientFrom = ui.RGB(52, 199, 123)
