package ui

import (
	"bytes"
	"encoding/base64"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
)

// newPreviewApp 构造一个带单张图片附件的已打开预览弹窗。
// 返回 app、附件、原始图片字节与 Tester。
func newPreviewApp(t *testing.T, imgW, imgH int) (*ChatApp, *Attachment, []byte, *ui.Tester) {
	t.Helper()
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	raw := largeTestPNG(t, imgW, imgH)
	att := &Attachment{
		ID:        "preview-img",
		Name:      "shot.png",
		MediaType: "image/png",
		Kind:      AttachmentImage,
		Size:      int64(len(raw)),
		DataURL:   "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw),
	}
	app.Messages = []*ChatMessageItem{{
		ID:          1,
		Role:        types.RoleUser,
		Attachments: []*Attachment{att},
	}}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()
	if err := tt.Click("预览图片 " + att.Name); err != nil {
		t.Fatalf("open preview: %v", err)
	}
	tt.Frame()
	return app, att, raw, tt
}

// previewViewport 返回预览视口中心坐标。
func previewViewport(t *testing.T, tt *ui.Tester) (float32, float32) {
	t.Helper()
	r, ok := tt.Find("图片预览区域")
	if !ok {
		t.Fatal("preview viewport should be present")
	}
	return r.X + r.W/2, r.Y + r.H/2
}

func previewZoomOf(app *ChatApp) float32 {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.PreviewZoom
}

func previewPanOf(app *ChatApp) (float32, float32) {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.PreviewPanX, app.PreviewPanY
}

// 缩放：右上角「适应窗口」下拉可切到「实际大小」/「适应窗口」；滚轮缩放仍可用。
func TestPreviewZoomButtons(t *testing.T) {
	app, _, _, tt := newPreviewApp(t, 1200, 900)
	if got := previewZoomOf(app); got != previewZoomFit {
		t.Fatalf("initial zoom = %v, want %v", got, previewZoomFit)
	}

	// 打开「适应窗口」下拉，选「实际大小」：大图 fit < 1，实际大小应放大到 > 1 倍。
	if err := tt.Click("适应窗口"); err != nil {
		t.Fatalf("open fit menu: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("实际大小"); err != nil {
		t.Fatalf("actual size: %v", err)
	}
	tt.Frame()
	if got := previewZoomOf(app); got <= previewZoomFit {
		t.Fatalf("zoom after actual size = %v, want > %v", got, previewZoomFit)
	}
	// 选完「实际大小」后按钮文字应跟着变成「实际大小」。
	if !tt.HasText("实际大小") {
		t.Error("fit menu button should show 实际大小 after selecting it")
	}

	// 再选「适应窗口」回到 1 倍。
	if err := tt.Click("适应窗口"); err != nil {
		t.Fatalf("open fit menu: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("适应窗口"); err != nil {
		t.Fatalf("fit: %v", err)
	}
	tt.Frame()
	if got := previewZoomOf(app); got != previewZoomFit {
		t.Fatalf("zoom after fit = %v, want %v", got, previewZoomFit)
	}
	// 选完「适应窗口」后按钮文字应回到「适应窗口」，不再显示「实际大小」。
	if tt.HasText("实际大小") {
		t.Error("fit menu button should no longer show 实际大小 after selecting 适应窗口")
	}
}

// 滚轮以指针为锚点缩放；锚点就是视口中心时平移保持 0。
func TestPreviewWheelZoomAtPointer(t *testing.T) {
	app, _, _, tt := newPreviewApp(t, 1200, 900)
	cx, cy := previewViewport(t, tt)

	tt.Wheel(cx, cy, 0, -50)
	tt.Frame()
	if got := previewZoomOf(app); got <= previewZoomFit {
		t.Fatalf("wheel up should zoom in, got %v", got)
	}
	if panX, panY := previewPanOf(app); panX > 0.01 || panX < -0.01 || panY > 0.01 || panY < -0.01 {
		t.Fatalf("center anchor should keep pan at 0, got (%v, %v)", panX, panY)
	}

	// 离开中心滚轮：图像内容向指针处收拢，横向平移随锚点变化。
	tt.Wheel(cx+80, cy+40, 0, -50)
	tt.Frame()
	if panX, _ := previewPanOf(app); panX == 0 {
		t.Fatal("off-center wheel zoom should shift the image horizontally")
	}
}

// 放大后拖拽可以平移图像；拖到边界会被收回可见范围。
func TestPreviewDragPansZoomedImage(t *testing.T) {
	app, _, _, tt := newPreviewApp(t, 1200, 900)
	app.mu.Lock()
	app.PreviewZoom = 4
	app.mu.Unlock()
	tt.Frame()

	cx, cy := previewViewport(t, tt)
	tt.Press(cx, cy)
	tt.Move(cx+80, cy+40)
	tt.Release(cx+80, cy+40)
	tt.Frame()

	panX, panY := previewPanOf(app)
	if panX <= 0 || panY <= 0 {
		t.Fatalf("drag right/down should pan by a positive offset, got (%v, %v)", panX, panY)
	}

	// 拖拽超过可见边界后仍应被 clamp 在内容边缘。
	tt.Press(cx, cy)
	tt.Move(cx+5000, cy+5000)
	tt.Release(cx+5000, cy+5000)
	tt.Frame()
	panX, panY = previewPanOf(app)
	if panX > 5000 || panY > 5000 {
		t.Fatalf("pan must be clamped, got (%v, %v)", panX, panY)
	}
}

// 双击在适应窗口与 2 倍之间切换。
func TestPreviewDoubleClickTogglesZoom(t *testing.T) {
	app, _, _, tt := newPreviewApp(t, 8, 8)
	cx, cy := previewViewport(t, tt)

	tt.ClickAt(cx, cy)
	tt.ClickAt(cx, cy)
	tt.Frame()
	if got := previewZoomOf(app); got != previewZoomFit*2 {
		t.Fatalf("double click should zoom to 2x, got %v", got)
	}

	tt.ClickAt(cx, cy)
	tt.ClickAt(cx, cy)
	tt.Frame()
	if got := previewZoomOf(app); got != previewZoomFit {
		t.Fatalf("double click again should fit, got %v", got)
	}
}

// 保存按钮把原图字节交给宿主，经 Dispatcher 回到 UI 线程后提示已保存。
func TestPreviewSaveImage(t *testing.T) {
	app, _, raw, _ := newPreviewApp(t, 8, 8)

	disp := &testUIDispatcher{}
	app.Dispatcher = disp.Post
	// 附件工具栏按钮在下一帧才使用 Dispatcher，重挂 Tester 的 View 让它生效。
	tt2 := ui.NewTesterWith(disp.View(app.View), 1180, 800, ui.TesterOptions{Dark: true})
	tt2.Frame()

	saved := make(chan []byte, 1)
	app.OnSaveImage = func(name string, data []byte) (string, error) {
		if name != "shot.png" {
			t.Errorf("save name = %q, want shot.png", name)
		}
		saved <- append([]byte(nil), data...)
		return "/tmp/shot.png", nil
	}

	if err := tt2.Click("保存"); err != nil {
		t.Fatalf("save: %v", err)
	}
	select {
	case got := <-saved:
		if !bytes.Equal(got, raw) {
			t.Fatalf("saved bytes differ: got %d bytes, want %d", len(got), len(raw))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("host save hook was not called")
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		tt2.Frame()
		if tt2.HasText("图片已保存") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("save result toast should mention 图片已保存")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// 没有宿主注入时保存给出明确提示，而不是静默失败。
func TestPreviewSaveWithoutHostWarns(t *testing.T) {
	_, _, _, tt := newPreviewApp(t, 8, 8)
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("save: %v", err)
	}
	tt.Frame()
	if !tt.HasText("当前环境不支持保存图片") {
		t.Fatal("missing host should warn that saving is unsupported")
	}
}

// 右键菜单提供「复制图片 / 另存为…」，选「复制图片」把 PNG 交给宿主剪贴板。
func TestPreviewContextMenuCopyImage(t *testing.T) {
	app, _, raw, tt := newPreviewApp(t, 8, 8)
	cx, cy := previewViewport(t, tt)

	tt.RightClickAt(cx, cy)
	tt.Frame()
	menu := tt.Menu()
	if len(menu) != 2 || menu[0] != "复制图片" || menu[1] != "另存为…" {
		t.Fatalf("context menu = %v, want [复制图片 另存为…]", menu)
	}

	copied := make(chan []byte, 1)
	app.OnCopyImage = func(data []byte) error {
		copied <- append([]byte(nil), data...)
		return nil
	}
	if err := tt.ChooseMenuItem("复制图片"); err != nil {
		t.Fatalf("choose copy: %v", err)
	}
	select {
	case got := <-copied:
		if !bytes.Equal(got, raw) {
			t.Fatalf("copied bytes differ: got %d bytes, want %d", len(got), len(raw))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("host copy hook was not called")
	}
}

// 点击图片外的空白区域关闭预览。
func TestPreviewClickOutsideCloses(t *testing.T) {
	app, _, _, tt := newPreviewApp(t, 8, 8)
	// 8×8 小图居中，左上角远离图片与右上角控件。
	tt.ClickAt(10, 10)
	tt.Frame()
	app.mu.Lock()
	img := app.PreviewImage
	app.mu.Unlock()
	if img != nil {
		t.Fatal("clicking outside the image should close the preview")
	}
}

// 关闭预览时必须复位缩放/平移，下一张图从适应窗口开始。
func TestPreviewCloseResetsZoom(t *testing.T) {
	app, _, _, tt := newPreviewApp(t, 1200, 900)
	cx, cy := previewViewport(t, tt)
	tt.Wheel(cx, cy, 0, -50)
	tt.Frame()
	if got := previewZoomOf(app); got <= previewZoomFit {
		t.Fatalf("wheel should zoom in, got %v", got)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	app.mu.Lock()
	img := app.PreviewImage
	zoom := app.PreviewZoom
	app.mu.Unlock()
	if img != nil {
		t.Fatal("Escape should close the preview")
	}
	if zoom != previewZoomFit {
		t.Fatalf("closing should reset zoom, got %v", zoom)
	}
}

func TestClampPreviewPan(t *testing.T) {
	cases := []struct {
		name               string
		pan, content, area float32
		want               float32
	}{
		{"smaller than viewport stays centered", 30, 400, 800, 0},
		{"equal to viewport stays centered", 30, 800, 800, 0},
		{"inside limit is kept", 100, 1000, 800, 100},
		{"past positive limit", 500, 1000, 800, 100},
		{"past negative limit", -500, 1000, 800, -100},
	}
	for _, tc := range cases {
		if got := clampPreviewPan(tc.pan, tc.content, tc.area); got != tc.want {
			t.Errorf("%s: clampPreviewPan(%v, %v, %v) = %v, want %v",
				tc.name, tc.pan, tc.content, tc.area, got, tc.want)
		}
	}
}

func TestPreviewFitScaleDoesNotUpscale(t *testing.T) {
	if got := previewFitScale(100, 100, 500, 500); got != 1 {
		t.Errorf("small image should not upscale, got %v", got)
	}
	if got := previewFitScale(1000, 500, 500, 500); got != 0.5 {
		t.Errorf("wide image should fit width, got %v", got)
	}
	if got := previewFitScale(0, 100, 500, 500); got != 1 {
		t.Errorf("unknown size should fall back to 1, got %v", got)
	}
}

// 预览解码：缓存够用或只差四分之一以内时复用同一张位图，避免滚轮每格重解；
// 需求明显变大时才重解。
func TestPreviewBitmapForViewReusesCache(t *testing.T) {
	raw := largeTestPNG(t, 1200, 900)
	att := &Attachment{
		ID:        "preview-cache",
		Name:      "shot.png",
		MediaType: "image/png",
		Kind:      AttachmentImage,
		Size:      int64(len(raw)),
		DataURL:   "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw),
	}

	first := att.previewBitmapForView(944, 1)
	if first == nil {
		t.Fatal("first preview decode should succeed")
	}
	if again := att.previewBitmapForView(944, 1.1); again != first {
		t.Error("a slightly larger zoom should reuse the cached bitmap")
	}
	if bigger := att.previewBitmapForView(944, 1.5); bigger == first {
		t.Error("a much larger zoom should decode a sharper bitmap")
	}
}

// 缩放锚点的语义：锚点下的图像内容在缩放前后不动。
func TestSetPreviewZoomKeepsAnchorContent(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.PreviewImage = &Attachment{Kind: AttachmentImage}
	geo := previewGeometry{areaW: 500, areaH: 400, fit: 1, bmpW: 10000, bmpH: 8000}

	app.mu.Lock()
	app.PreviewZoom = 1
	app.PreviewPanX, app.PreviewPanY = 100, 100
	app.mu.Unlock()

	anchorX, anchorY := float32(50), float32(-20)
	beforeX := (anchorX - 100) / 1
	beforeY := (anchorY - 100) / 1

	app.setPreviewZoom(geo, anchorX, anchorY, 2)

	panX, panY := previewPanOf(app)
	if got := (anchorX - panX) / 2; got != beforeX {
		t.Errorf("content x under anchor moved: %v, want %v", got, beforeX)
	}
	if got := (anchorY - panY) / 2; got != beforeY {
		t.Errorf("content y under anchor moved: %v, want %v", got, beforeY)
	}
}

// 缩放倍率的上下限。
func TestPreviewZoomClamped(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.PreviewImage = &Attachment{Kind: AttachmentImage}
	geo := previewGeometry{areaW: 500, areaH: 400, fit: 1, bmpW: 1000, bmpH: 800}

	app.setPreviewZoom(geo, 0, 0, 100)
	if got := previewZoomOf(app); got != previewZoomMax {
		t.Errorf("zoom max = %v, want %v", got, previewZoomMax)
	}
	app.setPreviewZoom(geo, 0, 0, 0.001)
	if got := previewZoomOf(app); got != previewZoomMin {
		t.Errorf("zoom min = %v, want %v", got, previewZoomMin)
	}
}
