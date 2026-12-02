package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/buddy"
	"zcode-go/internal/core/types"
)

// origin_message.go：跨会话消息（伙伴派活 / 委派回报）的来源卡。
//
// 为什么不用普通用户气泡：右对齐气泡 = 「这是我说的话」。伙伴派来的任务
// 若沿用同一种形态，用户第一眼就会误认成自己发的——这正是要解决的问题。
// 左对齐是零成本、跨语言都成立的一条线索，胜过任何文字标签
// （docs/kernel/cross-session-message-origin-spec.md §5.1）。
//
// 卡片头部只用于归属：不进入复制文本，也不携带编辑 / 重发入口。

// renderOriginMessageRow 渲染一条带来源的 user 消息。
func (app *ChatApp) renderOriginMessageRow(c *ui.Context, tk *theme.Tokens, m *ChatMessageItem, contentWidth float32) {
	cardWidth := min(contentWidth*0.85, 576)
	ui.Row(c).Width(contentWidth).Children(func() {
		ui.Column(c).MaxWidth(cardWidth).Padding(10, 12).Radius(12, 12, 12, 2).
			Background(tk.FillSecondary).Children(func() {
			app.renderOriginCardHeader(c, tk, m)

			if strings.TrimSpace(m.Text) != "" {
				ui.Column(c).Padding(2, 0, 0, 0).Selectable().Children(func() {
					app.renderUserMessageText(c, m, tk)
				})
			}
			if len(m.Attachments) > 0 {
				app.renderUserMessageAttachments(c, m, tk)
			}
		})

		// 时间戳贴在卡片右侧：与右对齐气泡的时间同列，视线不必来回跳。
		ui.Row(c).AlignItems(ui.End).Padding(2, 0, 0, 8).Children(func() {
			renderMessageTimestamp(c, tk, m.CreatedAt)
		})
	})
}

// renderOriginCardHeader 画卡片头部：来源头像/图标 + 身份 + 角色词 + 跳转。
func (app *ChatApp) renderOriginCardHeader(c *ui.Context, tk *theme.Tokens, m *ChatMessageItem) {
	origin := m.Origin
	if origin == nil {
		return
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(0, 0, 6, 0).Children(func() {
		// 伙伴派活用程序化头像；委派回报用箭头图标，避免「伙伴自己回报自己」的错觉。
		if profile := app.buddyProfile(origin.BuddyID); profile != nil && origin.Kind == types.OriginKindBuddyDispatch {
			app.renderBuddyAvatarSized(c, profile, tk, 16, display.AgentIdle, false)
		} else {
			display.Icon(c, lucide.CornerDownLeft(), display.IconProps{Size: 13}).
				TextColor(tk.TextTertiary)
		}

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
			Cursor(ui.CursorPointer).Label("打开来源会话")
		jump.Children(func() {
			color := tk.TextTertiary
			if jump.Hovered() {
				color = tk.Text
			}
			display.Icon(c, lucide.ArrowUpRight(), display.IconProps{Size: 12}).TextColor(color)
			display.Text(c, "查看", display.TextProps{FontSize: FontSmall}).TextColor(color)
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
			return "伙伴派来的任务", ""
		}
		return name, "由伙伴派来的任务"
	case types.OriginKindBuddyReport:
		title := strings.TrimSpace(origin.SessionTitle)
		if title == "" {
			return "任务回报", ""
		}
		return "任务「" + title + "」", "回报结果"
	default:
		return "来自其他会话", ""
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
