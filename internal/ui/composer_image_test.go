package ui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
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

// 在文件管理器里「复制」图片文件后粘贴：剪贴板给的是一段 file:// URI 文本
// （KDE 系工具把它同时写进 text/plain），应把文件收成图片附件，而不是把路径
// 原样插进正文。回归背景：用户在文件管理器里复制截图后粘贴，输入框里出现
// `file:///home/dev/Downloads/xxx.jpg` 这样的裸文本。
func TestPasteFileURIAttachesImageInsteadOfText(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	// 复制文件时剪贴板里没有位图，只有 URI 文本；这里明确返回空图。
	app.OnPasteImage = func() ([]byte, error) { return nil, nil }

	dir := t.TempDir()
	path := filepath.Join(dir, "shot with space.png")
	if err := os.WriteFile(path, testPNG(t), 0o600); err != nil {
		t.Fatalf("write image: %v", err)
	}
	uri := "file://" + strings.ReplaceAll(filepath.ToSlash(path), " ", "%20")

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	tt.SetClipboard(uri)
	if err := tt.Click("消息输入"); err != nil {
		t.Fatalf("focus editor: %v", err)
	}
	tt.TypeKey(ui.Ctrl, ui.KeyV, "")
	tt.Frame()

	app.mu.Lock()
	text := app.Input
	attachments := append([]*Attachment(nil), app.PendingAttachments...)
	app.mu.Unlock()

	if text != "" {
		t.Errorf("file URI paste must not insert the URI into the text, got %q", text)
	}
	if len(attachments) != 1 {
		t.Fatalf("file URI paste should become one attachment, got %d", len(attachments))
	}
	if attachments[0].Kind != AttachmentImage {
		t.Errorf("image file paste should attach as image, got kind %q", attachments[0].Kind)
	}
	if attachments[0].Name != "shot with space.png" {
		t.Errorf("attachment name = %q, want %q", attachments[0].Name, "shot with space.png")
	}
}

// 一次粘贴多个文件（CRLF 分隔的 URI 列表）应全部收成附件，正文保持为空。
func TestPasteFileURIListAttachesEveryFile(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.OnPasteImage = func() ([]byte, error) { return nil, nil }

	dir := t.TempDir()
	img := filepath.Join(dir, "a.png")
	txt := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(img, testPNG(t), 0o600); err != nil {
		t.Fatalf("write image: %v", err)
	}
	if err := os.WriteFile(txt, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write text: %v", err)
	}
	list := "file://" + filepath.ToSlash(img) + "\r\nfile://" + filepath.ToSlash(txt) + "\r\n"

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	tt.SetClipboard(list)
	if err := tt.Click("消息输入"); err != nil {
		t.Fatalf("focus editor: %v", err)
	}
	tt.TypeKey(ui.Ctrl, ui.KeyV, "")
	tt.Frame()

	app.mu.Lock()
	text := app.Input
	count := len(app.PendingAttachments)
	app.mu.Unlock()

	if text != "" {
		t.Errorf("file URI list paste must not insert text, got %q", text)
	}
	if count != 2 {
		t.Fatalf("file URI list paste should attach both files, got %d", count)
	}
}

// GNOME 系复制文件时 text/plain 是空的、剪贴板里也没有位图：只能靠宿主给出
// 的文件列表认出这次粘贴的是文件。
func TestPasteFileListFromHostAttachesFiles(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.OnPasteImage = func() ([]byte, error) { return nil, nil }

	dir := t.TempDir()
	path := filepath.Join(dir, "copied.png")
	if err := os.WriteFile(path, testPNG(t), 0o600); err != nil {
		t.Fatalf("write image: %v", err)
	}
	app.OnPasteFiles = func() ([]string, error) { return []string{path}, nil }

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	tt.SetClipboard("")
	if err := tt.Click("消息输入"); err != nil {
		t.Fatalf("focus editor: %v", err)
	}
	tt.TypeKey(ui.Ctrl, ui.KeyV, "")
	tt.Frame()

	app.mu.Lock()
	text := app.Input
	count := len(app.PendingAttachments)
	app.mu.Unlock()

	if text != "" {
		t.Errorf("file list paste must not insert text, got %q", text)
	}
	if count != 1 {
		t.Fatalf("file list paste should become one attachment, got %d", count)
	}
}

// URI 指向的文件不存在时不能吞掉粘贴：用户可能只是想贴一段链接。
func TestPasteFileURIMissingFilePastesText(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.OnPasteImage = func() ([]byte, error) { return nil, nil }

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	missing := "file://" + filepath.ToSlash(filepath.Join(t.TempDir(), "gone.png"))
	tt.SetClipboard(missing)
	if err := tt.Click("消息输入"); err != nil {
		t.Fatalf("focus editor: %v", err)
	}
	tt.TypeKey(ui.Ctrl, ui.KeyV, "")
	tt.Frame()

	app.mu.Lock()
	text := app.Input
	count := len(app.PendingAttachments)
	app.mu.Unlock()

	if !strings.Contains(text, "gone.png") {
		t.Errorf("missing file URI should paste as text, got %q", text)
	}
	if count != 0 {
		t.Errorf("missing file URI must not create attachments, got %d", count)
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
	if _, ok := tt.Find("图片预览区域"); !ok {
		t.Error("preview modal should be open")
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
	if _, ok := tt.Find("图片预览区域"); !ok {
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

// TestComposerImageChipHidesNameAndOpensPreview 回归两件事：
//  1. 图片附件 chip 不再显示文件名（剪贴板名或超长原始名会把 chip 拉宽）；
//  2. 待发送图片的缩略图可点击预览（此前只有发送后的消息里能点开，
//     粘贴的截图在发送前完全无法放大，属于实现缺失）。
func TestComposerImageChipHidesNameAndOpensPreview(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleAssistant, Text: "hi", Done: true}}
	raw := testPNG(t)
	app.PendingAttachments = []*Attachment{{
		ID:        "clip",
		Name:      "clipboard.png",
		MediaType: "image/png",
		Kind:      AttachmentImage,
		Size:      int64(len(raw)),
		DataURL:   "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw),
	}}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 可见文本里不能再出现完整文件名（Label 里仍保留名字供读屏使用）。
	for _, s := range tt.Texts() {
		if s == "clipboard.png" {
			t.Fatalf("image chip must not show the file name, texts=%v", tt.Texts())
		}
	}
	// 去掉文件名后，大小仍是 chip 里保留的信息。
	if want := attachmentDisplaySize(int64(len(raw))); !tt.HasText(want) {
		t.Errorf("image chip should keep the size label %q, texts=%v", want, tt.Texts())
	}

	if err := tt.Click("预览图片 clipboard.png"); err != nil {
		t.Fatalf("click composer thumbnail: %v", err)
	}
	tt.Frame()
	app.mu.Lock()
	preview := app.PreviewImage
	app.mu.Unlock()
	if preview == nil {
		t.Fatal("clicking the composer thumbnail should open the preview")
	}

	// 关掉预览，导出 chip 快照人工核对。
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if img := tt.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_attachment_chip.png")
		savePNG(t, p, img)
		t.Logf("✨ Attachment chip snapshot: %s", p)
	}
}

// TestBackToBottomFloatsWithoutShiftingComposer 回归：「回到底部」是浮层，
// 不参与布局。改造前它是一条 FillWidth 普通行，整行占掉约 38px，
// 有无按钮时输入框的位置会明显跳变。
func TestBackToBottomFloatsWithoutShiftingComposer(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = []*ChatMessageItem{{
		ID: 1, Role: types.RoleAssistant, Text: "一些历史内容", Done: true,
	}}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	before, ok := tt.Find("消息输入")
	if !ok {
		t.Fatalf("expected composer input label, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("回到底部"); ok {
		t.Fatal("back-to-bottom must stay hidden at the end of the list")
	}

	app.ShowBackToBottom = true
	tt.Frame()
	after, ok := tt.Find("消息输入")
	if !ok {
		t.Fatal("expected composer input after showing back-to-bottom")
	}
	if before.Y != after.Y || before.H != after.H {
		t.Fatalf("back-to-bottom must not take layout space: input before=%+v after=%+v", before, after)
	}
	btn, ok := tt.Find("回到底部")
	if !ok {
		t.Fatal("expected back-to-bottom to show")
	}
	if btn.Y+btn.H > before.Y {
		t.Fatalf("back-to-bottom should float above the composer: btn=%+v input=%+v", btn, before)
	}

	if img := tt.Image(); img != nil {
		p := filepath.Join(os.TempDir(), "cofellow_back_to_bottom_float.png")
		savePNG(t, p, img)
		t.Logf("✨ Back-to-bottom float snapshot: %s", p)
	}
}

// largeTestPNG 生成一张 w×h 的 PNG，用于检验解码尺寸上限。
func largeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

// 缩略图必须按 thumbnailDecodeSide 缩放解码，不能按原图全尺寸解码。
//
// 回归背景：thumbnail() 曾用 ui.DecodeBitmap，一张 4000×3000 的图解码后
// 是 48MB RGBA，而它只被用来画 132 DIP。这个浪费在界面上看不出任何异常，
// 只能靠断言尺寸来守住。
func TestAttachmentThumbnailIsScaledDown(t *testing.T) {
	raw := largeTestPNG(t, 1200, 900)
	att := &Attachment{
		ID:      "big",
		Name:    "big.png",
		Kind:    AttachmentImage,
		Size:    int64(len(raw)),
		DataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw),
	}

	bmp := att.thumbnail()
	if bmp == nil {
		t.Fatal("thumbnail should decode a valid PNG")
	}
	w, h := bmp.Size()
	if w > thumbnailDecodeSide || h > thumbnailDecodeSide {
		t.Errorf("thumbnail %dx%d exceeds decode side %d: full-size decode wastes tens of MB",
			w, h, thumbnailDecodeSide)
	}
	// 长边应正好落在上限上，确认真的做了等比缩放而不是不缩。
	if w != thumbnailDecodeSide {
		t.Errorf("thumbnail width = %d, want %d (long side clamped)", w, thumbnailDecodeSide)
	}

	// 二次调用复用同一份位图，不重复解码。
	if again := att.thumbnail(); again != bmp {
		t.Error("thumbnail should be cached across calls")
	}
}

// 预览与缩略图必须是两份不同分辨率的位图：缩略图放大会糊，预览按原图太小。
func TestAttachmentPreviewIsSeparateFromThumbnail(t *testing.T) {
	raw := largeTestPNG(t, 1200, 900)
	att := &Attachment{
		ID:      "big",
		Name:    "big.png",
		Kind:    AttachmentImage,
		Size:    int64(len(raw)),
		DataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw),
	}

	thumb := att.thumbnail()
	if thumb == nil {
		t.Fatal("thumbnail should decode")
	}

	preview := att.previewBitmap(900)
	if preview == nil {
		t.Fatal("preview should decode")
	}
	if pw, _ := preview.Size(); pw <= thumbnailDecodeSide && pw < 900 {
		t.Errorf("preview width = %d, should be larger than the thumbnail's %d",
			pw, thumbnailDecodeSide)
	}
	if preview == thumb {
		t.Error("preview must not reuse the small thumbnail bitmap")
	}

	// 关闭弹窗后释放：下次打开会重新解码。
	att.releasePreview()
	if att.preview != nil {
		t.Error("releasePreview should drop the bitmap")
	}
	if again := att.previewBitmap(900); again == nil {
		t.Error("preview should decode again after release")
	}
}

// 非图片附件不该解码出位图。
func TestAttachmentThumbnailIgnoresNonImage(t *testing.T) {
	att := &Attachment{ID: "doc", Name: "a.txt", Kind: AttachmentText, Text: "hi"}
	if got := att.thumbnail(); got != nil {
		t.Error("text attachment must not decode a bitmap")
	}
	if got := att.previewBitmap(800); got != nil {
		t.Error("text attachment must not decode a preview bitmap")
	}
}
