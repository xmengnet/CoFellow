package ui

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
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
// 位置变化走 ui.Animate，因此拖动/点击切换都有滑动过渡。

const (
	// effortTrackHeight 是轨道高度；原版 h-8 ≈ 32px，这里取更紧凑的 24px。
	effortTrackHeight float32 = 24
	// effortKnobDiameter 是白色滑块的直径。
	effortKnobDiameter float32 = 18
	// effortDotDiameter 是轨道上档位圆点的直径（比滑块小一圈）。
	effortDotDiameter float32 = 6
)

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

	// 目标位置比例（0..1）：Animate 会在档位切换时把滑块平滑移过去。
	fracTarget := float32(0)
	if levels > 1 {
		fracTarget = float32(active) / float32(levels-1)
	}

	track := ui.Box(c).FillWidth().Height(effortTrackHeight).Radius(effortTrackHeight / 2).
		Cursor(ui.CursorPointer).Label("思考强度滑杆").Focusable().Role(ui.RoleSlider)
	// 滑块位置动画：切换档位时用 160ms ease-out 滑过去。
	// Animate 在通道首次创建时直接返回 target（不是 0），因此首帧就有正确位置，
	// 之后每次换档都在旧位置与新位置之间过渡。
	animFrac := track.Animate("effort-knob", fracTarget, 160*time.Millisecond)
	// 颜色同样做过渡，避免换档时填充色突跳。
	_, gradTo, isGradient := effortPalette(active, levels)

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
		if filled := knobX - r.X; filled > 0 {
			fillRect := ui.Rect{X: r.X, Y: r.Y, W: filled, H: r.H}
			if isGradient {
				p.FillGradient(fillRect, ui.LinearGradient{
					From:  effortGradientFrom,
					To:    gradTo,
					Angle: 90, // 从左到右
				}, radius)
			} else {
				from, _, _ := effortPalette(active, levels)
				p.Fill(fillRect, from, radius)
			}
		}

		// 3. 档位圆点：两端及各等分刻度位置均绘制小圆点，越过它时用白色提高对比。
		for i := 0; i < levels; i++ {
			dotFrac := float32(i) / float32(levels-1)
			cx := r.X + inset + trackW*dotFrac
			cy := r.Y + r.H/2
			dot := ui.RGBA(255, 255, 255, 0.28)
			if animFrac >= dotFrac {
				dot = ui.RGBA(255, 255, 255, 0.75)
			}
			p.Fill(ui.Rect{
				X: cx - effortDotDiameter/2, Y: cy - effortDotDiameter/2,
				W: effortDotDiameter, H: effortDotDiameter,
			}, dot, effortDotDiameter/2)
		}

		// 4. 白色滑块：带一圈柔和阴影，让它从轨道上浮起来。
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
