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

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/ui/components"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件承担原版会话体（docs/ui-reference/03-conversation.md §5–6）：
//   - 消息列居中限宽，assistant 平铺 Markdown，user 右对齐气泡；
//   - 推理默认收起；
//   - 工具卡按状态显示徽标，详情可折叠。

// conversationScrollPos 是一条会话的阅读进度快照：首行下标 + 是否贴底。
// 只存位置，不存 ListState 本身（后者含未导出指针，复制会共享状态）。
type conversationScrollPos struct {
	row   int
	atEnd bool
}

// messageRowKey 是消息列表行的身份：会话 + 消息 ID。
//
// 只按消息 ID 会在切换会话时与上一会话的行身份相撞（两边 ID 都从 1 开始），
// mygo 会沿用上一个会话的滚动与焦点状态；带上会话 ID 才能让换会话被视为
// 一份全新的行集合。
type messageRowKey struct {
	sessionID string
	msgID     int
}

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

// userBubbleCollapseLines 是用户气泡正文折叠的阈值（视觉行数）。
//
// 用户常常把整段日志/堆栈粘进来发送，若气泡按内容无限长，一条消息就能把
// 整屏消息流挤掉，往回翻上下文时无从下手。超过这个行数时气泡默认只显示
// 前若干行，并给出「展开全部」入口——内容不丢，只是先占少量版面。
//
// 取 12 行：低于它的普通提问（含几段说明、小段代码）完全不受影响，
// 只有真正「贴了一坨输出」的消息才折叠。
const userBubbleCollapseLines = 12

// userBubbleCollapsedLines 是折叠态下显示的行数（约半屏的 1/3）。
const userBubbleCollapsedLines = 8

// userBubbleExpandButtonSize 是折叠态圆形展开按钮的直径。
//
// 同时用作浮层容器的高度：按钮 Absolute 贴在正文底边，容器高度等于直径，
// 保证圆形完整落在正文范围内（不会被父容器裁掉半截）。
const userBubbleExpandButtonSize float32 = 32

// userBubbleTextWidth 是用户气泡正文的排版宽度（减去内边距后的保守值）。
//
// 与气泡本身的 MaxWidth(min(contentWidth*0.85, 576)) 对应：这里取 576 的上限
// 再扣掉左右内边距，用于估算折行数。宽度变窄时实际折行更多，估算会偏保守
// （更早触发折叠），这是可接受的方向。
const userBubbleTextWidth = 576 - 28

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
	tk := themeutil.Of(c)

	// Notice 是「上下文已压缩」这类状态分隔行：不占气泡、不进入模型历史。
	if m.Notice != "" {
		app.renderNoticeRow(c, tk, m.Notice, m.NoticeStatus, contentWidth)
		return
	}

	// 持久化历史里 tool 结果与 system prompt 都不是助手正文。
	// hydrate 已经过滤；这里再兜底一次，避免任何手工构造的消息把它们画出来。
	if m.Role == types.RoleTool || m.Role == types.RoleSystem {
		return
	}

	// 跨会话消息不走用户气泡：右对齐等于宣称「这是我说的话」。
	if m.Role == types.RoleUser && m.Origin != nil {
		app.renderOriginMessageRow(c, tk, m, contentWidth)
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
								Placeholder(locales.ConversationEditPlaceholder()).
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
							display.Text(c, locales.ConversationEditHint(), display.TextProps{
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
						// 菜单里额外提供「在辅助对话中提问」（selection_ask.go）。
						app.selectionAskContainer(c, m, func() {
							app.renderUserMessageText(c, m, tk)
						})
					}
				})

				// 原版 MessageActions：右对齐操作栏（[发送时间] [编辑] [复制]）
				ui.Row(c).AlignItems(ui.Center).Gap(4).Padding(4, 0, 0, 0).Children(func() {
					renderMessageTimestamp(c, tk, m.CreatedAt)

					// 1. 最新一轮的操作：重发与编辑。
					// 能力上任意用户消息都可改，但入口只给最新一轮，避免用户点早期
					// 轮次时误以为只改一句话、实际截掉后面全部对话。
					if app.canEditUserMessage(m) && app.isLatestUserMessage(m) {
						// 重新发送只在本轮已结束（非运行态）时可用：它要重放「已完成的
						// 上一轮」；运行中没有可重试的成品，对齐原版只对已完成轮开放。
						if !app.isStreamingLocked() {
							retryBtn := iconButton(c, lucide.RotateCcw(), iconButtonProps{
								Label: "Retry user message", Tip: locales.ConversationResend(), Size: iconBtnSmall,
							})
							if retryBtn.Clicked() {
								app.retryLastTurn()
							}
						}
						// 编辑在运行中同样可用：改的正是这一刻正在跑的提问，保存时会先停
						// 本轮、收尾落定后再截断重发（见 commitMessageEdit）。
						editBtn := iconButton(c, lucide.Pencil(), iconButtonProps{
							Label: "Edit user message", Tip: locales.ConversationEditMessage(), Size: iconBtnSmall,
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
					overlay.Tooltip(c, copyBtn, map[bool]string{true: locales.ConversationCopied(), false: locales.ConversationCopyMessage()}[copied],
						overlay.TooltipProps{Placement: overlay.Top})
					if copyBtn.Clicked() {
						c.WriteClipboard(m.Text)
						copyBtn.Jump("copied", 1)
						app.StatusMessage = "Copied user message"
					}

					// 3. 删除：从这条用户消息起截断，后续所有消息一并删除，需二次确认。
					// 图标默认与其它操作同色，破坏性由确认框里的危险按钮表达。
					if app.canDeleteMessageFrom(m) {
						delBtn := iconButton(c, lucide.Trash2(), iconButtonProps{
							Label: "Delete message", Tip: locales.ConversationDeleteFromHere(),
							Size: iconBtnSmall,
						})
						if delBtn.Clicked() {
							app.requestDeleteMessage(m)
						}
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
		//
		// 只在两种情况渲染：
		//   - 是本轮最新一条助手消息：后续还没有新轮次，红色现场提示有意义；
		//   - 不是用户主动停止：用户按了停止键不该再看到「本轮执行失败」。
		// 一旦用户继续对话，旧失败轮只保留折叠标题「本轮失败」与折叠区里的
		// 原因摘要，否则红色横幅会一直顶在历史里抢注意力。
		if m.Failed && !m.Stopped && app.isLatestAssistantTurn(m) {
			app.errorCard(c, m, tk)
		}

		// 1–3. 按 parts 渲染：过程折叠为「已工作 N 秒」，最后一段正文常驻。
		// 顺序与折叠边界由 message_parts.go / conversation_parts.go 决定；
		// 没有 Parts 的消息在 renderAssistantParts 内部回退到旧的三段平铺。
		app.renderAssistantParts(c, m)

		// 3.4 模型直出图片：属于回复内容，紧跟正文（对齐 LobeHub 的 imageList 位置）。
		// 不与轮末工具图片汇总混排，也不受「工具图延迟到轮末」的约束。
		app.renderGeneratedImages(c, m, tk)

		// 3.45 正文文件预览卡片：从回复正文反推路径（对齐原版 AssistantPreviewCards）。
		// 语义上属于回复内容，所以排在「本轮文件摘要」之前；后者是工具改动的汇总。
		app.renderPreviewCards(c, m, tk)

		// 3.5 本轮文件摘要：放在最终正文之后、操作栏之前（对齐原版 ConversationFileSummaryPanel）。
		app.renderTurnFileSummary(c, m)

		// 3.6 本轮图片汇总：工具产生的截图/图片集中放在最下面，避免被折叠区藏住。
		app.renderTurnMedia(c, m)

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
// status=started 时在文字前加 spinner：摘要模型调用可能几十秒到几分钟，
// 没有活动指示用户会以为 /compact 没生效。
func (app *ChatApp) renderNoticeRow(c *ui.Context, tk *theme.Tokens, notice, status string, contentWidth float32) {
	ui.Row(c).Width(contentWidth).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Grow(1).Height(1).Background(tk.FillSecondary)
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			if status == string(types.ContextCompactingStarted) || status == string(types.ContextCompactingRetrying) {
				spinner := ui.Spinner(c).Size(12, 12).Shrink(0)
				spinner.TextColor(tk.TextSecondary)
			}
			display.Text(c, notice, display.TextProps{
				Type:     display.TextSecondary,
				FontSize: FontSmall,
				Rows:     2,
			})
		})
		ui.Box(c).Grow(1).Height(1).Background(tk.FillSecondary)
	})
}

// renderUserMessageText 渲染用户气泡正文，超长内容默认折叠。
//
// 用户常把整段日志/堆栈粘进来发送。若不折叠，一条消息就能占掉整屏，
// 来回翻上下文时很难定位。这里按**视觉行数**判断是否超长：
//   - 未超长：原样渲染，与改造前完全一致（普通提问不受任何影响）；
//   - 超长且未展开：只渲染前若干行，其后给「展开全部」；
//   - 展开后：完整正文 + 「收起」。
//
// 不用 ui.Scroll + MaxHeight 截断：那会从视觉行中间切开，底部露出半行字的
// 残影（实测观感很差）。折叠必须落在**行边界**上，所以这里按视觉行预算
// 精确截取文本，渲染层拿到的就是完整行。
func (app *ChatApp) renderUserMessageText(c *ui.Context, m *ChatMessageItem, tk *theme.Tokens) {
	if estimateVisualLines(m.Text, userBubbleTextWidth) <= userBubbleCollapseLines {
		app.renderUserRichText(c, m.Text, tk)
		return
	}

	if !m.TextOpen {
		// 折叠态：正文底部淡出，圆形箭头按钮**浮在正文之上**。
		//
		// 为什么按钮要覆盖而不是另起一行：另起一行会多占约 38px，对「贴了一坨
		// 日志」这种本来就该省空间的消息来说，等于折叠省下的版面又被按钮吃回去。
		// 浮在淡出带上既不增加高度，也天然抓住视线——参考设计就是如此。
		//
		// 淡出用 mygo 原生 MaskLinearGradient（等价 CSS mask-image）：按 alpha
		// 遮罩「已绘制的内容」，不需要知道气泡底色。手写 FillGradient 的版本
		// 正是因为把 tk.FillSecondary 当成底色（与实际合成值不符）而多出一道硬边。
		collapsed := collapseToVisualLines(m.Text, userBubbleCollapsedLines, userBubbleTextWidth)
		ui.Box(c).FillWidth().Children(func() {
			ui.Box(c).FillWidth().MaskLinearGradient(ui.LinearGradient{
				Angle: 180, // 上 → 下
				Stops: []ui.GradientStop{
					{Color: ui.RGB(0, 0, 0), At: 0},
					// 前 40% 完全清晰；末行既要淡出、又要让按钮压得住，所以
					// 淡出带比「另起一行」版本更长（兄弟按钮要盖在淡出的字上）。
					{Color: ui.RGB(0, 0, 0), At: 0.40},
					{Color: ui.Transparent, At: 1},
				},
			}).Children(func() {
				app.renderUserRichText(c, collapsed, tk)
			})
			// Absolute 让按钮脱离文档流叠在正文上：Bottom(0) 贴正文底边，
			// 不占高度。容器与正文同宽，靠 Justify(Center) 让圆钮水平居中。
			ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).Height(userBubbleExpandButtonSize).
				Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				app.renderUserBubbleExpandButton(c, m, tk, len(m.Text))
			})
		})
		return
	}

	app.renderUserRichText(c, m.Text, tk)
	app.renderUserBubbleToggle(c, m, tk, len(m.Text), false)
}

// renderUserRichText 用 ui.RichText 渲染用户正文：`/命令` 紫、`@文件` 蓝，
// 与输入框的高亮同源同色（composerRichSpans），其余文字沿用气泡正文样式。
//
// 不用 display.Text：它是单一样式元素，整段只能一个颜色；RichText 才支持
// 在同一个段落里给 token 上色，并且仍按整段宽度折行。
func (app *ChatApp) renderUserRichText(c *ui.Context, text string, tk *theme.Tokens) {
	if text == "" {
		return
	}
	ui.RichText(c, composerRichSpans(text, tk)...).
		FontSize(app.chatFontSize()).
		TextColor(tk.Text)
}

// renderUserBubbleExpandButton 渲染折叠态底部居中的圆形展开按钮。
//
// 参考设计：一个深色圆形里放向下箭头，浮在渐隐的正文之上。
// 用圆形而不是文字链接：箭头是「还有更多」的通用符号，半径 16 的点击区
// 也比一行小字好点中；气泡本身是右对齐块，按钮居中放在它下方最不打断阅读。
func (app *ChatApp) renderUserBubbleExpandButton(c *ui.Context, m *ChatMessageItem, tk *theme.Tokens, totalChars int) {
	label := locales.ConversationExpandAll(humanizeRunes(totalChars))
	// 尺寸由调用方的浮层容器负责居中与高度；这里只画圆钮本身。
	btn := ui.ButtonBase(c).Size(userBubbleExpandButtonSize, userBubbleExpandButtonSize).
		Radius(userBubbleExpandButtonSize/2).
		Background(tk.FillTertiary).
		Border(1, tk.BorderSecondary).
		AlignItems(ui.Center).Justify(ui.Center).
		Cursor(ui.CursorPointer).Label(label)
	if btn.Hovered() {
		btn.Background(tk.FillSecondary)
	}
	btn.Children(func() {
		display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: 16}).
			TextColor(tk.TextSecondary)
	})
	if btn.Clicked() {
		m.TextOpen = true
	}
}

// renderUserBubbleToggle 渲染「展开全部 / 收起」行。
//
// 文案带总字符数，用户能判断值不值得展开（贴了 8000 字的日志与 200 字的
// 多段说明，处理意愿完全不同）。
func (app *ChatApp) renderUserBubbleToggle(c *ui.Context, m *ChatMessageItem, tk *theme.Tokens, totalChars int, expand bool) {
	label := locales.ConversationExpandAll(humanizeRunes(totalChars))
	if !expand {
		label = locales.ConversationCollapse()
	}
	ui.Row(c).Padding(2, 0, 0, 0).Children(func() {
		trigger := ui.ButtonBase(c).Row().Gap(4).Padding(2, 2, 2, 0).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Label(label)
		textColor := tk.TextSecondary
		iconColor := tk.TextTertiary
		if trigger.Hovered() {
			textColor = tk.Text
			iconColor = tk.Text
		}
		trigger.Children(func() {
			chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconInherit}).
				FontSize(FontSmall).TextColor(iconColor)
			if !expand {
				chevron.Rotate(90)
			}
			display.Text(c, label, display.TextProps{FontSize: FontSmall}).TextColor(textColor)
		})
		if trigger.Clicked() {
			m.TextOpen = expand
		}
	})
}

// collapseToVisualLines 按视觉行预算截取文本，落在完整行边界上。
//
// 返回截取结果与已显示的逻辑行数。单行超长（粘贴压缩后的 JSON 之类）时，
// 会把该行本身截断并补省略号——否则「一行 = 几千字」会让首屏仍然是半屏幕。
func collapseToVisualLines(text string, maxVisualLines int, width float32) string {
	perLine := visualLineCapacity(width)
	logical := strings.Split(text, "\n")
	kept := make([]string, 0, len(logical))
	used := 0
	for _, line := range logical {
		runes := []rune(line)
		need := (len(runes) + perLine - 1) / perLine
		if need < 1 {
			need = 1
		}
		if used+need > maxVisualLines {
			// 这一行放不下：若还有剩余行数且本行超长，截断后放进来。
			if remain := maxVisualLines - used; remain > 0 && len(runes) > remain*perLine {
				kept = append(kept, truncateRunes(line, remain*perLine-1)+"…")
				used = maxVisualLines
			}
			break
		}
		kept = append(kept, line)
		used += need
	}
	if len(kept) == 0 {
		// 极端兜底：预算连一行都放不下时给出首行截断，避免渲染空白。
		kept = append(kept, truncateRunes(logical[0], perLine-1)+"…")
	}
	return strings.Join(kept, "\n")
}

// truncateRunes 按符文截断，避免切在 UTF-8 中间。
func truncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	if n <= 0 {
		return ""
	}
	return string(runes[:n])
}

// visualLineCapacity 估算每行可容纳的字符数（保守值，宁可早折行）。
func visualLineCapacity(width float32) int {
	perLine := int(width / 8)
	if perLine < 20 {
		perLine = 20
	}
	return perLine
}

// estimateVisualLines 估算文本在给定宽度下的视觉行数。
//
// 同时考虑两种溢出：换行符造成的逻辑行，以及单行过长按容器宽度折行。
// 只求量级正确（用于「要不要折叠」的阈值判断），不追求像素级精确。
func estimateVisualLines(text string, width float32) int {
	if text == "" {
		return 0
	}
	perLine := visualLineCapacity(width)
	total := 0
	for _, logical := range strings.Split(text, "\n") {
		if logical == "" {
			total++
			continue
		}
		runes := []rune(logical)
		wrapped := (len(runes) + perLine - 1) / perLine
		if wrapped < 1 {
			wrapped = 1
		}
		total += wrapped
	}
	return total
}

// humanizeRunes 把字符数格式化成易读的短串（1200 → "1.2k"）。
func humanizeRunes(n int) string {
	if n < 1000 {
		return locales.ConversationChars(n)
	}
	return locales.ConversationCharsK(fmt.Sprintf("%.1f", float64(n)/1000))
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
						Cursor(ui.CursorPointer).Label(locales.ConversationPreviewImage(a.Name))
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
					Background(tk.ErrorFillSecondary).Cursor(ui.CursorPointer).Label(locales.ConversationErrorDetails())
				if detail.Hovered() {
					detail.Background(tk.ErrorFill)
				}
				detail.Children(func() {
					display.Text(c, map[bool]string{true: locales.ConversationCollapse(), false: locales.ConversationDetails()}[m.ErrorOpen], display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption,
					})
				})
				if detail.Clicked() {
					m.ErrorOpen = !m.ErrorOpen
				}
			}
			if m.ErrorDetail != "" {
				copyErr := ui.ButtonBase(c).Height(22).Padding(0, 8).Radius(tk.BorderRadiusSM).
					Background(tk.ErrorFillSecondary).Cursor(ui.CursorPointer).Label(locales.ConversationCopyErrorDetails())
				if copyErr.Hovered() {
					copyErr.Background(tk.ErrorFill)
				}
				copyErr.Children(func() {
					display.Text(c, locales.ConversationCopy(), display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption,
					})
				})
				if copyErr.Clicked() {
					c.WriteClipboard(errorCopyText(m))
					app.StatusMessage = "Copied error details to clipboard"
				}
			}
			if m.ErrorRetryable && app.isLatestAssistantTurn(m) {
				retry := action.Button(c, locales.ConversationRetry(), action.ButtonProps{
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
		builder.WriteString(locales.ConversationHTTPStatus())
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
	statusText := locales.ConversationTurnDone()
	icon := lucide.Check()
	// spinning 只有「还没跑完」时为 true：Lobe 的 Icon.Spin 用 Loop 动画驱动，
	// 静态图标（旧实现）看起来像卡住的圆圈，用户误判为界面没响应。
	spinning := false
	if m.Failed {
		statusText = locales.ConversationTurnFailed()
		icon = lucide.CircleAlert()
	} else if !m.Done {
		statusText = locales.ConversationThinkingWorking()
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
	tk := themeutil.Of(c)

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
		overlay.Tooltip(c, copyBtn, map[bool]string{true: locales.ConversationCopied(), false: locales.ConversationCopyTurn()}[copied],
			overlay.TooltipProps{Placement: overlay.Top})
		if copyBtn.Clicked() {
			c.WriteClipboard(m.Text)
			copyBtn.Jump("copied", 1)
			app.StatusMessage = "Copied response to clipboard"
		}

		// 2. 分享为图片：把本轮回复按分享版式离屏重绘成 PNG。
		// 放在重新生成之前：它是「对外」的动作，比「再跑一遍」更常用。
		shareBtn := iconButton(c, lucide.Share(), iconButtonProps{
			Label: "Share as image", Tip: locales.ConversationShareImage(), Size: iconBtnMiddle,
		})
		if shareBtn.Clicked() {
			app.openShareImageModal(m)
		}

		// 3. 重新生成：只在最后一轮显示，避免误删后面的对话。
		if app.isLatestAssistantTurn(m) {
			retryBtn := iconButton(c, lucide.RotateCcw(), iconButtonProps{
				Label: "Retry", Tip: locales.ConversationRegenerate(), Size: iconBtnMiddle,
			})
			if retryBtn.Clicked() {
				app.retryLastTurn()
			}
		}

		// 4. 分支：复制 fork 点及之前的全部历史到新会话；最后一条等价于复制整个会话。
		// 归属 Git 项目时按钮变成下拉：在当前目录分叉 / 在新 worktree 中分叉（对齐原版）。
		if app.canBranchFromMessage(m) {
			branchBtn := iconButton(c, lucide.GitFork(), iconButtonProps{
				Label: "Branch to new chat", Tip: locales.ConversationBranchToNewChat(), Size: iconBtnMiddle,
			})
			if branchBtn.Clicked() {
				app.toggleMessageBranchMenu(m)
			}
			if app.MessageBranchMenuMsgID == m.ID && app.MessageBranchMenuOpen {
				app.renderMessageBranchMenu(c, tk, branchBtn, m)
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
		return locales.ConversationYesterdayAt(local.Format("15:04"))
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

// renderAssistantMetrics 在轮尾右侧渲染速率、缓存命中率与首字时间，悬停展示 token 明细。
func (app *ChatApp) renderAssistantMetrics(c *ui.Context, tk *theme.Tokens, m *ChatMessageItem) {
	if m == nil || m.Metrics == nil {
		return
	}
	met := m.Metrics
	hasTPS := met.TPSText != "" && met.TPSText != "0.0 tok/s"
	hasCache := met.CacheRateText != "" && met.CacheRateText != "0%"
	// 首字时间只在采集到时展示：第一步只出工具调用的轮次没有可信数字，
	// 显示 0s 会让用户以为模型瞬间出字。
	hasTTFT := met.TTFTText != ""
	if !hasTPS && !hasCache && !hasTTFT {
		return
	}
	var parts []string
	if hasTPS {
		parts = append(parts, met.TPSText)
	}
	if hasCache {
		parts = append(parts, locales.ConversationCache()+met.CacheRateText)
	}
	if hasTTFT {
		parts = append(parts, locales.ConversationTTFT()+met.TTFTText)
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
		// tooltip 拆分缓存读/写：只看百分比无法判断缓存是否在工作——
		// 刚写完缓存的那一轮命中率天然很低，读:写比值才是有效的诊断信号
		// （Claude Code 的 /usage 也把这两项分开显示）。
		cachePart := locales.ConversationCache() + formatTokens(met.CachedTokens)
		if met.CacheWriteTokens > 0 {
			cachePart = locales.ConversationCacheReadWrite(formatTokens(met.CachedTokens), formatTokens(met.CacheWriteTokens))
		}
		tip := locales.ConversationUsageTip(formatTokens(met.InputTokens), cachePart, formatTokens(met.OutputTokens), formatTokens(met.TotalTokens))
		overlay.Tooltip(c, row, tip, overlay.TooltipProps{Placement: overlay.Top})
	}
}

// canEditUserMessage 判断用户消息是否具备内联编辑能力：
// 任意用户消息都支持——保存后从该条截断后续历史并重新生成。
// 注意这只是「能力」，UI 入口只画在最新一轮（见 isLatestUserMessage）：
// 早期轮次也允许改，但点下去会截掉后面全部对话，入口常驻容易误触。
//
// 这里**不**再按「当前会话是否在跑」整轮关闭（对齐原版 ZCode）：运行中最新那条
// 用户提问尚未落盘（transcriptIndexOf < 0），但用户应能像原版一样直接改它——
// 保存时先停当前轮、收尾落定后再截断重发（见 commitMessageEdit）。因此额外放行
// 「正在执行、且这条是落盘历史里定位不到的最新提问」的这条消息。
func (app *ChatApp) canEditUserMessage(m *ChatMessageItem) bool {
	if app.CurrentSession == nil || m == nil {
		return false
	}
	// 伙伴派来 / 任务回报的消息不是用户敲的：改它等于替别人重写请求，
	// 而且「改完重新生成」对别人的话没有意义（origin spec §5.1 第 4 条）。
	if m.Origin != nil {
		return false
	}
	if m.Role != types.RoleUser {
		return false
	}
	// 已落盘（历史里能按 ID 定位）：正常可编辑。
	if app.transcriptIndexOf(m) >= 0 {
		return true
	}
	// 未落盘：只有当它正是本轮运行中那条提问时才允许——保存时会先停本轮，
	// 收尾把这条提问写进历史后再截断重发。
	return app.isStreamingLocked() && app.isLatestUserMessage(m)
}

// isLatestUserMessage 判断 m 是否当前会话最后一条用户消息。
// UI 线程读取对话列表，调用方无需持锁；消息行渲染时用它给编辑入口收口。
func (app *ChatApp) isLatestUserMessage(m *ChatMessageItem) bool {
	for i := len(app.Messages) - 1; i >= 0; i-- {
		if app.Messages[i].Role == types.RoleUser {
			return app.Messages[i] == m
		}
	}
	return false
}

// isLatestAssistantTurn 判断 m 是否是列表最后一条消息（即最后一轮）。
func (app *ChatApp) isLatestAssistantTurn(m *ChatMessageItem) bool {
	if app.isStreamingLocked() || len(app.Messages) == 0 {
		return false
	}
	return app.Messages[len(app.Messages)-1] == m
}

// canBranchFromMessage 判断是否可以为 m 创建分支：必须有已落盘的会话历史。
//
// 这里**不**再按「当前会话是否在跑」整轮关闭（对齐原版 ZCode）：原版的会话锁
// 只挡「正在压缩 / 草稿」，行级再要求目标轮已 complete。运行中正在生成的那一轮
// 尚未落盘（transcriptIndexOf < 0），天然拿不到分支入口；已跑完的历史轮则允许
// 在别的轮继续执行时分支——用户不必为了复制一段已完成对话先停下手上的任务。
func (app *ChatApp) canBranchFromMessage(m *ChatMessageItem) bool {
	return app.CurrentSession != nil && app.SessionStore != nil &&
		m != nil && m.Role == types.RoleAssistant && app.transcriptIndexOf(m) >= 0
}

// toggleMessageBranchMenu 打开/关闭某条 assistant 消息的「分支」下拉。
//
// 打开时探测一次「能否在新 worktree 中分叉」：会话必须归属一个 Git 项目。
// 探测放在点击时而不是每帧：消息操作栏每轮都会重建，每帧跑 git 会拖慢长会话。
func (app *ChatApp) toggleMessageBranchMenu(m *ChatMessageItem) {
	if m == nil {
		return
	}
	if app.MessageBranchMenuMsgID == m.ID && app.MessageBranchMenuOpen {
		app.MessageBranchMenuOpen = false
		app.MessageBranchMenuMsgID = 0
		return
	}
	app.MessageBranchMenuMsgID = m.ID
	app.MessageBranchMenuOpen = true
	app.MessageBranchWorktreeAvailable = app.canForkToWorktree()
}

// canForkToWorktree 报告当前会话能否「在新 worktree 中分叉」：必须归属 Git 项目。
func (app *ChatApp) canForkToWorktree() bool {
	app.mu.Lock()
	sess := app.CurrentSession
	app.mu.Unlock()
	if sess == nil {
		return false
	}
	return canUseWorktreeFor(app.projectPathForSession(sessionMetaOf(sess)))
}

// renderMessageBranchMenu 渲染「分支」下拉：在当前目录分叉 / 在新 worktree 中分叉。
//
// 形态对齐原版 ForkDestinationMenu：父任务已在 worktree 中时第一项文案改为
// 「在当前 worktree 分叉」；第二项在非 Git 项目里禁用。
func (app *ChatApp) renderMessageBranchMenu(c *ui.Context, tk *theme.Tokens, anchor ui.Element, m *ChatMessageItem) {
	ui.PopoverBase(c, anchor, &app.MessageBranchMenuOpen, func(panel ui.Element) {
		panel.AttachTo(anchor, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(6, 0, 0, 0).
			Width(240).Padding(4).Gap(2).Radius(tk.BorderRadius).
			Background(tk.BgElevated).Border(1, tk.BorderSecondary)
		tk.Elevate(panel, theme.BoxShadowSecondary)
		panel.Children(func() {
			hereLabel := locales.MessageActionForkHere()
			if app.currentSessionInWorktree() {
				hereLabel = locales.MessageActionForkHereWorktree()
			}
			if menuRow(c, ui.ButtonBase(c), tk, hereLabel, lucide.GitFork(), "", false) {
				app.MessageBranchMenuOpen = false
				app.MessageBranchMenuMsgID = 0
				app.BranchFromMessage(m)
			}
			toWorktree := ui.ButtonBase(c)
			if !app.MessageBranchWorktreeAvailable {
				toWorktree.Disabled(true)
			}
			if menuRow(c, toWorktree, tk, locales.MessageActionForkToWorktree(), lucide.FolderGit2(), "", false) {
				app.MessageBranchMenuOpen = false
				app.MessageBranchMenuMsgID = 0
				app.BranchToWorktree(m)
			}
		})
	})
}

// currentSessionInWorktree 报告当前会话是否运行在受管 worktree 中。
func (app *ChatApp) currentSessionInWorktree() bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.currentWorktreeRootLocked() != ""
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

// cancelAllMessageEditsLocked 收起所有内联编辑态（调用方持 app.mu）。
//
// 从底部输入框发送新消息意味着用户已经放弃正在编辑的草稿；
// 不收起的话，那条消息的气泡会一直停在编辑态（用户反馈：
// 点了编辑后直接在下方的输入框发送，上面的编辑框没有恢复）。
func (app *ChatApp) cancelAllMessageEditsLocked() {
	for _, m := range app.Messages {
		if m == nil || !m.Editing {
			continue
		}
		m.Editing = false
		m.EditText = ""
	}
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
	tk := themeutil.Of(c)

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

	label := locales.ConversationThinkingFewSeconds()
	if streaming {
		label = locales.ConversationThinking()
		if reasoning != nil && !reasoning.StartedAt.IsZero() {
			if sec := int(time.Since(reasoning.StartedAt).Seconds()); sec > 0 {
				label = locales.ConversationThinkingSeconds(sec)
			}
		}
	} else if reasoning != nil && reasoning.Duration >= time.Second {
		sec := int(reasoning.Duration.Round(time.Second).Seconds())
		label = locales.ConversationThoughtSeconds(sec)
	} else if reasoning != nil && reasoning.Duration > 0 {
		label = locales.ConversationThoughtUnderSecond()
	}

	// 摘要行即折叠触发器：整行可点，含图标 + 文案 + 实时思考摘要 + 右侧 chevron。
	var progress float32
	trigger := workRowAnimated(c, tk, label, false, open, func(p float32) {
		progress = p
		// 进行中不再让图标自转（截图反馈：旋转与整体观感不搭）。
		// 改用原版的渐变扫光：文字本身做一条高亮带循环扫过（docs/ui-reference/
		// 00-design-tokens.md「渐变扫光」；Lobe 的 TextProps.Shiny 即该效果）。
		display.Icon(c, lucide.Brain(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
		display.Text(c, label, display.TextProps{
			Type: display.TextSecondary, FontSize: app.workFontSize(), Shiny: streaming,
		})

		// 进行中：标题行右侧带一段实时思考内容，用户不用展开就能看到模型在想什么。
		// 取最新一小段而不是全文，避免标题行被撑成多行。
		if streaming {
			if tail := reasoningTail(text, reasoningInlineMaxRunes); tail != "" {
				display.Text(c, tail, display.TextProps{
					Type: display.TextSecondary, FontSize: app.workFontSize(), Rows: 1,
				}).Grow(1).Basis(0).MinWidth(0)
			} else {
				ui.Spacer(c)
			}
		} else {
			ui.Spacer(c)
		}

		workTrailing(c, func() {
			// 收起时箭头指向右、展开转向下，与原版 rotate-90 一致；
			// 角度取自展开进度，与正文裁高同速。
			workChevronAt(c, tk, 90*p)
		})
	})
	if trigger.Clicked() {
		if reasoning != nil {
			reasoning.Open = !reasoning.Open
		} else if m != nil {
			m.ReasoningOpen = !m.ReasoningOpen
		}
	}

	// 展开态：左侧竖线 + 弱色正文，限高滚动（原版 max-h-60 = 240px）。
	// 与折叠区一致用裁高动画；竖线改用 FillSecondary，BorderSecondary 在
	// 深色背景上几乎不可见。
	collapsiblePanel(c, open, progress, func() {
		ui.Row(c).Gap(12).Padding(2, 0, 4, 6).Children(func() {
			ui.Box(c).Width(2).Shrink(0).AlignSelf(ui.Stretch).Background(tk.FillSecondary)
			ui.Scroll(c).MaxHeight(240).FillWidth().Children(func() {
				displayText := text
				if streaming {
					displayText += " ▊"
				}
				display.Text(c, displayText, display.TextProps{
					Type: display.TextSecondary, FontSize: app.workFontSize(),
				}).Selectable()
			})
		})
	})
}

// toolCard 工具调用卡。
// 优先使用专属高保真渲染（待办卡、编辑Diff卡、查阅卡、终端执行卡），其余回退到通用卡片。
func (app *ChatApp) toolCard(c *ui.Context, tool *ToolDisplayItem) {
	if app.renderCustomToolCard(c, tool) {
		return
	}

	tk := themeutil.Of(c)
	// 单条摘要行对齐原版 4.0：「已执行/已探索/已修改 + 标题」。
	// 标题优先取 description，其次命令/路径/查询；状态由动作词表达，
	// 不再额外挂一个英文 Tag（Pending/Running/Success 对用户没有信息量）。
	action := toolActionLabel(tool)
	title := toolSummaryTitle(tool)
	actionColor := tk.TextSecondary
	switch tool.State {
	case types.ToolStatePending, types.ToolStateRunning:
		actionColor = tk.TextTertiary
	case types.ToolStateError:
		actionColor = tk.ErrorText
	}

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
	summary := workRow(c, tk, toggleLabel, false, func() {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, icon, display.IconProps{Size: display.IconSmall, Spin: spinning}).TextColor(tk.TextSecondary)
			display.Text(c, action, display.TextProps{FontSize: app.workFontSize(), Rows: 1, Shiny: spinning}).TextColor(actionColor)
		})
		ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
			app.workRowTitle(c, tk, title, tool.Expanded)
		})

		workTrailing(c, func() {
			workChevron(c, tk, tool.Expanded)
		})
	})
	if summary.Clicked() {
		tool.Expanded = !tool.Expanded
	}

	// 产物行：收起态也展示，截图是这次调用最直观的证据。
	if len(tool.Artifacts) > 0 {
		app.renderToolArtifacts(c, tool)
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
	tk := themeutil.Of(c)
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
				display.Text(c, locales.ConversationOutput(), display.TextProps{Type: display.TextSecondary, FontSize: app.workMetaFontSize()})
			})

			switch {
			case isDiffOutput(output, tool.ToolName):
				// 只做纵向滚动：diff 行宽由内容决定，套 ScrollBoth 会让
				// coreBox 的子元素按内容宽度布局，退化成左侧小窄条（旧问题）。
				ui.Scroll(c).Vertical().MaxHeight(320).FillWidth().Children(func() {
					ui.Column(c).Padding(8, 10).Children(func() {
						components.DiffView(c, output)
					})
				})
			case looksLikeCode(output):
				ui.ScrollBoth(c).MaxHeight(320).Children(func() {
					code.Highlighter(c, output, code.HighlighterProps{FontSize: app.codeFontSize()})
				})
			default:
				// 纯文本（MCP 输出、长日志等）必须用滚动容器，不能只靠
				// MaxHeight 裁切：裸 Column + MaxHeight 只是把超出部分裁掉，
				// 滚轮完全无效。用户反馈「个别 MCP 能滚、个别不行」，正是因为
				// 只有命中 looksLikeCode 的输出才走了 ScrollBoth。
				ui.Scroll(c).Vertical().MaxHeight(320).FillWidth().Children(func() {
					ui.Column(c).Padding(8, 10).Children(func() {
						display.Text(c, strings.TrimRight(output, "\n"), display.TextProps{FontSize: app.workFontSize(), Code: true}).Selectable()
					})
				})
			}
		})
	})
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
