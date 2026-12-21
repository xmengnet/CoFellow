package ui

import (
	"encoding/base64"
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件实现图片预览弹窗：适应窗口、缩放（按钮 / 滚轮 / 双击）、拖拽平移，
// 以及把原图保存到本地。
//
// 状态归 ChatApp 所有（PreviewImage 与 PreviewZoom/PreviewPan*），这里只做投影：
//   - 缩放的锚点语义是「指针下的图像内容不动」，与系统图片查看器一致；
//   - 平移以「图片中心相对视口中心的位移」记账：窗口缩小时绘制阶段只做局部
//     收敛、不把被裁掉的位移写回状态，用户把窗口拉大还能回到原来的位置。

const (
	// previewZoomFit 是「适应窗口」的基准倍率：1 表示整张图刚好放进视口。
	previewZoomFit float32 = 1
	// previewZoomMin/Max 是缩放倍率的上下限。下限留一点缩小的余量，
	// 上限保证 4K 截图放大后仍能看清细节。
	previewZoomMin float32 = 0.5
	previewZoomMax float32 = 8
	// previewZoomStep 是按钮每次缩放的步长。
	previewZoomStep float32 = 1.25
	// previewWheelRate 把滚轮位移（DIP）换算成缩放指数：
	// 一格约 50 DIP 时缩放 18%，触控板的细碎滚动则连续平滑。
	previewWheelRate float32 = 0.004
	// previewFooterHeight 是底部文件名与工具条的高度。
	previewFooterHeight float32 = 44
	// previewPanelRatio 是弹窗占视口的比例：放大后要尽可能多看到像素。
	previewPanelRatio float32 = 0.92
)

// previewGeometry 是一帧里预览视口与图像的几何快照。
// HandleInput 与工具条都按它计算缩放锚点与平移边界，避免各处重复推导。
type previewGeometry struct {
	areaW, areaH float32
	fit          float32
	bmpW, bmpH   float32
}

// content 返回某倍率下图像在屏幕上的尺寸。
func (g previewGeometry) content(zoom float32) (w, h float32) {
	return g.bmpW * g.fit * zoom, g.bmpH * g.fit * zoom
}

// previewZoomOr 把零值（尚未打开过预览）归一成「适应窗口」。
func previewZoomOr(zoom float32) float32 {
	if zoom <= 0 {
		return previewZoomFit
	}
	return zoom
}

// clampPreviewZoom 把倍率收进 [previewZoomMin, previewZoomMax]。
func clampPreviewZoom(zoom float32) float32 {
	if zoom < previewZoomMin {
		return previewZoomMin
	}
	if zoom > previewZoomMax {
		return previewZoomMax
	}
	return zoom
}

// clampPreviewPan 把图片中心相对视口中心的位移收进可见范围：
// 图片小于视口时居中；大于视口时最多允许拖到图像边缘与视口边缘对齐。
func clampPreviewPan(pan, content, area float32) float32 {
	limit := (content - area) / 2
	if limit <= 0 {
		return 0
	}
	if pan < -limit {
		return -limit
	}
	if pan > limit {
		return limit
	}
	return pan
}

// previewFitScale 返回把图像放进视口的等比缩放；小图不放大（避免糊）。
func previewFitScale(imgW, imgH, areaW, areaH float32) float32 {
	if imgW <= 0 || imgH <= 0 || areaW <= 0 || areaH <= 0 {
		return 1
	}
	return min(min(areaW/imgW, areaH/imgH), 1)
}

// openImagePreview 打开图片预览弹窗。保存附件本身而不是 bitmap，
// 这样弹窗里每次渲染都复用同一份惰性解码结果。
func (app *ChatApp) openImagePreview(a *Attachment) {
	if a == nil || a.Kind != AttachmentImage {
		return
	}
	app.mu.Lock()
	old := app.PreviewImage
	app.PreviewImage = a
	app.resetPreviewViewLocked()
	app.mu.Unlock()
	// 从一张图直接切到另一张时，上一张的全尺寸位图不该跟着新弹窗常驻。
	if old != nil && old != a {
		old.releasePreview()
	}
}

// closeImagePreview 关闭预览弹窗：释放全尺寸预览位图，并清空缩放/平移状态。
func (app *ChatApp) closeImagePreview() {
	app.mu.Lock()
	img := app.PreviewImage
	app.PreviewImage = nil
	app.resetPreviewViewLocked()
	app.mu.Unlock()
	if img != nil {
		img.releasePreview()
	}
}

// resetPreviewViewLocked 复位缩放、平移与拖拽状态。调用方需持有 app.mu。
func (app *ChatApp) resetPreviewViewLocked() {
	app.PreviewZoom = previewZoomFit
	app.PreviewPanX = 0
	app.PreviewPanY = 0
	app.previewDragging = false
}

// renderImagePreviewModal 渲染图片预览弹窗：视口 + 底部工具条。
//
// 尺寸策略：弹窗固定占视口的 previewPanelRatio，图片在其中「适应窗口」显示；
// 放大后图像可以超出视口，靠 Clip 裁掉并用拖拽平移查看。
func (app *ChatApp) renderImagePreviewModal(c *ui.Context) {
	app.mu.Lock()
	img := app.PreviewImage
	zoom := previewZoomOr(app.PreviewZoom)
	panX, panY := app.PreviewPanX, app.PreviewPanY
	dragging := app.previewDragging
	app.mu.Unlock()
	if img == nil {
		return
	}
	zoom = clampPreviewZoom(zoom)

	viewW, viewH := c.Size()
	panelW := min(max(viewW*previewPanelRatio, 320), viewW)
	panelH := min(max(viewH*previewPanelRatio, previewFooterHeight+160), viewH)
	areaW, areaH := panelW, max(panelH-previewFooterHeight, 1)

	// 预览按视口上限解码；缩放时同步抬高分辨率，否则放大后只看得到糊块。
	bmp := img.previewBitmapForView(max(viewW, viewH)*previewPanelRatio, zoom)
	if bmp == nil {
		return
	}
	bw, bh := ui.ImageSize(bmp)
	geo := previewGeometry{
		areaW: areaW,
		areaH: areaH,
		fit:   previewFitScale(bw, bh, areaW, areaH),
		bmpW:  bw,
		bmpH:  bh,
	}
	dw, dh := geo.content(zoom)
	// 绘制阶段只做局部收敛：窗口变窄时先把图片拉回可见范围，不写回状态。
	drawPanX := clampPreviewPan(panX, dw, areaW)
	drawPanY := clampPreviewPan(panY, dh, areaH)

	tk := themeutil.Of(c)
	open := true
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.78))

		panel.Width(panelW).Height(panelH).Padding(0).Radius(12).Gap(0).
			AlignItems(ui.Stretch).Background(tk.BgElevated).
			Shadow(0, 24, 64, 0, ui.RGBA(0, 0, 0, 0.45)).Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.3))

		panel.Children(func() {
			// 视口接管滚轮缩放、捏合与拖拽平移；图像通过绝对定位画在中心 + 平移处。
			cursor := ui.CursorGrab
			if dragging {
				cursor = ui.CursorGrabbing
			}
			viewport := ui.Box(c).FillWidth().Height(areaH).Clip().
				ClipInset(0, 0, 0, 0, 12).Background(tk.Fill).
				Cursor(cursor).Label(locales.ImagePreviewArea())
			viewport.HandleInput(func(ev ui.InputEvent) bool {
				return app.handlePreviewInput(ev, geo)
			})
			viewport.Children(func() {
				ui.Image(c, bmp).Absolute().
					Left((areaW-dw)/2+drawPanX).
					Top((areaH-dh)/2+drawPanY).
					Size(dw, dh)
			})

			app.renderPreviewFooter(c, tk, img, zoom, geo)
		})
	})

	// DialogBase 的 open 由外部布尔控制；点遮罩或按 Esc 后统一走关闭清理。
	if !open {
		app.closeImagePreview()
	}
}

// renderPreviewFooter 渲染底部工具条：文件名在左，缩放/保存/关闭在右。
func (app *ChatApp) renderPreviewFooter(c *ui.Context, tk *theme.Tokens, img *Attachment, zoom float32, geo previewGeometry) {
	ui.Row(c).FillWidth().Height(previewFooterHeight).Padding(0, 12).
		AlignItems(ui.Center).Gap(8).Background(tk.BgElevated).Children(func() {
		display.Icon(c, lucide.Image(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
		ui.Column(c).Gap(0).MaxWidth(geo.areaW * 0.45).Children(func() {
			display.Text(c, img.Name, display.TextProps{FontSize: FontSmall, Rows: 1})
			display.Text(c, attachmentDisplaySize(img.Size), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})
		ui.Spacer(c)

		// 缩放：−/＋ 以视口中心为锚点，中间的倍率只是读数。
		if iconButton(c, lucide.ZoomOut(), iconButtonProps{
			Label: locales.ImagePreviewZoomOutLabel(), Tip: locales.ImagePreviewZoomOut(), Size: iconBtnLarge,
		}).Clicked() {
			app.setPreviewZoom(geo, 0, 0, zoom/previewZoomStep)
		}
		ui.Column(c).Width(40).AlignItems(ui.Center).Children(func() {
			display.Text(c, fmt.Sprintf("%.1f×", zoom), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})
		if iconButton(c, lucide.ZoomIn(), iconButtonProps{
			Label: locales.ImagePreviewZoomInLabel(), Tip: locales.ImagePreviewZoomIn(), Size: iconBtnLarge,
		}).Clicked() {
			app.setPreviewZoom(geo, 0, 0, zoom*previewZoomStep)
		}
		if action.Button(c, locales.ImagePreviewFit(), action.ButtonProps{
			Variant: action.Text, Size: theme.Middle,
		}).Clicked() {
			app.setPreviewZoom(geo, 0, 0, previewZoomFit)
		}
		if action.Button(c, locales.CommonSave(), action.ButtonProps{
			Variant: action.Default, Size: theme.Middle,
		}).Clicked() {
			app.savePreviewImage()
		}
		if iconButton(c, lucide.X(), iconButtonProps{
			Label: locales.ImagePreviewCloseLabel(), Tip: locales.CommonClose(), Size: iconBtnLarge,
		}).Clicked() {
			app.closeImagePreview()
		}
	})
}

// handlePreviewInput 处理视口上的滚轮、捏合、拖拽与双击。
//
// 事件坐标是相对视口的 DIP；缩放锚点统一换算成「相对视口中心」的位移，
// 与 PreviewPan* 的记账口径一致。
func (app *ChatApp) handlePreviewInput(ev ui.InputEvent, geo previewGeometry) bool {
	anchorX, anchorY := ev.X-geo.areaW/2, ev.Y-geo.areaH/2
	switch ev.Kind {
	case ui.InputScroll:
		// 滚轮向下（DY 为正）缩小；触控板两指滚动同样连续缩放。
		app.zoomPreviewAt(geo, anchorX, anchorY, float32(math.Exp(float64(-ev.DY*previewWheelRate))))
		return true
	case ui.InputZoom:
		app.zoomPreviewAt(geo, anchorX, anchorY, ev.Scale)
		return true
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		// 只在偶数次连击（双击、快速两次双击）切换：mygo 的 Clicks 是
		// 「快速连续按下次数」，第三次按下不该再触发一次切换。
		if ev.Clicks >= 2 && ev.Clicks%2 == 0 {
			// 双击在「适应窗口」与 2 倍之间切换，和常见图片查看器一致。
			if zoom := app.previewZoom(); zoom > previewZoomFit*1.01 {
				app.setPreviewZoom(geo, anchorX, anchorY, previewZoomFit)
			} else {
				app.setPreviewZoom(geo, anchorX, anchorY, previewZoomFit*2)
			}
			return true
		}
		app.mu.Lock()
		app.previewDragging = true
		app.previewDragX, app.previewDragY = ev.X, ev.Y
		app.mu.Unlock()
		return true
	case ui.InputPointerMove:
		return app.dragPreview(ev.X, ev.Y, geo)
	case ui.InputPointerUp:
		app.mu.Lock()
		was := app.previewDragging
		app.previewDragging = false
		app.mu.Unlock()
		return was
	}
	return false
}

// previewZoom 读当前缩放倍率（零值归一成适应窗口）。
func (app *ChatApp) previewZoom() float32 {
	app.mu.Lock()
	defer app.mu.Unlock()
	return previewZoomOr(app.PreviewZoom)
}

// zoomPreviewAt 以 (anchorX, anchorY) 为锚点按 factor 缩放。
func (app *ChatApp) zoomPreviewAt(geo previewGeometry, anchorX, anchorY, factor float32) {
	if factor <= 0 || factor == 1 {
		return
	}
	app.mu.Lock()
	zoom := previewZoomOr(app.PreviewZoom)
	app.mu.Unlock()
	app.setPreviewZoom(geo, anchorX, anchorY, zoom*factor)
}

// setPreviewZoom 把倍率改为 next，并让锚点处的图像内容保持不动。
// 锚点坐标是相对视口中心的位移；平移按同一比例换算后再收进可见范围。
func (app *ChatApp) setPreviewZoom(geo previewGeometry, anchorX, anchorY, next float32) {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.PreviewImage == nil {
		return
	}
	zoom := previewZoomOr(app.PreviewZoom)
	next = clampPreviewZoom(next)
	if next == zoom {
		return
	}
	ratio := next / zoom
	app.PreviewZoom = next
	contentW, contentH := geo.content(next)
	app.PreviewPanX = clampPreviewPan(anchorX+(app.PreviewPanX-anchorX)*ratio, contentW, geo.areaW)
	app.PreviewPanY = clampPreviewPan(anchorY+(app.PreviewPanY-anchorY)*ratio, contentH, geo.areaH)
}

// dragPreview 按指针移动量平移图像；未处于拖拽状态时返回 false 让事件继续传递。
func (app *ChatApp) dragPreview(x, y float32, geo previewGeometry) bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	if !app.previewDragging {
		return false
	}
	dx, dy := x-app.previewDragX, y-app.previewDragY
	app.previewDragX, app.previewDragY = x, y
	if dx == 0 && dy == 0 {
		return true
	}
	contentW, contentH := geo.content(previewZoomOr(app.PreviewZoom))
	app.PreviewPanX = clampPreviewPan(app.PreviewPanX+dx, contentW, geo.areaW)
	app.PreviewPanY = clampPreviewPan(app.PreviewPanY+dy, contentH, geo.areaH)
	return true
}

// savePreviewImage 把预览中的原图交给宿主保存（系统保存对话框 + 写盘）。
//
// 只能在 UI 线程调用：原生对话框在后台协程里弹，否则会阻塞整个事件循环；
// 结果经 Dispatcher 回到 UI 线程再提示，避免跨线程写状态。
func (app *ChatApp) savePreviewImage() {
	app.mu.Lock()
	img := app.PreviewImage
	app.mu.Unlock()
	if img == nil {
		return
	}
	save := app.OnSaveImage
	if save == nil {
		app.toast(feedback.ToastWarning, locales.ImagePreviewSaveUnsupported(), "")
		return
	}
	raw, err := base64.StdEncoding.DecodeString(dataURLPayload(img.DataURL))
	if err != nil || len(raw) == 0 {
		app.toast(feedback.ToastError, locales.ImagePreviewSaveFailed(), locales.ImagePreviewImageDataIncomplete())
		return
	}
	name := strings.TrimSpace(img.Name)
	if name == "" {
		name = "image.png"
	}
	dispatch := app.Dispatcher
	go func() {
		path, err := save(name, raw)
		if dispatch == nil {
			return
		}
		dispatch(func() {
			app.mu.Lock()
			defer app.mu.Unlock()
			switch {
			case err != nil:
				app.toast(feedback.ToastError, locales.ImagePreviewSaveFailed(), err.Error())
			case path != "":
				app.toast(feedback.ToastSuccess, locales.ImagePreviewSaved(), path)
			}
		})
	}()
}
