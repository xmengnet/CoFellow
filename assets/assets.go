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

// appIconDecodeSide 是顶栏图标的解码边长。
//
// 顶栏只画 22 DIP：即使 4x 缩放再叠加 150% 界面缩放也只有 132px。
// 原图 1024×1024 直接解码会常驻 4MB RGBA + 1.2MB mip，而实际显示
// 区域只有 22×22；按 128 解码后不足 100KB。
const appIconDecodeSide = 128

// AppIconBitmap 返回按顶栏显示尺寸解码的应用图标（单例缓存）。
func AppIconBitmap() *ui.Bitmap {
	appIconOnce.Do(func() {
		bm, err := ui.DecodeBitmapScaled(AppIconPNG, appIconDecodeSide)
		if err == nil {
			appIconBitmap = bm
		}
	})
	return appIconBitmap
}
