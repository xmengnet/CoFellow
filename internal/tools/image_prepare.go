package tools

// 本文件对齐原版 ZCode 的图片处理链路：
//   - 契约常量：apps/zcode-cli/packages/contracts/src/tools/read.ts
//   - 预算判定：adapters/src/image/image-budget.ts
//   - 压缩阶梯：adapters/src/image/jimp-compression.ts
//
// 原版用 jimp（Node）做解码、缩放与重编码；这里用标准库 image + golang.org/x/image/draw
// 实现同一套策略，保持无 CGO。
//
// 光有「读文件 + 发图片」是不够的：模型端点对单张图片有三条独立预算（请求体大小、
// 内存峰值、上下文 token）。原版把三条都查，最终生效的通常是最小的 token 预算
// （≈150KB raw）。任何超预算的图片都必须先压到预算内，否则整条请求会被上游拒绝。

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"net/http"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/bmp" // 注册 BMP 解码：附件允许 .bmp，需转码成 PNG/JPEG
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // 注册 WebP 解码（read 支持 webp 输入）
)

// 图片预算常量，逐字对齐原版 READ_IMAGE_*。
const (
	// ReadImageMaxBase64Bytes 限制图片编码后的 base64 长度（决定请求体大小）。
	ReadImageMaxBase64Bytes = 5 * 1024 * 1024
	// ReadImageTargetBytes 是解码后的字节上限（决定模型侧内存峰值）。
	ReadImageTargetBytes = ReadImageMaxBase64Bytes * 3 / 4
	// ReadImageMaxDimension 是缩放后最长边的像素上限。
	ReadImageMaxDimension = 2000
	// ReadImageMaxInputBytes 是 read 愿意接受的原始文件上限。
	ReadImageMaxInputBytes = 20 * 1024 * 1024
	// ReadImageMaxTokens 是图片换算成 token 后的上下文预算。
	ReadImageMaxTokens = 25_000
	// ReadImageTokenToBase64Ratio 是「每 8 个 base64 字符算 1 token」的换算系数。
	ReadImageTokenToBase64Ratio = 0.125
)

// maxImagePixels 是解码前的像素上限。
//
// 20MB 的输入上限挡不住「4KB 的 PNG 解出 3000 亿像素」这类解压炸弹：
// 解码后每像素 4 字节，先按尺寸拒绝比事后 OOM 便宜得多。
const maxImagePixels = 60_000_000

// 压缩阶梯参数，对齐原版的 JPEG_QUALITY_STEPS / PROGRESSIVE_SCALE_FACTORS /
// AGGRESSIVE_JPEG_MAX_EDGES。
var (
	jpegQualitySteps       = []int{80, 60, 40, 20}
	progressiveScaleSteps  = []float64{0.75, 0.5, 0.25}
	aggressiveJPEGMaxEdges = []int{1000, 800, 600, 400, 300, 200}
)

// PreparedImage 是一张「可以直接发给模型」的图片及其变换元数据。
type PreparedImage struct {
	// Data 是最终要发送的图片字节。
	Data      []byte
	MediaType string
	// Strategy 说明走了哪一级压缩，对齐原版的 ImageCompressionStrategy。
	Strategy        string
	OriginalWidth   int
	OriginalHeight  int
	Width           int
	Height          int
	OriginalSize    int
	TransformedSize int
	Resized         bool
	Compressed      bool
}

// ImageBudget 是单张图片的模型预算。
//
// 三条预算分别对应三种失败模式：请求体过大（base64）、模型侧内存峰值（raw）、
// 上下文 token 超限（tokens）。MaxTokens 为 0 表示不查 token 预算——附件路径
// 就是这样（原版 prepareImageDataUrl 只传 base64/raw/尺寸，不传 maxTokens）。
type ImageBudget struct {
	MaxBase64Bytes     int
	MaxRawBytes        int
	MaxDimension       int
	MaxTokens          int
	TokenToBase64Ratio float64
}

// ReadImageBudget 是 Read 工具的预算：三条全查，token 通常是最紧的一条。
func ReadImageBudget() ImageBudget {
	return ImageBudget{
		MaxBase64Bytes:     ReadImageMaxBase64Bytes,
		MaxRawBytes:        ReadImageTargetBytes,
		MaxDimension:       ReadImageMaxDimension,
		MaxTokens:          ReadImageMaxTokens,
		TokenToBase64Ratio: ReadImageTokenToBase64Ratio,
	}
}

// AttachmentImageBudget 是用户附件与工具产物图片的预算。
//
// 对齐原版 prepareImageDataUrl：只限制尺寸与字节数，不查 token。附件是用户
// 主动提供的输入，按 token 预算压到 200KB 会让截图里的文字不可读；原版同样
// 允许附件到 5MB base64，靠请求级媒体预算（40MiB）兜住总量。
func AttachmentImageBudget() ImageBudget {
	return ImageBudget{
		MaxBase64Bytes: ReadImageMaxBase64Bytes,
		MaxRawBytes:    ReadImageTargetBytes,
		MaxDimension:   ReadImageMaxDimension,
	}
}

// fitsImageBudget 判断图片字节数是否同时满足三条预算；对齐原版 fitsImageBudget。
func fitsImageBudget(rawBytes int, b ImageBudget) bool {
	base64Bytes := (rawBytes + 2) / 3 * 4
	if rawBytes > b.MaxRawBytes {
		return false
	}
	if base64Bytes > b.MaxBase64Bytes {
		return false
	}
	if b.MaxTokens > 0 && int(math.Ceil(float64(base64Bytes)*b.TokenToBase64Ratio)) > b.MaxTokens {
		return false
	}
	return true
}

// ReadImageMediaType 按扩展名推断 read 是否应按图片处理；不是图片返回空。
//
// 只认原版 inferImageMimeFromPath 的四种：png / jpeg / gif / webp。
// 多认格式等于承诺解码能力，而 Go 标准库（含 x/image 之外的格式）并没有那么多。
func ReadImageMediaType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	}
	return ""
}

// NormalizeImageMediaType 收敛 MIME 别名；不认识时返回空（由调用方决定兜底）。
func NormalizeImageMediaType(mediaType string) string {
	value := strings.ToLower(strings.TrimSpace(mediaType))
	if semi := strings.IndexByte(value, ';'); semi >= 0 {
		value = strings.TrimSpace(value[:semi])
	}
	switch value {
	case "image/jpg", "image/pjpeg":
		return "image/jpeg"
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp":
		return value
	}
	return ""
}

// detectImageMediaType 按魔数判断真实格式。
//
// 必须比扩展名可靠：模型经常把 PNG 存成 .jpg，或者从网页下载的后缀是错的。
// Go 的 http.DetectContentType 不识别 WebP（RIFF 容器），这里单独判容器头。
func DetectImageMediaType(raw []byte) string {
	if len(raw) >= 12 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WEBP" {
		return "image/webp"
	}
	switch detected := http.DetectContentType(raw); detected {
	case "image/png", "image/jpeg", "image/gif", "image/bmp":
		return detected
	}
	return ""
}

// PrepareImageForModel 把一张图片压到模型预算内。
//
// 阶梯顺序逐级放宽，对齐原版 findFirstFittingCandidate：
//  1. 原图在尺寸与预算内 → 原样发送（绝大多数截图走这条，零重编码）；
//  2. 原尺寸保格式优化（PNG 重压缩 / JPEG 质量阶梯 / GIF 首帧）；
//  3. 缩到最长边 2000，非 PNG 先试保格式；
//  4. JPEG 质量阶梯 80/60/40/20；
//  5. 递进缩放 0.75/0.5/0.25，每档重复保格式 + JPEG；
//  6. 激进兜底：最长边 1000→200、质量 20；
//  7. 仍不达标 → 报错（宁可让模型知道图放不下，也不发一张会被上游拒的图）。
func PrepareImageForModel(ctx context.Context, raw []byte, declaredMediaType string) (PreparedImage, error) {
	return PrepareImageForModelWithBudget(ctx, raw, declaredMediaType, ReadImageBudget())
}

// PrepareImageForModelWithBudget 用指定预算执行同一套压缩阶梯。
//
// 附件路径（用户上传、@ 提及、工具产物回灌）用 AttachmentImageBudget：
// 只限尺寸与字节数，不查 token。Read 工具用 ReadImageBudget，三条全查。
func PrepareImageForModelWithBudget(ctx context.Context, raw []byte, declaredMediaType string, budget ImageBudget) (PreparedImage, error) {
	if err := ctx.Err(); err != nil {
		return PreparedImage{}, err
	}
	if len(raw) == 0 {
		return PreparedImage{}, fmt.Errorf("image file is empty (0 bytes)")
	}
	if len(raw) > ReadImageMaxInputBytes {
		return PreparedImage{}, fmt.Errorf("image is %s, over the %d MB read limit", formatByteSize(len(raw)), ReadImageMaxInputBytes>>20)
	}
	if budget.MaxDimension <= 0 {
		budget.MaxDimension = ReadImageMaxDimension
	}
	// 零值预算会让 fitsImageBudget 恒 false，最后报「压不进预算」这种误导性错误。
	// 导出类型后迟早有人手搓，这里直接给出可定位的失败原因。
	if budget.MaxBase64Bytes <= 0 || budget.MaxRawBytes <= 0 {
		return PreparedImage{}, fmt.Errorf("invalid image budget: maxBase64Bytes and maxRawBytes must be positive")
	}

	detected := DetectImageMediaType(raw)
	sourceMediaType := detected
	if sourceMediaType == "" {
		sourceMediaType = NormalizeImageMediaType(declaredMediaType)
	}
	if sourceMediaType == "" {
		return PreparedImage{}, fmt.Errorf("unsupported image format")
	}

	// 先只解析头部拿尺寸：分辨率过大的图在解码前就拒绝。
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		// WebP 在 x/image/webp 注册后 DecodeConfig 可用；到这里仍失败说明数据损坏。
		return PreparedImage{}, fmt.Errorf("unable to decode image data")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return PreparedImage{}, fmt.Errorf("unable to decode image data")
	}
	if cfg.Width*cfg.Height > maxImagePixels {
		return PreparedImage{}, fmt.Errorf("image is %dx%d, over the %d megapixel decode limit", cfg.Width, cfg.Height, maxImagePixels/1_000_000)
	}

	// WebP 不转码（与 jimp 适配器一致）：x/image/webp 只有解码器，
	// 没有编码器。超预算时只能拒绝，不能假装压缩过。
	if sourceMediaType == "image/webp" {
		if !fitsImageBudget(len(raw), budget) {
			return PreparedImage{}, fmt.Errorf("WebP image is %s and exceeds the model image budget; convert it to PNG or JPEG first", formatByteSize(len(raw)))
		}
		return newPreparedImage(raw, "image/webp", "image/webp", "original", raw, cfg.Width, cfg.Height, cfg.Width, cfg.Height), nil
	}

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return PreparedImage{}, fmt.Errorf("unable to decode image data")
	}
	originalWidth := img.Bounds().Dx()
	originalHeight := img.Bounds().Dy()

	// 只有模型端点接受的四种格式才能原样透传。BMP 等能解码但上游不认的格式
	// 必须重编码：原版把 BMP 标成 image/png 直接发出去，会被 provider 拒收。
	if modelAcceptsImageMediaType(sourceMediaType) &&
		originalWidth <= budget.MaxDimension && originalHeight <= budget.MaxDimension &&
		fitsImageBudget(len(raw), budget) {
		return newPreparedImage(raw, sourceMediaType, sourceMediaType, "original", raw, originalWidth, originalHeight, originalWidth, originalHeight), nil
	}

	candidate, ok := findFittingCandidate(ctx, img, sourceMediaType, budget)
	if !ok {
		return PreparedImage{}, fmt.Errorf("unable to compress image (%s) within the model image budget", formatByteSize(len(raw)))
	}
	return newPreparedImage(candidate.data, candidate.mediaType, sourceMediaType, candidate.strategy, raw,
		originalWidth, originalHeight, candidate.width, candidate.height), nil
}

// preparedCandidate 是阶梯中某一级重编码的产物。
type preparedCandidate struct {
	data      []byte
	mediaType string
	strategy  string
	width     int
	height    int
}

// newPreparedImage 汇总一次最终结果。
//
// sourceMediaType 只用于 Compressed 判定：格式变了（PNG→JPEG）也算压缩过，
// 因为对模型来说确实少了很多 token。
func newPreparedImage(data []byte, mediaType, sourceMediaType, strategy string, raw []byte, ow, oh, w, h int) PreparedImage {
	return PreparedImage{
		Data:            data,
		MediaType:       mediaType,
		Strategy:        strategy,
		OriginalWidth:   ow,
		OriginalHeight:  oh,
		Width:           w,
		Height:          h,
		OriginalSize:    len(raw),
		TransformedSize: len(data),
		Resized:         w != ow || h != oh,
		Compressed:      len(data) < len(raw) || mediaType != sourceMediaType,
	}
}

func findFittingCandidate(ctx context.Context, img image.Image, sourceMediaType string, budget ImageBudget) (preparedCandidate, bool) {
	maxDim := budget.MaxDimension
	withinDimensions := longestEdge(img) <= maxDim
	// PNG 原尺寸优化失败后不再每档重试 PNG：大尺寸 JPEG 尚可满足预算时，
	// 先命中低分辨率 PNG 会让模型看到更模糊的图（对齐原版注释）。
	preserveSourceFormat := sourceMediaType != "image/png"

	if withinDimensions {
		if c, ok := formatPreservingCandidate(img, sourceMediaType, budget); ok {
			return c, true
		}
	}

	if ctx.Err() != nil {
		return preparedCandidate{}, false
	}
	bounded := resizeToMaxEdge(img, maxDim)
	if preserveSourceFormat && !sameDimensions(img, bounded) {
		if c, ok := fitCandidate(func() (preparedCandidate, error) {
			return encodeJPEGCandidate(bounded, jpegQualitySteps[0], "resized")
		}, budget); ok {
			return c, true
		}
	}
	if !withinDimensions && preserveSourceFormat {
		if c, ok := formatPreservingCandidate(bounded, sourceMediaType, budget); ok {
			return c, true
		}
	}
	if c, ok := jpegQualityCandidate(bounded, budget); ok {
		return c, true
	}

	for _, scale := range progressiveScaleSteps {
		if ctx.Err() != nil {
			return preparedCandidate{}, false
		}
		edge := max(1, int(math.Round(float64(longestEdge(bounded))*scale)))
		scaled := resizeToMaxEdge(bounded, edge)
		if preserveSourceFormat {
			if c, ok := formatPreservingCandidate(scaled, sourceMediaType, budget); ok {
				return c, true
			}
		}
		if c, ok := jpegQualityCandidate(scaled, budget); ok {
			return c, true
		}
	}

	for _, edge := range aggressiveJPEGMaxEdges {
		if ctx.Err() != nil {
			return preparedCandidate{}, false
		}
		scaled := resizeToMaxEdge(img, min(edge, maxDim))
		if c, ok := fitCandidate(func() (preparedCandidate, error) {
			return encodeJPEGCandidate(scaled, 20, "jpeg-fallback")
		}, budget); ok {
			return c, true
		}
	}
	return preparedCandidate{}, false
}

func formatPreservingCandidate(img image.Image, mediaType string, budget ImageBudget) (preparedCandidate, bool) {
	switch mediaType {
	case "image/png":
		return fitCandidate(func() (preparedCandidate, error) {
			return encodePNGCandidate(img, "png-optimized")
		}, budget)
	case "image/jpeg":
		return jpegQualityCandidate(img, budget)
	case "image/gif":
		return fitCandidate(func() (preparedCandidate, error) {
			return encodeGIFFrameCandidate(img, "preserve-format")
		}, budget)
	}
	return preparedCandidate{}, false
}

func jpegQualityCandidate(img image.Image, budget ImageBudget) (preparedCandidate, bool) {
	for _, quality := range jpegQualitySteps {
		if c, ok := fitCandidate(func() (preparedCandidate, error) {
			return encodeJPEGCandidate(img, quality, "jpeg-quality")
		}, budget); ok {
			return c, true
		}
	}
	return preparedCandidate{}, false
}

// fitCandidate 惰性编码再判预算：编码是阶梯里最贵的一步，
// 只有当前档位的结果需要保留时才编码——不做「先全部编好再挑」。
func fitCandidate(encode func() (preparedCandidate, error), budget ImageBudget) (preparedCandidate, bool) {
	c, err := encode()
	if err != nil || len(c.data) == 0 || !fitsImageBudget(len(c.data), budget) {
		return preparedCandidate{}, false
	}
	return c, true
}

func encodePNGCandidate(img image.Image, strategy string) (preparedCandidate, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return preparedCandidate{}, err
	}
	return newCandidate(buf.Bytes(), "image/png", strategy, img), nil
}

func encodeJPEGCandidate(img image.Image, quality int, strategy string) (preparedCandidate, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, flattenForJPEG(img), &jpeg.Options{Quality: quality}); err != nil {
		return preparedCandidate{}, err
	}
	return newCandidate(buf.Bytes(), "image/jpeg", strategy, img), nil
}

func encodeGIFFrameCandidate(img image.Image, strategy string) (preparedCandidate, error) {
	var buf bytes.Buffer
	// gif.Encode 只写第一帧：原版 jimp 读 GIF 同样只拿首帧，动图降级是既有行为。
	if err := gif.Encode(&buf, img, nil); err != nil {
		return preparedCandidate{}, err
	}
	return newCandidate(buf.Bytes(), "image/gif", strategy, img), nil
}

func newCandidate(data []byte, mediaType, strategy string, img image.Image) preparedCandidate {
	bounds := img.Bounds()
	return preparedCandidate{
		data:      data,
		mediaType: mediaType,
		strategy:  strategy,
		width:     bounds.Dx(),
		height:    bounds.Dy(),
	}
}

// flattenForJPEG 把带透明通道的图合成到白底。
// JPEG 没有 alpha，直接编码会让透明区域变成黑色，截图类图片观感直接崩掉。
func flattenForJPEG(img image.Image) image.Image {
	if opaque, ok := img.(interface{ Opaque() bool }); ok && opaque.Opaque() {
		return img
	}
	bounds := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), img, bounds.Min, draw.Over)
	return dst
}

// resizeToMaxEdge 按最长边等比缩放，只缩不放；未超限时原样返回。
// 重采样用 CatmullRom（bicubic），与原版 jimp 的 BICUBIC 一致。
func resizeToMaxEdge(img image.Image, maxEdge int) image.Image {
	width, height := img.Bounds().Dx(), img.Bounds().Dy()
	edge := max(width, height)
	if edge <= maxEdge || maxEdge <= 0 {
		return img
	}
	scale := float64(maxEdge) / float64(edge)
	newWidth := max(1, int(math.Round(float64(width)*scale)))
	newHeight := max(1, int(math.Round(float64(height)*scale)))
	dst := image.NewRGBA(image.Rect(0, 0, newWidth, newHeight))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
	return dst
}

func longestEdge(img image.Image) int {
	return max(img.Bounds().Dx(), img.Bounds().Dy())
}

func sameDimensions(left, right image.Image) bool {
	return left.Bounds().Dx() == right.Bounds().Dx() && left.Bounds().Dy() == right.Bounds().Dy()
}

// formatByteSize 把字节数格式化为紧凑展示（摘要文案与错误信息共用）。
func formatByteSize(size int) string {
	switch {
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(size)/(1<<10))
	default:
		return fmt.Sprintf("%d B", size)
	}
}

// modelAcceptsImageMediaType 报告模型端点是否接受该图片格式原样输入。
//
// 与 NormalizeImageMediaType 的区别：后者是「我们能解码的格式」，这里是
// 「上游愿意收的格式」。BMP 属于前者不属于后者，必须重编码。
func modelAcceptsImageMediaType(mediaType string) bool {
	switch mediaType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}
