package assets

import (
	_ "embed"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed icon/cofellow-icon.png
var AppIconPNG []byte

//go:embed icon/cofellow-icon.svg
var AppIconSVG []byte

var (
	appIconOnce   sync.Once
	appIconBitmap *ui.Bitmap
)

// AppIconBitmap 返回已解码的高清应用图标 Bitmap（单例缓存）
func AppIconBitmap() *ui.Bitmap {
	appIconOnce.Do(func() {
		bm, err := ui.DecodeBitmap(AppIconPNG)
		if err == nil {
			appIconBitmap = bm
		}
	})
	return appIconBitmap
}
