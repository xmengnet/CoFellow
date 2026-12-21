package ui

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/locales"
)

// origin_message.go：跨会话消息（伙伴派活 / 委派回报）的来源卡。
//
// 为什么不用普通用户气泡：右对齐气泡 = 「这是我说的话」。伙伴派来的任务
// 若沿用同一种形态，用户第一眼就会误认成自己发的——这正是要解决的问题。
// 左对齐是零成本、跨语言都成立的一条线索，胜过任何文字标签
// （docs/kernel/cross-session-message-origin-spec.md §5.1）。
//
// 卡片头部只用于归属：不进入复制文本，也不携带编辑 / 重发入口。

// 伙伴回报的折叠阈值。
//
// 两道闸：行数决定「有多长」，字符数兜住「单行超长」（伙伴常把一整段
// 报告压成一行）。任一超限就折叠，两者都满足才原样展开。
const (
	originCardCollapseLines = 3
	originCardCollapseRunes = 200
	// originCardExpandedMaxHeight 是展开态正文的最大高度：超出改为卡片内滚动。
	// 长报告（结论/改动/验证动辄一屏）展开后会把对话刷屏，滚动把高度收在
	// 一屏以内，且「收起」胶囊始终可见。
	originCardExpandedMaxHeight float32 = 320
)

// renderOriginMessageRow 渲染一条带来源的 user 消息。
//
// 视觉分三层（对齐「伙伴回报应当像一张交付卡，而不是一段引用的聊天」）：
//  1. 卡片本体：BgElevated + 细描边 + 轻微阴影，从消息流里「浮」出来；
//  2. 左侧 3px 来源色竖条：伙伴派活用 Primary、回报用 Success，
//     一眼分辨方向（谁派给谁），也把卡片与普通消息区分开；
//  3. 头部徽章 + 正文 Markdown。
func (app *ChatApp) renderOriginMessageRow(c *ui.Context, tk *theme.Tokens, m *ChatMessageItem, contentWidth float32) {
	cardWidth := min(contentWidth*0.85, 576)
	ui.Row(c).Width(contentWidth).Children(func() {
		ui.Column(c).MaxWidth(cardWidth).Children(func() {
			card := ui.Column(c).Radius(12).Background(tk.BgElevated).
				Border(1, tk.BorderSecondary).
				Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.18))
			card.Children(func() {
				app.renderOriginCardBody(c, tk, m)
			})
		})

		// 时间戳贴在卡片右侧：与右对齐气泡的时间同列，视线不必来回跳。
		ui.Row(c).AlignItems(ui.End).Padding(2, 0, 0, 8).Children(func() {
			renderMessageTimestamp(c, tk, m.CreatedAt)
		})
	})
}

// renderOriginCardBody 画卡片内容：左侧来源色竖条 + 头部 + 正文。
//
// 竖条用绝对定位贴在卡片左缘：它不占布局宽度，卡片内边距保持不变。
func (app *ChatApp) renderOriginCardBody(c *ui.Context, tk *theme.Tokens, m *ChatMessageItem) {
	accent := originAccentColor(tk, m.Origin)
	ui.Row(c).Children(func() {
		ui.Column(c).Padding(11, 13).Gap(8).Children(func() {
			app.renderOriginCardHeader(c, tk, m)
			if strings.TrimSpace(m.Text) != "" {
				// 回报正文同样可选中，并复用选区菜单的「在辅助对话中提问」。
				app.selectionAskContainer(c, m, func() {
					app.renderOriginCardText(c, tk, m)
				})
			}
			if len(m.Attachments) > 0 {
				app.renderUserMessageAttachments(c, m, tk)
			}
		})
		// 3px 竖条：Absolute 贴左，不参与布局。
		ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).Width(3).Background(accent)
	})
}

// renderOriginCardText 渲染伙伴回报正文：长内容默认折叠成单行摘要。
//
// 为什么必须折叠：伙伴回报常常是几百字的交付说明（结论/改动/验证），
// 一条就占掉整屏。聊天流的主线是「对话」，回报属于细节，默认只该占一行。
//
// 折叠态是**单行摘要 + 胶囊按钮**（不是多行截断）：
//   - 单行让一屏能放下更多轮对话，这是用户抱怨「太长」的直接解法；
//   - 胶囊本身是点击目标，比「展开全部」文字链接更明确。
//
// 展开后仍走 Markdown，标题/列表/代码块正常呈现。
func (app *ChatApp) renderOriginCardText(c *ui.Context, tk *theme.Tokens, m *ChatMessageItem) {
	text := m.Text
	lines := strings.Split(text, "\n")
	if m.TextOpen {
		// 展开态限高滚动：长回报不能把整屏撑满（收起胶囊留在滚动区外，随时可收）。
		ui.Scroll(c).Vertical().MaxHeight(originCardExpandedMaxHeight).FillWidth().Children(func() {
			app.renderMarkdown(c, text, true)
		})
		app.renderOriginCollapseCapsule(c, tk, m, false, len(text))
		return
	}
	// 短回报不折叠：只有一两行的回报本来就不占地方，加胶囊反而多一个控件。
	if len(lines) <= originCardCollapseLines && utf8.RuneCountInString(text) <= originCardCollapseRunes {
		app.renderMarkdown(c, text, true)
		return
	}

	// 折叠态：取第一行有内容的文本作摘要，压成单行。
	summary := originCardSummary(lines)
	ui.Text(c, summary).FontSize(app.chatFontSize()).TextColor(tk.Text).MaxLines(1)
	app.renderOriginCollapseCapsule(c, tk, m, true, len(text))
}

// originCardSummary 取回报的首行摘要。跳过纯 markdown 结构行（空行、分隔线）。
func originCardSummary(lines []string) string {
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "---") {
			continue
		}
		// 去掉标题标记与前导列表符号，摘要里不该出现 `##`。
		t = strings.TrimLeft(t, "#> ")
		t = strings.TrimPrefix(t, "- ")
		if t != "" {
			return t
		}
	}
	return locales.OriginMessageBuddyReportFallback()
}

// renderOriginCollapseCapsule 渲染圆角胶囊形的展开/收起按钮。
//
// 与正文同一行右侧排列：胶囊不另起一行，避免「折叠省下的高度又被按钮吃回去」。
func (app *ChatApp) renderOriginCollapseCapsule(c *ui.Context, tk *theme.Tokens, m *ChatMessageItem, collapsed bool, totalRunes int) {
	label := locales.OriginMessageExpandAll(humanizeRunes(totalRunes))
	icon := lucide.ChevronDown()
	if !collapsed {
		label = locales.OriginMessageCollapse()
		icon = lucide.ChevronUp()
	}
	ui.Row(c).Padding(4, 0, 0, 0).Children(func() {
		pill := ui.ButtonBase(c).Row().Gap(4).AlignItems(ui.Center).
			Padding(3, 9, 3, 7).Radius(999).
			Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
			Cursor(ui.CursorPointer).Label(label)
		if pill.Hovered() {
			pill.Background(tk.FillSecondary)
		}
		pill.Children(func() {
			display.Text(c, label, display.TextProps{FontSize: FontSmall}).TextColor(tk.TextSecondary)
			display.Icon(c, icon, display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
		})
		if pill.Clicked() {
			m.TextOpen = collapsed
		}
	})
}

// originAccentColor 返回来源方向的标识色。
//
// 派活（我 → 伙伴）用主色，回报（伙伴 → 我）用成功色：
// 用户扫一眼左侧竖条就知道这条是「我派出去的」还是「干完回来的」。
func originAccentColor(tk *theme.Tokens, origin *types.MessageOrigin) ui.Color {
	if origin != nil && origin.Kind == types.OriginKindBuddyReport {
		return tk.Success
	}
	return tk.Primary
}

// renderOriginCardHeader 画卡片头部：来源头像/图标 + 身份 + 角色词 + 跳转。
func (app *ChatApp) renderOriginCardHeader(c *ui.Context, tk *theme.Tokens, m *ChatMessageItem) {
	origin := m.Origin
	if origin == nil {
		return
	}
	ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
		// 头像/图标统一装进 22px 圆角徽章：比裸图标更有「这是一张卡」的实体感，
		// 也让头部在长标题下仍有稳定的视觉锚点。
		accent := originAccentColor(tk, origin)
		ui.Box(c).Size(22, 22).Radius(7).Background(accent.Alpha(0.16)).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			// 伙伴派活用程序化头像；委派回报用箭头图标，避免「伙伴自己回报自己」的错觉。
			if profile := app.buddyProfile(origin.BuddyID); profile != nil && origin.Kind == types.OriginKindBuddyDispatch {
				app.renderBuddyAvatarSized(c, profile, tk, 16, display.AgentIdle, false)
			} else {
				icon := lucide.CornerDownLeft()
				if origin.Kind == types.OriginKindBuddyReport {
					icon = lucide.CircleCheck()
				}
				display.Icon(c, icon, display.IconProps{Size: 13}).TextColor(accent)
			}
		})

		label, detail := originCardLabels(origin)
		ui.Text(c, label).FontSize(FontSmall).TextColor(tk.Text).MaxLines(1)
		if detail != "" {
			ui.Text(c, detail).FontSize(FontSmall).TextColor(tk.TextTertiary).MaxLines(1)
		}

		// 只有来源会话仍可打开时才给跳转入口：已删除/已归档的会话跳过去只会报错。
		if !app.originSessionOpenable(origin) {
			return
		}
		ui.Spacer(c)
		jump := ui.ButtonBase(c).Row().Gap(3).Padding(2, 4, 2, 4).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Label(locales.OriginMessageOpenSourceSession())
		jump.Children(func() {
			color := tk.TextTertiary
			if jump.Hovered() {
				color = tk.Text
			}
			display.Icon(c, lucide.ArrowUpRight(), display.IconProps{Size: 12}).TextColor(color)
			display.Text(c, locales.OriginMessageView(), display.TextProps{FontSize: FontSmall}).TextColor(color)
		})
		if jump.Clicked() {
			app.SelectSession(origin.SessionID)
		}
	})
}

// originCardLabels 返回头部的两段文案：身份与角色词。
//
// 身份优先用伙伴名（「小满 · 由伙伴派来的任务」比裸 session id 可读得多）；
// 没有伙伴名时退回会话标题快照，再退回通用文案。
func originCardLabels(origin *types.MessageOrigin) (label, detail string) {
	if origin == nil {
		return "", ""
	}
	name := strings.TrimSpace(origin.BuddyName)
	switch origin.Kind {
	case types.OriginKindBuddyDispatch:
		if name == "" {
			name = strings.TrimSpace(origin.SessionTitle)
		}
		if name == "" {
			return locales.OriginMessageBuddyDispatchFallback(), ""
		}
		return name, locales.OriginMessageBuddyDispatchDetail()
	case types.OriginKindBuddyReport:
		title := strings.TrimSpace(origin.SessionTitle)
		if title == "" {
			return locales.OriginMessageBuddyReportTitle(), ""
		}
		return locales.OriginMessageBuddyReportTask(title), locales.OriginMessageBuddyReportDetail()
	default:
		return locales.OriginMessageOtherSession(), ""
	}
}

// originSessionOpenable 报告来源会话此刻是否可以跳转。
//
// 读会话存储而不是 UI 缓存：来源可能在别的项目里，甚至刚被另一个窗口建出来，
// 缓存查不到不代表它不存在。
func (app *ChatApp) originSessionOpenable(origin *types.MessageOrigin) bool {
	if origin == nil || origin.SessionID == "" || app.SessionStore == nil {
		return false
	}
	if app.CurrentSession != nil && app.CurrentSession.ID == origin.SessionID {
		return false
	}
	sess, err := app.SessionStore.LoadSession(origin.SessionID)
	return err == nil && sess != nil && !sess.Archived
}

// buddyProfile 按 id 从侧栏投影里取伙伴；取不到返回 nil（不阻塞渲染）。
func (app *ChatApp) buddyProfile(buddyID string) *buddy.Profile {
	if app == nil || buddyID == "" {
		return nil
	}
	app.mu.Lock()
	defer app.mu.Unlock()
	for _, p := range app.Buddies {
		if p != nil && p.ID == buddyID {
			return p
		}
	}
	return nil
}
