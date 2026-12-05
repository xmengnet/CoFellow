package ui

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"liyp.cc/cofellow/internal/core/types"
)

const testAnimatedSMILSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="120" viewBox="0 0 200 120">
	<rect width="200" height="120" fill="#ffffff"/>
	<rect x="0" y="40" width="40" height="40" fill="#ef4444">
		<animate attributeName="x" from="0" to="160" dur="1s" repeatCount="indefinite"/>
	</rect>
</svg>`

func TestPrepareSVGAnimationDetectsSMIL(t *testing.T) {
	plan := prepareSVGAnimation(testAnimatedSMILSVG)
	if plan == nil {
		t.Fatal("expected SMIL animation plan")
	}
	if !plan.forever {
		t.Fatal("repeatCount=indefinite must keep the preview animating")
	}
}

func TestSVGAnimationSamplesSMILAttributes(t *testing.T) {
	plan := prepareSVGAnimation(testAnimatedSMILSVG)
	if plan == nil {
		t.Fatal("expected SMIL animation plan")
	}
	start, _ := plan.sample(0)
	if !strings.Contains(start, `x="0"`) {
		t.Fatalf("first frame did not keep the initial x: %s", start)
	}
	mid, _ := plan.sample(500 * time.Millisecond)
	if !strings.Contains(mid, `x="80"`) {
		t.Fatalf("mid frame did not interpolate x to 80: %s", mid)
	}
	end, _ := plan.sample(990 * time.Millisecond)
	if !strings.Contains(end, `x="158`) {
		t.Fatalf("end frame did not approach x=160: %s", end)
	}
	if strings.Contains(end, "<animate") {
		t.Fatalf("animation elements must be stripped before static rendering: %s", end)
	}
}

func TestSVGAnimationFiniteStopsAtEnd(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="60" viewBox="0 0 100 60">
	<rect x="0" width="10" height="10">
		<animate attributeName="opacity" from="1" to="0" dur="250ms" fill="freeze"/>
	</rect>
</svg>`
	plan := prepareSVGAnimation(src)
	if plan == nil {
		t.Fatal("expected finite SMIL animation plan")
	}
	if plan.forever {
		t.Fatal("finite animation must not loop forever")
	}
	if _, finished := plan.sample(250 * time.Millisecond); !finished {
		t.Fatal("finite animation should report finished at its end")
	}
}

func TestSVGAnimationSamplesCSSKeyframes(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="60" viewBox="0 0 100 60">
	<style>
		@keyframes move { from { transform: translate(0,0); } to { transform: translate(50,0); } }
		#box { animation: move 1s linear infinite; }
	</style>
	<rect id="box" width="10" height="10"/>
</svg>`
	plan := prepareSVGAnimation(src)
	if plan == nil {
		t.Fatal("expected CSS animation plan")
	}
	if !plan.forever {
		t.Fatal("infinite CSS animation must keep animating")
	}
	mid, _ := plan.sample(500 * time.Millisecond)
	if !strings.Contains(mid, `transform="translate(25,0)"`) {
		t.Fatalf("CSS keyframe did not sample translate at half time: %s", mid)
	}
}

func TestSVGAnimatedPreviewPaintsChangingFrames(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.ActiveTab = 0
	app.SidebarOpen = false
	app.OpenSidePane()

	dir := t.TempDir()
	path := dir + "/moving.svg"
	writeTestSVG(t, path, testAnimatedSMILSVG)
	app.OpenFileTab(path, "")

	data := app.SidePaneTabs[0].Data.(*FileTabData)
	if data.SVG == nil {
		t.Fatalf("animated SVG must still parse for fallback: %q", data.SVGError)
	}
	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	first := tt.Image()
	if !tt.FramePending() {
		t.Fatal("animated SVG view should request frames")
	}
	tt.Advance(600 * time.Millisecond)
	second := tt.Image()
	if sameSVGTestImage(first, second) {
		t.Fatal("animated SVG frame did not change after advancing time")
	}
	rect, ok := tt.Find("SVG 预览 moving.svg")
	if !ok {
		t.Fatalf("animated SVG preview has no bounds")
	}
	redRects := func(img *image.RGBA) (left, right bool) {
		mid := int(rect.X + rect.W/2)
		for y := int(rect.Y); y < int(rect.Y+rect.H); y++ {
			for x := int(rect.X); x < int(rect.X+rect.W); x++ {
				r, g, b, a := img.At(x, y).RGBA()
				if a < 0xc000 || r < 0xa000 || g > 0x6000 || b > 0x6000 {
					continue
				}
				if x < mid {
					left = true
				} else {
					right = true
				}
			}
		}
		return left, right
	}
	// 起始 red rect 在左侧；600ms 后应右移。
	if left, _ := redRects(first); !left {
		t.Fatal("initial frame did not paint the animated rect on the left")
	}
	if _, right := redRects(second); !right {
		t.Fatal("advanced frame did not paint the animated rect on the right")
	}
}

func TestSVGAnimatedCodeBlockPaintsChangingFrames(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "动画", Done: true},
		{
			ID: 2, Role: types.RoleAssistant, Done: true,
			Text: "看看这个：\n\n```svg\n" + testAnimatedSMILSVG + "\n```\n\n结束。",
		},
	}
	tt := ui.NewTester(app.View, 1180, 900)
	tt.Frame()
	if !tt.FramePending() {
		t.Fatal("animated SVG code block should request frames")
	}
	first := tt.Image()
	tt.Advance(600 * time.Millisecond)
	second := tt.Image()
	if sameSVGTestImage(first, second) {
		t.Fatal("animated SVG code block frame did not change")
	}
}
