package assets

import "testing"

// TestAppIconBitmap_SizedForTopBar 防止图标又被整张 1024×1024 解码。
//
// 顶栏只画 22 DIP；1024² RGBA 是 4MB，加 mip 约 5.2MB 常驻，pprof 实测
// 是启动后最大的单笔常驻分配之一。按 128 解码后不足 100KB。
func TestAppIconBitmap_SizedForTopBar(t *testing.T) {
	bm := AppIconBitmap()
	if bm == nil {
		t.Fatal("AppIconBitmap returned nil")
	}
	w, h := bm.Size()
	if w <= 0 || h <= 0 {
		t.Fatalf("bitmap size = %dx%d", w, h)
	}
	if w > appIconDecodeSide || h > appIconDecodeSide {
		t.Fatalf("bitmap = %dx%d, want both sides <= %d", w, h, appIconDecodeSide)
	}
	if w != h {
		t.Fatalf("bitmap = %dx%d, want square source preserved", w, h)
	}
}
