package ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// sideChatCompactWidth 是辅助对话工具栏进入压缩态（只留图标）的卡片宽度阈值。
// 侧栏卡片比主对话窄得多，且工具栏控件更少（无 +、无上下文容量环），
// 因此阈值低于主对话的 composerCompactWidth：默认 420 宽侧栏（卡片约 388）
// 仍显示截断后的模型名，只有拖到很窄（卡片 < 300）才收成图标。
const sideChatCompactWidth float32 = 300

// renderSideChatView 渲染辅助对话页签，对齐原版 SelectionSideChatPane（直接复用主会话 SessionPane）：
//   - 无顶部说明横幅、无大字空提示，正文区直接是消息流；
//   - 底部是主对话同款的圆角 Composer 卡片：引用胶囊行 → 多行输入 → 权限/模型/思考/发送工具条；
//   - 模型、思考档位与权限档位只作用于当前 child 会话，不影响主对话。
func (app *ChatApp) renderSideChatView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	data := sideChatTabData(tab)
	if data == nil {
		app.renderSidePaneEmptyState(c)
		return
	}

	paneWidth := app.sidePaneWidth(c)
	contentWidth := min(subagentPaneContentWidth(paneWidth), max(paneWidth-2*sidePaneBodyPaddingX, 120))

	ui.Column(c).Fill().Children(func() {
		// 1. 消息区（直接铺满上方区域，空态保持干净背景）。
		app.sidePaneBody(c, func() {
			app.withPaneRenderWidth(contentWidth, func() {
				ui.Column(c).FillWidth().Gap(12).Children(func() {
					for _, m := range data.Messages {
						app.renderSideChatMessage(c, tk, m, contentWidth)
					}
				})
			})
		})

		// 2. 最近一次失败摘要（保留在原位置，紧凑一行，可换行）。
		if data.Error != "" {
			ui.Row(c).FillWidth().Padding(4, 12).Children(func() {
				display.Text(c, locales.SideChatLastFailure(data.Error), display.TextProps{
					Type: display.TextDanger, FontSize: FontCaption, Rows: 2,
				})
			})
		}

		// 3. 底部 Composer 卡片（与主对话同一套表面层级）。
		ui.Box(c).FillWidth().Padding(4, sidePaneBodyPaddingX, 10, sidePaneBodyPaddingX).Children(func() {
			app.renderSideChatComposerCard(c, tk, tab, data)
		})
	})
}

func (app *ChatApp) renderSideChatComposerCard(c *ui.Context, tk *theme.Tokens, tab *SidePaneTab, data *SideChatTabData) {
	card := composerSurface(ui.Column(c).FillWidth(), tk)
	// 弹层挂在卡片外部同级位置、以整张卡片上沿为锚点：完整悬在输入卡上方，不与卡片边框重叠。

	// 拖拽文件到输入卡即加入该 tab 的附件（与主 composer 同款）。
	if dropped := card.DroppedFiles(); len(dropped) > 0 {
		app.sideChatAddAttachmentPaths(data, dropped)
	}
	if card.FileDragOver() {
		card.Border(1, tk.Primary)
	}

	card.Children(func() {
		// 1. 待发送引用胶囊行
		if len(data.Quotes) > 0 {
			app.renderSideChatQuoteChips(c, tk, &data.QuotePopoverOpen, &data.Quotes, true)
		}

		// 1.5 待发送附件 chip 行
		app.renderSideChatAttachmentRow(c, tk, data)

		// 2. 文本输入区
		c.Key("side-chat-input-wrap:" + tab.ID)
		ui.Column(c).MinHeight(44).MaxHeight(150).FillWidth().Children(func() {
			c.Key("side-chat-input:" + tab.ID)
			in := ui.TextAreaBase(c, &data.Input).Lines(1, 6).MinHeight(44).FocusRing(false).
				Label(locales.SideChatInputLabel()).
				Placeholder(locales.SideChatPlaceholder()).
				PlaceholderColor(tk.TextPlaceholder).
				FontSize(FontInput).TextColor(tk.Text)
			// 粘贴图片/文件：剪贴板里是图片或文件列表时收成附件并吞掉这次粘贴。
			in.OnPaste(func(text string) bool {
				return app.sideChatPaste(data, text)
			})
			in.OnTextKey(func(k ui.TextKey) bool {
				// Escape：流式中停止本轮（与主对话一致）。
				if k.Key == ui.KeyEscape && k.Mods == 0 {
					if data.Streaming && app.Service != nil {
						_ = app.Service.InterruptWithReason(data.SessionID, agentsession.InterruptReasonDesktopStop)
						data.FocusInput = true
						return true
					}
					return false
				}
				if k.Key != ui.KeyEnter || k.Mods&ui.Shift != 0 {
					return false
				}
				// 发送键语义跟随「使用 Ctrl+Enter 发送」设置（与主对话一致）。
				isCmdEnter := k.Mods&ui.Cmd != 0 || k.Mods&ui.Ctrl != 0
				isPlainEnter := k.Mods == 0 && !app.CtrlEnterSend
				if !isPlainEnter && !isCmdEnter {
					return false
				}
				text := strings.TrimSpace(k.Text())
				if text == "" && len(data.Quotes) == 0 && len(data.Attachments) == 0 {
					return false
				}
				k.SetText("")
				app.SubmitSideChatTurn(tab, text)
				return true
			})
			if data.FocusInput {
				in.Focus()
				if end := len([]rune(data.Input)); end > 0 {
					in.SetTextSelection(end, end)
				}
				data.FocusInput = false
			}
			// 语音输入写回后恢复光标，并把临时尾部画成浅色（与主输入框一致）。
			if data.VoiceCaretSet {
				in.SetTextSelection(data.VoiceCaret, data.VoiceCaret)
				data.VoiceCaretSet = false
			}
			if app.voiceTargetIs(data) {
				if r, ok := app.voiceInterimRange(tk); ok {
					in.TextRanges(r)
				}
			}
		})

		// 3. 底部工具条：直接复用主对话现成的权限与模型/思考选择器样式
		ui.Row(c).FillWidth().Height(32).AlignItems(ui.Center).Gap(4).Children(func() {
			app.renderSideChatToolSelectors(c, tk, tab, data)
			ui.Spacer(c)
			app.renderSideChatVoiceButton(c, data)
			app.renderSideChatSendButton(c, tk, tab, data)
		})
	})
}

// renderSideChatToolSelectors 直接复用主对话的权限与模型选择器（同一套双栏模型弹层、思考滑杆、权限菜单与 Yolo 确认）。
// 目标会话 ID 通过参数传入并在回调闭包中捕获：不依赖渲染期临时全局状态，滑杆 HandleInput 异步派发时也准确作用于 child。
func (app *ChatApp) renderSideChatToolSelectors(c *ui.Context, _ *theme.Tokens, tab *SidePaneTab, data *SideChatTabData) {
	providerID, modelID, reasoning, permMode := app.sideChatModelSelection(data)
	logo := data.SideModelLogo
	if logo == "" {
		for i := range app.MenuProviders {
			if app.MenuProviders[i].ID == providerID {
				logo = app.MenuProviders[i].Logo
				break
			}
		}
	}
	vs := modelMenuViewState{
		targetSessionID:   data.SessionID,
		providerID:        providerID,
		modelID:           modelID,
		modelLabel:        modelLabel(modelID),
		providerLogo:      logo,
		thought:           reasoning,
		permMode:          permMode,
		modelMenuOpen:     &data.ModelMenuOpen,
		modeMenuOpen:      &data.ModeMenuOpen,
		modelTriggerWidth: &data.ModelTriggerWidth,
		// 侧栏卡片比主对话窄得多：按自身宽度独立判定压缩态，避免复用主对话的
		// composerCompact（会随主列宽度变化而串扰）。阈值取侧栏卡片宽度，
		// 低于它时模型/权限触发器只留图标，防止长模型名溢出压住语音/发送按钮。
		compact: app.sidePaneWidth(c)-2*sidePaneBodyPaddingX < sideChatCompactWidth,
	}
	ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
		app.renderModeSelectorForTarget(c, vs)
		app.renderModelSelectorForTarget(c, vs)
	})
	_ = tab
}

// renderSideChatQuoteChips 渲染引用胶囊（对齐原版 ContextAttachmentPill：圆角胶囊 + 引用图标 + N 条引用）。
// editable 为 true（输入卡上方）时右侧带清空按钮，浮层内每条可单独移除；消息气泡上的胶囊只读。
func (app *ChatApp) renderSideChatQuoteChips(c *ui.Context, tk *theme.Tokens, openFlag *bool, quotes *[]SideChatQuote, editable bool) {
	if quotes == nil || len(*quotes) == 0 {
		return
	}
	list := append([]SideChatQuote(nil), (*quotes)...)
	openPopover := false

	ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
		pill := ui.Row(c).Height(28).Padding(0, 8, 0, 10).Gap(5).Radius(14).Shrink(0).
			Background(tk.FillSecondary).AlignItems(ui.Center).Cursor(ui.CursorPointer).
			Label(locales.KnowledgeCiteCount(len(list)))
		if pill.Hovered() {
			pill.Background(tk.FillTertiary)
		}
		changed := false
		pill.Children(func() {
			display.Icon(c, lucide.Quote(), display.IconProps{Size: 12}).TextColor(tk.TextSecondary).Shrink(0)
			display.Text(c, locales.KnowledgeCiteCount(len(list)), display.TextProps{
				FontSize: FontCaption, Strong: true,
			}).TextColor(tk.TextSecondary).Shrink(0)

			if editable {
				clearBtn := ui.ButtonBase(c).Size(18, 18).Radius(9).AlignItems(ui.Center).Justify(ui.Center).
					Cursor(ui.CursorPointer).Label(locales.SidePaneCloseTab())
				if clearBtn.Hovered() {
					clearBtn.Background(tk.FillTertiary)
				}
				clearBtn.Children(func() {
					display.Icon(c, lucide.X(), display.IconProps{Size: 11}).TextColor(tk.TextSecondary)
				})
				if clearBtn.Clicked() {
					*quotes = nil
					changed = true
				}
			}
		})
		if !changed && pill.Clicked() {
			openPopover = true
		}

		if openFlag == nil {
			return
		}
		if openPopover {
			*openFlag = !*openFlag
		}
		// 注意：Popover 必须与 anchor 处于同一父容器作用域内，否则浮层不会挂载。
		app.renderSideChatQuotePopover(c, tk, pill, openFlag, quotes, editable)
	})
}

// renderSideChatQuotePopover 在 anchor 上弹出引用详情浮层（与胶囊分开函数，便于 anchor 生命周期清晰）。
func (app *ChatApp) renderSideChatQuotePopover(c *ui.Context, tk *theme.Tokens, anchor ui.Element, openFlag *bool, quotes *[]SideChatQuote, editable bool) {
	if quotes == nil || openFlag == nil {
		return
	}
	list := *quotes
	ui.PopoverBase(c, anchor, openFlag, func(panel ui.Element) {
		panel.AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).Margin(0, 0, 6, 0).AttachedOrigin()
		composerMenuShell(panel, tk)
		panel.Children(func() {
			ui.Column(c).Width(min(300, max(app.sidePaneWidth(c)-2*sidePaneBodyPaddingX-28, 160))).Gap(4).Children(func() {
				ui.Row(c).FillWidth().Padding(2, 4).Children(func() {
					display.Text(c, locales.KnowledgeCiteSources(), display.TextProps{
						FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
					})
				})
				ui.Scroll(c).Vertical().FillWidth().MaxHeight(240).Children(func() {
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						for i, q := range list {
							idx := i
							qi := q
							ui.Row(c).FillWidth().Padding(6, 6).Gap(6).Radius(6).AlignItems(ui.Start).Children(func() {
								ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
									if qi.RoleLabel != "" {
										display.Text(c, qi.RoleLabel, display.TextProps{
											FontSize: FontCaption, Strong: true, Type: display.TextSecondary, Rows: 1,
										})
									}
									preview := strings.TrimSpace(qi.Text)
									previewRunes := []rune(preview)
									if len(previewRunes) > 200 {
										preview = string(previewRunes[:200]) + "…"
									}
									display.Text(c, preview, display.TextProps{FontSize: FontCaption, Rows: 4})
								})
								if editable {
									del := ui.ButtonBase(c).Size(20, 20).Radius(4).AlignItems(ui.Center).Justify(ui.Center).
										Cursor(ui.CursorPointer).Label(locales.SidePaneCloseTab())
									if del.Hovered() {
										del.Background(tk.FillTertiary)
									}
									del.Children(func() {
										display.Icon(c, lucide.X(), display.IconProps{Size: 11}).TextColor(tk.TextSecondary)
									})
									if del.Clicked() {
										next := make([]SideChatQuote, 0, len(*quotes)-1)
										next = append(next, (*quotes)[:idx]...)
										next = append(next, (*quotes)[idx+1:]...)
										*quotes = next
										if len(*quotes) == 0 {
											*openFlag = false
										}
									}
								}
							})
						}
					})
				})
			})
		})
	})
}

func (app *ChatApp) renderSideChatSendButton(c *ui.Context, tk *theme.Tokens, tab *SidePaneTab, data *SideChatTabData) {
	hasInput := strings.TrimSpace(data.Input) != "" || len(data.Quotes) > 0 || len(data.Attachments) > 0
	streaming := data.Streaming
	if streaming {
		c.Key("side-chat-stop:" + tab.ID)
		stopBtn := ui.ButtonBase(c).Size(28, 28).Radius(14).
			Background(tk.Error).AlignItems(ui.Center).Justify(ui.Center).
			Cursor(ui.CursorPointer).Label(locales.SideChatStop())
		if stopBtn.Hovered() {
			stopBtn.Background(tk.ErrorHover)
		}
		stopBtn.Children(func() {
			display.Icon(c, lucide.Square(), display.IconProps{Size: display.IconSmall}).TextColor(tk.PrimaryForeground)
		})
		if stopBtn.Clicked() {
			if app.Service != nil {
				_ = app.Service.InterruptWithReason(data.SessionID, agentsession.InterruptReasonDesktopStop)
			}
			data.FocusInput = true
		}
		return
	}

	c.Key("side-chat-send:" + tab.ID)
	bg := tk.FillSecondary
	fg := tk.TextQuaternary
	if hasInput {
		bg = tk.Primary
		fg = tk.PrimaryForeground
	}
	sendBtn := ui.ButtonBase(c).Size(28, 28).Radius(14).
		Background(bg).AlignItems(ui.Center).Justify(ui.Center).
		Cursor(ui.CursorPointer).Label(locales.SideChatSend())
	if hasInput && sendBtn.Hovered() {
		sendBtn.Background(tk.PrimaryHover)
	}
	sendBtn.Children(func() {
		display.Icon(c, lucide.ArrowUp(), display.IconProps{Size: display.IconSmall}).TextColor(fg)
	})
	if sendBtn.Clicked() {
		if text := strings.TrimSpace(data.Input); text != "" || len(data.Quotes) > 0 || len(data.Attachments) > 0 {
			app.SubmitSideChatTurn(tab, text)
			data.FocusInput = true
		}
	}
}

// renderSideChatMessage 渲染辅助对话里的一条消息。
func (app *ChatApp) renderSideChatMessage(c *ui.Context, tk *theme.Tokens, m *ChatMessageItem, contentWidth float32) {
	if m == nil {
		return
	}
	if m.Notice != "" {
		app.renderNoticeRow(c, tk, m.Notice, m.NoticeStatus, contentWidth)
		return
	}
	if m.Role == types.RoleUser {
		ui.Row(c).FillWidth().Children(func() {
			ui.Spacer(c)
			bubble := ui.Column(c).MaxWidth(min(contentWidth*0.85, 520)).Padding(8, 10).
				Radius(12, 2, 12, 12).Background(tk.FillSecondary).Gap(6)
			bubble.Children(func() {
				if len(m.SideChatQuotes) > 0 {
					app.renderSideChatQuoteChips(c, tk, &m.QuotePopoverOpen, &m.SideChatQuotes, false)
				}
				app.renderUserMessageAttachments(c, m, tk)
				if strings.TrimSpace(m.Text) != "" {
					// 包进可选容器：正文可拖选、Ctrl/Cmd+C 复制（与主对话一致）。
					app.selectionAskContainer(c, m, func() {
						app.renderUserRichText(c, m.Text, tk)
					})
				}
			})
		})
		// 复制按钮：右对齐，复制用户消息原文。
		ui.Row(c).FillWidth().Justify(ui.End).Padding(2, 0, 0, 0).Children(func() {
			app.renderSideChatCopyButton(c, m.Text, locales.ConversationCopyMessage())
		})
		return
	}

	ui.Column(c).FillWidth().Gap(4).Children(func() {
		app.renderAssistantParts(c, m)
		app.renderGeneratedImages(c, m, tk)
		// 复制按钮：复制整轮 assistant 文本（hydrate 后 m.Text 已合并本轮所有步骤）。
		if !m.Failed || strings.TrimSpace(m.Text) != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(2).Padding(2, 0, 0, 0).Children(func() {
				app.renderSideChatCopyButton(c, m.Text, locales.ConversationCopyTurn())
			})
		}
	})
}

// renderSideChatCopyButton 渲染一个复制按钮：点击把 text 写入剪贴板，1.2s 内显示勾选反馈。
func (app *ChatApp) renderSideChatCopyButton(c *ui.Context, text, tip string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	props := iconButtonProps{Label: "Copy", Size: iconBtnSmall}
	btn, fg := iconButtonLook(c, props)
	copied := btn.AnimateTo("copied", 0, ui.Animation{Duration: 1200 * time.Millisecond}) > 0
	icon := lucide.Copy()
	if copied {
		icon = lucide.Check()
	}
	iconButtonWithIcon(c, btn, icon, props.Size, fg)
	overlay.Tooltip(c, btn, map[bool]string{true: locales.ConversationCopied(), false: tip}[copied],
		overlay.TooltipProps{Placement: overlay.Top})
	if btn.Clicked() {
		c.WriteClipboard(text)
		btn.Jump("copied", 1)
	}
}
