package ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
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

// 消息列宽度常量，取自原版 conversationLayout.ts：
// 草稿/空态 672px（max-w-2xl）；≥864px 时容器宽减 96px 上限 896；≥1280px 减 384px 上限 1152。
const (
	conversationDraftWidth   float32 = 672
	conversationWideBreakpt  float32 = 864
	conversationWiderBreakpt float32 = 1280
	conversationWideInset    float32 = 96
	conversationWiderInset   float32 = 384
	conversationWideMax      float32 = 896
	conversationWiderMax     float32 = 1152
)

// conversationContentWidth 换算当前消息列宽度。
// mygo 没有 CSS 容器查询，只能按窗口宽度取近似：窗口宽度减去侧栏占位后
// 就是会话列宽度，与原版 @container 的判定阈值等价。
func conversationContentWidth(c *ui.Context, sidebarWidth float32) float32 {
	w, _ := c.Size()
	return conversationContentWidthOf(w, sidebarWidth)
}

// conversationContentWidthOf 是纯函数版本，便于测试；
// 对应原版 conversationLayout.ts 的三档：全宽 / 减 96 上限 896 / 减 384 上限 1152。
func conversationContentWidthOf(windowWidth, sidebarWidth float32) float32 {
	column := windowWidth - sidebarWidth
	switch {
	case column >= conversationWiderBreakpt:
		return min(column-conversationWiderInset, conversationWiderMax)
	case column >= conversationWideBreakpt:
		return min(column-conversationWideInset, conversationWideMax)
	default:
		return column
	}
}

// renderConversationRow 渲染单条消息。
// user 右对齐气泡；assistant 平铺（推理卡 → 工具卡 → Markdown 正文）。
// 聚合轮次上下文：isFirstAssistant 控制是否在轮次首输出 TurnHeader，isLastAssistant 控制是否在轮次尾输出操作栏。
func (app *ChatApp) renderConversationRow(c *ui.Context, m *ChatMessageItem, contentWidth float32, isFirstAssistant, isLastAssistant bool) {
	tk := theme.TokensOf(c)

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
					ui.Column(c).Width(editWidth).AlignItems(ui.Stretch).Children(func() {
						ui.Column(c).Padding(10, 12).Radius(12, 2, 12, 12).
							Background(tk.FillSecondary).Children(func() {
							in := ui.TextArea(c, &m.EditText).Lines(1, 8).FocusRing(false).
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

						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(4, 0, 0, 0).Children(func() {
							display.Text(c, "保存后将重新生成本轮回复", display.TextProps{
								Type: display.TextSecondary, FontSize: FontCaption,
							})
							ui.Spacer(c)
							cancel := ui.Button(c, "取消").Height(26).Label("Cancel edit")
							if cancel.Clicked() {
								app.cancelMessageEdit(m)
							}
							save := ui.PrimaryButton(c, "保存并重新生成").Height(26).Label("Save and regenerate")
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
						display.Text(c, m.Text, display.TextProps{FontSize: app.chatFontSize()})
					}
				})

				// 原版 MessageActions：操作栏（编辑按钮、复制按钮）
				ui.Row(c).Gap(6).Padding(4, 0, 0, 0).Children(func() {
					// 1. 编辑按钮：只允许最后一条用户消息，且必须有对应的会话历史。
					if app.canEditUserMessage(m) {
						editBtn := ui.ButtonBase(c).Size(20, 20).Radius(4).
							AlignItems(ui.Center).Justify(ui.Center).
							Cursor(ui.CursorPointer).Label("Edit user message")
						editBtn.Children(func() {
							display.Icon(c, lucide.Pencil(), display.IconProps{Size: display.IconSmall}).
								TextColor(tk.TextTertiary)
						})
						if editBtn.Clicked() {
							m.Editing = true
							m.EditText = m.Text
							app.StatusMessage = "Editing message"
						}
						overlay.Tooltip(c, editBtn, "编辑这条消息", overlay.TooltipProps{Placement: overlay.Top})
					}

					// 2. 复制按钮：点击复制到剪贴板；1.2s 内显示勾选反馈。
					copyBtn := ui.ButtonBase(c).Size(20, 20).Radius(4).
						AlignItems(ui.Center).Justify(ui.Center).
						Cursor(ui.CursorPointer).Label("Copy user message")
					copied := copyBtn.AnimateTo("copied", 0, ui.Animation{Duration: 1200 * time.Millisecond}) > 0
					if copyBtn.Clicked() {
						c.WriteClipboard(m.Text)
						copyBtn.Jump("copied", 1)
						app.StatusMessage = "Copied user message"
					}
					copyIcon, copyTip := lucide.Copy(), "复制这条消息"
					if copied {
						copyIcon, copyTip = lucide.Check(), "已复制"
					}
					copyBtn.Children(func() {
						display.Icon(c, copyIcon, display.IconProps{Size: display.IconSmall}).
							TextColor(tk.TextTertiary)
					})
					overlay.Tooltip(c, copyBtn, copyTip, overlay.TooltipProps{Placement: overlay.Top})
				})
			})
		})
		return
	}

	// 外层 Row 里子元素按内容宽度收缩，MaxWidth 只能封顶不能撑开；
	// 用 Width 固定成换算出的消息列宽度。AlignItems(Stretch) 让子块横向吃满，
	// 否则工具详情 / diff 只会按内容收缩成窄条（Grow 在 Column 里是纵向的，不能用）。
	ui.Column(c).Width(contentWidth).AlignItems(ui.Stretch).Gap(12).Children(func() {
		// 0. 轮次工作状态横条 (Turn Header)：只在本轮首个 Assistant 消息顶端渲染一次
		if isFirstAssistant {
			app.turnHeader(c, m)
		}

		// 0.1 失败卡片：模型/网络错误以结构化卡片呈现，并给出重试入口。
		if m.Failed {
			app.errorCard(c, m, tk)
		}

		// 1. 推理卡：默认收起（原版 reasoning 默认折叠），流式期间也不自动展开。
		if strings.TrimSpace(m.Reasoning) != "" {
			app.reasoningCard(c, m)
		}

		// 2. 工具调用卡片
		for _, tool := range m.Tools {
			app.toolCard(c, tool)
		}

		// 3. 正文：MyGo Markdown（支持代码主题、长行换行与逐字 Reveal）。
		if strings.TrimSpace(m.Text) != "" {
			// 只有真正流式中的轮次走 Stream（逐字淡入）；历史加载保持静态。
			app.renderMarkdown(c, m.Text, m.Done || !app.IsStreaming)
		}

		// 4. 轮尾操作栏：只在本轮整个 Assistant 响应结束（末尾）且 Done 时渲染一次
		if isLastAssistant && m.Done {
			app.assistantMessageActions(c, m)
		}
	})
}

// renderUserMessageAttachments 在用户气泡内渲染历史附件：
// 图片显示缩略图，文本/二进制显示文件名与大小。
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
					ui.Image(c, bmp).Size(132, 132).Radius(8)
					continue
				}
			}
			ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(4, 8).Radius(6).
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
func (app *ChatApp) errorCard(c *ui.Context, m *ChatMessageItem, tk *theme.Tokens) {
	ui.Column(c).FillWidth().Padding(10, 12).Radius(10).Gap(6).
		Background(tk.ErrorBg).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.CircleAlert(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.Error)
			display.Text(c, m.ErrorTitle, display.TextProps{FontSize: FontBody, Strong: true}).
				TextColor(tk.Error)
			ui.Spacer(c)
			if m.ErrorDetail != "" {
				detail := ui.ButtonBase(c).Height(22).Padding(0, 8).Radius(6).
					Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label("错误详情")
				detail.Children(func() {
					display.Text(c, map[bool]string{true: "收起", false: "详情"}[m.ErrorOpen], display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption,
					})
				})
				if detail.Clicked() {
					m.ErrorOpen = !m.ErrorOpen
				}
			}
			if m.ErrorRetryable && app.isLatestAssistantTurn(m) {
				retry := ui.PrimaryButton(c, "重试").Height(24).Label("Retry error")
				if retry.Clicked() {
					app.retryLastTurn()
				}
			}
		})
		if m.ErrorOpen && m.ErrorDetail != "" {
			display.Text(c, m.ErrorDetail, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		}
	})
}

// turnHeader 渲染助手消息轮次耗时与状态行
func (app *ChatApp) turnHeader(c *ui.Context, m *ChatMessageItem) {
	statusText := "已完成本轮工作"
	icon := lucide.Check()
	if m.Failed {
		statusText = "本轮执行失败"
		icon = lucide.CircleAlert()
	} else if !m.Done {
		statusText = "正在思考并执行任务…"
		icon = lucide.LoaderCircle()
	}

	ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(0, 0, 2, 0).Children(func() {
		display.Icon(c, icon, display.IconProps{Size: display.IconSmall})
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
	tk := theme.TokensOf(c)

	// 纯失败的轮次没有正文可复制，错误卡片里已经提供重试入口，不再重复操作栏。
	if m.Failed && strings.TrimSpace(m.Text) == "" {
		return
	}

	ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(4, 0, 0, 0).Children(func() {
		// 1. 复制：复制整轮 assistant 文本（hydrate 后 m.Text 已合并本轮所有步骤的旁白与最终答复）。
		copyBtn := ui.ButtonBase(c).Size(24, 24).Radius(4).
			Background(tk.FillQuaternary).Cursor(ui.CursorPointer).
			AlignItems(ui.Center).Justify(ui.Center).
			Label("Copy response")
		copied := copyBtn.AnimateTo("copied", 0, ui.Animation{Duration: 1200 * time.Millisecond}) > 0
		if copyBtn.Clicked() {
			c.WriteClipboard(m.Text)
			copyBtn.Jump("copied", 1)
			app.StatusMessage = "Copied response to clipboard"
		}
		copyIcon, copyTip := lucide.Copy(), "复制本轮回复"
		if copied {
			copyIcon, copyTip = lucide.Check(), "已复制"
		}
		copyBtn.Children(func() {
			display.Icon(c, copyIcon, display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
		})
		overlay.Tooltip(c, copyBtn, copyTip, overlay.TooltipProps{Placement: overlay.Top})

		// 2. 重新生成：只在最后一轮显示，避免误删后面的对话。
		if app.isLatestAssistantTurn(m) {
			retryBtn := ui.ButtonBase(c).Size(24, 24).Radius(4).
				Background(tk.FillQuaternary).Cursor(ui.CursorPointer).
				AlignItems(ui.Center).Justify(ui.Center).
				Label("Retry")
			retryBtn.Children(func() {
				display.Icon(c, lucide.RotateCcw(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextTertiary)
			})
			if retryBtn.Clicked() {
				app.retryLastTurn()
			}
			overlay.Tooltip(c, retryBtn, "重新生成本轮回复", overlay.TooltipProps{Placement: overlay.Top})
		}

		// 3. 分支：复制 fork 点及之前的全部历史到新会话；最后一条等价于复制整个会话。
		if app.canBranchFromMessage(m) {
			branchBtn := ui.ButtonBase(c).Size(24, 24).Radius(4).
				Background(tk.FillQuaternary).Cursor(ui.CursorPointer).
				AlignItems(ui.Center).Justify(ui.Center).
				Label("Branch to new chat")
			branchBtn.Children(func() {
				display.Icon(c, lucide.GitFork(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextTertiary)
			})
			if branchBtn.Clicked() {
				app.BranchFromMessage(m)
			}
			overlay.Tooltip(c, branchBtn, "分支到新聊天", overlay.TooltipProps{Placement: overlay.Top})
		}
	})
}

// canEditUserMessage 判断用户消息是否可内联编辑：
// 只允许最后一条用户消息，且必须有可截断的会话历史；流式中禁止。
func (app *ChatApp) canEditUserMessage(m *ChatMessageItem) bool {
	if app.IsStreaming || app.CurrentSession == nil || m == nil || m.SourceIndex < 0 {
		return false
	}
	for i := len(app.Messages) - 1; i >= 0; i-- {
		if app.Messages[i].Role == types.RoleUser {
			return app.Messages[i] == m
		}
	}
	return false
}

// isLatestAssistantTurn 判断 m 是否是列表最后一条消息（即最后一轮）。
func (app *ChatApp) isLatestAssistantTurn(m *ChatMessageItem) bool {
	if app.IsStreaming || len(app.Messages) == 0 {
		return false
	}
	return app.Messages[len(app.Messages)-1] == m
}

// canBranchFromMessage 判断是否可以为 m 创建分支：
// 必须有已落盘的 SourceIndex 和会话存储；流式中禁止。
func (app *ChatApp) canBranchFromMessage(m *ChatMessageItem) bool {
	return !app.IsStreaming && app.CurrentSession != nil && app.SessionStore != nil &&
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
	tk := theme.TokensOf(c)
	label := "思考 · 持续了几秒"
	if !m.Done {
		label = "正在思考…"
	}

	// 摘要行即折叠触发器：整行可点，含图标 + 文案 + 右侧 chevron。
	trigger := ui.ButtonBase(c).Row().Gap(8).PaddingX(4).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(label)
	trigger.Children(func() {
		display.Icon(c, lucide.Brain(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
		display.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		ui.Spacer(c)
		chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconSmall})
		// 收起时箭头指向右、展开转向下，与原版 rotate-90 一致。
		if m.ReasoningOpen {
			chevron.Rotate(90)
		}
	})
	if trigger.Clicked() {
		m.ReasoningOpen = !m.ReasoningOpen
	}

	// 展开态：左侧竖线 + 弱色正文，限高滚动（原版 max-h-60 = 240px）。
	if m.ReasoningOpen {
		ui.Row(c).Gap(12).Padding(2, 0, 4, 6).Children(func() {
			ui.Box(c).Width(2).Shrink(0).Background(tk.BorderSecondary)
			ui.Scroll(c).MaxHeight(240).Children(func() {
				display.Text(c, m.Reasoning, display.TextProps{
					Type: display.TextSecondary, FontSize: FontBody,
				})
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
	switch tool.State {
	case types.ToolStateCompleted:
		toneIcon = lucide.Check()
	case types.ToolStateError:
		toneIcon = lucide.X()
	case types.ToolStatePending, types.ToolStateRunning:
		toneIcon = lucide.LoaderCircle()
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
	summary := ui.ButtonBase(c).Row().Gap(8).AlignItems(ui.Center).PaddingX(4).
		Cursor(ui.CursorPointer).Label(toggleLabel)
	iconColor := tk.TextSecondary
	if tool.Expanded {
		iconColor = tk.Text
	}
	summary.Children(func() {
		display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).TextColor(iconColor)
		display.Text(c, tool.ToolName, display.TextProps{FontSize: FontBody, Strong: tool.Expanded})
		display.Tag(c, label, display.TagProps{Size: theme.Small, Color: tone})
		ui.Spacer(c)

		// 在右侧面板中打开检视
		paneBtn := ui.ButtonBase(c).Size(22, 22).Radius(4).
			AlignItems(ui.Center).Justify(ui.Center).
			Cursor(ui.CursorPointer).Label("在右侧面板打开")
		paneBtn.Children(func() {
			display.Icon(c, lucide.PanelRightOpen(), display.IconProps{Size: 12}).
				TextColor(tk.TextTertiary)
		})
		if paneBtn.Clicked() {
			app.openToolInSidePane(tool)
		}

		chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconSmall})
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
	case isDiffOutput(output, name):
		app.OpenDiffTab(name, output)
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
			// 详情顶条操作栏：指示类型 + 在侧栏全屏查看
			ui.Row(c).Height(28).PaddingX(8).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
				display.Text(c, "输出预览", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
				ui.Spacer(c)
				popBtn := ui.ButtonBase(c).Height(20).PaddingX(6).Radius(3).
					Background(tk.FillSecondary).AlignItems(ui.Center).Justify(ui.Center).
					Cursor(ui.CursorPointer).Label("在右侧面板打开")
				popBtn.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
						display.Icon(c, lucide.PanelRightOpen(), display.IconProps{Size: 10}).
							TextColor(tk.Primary)
						display.Text(c, "展开到右侧面板", display.TextProps{FontSize: FontCaption, Strong: true})
					})
				})
				if popBtn.Clicked() {
					app.openToolInSidePane(tool)
				}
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
