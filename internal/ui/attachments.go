package ui

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/composer"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 附件上限：防止把超大文件塞进请求体或会话 JSON。
const (
	maxAttachmentCount = 10
	maxAttachmentBytes = 20 << 20 // 20MB
	maxImageBytes      = 8 << 20  // 8MB
	maxTextBytes       = 256 << 10
)

// AttachmentKind 附件在 UI 中的呈现类型。
type AttachmentKind string

const (
	AttachmentImage AttachmentKind = "image"
	AttachmentText  AttachmentKind = "text"
	AttachmentFile  AttachmentKind = "file"
)

// Attachment 是 Composer 待发送附件，也是历史消息回显所需的快照。
// Text/DataURL 会写进 types.ContentBlock 持久化到会话 JSON。
type Attachment struct {
	ID        string
	Path      string
	Name      string
	MediaType string
	Kind      AttachmentKind
	Size      int64
	Text      string
	DataURL   string

	// thumb 是列表/气泡里 132 DIP 缩略图用的位图：按 thumbnailDecodeSide
	// 解码并常驻，随消息活多久就留多久。
	thumb      *ui.Bitmap
	thumbTried bool
	// preview 是预览弹窗用的位图：按视口上限解码，弹窗关闭即释放。
	// 与 thumb 分开是因为两者尺寸差一个数量级——把预览也塞进 thumb
	// 会让缩略图常驻几十 MB，把缩略图塞进 preview 则会让预览变糊。
	preview *ui.Bitmap
	// previewMaxSide 记录 preview 是按哪个上限解出来的。
	// 窗口拉大后需求上限变大，小于它的缓存要重解，否则预览会糊。
	previewMaxSide int
	// previewTried 标记已尝试过解码；失败后不重试，避免每帧重复解。
	previewTried bool
}

// thumbnailDecodeSide 是缩略图解码的目标边长。
//
// 展示尺寸是 132 DIP，乘 2 留 HiDPI 余量。必须用 DecodeBitmapScaled：
// DecodeBitmap 会按原图尺寸解码并保留原始 data，一张 4000×3000 的照片
// 解码后是 48MB RGBA，而历史消息里的每个图片附件都会触发一次，
// maxImageBytes 又允许到 8MB 原图。缩略图在这个上限下最大只有
// 264×264×4 ≈ 278KB。
const thumbnailDecodeSide = 264

// maxPreviewDecodeSide 是拿不到视口尺寸时的预览解码兜底上限。
const maxPreviewDecodeSide = 4096

// loadAttachment 读取单个文件并按类型选择内联方式：
// 图片 → data URL；文本 → 内联正文；其它二进制 → 只留路径。
//
// 这是「预览用」的快速路径：图片原样内联，不做压缩。侧栏预览、文件管理器
// 只需要原图，不该为模型预算付解码/重编码的代价。
func loadAttachment(path string) (*Attachment, error) {
	return loadAttachmentWith(path, false)
}

// loadAttachmentForModel 读取附件并压到模型预算内（对齐原版 prepareImageDataUrl）。
//
// 只有「会进入模型请求」的路径才用它：输入框附件、@ 提及。压缩必须发生在
// 消息落盘之前——压缩后的字节才是之后每一轮真正重传的内容。
func loadAttachmentForModel(path string) (*Attachment, error) {
	return loadAttachmentWith(path, true)
}

func loadAttachmentWith(path string, forModel bool) (*Attachment, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("directory is not supported: %s", path)
	}

	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	name := filepath.Base(abs)
	mediaType := mediaTypeByExt(abs)

	if strings.HasPrefix(mediaType, "image/") {
		if info.Size() > maxImageBytes {
			return nil, fmt.Errorf("image too large: %s", name)
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			return nil, err
		}
		if forModel {
			data, mediaType, err = prepareAttachmentImage(data, mediaType)
			if err != nil {
				return nil, fmt.Errorf("image %s: %w", name, err)
			}
		}
		return &Attachment{
			ID:        abs,
			Path:      abs,
			Name:      name,
			MediaType: mediaType,
			Kind:      AttachmentImage,
			Size:      info.Size(),
			DataURL:   "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(data),
		}, nil
	}

	// 文本文件：先多读 1 字节判断是否超限，再检查 NUL 判断二进制。
	if info.Size() <= maxTextBytes {
		data, err := os.ReadFile(abs)
		if err == nil && !bytes.Contains(data, []byte{0x00}) {
			if mediaType == "" {
				mediaType = http.DetectContentType(data)
			}
			return &Attachment{
				ID:        abs,
				Path:      abs,
				Name:      name,
				MediaType: mediaType,
				Kind:      AttachmentText,
				Size:      info.Size(),
				Text:      string(data),
			}, nil
		}
	}

	return &Attachment{
		ID:        abs,
		Path:      abs,
		Name:      name,
		MediaType: mediaType,
		Kind:      AttachmentFile,
		Size:      info.Size(),
	}, nil
}

// loadPastedImage 把剪贴板 PNG 转成附件（预览用快速路径，不压缩）。
func loadPastedImage(data []byte) (*Attachment, error) {
	return loadPastedImageWith(data, false)
}

// loadPastedImageForModel 把剪贴板图片压到模型预算内后转成附件。
func loadPastedImageForModel(data []byte) (*Attachment, error) {
	return loadPastedImageWith(data, true)
}

func loadPastedImageWith(data []byte, forModel bool) (*Attachment, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("clipboard has no image")
	}
	if len(data) > maxImageBytes {
		return nil, fmt.Errorf("image too large")
	}
	mediaType := http.DetectContentType(data)
	if !strings.HasPrefix(mediaType, "image/") {
		mediaType = "image/png"
	}
	originalSize := len(data)
	if forModel {
		prepared, preparedType, err := prepareAttachmentImage(data, mediaType)
		if err != nil {
			return nil, fmt.Errorf("clipboard image: %w", err)
		}
		data, mediaType = prepared, preparedType
	}
	sum := sha1.Sum(data)
	return &Attachment{
		ID:        fmt.Sprintf("clipboard-%x", sum[:8]),
		Path:      "",
		Name:      "clipboard.png",
		MediaType: mediaType,
		Kind:      AttachmentImage,
		Size:      int64(originalSize),
		DataURL:   "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(data),
	}, nil
}

// prepareAttachmentImage 把附件图片压到模型预算内（对齐原版 prepareImageDataUrl）。
//
// 为什么在「加载附件」这一步做而不是发送前：附件 DataURL 会持久化进会话 JSON，
// 压缩后的字节才是之后每一轮真正重传的内容。放在发送前等于每轮都压一遍，
// 既浪费 CPU，也救不了已经落盘的大图。
func prepareAttachmentImage(raw []byte, mediaType string) ([]byte, string, error) {
	prepared, err := tools.PrepareImageForModelWithBudget(context.Background(), raw, mediaType, tools.AttachmentImageBudget())
	if err != nil {
		return nil, "", err
	}
	return prepared.Data, prepared.MediaType, nil
}

func mediaTypeByExt(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	case ".txt", ".md", ".markdown":
		return "text/plain"
	case ".json":
		return "application/json"
	case ".go":
		return "text/x-go"
	case ".ts", ".tsx", ".js", ".jsx":
		return "text/javascript"
	case ".py":
		return "text/x-python"
	case ".rs":
		return "text/x-rust"
	case ".yaml", ".yml":
		return "text/yaml"
	case ".toml":
		return "text/toml"
	}
	return ""
}

// thumbnail 惰性解码图片附件为列表用的缩略图；失败后不再重试，避免每帧重复解码。
//
// 只解到 thumbnailDecodeSide：这个位图会随历史消息常驻（切会话重建消息时
// 又解一次），按原图尺寸解码是纯浪费，见 thumbnailDecodeSide 的说明。
func (a *Attachment) thumbnail() *ui.Bitmap {
	if a == nil || a.Kind != AttachmentImage {
		return nil
	}
	if a.thumb != nil || a.thumbTried {
		return a.thumb
	}
	a.thumbTried = true
	raw, err := base64.StdEncoding.DecodeString(dataURLPayload(a.DataURL))
	if err != nil || len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmapScaled(raw, thumbnailDecodeSide)
	if err != nil {
		return nil
	}
	a.thumb = bmp
	return bmp
}

// previewBitmap 惰性解码预览弹窗用的位图，按视口上限解码。
//
// maxSide 由调用方按当前视口与缩放倍率给出（见 previewBitmapForView）：
// 超出这个像素数的部分永远看不见，却要按面积吃内存。传 <=0 时退回
// maxPreviewDecodeSide。与 thumbnail 分开缓存：预览要清晰、缩略图要小，
// 两者尺寸差一个数量级。
func (a *Attachment) previewBitmap(maxSide int) *ui.Bitmap {
	if a == nil || a.Kind != AttachmentImage {
		return nil
	}
	if maxSide <= 0 {
		maxSide = maxPreviewDecodeSide
	}
	// 已解过且当时的上限不小于本次需求 → 直接复用。
	// 窗口拉大后需求变大时重解一次，避免预览被旧的小图糊住。
	if a.preview != nil && a.previewMaxSide >= maxSide {
		return a.preview
	}
	if a.previewTried && a.previewMaxSide >= maxSide {
		return nil
	}
	a.previewTried = true
	a.previewMaxSide = maxSide

	raw, err := base64.StdEncoding.DecodeString(dataURLPayload(a.DataURL))
	if err != nil || len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmapScaled(raw, maxSide)
	if err != nil {
		return nil
	}
	a.preview = bmp
	return bmp
}

// previewBitmapForView 按视口基准边长与缩放倍率取预览位图。
//
// 需求边长比缓存大 25% 以上才重新解码：滚轮缩放与窗口拖拽都是连续事件，
// 每变一点就按新尺寸解一张大图会卡住主线程。缩小时沿用更大的缓存——
// 画小只会更清晰，且不多占内存。
func (a *Attachment) previewBitmapForView(fitSide, zoom float32) *ui.Bitmap {
	if a == nil || a.Kind != AttachmentImage {
		return nil
	}
	needed := int(fitSide*zoom) + 1
	if needed < 1 {
		needed = 1
	}
	if a.preview != nil {
		// 缓存的边长够用，或只差四分之一以内（用绘制缩放补上），都不重解。
		if a.previewMaxSide >= needed || a.previewMaxSide*4 >= needed*3 {
			return a.preview
		}
	}
	if needed > maxPreviewDecodeSide {
		needed = maxPreviewDecodeSide
	}
	return a.previewBitmap(needed)
}

// releasePreview 释放预览弹窗占用的位图。关闭弹窗时调用：
// 预览按视口解码，是全尺寸量级的内存，不该跟着消息常驻。
func (a *Attachment) releasePreview() {
	if a == nil {
		return
	}
	a.preview = nil
	a.previewTried = false
	a.previewMaxSide = 0
}

func dataURLPayload(dataURL string) string {
	comma := strings.Index(dataURL, ",")
	if comma < 0 || !strings.Contains(dataURL[:comma], "base64") {
		return ""
	}
	return strings.TrimSpace(dataURL[comma+1:])
}

// attachmentDisplaySize 把字节数格式化为紧凑展示。
func attachmentDisplaySize(size int64) string {
	switch {
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(size)/(1<<10))
	default:
		return fmt.Sprintf("%d B", size)
	}
}

// contentWithAttachments 把提示词与附件拼成一条用户消息内容。
func contentWithAttachments(prompt string, attachments []*Attachment) types.ModelMessageContent {
	if len(attachments) == 0 {
		return types.NewTextContent(prompt)
	}

	blocks := make([]types.ContentBlock, 0, len(attachments)+1)
	if strings.TrimSpace(prompt) != "" {
		blocks = append(blocks, types.ContentBlock{Type: types.BlockText, Text: prompt})
	}
	for _, a := range attachments {
		if a == nil {
			continue
		}
		switch a.Kind {
		case AttachmentImage:
			blocks = append(blocks, types.ContentBlock{
				Type:      types.BlockImage,
				MediaType: a.MediaType,
				DataURL:   a.DataURL,
				Name:      a.Name,
				URI:       a.Path,
			})
		case AttachmentText:
			blocks = append(blocks, types.ContentBlock{
				Type:      types.BlockFile,
				Name:      a.Name,
				MediaType: "text/plain",
				URI:       a.Path,
				Text:      a.Text,
			})
		default:
			blocks = append(blocks, types.ContentBlock{
				Type:      types.BlockFile,
				Name:      a.Name,
				MediaType: a.MediaType,
				URI:       a.Path,
			})
		}
	}
	if len(blocks) == 0 {
		return types.NewTextContent(prompt)
	}
	return types.ModelMessageContent{IsText: false, Blocks: blocks}
}

// attachmentsFromContent 从持久化历史还原附件（不含纯文本块）。
func attachmentsFromContent(content types.ModelMessageContent) []*Attachment {
	if content.IsText || len(content.Blocks) == 0 {
		return nil
	}
	var out []*Attachment
	for _, b := range content.Blocks {
		switch b.Type {
		case types.BlockImage:
			name := b.Name
			if name == "" {
				name = "image"
			}
			out = append(out, &Attachment{
				ID:        b.URI + name,
				Path:      b.URI,
				Name:      name,
				MediaType: b.MediaType,
				Kind:      AttachmentImage,
				Size:      int64(len(b.DataURL)),
				DataURL:   b.DataURL,
			})
		case types.BlockFile:
			kind := AttachmentFile
			if strings.TrimSpace(b.Text) != "" {
				kind = AttachmentText
			}
			name := b.Name
			if name == "" {
				name = filepath.Base(b.URI)
			}
			out = append(out, &Attachment{
				ID:        b.URI + name,
				Path:      b.URI,
				Name:      name,
				MediaType: b.MediaType,
				Kind:      kind,
				Size:      int64(len(b.Text)),
				Text:      b.Text,
			})
		}
	}
	return out
}

// mergeAttachments 去重合并附件，并强制数量/总量上限。
func mergeAttachments(base, extra []*Attachment) []*Attachment {
	seen := make(map[string]bool, len(base)+len(extra))
	var out []*Attachment
	var total int64
	add := func(a *Attachment) bool {
		if a == nil || seen[a.ID] {
			return true
		}
		if len(out) >= maxAttachmentCount {
			return false
		}
		if total+a.Size > maxAttachmentBytes {
			return false
		}
		seen[a.ID] = true
		total += a.Size
		out = append(out, a)
		return true
	}
	for _, a := range base {
		if !add(a) {
			return out
		}
	}
	for _, a := range extra {
		if !add(a) {
			return out
		}
	}
	return out
}

// removeAttachment 按 ID 删除附件。
func removeAttachment(list []*Attachment, id string) []*Attachment {
	out := list[:0]
	for _, a := range list {
		if a != nil && a.ID != id {
			out = append(out, a)
		}
	}
	return out
}

// ---------------------------------------------------------------
// @ 提及
// ---------------------------------------------------------------

// mentionPaths 从提示词里提取 @ 路径，去掉句尾标点。
//
// 边界规则在 internal/composer，与输入框菜单、webapi 发送侧共用同一套；
// 这是「菜单能选」与「发送时能读到附件」保持一致的唯一入口。
func mentionPaths(prompt string) []string {
	return composer.MentionPaths(prompt)
}

// resolveWorkspaceFile 把相对路径解析到工作区内；越界路径返回 false。
func resolveWorkspaceFile(root, rel string) (string, bool) {
	if strings.TrimSpace(root) == "" {
		root = "."
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	target := rel
	if !filepath.IsAbs(target) {
		target = filepath.Join(rootAbs, rel)
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", false
	}
	if abs != rootAbs && !strings.HasPrefix(abs, rootAbs+string(os.PathSeparator)) {
		return "", false
	}
	return abs, true
}

// attachmentsFromMentions 读取 @ 提及的文件并转为附件。
// 单个文件失败/越界/超限时静默跳过，原始 @path 文本仍保留在提示词里。
func attachmentsFromMentions(root, prompt string) []*Attachment {
	var out []*Attachment
	for _, rel := range mentionPaths(prompt) {
		abs, ok := resolveWorkspaceFile(root, rel)
		if !ok {
			continue
		}
		info, err := os.Stat(abs)
		if err != nil || info.IsDir() {
			continue
		}
		a, err := loadAttachmentForModel(abs)
		if err != nil {
			continue
		}
		out = append(out, a)
		if len(out) >= maxAttachmentCount {
			break
		}
	}
	return out
}
