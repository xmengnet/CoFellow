// Package share 把一段对话渲染成可以发到聊天工具/社交媒体里的分享图片。
//
// 为什么不是「截当前窗口」：截图会带侧栏、顶栏、按钮与滚动位置，观感取决于
// 用户当时的窗口大小。这里改为**另建一棵不可见渲染树，按分享版式重画一遍**
// （对齐 LobeHub ShareModal 的做法），因此输出干净、宽度固定、高度贴合内容。
//
// 本包不依赖 internal/ui（桌面外壳）：只要一段文本与渲染参数就能出图，
// 所以手机端与将来的 Web 服务端也能复用同一份版式。
//
// # 怎么拿到「贴合内容」的高度
//
// MyGo 的 ui.Render 只画一帧，拿不到元素的自然高度；先随便给个高度再画，
// 内容长了会被截断、短了会留大片空白——分享图恰恰最不能容忍这两件事。
// 因此分两趟：
//  1. 用 ui.NewTesterWith 在「足够高」的画布上装一次，读内容框的 LayoutBounds；
//  2. 用 ui.Render 按实测高度出真正的图。
package share

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/assets"
	"liyp.cc/cofellow/internal/chat/view"
)

// WidthMode 是分享卡的宽度档位。
//
// 与 LobeHub 一致：宽屏适合电脑端查看，窄屏按手机屏幕比例出图。
type WidthMode int

const (
	// WidthWide 宽屏：内容列 900 DIP。
	WidthWide WidthMode = iota
	// WidthNarrow 窄屏：内容列 480 DIP，接近手机宽度。
	WidthNarrow
)

// Card 喂给渲染器的全部输入。
//
// 只接收「已经确定下来的事实」：标题、提问、答复、模型名。
// 取数（当前会话/当前轮次）由调用方负责，本结构体不读全局状态。
type Card struct {
	// Title 是卡片标题（通常用会话标题），留空显示 CoFellow。
	Title string
	// Model 是模型名（如 deepseek-v4.1-flash），留空则不画模型标签。
	Model string
	// Question 是用户提问（Markdown），留空则省略提问块。
	Question string
	// Answer 是助手回复（Markdown），分享卡的主体。
	Answer string
	// Mode 是宽度档位。
	Mode WidthMode
	// Dark 决定用深色还是浅色令牌出图。
	Dark bool
	// Theme 是出图用的界面主题（含自定义换肤）。nil 表示用 Lobe 默认令牌；
	// 调用方传入时必须与 Dark 一致（主题自带明暗）。
	Theme *ui.Theme
	// WithFooter 是否在底部画「由 CoFellow 生成」页脚。
	WithFooter bool
	// BodySize 是正文字号（DIP），0 用默认 15。
	BodySize float32
	// Scale 是每 DIP 多少设备像素，0 视作 2（分享图要清晰，2x 是下限）。
	Scale float32
}

// Result 是渲染产物。
type Result struct {
	// PNG 是编码后的图片字节。
	PNG []byte
	// Width / Height 是图片的像素尺寸。
	Width, Height int
	// Truncated 表示内容超过上限被截断（极端长回复的兜底）。
	Truncated bool
}

const (
	// outerPadding 是卡片外边距（DIP）。
	outerPadding float32 = 28
	// cardPadding 是卡片内边距（DIP）。
	cardPadding float32 = 28
	// maxCardHeight 是单张分享卡的高度上限（DIP）。超过按长图截断并提示，
	// 而不是悄悄丢掉内容或产出一张打不开的超长图。
	maxCardHeight float32 = 12000
	// defaultBodySize 是默认正文字号（DIP）。
	defaultBodySize float32 = 15
	// defaultScale 是默认缩放倍数。
	defaultScale float32 = 2
	// cardRadius 是卡片圆角（DIP）。
	cardRadius float32 = 18
	// logoSize 是头部应用图标的显示边长（DIP）。
	logoSize float32 = 30
)

// brandAccent 是应用图标的主色（与 assets/icon 的橙色一致）。
//
// 用它做页面背景的柔和渐晕与页脚的品牌点：分享图在聊天工具里是一块独立的
// 图，带上一点品牌色比纯灰底更容易被认出「这是 CoFellow 出的」。
var brandAccent = ui.RGB(255, 107, 74)

var (
	logoOnce   sync.Once
	logoBitmap *ui.Bitmap
)

// logo 返回按分享图显示尺寸解码的应用图标（单例缓存）。
//
// 头部只画 30 DIP，2x 也需要 60px；按 128 解码足够清晰，又不必常驻整张 1024 图。
func logo() *ui.Bitmap {
	logoOnce.Do(func() {
		if bm, err := ui.DecodeBitmapScaled(assets.AppIconPNG, 128); err == nil {
			logoBitmap = bm
		}
	})
	return logoBitmap
}

// contentWidth 返回该档位下内容列的宽度。
func (c Card) contentWidth() float32 {
	if c.Mode == WidthNarrow {
		return 480
	}
	return 900
}

// scale 返回生效的缩放倍数。
func (c Card) scale() float32 {
	if c.Scale > 0 {
		return c.Scale
	}
	return defaultScale
}

// bodySize 返回生效的正文字号。
func (c Card) bodySize() float32 {
	if c.BodySize > 0 {
		return c.BodySize
	}
	return defaultBodySize
}

// viewOptions 是正文渲染参数。分享图没有交互：关掉代码块工具条等浮层。
// markdownWidth 是该段正文的可用宽度（DIP），块级公式按它折行。
func (c Card) viewOptions(markdownWidth float32) view.Options {
	return view.Options{
		BodySize:        c.bodySize(),
		ContentWidth:    func(*ui.Context) float32 { return markdownWidth },
		HideInteractive: true,
	}
}

// Render 把卡片渲染成 PNG。
func Render(c Card) (Result, error) {
	if c.Answer == "" && c.Question == "" {
		return Result{}, fmt.Errorf("share: 卡片没有内容")
	}
	contentW := c.contentWidth()
	width := int(contentW + 2*outerPadding)

	height, err := measureHeight(c, width)
	if err != nil {
		return Result{}, err
	}
	truncated := false
	if height > maxCardHeight {
		height = maxCardHeight
		truncated = true
	}
	if height < 120 {
		height = 120
	}

	img := renderAt(c, width, int(height))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return Result{}, fmt.Errorf("share: 编码 PNG: %w", err)
	}
	return Result{
		PNG:       buf.Bytes(),
		Width:     img.Bounds().Dx(),
		Height:    img.Bounds().Dy(),
		Truncated: truncated,
	}, nil
}

// appliedTheme 返回出图用的主题：调用方没指定时回落 Lobe 默认（与旧行为一致）。
//
// 换肤必须走到这里：分享图是用户会发给别人的产物，底色还停在 Lobe 会一眼看出割裂。
func (c Card) appliedTheme() *ui.Theme {
	if c.Theme != nil {
		return c.Theme
	}
	return theme.Default().Theme(c.Dark)
}

// measureHeight 在足够高的画布上量出卡片内容的自然高度（DIP）。
//
// 用 Tester 而不是 ui.Render：只有 Tester 留下元素树，能读 LayoutBounds。
func measureHeight(c Card, width int) (float32, error) {
	contentW := float32(width) - 2*outerPadding
	var measured float32
	tt := ui.NewTesterWith(func(ctx *ui.Context) {
		ctx.SetTheme(c.appliedTheme())
		draw(ctx, c, contentW, func(card ui.Element) {
			if b := card.LayoutBounds(); b.H > 0 {
				// card 的框是含 padding 的 border box（正文 + 页脚都在内），
				// 这里只补外层上下边距。
				measured = b.H + 2*outerPadding
			}
		})
	}, width, int(maxCardHeight), ui.TesterOptions{Dark: c.Dark})
	tt.Frame()
	if measured <= 0 {
		return 0, fmt.Errorf("share: 无法测量卡片高度")
	}
	return measured, nil
}

// renderAt 按确定的像素尺寸真正画一张分享卡。
func renderAt(c Card, width, height int) image.Image {
	contentW := float32(width) - 2*outerPadding
	return ui.Render(func(ctx *ui.Context) {
		ctx.SetTheme(c.appliedTheme())
		draw(ctx, c, contentW, nil)
	}, width, height, c.scale())
}

// draw 画出分享卡的全部内容。
//
// onBody 非 nil 时，在卡片建完之后回调它一次（传入卡片元素，用于读自然高度）。
func draw(ctx *ui.Context, c Card, contentWidth float32, onBody func(ui.Element)) {
	tk := theme.TokensOf(ctx)

	// 页面底：一点暖调的纯色底，比中性灰更有辨识度，又不像大面渐变那样在
	// 离屏光栅里出现斜向分层条纹（实测 LinearGradient 会画出可见条带）。
	ctx.Root().Background(pageBackground(c.Dark))

	ui.Column(ctx).FillWidth().FillHeight().
		Padding(outerPadding).AlignItems(ui.Center).Children(func() {
		// card 是卡片本体：需要把它交给 onBody 量整卡高度（正文 + 页脚都算上）。
		card := ui.Column(ctx).Width(contentWidth).Radius(cardRadius).Clip().
			Background(tk.BgContainer)
		// 阴影画在卡片外：Clip 会裁掉自己的阴影，所以要有外层不裁剪的容器。
		ui.Column(ctx).Width(contentWidth).Radius(cardRadius).
			Shadow(0, 18, 48, -8, shadowColor(c.Dark)).Children(func() {
			card.Children(func() {
				ui.Column(ctx).FillWidth().Padding(cardPadding).Gap(18).Children(func() {
					cardHeader(ctx, c, tk)
					if c.Question != "" {
						questionBlock(ctx, c, tk, contentWidth-2*cardPadding)
					}
					view.Markdown(ctx, c.Answer, true, c.viewOptions(contentWidth-2*cardPadding))
				})
				if c.WithFooter {
					cardFooter(ctx, c, tk, contentWidth)
				}
			})
			if onBody != nil {
				onBody(card)
			}
		})
	})
}

// pageBackground 是页面底色：浅色用极淡的暖灰，深色用带暖调的黑。
//
// 不用 LinearGradient 做品牌渐晕：离屏光栅下大面渐变会画出斜向条带（实测），
// 分享图最不能容忍这种瑕疵。纯色底稳，卡片本身有阴影与圆角撑住层次。
func pageBackground(dark bool) ui.Color {
	if dark {
		return ui.RGB(20, 18, 17)
	}
	return ui.RGB(250, 247, 245)
}

// shadowColor 是卡片投影颜色：浅色下浅灰、深色下纯黑，都带一点透明度。
func shadowColor(dark bool) ui.Color {
	if dark {
		return ui.RGBA(0, 0, 0, 0.5)
	}
	return ui.RGBA(15, 23, 42, 0.10)
}

// cardHeader 画卡片顶部：应用图标 + 标题 + 模型标签。
func cardHeader(c *ui.Context, card Card, tk *theme.Tokens) {
	title := card.Title
	if title == "" {
		title = "CoFellow"
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
		if bm := logo(); bm != nil {
			ui.Image(c, bm).Size(logoSize, logoSize).Radius(8).Shrink(0)
		}
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, title).FontSize(16).FontWeight(600).TextColor(tk.Text)
			ui.Text(c, "CoFellow").FontSize(12).TextColor(tk.TextTertiary)
		})
		if card.Model != "" {
			ui.Row(c).Shrink(0).Height(22).PaddingX(9).Radius(11).
				Background(tk.FillTertiary).AlignItems(ui.Center).Children(func() {
				ui.Text(c, card.Model).FontSize(12).TextColor(tk.TextSecondary)
			})
		}
	})
}

// questionBlock 画用户提问：左侧品牌色竖线 + 浅底圆角块，与助手回答明确分开。
func questionBlock(c *ui.Context, card Card, tk *theme.Tokens, width float32) {
	ui.Row(c).FillWidth().AlignItems(ui.Stretch).Gap(0).Radius(10).Clip().
		Background(tk.FillTertiary).Children(func() {
		// 品牌色竖条：区分「谁在问」，同时给卡片一点温度。
		ui.Box(c).Width(3).Background(brandAccent)
		ui.Column(c).Grow(1).Padding(12, 16).Children(func() {
			view.Markdown(c, card.Question, true, card.viewOptions(width-31))
		})
	})
}

// cardFooter 画页脚：左品牌说明，右「生成时间 / 品牌小字」。
func cardFooter(c *ui.Context, card Card, tk *theme.Tokens, contentWidth float32) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).
		Padding(14, cardPadding).BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).
		Background(tk.FillQuaternary).Children(func() {
		if bm := logo(); bm != nil {
			ui.Image(c, bm).Size(18, 18).Radius(5).Shrink(0)
		}
		ui.Text(c, "由 CoFellow 生成").FontSize(12).TextColor(tk.TextTertiary)
		ui.Spacer(c)
		ui.Text(c, "让协作更专注").FontSize(12).TextColor(tk.TextQuaternary)
	})
}
