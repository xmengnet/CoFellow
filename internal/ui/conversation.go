package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/code"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/core/types"
	"zcode-go/internal/ui/components"
)

// 本文件承担原版会话体（docs/ui-reference/03-conversation.md §5–6）：
//   - 消息列居中限宽，assistant 平铺 Markdown，user 右对齐气泡；
//   - 推理默认收起；
//   - 工具卡按状态显示徽标，详情可折叠。

// 消息列宽度常量。
//
// 原版（conversationLayout.ts）用容器查询 + 固定上限：≥864px 减 96 上限 896，
// ≥1280px 减 384 上限 1152。Go 版沿用「按占比留边 + 封顶」的思路，但修正了两处：
//   - column 已经扣掉了侧栏与右侧面板，不能再按原版 384px 二次预留
//     （那是 React 里容器仍包含右栏时的口径），否则右栏展开时内容宽度被扣两次；
//   - 上限从 1152 提到 1280：原值在 1920~2560 的全屏窗口下完全锁死，
//     用户反馈「全屏输入框显得有点小」。
const (
	// conversationContentRatio 是消息列 / 输入卡占可用列宽的比例。
	// 0.88 与原版 1284 宽窗口下 864px 的实测值吻合，且随窗口单调增长。
	conversationContentRatio float32 = 0.88
	// conversationContentMax 对齐自动化（automationContentWidth = 1000）与插件市场（pluginStoreContentWidth = 1000）
	// 的居中内容列宽度上限，避免宽屏全屏下正文与输入框过宽影响阅读与视觉美感。
	conversationContentMax float32 = 1000

	// conversationGutter 是消息列与输入卡左右两侧的实际内边距之和。
	// 原版用 `w-full` + `px-*` 让内容列随容器收缩；这里的消息行与输入卡是
	// 定宽元素（Width(contentWidth)），所以必须先把这个内边距从容器宽里扣掉，
	// 否则窄窗口下「contentWidth + 32px 内边距」会超出会话列被裁切。
	conversationGutter float32 = 32

	// conversationUltraNarrowBreakpt 是允许放弃 ConversationMinWidth 的窗口宽度阈值。
	// 会话列最小 360px 是为三栏并排设计的；窗口本身已经比 360px + 侧栏还窄时，
	// 继续保留这个下限会把右栏挤出窗口，此时按真实可用宽度渲染。
	conversationUltraNarrowBreakpt float32 = 560
)

// conversationColumnWidth 会话列的真实可用宽度。
// 与 conversationContentWidth 的区别：这里返回整列宽（含内边距），
// 用于布局和「是否压缩为窄屏排布」的判定。
func conversationColumnWidth(c *ui.Context, sidebarWidth, sidePaneWidth float32) float32 {
	w, _ := c.Size()
	column := w - sidebarWidth - sidePaneWidth
	if column < 0 {
		return 0
	}
	return column
}

// conversationContentWidth 换算当前消息列宽度。
// mygo 没有 CSS 容器查询，只能按窗口宽度取近似：窗口宽度减去侧栏与右侧面板
// 占位后就是会话列宽度，与原版 @container 的判定阈值等价。
// 返还值已扣除 conversationGutter，可直接作为消息行 / 输入卡的定宽。
func conversationContentWidth(c *ui.Context, sidebarWidth, sidePaneWidth float32) float32 {
	w, _ := c.Size()
	return conversationContentWidthOf(w, sidebarWidth, sidePaneWidth)
}

// conversationContentWidthOf 是纯函数版本，便于测试。
//
// 规则：可用列宽（已扣侧栏与右侧面板）按比例取内容宽度，再按上限封顶，
// 最后扣掉 gutter。窄窗口下按比例收缩，宽屏下随窗口继续变宽直到上限，
// 不再有「窗口从 1284 拉到 1728 而输入框一直 864」的平台段。
func conversationContentWidthOf(windowWidth, sidebarWidth, sidePaneWidth float32) float32 {
	column := windowWidth - sidebarWidth - sidePaneWidth
	if column <= 0 {
		return 0
	}
	// 窄窗口按比例收缩，宽屏下上限严格锁定为 conversationContentMax（1000px），
	// 与自动化（automationContentWidth）和插件市场（pluginStoreContentWidth）视觉宽度保持一致。
	width := min(column*conversationContentRatio, conversationContentMax+conversationGutter) - conversationGutter
	return max(width, 0)
}

// editTextareaMaxHeight 是气泡内联编辑框的高度上限。
// 1..8 行自适应（TextArea.Lines），超过 8 行在框内滚动；
// 没有这个上限时 TextArea 会跟着父列撑满，单行内容也能占掉半屏高度。
const editTextareaMaxHeight float32 = 160

// reasoningInlineMaxRunes 是标题行右侧实时思考摘要的字数上限。
// 够长到能看出模型在想什么，又不至于把标题行挤成多行。
const reasoningInlineMaxRunes = 120

// reasoningTail 取思考正文的末尾一段作为标题行右侧的实时摘要。
//
// 为什么取尾部而不是开头：思考是持续增长的，用户在「正在思考」时最关心
// 「此刻在想什么」；开头那段早在几秒前就看过了，价值更低。
// 单行显示（Rows: 1），超长由渲染层省略。
func reasoningTail(text string, maxRunes int) string {
	// 只取最后一行有内容的文本，避免把 markdown 结构（空行、列表符号）带进单行。
	trimmed := strings.TrimRight(text, " \t\r\n")
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(trimmed, "\n")
	var last string
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			last = s
			break
		}
	}
	if last == "" {
		return ""
	}
	runes := []rune(last)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[len(runes)-maxRunes:])
	}
	return last
}

// renderConversationRow 渲染单条消息。
// user 右对齐气泡；assistant 平铺（推理卡 → 工具卡 → Markdown 正文）。
// 聚合轮次上下文：isFirstAssistant 控制是否在轮次首输出 TurnHeader，isLastAssistant 控制是否在轮次尾输出操作栏。
func (app *ChatApp) renderConversationRow(c *ui.Context, m *ChatMessageItem, contentWidth float32, isFirstAssistant, isLastAssistant bool) {
	tk := theme.TokensOf(c)

	// Notice 是「上下文已压缩」这类状态分隔行：不占气泡、不进入模型历史。
	if m.Notice != "" {
		app.renderNoticeRow(c, tk, m.Notice, contentWidth)
		return
	}

	// 持久化历史里 tool 结果与 system prompt 都不是助手正文。
	// hydrate 已经过滤；这里再兜底一次，避免任何手工构造的消息把它们画出来。
	if m.Role == types.RoleTool || m.Role == types.RoleSystem {
		return
	}

	if m.Role == types.RoleUser {
		// 原版 user 气泡：在 contentWidth 消息列内右对齐，rounded-xl 且右上角 2px（rounded-tr-xs）。
		// 必须设置 Width(contentWidth)，否则外层 Row 的 Spacer 会使未定宽的内部气泡居中坍缩。
		ui.Row(c).Width(contentWidth).Children(func() {
			ui.Spacer(c)
			ui.Column(c).AlignItems(ui.End).Children(func() {
				// 内联编辑：点击编辑后气泡原地变成输入框，而不是把文本塞回底部 Composer。
				// 保存（Enter/Cmd+Enter/按钮）会把该消息替换为新文本并重新生成本轮；Esc/取消恢复原文。
				if m.Editing {
					editWidth := min(contentWidth*0.85, 576)
					edit := composerSurface(ui.Column(c).Width(editWidth).AlignItems(ui.Stretch), tk)
					edit.Children(func() {
						// 编辑框高度必须显式约束：TextArea 的 Lines(1,8) 只是「按文本行数自适应」
						// 的上限，若外层不给高度，它会跟着父列撑满可用空间——
						// 用户看到的「单行内容却有 146px 高的输入框」就是这个原因。
						// MaxHeight 让它在 1..8 行之间自适应，超过 8 行内部滚动。
						ui.Column(c).MinHeight(48).MaxHeight(editTextareaMaxHeight).FillWidth().Children(func() {
							in := ui.TextAreaBase(c, &m.EditText).Lines(1, 8).FocusRing(false).
								Placeholder("编辑消息，Enter 保存，Esc 取消").
								PlaceholderColor(tk.TextPlaceholder).
								FontSize(app.chatFontSize()).TextColor(tk.Text).
								OnTextKey(func(k ui.TextKey) bool {
									if k.Key == ui.KeyEscape && k.Mods == 0 {
										app.cancelMessageEdit(m)
										return true
									}
									// Enter 保存；Shift+Enter 由编辑器插入换行。
									if k.Key == ui.KeyEnter && (k.Mods == 0 || k.Mods&ui.Cmd != 0 || k.Mods&ui.Ctrl != 0) {
										text := strings.TrimSpace(k.Text())
										if text != "" {
											k.SetText(text)
											app.commitMessageEdit(m)
										}
										return true
									}
									return false
								})
							in.AutoFocus()
						})

						// 原消息带的附件继续显示，编辑不会丢图。
						if len(m.Attachments) > 0 {
							app.renderUserMessageAttachments(c, m, tk)
						}

						ui.Row(c).FillWidth().Height(32).AlignItems(ui.Center).Gap(8).Children(func() {
							display.Text(c, "保存后将重新生成本轮回复", display.TextProps{
								Type: display.TextSecondary, FontSize: FontCaption,
							})
							ui.Spacer(c)
							// 取消用叉号：与「保存」的发送箭头形状区分明确，避免两个文字按钮挨在一起误点。
							cancel := ui.ButtonBase(c).Size(28, 28).Radius(14).
								Background(tk.FillTertiary).
								AlignItems(ui.Center).Justify(ui.Center).
								Cursor(ui.CursorPointer).Label("Cancel edit")
							if cancel.Hovered() {
								cancel.Background(tk.FillSecondary)
							}
							cancel.Children(func() {
								display.Icon(c, lucide.X(), display.IconProps{Size: 14}).
									TextColor(tk.TextSecondary)
							})
							if cancel.Clicked() {
								app.cancelMessageEdit(m)
							}
							// 保存用与底部输入框一致的圆形发送箭头：语义同「发送这条消息并重新生成」。
							save := ui.ButtonBase(c).Size(28, 28).Radius(14).
								Background(tk.Primary).AlignItems(ui.Center).Justify(ui.Center).
								Cursor(ui.CursorPointer).Label("Save and regenerate")
							save.Children(func() {
								// 强调底配强调前景：BgLayout 在深色下是纯黑，与 Primary 的
								// 浅色底组合会反过来变成黑箭头压浅底以外的色相偏差；
								// PrimaryForeground 是唯一的成对语义。
								display.Icon(c, lucide.ArrowUp(), display.IconProps{Size: 15}).
									TextColor(tk.PrimaryForeground)
							})
							if save.Clicked() {
								app.commitMessageEdit(m)
							}
						})
					})
					return
				}

				ui.Column(c).MaxWidth(min(contentWidth*0.85, 576)).Padding(10, 14).Radius(12, 2, 12, 12).
					Background(tk.FillSecondary).Children(func() {
					app.renderUserMessageAttachments(c, m, tk)
					if strings.TrimSpace(m.Text) != "" {
						// 使用独立的可选容器包裹正文，让 MyGo 按容器作用域管理拖选、双击选词、
						// Cmd/Ctrl+C 与右键复制菜单，同时不把上方的附件按钮并入正文选区。
						ui.Column(c).Selectable().Children(func() {
							display.Text(c, m.Text, display.TextProps{FontSize: app.chatFontSize()})
						})
					}
				})

				// 原版 MessageActions：右对齐操作栏（[发送时间] [编辑] [复制]）
				ui.Row(c).AlignItems(ui.Center).Gap(4).Padding(4, 0, 0, 0).Children(func() {
					renderMessageTimestamp(c, tk, m.CreatedAt)

					// 1. 编辑按钮：只允许最后一条用户消息，且必须有对应的会话历史。
					if app.canEditUserMessage(m) {
						editBtn := iconButton(c, lucide.Pencil(), iconButtonProps{
							Label: "Edit user message", Tip: "编辑这条消息", Size: iconBtnSmall,
						})
						if editBtn.Clicked() {
							m.Editing = true
							m.EditText = m.Text
							app.StatusMessage = "Editing message"
						}
					}

					// 2. 复制按钮：点击复制到剪贴板；1.2s 内显示勾选反馈。
					// 反馈只换图标与激活底色，元素本身每帧只建一个——
					// 先建元素再读动画状态，否则点击态与动画会分裂成两个元素。
					copyProps := iconButtonProps{
						Label: "Copy user message", Size: iconBtnSmall,
					}
					copyBtn, copyFg := iconButtonLook(c, copyProps)
					copied := copyBtn.AnimateTo("copied", 0, ui.Animation{Duration: 1200 * time.Millisecond}) > 0
					copyIcon := lucide.Copy()
					if copied {
						copyIcon = lucide.Check()
					}
					iconButtonWithIcon(c, copyBtn, copyIcon, copyProps.Size, copyFg)
					overlay.Tooltip(c, copyBtn, map[bool]string{true: "已复制", false: "复制消息"}[copied],
						overlay.TooltipProps{Placement: overlay.Top})
					if copyBtn.Clicked() {
						c.WriteClipboard(m.Text)
						copyBtn.Jump("copied", 1)
						app.StatusMessage = "Copied user message"
					}
				})
			})
		})
		return
	}

	// 外层 Row 里子元素按内容宽度收缩，MaxWidth 只能封顶不能撑开；
	// 用 Width 固定成换算出的消息列宽度。AlignItems(Stretch) 让子块横向吃满，
	// 否则工具详情 / diff 只会按内容收缩成窄条（Grow 在 Column 里是纵向的，不能用）。
	ui.Column(c).Width(contentWidth).AlignItems(ui.Stretch).Gap(12).Children(func() {
		// 0.1 失败卡片：模型/网络错误以结构化卡片呈现，并给出重试入口。
		if m.Failed {
			app.errorCard(c, m, tk)
		}

		// 1–3. 按 parts 渲染：过程折叠为「已工作 N 秒」，最后一段正文常驻。
		// 顺序与折叠边界由 message_parts.go / conversation_parts.go 决定；
		// 没有 Parts 的消息在 renderAssistantParts 内部回退到旧的三段平铺。
		app.renderAssistantParts(c, m)

		// 3.5 本轮文件摘要：放在最终正文之后、操作栏之前（对齐原版 ConversationFileSummaryPanel）。
		app.renderTurnFileSummary(c, m)

		// 4. 轮尾操作栏：只在本轮整个 Assistant 响应结束（末尾）且 Done 时渲染一次
		if isLastAssistant && m.Done {
			app.assistantMessageActions(c, m)
		}
	})
}

// renderNoticeRow 渲染对话流里的状态分隔行。
//
// 视觉上不占气泡：一行细线 + 居中说明，明确告诉用户「此处发生过上下文压缩」，
// 而不是把提示藏进 assistant 正文或状态栏。
func (app *ChatApp) renderNoticeRow(c *ui.Context, tk *theme.Tokens, notice string, contentWidth float32) {
	ui.Row(c).Width(contentWidth).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Grow(1).Height(1).Background(tk.FillSecondary)
		display.Text(c, notice, display.TextProps{
			Type:     display.TextSecondary,
			FontSize: FontSmall,
			Rows:     2,
		})
		ui.Box(c).Grow(1).Height(1).Background(tk.FillSecondary)
	})
}

// renderUserMessageAttachments 在用户气泡内渲染历史附件：
// 图片显示缩略图（可点击放大预览），文本/二进制显示文件名与大小。
func (app *ChatApp) renderUserMessageAttachments(c *ui.Context, m *ChatMessageItem, tk *theme.Tokens) {
	if m == nil || len(m.Attachments) == 0 {
		return
	}
	ui.Row(c).Wrap().Gap(6).Padding(0, 0, 4, 0).Children(func() {
		for _, a := range m.Attachments {
			if a == nil {
				continue
			}
			if a.Kind == AttachmentImage {
				if bmp := a.thumbnail(); bmp != nil {
					// 缩略图本身就是可点击区域：点击后打开原图预览弹窗。
					// 用 ButtonBase 而不是给 Image 直接挂 onClick，保证键盘焦点与
					// 「可点击」语义一致，也避免 Image 自己吞掉点击。
					thumb := ui.ButtonBase(c).Size(132, 132).Radius(tk.BorderRadius).
						Cursor(ui.CursorPointer).Label("预览图片 " + a.Name)
					thumb.Children(func() {
						ui.Image(c, bmp).Size(132, 132).Radius(tk.BorderRadius)
					})
					if thumb.Clicked() {
						app.openImagePreview(a)
					}
					continue
				}
			}
			ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(4, 8).Radius(tk.BorderRadiusSM).
				Background(tk.FillTertiary).Children(func() {
				icon := lucide.FileText()
				if a.Kind == AttachmentImage {
					icon = lucide.ImageOff()
				}
				display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
				display.Text(c, a.Name, display.TextProps{FontSize: FontCaption, Rows: 1})
				display.Text(c, attachmentDisplaySize(a.Size), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
			})
		}
	})
}

// openImagePreview 打开图片预览弹窗。保存附件本身而不是 bitmap，
// 这样弹窗里每次渲染都复用同一份惰性解码结果。
func (app *ChatApp) openImagePreview(a *Attachment) {
	if a == nil || a.Kind != AttachmentImage {
		return
	}
	app.mu.Lock()
	app.PreviewImage = a
	app.mu.Unlock()
}

// renderImagePreviewModal 渲染图片预览弹窗：遮罩 + 居中原图 + 文件名。
//
// 尺寸策略：按窗口可用空间等比缩放，限制在视口 80%（留出关闭按钮与文件名），
// 小图不放大（避免模糊）。点击遮罩或按 Esc 关闭（DialogBase 自带遮罩点击关闭）。
func (app *ChatApp) renderImagePreviewModal(c *ui.Context) {
	app.mu.Lock()
	img := app.PreviewImage
	app.mu.Unlock()
	if img == nil {
		return
	}

	// 预览按视口上限解码：弹窗只显示到视口 80%，解更大纯属浪费。
	// 必须走 previewBitmap 而不是 thumbnail——缩略图只有 264px，放大到全屏会糊。
	viewW, viewH := c.Size()
	maxSide := int(max(viewW, viewH) * 0.8)
	bmp := img.previewBitmap(maxSide)
	if bmp == nil {
		return
	}

	tk := theme.TokensOf(c)
	// 预览弹窗不套 appModal：那个外壳带固定宽度与内边距，图片需要按视口算尺寸。
	open := true
	ui.DialogBase(c, &open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.78))

		panel.Padding(0).Radius(12).Background(tk.BgElevated).
			Shadow(0, 24, 64, 0, ui.RGBA(0, 0, 0, 0.45)).Gap(0).AlignItems(ui.Stretch)

		// 原图尺寸：按 bitmap 实际像素等比缩放到视口 80% 以内。
		w, h := ui.ImageSize(bmp)
		maxW, maxH := viewW*0.8, viewH*0.8
		scale := float32(1)
		if w > 0 && h > 0 {
			if sw := maxW / w; sw < scale {
				scale = sw
			}
			if sh := maxH / h; sh < scale {
				scale = sh
			}
		}
		displayW, displayH := w*scale, h*scale
		if displayW <= 0 || displayH <= 0 {
			displayW, displayH = 320, 240
		}

		panel.Children(func() {
			ui.Image(c, bmp).Size(displayW, displayH)
			// 文件名条：弱底色，贴在图片下方。
			ui.Row(c).FillWidth().Padding(8, 12).AlignItems(ui.Center).Gap(8).
				Background(tk.BgElevated).Children(func() {
				display.Icon(c, lucide.Image(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextSecondary)
				display.Text(c, img.Name, display.TextProps{FontSize: FontSmall, Rows: 1})
				ui.Spacer(c)
				display.Text(c, attachmentDisplaySize(img.Size), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
			})
		})
	})

	// DialogBase 的 open 由外部布尔控制；这里用「点击或 Esc 后清空状态」关闭。
	if !open {
		app.mu.Lock()
		app.PreviewImage = nil
		app.mu.Unlock()
		// 预览位图是全尺寸量级，关窗即释放，不等消息被回收。
		img.releasePreview()
	}
}

// errorCard 渲染本轮失败卡片：标题 + 可展开详情 + 重试。
//
// 为什么不用 feedback.Alert：Alert 只有静态 Title/Description 与关闭按钮，
// 不支持「点详情就地展开」。这里的展开/收起是必要的——错误详情可能是一整段
// 堆栈，直接铺开会淹没对话。样式上对齐 Alert 的 Soft 变体：
// 语义底色 + 语义前景 + 24px 内边距级别的紧凑版。
func (app *ChatApp) errorCard(c *ui.Context, m *ChatMessageItem, tk *theme.Tokens) {
	ui.Column(c).FillWidth().Padding(10, 12).Radius(tk.BorderRadiusLG).Gap(6).
		Background(tk.ErrorBg).Border(1, tk.ErrorBorder).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.CircleAlert(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.ErrorText)
			display.Text(c, m.ErrorTitle, display.TextProps{FontSize: FontBody, Strong: true}).
				TextColor(tk.ErrorText)
			ui.Spacer(c)
			if m.ErrorDetail != "" {
				detail := ui.ButtonBase(c).Height(22).Padding(0, 8).Radius(tk.BorderRadiusSM).
					Background(tk.ErrorFillSecondary).Cursor(ui.CursorPointer).Label("错误详情")
				if detail.Hovered() {
					detail.Background(tk.ErrorFill)
				}
				detail.Children(func() {
					display.Text(c, map[bool]string{true: "收起", false: "详情"}[m.ErrorOpen], display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption,
					})
				})
				if detail.Clicked() {
					m.ErrorOpen = !m.ErrorOpen
				}
			}
			if m.ErrorDetail != "" {
				copyErr := ui.ButtonBase(c).Height(22).Padding(0, 8).Radius(tk.BorderRadiusSM).
					Background(tk.ErrorFillSecondary).Cursor(ui.CursorPointer).Label("复制错误详情")
				if copyErr.Hovered() {
					copyErr.Background(tk.ErrorFill)
				}
				copyErr.Children(func() {
					display.Text(c, "复制", display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption,
					})
				})
				if copyErr.Clicked() {
					c.WriteClipboard(errorCopyText(m))
					app.StatusMessage = "Copied error details to clipboard"
				}
			}
			if m.ErrorRetryable && app.isLatestAssistantTurn(m) {
				retry := action.Button(c, "重试", action.ButtonProps{
					Variant: action.Primary, Size: theme.Small,
				}).Label("Retry error")
				if retry.Clicked() {
					app.retryLastTurn()
				}
			}
		})
		if m.ErrorOpen && m.ErrorDetail != "" {
			// 摘要优先展示供应商 message；原始响应体（含字段名/错误码）保留在下方，
			// 不能因为解析出 message 就把完整响应藏掉。
			if m.ErrorSummary != "" {
				display.Text(c, m.ErrorSummary, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				}).Selectable()
			}
			// 详情是可复制的事实（用户常要贴给他人），保持可选中。
			ui.Scroll(c).MaxHeight(240).FillWidth().Children(func() {
				display.Text(c, m.ErrorDetail, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Code: true,
				}).Selectable()
			})
		}
	})
}

// errorCopyText 生成可直接转发的完整错误现场：标题、HTTP 状态与供应商响应体。
// 不含 API Key / 请求头等凭据；这些字段本来就不在 APIError.Body 里。
func errorCopyText(m *ChatMessageItem) string {
	if m == nil {
		return ""
	}
	var builder strings.Builder
	builder.WriteString(m.ErrorTitle)
	if m.ErrorHTTPStatus > 0 {
		builder.WriteString("\nHTTP 状态: ")
		builder.WriteString(strconv.Itoa(m.ErrorHTTPStatus))
	}
	if strings.TrimSpace(m.ErrorDetail) != "" {
		builder.WriteString("\n\n")
		builder.WriteString(m.ErrorDetail)
	}
	return builder.String()
}

// turnHeader 渲染助手消息轮次耗时与状态行
func (app *ChatApp) turnHeader(c *ui.Context, m *ChatMessageItem) {
	statusText := "已完成本轮工作"
	icon := lucide.Check()
	// spinning 只有「还没跑完」时为 true：Lobe 的 Icon.Spin 用 Loop 动画驱动，
	// 静态图标（旧实现）看起来像卡住的圆圈，用户误判为界面没响应。
	spinning := false
	if m.Failed {
		statusText = "本轮执行失败"
		icon = lucide.CircleAlert()
	} else if !m.Done {
		statusText = "正在思考并执行任务…"
		icon = lucide.LoaderCircle()
		spinning = true
	}

	ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(0, 0, 2, 0).Children(func() {
		display.Icon(c, icon, display.IconProps{Size: display.IconSmall, Spin: spinning})
		display.Text(c, statusText, display.TextProps{
			Type:     display.TextSecondary,
			FontSize: FontSmall,
		})
		ui.Spacer(c)
	})
}

// assistantMessageActions 渲染助手消息操作栏（复制、重新生成、分支到新聊天）。
// 每轮只调用一次（renderConversationRow 的 isLastAssistant 门控）。
func (app *ChatApp) assistantMessageActions(c *ui.Context, m *ChatMessageItem) {
	// 纯失败的轮次没有正文可复制，错误卡片里已经提供重试入口，不再重复操作栏。
	if m.Failed && strings.TrimSpace(m.Text) == "" {
		return
	}
	tk := theme.TokensOf(c)

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(2).Padding(4, 0, 0, 0).Children(func() {
		// 1. 复制：复制整轮 assistant 文本（hydrate 后 m.Text 已合并本轮所有步骤的旁白与最终答复）。
		copyProps := iconButtonProps{Label: "Copy response", Size: iconBtnMiddle}
		copyBtn, copyFg := iconButtonLook(c, copyProps)
		copied := copyBtn.AnimateTo("copied", 0, ui.Animation{Duration: 1200 * time.Millisecond}) > 0
		copyIcon := lucide.Copy()
		if copied {
			copyIcon = lucide.Check()
		}
		iconButtonWithIcon(c, copyBtn, copyIcon, copyProps.Size, copyFg)
		overlay.Tooltip(c, copyBtn, map[bool]string{true: "已复制", false: "复制本轮回复"}[copied],
			overlay.TooltipProps{Placement: overlay.Top})
		if copyBtn.Clicked() {
			c.WriteClipboard(m.Text)
			copyBtn.Jump("copied", 1)
			app.StatusMessage = "Copied response to clipboard"
		}

		// 2. 重新生成：只在最后一轮显示，避免误删后面的对话。
		if app.isLatestAssistantTurn(m) {
			retryBtn := iconButton(c, lucide.RotateCcw(), iconButtonProps{
				Label: "Retry", Tip: "重新生成本轮回复", Size: iconBtnMiddle,
			})
			if retryBtn.Clicked() {
				app.retryLastTurn()
			}
		}

		// 3. 分支：复制 fork 点及之前的全部历史到新会话；最后一条等价于复制整个会话。
		if app.canBranchFromMessage(m) {
			branchBtn := iconButton(c, lucide.GitFork(), iconButtonProps{
				Label: "Branch to new chat", Tip: "分支到新聊天", Size: iconBtnMiddle,
			})
			if branchBtn.Clicked() {
				app.BranchFromMessage(m)
			}
		}

		// 4. 完成时间：紧随操作按钮之后；零值时间不渲染。
		if !m.CreatedAt.IsZero() {
			ui.Box(c).Padding(0, 0, 0, 6).Children(func() {
				renderMessageTimestamp(c, tk, m.CreatedAt)
			})
		}

		ui.Spacer(c)

		// 5. 轮尾右侧性能指标（方案 C：弱化呈现速率与非零缓存命中率）。
		app.renderAssistantMetrics(c, tk, m)
	})
}

// formatMessageTimeLabel 按本地时区将消息时间格式化为紧凑标签；零值返回空串。
func formatMessageTimeLabel(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	local := t.In(time.Local)
	nowLocal := now.In(time.Local)
	if sameDay(local, nowLocal) {
		return local.Format("15:04")
	}
	if sameDay(local, nowLocal.AddDate(0, 0, -1)) {
		return "昨天 " + local.Format("15:04")
	}
	if local.Year() == nowLocal.Year() {
		return local.Format("01-02 15:04")
	}
	return local.Format("2006-01-02 15:04")
}

// renderMessageTimestamp 渲染消息弱化时间戳并附带完整日期时间 Tooltip。
func renderMessageTimestamp(c *ui.Context, tk *theme.Tokens, t time.Time) {
	label := formatMessageTimeLabel(t, time.Now())
	if label == "" {
		return
	}
	el := display.Text(c, label, display.TextProps{
		FontSize: FontCaption,
	}).TextColor(tk.TextTertiary).FontFeatures("tnum")
	overlay.Tooltip(c, el, t.In(time.Local).Format("2006-01-02 15:04:05"),
		overlay.TooltipProps{Placement: overlay.Top})
}

// renderAssistantMetrics 在轮尾右侧渲染速率与非零缓存命中率，悬停展示 token 明细。
func (app *ChatApp) renderAssistantMetrics(c *ui.Context, tk *theme.Tokens, m *ChatMessageItem) {
	if m == nil || m.Metrics == nil {
		return
	}
	met := m.Metrics
	hasTPS := met.TPSText != "" && met.TPSText != "0.0 tok/s"
	hasCache := met.CacheRateText != "" && met.CacheRateText != "0%"
	if !hasTPS && !hasCache {
		return
	}
	var parts []string
	if hasTPS {
		parts = append(parts, met.TPSText)
	}
	if hasCache {
		parts = append(parts, "缓存 "+met.CacheRateText)
	}
	row := ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
		if hasTPS {
			display.Icon(c, lucide.Zap(), display.IconProps{Size: display.IconInherit}).
				FontSize(FontCaption).TextColor(tk.TextTertiary)
		}
		display.Text(c, strings.Join(parts, " · "), display.TextProps{
			FontSize: FontCaption,
		}).TextColor(tk.TextTertiary).FontFeatures("tnum")
	})
	if met.TotalTokens > 0 || met.InputTokens > 0 || met.OutputTokens > 0 {
		tip := fmt.Sprintf("输入 %s · 缓存 %s · 输出 %s · 总计 %s",
			formatTokens(met.InputTokens),
			formatTokens(met.CachedTokens),
			formatTokens(met.OutputTokens),
			formatTokens(met.TotalTokens))
		overlay.Tooltip(c, row, tip, overlay.TooltipProps{Placement: overlay.Top})
	}
}

// canEditUserMessage 判断用户消息是否可内联编辑：
// 只允许最后一条用户消息，且必须有可截断的会话历史；流式中禁止。
func (app *ChatApp) canEditUserMessage(m *ChatMessageItem) bool {
	if app.isStreamingLocked() || app.CurrentSession == nil || m == nil || m.SourceIndex < 0 {
		return false
	}
	// 允许编辑任意历史用户消息：保存后截断该位置之后的历史并从该轮重新生成
	return m.Role == types.RoleUser
}

// isLatestAssistantTurn 判断 m 是否是列表最后一条消息（即最后一轮）。
func (app *ChatApp) isLatestAssistantTurn(m *ChatMessageItem) bool {
	if app.isStreamingLocked() || len(app.Messages) == 0 {
		return false
	}
	return app.Messages[len(app.Messages)-1] == m
}

// canBranchFromMessage 判断是否可以为 m 创建分支：
// 必须有已落盘的 SourceIndex 和会话存储；流式中禁止。
func (app *ChatApp) canBranchFromMessage(m *ChatMessageItem) bool {
	return !app.isStreamingLocked() && app.CurrentSession != nil && app.SessionStore != nil &&
		m != nil && m.Role == types.RoleAssistant && m.SourceIndex >= 0
}

// cancelMessageEdit 退出内联编辑并丢弃修改。
func (app *ChatApp) cancelMessageEdit(m *ChatMessageItem) {
	if m == nil {
		return
	}
	app.mu.Lock()
	m.Editing = false
	m.EditText = ""
	app.mu.Unlock()
}

// reasoningCard 推理折叠卡。
// 原版用 Brain 图标 + 摘要行 + chevron，内容 max-h 限制；这里用 ui.CollapsibleBase
// 的触发器语义（可键盘 Enter/Space），视觉用 Lobe Block 承载。
func (app *ChatApp) reasoningCard(c *ui.Context, m *ChatMessageItem) {
	app.reasoningCardText(c, m, m.Reasoning)
}

// reasoningCardText 渲染一段思考的折叠卡。
//
// 参数化正文而不是固定读 m.Reasoning：parts 落地后一轮里可能有多段思考，
// 每段各自成卡、各自展开，避免「点开哪一段都看到整轮思考」。
// item 可选传入当前思考段专属的 ReasoningItem；为 nil 时（兼容路径）回退读写 m.ReasoningOpen 与 !m.Done。
func (app *ChatApp) reasoningCardText(c *ui.Context, m *ChatMessageItem, text string, item ...*ReasoningItem) {
	tk := theme.TokensOf(c)

	var reasoning *ReasoningItem
	if len(item) > 0 {
		reasoning = item[0]
	}

	// 展开状态判定：
	// 修复 bug：多段思考必须优先读取各自片段的独立展开态，避免同轮所有思考被 m.ReasoningOpen 联动展开/关闭。
	open := false
	if reasoning != nil {
		open = reasoning.Open
	} else if m != nil {
		open = m.ReasoningOpen
	}

	// 流式状态判定：
	// 修复 bug：思考卡片是否「正在思考」必须按片段自身的流式状态判定。模型一旦开始输出正文或执行工具，
	// 前序思考必定已经结束，即便整轮未结束（!m.Done），思考卡也应退出扫光动画并结算为完成文案。
	streaming := false
	if reasoning != nil {
		streaming = reasoning.Streaming && (m == nil || !m.Done)
	} else if m != nil {
		streaming = !m.Done
	}

	label := "思考 · 持续了几秒"
	if streaming {
		label = "正在思考"
		if reasoning != nil && !reasoning.StartedAt.IsZero() {
			if sec := int(time.Since(reasoning.StartedAt).Seconds()); sec > 0 {
				label = fmt.Sprintf("正在思考 (%d 秒)", sec)
			}
		}
	} else if reasoning != nil && reasoning.Duration >= time.Second {
		sec := int(reasoning.Duration.Round(time.Second).Seconds())
		label = fmt.Sprintf("思考 · 持续了 %d 秒", sec)
	} else if reasoning != nil && reasoning.Duration > 0 {
		label = "思考 · 持续不到 1 秒"
	}

	// 摘要行即折叠触发器：整行可点，含图标 + 文案 + 实时思考摘要 + 右侧 chevron。
	trigger := ui.ButtonBase(c).Row().Gap(8).PaddingX(4).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(label)
	trigger.Children(func() {
		// 进行中不再让图标自转（截图反馈：旋转与整体观感不搭）。
		// 改用原版的渐变扫光：文字本身做一条高亮带循环扫过（docs/ui-reference/
		// 00-design-tokens.md「渐变扫光」；Lobe 的 TextProps.Shiny 即该效果）。
		display.Icon(c, lucide.Brain(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
		display.Text(c, label, display.TextProps{
			Type: display.TextSecondary, FontSize: FontBody, Shiny: streaming,
		})

		// 进行中：标题行右侧带一段实时思考内容，用户不用展开就能看到模型在想什么。
		// 取最新一小段而不是全文，避免标题行被撑成多行。
		if streaming {
			if tail := reasoningTail(text, reasoningInlineMaxRunes); tail != "" {
				display.Text(c, tail, display.TextProps{
					Type: display.TextSecondary, FontSize: FontBody, Rows: 1,
				}).Grow(1).Basis(0).MinWidth(0)
			} else {
				ui.Spacer(c)
			}
		} else {
			ui.Spacer(c)
		}

		chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconSmall})
		// 收起时箭头指向右、展开转向下，与原版 rotate-90 一致。
		if open {
			chevron.Rotate(90)
		}
	})
	if trigger.Clicked() {
		if reasoning != nil {
			reasoning.Open = !reasoning.Open
		} else if m != nil {
			m.ReasoningOpen = !m.ReasoningOpen
		}
	}

	// 展开态：左侧竖线 + 弱色正文，限高滚动（原版 max-h-60 = 240px）。
	if open {
		ui.Row(c).Gap(12).Padding(2, 0, 4, 6).Children(func() {
			ui.Box(c).Width(2).Shrink(0).Background(tk.BorderSecondary)
			ui.Scroll(c).MaxHeight(240).FillWidth().Children(func() {
				displayText := text
				if streaming {
					displayText += " ▊"
				}
				display.Text(c, displayText, display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				}).Selectable()
			})
		})
	}
}

// toolCard 工具调用卡。
// 优先使用专属高保真渲染（待办卡、编辑Diff卡、查阅卡、终端执行卡），其余回退到通用卡片。
func (app *ChatApp) toolCard(c *ui.Context, tool *ToolDisplayItem) {
	if app.renderCustomToolCard(c, tool) {
		return
	}

	tk := theme.TokensOf(c)
	label, tone := toolStatePresentation(tool.State)

	icon := lucide.Terminal()
	var toneIcon *ui.SVG
	// spinning 只对进行中的工具为 true：转动的 loader 才能表达「还在跑」，
	// 静止的圆圈与「已完成」的对勾在截图里几乎看不出区别。
	spinning := false
	switch tool.State {
	case types.ToolStateCompleted:
		toneIcon = lucide.Check()
	case types.ToolStateError:
		toneIcon = lucide.X()
	case types.ToolStatePending, types.ToolStateRunning:
		toneIcon = lucide.LoaderCircle()
		spinning = true
	}
	if toneIcon != nil {
		icon = toneIcon
	}

	// 摘要行：整行可点，切换展开态。
	// Label 用 Expand/Collapse，既给辅助技术一个动作名，也让无头测试能定位（沿用旧版契约）。
	toggleLabel := "Expand"
	if tool.Expanded {
		toggleLabel = "Collapse"
	}
	summary := ui.ButtonBase(c).Row().FillWidth().Gap(8).AlignItems(ui.Center).PaddingX(4).
		Cursor(ui.CursorPointer).Label(toggleLabel)
	iconColor := tk.TextSecondary
	if tool.Expanded {
		iconColor = tk.Text
	}
	summary.Children(func() {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, icon, display.IconProps{Size: display.IconSmall, Spin: spinning}).TextColor(iconColor)
			display.Text(c, tool.ToolName, display.TextProps{FontSize: FontBody, Strong: tool.Expanded, Rows: 1})
			display.Tag(c, label, display.TagProps{Size: theme.Small, Color: tone})
		})
		ui.Spacer(c)

		chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconSmall}).Shrink(0)
		if tool.Expanded {
			chevron.Rotate(90)
		}
	})
	if summary.Clicked() {
		tool.Expanded = !tool.Expanded
	}

	if tool.Expanded && strings.TrimSpace(tool.Output) != "" {
		app.toolOutput(c, tool)
	}
}

// openToolInSidePane 将工具调用的输出直接映射并在 Side Pane 中打开对应的 Tab
func (app *ChatApp) openToolInSidePane(tool *ToolDisplayItem) {
	name := tool.ToolName
	output := tool.Output

	switch {
	case strings.EqualFold(name, "Agent") || strings.EqualFold(name, "Task"):
		// 子代理有专属卡与专属侧栏视图（subagent_side_pane.go）；通用分支会把它
		// 开成 Terminal Tab，报告里的 "$"/error 会被终端渲染器误着色。
		app.OpenSubagentTab(tool)
	case isDiffOutput(output, name):
		app.OpenDiffTab(name, output)
	case isWriteTool(name, output):
		fullPath := parseFilePath(name, tool.Input, output)
		app.openToolFileInSidePane(fullPath, tool)
	case name == "bash" || strings.HasPrefix(output, "$"):
		app.OpenTerminalTab(tool.ToolCallID, name, output, "Completed", 0)
	case looksLikeCode(output):
		app.OpenFileTab(name, output)
	default:
		app.OpenTerminalTab(tool.ToolCallID, name, output, "Output", 0)
	}
}

// toolOutput 工具详情：diff 走现有 DiffView，代码走 Lobe Highlighter，其余用等宽文本块。
func (app *ChatApp) toolOutput(c *ui.Context, tool *ToolDisplayItem) {
	tk := theme.TokensOf(c)
	output := tool.Output

	// 父列已 AlignItems(Stretch)，这里只要不设宽度就会横向吃满；
	// 不要用 Grow(1)/Basis(0) —— 在 Column 里那是纵向伸缩，会把高度压成 0。
	ui.Column(c).Padding(0, 4, 4, 4).Children(func() {
		box := ui.Column(c).Clip().Radius(tk.BorderRadius).
			Border(1, tk.BorderSecondary).Background(tk.FillQuaternary)
		box.Children(func() {
			// 详情顶条操作栏：指示输出
			ui.Row(c).Height(24).PaddingX(8).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
				display.Text(c, "输出", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			})

			switch {
			case isDiffOutput(output, tool.ToolName):
				// diff 不再套 ScrollBoth：coreBox 的子元素按内容宽度布局，
				// 会退化成左侧小窄条。直接挂在 stretch 的 box 下，超出就由父级裁切。
				ui.Column(c).MaxHeight(320).Padding(8, 10).Children(func() {
					components.DiffView(c, output)
				})
			case looksLikeCode(output):
				ui.ScrollBoth(c).MaxHeight(320).Children(func() {
					code.Highlighter(c, output, code.HighlighterProps{FontSize: FontSmall})
				})
			default:
				ui.Column(c).MaxHeight(320).Padding(8, 10).Children(func() {
					display.Text(c, strings.TrimRight(output, "\n"), display.TextProps{FontSize: FontBody, Code: true})
				})
			}
		})
	})
}

// toolStatePresentation 工具状态 → 徽标文案与配色。
// 原版：running 用扫光文字，failed/denied/stopped 各有文案；这里映射到 Lobe Tag 的语义色。
func toolStatePresentation(state types.ToolState) (string, display.TagColor) {
	switch state {
	case types.ToolStatePending:
		return "Pending", display.TagWarning
	case types.ToolStateRunning:
		return "Running", display.TagProcessing
	case types.ToolStateCompleted:
		return "Success", display.TagSuccess
	case types.ToolStateError:
		return "Failed", display.TagError
	default:
		return string(state), display.TagGray
	}
}

// isDiffOutput 判断输出是否为统一 diff（原版按 tool identity 选择 renderer）。
func isDiffOutput(output, toolName string) bool {
	if toolName == "diff" || toolName == "edit" {
		return true
	}
	return strings.Contains(output, "@@ ") || strings.HasPrefix(output, "--- ")
}

// looksLikeCode 粗略判断输出是否为代码，用于选择 Highlighter。
func looksLikeCode(output string) bool {
	for _, marker := range []string{"func ", "package ", "const ", "class ", "def ", "import "} {
		if strings.Contains(output, marker) {
			return true
		}
	}
	return false
}
