package model

import (
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// renderAttachedFile 把内联文本文件渲染成模型可读的文本块。
// 文件正文已经在 UI 层做过大小与类型限制，这里只负责格式稳定。
func renderAttachedFile(b types.ContentBlock) string {
	name := displayAttachmentName(b)
	if strings.TrimSpace(b.Text) == "" {
		if strings.TrimSpace(b.URI) != "" {
			return fmt.Sprintf("[attached file: %s (%s)]", name, b.URI)
		}
		return fmt.Sprintf("[attached file: %s]", name)
	}
	return fmt.Sprintf("<file name=%q>\n%s\n</file>", name, b.Text)
}

// displayAttachmentName 返回附件展示名：优先 Name，其次 URI 的最后一段。
func displayAttachmentName(b types.ContentBlock) string {
	if strings.TrimSpace(b.Name) != "" {
		return b.Name
	}
	if i := strings.LastIndexAny(b.URI, "/\\"); i >= 0 && i+1 < len(b.URI) {
		return b.URI[i+1:]
	}
	if b.URI != "" {
		return b.URI
	}
	return "attachment"
}

// splitDataURL 拆分 data URL，返回媒体类型与 base64 正文。
// Anthropic 需要 media_type + 裸 base64；OpenAI 直接使用完整 data URL。
func splitDataURL(dataURL string) (mediaType, data string) {
	raw := strings.TrimSpace(dataURL)
	if !strings.HasPrefix(raw, "data:") {
		return "", raw
	}
	rest := strings.TrimPrefix(raw, "data:")
	comma := strings.Index(rest, ",")
	if comma < 0 {
		return "", ""
	}
	meta := rest[:comma]
	if semi := strings.Index(meta, ";"); semi >= 0 {
		meta = meta[:semi]
	}
	data = rest[comma+1:]
	if strings.Contains(rest[:comma], "base64") {
		return strings.TrimSpace(meta), strings.TrimSpace(data)
	}
	// 非 base64 data URL 不支持直接透传，交给调用方跳过。
	return strings.TrimSpace(meta), ""
}
