package buddy

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

// makeSplitPNG 造一张左红右蓝的图，用来验证裁剪确实取到了对应区域。
func makeSplitPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x < w/2 {
				img.Set(x, y, color.NRGBA{R: 220, A: 255})
			} else {
				img.Set(x, y, color.NRGBA{B: 220, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	return buf.Bytes()
}

func TestRenderAvatarDataURL_CropsRequestedRegion(t *testing.T) {
	raw := makeSplitPNG(t, 200, 100)

	// 圆心放在左半区，取到的应是红色。
	left, err := RenderAvatarDataURL(raw, &AvatarCrop{CenterX: 0.25, CenterY: 0.5, Radius: 0.4})
	if err != nil {
		t.Fatalf("render left: %v", err)
	}
	if !strings.HasPrefix(left, "data:image/png;base64,") {
		t.Fatalf("unexpected data URL prefix: %.40s", left)
	}
	img := decodeDataURLImage(t, left)
	if got := img.Bounds().Size(); got.X != AvatarOutputSide || got.Y != AvatarOutputSide {
		t.Fatalf("avatar size = %v, want %d×%d", got, AvatarOutputSide, AvatarOutputSide)
	}
	r, _, b, _ := img.At(AvatarOutputSide/2, AvatarOutputSide/2).RGBA()
	if r <= b {
		t.Fatalf("left crop should be red, got r=%d b=%d", r, b)
	}

	right, err := RenderAvatarDataURL(raw, &AvatarCrop{CenterX: 0.75, CenterY: 0.5, Radius: 0.4})
	if err != nil {
		t.Fatalf("render right: %v", err)
	}
	r, _, b, _ = decodeDataURLImage(t, right).At(AvatarOutputSide/2, AvatarOutputSide/2).RGBA()
	if b <= r {
		t.Fatalf("right crop should be blue, got r=%d b=%d", r, b)
	}
}

func TestRenderAvatarDataURL_NormalizesOutOfRangeCrop(t *testing.T) {
	raw := makeSplitPNG(t, 120, 80)
	// 越界的圆心与半径必须被收进图片内，而不是产生空图或 panic。
	url, err := RenderAvatarDataURL(raw, &AvatarCrop{CenterX: 9, CenterY: -3, Radius: 4})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	img := decodeDataURLImage(t, url)
	if got := img.Bounds().Size(); got.X != AvatarOutputSide || got.Y != AvatarOutputSide {
		t.Fatalf("avatar size = %v", got)
	}
}

func TestRenderAvatarDataURL_RejectsNonImage(t *testing.T) {
	if _, err := RenderAvatarDataURL([]byte("not an image"), nil); err == nil {
		t.Fatal("expected decode error")
	}
	if _, err := RenderAvatarDataURL(nil, nil); err == nil {
		t.Fatal("expected empty image error")
	}
}

func TestIsDataAvatar(t *testing.T) {
	if !IsDataAvatar(" data:image/png;base64,AAAA") {
		t.Fatal("data URL should be recognized")
	}
	for _, avatar := range []string{"", "agent:12:1", "🤖"} {
		if IsDataAvatar(avatar) {
			t.Fatalf("%q should not be a data avatar", avatar)
		}
	}
}

func decodeDataURLImage(t *testing.T, url string) image.Image {
	t.Helper()
	raw, err := DecodeDataAvatar(url)
	if err != nil {
		t.Fatalf("decode data URL: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	return img
}
