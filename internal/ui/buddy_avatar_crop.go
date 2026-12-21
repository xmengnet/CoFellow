package ui

// buddy_avatar_crop.go：自定义伙伴头像的选图与圆形裁剪。
//
// 交互对齐图片预览（image_preview.go）：滚轮/双指缩放、拖拽平移，圆形视口
// 内的内容就是最终头像。确认后把裁剪框折成归一化坐标交给 buddy 包编码成
// 256×256 PNG data URL，写进创建草稿——创建之后与预设头像走同一条存储路径，
// 手机端与 Web 端不需要额外的图片接口。

import (
	"fmt"
	"math"
	"os"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

const (
	// buddyCropViewSize 是圆形裁剪视口的边长（DIP）。
	buddyCropViewSize float32 = 260
	buddyCropZoomMin  float32 = 1
	buddyCropZoomMax  float32 = 4
	// buddyCropWheelRate 与图片预览一致：滚轮/触控板连续缩放。
	buddyCropWheelRate float32 = 0.004
	// buddyAvatarDecodeSide 是裁剪弹窗里预览图的解码上限：足够看清细节，
	// 又不至于为了 260 DIP 的视口把一张 4000px 的照片整张留在内存里。
	buddyAvatarDecodeSide = 1024
)

// buddyCropGeometry 是一帧里裁剪视口与图像的几何快照。
type buddyCropGeometry struct {
	view       float32
	imgW, imgH float32
	base, zoom float32
	contentW   float32
	contentH   float32
	drawPanX   float32
	drawPanY   float32
}

// buddyCropGeometryOf 按当前缩放与平移算出一帧的几何。
func buddyCropGeometryOf(imgW, imgH float32, zoom, panX, panY float32) buddyCropGeometry {
	g := buddyCropGeometry{view: buddyCropViewSize, imgW: imgW, imgH: imgH}
	if imgW <= 0 || imgH <= 0 {
		return g
	}
	// 基准倍率让图片铺满圆形视口（cover），缩放再在此基础上放大。
	g.base = max(buddyCropViewSize/imgW, buddyCropViewSize/imgH)
	g.zoom = clampBuddyCropZoom(zoom)
	g.contentW = imgW * g.base * g.zoom
	g.contentH = imgH * g.base * g.zoom
	g.drawPanX = clampBuddyCropPan(panX, g.contentW)
	g.drawPanY = clampBuddyCropPan(panY, g.contentH)
	return g
}

func clampBuddyCropZoom(zoom float32) float32 {
	if zoom < buddyCropZoomMin {
		return buddyCropZoomMin
	}
	if zoom > buddyCropZoomMax {
		return buddyCropZoomMax
	}
	return zoom
}

// clampBuddyCropPan 保证图片始终盖满视口：图片小于视口时居中。
func clampBuddyCropPan(pan, content float32) float32 {
	limit := (content - buddyCropViewSize) / 2
	if limit <= 0 {
		return 0
	}
	return min(max(pan, -limit), limit)
}

// pickBuddyAvatarImage 打开系统选图对话框，读盘并进入裁剪弹窗。
//
// 选图是阻塞式原生对话框，必须放到后台协程，再用 Dispatcher 切回 UI 线程。
func (app *ChatApp) pickBuddyAvatarImage() {
	if app.OnPickImage == nil {
		app.toast(feedback.ToastWarning, locales.BuddyAvatarPickUnsupported(), "")
		return
	}
	pick := app.OnPickImage
	dispatch := app.Dispatcher
	go func() {
		path, err := pick()
		apply := func() { app.openBuddyAvatarCrop(path, err) }
		if dispatch == nil {
			apply()
			return
		}
		dispatch(apply)
	}()
}

// openBuddyAvatarCrop 读取所选图片并打开裁剪弹窗。
func (app *ChatApp) openBuddyAvatarCrop(path string, pickErr error) {
	if pickErr != nil {
		app.toast(feedback.ToastError, locales.BuddyAvatarPickFailed(), pickErr.Error())
		return
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return // 用户取消
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		app.toast(feedback.ToastError, locales.BuddyAvatarReadFailed(), err.Error())
		return
	}
	bmp, err := ui.DecodeBitmapScaled(raw, buddyAvatarDecodeSide)
	if err != nil {
		app.toast(feedback.ToastError, locales.BuddyAvatarDecodeFailed(), locales.BuddyAvatarDecodeFailedDetail())
		return
	}
	app.mu.Lock()
	app.releaseBuddyAvatarCropLocked()
	app.buddyAvatarCropBmp = bmp
	app.buddyAvatarCropRaw = raw
	app.BuddyAvatarCropOpen = true
	app.mu.Unlock()
}

// closeBuddyAvatarCrop 取消裁剪并释放原图。
func (app *ChatApp) closeBuddyAvatarCrop() {
	app.mu.Lock()
	app.BuddyAvatarCropOpen = false
	app.releaseBuddyAvatarCropLocked()
	app.mu.Unlock()
}

// releaseBuddyAvatarCropLocked 释放裁剪期间的位图与原始字节（调用方持锁）。
func (app *ChatApp) releaseBuddyAvatarCropLocked() {
	app.buddyAvatarCropBmp = nil
	app.buddyAvatarCropRaw = nil
	app.buddyAvatarCropDrag = false
	app.BuddyAvatarCropZoom = float64(buddyCropZoomMin)
	app.BuddyAvatarCropPanX = 0
	app.BuddyAvatarCropPanY = 0
}

// confirmBuddyAvatarCrop 把当前圆形视口折成归一化裁剪框并编码头像。
func (app *ChatApp) confirmBuddyAvatarCrop() {
	app.mu.Lock()
	raw := app.buddyAvatarCropRaw
	bmp := app.buddyAvatarCropBmp
	zoom := float32(app.BuddyAvatarCropZoom)
	panX, panY := app.BuddyAvatarCropPanX, app.BuddyAvatarCropPanY
	app.mu.Unlock()
	if len(raw) == 0 || bmp == nil {
		app.closeBuddyAvatarCrop()
		return
	}
	imgW, imgH := ui.ImageSize(bmp)
	geo := buddyCropGeometryOf(imgW, imgH, zoom, panX, panY)
	if geo.imgW <= 0 || geo.imgH <= 0 {
		app.closeBuddyAvatarCrop()
		return
	}
	scale := geo.base * geo.zoom
	cx := float64(imgW/2 - geo.drawPanX/scale)
	cy := float64(imgH/2 - geo.drawPanY/scale)
	radius := float64(buddyCropViewSize/2/scale) / float64(min(imgW, imgH))
	dataURL, err := buddy.RenderAvatarDataURL(raw, &buddy.AvatarCrop{
		CenterX: cx / float64(imgW),
		CenterY: cy / float64(imgH),
		Radius:  radius,
	})
	if err != nil {
		app.toast(feedback.ToastError, locales.BuddyAvatarRenderFailed(), err.Error())
		return
	}
	app.mu.Lock()
	app.NewBuddyAvatar = dataURL
	app.BuddyAvatarCropOpen = false
	app.releaseBuddyAvatarCropLocked()
	app.mu.Unlock()
}

// setBuddyCropZoom 以视口中心为锚点缩放，并把平移收进新尺寸的合法范围。
func (app *ChatApp) setBuddyCropZoom(next float32) {
	app.mu.Lock()
	defer app.mu.Unlock()
	next = clampBuddyCropZoom(next)
	if app.buddyAvatarCropBmp == nil {
		return
	}
	w, h := ui.ImageSize(app.buddyAvatarCropBmp)
	if w <= 0 || h <= 0 {
		return
	}
	base := max(buddyCropViewSize/w, buddyCropViewSize/h)
	app.BuddyAvatarCropZoom = float64(next)
	app.BuddyAvatarCropPanX = clampBuddyCropPan(app.BuddyAvatarCropPanX, w*base*next)
	app.BuddyAvatarCropPanY = clampBuddyCropPan(app.BuddyAvatarCropPanY, h*base*next)
}

// handleBuddyCropInput 处理裁剪视口上的滚轮、捏合与拖拽。
func (app *ChatApp) handleBuddyCropInput(ev ui.InputEvent, geo buddyCropGeometry) bool {
	switch ev.Kind {
	case ui.InputScroll:
		app.setBuddyCropZoom(geo.zoom * float32(math.Exp(float64(-ev.DY*buddyCropWheelRate))))
		return true
	case ui.InputZoom:
		app.setBuddyCropZoom(geo.zoom * ev.Scale)
		return true
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		app.mu.Lock()
		app.buddyAvatarCropDrag = true
		app.buddyAvatarCropDragX = ev.X
		app.buddyAvatarCropDragY = ev.Y
		app.mu.Unlock()
		return true
	case ui.InputPointerMove:
		return app.dragBuddyCrop(ev.X, ev.Y, geo)
	case ui.InputPointerUp:
		app.mu.Lock()
		was := app.buddyAvatarCropDrag
		app.buddyAvatarCropDrag = false
		app.mu.Unlock()
		return was
	}
	return false
}

func (app *ChatApp) dragBuddyCrop(x, y float32, geo buddyCropGeometry) bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	if !app.buddyAvatarCropDrag {
		return false
	}
	dx, dy := x-app.buddyAvatarCropDragX, y-app.buddyAvatarCropDragY
	app.buddyAvatarCropDragX, app.buddyAvatarCropDragY = x, y
	if dx == 0 && dy == 0 {
		return true
	}
	app.BuddyAvatarCropPanX = clampBuddyCropPan(app.BuddyAvatarCropPanX+dx, geo.contentW)
	app.BuddyAvatarCropPanY = clampBuddyCropPan(app.BuddyAvatarCropPanY+dy, geo.contentH)
	return true
}

// renderBuddyAvatarCropModal 渲染圆形裁剪弹窗。
func (app *ChatApp) renderBuddyAvatarCropModal(c *ui.Context) {
	app.mu.Lock()
	open := app.BuddyAvatarCropOpen
	bmp := app.buddyAvatarCropBmp
	zoom := float32(app.BuddyAvatarCropZoom)
	panX, panY := app.BuddyAvatarCropPanX, app.BuddyAvatarCropPanY
	dragging := app.buddyAvatarCropDrag
	app.mu.Unlock()
	if !open || bmp == nil {
		return
	}
	tk := themeutil.Of(c)
	imgW, imgH := ui.ImageSize(bmp)
	geo := buddyCropGeometryOf(imgW, imgH, zoom, panX, panY)

	appModal(c, &app.BuddyAvatarCropOpen, 380, func() {
		display.Text(c, locales.BuddyAvatarCropTitle(), display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, locales.BuddyAvatarCropIntro(), display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall,
		})

		ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
			cursor := ui.CursorGrab
			if dragging {
				cursor = ui.CursorGrabbing
			}
			viewport := ui.Box(c).Size(buddyCropViewSize, buddyCropViewSize).Shrink(0).
				Radius(buddyCropViewSize/2).ClipInset(0, 0, 0, 0, buddyCropViewSize/2).
				Background(tk.Fill).Border(2, tk.Primary).Cursor(cursor).Label(locales.BuddyAvatarCropArea())
			viewport.HandleInput(func(ev ui.InputEvent) bool {
				return app.handleBuddyCropInput(ev, geo)
			})
			viewport.Children(func() {
				ui.Image(c, bmp).Absolute().
					Left((buddyCropViewSize-geo.contentW)/2+geo.drawPanX).
					Top((buddyCropViewSize-geo.contentH)/2+geo.drawPanY).
					Size(geo.contentW, geo.contentH)
				// 边框必须画在图片之上：viewport 自己的 Border 会被子元素盖住。
				ui.Box(c).Absolute().Left(0).Top(0).
					Size(buddyCropViewSize, buddyCropViewSize).
					Radius(buddyCropViewSize/2).Border(2, tk.Primary).IgnoreInput(true)
			})
		})

		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Gap(10).Children(func() {
			if action.Button(c, "−", action.ButtonProps{Variant: action.Default}).Clicked() {
				app.setBuddyCropZoom(geo.zoom / 1.25)
			}
			display.Text(c, fmt.Sprintf("%.1f×", geo.zoom), display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
			if action.Button(c, "+", action.ButtonProps{Variant: action.Default}).Clicked() {
				app.setBuddyCropZoom(geo.zoom * 1.25)
			}
			if action.Button(c, locales.BuddyAvatarReset(), action.ButtonProps{Variant: action.Text, Size: theme.Middle}).Clicked() {
				app.mu.Lock()
				app.BuddyAvatarCropZoom = float64(buddyCropZoomMin)
				app.BuddyAvatarCropPanX = 0
				app.BuddyAvatarCropPanY = 0
				app.mu.Unlock()
			}
		})

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, locales.BuddyAvatarCancel(), action.ButtonProps{Variant: action.Default}).Clicked() {
				app.closeBuddyAvatarCrop()
			}
			if action.Button(c, locales.BuddyAvatarUse(), action.ButtonProps{Variant: action.Primary}).Clicked() {
				app.confirmBuddyAvatarCrop()
			}
		})
	})
	if !app.BuddyAvatarCropOpen {
		app.closeBuddyAvatarCrop()
	}
}

// buddyAvatarBitmap 把 data URL 头像解成位图并缓存。
//
// 头像文字可能只变一次，但侧栏每帧都会画它；每帧 base64 解码会直接卡住
// UI 线程。缓存键用内容而不是伙伴 id：同一张图换伙伴也能复用。
func (app *ChatApp) buddyAvatarBitmap(avatar string) *ui.Bitmap {
	if !buddy.IsDataAvatar(avatar) {
		return nil
	}
	key := avatar
	app.mu.Lock()
	if bmp := app.buddyAvatarBitmaps[key]; bmp != nil {
		app.mu.Unlock()
		return bmp
	}
	app.mu.Unlock()

	raw, err := buddy.DecodeDataAvatar(avatar)
	if err != nil {
		return nil
	}
	bmp, err := ui.DecodeBitmapScaled(raw, 256)
	if err != nil {
		return nil
	}
	app.mu.Lock()
	if app.buddyAvatarBitmaps == nil {
		app.buddyAvatarBitmaps = make(map[string]*ui.Bitmap)
	}
	app.buddyAvatarBitmaps[key] = bmp
	app.mu.Unlock()
	return bmp
}

// renderBuddyAvatarImage 把位图画进给定尺寸的圆形盒子。
func renderBuddyAvatarImage(c *ui.Context, bmp *ui.Bitmap, size float32) {
	ui.Box(c).Size(size, size).Shrink(0).Radius(size/2).
		ClipInset(0, 0, 0, 0, size/2).Children(func() {
		ui.Image(c, bmp).Size(size, size)
	})
}
