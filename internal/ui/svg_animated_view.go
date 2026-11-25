package ui

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// svgAnimatedDrawState 是单个 SVG 动画视图的逐帧缓存。
// 采样按 60fps 分桶，避免每个绘制回调都解析 XML；有限动画播完后
// 停在末帧，不再请求重绘。
type svgAnimatedDrawState struct {
	plan      *svgAnimPlan
	startedAt time.Time
	bucket    time.Duration
	sampled   *ui.SVG
	finished  bool
	hasBucket bool
}

const svgAnimationFramePeriod = time.Second / 60

// svgAnimatedElement 创建一个纯 Go 原生 SVG 动画元素。
// fallback 是静态解析结果，用于采样 XML 暂时解析失败时保持画面。
func svgAnimatedElement(
	c *ui.Context,
	plan *svgAnimPlan,
	fallback *ui.SVG,
	width, height float32,
	fill bool,
	label string,
	radius float32,
) ui.Element {
	box := ui.Box(c)
	if fill {
		box.Fill()
		box.MaxWidthPercent(100)
	} else {
		box.Size(width, height)
	}
	if radius > 0 {
		box.Radius(radius)
	}
	box.Role(ui.RoleImage).Label(label)

	state := ui.Local(box, "svg-animation", func() *svgAnimatedDrawState {
		return &svgAnimatedDrawState{plan: plan}
	})
	if state == nil || *state == nil {
		return box
	}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		drawSVGAnimation(p, r, plan, fallback, *state)
	})
	return box
}

// drawSVGAnimation 在绘制阶段采样当前时刻并交给 MyGo 原生 SVG 引擎。
// 只有确实有下一帧可播时才请求 AnimationFrame；ReduceMotion 时停在首帧。
func drawSVGAnimation(p *ui.Painter, r ui.Rect, plan *svgAnimPlan, fallback *ui.SVG, state *svgAnimatedDrawState) {
	if state == nil || plan == nil {
		if fallback != nil {
			p.Image(fallback, r, ui.FillBox)
		}
		return
	}
	now := p.Now()
	if state.plan != plan {
		state.plan = plan
		state.sampled = nil
		state.finished = false
		state.hasBucket = false
		state.startedAt = now
	}
	if state.startedAt.IsZero() {
		state.startedAt = now
	}
	reduceMotion := p.Preferences().ReduceMotion
	elapsed := now.Sub(state.startedAt)
	if reduceMotion {
		elapsed = 0
	}
	bucket := elapsed.Truncate(svgAnimationFramePeriod)
	if !state.hasBucket || state.bucket != bucket || state.sampled == nil {
		sampled, finished := plan.sample(elapsed)
		if sampled != "" {
			if svg, err := ui.ParseSVG([]byte(sampled)); err == nil {
				state.sampled = svg
				state.finished = finished
			}
		}
		state.bucket, state.hasBucket = bucket, true
	}
	if state.sampled != nil {
		// 网格给出确定的元素框；这里按 SVG 宽高比 contain，避免拉伸。
		p.Image(state.sampled, containRect(r, state.sampled), ui.FillBox)
	} else if fallback != nil {
		p.Image(fallback, containRect(r, fallback), ui.FillBox)
	}
	if !reduceMotion && !state.finished {
		p.AnimationFrameRate(svgAnimFPS)
	}
}

func containRect(r ui.Rect, svg *ui.SVG) ui.Rect {
	if svg == nil || r.W <= 0 || r.H <= 0 {
		return r
	}
	w, h := svg.Size()
	if w <= 0 || h <= 0 {
		return r
	}
	scale := min(r.W/w, r.H/h)
	dw, dh := w*scale, h*scale
	return ui.Rect{X: r.X + (r.W-dw)/2, Y: r.Y + (r.H-dh)/2, W: dw, H: dh}
}
