package ui

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/tools/search"
)

// SkillItem 是 / 菜单使用的技能快照，避免 UI 持有 skills.Registry 指针。
type SkillItem struct {
	Name        string
	Description string
	Path        string
	Content     string
}

// slashCandidate 同时承载内置命令与技能，菜单按类型分组展示。
type slashCandidate struct {
	Name        string
	Description string
	Path        string
	Content     string
	IsSkill     bool
}

// builtinSlashCommands 是 Composer 内置命令。执行动作在 resolveSlashPrompt 里分发。
var builtinSlashCommands = []slashCandidate{
	{Name: "new", Description: "新建任务"},
	{Name: "model", Description: "切换模型与思考档位"},
	{Name: "settings", Description: "打开设置"},
	{Name: "skills", Description: "查看已加载技能"},
	{Name: "stop", Description: "停止当前响应"},
}

// slashCandidates 返回过滤后的命令与技能（最多 20 条）。
func (app *ChatApp) slashCandidates() []slashCandidate {
	q := strings.ToLower(strings.TrimSpace(app.SlashMenuQuery))
	match := func(name, desc string) bool {
		if q == "" {
			return true
		}
		return strings.Contains(strings.ToLower(name), q) || strings.Contains(strings.ToLower(desc), q)
	}

	out := make([]slashCandidate, 0, len(builtinSlashCommands)+8)
	for _, cmd := range builtinSlashCommands {
		if match(cmd.Name, cmd.Description) {
			out = append(out, cmd)
		}
	}
	if app.SkillCatalog != nil {
		for _, s := range app.SkillCatalog() {
			if !match(s.Name, s.Description) {
				continue
			}
			out = append(out, slashCandidate{
				Name:        s.Name,
				Description: s.Description,
				Path:        s.Path,
				Content:     s.Content,
				IsSkill:     true,
			})
		}
	}
	// 面板内联在输入卡里，限制可见行数，避免技能很多时把卡片撑出屏幕。
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

// composerWorkspaceRoot 返回 Composer 当前应绑定的工作区：
// 草稿态优先用 DraftWorkspacePath（「在项目 X 下新建任务」），否则回落到当前会话。
func (app *ChatApp) composerWorkspaceRoot() string {
	if app.Draft && strings.TrimSpace(app.DraftWorkspacePath) != "" {
		return app.DraftWorkspacePath
	}
	return app.resolveCurrentWorkspaceRoot()
}

// mentionCandidates 返回 @ 菜单的文件候选，带 3 秒工作区缓存。
func (app *ChatApp) mentionCandidates() []string {
	root := app.composerWorkspaceRoot()
	now := time.Now()
	if app.mentionCache == nil || app.mentionCacheRoot != root || now.Sub(app.mentionCacheAt) > 3*time.Second {
		app.mentionCache = search.ListWorkspaceFiles(root, search.DefaultFileListLimit)
		app.mentionCacheRoot = root
		app.mentionCacheAt = now
	}
	return search.FilterFilePaths(app.mentionCache, app.MentionMenuQuery, 6)
}

// composerToken 找出光标所在 token：行首 `/` 或任意位置的 `@`。
// 返回的 start/end 是 rune 下标，直接用于 ReplaceText。
func composerToken(input string, caret int) (kind, query string, start, end int, ok bool) {
	runes := []rune(input)
	if caret < 0 || caret > len(runes) {
		caret = len(runes)
	}
	start = caret
	for start > 0 && !unicode.IsSpace(runes[start-1]) {
		start--
	}
	if start >= len(runes) {
		return "", "", 0, 0, false
	}
	switch runes[start] {
	case '/':
		if start != 0 {
			return "", "", 0, 0, false
		}
		kind = "slash"
	case '@':
		kind = "mention"
	default:
		return "", "", 0, 0, false
	}
	end = caret
	for end < len(runes) && !unicode.IsSpace(runes[end]) {
		end++
	}
	query = string(runes[start+1 : caret])
	return kind, query, start, end, true
}

// refreshComposerMenus 根据当前输入与光标刷新菜单开关。每帧渲染前调用。
func (app *ChatApp) refreshComposerMenus() {
	kind, query, _, _, ok := composerToken(app.Input, app.composerCaret)
	dismissed := ok && app.menuDismissedInput == app.Input

	app.SlashMenuOpen = ok && kind == "slash" && !dismissed
	app.MentionMenuOpen = ok && kind == "mention" && !dismissed

	if app.SlashMenuOpen {
		app.SlashMenuQuery = query
		n := len(app.slashCandidates())
		if n == 0 {
			app.SlashMenuIndex = 0
		} else if app.SlashMenuIndex >= n {
			app.SlashMenuIndex = n - 1
		}
	} else {
		app.SlashMenuIndex = 0
	}

	if app.MentionMenuOpen {
		app.MentionMenuQuery = query
		n := len(app.mentionCandidates())
		if n == 0 {
			app.MentionMenuIndex = 0
		} else if app.MentionMenuIndex >= n {
			app.MentionMenuIndex = n - 1
		}
	} else {
		app.MentionMenuIndex = 0
	}
}

// handleComposerKey 统一处理 Composer 的菜单导航与发送键。
//
// 注意：不能在这里使用渲染时捕获的 ui.Element。OnTextKey 回调在 build pass 之外触发，
// 旧 Element 句柄会 panic（element from pass N used in pass N）；文本替换改为直接改
// app.Input，光标位置由 pendingCaret 在下一帧构建 TextArea 时恢复。
func (app *ChatApp) handleComposerKey(k ui.TextKey) bool {

	if app.SlashMenuOpen {
		n := len(app.slashCandidates())
		switch k.Key {
		case ui.KeyDown:
			if n > 0 {
				app.SlashMenuIndex = (app.SlashMenuIndex + 1) % n
			}
			return true
		case ui.KeyUp:
			if n > 0 {
				app.SlashMenuIndex = (app.SlashMenuIndex - 1 + n) % n
			}
			return true
		case ui.KeyTab:
			if app.applySlashCandidate() {
				return true
			}
		case ui.KeyEnter:
			// Shift+Enter 在菜单里仍然换行，只有裸 Enter 选中候选项。
			if k.Mods&ui.Shift == 0 && app.applySlashCandidate() {
				return true
			}
		case ui.KeyEscape:
			app.menuDismissedInput = app.Input
			app.SlashMenuOpen = false
			return true
		}
	}

	if app.MentionMenuOpen {
		n := len(app.mentionCandidates())
		switch k.Key {
		case ui.KeyDown:
			if n > 0 {
				app.MentionMenuIndex = (app.MentionMenuIndex + 1) % n
			}
			return true
		case ui.KeyUp:
			if n > 0 {
				app.MentionMenuIndex = (app.MentionMenuIndex - 1 + n) % n
			}
			return true
		case ui.KeyTab:
			if app.applyMentionCandidate() {
				return true
			}
		case ui.KeyEnter:
			if k.Mods&ui.Shift == 0 && app.applyMentionCandidate() {
				return true
			}
		case ui.KeyEscape:
			app.menuDismissedInput = app.Input
			app.MentionMenuOpen = false
			return true
		}
	}

	// Enter 发送；Shift+Enter 换行；Cmd/Ctrl+Enter 发送。
	// 流式中同样允许提交：submitContent 会按会话入队，不再静默丢弃输入。
	isCmdEnter := k.Key == ui.KeyEnter && (k.Mods&ui.Cmd != 0 || k.Mods&ui.Ctrl != 0)
	isPlainEnter := k.Key == ui.KeyEnter && k.Mods == 0
	if isPlainEnter || isCmdEnter {
		text := strings.TrimSpace(k.Text())
		if text != "" {
			k.SetText("")
			if app.isStreamingLocked() {
				app.SubmitSteerOrPrompt(text)
			} else {
				app.SubmitPrompt(text)
			}
			return true
		}
	}
	return false
}

func (app *ChatApp) applySlashCandidate() bool {
	cands := app.slashCandidates()
	if len(cands) == 0 {
		return false
	}
	idx := app.SlashMenuIndex
	if idx < 0 || idx >= len(cands) {
		idx = 0
	}
	replacement := "/" + cands[idx].Name + " "
	app.replaceActiveToken("slash", replacement)
	app.menuDismissedInput = app.Input
	app.SlashMenuOpen = false
	return true
}

func (app *ChatApp) applyMentionCandidate() bool {
	cands := app.mentionCandidates()
	if len(cands) == 0 {
		return false
	}
	idx := app.MentionMenuIndex
	if idx < 0 || idx >= len(cands) {
		idx = 0
	}
	replacement := "@" + cands[idx] + " "
	app.replaceActiveToken("mention", replacement)
	app.menuDismissedInput = app.Input
	app.MentionMenuOpen = false
	return true
}

// replaceActiveToken 按 token 类型找到当前活动 token 并整体替换。
// 不依赖上一帧光标的精确位置：/ 只可能在行首，@ 从光标向前回溯到 @，结束位置延伸到下一个空白。
func (app *ChatApp) replaceActiveToken(kind, replacement string) {
	runes := []rune(app.Input)
	start := -1
	switch kind {
	case "slash":
		if len(runes) > 0 && runes[0] == '/' {
			start = 0
		}
	case "mention":
		caret := app.composerCaret
		if caret > len(runes) {
			caret = len(runes)
		}
		for i := caret - 1; i >= 0; i-- {
			if unicode.IsSpace(runes[i]) {
				break
			}
			if runes[i] == '@' {
				start = i
				break
			}
		}
	}
	if start < 0 {
		return
	}
	end := start + 1
	for end < len(runes) && !unicode.IsSpace(runes[end]) {
		end++
	}
	app.replaceComposerToken(start, end, replacement)
}

// replaceComposerToken 用直接改写 app.Input 的方式替换光标 token。
// TextArea 绑定的字符串会在下一帧同步到编辑器，pendingCaret 用来恢复光标。
func (app *ChatApp) replaceComposerToken(start, end int, replacement string) {
	runes := []rune(app.Input)
	if start < 0 {
		start = 0
	}
	if end > len(runes) {
		end = len(runes)
	}
	if start > end {
		start = end
	}
	out := make([]rune, 0, len(runes)-(end-start)+len([]rune(replacement)))
	out = append(out, runes[:start]...)
	out = append(out, []rune(replacement)...)
	out = append(out, runes[end:]...)
	app.Input = string(out)
	app.composerCaret = start + len([]rune(replacement))
	app.pendingCaret = app.composerCaret
	app.pendingCaretSet = true
}

// resolveSlashPrompt 处理内置命令与技能展开。
// handled=true 且 expanded="" 表示纯命令，不需要发模型请求。
func (app *ChatApp) resolveSlashPrompt(prompt string) (handled bool, expanded string) {
	fields := strings.Fields(prompt)
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return false, ""
	}
	name := strings.TrimPrefix(fields[0], "/")
	args := strings.TrimSpace(strings.TrimPrefix(prompt, fields[0]))

	switch strings.ToLower(name) {
	case "new":
		app.NewTask()
		return true, ""
	case "model":
		app.ModelMenuOpen = true
		return true, ""
	case "settings":
		app.OpenSettings(SettingsSectionGeneral)
		return true, ""
	case "skills":
		app.OpenSettings(SettingsSectionSkill)
		return true, ""
	case "stop":
		app.StopCurrentTurn()
		return true, ""
	}

	if app.SkillCatalog != nil {
		for _, s := range app.SkillCatalog() {
			if !strings.EqualFold(s.Name, name) {
				continue
			}
			// 与 CLI 保持同一模板，保证桌面端与终端行为一致。
			return true, fmt.Sprintf("Load and execute skill %q (path: %s).\nArguments: %s\n\nInstructions:\n%s",
				s.Name, s.Path, args, s.Content)
		}
	}
	return false, ""
}

// ---------------------------------------------------------------
// 附件操作
// ---------------------------------------------------------------

// addAttachmentPaths 读取并追加附件；超限/失败静默忽略，最多保留上限数量。
func (app *ChatApp) addAttachmentPaths(paths []string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	var loaded []*Attachment
	for _, p := range paths {
		if len(app.PendingAttachments)+len(loaded) >= maxAttachmentCount {
			break
		}
		a, err := loadAttachment(p)
		if err == nil {
			loaded = append(loaded, a)
		}
	}
	app.PendingAttachments = mergeAttachments(app.PendingAttachments, loaded)
	if len(loaded) > 0 {
		app.StatusMessage = fmt.Sprintf("已添加 %d 个附件", len(loaded))
	}
}

// addPastedImage 把剪贴板图片加入附件。
func (app *ChatApp) addPastedImage(data []byte) {
	a, err := loadPastedImage(data)
	if err != nil {
		app.mu.Lock()
		app.StatusMessage = "剪贴板中没有可用图片"
		app.mu.Unlock()
		return
	}
	app.mu.Lock()
	defer app.mu.Unlock()
	app.PendingAttachments = mergeAttachments(app.PendingAttachments, []*Attachment{a})
	app.StatusMessage = "已粘贴剪贴板图片"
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

// renderAttachmentRow 渲染待发送附件 chip；图片显示缩略图，文本/二进制显示文件名。
func (app *ChatApp) renderAttachmentRow(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	items := append([]*Attachment(nil), app.PendingAttachments...)
	app.mu.Unlock()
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
						ui.Image(c, bmp).Size(32, 32).Radius(tk.BorderRadiusSM)
					} else {
						ui.Box(c).Size(32, 32).Radius(tk.BorderRadiusSM).Background(tk.FillSecondary).
							AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							display.Icon(c, lucide.FileText(), display.IconProps{Size: display.IconSmall})
						})
					}
					ui.Column(c).Gap(1).Children(func() {
						display.Text(c, att.Name, display.TextProps{FontSize: FontSmall, Rows: 1})
						display.Text(c, attachmentDisplaySize(att.Size), display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption,
						})
					})
					remove := ui.ButtonBase(c).Size(20, 20).Radius(10).AlignItems(ui.Center).
						Justify(ui.Center).Cursor(ui.CursorPointer).Label("remove-attachment:" + att.Name)
					remove.Children(func() {
						display.Icon(c, lucide.X(), display.IconProps{Size: 11}).TextColor(tk.TextTertiary)
					})
					if remove.Clicked() {
						app.removePendingAttachment(att.ID)
					}
				})
			})
		}
	})
}

// renderQueueChips 渲染当前会话的待发送队列（可逐条移除）。
func (app *ChatApp) renderQueueChips(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	items := append([]QueuedPrompt(nil), app.queuedForCurrentLocked()...)
	app.mu.Unlock()
	if len(items) == 0 {
		return
	}

	ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
		for _, q := range items {
			item := q
			chip := ui.ButtonBase(c).Height(26).Padding(0, 8).Radius(13).
				Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).
				AlignItems(ui.Center).Cursor(ui.CursorDefault).Label("queued:" + item.Text)
			chip.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.Clock(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
					label := item.Text
					if len([]rune(label)) > 24 {
						label = string([]rune(label)[:24]) + "…"
					}
					display.Text(c, label, display.TextProps{FontSize: FontCaption, Rows: 1})
					if len(item.Attachments) > 0 {
						display.Text(c, fmt.Sprintf("+%d", len(item.Attachments)), display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption,
						})
					}
					remove := ui.ButtonBase(c).Size(16, 16).Radius(tk.BorderRadius).AlignItems(ui.Center).
						Justify(ui.Center).Cursor(ui.CursorPointer).Label("remove-queued:" + item.Text)
					remove.Children(func() {
						display.Icon(c, lucide.X(), display.IconProps{Size: 10}).TextColor(tk.TextTertiary)
					})
					if remove.Clicked() {
						app.RemoveQueuedPrompt(item.ID)
					}
				})
			})
		}
	})
}

// renderPlusMenu 渲染「+」附件菜单（选择文件 / 粘贴图片 / 清空附件）。
func (app *ChatApp) renderPlusMenu(c *ui.Context, trigger ui.Element, tk *theme.Tokens) {
	composerPopover(c, trigger, &app.PlusMenuOpen, func() {
		panel := ui.Column(c).Width(220).Gap(2)
		panel.Children(func() {
			row := ui.ButtonBase(c)
			if menuRow(c, row, tk, "选择文件…", lucide.Paperclip(), "", false) {
				app.PlusMenuOpen = false
				if app.OnPickFiles != nil {
					paths, err := app.OnPickFiles()
					if err == nil && len(paths) > 0 {
						app.addAttachmentPaths(paths)
					}
				} else {
					app.mu.Lock()
					app.StatusMessage = "当前环境不支持文件选择"
					app.mu.Unlock()
				}
			}

			row = ui.ButtonBase(c)
			if menuRow(c, row, tk, "粘贴剪贴板图片", lucide.Image(), "", false) {
				app.PlusMenuOpen = false
				if app.OnPasteImage != nil {
					if data, err := app.OnPasteImage(); err == nil && len(data) > 0 {
						app.addPastedImage(data)
					}
				}
			}

			app.mu.Lock()
			hasAttachments := len(app.PendingAttachments) > 0
			app.mu.Unlock()
			if hasAttachments {
				menuDivider(c, tk)
				row = ui.ButtonBase(c)
				if menuRow(c, row, tk, "清空附件", lucide.Trash2(), "", true) {
					app.PlusMenuOpen = false
					app.clearPendingAttachments()
				}
			}
		})
	})
}

// renderComposerMenus 在输入卡内部渲染 / 与 @ 面板。
// 不用 overlay：TextArea/卡片的浮层锚点在 mygo 下会出现布局可见但未绘制的问题；
// 内联面板会撑高输入卡，但稳定可见，且与键盘导航共用同一套状态。
func (app *ChatApp) renderComposerMenus(c *ui.Context, tk *theme.Tokens) {
	if app.SlashMenuOpen {
		cands := app.slashCandidates()
		panel := ui.Column(c).FillWidth().Padding(4).Gap(1).Radius(tk.BorderRadius).
			Background(tk.BgElevated).Border(1, tk.BorderSecondary)
		panel.Children(func() {
			ui.Row(c).Padding(6, 8).Children(func() {
				display.Text(c, "命令 / 技能", display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
				})
			})
			if len(cands) == 0 {
				ui.Row(c).Padding(6, 8).Children(func() {
					display.Text(c, "没有匹配的命令或技能", display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					})
				})
				return
			}
			for i, cand := range cands {
				item := cand
				idx := i
				row := ui.ButtonBase(c).Height(38).Padding(4, 8).Radius(tk.BorderRadiusSM).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("slash:" + item.Name)
				if idx == app.SlashMenuIndex {
					row.Background(tk.FillTertiary)
				} else if row.Hovered() {
					row.Background(tk.FillQuaternary)
				}
				row.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						icon := lucide.Terminal()
						if item.IsSkill {
							icon = lucide.Sparkles()
						}
						display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).
							TextColor(tk.TextSecondary)
						ui.Column(c).Grow(1).Gap(1).MinWidth(0).Children(func() {
							display.Text(c, "/"+item.Name, display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1})
							if item.Description != "" {
								display.Text(c, item.Description, display.TextProps{
									Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
								})
							}
						})
						if item.IsSkill {
							display.Tag(c, "技能", display.TagProps{Size: theme.Small, Color: display.TagGray})
						}
					})
				})
				if row.Clicked() {
					app.SlashMenuIndex = idx
					app.applySlashCandidate()
				}
			}
			ui.Row(c).Padding(6, 8).Children(func() {
				display.Icon(c, lucide.Info(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
				display.Text(c, "输入内容以搜索命令、技能", display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
			})
		})
		if !app.SlashMenuOpen {
			app.menuDismissedInput = app.Input
		}
		return
	}

	if app.MentionMenuOpen {
		files := app.mentionCandidates()
		panel := ui.Column(c).FillWidth().Padding(4).Gap(1).Radius(tk.BorderRadius).
			Background(tk.BgElevated).Border(1, tk.BorderSecondary)
		panel.Children(func() {
			ui.Row(c).Padding(6, 8).Children(func() {
				display.Text(c, "文件", display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
				})
			})
			if len(files) == 0 {
				ui.Row(c).Padding(6, 8).Children(func() {
					display.Text(c, "没有匹配的文件", display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					})
				})
				return
			}
			for i, path := range files {
				p := path
				idx := i
				row := ui.ButtonBase(c).Height(32).Padding(4, 8).Radius(tk.BorderRadiusSM).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("mention:" + p)
				if idx == app.MentionMenuIndex {
					row.Background(tk.FillTertiary)
				} else if row.Hovered() {
					row.Background(tk.FillQuaternary)
				}
				row.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						display.Icon(c, lucide.File(), display.IconProps{Size: display.IconSmall}).
							TextColor(tk.TextSecondary)
						display.Text(c, p, display.TextProps{FontSize: FontSmall, Rows: 1})
					})
				})
				if row.Clicked() {
					app.MentionMenuIndex = idx
					app.applyMentionCandidate()
				}
			}
			ui.Row(c).Padding(6, 8).Children(func() {
				display.Icon(c, lucide.Info(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
				display.Text(c, "输入内容以搜索文件", display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
			})
		})
		if !app.MentionMenuOpen {
			app.menuDismissedInput = app.Input
		}
	}
}

// pasteClipboardImage 处理输入框的粘贴事件：剪贴板里有图片时收成附件并吞掉这次粘贴。
//
// 为什么不复用 OnPasteImage 钩子：那个钩子（mygo.Clipboard.ReadImage）只在「+」菜单里
// 被显式调用，走的是"按钮点一下就读一次剪贴板"。输入框的 Ctrl+V 需要的是"粘贴发生时
// 判断剪贴板里是文本还是图片"——纯图片时 mygo 给出的 text 是空串，此时必须主动
// 去读图片数据，否则用户会看到「按了 Ctrl+V 但什么都没发生」。
//
// 返回值遵循 mygo OnPaste 契约：true = 已接管这次粘贴（不插入任何文本），
// false = 交给输入框按默认行为粘贴文本。
//
// 注意：该回调在帧与帧之间运行，此时 Element 已经失效，因此这里只改 app 状态，
// 不碰任何 UI 元素；附件行会在下一帧按新状态重建。
func (app *ChatApp) pasteClipboardImage(text string) bool {
	// 有文本就按默认粘贴走：截图工具常会同时放文本与图片，此时尊重用户的文本意图。
	if strings.TrimSpace(text) != "" {
		return false
	}
	if app.OnPasteImage == nil {
		return false
	}
	data, err := app.OnPasteImage()
	if err != nil || len(data) == 0 {
		// 剪贴板没有图片（例如复制的是空白）：让默认粘贴继续，不吞事件。
		return false
	}
	app.addPastedImage(data)
	return true
}
