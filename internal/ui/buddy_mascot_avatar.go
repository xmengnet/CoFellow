package ui

// buddy_mascot_avatar.go：CoFellow 官方吉祥物（mascot）头像的桌面渲染。
//
// 素材是 30 个 1024×1024 的多色 SVG（5 配色 × 6 状态），内嵌进二进制。
// 与 display.AgentAvatar 那套「单色剪影 + 引擎画眼睛」不同，mascot 是完整插画：
// 状态由「选哪张图」决定，而不是在同一个身体上叠加不同眼睛。
//
// 为什么要预光栅化：SVG 是矢量，但每帧按 40px 重画仍要跑一遍完整解析、
// 路径扁平化与裁剪；侧栏同时出现几十个伙伴，总量不可忽略。这里按 token
// 缓存 256px 的 Bitmap，思路与 assets.AppIconBitmap 一致（见
// assets/assets.go 的 appIconDecodeSide）：只解码一次，之后纯贴图。
//
// 动效是整张图的姿态变换（呼吸/浮动/摇摆），与 AgentAvatar 的 pose 思路相同，
// 但只动整体、不动内部——mascot 的表情已经画在图里了。

import (
	"embed"
	"math"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/buddy"
)

//go:embed assets/mascot/*.svg
var mascotFS embed.FS

const (
	// mascotAssetDir 是素材目录前缀。embed.FS 的路径不能带尾斜杠。
	mascotAssetDir = "assets/mascot"
	// mascotDecodeSide 是缓存位图的解码边长。
	//
	// 侧栏头像 40 DIP，4x 缩放再叠 150% 界面缩放约 240px。256 足够锐利；
	// 30 张全缓存约 7.9MB（256×256×4），实际只解码用到的几张，通常 ≤ 3 张。
	mascotDecodeSide = 256
	// mascotAnimFPS 是伙伴头像的重绘帧率。
	//
	// 头像常驻在侧栏，不能用 Painter.AnimationFrame（按屏幕刷新率整窗重绘，
	// 实测空闲 CPU ~40%）——呼吸/眨眼在 15fps 下与满帧无肉眼差别，
	// 60Hz 屏上正好每 4 个刷新画一帧。
	mascotAnimFPS = float32(15)
)

var (
	mascotMu    sync.Mutex
	mascotCache = map[string]*ui.Bitmap{}
)

// mascotAssetName 把 token 映射成素材文件名（不含目录与后缀）。
func mascotAssetName(p buddy.MascotPalette, state buddy.MascotState) string {
	palette := "coral"
	switch p {
	case buddy.MascotPaletteForest:
		palette = "forest"
	case buddy.MascotPaletteSky:
		palette = "sky"
	case buddy.MascotPaletteLilac:
		palette = "lilac"
	case buddy.MascotPaletteButter:
		palette = "butter"
	}
	st := string(state)
	if st == "" {
		st = string(buddy.MascotIdle)
	}
	return palette + "-" + st
}

// Mascot 表情轮播：让一个固定表情的角色「活」起来。
//
// 素材提供了 6 个表情（idle/work/think/wow/happy/sleep），但如果只把 token 里
// 那一个表情整张上下挪动，看起来就是一张静态图在晃——用户明确反馈「太垃圾」。
// 真正让它有生命感的是**换表情**，就像原版 Lobe 的 AgentAvatar 会眨眼、东张西望：
//
//   - idle：主体 idle，每隔几秒眨眼一次（借用 sleep 的眯眼帧，时长很短）；
//     偶尔笑一下（happy 帧）再回到 idle，像人一样有微表情。
//   - work：交替 work/idle，模拟「低头看屏幕—抬头」。
//   - think：think 帧 + 较大幅度摇摆。
//   - happy：happy 帧 + 跳跃。
//   - sleep：sleep 帧 + 缓慢呼吸。
//   - wow：wow 帧 + 弹一下。
//
// 所有时间点都由「秒数取模」推导，因此不需要任何状态机或每帧存储：
// 同一个时刻一定得到同一个结果，便于测试与复现。

// mascotBeat 是一次表情切换：在周期的这一段时间内显示 frame。
type mascotBeat struct {
	// from, to 是周期内的归一化时间区间 [0,1)。
	from, to float32
	frame    buddy.MascotState
}

// mascotCycle 是一个状态的表情轮播表。
type mascotCycle struct {
	dur   float64
	beats []mascotBeat
}

// mascotCycles 定义每个状态的表情轮播。
//
// idle 的节奏是「安静为主、偶有变化」：眨眼要短（0.12s 左右），否则像在睡觉；
// 微笑停留稍长，让用户偶尔捕捉到。不要给 idle 太多花哨切换——侧栏常驻，
// 过于频繁的动画会分散注意力。
var mascotCycles = map[buddy.MascotState]mascotCycle{
	buddy.MascotIdle: {dur: 6.4, beats: []mascotBeat{
		{0.00, 0.55, buddy.MascotIdle},
		{0.55, 0.575, buddy.MascotSleep}, // 眨眼：约 0.16s
		{0.575, 0.86, buddy.MascotIdle},
		{0.86, 0.95, buddy.MascotHappy}, // 微笑一下
		{0.95, 1.00, buddy.MascotIdle},
	}},
	buddy.MascotWork: {dur: 2.4, beats: []mascotBeat{
		{0.00, 0.45, buddy.MascotWork},
		{0.45, 0.58, buddy.MascotIdle}, // 抬头看一眼
		{0.58, 1.00, buddy.MascotWork},
	}},
	buddy.MascotThink: {dur: 3.2, beats: []mascotBeat{
		{0.00, 0.70, buddy.MascotThink},
		{0.70, 0.78, buddy.MascotIdle}, // 眨眼（think 本身没有眨眼帧）
		{0.78, 1.00, buddy.MascotThink},
	}},
	buddy.MascotHappy: {dur: 2.8, beats: []mascotBeat{
		{0.00, 0.62, buddy.MascotHappy},
		{0.62, 0.70, buddy.MascotIdle},
		{0.70, 1.00, buddy.MascotHappy},
	}},
	buddy.MascotSleep: {dur: 7.0, beats: []mascotBeat{
		{0.00, 0.88, buddy.MascotSleep},
		{0.88, 0.94, buddy.MascotIdle}, // 睡梦中动一下
		{0.94, 1.00, buddy.MascotSleep},
	}},
	buddy.MascotWow: {dur: 2.6, beats: []mascotBeat{
		{0.00, 0.35, buddy.MascotWow},
		{0.35, 0.42, buddy.MascotIdle},
		{0.42, 0.70, buddy.MascotWow},
		{0.70, 1.00, buddy.MascotIdle},
	}},
}

// mascotFrameAt 返回该状态在 now 时应显示的表情帧。
//
// 表里没定义的状态（以及 animated=false）原样返回 state，绝不因为缺表
// 就退回 idle——那会让 token 里指定的表情失效。
func mascotFrameAt(state buddy.MascotState, now time.Time, animated bool) buddy.MascotState {
	cyc, ok := mascotCycles[state]
	if !ok || !animated || len(cyc.beats) == 0 {
		return state
	}
	u := math.Mod(float64(now.UnixNano())/float64(time.Second)/cyc.dur, 1)
	if u < 0 {
		u += 1
	}
	uf := float32(u)
	for _, b := range cyc.beats {
		if uf >= b.from && uf < b.to {
			return b.frame
		}
	}
	return cyc.beats[len(cyc.beats)-1].frame
}

// renderMascotAvatar 画一个 mascot 头像。
func renderMascotAvatar(c *ui.Context, size float32, p buddy.MascotPalette, state buddy.MascotState, animated bool) {
	if size <= 0 {
		size = 40
	}
	if mascotBitmap(p, state) == nil {
		// 素材缺失时退回圆形占位，绝不 panic：这是渲染路径。
		ui.Box(c).Size(size, size).Shrink(0).Radius(size / 2).
			Background(ui.Hex("#FF6B4A").Alpha(0.25))
		return
	}
	// 表情帧在绘制时才决定：同一帧内多次调用拿到同一结果，帧间才变化。
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) {
		if animated {
			// 必须用 AnimationFrameRate 而不是 AnimationFrame：后者要求
			// 「按屏幕刷新率重绘整窗」（Painter.AnimationFrame 会把
			// repaintFull 置位），而伙伴头像常驻在侧栏——实测空闲时 CPU
			// 约 40%、GPU 20%+ 全花在一支 40px 的呼吸动画上。
			// AnimationFrameRate 既是局部重绘，也把帧率降到肉眼仍平滑的档位。
			pt.AnimationFrameRate(mascotAnimFPS)
		}
		now := pt.Now()
		frame := mascotFrameAt(state, now, animated)
		bmp := mascotBitmap(p, frame)
		if bmp == nil {
			return
		}
		// 姿态只跟随用户状态（state），不跟随表情帧（frame）。
		//
		// 第一版传的是 frame，结果每换一次表情，位移/缩放函数就整体切换：
		// idle 的呼吸位移在切到 sleep（眨眼）时立刻归零，切到 happy 又从 0
		// 跳到跳跃峰值，一个 6.4s 周期里能看到 4 次 1~1.4 DIP 的突兀位移，
		// 表现为「动画在闪烁」。表情决定画哪张图，姿态决定怎么动，两者必须
		// 各管各的，切换表情时位置才连续。
		pose := mascotTransform(state, now, animated)
		// 以底边中点为轴心：角色是一尊小立像，缩放/旋转轴落在脚下最自然。
		cx, cy := r.X+r.W/2, r.Y+r.H
		pt.Transform(pose, cx, cy, func() {
			pt.Image(bmp, r, ui.Contain)
		})
	})
}

// mascotTransform 返回某状态在当前时刻的整图姿态。
//
// 幅度是按「40 DIP 头像」定的：位移至少 1.5 DIP、缩放至少 2%，否则在
// HiDPI 上只有零点几像素，用户看到的是一张完全静止的图（第一版就是
// 因为 idle 只给了 0.8% 缩放而看起来不动）。
func mascotTransform(state buddy.MascotState, now time.Time, animated bool) ui.Transform {
	pose := mascotPose(state, now, animated)
	return ui.Scaling(pose.sx, pose.sy).Then(ui.Rotation(pose.rot)).Then(ui.Translation(pose.tx, pose.ty))
}

// mascotPoseValues 是一个状态在某一时刻的姿态分量。
//
// 单独拆出来是为了可测：ui.Transform 不暴露矩阵，测试拿不到位移/缩放，
// 而「切帧时姿态跳变」正是这一类数值不连续导致的（见
// TestMascotPoseIgnoresFrame 与 TestMascotPoseHasNoDCBias）。
type mascotPoseValues struct {
	sx, sy, rot, tx, ty float32
}

// mascotPose 计算某状态在某时刻的姿态分量。
//
// t 是自纪元起的秒数。各状态周期互不整除，因此不做预取模——预取模会让
// 波形在模的边界跳一下。
func mascotPose(state buddy.MascotState, now time.Time, animated bool) mascotPoseValues {
	if !animated {
		return mascotPoseValues{sx: 1, sy: 1}
	}
	t := float64(now.UnixNano()) / float64(time.Second)
	var v mascotPoseValues
	switch state {
	case buddy.MascotWork:
		// 900ms 快速小幅上下跳动，像在专注敲键盘。
		//
		// 用 sin 直接驱动位移，不加直流偏置：带偏置会让常态就悬在半空，
		// 一旦切到别的状态就「落」下来，看起来像闪了一下。
		w := float32(math.Sin(t * 2 * math.Pi / 0.9))
		v.ty = -1.0 * w
		v.sx, v.sy = 1+0.015*w, 1-0.018*w
	case buddy.MascotThink:
		// 1.6s 思考：上下浮 + 左右摇摆。
		//
		// 必须带横向分量与缩放：角色本身竖直对称，只做竖直位移和几度旋转
		// 在 40px 下几乎测不出像素差（第一版就是这么写的，实测 0% 变化）。
		w := float32(math.Sin(t * 2 * math.Pi / 1.6))
		v.ty = -3.0 * w
		v.rot = 4.0 * w
		v.sy = 1 + 0.018*w
		v.sx = 1 - 0.012*w
	case buddy.MascotWow:
		// 1.2s 弹一下：前 40% 放大冲高，之后回到静止，留出「定住」的观感。
		//
		// 用 40% 而不是 30%：同样幅度下，动作时间越长单帧变化越小。
		// 40px 头像上 0.5 DIP 的单帧位移就是可见的顿挫了。
		if u := math.Mod(t, 1.2) / 1.2; u < 0.4 {
			k := float32(math.Sin(u / 0.4 * math.Pi))
			v.sx, v.sy = 1+0.055*k, 1+0.042*k
			v.ty = -1.4 * k
		}
	case buddy.MascotHappy:
		// 1.6s 小跳一次：跳起后落地，剩下 60% 静止（像开心地蹦一下就停）。
		//
		// 幅度 2 DIP 是按 40px 头像定的：第一版给 5.5 DIP（占头像高度 14%），
		// 在侧栏里看着像整个块在抖动，而不是「轻轻跳一下」。
		if u := math.Mod(t, 1.6); u < 0.6 {
			k := float32(math.Sin(u / 0.6 * math.Pi))
			v.ty = -2.0 * k
			v.sy = 1 + 0.030*k
			v.sx = 1 - 0.018*k
		}
	case buddy.MascotSleep:
		// 3.6s 极慢起伏（睡觉时的呼吸）。
		w := float32(math.Sin(t * 2 * math.Pi / 3.6))
		v.sy = 1 + 0.030*w
		v.sx = 1 + 0.018*w
	default:
		// idle：2.4s 呼吸。纵向 2.2% + 位移 0.9 DIP。
		//
		// 位移不加直流偏置：第一版写的是 -1.2*(w*0.5+0.5)，常态被抬起
		// 0.6~1.2 DIP；切到不含位移的表情帧时瞬间归零，就是「闪一下」。
		w := float32(math.Sin(t * 2 * math.Pi / 2.4))
		v.sy = 1 + 0.022*w
		v.sx = 1 - 0.014*w
		v.ty = -0.9 * w
	}
	return v
}

// mascotBitmap 返回按 token 缓存的预光栅化位图。
func mascotBitmap(p buddy.MascotPalette, state buddy.MascotState) *ui.Bitmap {
	name := mascotAssetName(p, state)
	mascotMu.Lock()
	defer mascotMu.Unlock()
	if bm, ok := mascotCache[name]; ok {
		return bm
	}
	raw, err := mascotFS.ReadFile(mascotAssetDir + "/" + name + ".svg")
	if err != nil {
		return nil
	}
	svg, err := ui.ParseSVG(raw)
	if err != nil {
		return nil
	}
	img := svg.Image(mascotDecodeSide, mascotDecodeSide, nil)
	// 素材带满幅圆形底板（见 scripts/gen-mascot-assets.py 的
	// keep_background_round）。圆本身就是头像的视觉边界，因此：
	//   - 圆形底板承载配色差异——coral/forest/sky/lilac 的角色本体同色，
	//     只有底板不同；去掉底板这四个头像会几乎一样（用户报过）；
	//   - 角色在圆内只占约 1/3，是原设计的留白比例，看起来并不空；
	//   - 裁掉会让圆缺角，反而破坏形状，所以不裁。
	bm := ui.NewBitmap(img)
	if bm == nil {
		return nil
	}
	mascotCache[name] = bm
	return bm
}
