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

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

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
	outerPadding float32 = 24
	// cardPadding 是卡片内边距（DIP）。
	cardPadding float32 = 24
	// maxCardHeight 是单张分享卡的高度上限（DIP）。超过按长图截断并提示，
	// 而不是悄悄丢掉内容或产出一张打不开的超长图。
	maxCardHeight float32 = 12000
	// defaultBodySize 是默认正文字号（DIP）。
	defaultBodySize float32 = 15
	// defaultScale 是默认缩放倍数。
	defaultScale float32 = 2
)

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

// measureHeight 在足够高的画布上量出卡片内容的自然高度（DIP）。
//
// 用 Tester 而不是 ui.Render：只有 Tester 留下元素树，能读 LayoutBounds。
func measureHeight(c Card, width int) (float32, error) {
	contentW := float32(width) - 2*outerPadding
	var measured float32
	tt := ui.NewTesterWith(func(ctx *ui.Context) {
		theme.Default().Apply(ctx)
		if c.Dark {
			ctx.SetTheme(theme.Default().Theme(true))
		}
		draw(ctx, c, contentW, func(body ui.Element) {
			if b := body.LayoutBounds(); b.H > 0 {
				// body 的框是自己含 padding 的 border box，这里只补外层边距
				// 与卡片上下边框（各 1 DIP）。再叠加 cardPadding 会多出一段空白。
				measured = b.H + 2*outerPadding + 2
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
		theme.Default().Apply(ctx)
		if c.Dark {
			ctx.SetTheme(theme.Default().Theme(true))
		}
		draw(ctx, c, contentW, nil)
	}, width, height, c.scale())
}

// draw 画出分享卡的全部内容。
//
// onBody 非 nil 时，在内容框建完之后回调它一次（用于读自然高度）。
func draw(ctx *ui.Context, c Card, contentWidth float32, onBody func(ui.Element)) {
	tk := theme.TokensOf(ctx)

	ctx.Root().Background(tk.BgLayout)

	ui.Column(ctx).FillWidth().FillHeight().
		Padding(outerPadding).AlignItems(ui.Center).Children(func() {
		ui.Column(ctx).Width(contentWidth).Radius(16).
			Background(tk.BgContainer).Border(1, tk.BorderSecondary).Children(func() {
			body := ui.Column(ctx).FillWidth().Padding(cardPadding).Gap(16)
			body.Children(func() {
				cardHeader(ctx, c, tk)
				if c.Question != "" {
					questionBlock(ctx, c, tk, contentWidth-2*cardPadding)
				}
				view.Markdown(ctx, c.Answer, true, c.viewOptions(contentWidth-2*cardPadding))
				if c.WithFooter {
					cardFooter(ctx, tk)
				}
			})
			if onBody != nil {
				onBody(body)
			}
		})
	})
}

// cardHeader 画卡片顶部：标题 + 模型标签。
func cardHeader(c *ui.Context, card Card, tk *theme.Tokens) {
	title := card.Title
	if title == "" {
		title = "CoFellow"
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, title).FontSize(16).FontWeight(600).TextColor(tk.Text)
		if card.Model != "" {
			ui.Row(c).Height(20).PaddingX(8).Radius(10).
				Background(tk.FillTertiary).AlignItems(ui.Center).Children(func() {
				ui.Text(c, card.Model).FontSize(12).TextColor(tk.TextSecondary)
			})
		}
	})
}

// questionBlock 画用户提问：左侧竖线 + 弱化配色，与助手的回答明确分开。
func questionBlock(c *ui.Context, card Card, tk *theme.Tokens, width float32) {
	ui.Row(c).FillWidth().AlignItems(ui.Stretch).Gap(10).Children(func() {
		ui.Box(c).Width(3).Radius(2).Background(tk.BorderSecondary)
		ui.Column(c).Grow(1).Children(func() {
			view.Markdown(c, card.Question, true, card.viewOptions(width-13))
		})
	})
}

// cardFooter 画页脚：一行弱化文字，说明图片由谁生成。
func cardFooter(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).
		PaddingTop(12).BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
		ui.Text(c, "由 CoFellow 生成").FontSize(12).TextColor(tk.TextTertiary)
	})
}
