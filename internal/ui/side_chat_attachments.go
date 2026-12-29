package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 辅助对话的附件处理。
//
// 与主 composer 的 PendingAttachments 相互独立：每个 tab 有自己的 Attachments，
// 只在 UI 线程读写（与 data.Input 同款），因此不加 app.mu。纯逻辑（读盘、合并、
// 去重）复用 attachments.go 里的 helper。

// sideChatAddAttachmentPaths 读取并追加附件到该 tab；返回真正读取成功的数量。
func (app *ChatApp) sideChatAddAttachmentPaths(data *SideChatTabData, paths []string) int {
	var loaded []*Attachment
	for _, p := range paths {
		if len(data.Attachments)+len(loaded) >= maxAttachmentCount {
			break
		}
		if a, err := loadAttachmentForModel(p); err == nil {
			loaded = append(loaded, a)
		}
	}
	data.Attachments = mergeAttachments(data.Attachments, loaded)
	return len(loaded)
}

// sideChatPaste 处理辅助对话输入框的粘贴：剪贴板里是图片或文件列表时收成附件，
// 并吞掉这次粘贴。返回值遵循 mygo OnPaste 契约（true=已接管）。
func (app *ChatApp) sideChatPaste(data *SideChatTabData, text string) bool {
	if paths, ok := localFilePaths(text); ok {
		return app.sideChatAddAttachmentPaths(data, paths) > 0
	}
	if strings.TrimSpace(text) != "" {
		return false
	}
	if app.OnPasteImage != nil {
		if b, err := app.OnPasteImage(); err == nil && len(b) > 0 {
			if a, err := loadPastedImageForModel(b); err == nil {
				data.Attachments = mergeAttachments(data.Attachments, []*Attachment{a})
			}
			return true
		}
	}
	if app.OnPasteFiles != nil {
		if files, err := app.OnPasteFiles(); err == nil && len(files) > 0 {
			return app.sideChatAddAttachmentPaths(data, files) > 0
		}
	}
	return false
}

// renderSideChatAttachmentRow 渲染该 tab 的待发送附件 chip 行。
func (app *ChatApp) renderSideChatAttachmentRow(c *ui.Context, tk *theme.Tokens, data *SideChatTabData) {
	app.renderAttachmentChips(c, tk, data.Attachments, func(id string) {
		data.Attachments = removeAttachment(data.Attachments, id)
	})
}
