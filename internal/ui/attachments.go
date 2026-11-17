package ui

import (
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"

	"zcode-go/internal/core/types"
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

	bmp        *ui.Bitmap
	thumbTried bool
}

// loadAttachment 读取单个文件并按类型选择内联方式：
// 图片 → data URL；文本 → 内联正文；其它二进制 → 只留路径。
func loadAttachment(path string) (*Attachment, error) {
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

// loadPastedImage 把剪贴板 PNG 转成附件。
func loadPastedImage(data []byte) (*Attachment, error) {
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
	sum := sha1.Sum(data)
	return &Attachment{
		ID:        fmt.Sprintf("clipboard-%x", sum[:8]),
		Path:      "",
		Name:      "clipboard.png",
		MediaType: mediaType,
		Kind:      AttachmentImage,
		Size:      int64(len(data)),
		DataURL:   "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(data),
	}, nil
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

// thumbnail 惰性解码图片附件；失败后不再重试，避免每帧重复解码。
func (a *Attachment) thumbnail() *ui.Bitmap {
	if a == nil || a.Kind != AttachmentImage {
		return nil
	}
	if a.bmp != nil || a.thumbTried {
		return a.bmp
	}
	a.thumbTried = true
	raw, err := base64.StdEncoding.DecodeString(dataURLPayload(a.DataURL))
	if err != nil || len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		return nil
	}
	a.bmp = bmp
	return bmp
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

var mentionPattern = regexp.MustCompile(`(?:^|\s)@([^\s]+)`)

// mentionPaths 从提示词里提取 @ 路径，去掉句尾标点。
func mentionPaths(prompt string) []string {
	matches := mentionPattern.FindAllStringSubmatch(prompt, -1)
	seen := make(map[string]bool, len(matches))
	var out []string
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		p := strings.TrimRight(m[1], ".,;:!?，。；：、)]}\"'")
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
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
		a, err := loadAttachment(abs)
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
