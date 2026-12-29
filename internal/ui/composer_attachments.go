package ui

import (
	"os"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/locales"
)

// addAttachmentPaths 读取并追加附件；超限/失败跳过，最多保留上限数量。
// 返回真正读取成功的文件数（去重后没增加附件也算成功），粘贴路径据此决定
// 是否吞掉这次输入。
//
// 加载（含图片压缩）必须在取锁之前完成：压缩是 CPU 活，持 app.mu 做会卡住
// 正在流式输出的轮次（它们也要这把锁）。上限在取锁后再按「已有 + 新增」截一次，
// 因为加载期间可能有别的路径先加了附件。
func (app *ChatApp) addAttachmentPaths(paths []string) int {
	// 先读一次已有数量，避免为注定被上限截掉的图片白做压缩。
	app.mu.Lock()
	limit := maxAttachmentCount - len(app.PendingAttachments)
	app.mu.Unlock()
	if limit < 0 {
		limit = 0
	}

	var loaded []*Attachment
	failed := 0
	for _, p := range paths {
		if len(loaded) >= limit {
			break
		}
		a, err := loadAttachmentForModel(p)
		if err != nil {
			failed++
			continue
		}
		loaded = append(loaded, a)
	}

	app.mu.Lock()
	defer app.mu.Unlock()
	// 加载期间可能有别的路径先加了附件，合并前再按上限截一次。
	if room := maxAttachmentCount - len(app.PendingAttachments); len(loaded) > room {
		if room < 0 {
			room = 0
		}
		loaded = loaded[:room]
	}
	app.PendingAttachments = mergeAttachments(app.PendingAttachments, loaded)
	switch {
	case len(loaded) > 0:
		app.StatusMessage = locales.ComposerAttachmentsAdded(len(loaded))
	case failed > 0:
		// 压缩上线后失败面变大（损坏图、超大分辨率、无法转码的格式），
		// 静默吞掉会让用户以为拖拽没生效。
		app.StatusMessage = locales.ComposerAttachmentsFailed(failed)
	}
	return len(loaded)
}

// addPastedImage 把剪贴板图片加入附件。
func (app *ChatApp) addPastedImage(data []byte) {
	a, err := loadPastedImageForModel(data)
	if err != nil {
		app.mu.Lock()
		// 区分「剪贴板没有图片」与「图片存在但无法处理」：后者多半是压缩失败。
		if len(data) == 0 {
			app.StatusMessage = locales.ComposerAttachmentsNoClipboardImage()
		} else {
			app.StatusMessage = locales.ComposerAttachmentsFailed(1)
		}
		app.mu.Unlock()
		return
	}
	app.mu.Lock()
	defer app.mu.Unlock()
	app.PendingAttachments = mergeAttachments(app.PendingAttachments, []*Attachment{a})
	app.StatusMessage = locales.ComposerAttachmentsPastedImage()
}

// removePendingAttachment 删除一个待发送附件。
func (app *ChatApp) removePendingAttachment(id string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.PendingAttachments = removeAttachment(app.PendingAttachments, id)
}

// clearPendingAttachments 清空待发送附件。
func (app *ChatApp) clearPendingAttachments() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.PendingAttachments = nil
	delete(app.AttachmentDrafts, app.currentDraftKeyLocked())
}

// takePendingAttachments 取出并清空当前附件（提交时调用）。
func (app *ChatApp) takePendingAttachments() []*Attachment {
	app.mu.Lock()
	defer app.mu.Unlock()
	out := app.PendingAttachments
	app.PendingAttachments = nil
	delete(app.AttachmentDrafts, app.currentDraftKeyLocked())
	return out
}

// stashAttachmentsLocked 随会话草稿暂存附件。调用方需持有 app.mu。
func (app *ChatApp) stashAttachmentsLocked() {
	if app.AttachmentDrafts == nil {
		app.AttachmentDrafts = make(map[string][]*Attachment)
	}
	key := app.currentDraftKeyLocked()
	if len(app.PendingAttachments) == 0 {
		delete(app.AttachmentDrafts, key)
		return
	}
	app.AttachmentDrafts[key] = append([]*Attachment(nil), app.PendingAttachments...)
}

// restoreAttachmentsLocked 恢复当前会话的附件草稿。调用方需持有 app.mu。
func (app *ChatApp) restoreAttachmentsLocked() {
	if app.AttachmentDrafts == nil {
		app.PendingAttachments = nil
		return
	}
	app.PendingAttachments = append([]*Attachment(nil), app.AttachmentDrafts[app.currentDraftKeyLocked()]...)
}

// ---------------------------------------------------------------
// Composer 附件 / 队列 / 菜单渲染
// ---------------------------------------------------------------

// renderAttachmentRow 渲染待发送附件 chip。
//
// 图片 chip 只显示缩略图与大小，不显示文件名：截图/剪贴板粘贴出来的名字
// （clipboard.png 或用户原始的超长文件名）对识别内容没有帮助，却会把 chip
// 拉得很宽。缩略图本身就是预览入口——此前图片 chip 完全不可点，粘贴的截图
// 只能等发送后才能放大，属于实现缺失。
// 文本/二进制仍显示文件名与大小：没有缩略图时，名字是唯一的识别信息。
func (app *ChatApp) renderAttachmentRow(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	items := append([]*Attachment(nil), app.PendingAttachments...)
	app.mu.Unlock()
	app.renderAttachmentChips(c, tk, items, app.removePendingAttachment)
}

// renderAttachmentChips 渲染一组附件 chip（主 composer 与辅助对话共用）。
// onRemove 在点删除时回调，由调用方决定从哪个附件列表里移除。
func (app *ChatApp) renderAttachmentChips(c *ui.Context, tk *theme.Tokens, items []*Attachment, onRemove func(id string)) {
	if len(items) == 0 {
		return
	}

	ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
		for _, a := range items {
			att := a
			chip := ui.ButtonBase(c).Height(40).Padding(4, 6).Radius(tk.BorderRadius).
				Background(tk.FillTertiary).AlignItems(ui.Center).Cursor(ui.CursorDefault).
				Label("attachment:" + att.Name)
			chip.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					if bmp := att.thumbnail(); bmp != nil {
						// 缩略图本身是按钮：点击打开预览弹窗。用 ButtonBase 而不是
						// 给 Image 挂回调，保证键盘焦点与可点击语义一致。
						thumb := ui.ButtonBase(c).Size(32, 32).Radius(tk.BorderRadiusSM).
							Cursor(ui.CursorPointer).Label(locales.ComposerAttachmentsPreviewImage(att.Name))
						thumb.Children(func() {
							ui.Image(c, bmp).Size(32, 32).Radius(tk.BorderRadiusSM)
						})
						if thumb.Clicked() {
							app.openImagePreview(att)
						}
						display.Text(c, attachmentDisplaySize(att.Size), display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption,
						})
					} else {
						ui.Box(c).Size(32, 32).Radius(tk.BorderRadiusSM).Background(tk.FillSecondary).
							AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							display.Icon(c, lucide.FileText(), display.IconProps{Size: display.IconSmall})
						})
						ui.Column(c).Gap(1).Children(func() {
							display.Text(c, att.Name, display.TextProps{FontSize: FontSmall, Rows: 1})
							display.Text(c, attachmentDisplaySize(att.Size), display.TextProps{
								Type: display.TextSecondary, FontSize: FontCaption,
							})
						})
					}
					remove := ui.ButtonBase(c).Size(20, 20).Radius(10).AlignItems(ui.Center).
						Justify(ui.Center).Cursor(ui.CursorPointer).Label("remove-attachment:" + att.Name)
					remove.Children(func() {
						display.Icon(c, lucide.X(), display.IconProps{Size: 11}).TextColor(tk.TextTertiary)
					})
					if remove.Clicked() && onRemove != nil {
						onRemove(att.ID)
					}
				})
			})
		}
	})
}

// pasteClipboardImage 处理输入框的粘贴事件：剪贴板里是图片或文件列表时收成附件，
// 并吞掉这次粘贴。
//
// 为什么不复用 OnPasteImage 钩子：那个钩子（mygo.Clipboard.ReadImage）只在「+」菜单里
// 被显式调用，走的是"按钮点一下就读一次剪贴板"。输入框的 Ctrl+V 需要的是"粘贴发生时
// 判断剪贴板里是文本还是图片/文件"——纯图片或纯文件列表时 mygo 给出的 text 是空串，
// 此时必须主动去读剪贴板，否则用户会看到「按了 Ctrl+V 但什么都没发生」。
//
// 返回值遵循 mygo OnPaste 契约：true = 已接管这次粘贴（不插入任何文本），
// false = 交给输入框按默认行为粘贴文本。
//
// 注意：该回调在帧与帧之间运行，此时 Element 已经失效，因此这里只改 app 状态，
// 不碰任何 UI 元素；附件行会在下一帧按新状态重建。
func (app *ChatApp) pasteClipboardImage(text string) bool {
	// 文件管理器里「复制」文件给出的是 URI：KDE 系工具把 file:// 列表同时写进
	// text/plain，GNOME 只给 text/uri-list（此时 text 为空，走下面的兜底分支）。
	// 这段文本不是用户想写进正文的内容，收成附件，否则输入框里会留下一串
	// `file:///home/dev/Downloads/xxx.jpg`。
	if paths, ok := localFilePaths(text); ok {
		if app.addAttachmentPaths(paths) > 0 {
			return true
		}
		// 读盘失败（不存在/超限/无权限）：不吞这次粘贴，让 URI 作为文本落下来，
		// 至少用户能看到粘贴确实发生了。
		return false
	}
	// 有文本就按默认粘贴走：截图工具常会同时放文本与图片，此时尊重用户的文本意图。
	if strings.TrimSpace(text) != "" {
		return false
	}
	if app.OnPasteImage != nil {
		data, err := app.OnPasteImage()
		if err == nil && len(data) > 0 {
			app.addPastedImage(data)
			return true
		}
	}
	// 既没有正文也没有位图：GNOME 系复制文件时只剩 text/uri-list，
	// 交给宿主读文件列表。
	if app.OnPasteFiles != nil {
		if files, err := app.OnPasteFiles(); err == nil && len(files) > 0 {
			if app.addAttachmentPaths(files) > 0 {
				return true
			}
		}
	}
	// 剪贴板没有可用内容（例如复制的是空白）：让默认粘贴继续，不吞事件。
	return false
}

// localFilePaths 把一段粘贴文本解析成本地文件路径列表。
//
// 判定刻意收得很窄：整段文本必须都是 file:// URI（多文件按 RFC 2483 用 CRLF
// 分隔，空行与 # 注释忽略），且每个目标都真实存在、不是目录。普通正文里
// 恰好提到一个 file:// 链接时仍按文本粘贴，不会被吞成附件。
func localFilePaths(text string) ([]string, bool) {
	if strings.TrimSpace(text) == "" {
		return nil, false
	}
	var paths []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(line), "file:") {
			return nil, false
		}
		path, ok := fileURLPath(line)
		if !ok {
			return nil, false
		}
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			return nil, false
		}
		paths = append(paths, path)
	}
	if len(paths) == 0 {
		return nil, false
	}
	return paths, true
}
