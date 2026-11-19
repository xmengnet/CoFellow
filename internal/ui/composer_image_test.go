package ui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"zcode-go/internal/core/types"
)

// testPNG 生成一张 8×8 的纯色 PNG，用作剪贴板图片与附件数据。
func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: 30, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

// 输入框 Ctrl+V：剪贴板里是图片时收成附件，且不插入空文本。
//
// 回归背景：粘贴图片以前只能通过「+」菜单手动点，输入框本身没有粘贴处理，
// 用户按 Ctrl+V 不会有任何反应。
func TestPasteImageAddsAttachmentWithoutInsertingText(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	raw := testPNG(t)
	app.OnPasteImage = func() ([]byte, error) { return raw, nil }

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 剪贴板只放图片：headless 的 readClipboard 返回空文本，正好模拟真实场景。
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, raw))))

	if err := tt.Click("消息输入"); err != nil {
		t.Fatalf("focus editor: %v", err)
	}
	tt.TypeKey(ui.Ctrl, ui.KeyV, "")
	tt.Frame()

	app.mu.Lock()
	count := len(app.PendingAttachments)
	text := app.Input
	app.mu.Unlock()

	if count != 1 {
		t.Fatalf("pasted image should become one attachment, got %d", count)
	}
	if text != "" {
		t.Errorf("image paste must not insert text, got %q", text)
	}
}

// 剪贴板里是纯文本时，粘贴照常插入文本，不吞事件。
func TestPasteTextStillInserts(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.OnPasteImage = func() ([]byte, error) { return nil, nil }

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	tt.SetClipboard("hello")
	if err := tt.Click("消息输入"); err != nil {
		t.Fatalf("focus editor: %v", err)
	}
	tt.TypeKey(ui.Ctrl, ui.KeyV, "")
	tt.Frame()

	app.mu.Lock()
	text := app.Input
	attachments := len(app.PendingAttachments)
	app.mu.Unlock()

	if !strings.Contains(text, "hello") {
		t.Errorf("text paste should insert the clipboard text, got %q", text)
	}
	if attachments != 0 {
		t.Errorf("text paste must not create attachments, got %d", attachments)
	}
}

// 剪贴板同时有文本和图片时按文本处理：尊重用户的文本意图。
func TestPasteTextWinsOverImage(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	raw := testPNG(t)
	app.OnPasteImage = func() ([]byte, error) { return raw, nil }

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 既放文本又放图片：粘贴应以文本为准。
	tt.SetClipboard("caption")
	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, raw))))
	// SetClipboardData 覆盖了文本，这里重新只放文本以验证「有文本就不接管」的判定。
	tt.SetClipboard("caption")

	if err := tt.Click("消息输入"); err != nil {
		t.Fatalf("focus editor: %v", err)
	}
	tt.TypeKey(ui.Ctrl, ui.KeyV, "")
	tt.Frame()

	app.mu.Lock()
	text := app.Input
	attachments := len(app.PendingAttachments)
	app.mu.Unlock()

	if !strings.Contains(text, "caption") {
		t.Errorf("text should paste when clipboard holds text, got %q", text)
	}
	if attachments != 0 {
		t.Errorf("text-first paste must not add an image attachment, got %d", attachments)
	}
}

// 点击用户消息里的图片缩略图应打开预览弹窗。
func TestUserMessageImageOpensPreview(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	raw := testPNG(t)
	att := &Attachment{
		ID:        "test-img",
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

	if err := tt.Click("预览图片 shot.png"); err != nil {
		t.Fatalf("click thumbnail: %v", err)
	}
	tt.Frame()

	app.mu.Lock()
	preview := app.PreviewImage
	app.mu.Unlock()
	if preview == nil {
		t.Fatal("clicking the thumbnail should set PreviewImage")
	}
	if preview.ID != att.ID {
		t.Errorf("preview image = %q, want %q", preview.ID, att.ID)
	}
	if !tt.HasText("shot.png") {
		t.Error("preview modal should show the file name")
	}
}

// 预览弹窗按 Esc 关闭后，PreviewImage 应被清空且不再渲染。
func TestImagePreviewClosesOnEscape(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	raw := testPNG(t)
	att := &Attachment{
		ID:        "test-img",
		Name:      "shot.png",
		MediaType: "image/png",
		Kind:      AttachmentImage,
		Size:      int64(len(raw)),
		DataURL:   "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw),
	}
	app.PreviewImage = att

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	if !tt.HasText("shot.png") {
		t.Fatal("preview modal should be open before Escape")
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	app.mu.Lock()
	preview := app.PreviewImage
	app.mu.Unlock()
	if preview != nil {
		t.Error("Escape should clear PreviewImage")
	}
}

// 非图片附件不渲染预览入口，避免出现点不开的假按钮。
func TestNonImageAttachmentHasNoPreviewEntry(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = []*ChatMessageItem{{
		ID:   1,
		Role: types.RoleUser,
		Attachments: []*Attachment{{
			ID:   "doc",
			Name: "notes.txt",
			Kind: AttachmentFile,
			Size: 12,
		}},
	}}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("预览图片 notes.txt"); ok {
		t.Error("file attachments must not expose an image preview target")
	}
}
