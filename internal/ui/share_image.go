package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/share"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件实现「把一轮回复分享成图片」：操作栏入口 → 分享弹窗 → 离屏出图 → 复制/保存。
//
// 为什么要后台出图：实测 150 段正文的卡片要 400ms 左右，直接在主线程里画
// 会把整帧卡住（用户点完按钮后界面僵一下）。这里把渲染放到 goroutine，
// 经 Dispatcher 把结果送回 UI 线程；渲染期间弹窗显示占位与进度。
//
// 为什么复用 internal/share 而不是就地画：分享卡版式与「是不是桌面」无关，
// 放进内核侧纯包才能被手机端共用，也不让这份逻辑继续膨胀 internal/ui。

// shareImageOptions 是分享弹窗里的可选项。
type shareImageOptions struct {
	Narrow   bool // 窄屏（手机比例）
	Dark     bool // 深色
	Footer   bool // 底部「由 CoFellow 生成」
	Question bool // 包含本轮用户提问
}

// shareImageState 是分享弹窗的完整状态。
type shareImageState struct {
	Open bool
	// Message 是正在分享的那一轮助手消息；关闭后置空。
	Message *ChatMessageItem
	// Title 是卡片标题（会话标题），打开时快照，避免切会话后标题漂移。
	Title string
	// Question 是这一轮对应的用户提问；空串表示没有（如后台唤醒轮）。
	Question string

	Options shareImageOptions

	// Rendering 为 true 时按钮禁用、预览区显示占位。
	Rendering bool
	PNG       []byte
	Width     int
	Height    int
	Truncated bool
	Err       string
	// Bitmap 是预览用解码位图（关闭时释放，避免常驻内存）。
	Bitmap *ui.Bitmap
	// Scroll 是预览区的滚动位置：长图被裁剪后要能滚到底，
	// 切换选项重新出图时保持在原处（用户正在看的位置不会跳回顶部）。
	Scroll ui.ScrollState

	// Revision 是渲染请求序号：异步结果回来时据此丢弃过期结果
	// （用户连点选项会有多次渲染并发在途）。
	Revision int
}

// shareModalGeometry 是弹窗的固定尺寸常量（DIP）。
const (
	shareHeaderHeight float32 = 52
	shareFooterHeight float32 = 64
	shareSidebarWidth float32 = 260
)

// openShareImageModal 打开分享弹窗并按默认选项触发一次渲染。
//
// 由操作栏按钮调用，必须在 UI 线程执行（要快照当前会话与消息）。
func (app *ChatApp) openShareImageModal(m *ChatMessageItem) {
	if m == nil {
		return
	}
	app.mu.Lock()
	question := app.shareQuestionForLocked(m)
	title := ""
	if app.CurrentSession != nil {
		title = app.displaySessionTitle(sessionMetaOf(app.CurrentSession))
	}
	app.shareImage = shareImageState{
		Open:     true,
		Message:  m,
		Title:    title,
		Question: question,
		Options:  shareImageOptions{Dark: app.lastDarkTheme, Footer: true, Question: question != ""},
	}
	snapshot := app.shareImage
	app.mu.Unlock()

	app.renderShareImage(snapshot)
}

// shareQuestionForLocked 找出该条助手消息对应的用户提问（调用方需持有 app.mu）。
//
// 聚合后的 Messages 顺序是 user → assistant，所以从该条往前找最近的 user，
// 且中间不能隔另一条 assistant（隔了就说明那是上一轮的提问）。
func (app *ChatApp) shareQuestionForLocked(m *ChatMessageItem) string {
	idx := -1
	for i, item := range app.Messages {
		if item == m {
			idx = i
			break
		}
	}
	if idx <= 0 {
		return ""
	}
	for i := idx - 1; i >= 0; i-- {
		prev := app.Messages[i]
		if prev == nil {
			continue
		}
		if prev.Role == types.RoleAssistant {
			return ""
		}
		if prev.Role == types.RoleUser {
			return prev.Text
		}
	}
	return ""
}

// closeShareImageModal 关闭弹窗并释放预览位图。
func (app *ChatApp) closeShareImageModal() {
	app.mu.Lock()
	app.shareImage = shareImageState{}
	app.mu.Unlock()
}

// modelForShare 返回当前会话的模型名（没有则空串）。
func (app *ChatApp) modelForShare() string {
	label := app.CurrentModelLabel
	if label == "" {
		label = app.CurrentModel
	}
	return label
}

// renderShareImage 按当前快照在后台重新出图。
//
// 每次递增 Revision：连点选项时只采纳最后一次结果，否则慢的旧结果会覆盖新图
// （表现为「切到窄屏却又弹回宽屏」）。
func (app *ChatApp) renderShareImage(snapshot shareImageState) {
	if snapshot.Message == nil {
		return
	}
	model := app.modelForShare()

	app.mu.Lock()
	app.shareImage.Rendering = true
	app.shareImage.Err = ""
	app.shareImage.Revision++
	rev := app.shareImage.Revision
	app.mu.Unlock()

	card := share.Card{
		Title:  snapshot.Title,
		Model:  model,
		Answer: snapshot.Message.Text,
		Mode:   share.WidthWide,
		Dark:   snapshot.Options.Dark,
		// 分享图跟随当前界面主题，换肤后不会退回 Lobe 配色。
		Theme:      app.shareTheme(snapshot.Options.Dark),
		WithFooter: snapshot.Options.Footer,
	}
	if snapshot.Options.Narrow {
		card.Mode = share.WidthNarrow
	}
	if snapshot.Options.Question && snapshot.Question != "" {
		card.Question = snapshot.Question
	}

	// 没有异步派发器（无头测试、CLI 之类）时同步出图：那时也没有「主线程」
	// 会被卡住的顾虑，同步还能让调用方立刻拿到结果。
	if !app.asyncDispatcher {
		res, err := share.Render(card)
		app.applyShareImageResult(rev, res, err)
		return
	}
	dispatch := app.Dispatcher
	go func() {
		res, err := share.Render(card)
		dispatch(func() { app.applyShareImageResult(rev, res, err) })
	}()
}

// applyShareImageResult 把后台渲染结果写回状态（UI 线程）。
func (app *ChatApp) applyShareImageResult(rev int, res share.Result, err error) {
	app.mu.Lock()
	defer app.mu.Unlock()
	// 过期结果直接丢弃：期间可能改了选项或已关窗。
	if !app.shareImage.Open || rev != app.shareImage.Revision {
		return
	}
	app.shareImage.Rendering = false
	if err != nil {
		app.shareImage.Err = err.Error()
		return
	}
	app.shareImage.PNG = res.PNG
	app.shareImage.Width = res.Width
	app.shareImage.Height = res.Height
	app.shareImage.Truncated = res.Truncated
	app.shareImage.Err = ""
	app.shareImage.Bitmap = nil
}

// copyShareImage 把出好的图放进剪贴板。
func (app *ChatApp) copyShareImage() {
	app.mu.Lock()
	raw := app.shareImage.PNG
	app.mu.Unlock()
	if len(raw) == 0 {
		return
	}
	put := app.OnCopyImage
	if put == nil {
		app.toast(feedback.ToastWarning, locales.ShareImageCopyUnsupported(), "")
		return
	}
	if err := put(raw); err != nil {
		app.toast(feedback.ToastError, locales.ShareImageCopyFailed(), err.Error())
		return
	}
	app.toast(feedback.ToastSuccess, locales.ShareImageCopied(), "")
}

// saveShareImage 把出好的图交给宿主导出成文件。
func (app *ChatApp) saveShareImage() {
	app.mu.Lock()
	raw := app.shareImage.PNG
	title := app.shareImage.Title
	app.mu.Unlock()
	if len(raw) == 0 {
		return
	}
	save := app.OnSaveImage
	if save == nil {
		app.toast(feedback.ToastWarning, locales.ShareImageSaveUnsupported(), "")
		return
	}
	name := shareImageFileName(title)
	dispatch := app.Dispatcher
	go func() {
		path, err := save(name, raw)
		if dispatch == nil {
			return
		}
		dispatch(func() {
			switch {
			case err != nil:
				app.toast(feedback.ToastError, locales.ShareImageSaveFailed(), err.Error())
			case path != "":
				app.toast(feedback.ToastSuccess, locales.ShareImageSaved(), path)
			}
		})
	}()
}

// shareImageFileName 生成分享图默认文件名（替换路径分隔符等非法字符）。
func shareImageFileName(title string) string {
	base := strings.TrimSpace(title)
	if base == "" {
		base = "CoFellow"
	}
	base = strings.NewReplacer("/", "-", "\\", "-", ":", "-", "\n", " ", "\t", " ").Replace(base)
	if runes := []rune(base); len(runes) > 60 {
		base = string(runes[:60])
	}
	return fmt.Sprintf("CoFellow_%s_%s.png", base, time.Now().Format("2006-01-02"))
}

// renderShareImageModal 渲染分享弹窗（每帧 View 调用，未打开时立即返回）。
func (app *ChatApp) renderShareImageModal(c *ui.Context) {
	app.mu.Lock()
	state := app.shareImage
	app.mu.Unlock()
	if !state.Open {
		return
	}
	tk := themeutil.Of(c)

	open := true
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.55))
		viewW, viewH := c.Size()
		panelW := min(max(viewW*0.78, 640), 1080)
		panelH := min(max(viewH*0.82, 480), 900)
		panel.Width(panelW).Height(panelH).Padding(0).Radius(14).Gap(0).
			AlignItems(ui.Stretch).Background(tk.BgElevated).
			Shadow(0, 24, 64, 0, ui.RGBA(0, 0, 0, 0.45))

		panel.Children(func() {
			app.shareImageHeader(c, tk)
			bodyH := max(panelH-shareHeaderHeight-shareFooterHeight, 1)
			ui.Row(c).FillWidth().Height(bodyH).AlignItems(ui.Stretch).Children(func() {
				app.shareImagePreview(c, tk, state)
				app.shareImageSidebar(c, tk, state)
			})
			app.shareImageFooter(c, tk, state)
		})
	})
	if !open {
		app.closeShareImageModal()
	}
}

// shareImageHeader 画弹窗标题栏。
func (app *ChatApp) shareImageHeader(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).FillWidth().Height(shareHeaderHeight).PaddingX(20).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		ui.Text(c, locales.ShareImageTitle()).FontSize(16).FontWeight(600).TextColor(tk.Text)
		ui.Spacer(c)
		close := ui.ButtonBase(c).Size(28, 28).Radius(14).AlignItems(ui.Center).
			Justify(ui.Center).Cursor(ui.CursorPointer).Label("Close share")
		if close.Hovered() {
			close.Background(tk.FillSecondary)
		}
		close.Children(func() {
			display.Icon(c, lucide.X(), display.IconProps{Size: 16}).TextColor(tk.TextSecondary)
		})
		if close.Clicked() {
			app.closeShareImageModal()
		}
	})
}

// shareImagePreview 画左侧预览区（可滚动查看长图）。
//
// 注意这里不能写 Height(ui.Auto)：那会让列高按内容撑开，覆盖外层 Row 的
// Stretch，里面的 ui.Scroll 也就失去高度约束，长图会直接溢出弹窗、盖住页脚
// （用户实拍过）。高度由外层固定高度的 Row 拉伸给出，滚动容器用 Grow 吃掉它。
func (app *ChatApp) shareImagePreview(c *ui.Context, tk *theme.Tokens, state shareImageState) {
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).MinHeight(0).Padding(16).
		Background(tk.BgLayout).Children(func() {
		if state.Err != "" {
			display.Text(c, locales.ShareImageGenerateFailed(state.Err), display.TextProps{
				Type: display.TextDanger, FontSize: FontSmall, Rows: 4,
			})
			return
		}
		if len(state.PNG) == 0 {
			label := locales.ShareImageGenerating()
			display.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			return
		}
		bmp := app.shareImageBitmap()
		if bmp == nil {
			display.Text(c, locales.ShareImagePreviewDecodeFailed(), display.TextProps{Type: display.TextDanger, FontSize: FontSmall})
			return
		}
		// 预览按容器宽度等比缩放；图片高度常远超可视区，必须由滚动容器裁剪，
		// 否则会撑开整列并把页脚顶出弹窗。
		ui.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Label("Share image preview").
			TrackScroll(&app.shareImage.Scroll).Children(func() {
			ui.Image(c, bmp).FillWidth()
		})
	})
}

// shareImageBitmap 取（或按需解码）预览位图。
//
// 按原始像素解码一次并常驻，直到下一次重新出图（applyShareImageResult 会清空）。
// 分享图本身已经是 2x，预览再缩放画小只会更清晰，不必重复解码。
func (app *ChatApp) shareImageBitmap() *ui.Bitmap {
	app.mu.Lock()
	defer app.mu.Unlock()
	if !app.shareImage.Open {
		return nil
	}
	if app.shareImage.Bitmap != nil {
		return app.shareImage.Bitmap
	}
	bmp, err := ui.DecodeBitmap(app.shareImage.PNG)
	if err != nil {
		return nil
	}
	app.shareImage.Bitmap = bmp
	return bmp
}

// shareImageSidebar 画右侧选项与操作按钮。
func (app *ChatApp) shareImageSidebar(c *ui.Context, tk *theme.Tokens, state shareImageState) {
	ui.Column(c).Shrink(0).Width(shareSidebarWidth).MinHeight(0).Padding(16).Gap(14).
		BorderWidth(0, 1, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
		dimText := func(label string) {
			display.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		}

		dimText(locales.ShareImageWidth())
		narrow := state.Options.Narrow
		app.shareImageChoice(c, tk, &narrow, locales.ShareImageWide(), locales.ShareImageNarrow(), func(v bool) {
			app.updateShareOptions(func(o *shareImageOptions) { o.Narrow = v })
		})

		dimText(locales.ShareImageColor())
		dark := state.Options.Dark
		app.shareImageChoice(c, tk, &dark, locales.ShareImageLight(), locales.ShareImageDark(), func(v bool) {
			app.updateShareOptions(func(o *shareImageOptions) { o.Dark = v })
		})

		ui.Spacer(c)

		app.shareImageSwitch(c, tk, locales.ShareImageShowFooter(), state.Options.Footer, func(v bool) {
			app.updateShareOptions(func(o *shareImageOptions) { o.Footer = v })
		})
		if state.Question != "" {
			app.shareImageSwitch(c, tk, locales.ShareImageIncludeQuestion(), state.Options.Question, func(v bool) {
				app.updateShareOptions(func(o *shareImageOptions) { o.Question = v })
			})
		}
	})
}

// shareImageFooter 画弹窗底部：尺寸信息 + 复制/保存按钮。
func (app *ChatApp) shareImageFooter(c *ui.Context, tk *theme.Tokens, state shareImageState) {
	ui.Row(c).FillWidth().Height(shareFooterHeight).PaddingX(20).
		AlignItems(ui.Center).Gap(12).BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
		switch {
		case state.Rendering:
			display.Text(c, locales.ShareImageGeneratingShort(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		case state.Err != "":
			display.Text(c, locales.ShareImageGenerateFailedShort(), display.TextProps{Type: display.TextDanger, FontSize: FontCaption})
		case len(state.PNG) > 0:
			info := fmt.Sprintf("%d × %d", state.Width, state.Height)
			if state.Truncated {
				info += locales.ShareImageTruncated()
			}
			display.Text(c, info, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		}
		ui.Spacer(c)

		disabled := state.Rendering || len(state.PNG) == 0
		if disabled {
			ui.ButtonBase(c).Height(32).PaddingX(14).Radius(8).
				Background(tk.FillTertiary).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Text(c, locales.ShareImageCopy()).FontSize(13).TextColor(tk.TextTertiary)
			})
			ui.ButtonBase(c).Height(32).PaddingX(14).Radius(8).
				Background(tk.FillTertiary).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Text(c, locales.ShareImageSave()).FontSize(13).TextColor(tk.TextTertiary)
			})
			return
		}

		copy := ui.ButtonBase(c).Height(32).PaddingX(14).Radius(8).
			Background(tk.Primary).AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).
			Label("Copy image")
		if copy.Clicked() {
			app.copyShareImage()
		}
		copy.Children(func() {
			ui.Text(c, locales.ShareImageCopy()).FontSize(13).TextColor(tk.PrimaryForeground)
		})

		save := ui.ButtonBase(c).Height(32).PaddingX(14).Radius(8).
			Background(tk.FillSecondary).AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).
			Label("Save image")
		if save.Hovered() {
			save.Background(tk.FillTertiary)
		}
		if save.Clicked() {
			app.saveShareImage()
		}
		save.Children(func() {
			ui.Text(c, locales.ShareImageSave()).FontSize(13).TextColor(tk.Text)
		})
	})
}

// shareImageChoice 画一个两选一分段控件（左侧 false、右侧 true）。
func (app *ChatApp) shareImageChoice(c *ui.Context, tk *theme.Tokens, value *bool, left, right string, onChange func(bool)) {
	ui.Row(c).FillWidth().Height(30).Radius(8).Padding(2).Gap(2).
		Background(tk.FillTertiary).Children(func() {
		seg := func(label string, v bool) {
			on := *value == v
			b := ui.ButtonBase(c).Grow(1).Height(26).Radius(6).AlignItems(ui.Center).
				Justify(ui.Center).Cursor(ui.CursorPointer).Label(locales.ShareImageOptionLabel(label))
			if on {
				b.Background(tk.BgElevated)
			}
			if b.Clicked() {
				onChange(v)
			}
			b.Children(func() {
				color := tk.TextSecondary
				if on {
					color = tk.Text
				}
				ui.Text(c, label).FontSize(13).TextColor(color)
			})
		}
		seg(left, false)
		seg(right, true)
	})
}

// shareImageSwitch 画一行「标签 + 自绘开关」。
//
// 为什么不用 ui.Switch：它的外观取自 MyGo 默认主题，与 Lobe 令牌不是一套，
// 深色卡片上「开/关」两态几乎看不出差别（实测）。这里自绘一个轨道 + 圆钮，
// 颜色全取当前令牌，两态对比明确。
func (app *ChatApp) shareImageSwitch(c *ui.Context, tk *theme.Tokens, label string, on bool, onChange func(bool)) {
	const trackW, trackH = 34, 20
	ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(13).TextColor(tk.Text)
		ui.Spacer(c)
		track := ui.ButtonBase(c).Width(trackW).Height(trackH).Radius(trackH / 2).
			Cursor(ui.CursorPointer).Label(locales.ShareImageSwitchLabel(label)).AlignItems(ui.Center)
		if on {
			track.Background(tk.Primary).Justify(ui.End)
		} else {
			track.Background(tk.FillTertiary).Justify(ui.Start)
		}
		track.Children(func() {
			ui.Box(c).Width(trackH - 4).Height(trackH - 4).Radius((trackH - 4) / 2).
				Background(tk.BgContainer)
		})
		if track.Clicked() {
			onChange(!on)
		}
	})
}

// updateShareOptions 修改选项并触发一次重渲染。
func (app *ChatApp) updateShareOptions(mutate func(*shareImageOptions)) {
	app.mu.Lock()
	if !app.shareImage.Open {
		app.mu.Unlock()
		return
	}
	before := app.shareImage.Options
	mutate(&app.shareImage.Options)
	if app.shareImage.Options == before {
		app.mu.Unlock()
		return
	}
	snapshot := app.shareImage
	app.mu.Unlock()
	app.renderShareImage(snapshot)
}
