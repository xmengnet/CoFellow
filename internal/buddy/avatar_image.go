package buddy

// avatar_image.go：自定义头像的裁剪与编码。
//
// 预设头像（agent:<shape>:<color>）由两端按 token 画矢量；用户上传的图片
// 则统一折成 256×256 的 PNG data URL 存进 Profile.Avatar。为什么用 data URL
// 而不是「文件 + URL」：
//   - Profile 是三端唯一的真源，data URL 随 JSON 天然同步到手机与 Web，
//     不需要额外接口、鉴权或缓存路径；
//   - 头像已经在客户端裁成小图，256×256 PNG 通常只有几十 KB，写进
//     SQLite 一行的代价远小于多一条「如何把图片取回来」的链路。
//
// 裁剪用归一化坐标描述，手机端与桌面端可以各自按自己的布局换算：
//   - CenterX/CenterY：圆心在图片中的相对位置（0..1）；
//   - Radius：半径相对图片短边的比例（0..0.5）。
// 这样客户端不需要知道原图分辨率，桌面也能在服务端重新裁剪。

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"math"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // 注册 WebP 解码（剪贴板/下载图片常见）
)

// AvatarOutputSide 是最终头像的边长（像素）。
//
// 桌面侧栏 40 DIP、手机 48 DIP，乘 2 留 HiDPI 余量；256 已经足够清晰，
// 再大只会让 Profile 行与网络同步变重。
const AvatarOutputSide = 256

// maxAvatarSourceBytes 限制原始上传图的解码体量，防止一张特大的图片
// 在服务端解码时吃光内存。
const maxAvatarSourceBytes = 20 << 20

// AvatarCrop 是归一化的方形裁剪框。
type AvatarCrop struct {
	CenterX float64 `json:"centerX"`
	CenterY float64 `json:"centerY"`
	Radius  float64 `json:"radius"`
}

// DefaultAvatarCrop 取短边正中的最大正方形。
func DefaultAvatarCrop() AvatarCrop {
	return AvatarCrop{CenterX: 0.5, CenterY: 0.5, Radius: 0.5}
}

// normalize 把缺省或越界的裁剪框收进合法范围。
func (c AvatarCrop) normalize() AvatarCrop {
	if math.IsNaN(c.CenterX) || math.IsInf(c.CenterX, 0) {
		c.CenterX = 0.5
	}
	if math.IsNaN(c.CenterY) || math.IsInf(c.CenterY, 0) {
		c.CenterY = 0.5
	}
	if math.IsNaN(c.Radius) || math.IsInf(c.Radius, 0) || c.Radius <= 0 {
		c.Radius = 0.5
	}
	c.Radius = min(c.Radius, 0.5)
	c.CenterX = min(max(c.CenterX, 0), 1)
	c.CenterY = min(max(c.CenterY, 0), 1)
	return c
}

// IsDataAvatar 报告头像字段是否是内联图片。
func IsDataAvatar(avatar string) bool {
	return strings.HasPrefix(strings.TrimSpace(avatar), "data:image/")
}

// DecodeDataAvatar 解出内联头像的原始字节。
func DecodeDataAvatar(avatar string) ([]byte, error) {
	raw := strings.TrimSpace(avatar)
	comma := strings.IndexByte(raw, ',')
	if !strings.HasPrefix(raw, "data:image/") || comma < 0 {
		return nil, fmt.Errorf("buddy: not an image data URL")
	}
	payload := raw[comma+1:]
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, fmt.Errorf("buddy: decode avatar data: %w", err)
	}
	return data, nil
}

// RenderAvatarDataURL 把原图按裁剪框裁成 256×256 PNG data URL。
//
// crop 为 nil 时取短边居中；越界值会被收进图片范围。源图过大时直接拒绝，
// 而不是在解码后才发现内存被吃掉。
func RenderAvatarDataURL(raw []byte, crop *AvatarCrop) (string, error) {
	if len(raw) == 0 {
		return "", fmt.Errorf("buddy: empty avatar image")
	}
	if len(raw) > maxAvatarSourceBytes {
		return "", fmt.Errorf("buddy: avatar image is too large")
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", fmt.Errorf("buddy: decode avatar image: %w", err)
	}
	c := DefaultAvatarCrop()
	if crop != nil {
		c = crop.normalize()
	}

	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return "", fmt.Errorf("buddy: avatar image has no pixels")
	}
	short := min(w, h)
	half := c.Radius * float64(short)
	if half < 1 {
		half = 1
	}
	cx := c.CenterX * float64(w)
	cy := c.CenterY * float64(h)
	// 圆心收进 [half, w-half]，保证裁剪框不越出图片。
	cx = math.Min(math.Max(cx, half), float64(w)-half)
	cy = math.Min(math.Max(cy, half), float64(h)-half)

	rect := image.Rect(
		int(math.Round(cx-half)),
		int(math.Round(cy-half)),
		int(math.Round(cx+half)),
		int(math.Round(cy+half)),
	).Add(b.Min)
	dst := image.NewNRGBA(image.Rect(0, 0, AvatarOutputSide, AvatarOutputSide))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, rect, draw.Src, nil)

	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return "", fmt.Errorf("buddy: encode avatar: %w", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}
