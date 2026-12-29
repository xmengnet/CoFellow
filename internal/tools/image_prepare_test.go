package tools

import (
	"bytes"
	"context"
	"crypto/rand"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"golang.org/x/image/bmp"
)

// encodeTestPNG 造一张指定尺寸的 PNG，带随机噪点。
//
// 用噪点而不是纯色：纯色 PNG 压缩率极高，几百万像素也只有几 KB，
// 走不到「超预算」的分支，测不出压缩阶梯。
func encodeTestPNG(t *testing.T, width, height int, noisy bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	if noisy {
		buf := make([]byte, width*height*4)
		if _, err := rand.Read(buf); err != nil {
			t.Fatalf("rand: %v", err)
		}
		img.Pix = buf
	} else {
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				img.Set(x, y, color.RGBA{R: 200, G: 40, B: 40, A: 255})
			}
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	return out.Bytes()
}

// TestPrepareImageForModel_SmallImagePassthrough 验证「尺寸与预算都够」的图零重编码。
//
// 这条是最高频路径（截图贴进会话、读一张普通 png）：必须原样发送，
// 任何重编码都会让模型看到的字节与磁盘上的文件不一致。
func TestPrepareImageForModel_SmallImagePassthrough(t *testing.T) {
	raw := encodeTestPNG(t, 64, 48, false)

	prepared, err := PrepareImageForModel(context.Background(), raw, "image/png")
	if err != nil {
		t.Fatalf("PrepareImageForModel: %v", err)
	}
	if prepared.MediaType != "image/png" {
		t.Errorf("mediaType = %q, want image/png", prepared.MediaType)
	}
	if prepared.Strategy != "original" {
		t.Errorf("strategy = %q, want original", prepared.Strategy)
	}
	if !bytes.Equal(prepared.Data, raw) {
		t.Error("小图必须原样透传，不应重编码")
	}
	if prepared.Width != 64 || prepared.Height != 48 {
		t.Errorf("dimensions = %dx%d, want 64x48", prepared.Width, prepared.Height)
	}
	if prepared.Resized || prepared.Compressed {
		t.Errorf("resized=%v compressed=%v, 都应为 false", prepared.Resized, prepared.Compressed)
	}
}

// TestPrepareImageForModel_DownscalesOversizedDimension 验证超过 2000px 的图被缩放。
func TestPrepareImageForModel_DownscalesOversizedDimension(t *testing.T) {
	raw := encodeTestPNG(t, 2600, 1300, true)

	prepared, err := PrepareImageForModel(context.Background(), raw, "image/png")
	if err != nil {
		t.Fatalf("PrepareImageForModel: %v", err)
	}
	if !prepared.Resized {
		t.Fatal("2600px 的图必须被缩放")
	}
	if longest := max(prepared.Width, prepared.Height); longest > ReadImageMaxDimension {
		t.Errorf("缩放后最长边 = %d, 上限 %d", longest, ReadImageMaxDimension)
	}
	// 等比：原图 2:1，缩放后仍应接近 2:1（允许取整误差）。
	if prepared.Width != 2*prepared.Height {
		t.Errorf("缩放未保持比例: %dx%d", prepared.Width, prepared.Height)
	}
	if !fitsImageBudget(len(prepared.Data), ReadImageBudget()) {
		t.Errorf("结果 %d 字节不在模型预算内", len(prepared.Data))
	}
	if prepared.OriginalWidth != 2600 || prepared.OriginalHeight != 1300 {
		t.Errorf("original = %dx%d, want 2600x1300", prepared.OriginalWidth, prepared.OriginalHeight)
	}
}

// TestPrepareImageForModel_CompressesOversizedBytes 验证像素不多但字节超预算时仍能压进预算。
//
// 噪点 PNG 是不可压缩的极端情况：尺寸没超 2000px，字节却远超 3.75MB raw。
// 这正是「截图尺寸合规但模型仍拒绝」的场景，压缩阶梯必须把它降下来。
func TestPrepareImageForModel_CompressesOversizedBytes(t *testing.T) {
	raw := encodeTestPNG(t, 1400, 1400, true)
	if fitsImageBudget(len(raw), ReadImageBudget()) {
		t.Skipf("这张测试图只有 %d 字节，构造不出超预算场景", len(raw))
	}

	prepared, err := PrepareImageForModel(context.Background(), raw, "image/png")
	if err != nil {
		t.Fatalf("PrepareImageForModel: %v", err)
	}
	if !fitsImageBudget(len(prepared.Data), ReadImageBudget()) {
		t.Fatalf("压缩后 %d 字节仍在预算外（原 %d）", len(prepared.Data), len(raw))
	}
	if !prepared.Compressed {
		t.Error("Compressed 应为 true")
	}
	if prepared.Strategy == "original" {
		t.Error("超预算的图不应标记为 original")
	}
}

// TestPrepareImageForModel_DetectsByMagicBytes 验证扩展名与实际格式不符时按内容走。
//
// 模型常见操作是 `curl -o shot.jpg URL` 但内容是 PNG；按扩展名声明 JPEG
// 会让发送给 provider 的 mediaType 与真实字节不一致，部分端点直接 400。
func TestPrepareImageForModel_DetectsByMagicBytes(t *testing.T) {
	raw := encodeTestPNG(t, 32, 32, false)

	prepared, err := PrepareImageForModel(context.Background(), raw, "image/jpeg")
	if err != nil {
		t.Fatalf("PrepareImageForModel: %v", err)
	}
	if prepared.MediaType != "image/png" {
		t.Errorf("mediaType = %q, 应按魔数识别为 image/png", prepared.MediaType)
	}
}

// TestPrepareImageForModel_RejectsGarbage 验证非图片字节给出明确错误。
func TestPrepareImageForModel_RejectsGarbage(t *testing.T) {
	if _, err := PrepareImageForModel(context.Background(), []byte("not an image at all"), "image/png"); err == nil {
		t.Fatal("非图片字节应报错")
	}
	if _, err := PrepareImageForModel(context.Background(), nil, "image/png"); err == nil {
		t.Fatal("空文件应报错")
	}
}

// TestPrepareImageForModel_RejectsOversizedInput 验证 20MB 输入上限。
func TestPrepareImageForModel_RejectsOversizedInput(t *testing.T) {
	raw := make([]byte, ReadImageMaxInputBytes+1)
	copy(raw, encodeTestPNG(t, 8, 8, false))
	if _, err := PrepareImageForModel(context.Background(), raw, "image/png"); err == nil {
		t.Fatal("超过 20MB 的输入应被拒绝")
	}
}

// TestFitsImageBudget_TokenCapIsBinding 验证真正起作用的通常是 token 预算。
//
// 三条预算里最小的是「base64 * 0.125 <= 25000」≈ 200KB 字符 ⇒ raw ≈ 150KB，
// 远小于 3.75MB 的 raw 上限。如果实现只看 raw 大小，发给模型的图会超 token。
func TestFitsImageBudget_TokenCapIsBinding(t *testing.T) {
	budget := ReadImageBudget()
	// raw = 200KB：base64 ≈ 273KB，token ≈ 34k > 25k，必须判为超预算。
	if fitsImageBudget(200*1024, budget) {
		t.Error("200KB 的图应超 token 预算")
	}
	// raw = 120KB：base64 ≈ 160KB，token ≈ 20k < 25k，三种预算都满足。
	if !fitsImageBudget(120*1024, budget) {
		t.Error("120KB 的图应在预算内")
	}
}

// TestReadImageMediaType 覆盖 read 的扩展名判定。
func TestReadImageMediaType(t *testing.T) {
	cases := map[string]string{
		"a.png":        "image/png",
		"a.PNG":        "image/png",
		"a.jpg":        "image/jpeg",
		"a.jpeg":       "image/jpeg",
		"a.gif":        "image/gif",
		"a.webp":       "image/webp",
		"a.txt":        "",
		"a.png.txt":    "",
		"noext":        "",
		"/tmp/x/b.png": "image/png",
	}
	for path, want := range cases {
		if got := ReadImageMediaType(path); got != want {
			t.Errorf("ReadImageMediaType(%q) = %q, want %q", path, got, want)
		}
	}
}

// TestDecodeJPEGPath 确保 JPEG 源图也能被压缩链路处理（不是只支持 PNG）。
func TestPrepareImageForModel_JPEGSource(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 300; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 90, A: 255})
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("jpeg encode: %v", err)
	}

	prepared, err := PrepareImageForModel(context.Background(), out.Bytes(), "image/jpeg")
	if err != nil {
		t.Fatalf("PrepareImageForModel: %v", err)
	}
	if prepared.MediaType != "image/jpeg" {
		t.Errorf("mediaType = %q, want image/jpeg", prepared.MediaType)
	}
}

// 附件预算不查 token：一张 300×300 的噪点图 base64 后约 480KB（≈60K token），
// 超过 Read 的 25K token 预算，但远在附件的 5MB base64 预算内。
// 附件路径必须原样透传（截图里的文字不能被压糊），Read 路径则必须压缩。
func TestPrepareImageForModelWithBudget_AttachmentSkipsTokenCap(t *testing.T) {
	raw := encodeTestPNG(t, 300, 300, true)

	attachment, err := PrepareImageForModelWithBudget(context.Background(), raw, "image/png", AttachmentImageBudget())
	if err != nil {
		t.Fatalf("attachment budget: %v", err)
	}
	if attachment.Strategy != "original" {
		t.Errorf("attachment strategy = %q, want original", attachment.Strategy)
	}
	if !bytes.Equal(attachment.Data, raw) {
		t.Error("附件预算内的小图必须原样透传")
	}

	read, err := PrepareImageForModel(context.Background(), raw, "image/png")
	if err != nil {
		t.Fatalf("read budget: %v", err)
	}
	if read.Strategy == "original" {
		t.Error("Read 预算应因 token 上限触发压缩")
	}
	if len(read.Data) >= len(raw) {
		t.Errorf("Read 压缩后应更小: %d >= %d", len(read.Data), len(raw))
	}
}

// BMP 附件必须能解码并转码成 PNG/JPEG：模型端点不接受 image/bmp。
// 原版 jimp 能读 BMP，这里靠 x/image/bmp 注册解码器保持同等能力。
func TestPrepareImageForModelWithBudget_TranscodesBMP(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 32, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 8), G: uint8(y * 10), B: 128, A: 255})
		}
	}
	var out bytes.Buffer
	if err := bmp.Encode(&out, img); err != nil {
		t.Fatalf("bmp encode: %v", err)
	}

	prepared, err := PrepareImageForModelWithBudget(context.Background(), out.Bytes(), "image/bmp", AttachmentImageBudget())
	if err != nil {
		t.Fatalf("PrepareImageForModelWithBudget: %v", err)
	}
	if prepared.MediaType != "image/png" && prepared.MediaType != "image/jpeg" {
		t.Fatalf("mediaType = %q, want png or jpeg", prepared.MediaType)
	}
}
