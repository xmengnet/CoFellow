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

// MathFontTTF 是内嵌的数学字体（Noto Sans Math, SIL OFL 1.1）。
//
// 为什么必须内嵌：untie 不做系统字体发现，宿主必须提供字体字节；
// 各平台自带的数学字体不同，不内嵌就无法保证会话正文里的公式观感一致。
// 许可全文见 LICENSES/NotoSansMath-OFL-1.1.txt。
//
//go:embed fonts/NotoSansMath-Regular.ttf
var MathFontTTF []byte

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
