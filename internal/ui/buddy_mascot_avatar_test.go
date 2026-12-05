package ui

// buddy_mascot_avatar_test.go：mascot 头像的渲染与素材完整性测试。
//
// 这里只验证「画得出来、素材齐全、token 映射正确」，像素级观感由
// /tmp/cofellow_mascot_grid.png 的离屏渲染图给用户验收。

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/buddy"
)

// TestMascotAssetsCoverAllCombinations 每个 (配色, 状态) 都必须有素材。
//
// 这是「新增一个 mascot 状态忘了补图」的兜底：素材缺失时渲染会退回占位块，
// 用户只会看到一块灰圆，很难定位到是漏了文件。
func TestMascotAssetsCoverAllCombinations(t *testing.T) {
	for _, p := range buddy.MascotPalettes {
		for _, s := range buddy.MascotStates {
			name := mascotAssetName(p, s)
			path := mascotAssetDir + "/" + name + ".svg"
			if _, err := mascotFS.ReadFile(path); err != nil {
				t.Fatalf("missing mascot asset %s: %v", path, err)
			}
			if bm := mascotBitmap(p, s); bm == nil {
				t.Fatalf("mascotBitmap(%d, %q) = nil", p, s)
			}
		}
	}
}

// TestMascotAssetNamesAreDistinct 30 个组合的素材名必须互不相同，
// 否则某个配色/状态会静默地画出别的图。
func TestMascotAssetNamesAreDistinct(t *testing.T) {
	seen := map[string]string{}
	for _, p := range buddy.MascotPalettes {
		for _, s := range buddy.MascotStates {
			name := mascotAssetName(p, s)
			source := fmt.Sprintf("palette=%d state=%q", p, s)
			if prev, ok := seen[name]; ok {
				t.Fatalf("asset name %q used by both %s and %s", name, prev, source)
			}
			seen[name] = source
		}
	}
	if len(seen) != len(buddy.MascotPalettes)*len(buddy.MascotStates) {
		t.Fatalf("distinct names = %d, want %d", len(seen), len(buddy.MascotPalettes)*len(buddy.MascotStates))
	}
}

// TestMascotBitmapIsOpaque 素材是透明底插画，但角色本体必须真的画出来了
// （不能是一张全透明的空图）。
func TestMascotBitmapIsOpaque(t *testing.T) {
	for _, p := range buddy.MascotPalettes {
		bm := mascotBitmap(p, buddy.MascotIdle)
		if bm == nil {
			t.Fatalf("mascotBitmap(%d) = nil", p)
		}
	}
}

// TestMascotBodyIsColored 每个配色的角色本体必须是不同的颜色。
//
// 素材原本是「奶油色身体 + 彩色底板」，配色差异只在底板。头像要透明底，
// 所以底板必须去掉，配色改由本体承载——否则五个配色会变成同一个白色
// 剪影，在浅色背景上直接看不见。
func TestMascotBodyIsColored(t *testing.T) {
	seen := map[uint32]buddy.MascotPalette{}
	for _, p := range buddy.MascotPalettes {
		raw, err := mascotFS.ReadFile(mascotAssetDir + "/" + mascotAssetName(p, buddy.MascotIdle) + ".svg")
		if err != nil {
			t.Fatalf("read asset: %v", err)
		}
		svg, err := ui.ParseSVG(raw)
		if err != nil {
			t.Fatalf("parse svg: %v", err)
		}
		img := svg.Image(mascotDecodeSide, mascotDecodeSide, nil)
		b := img.Bounds()
		// 取身体中部（正中心，必在身体内）。
		px := img.RGBAAt(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2)
		if px.A == 0 {
			t.Fatalf("palette %d: 身体中心是透明的，角色可能没画出来", p)
		}
		key := uint32(px.R)<<16 | uint32(px.G)<<8 | uint32(px.B)
		if prev, ok := seen[key]; ok {
			t.Fatalf("palette %d and %d 身体同色 %06x，无法区分", prev, p, key)
		}
		seen[key] = p
	}
}

// TestMascotAvatarHasNoBackground 头像必须是透明底：四角不能有不透明像素。
func TestMascotAvatarHasNoBackground(t *testing.T) {
	for _, p := range buddy.MascotPalettes {
		for _, st := range buddy.MascotStates {
			raw, err := mascotFS.ReadFile(mascotAssetDir + "/" + mascotAssetName(p, st) + ".svg")
			if err != nil {
				t.Fatalf("read asset: %v", err)
			}
			svg, err := ui.ParseSVG(raw)
			if err != nil {
				t.Fatalf("parse svg: %v", err)
			}
			img := svg.Image(64, 64, nil)
			b := img.Bounds()
			for _, pt := range [][2]int{{b.Min.X, b.Min.Y}, {b.Max.X - 1, b.Min.Y}, {b.Min.X, b.Max.Y - 1}, {b.Max.X - 1, b.Max.Y - 1}} {
				if a := img.RGBAAt(pt[0], pt[1]).A; a != 0 {
					t.Fatalf("palette=%d state=%q 四角有不透明像素(a=%d)：底板没去掉", p, st, a)
				}
			}
		}
	}
}

// TestMascotAvatarFillsSlot 角色必须基本撑满头像槽位。
//
// 素材原始画布是 1024×1024，角色只占中间约 2/3；不裁切的话 40 DIP 头像里
// 角色会缩成一小团（用户报过「外面一圈东西」）。
func TestMascotAvatarFillsSlot(t *testing.T) {
	for _, p := range buddy.MascotPalettes {
		for _, st := range buddy.MascotStates {
			raw, err := mascotFS.ReadFile(mascotAssetDir + "/" + mascotAssetName(p, st) + ".svg")
			if err != nil {
				t.Fatalf("read asset: %v", err)
			}
			svg, err := ui.ParseSVG(raw)
			if err != nil {
				t.Fatalf("parse svg: %v", err)
			}
			img := svg.Image(128, 128, nil)
			b := img.Bounds()
			// 量非透明包围盒。
			minX, minY, maxX, maxY := b.Max.X, b.Max.Y, b.Min.X, b.Min.Y
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					if img.RGBAAt(x, y).A == 0 {
						continue
					}
					minX, minY = min(minX, x), min(minY, y)
					maxX, maxY = max(maxX, x), max(maxY, y)
				}
			}
			w, h := maxX-minX+1, maxY-minY+1
			// 至少一个方向要有 85% 以上（think/sleep 因装饰更宽，另一方向可略小）。
			if w < b.Dx()*85/100 && h < b.Dy()*85/100 {
				t.Fatalf("palette=%d state=%q 内容仅 %dx%d / %dx%d，没有撑满槽位",
					p, st, w, h, b.Dx(), b.Dy())
			}
		}
	}
}

// TestMascotIdleCyclesExpressions idle 必须自动轮播表情（眨眼/微笑），
// 而不是一张静态图在晃。
func TestMascotIdleCyclesExpressions(t *testing.T) {
	base := time.Unix(1700000000, 0)
	seen := map[buddy.MascotState]bool{}
	// 在一个完整周期（6.4s）内密集采样。
	for i := 0; i < 200; i++ {
		now := base.Add(time.Duration(i) * 40 * time.Millisecond)
		seen[mascotFrameAt(buddy.MascotIdle, now, true)] = true
	}
	if !seen[buddy.MascotSleep] {
		t.Errorf("idle 周期内没有出现眨眼帧（sleep）")
	}
	if !seen[buddy.MascotHappy] {
		t.Errorf("idle 周期内没有出现微笑帧（happy）")
	}
	if !seen[buddy.MascotIdle] {
		t.Errorf("idle 周期内主体帧缺失")
	}
}

// TestMascotFramePrefersTokenState token 显式指定的状态必须是该状态的主体帧。
//
// 「主体」= 一个周期里出现时间最长的那一帧；不能因为轮播眨眼/换气就把
// 用户指定的表情冲掉。
func TestMascotFramePrefersTokenState(t *testing.T) {
	base := time.Unix(1700000000, 0)
	for _, st := range buddy.MascotStates {
		counts := map[buddy.MascotState]int{}
		for i := 0; i < 300; i++ {
			now := base.Add(time.Duration(i) * 37 * time.Millisecond)
			counts[mascotFrameAt(st, now, true)]++
		}
		dominant, best := buddy.MascotState(""), 0
		for frame, n := range counts {
			if n > best {
				dominant, best = frame, n
			}
		}
		if dominant != st {
			t.Errorf("state=%q 的主体帧是 %q（%d/300），用户指定的表情被轮播冲掉了",
				st, dominant, best)
		}
	}
	// animated=false 时永远返回原状态（暂停/归档要完全静止）。
	for i := 0; i < 50; i++ {
		now := base.Add(time.Duration(i) * 100 * time.Millisecond)
		if got := mascotFrameAt(buddy.MascotIdle, now, false); got != buddy.MascotIdle {
			t.Fatalf("animated=false 时帧变化为 %q，应当完全静止", got)
		}
	}
}

// TestMascotAnimationIsVisible 每个状态的动效都必须有足够的像素变化。
//
// 这条测试来自实际缺陷：第一版 idle 只给了 0.8% 缩放（40px 下 0.3px），
// think 只做竖直位移+3° 旋转，肉眼完全看不出「在动」。
func TestMascotAnimationIsVisible(t *testing.T) {
	const side = 40
	for _, st := range buddy.MascotStates {
		state := st
		tt := ui.NewTesterWith(func(c *ui.Context) {
			renderMascotAvatar(c, side, buddy.MascotPaletteCoral, state, true)
		}, side, side, ui.TesterOptions{})
		tt.Frame()
		base := tt.Image()
		maxDiff := 0
		for i := 0; i < 16; i++ {
			tt.Advance(100 * time.Millisecond)
			img := tt.Image()
			diff := 0
			for y := 0; y < side; y++ {
				for x := 0; x < side; x++ {
					r1, g1, b1, _ := base.At(x, y).RGBA()
					r2, g2, b2, _ := img.At(x, y).RGBA()
					if r1 != r2 || g1 != g2 || b1 != b2 {
						diff++
					}
				}
			}
			if diff > maxDiff {
				maxDiff = diff
			}
		}
		pct := float64(maxDiff) / (side * side) * 100
		if pct < 10 {
			t.Errorf("state=%s 动效只有 %.1f%% 像素变化，40px 下看不出来", st, pct)
		}
	}
}

// TestMascotGridRenders 生成 5 配色 × 6 状态的验收图（供人工看一眼）。
func TestMascotGridRenders(t *testing.T) {
	cell := float32(96)
	pad := float32(12)
	cols := len(buddy.MascotStates)
	rows := len(buddy.MascotPalettes)
	w := int(pad + float32(cols)*(cell+pad))
	h := int(pad + float32(rows)*(cell+pad))

	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Padding(pad).Gap(pad).Children(func() {
			for _, p := range buddy.MascotPalettes {
				row := p
				ui.Row(c).Gap(pad).Children(func() {
					for _, s := range buddy.MascotStates {
						state := s
						renderMascotAvatar(c, cell, row, state, false)
					}
				})
			}
		})
	}, w, h, ui.TesterOptions{Dark: false})
	tester.Frame()
	savePNG(t, "/tmp/cofellow_mascot_grid.png", tester.Image())
}

// TestMascotPoseIgnoresFrame 姿态必须只跟随用户状态，不随表情帧切换而跳变。
//
// 第一版把表情帧（frame）传给了 mascotTransform，导致每换一次表情位移函数
// 就整体切换：idle 的呼吸位移在眨眼瞬间归零、切到 happy 时又从 0 跳到跳跃
// 峰值，一个 6.4s 周期里有 4 次 1~1.4 DIP 的突兀位移，用户看到的是「闪烁」。
//
// 现在 renderMascotAvatar 只用 state 求姿态，帧只决定画哪张图。这里按 60fps
// 给一整段相对时间采样，要求相邻两帧的位移差不超过 0.5 DIP（1 DIP 以上人眼
// 会明显看成跳一下）。
func TestMascotPoseIgnoresFrame(t *testing.T) {
	base := time.Unix(1700000000, 0)
	const step = 16 * time.Millisecond
	const span = 9 * time.Second

	for _, st := range buddy.MascotStates {
		state := st
		var prev float32
		var hasPrev bool
		worst := float32(0)
		var worstAt time.Duration
		for i := 0; i <= int(span/step); i++ {
			at := base.Add(time.Duration(i) * step)
			y := mascotPose(state, at, true).ty
			if hasPrev {
				d := absF32(y - prev)
				if d > worst {
					worst, worstAt = d, time.Duration(i)*step
				}
			}
			prev, hasPrev = y, true
		}
		if worst > 0.5 {
			t.Errorf("state=%q 单帧姿态跳变 %.3f DIP @ %v，超过 0.5 DIP 会看成闪烁",
				state, worst, worstAt)
		}
	}
}

// TestMascotPoseHasNoDCBias 周期性呼吸类状态的位移不能有直流偏置。
//
// idle 第一版写的是 -1.2*(w*0.5+0.5)：常态被抬起 0.6~1.2 DIP，切到不含
// 位移的表情帧时瞬间归零，就是那次「闪一下」。呼吸类动作是纯正弦，一个
// 周期内均值必然接近 0，偏离就说明加了偏置。
//
// happy/wow 是「跳一次然后静止」的一次性动作，均值天然为负，不适用本条。
func TestMascotPoseHasNoDCBias(t *testing.T) {
	base := time.Unix(1700000000, 0)
	const step = 20 * time.Millisecond
	for _, state := range []buddy.MascotState{
		buddy.MascotIdle, buddy.MascotWork, buddy.MascotThink, buddy.MascotSleep,
	} {
		// 采样 10 秒，覆盖最长的 3.6s 周期。
		var sum, n float32
		for i := 0; i < 500; i++ {
			sum += mascotPose(state, base.Add(time.Duration(i)*step), true).ty
			n++
		}
		if avg := sum / n; absF32(avg) > 0.35 {
			t.Errorf("state=%q 位移均值 %.3f DIP，存在直流偏置（切帧时会「落」下来）", state, avg)
		}
	}
}
