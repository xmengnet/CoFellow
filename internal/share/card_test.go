package share

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/pkg/themepalette"
)

// 本文件锁定分享卡的产出契约：尺寸、配色、内容确实被画出来。
//
// 为什么不能只断言「没有报错」：分享卡是纯视觉产物，PNG 编码成功不代表
// 画对了。这里解码回图像看真实像素——空白图、配色错乱、内容被裁掉都能抓到。

const sampleAnswer = "## 结论\n\n改动已全部落地，**测试通过**。\n\n" +
	"```go\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n```\n\n" +
	"- 第一条\n- 第二条\n"

func decode(t *testing.T, res Result) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(res.PNG))
	if err != nil {
		t.Fatalf("PNG 解码失败: %v", err)
	}
	return img
}

// 基本产出：尺寸符合 2x、高度贴合内容、不是空白图。
func TestRender_ProducesNonBlankCard(t *testing.T) {
	res, err := Render(Card{
		Title:      "分享测试",
		Model:      "deepseek-v4.1-flash",
		Question:   "帮我看看这段代码有没有问题？",
		Answer:     sampleAnswer,
		Mode:       WidthWide,
		WithFooter: true,
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	// 宽屏内容列 900 + 左右边距，2x 缩放。
	if want := int((900 + 2*outerPadding) * 2); res.Width != want {
		t.Errorf("宽度 = %d，期望 %d", res.Width, want)
	}
	if res.Height <= 0 {
		t.Errorf("高度不合理: %d", res.Height)
	}
	if res.Truncated {
		t.Error("短内容不应被截断")
	}

	img := decode(t, res)
	if !hasInk(img) {
		t.Fatal("图片是纯色空白，说明内容没被画出来")
	}
	// 高度必须贴合内容：不能是量高失败后的最小值兜底。
	if res.Height <= 120*2 {
		t.Errorf("高度 %d 说明没有量到真实内容高度", res.Height)
	}
}

// 高度贴合：内容翻倍，图片应该明显变高（而不是恒定占满上限）。
func TestRender_HeightFollowsContent(t *testing.T) {
	short, err := Render(Card{Answer: "一句话。", Mode: WidthWide})
	if err != nil {
		t.Fatalf("Render short: %v", err)
	}
	longAnswer := strings.Repeat("这是一段用来把卡片撑高的正文内容。\n\n", 40)
	long, err := Render(Card{Answer: longAnswer, Mode: WidthWide})
	if err != nil {
		t.Fatalf("Render long: %v", err)
	}
	if long.Height <= short.Height {
		t.Fatalf("长内容高度 %d 应大于短内容 %d", long.Height, short.Height)
	}
}

// 深色与浅色必须真的不同，且浅色整体更亮。
func TestRender_DarkThemeDiffers(t *testing.T) {
	card := Card{Title: "配色", Answer: sampleAnswer, Mode: WidthWide}
	light, err := Render(card)
	if err != nil {
		t.Fatalf("Render light: %v", err)
	}
	card.Dark = true
	dark, err := Render(card)
	if err != nil {
		t.Fatalf("Render dark: %v", err)
	}
	if bytes.Equal(light.PNG, dark.PNG) {
		t.Fatal("明暗两张图完全一致，说明主题没有生效")
	}
	if avgLuma(decode(t, light)) <= avgLuma(decode(t, dark)) {
		t.Error("浅色图整体亮度应高于深色图")
	}
}

// 窄屏比宽屏窄，且仍是 2x。
func TestRender_NarrowIsNarrower(t *testing.T) {
	narrow, err := Render(Card{Answer: "窄屏", Mode: WidthNarrow})
	if err != nil {
		t.Fatalf("Render narrow: %v", err)
	}
	if want := int((480 + 2*outerPadding) * 2); narrow.Width != want {
		t.Errorf("窄屏宽度 = %d，期望 %d", narrow.Width, want)
	}
	wide, err := Render(Card{Answer: "窄屏", Mode: WidthWide})
	if err != nil {
		t.Fatalf("Render wide: %v", err)
	}
	if narrow.Width >= wide.Width {
		t.Error("窄屏应比宽屏窄")
	}
}

// 空内容必须报错，而不是产出一张空白图。
func TestRender_RejectsEmpty(t *testing.T) {
	if _, err := Render(Card{}); err == nil {
		t.Fatal("空卡片应返回错误")
	}
}

// 自定义缩放生效：4x 得到四倍像素宽。
func TestRender_ScaleIsHonored(t *testing.T) {
	res, err := Render(Card{Answer: "缩放", Mode: WidthNarrow, Scale: 4})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if want := int((480 + 2*outerPadding) * 4); res.Width != want {
		t.Errorf("4x 宽度 = %d，期望 %d", res.Width, want)
	}
}

// hasInk 判断图片里是否有非背景色像素（取左上角作背景基准）。
func hasInk(img image.Image) bool {
	b := img.Bounds()
	first := img.At(b.Min.X, b.Min.Y)
	for y := b.Min.Y; y < b.Max.Y; y += 2 {
		for x := b.Min.X; x < b.Max.X; x += 2 {
			if !sameColor(first, img.At(x, y)) {
				return true
			}
		}
	}
	return false
}

// sameColor 判断两个像素是否相同（逐通道精确比较）。
func sameColor(a, b color.Color) bool {
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return ar == br && ag == bg && ab == bb && aa == ba
}

// avgLuma 取平均亮度（0-255）。
func avgLuma(img image.Image) float64 {
	b := img.Bounds()
	var sum, n float64
	for y := b.Min.Y; y < b.Max.Y; y += 4 {
		for x := b.Min.X; x < b.Max.X; x += 4 {
			r, g, bb, _ := img.At(x, y).RGBA()
			sum += 0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(bb>>8)
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / n
}

// TestRender_FollowsInterfaceTheme 换肤后分享图必须用同一套令牌：
// 卡片底色跟着界面主题走，而不是固定回 Lobe 的黑。
func TestRender_FollowsInterfaceTheme(t *testing.T) {
	var mocha *themepalette.Theme
	for _, th := range themepalette.Builtin() {
		if th.ID == "catppuccin-mocha" {
			mocha = th
		}
	}
	if mocha == nil {
		t.Fatal("缺少 catppuccin-mocha")
	}
	tokens, err := mocha.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cfg := theme.NewConfig(*theme.Light(), *tokens)

	res, err := Render(Card{
		Title:  "主题测试",
		Answer: sampleAnswer,
		Mode:   WidthWide,
		Dark:   true,
		Theme:  cfg.Theme(true),
	})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	img := decode(t, res)

	// mocha 的 BgContainer = mantle #181825：统计命中像素，卡片面积远大于 1000。
	want := color.RGBA{R: 0x18, G: 0x18, B: 0x25, A: 0xff}
	hits := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if uint8(r>>8) == want.R && uint8(g>>8) == want.G && uint8(bl>>8) == want.B && uint8(a>>8) == want.A {
				hits++
			}
		}
	}
	if hits < 1000 {
		t.Fatalf("分享卡没有使用 Mocha 卡片底色，命中 %d 像素", hits)
	}
}
