package ui

import (
	"strings"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/locales"

	"github.com/egoist/mygo/ui"
)

// 本文件承载「选中正文 → 在辅助对话中提问」：对齐原版 ZCode 的选区浮层动作。
//
// 桌面端的正文选区由 MyGo 提供（Selectable + SelectedTexts），这里只做两件事：
//   - 在正文的选区右键菜单里加一项「在辅助对话中提问」；
//   - 把选中的文字作为引用胶囊挂进辅助对话输入卡并聚焦，让用户接着写问题。
//
// 为什么挂引用胶囊而不是直接发送：原版点这一项只是把选区作为引用胶囊挂进辅助对话
// 的输入卡（reference chip），问题仍由用户来问。CoFellow 同样把选区存进 tab 的 Quotes
// 胶囊列表（不污染文本草稿），发送时再拼到模型可见的引用块前缀里。

// selectionQuoteMaxRunes 是单次引用的上限，对齐原版（8000 字符）。
// 超长选区通常意味着用户想选整节内容，截断比让模型上下文被一次粘贴吃掉更稳。
const selectionQuoteMaxRunes = 8000

// selectionAskContainer 把正文包进可选中容器，并在选区菜单里加「在辅助对话中提问」。
//
// 与 viewOptionsShared 配套：正文用 ShareSelection 共享这一层的选区，
// 否则会自建作用域，右键弹出的是 MyGo 的默认编辑菜单。
func (app *ChatApp) selectionAskContainer(c *ui.Context, m *ChatMessageItem, build func()) {
	box := ui.Column(c).Selectable()
	if !app.suppressSelectionAsk {
		box.ContextMenu(func(menu *ui.Menu) {
			app.selectionAskMenuItem(menu, box, m)
		})
	}
	box.Children(build)
}

// selectionAskMenuItem 填充正文选区的右键菜单。
//
// 入口只在「有主会话、且当前不在辅助对话里」时提供（与原版一致：
// 辅助对话自身的时间线不能再开辅助对话）；没有选中文字时置灰，
// 但仍保留菜单项，避免用户以为功能没做。
func (app *ChatApp) selectionAskMenuItem(menu *ui.Menu, box ui.Element, m *ChatMessageItem) {
	if app.canAskInSelectionSideChat() {
		quote := selectionQuoteText(box.SelectedTexts())
		item := menu.Item(locales.SelectionAskInSideChat()).Disabled(quote == "")
		if quote != "" && item.Chosen() {
			app.askInSideChatWithQuote(m, quote)
		}
		menu.Separator()
	}
	menu.EditItems()
}

// canAskInSelectionSideChat 报告当前是否具备开辅助对话的条件。
func (app *ChatApp) canAskInSelectionSideChat() bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.Service == nil {
		return false
	}
	parent := app.CurrentSession
	if parent == nil || parent.ID == "" || parent.IsSideChat() {
		return false
	}
	if app.Service != nil {
		return true
	}
	// 服务层未接线（单测、无 store 环境）时，已有辅助对话 tab 仍可继续追加引用：
	// 这条路径不经过内核建会话，只是写草稿。
	for _, t := range app.SidePaneTabs {
		if data := sideChatTabData(t); data != nil && data.ParentSessionID == parent.ID {
			return true
		}
	}
	return false
}

// selectionQuoteText 把 MyGo 的选区片段拼成引用原文。
//
// SelectedText 给的是整段文字与段内的 rune 区间；按段拼接并保留换行，
// 保证多段选区（列表、代码块）读起来仍是原来的结构。
func selectionQuoteText(parts []ui.SelectedText) string {
	var b strings.Builder
	for _, p := range parts {
		runes := []rune(p.Text)
		start, end := p.Start, p.End
		if start < 0 {
			start = 0
		}
		if end > len(runes) {
			end = len(runes)
		}
		if start >= end {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(string(runes[start:end]))
	}
	quote := strings.TrimSpace(b.String())
	if runes := []rune(quote); len(runes) > selectionQuoteMaxRunes {
		quote = string(runes[:selectionQuoteMaxRunes]) + locales.SelectionAskTruncated()
	}
	return quote
}

// askInSideChatWithQuote 把选区作为引用胶囊挂进辅助对话输入卡，不改动用户正在写的草稿文本。
//
// 复用规则对齐原版（SessionPane.tsx handleOpenSelectionSideConversation + getActiveSelectionSideChatTab）：
// 仅当「当前激活页签就是当前主会话的辅助对话」时复用它，把引用加进它的引用列表；
// 当前激活的是其它页签或尚未打开辅助对话时新建一个，绝不把引用塞回旧的非激活页签。
func (app *ChatApp) askInSideChatWithQuote(m *ChatMessageItem, quote string) {
	quote = strings.TrimSpace(quote)
	if quote == "" {
		return
	}

	tab := app.currentSideChatTab()
	if tab == nil {
		tab = app.OpenSideChatTab()
	}
	data := sideChatTabData(tab)
	if data == nil {
		return
	}

	data.Quotes = append(data.Quotes, SideChatQuote{
		RoleLabel: selectionQuoteRoleLabel(m),
		Text:      quote,
	})
	data.FocusInput = true

	// OpenSidePaneTab 会激活该 tab 并展开面板；已打开同 ID tab 时只做激活。
	app.OpenSidePaneTab(tab)
	app.mu.Lock()
	app.StatusMessage = locales.SelectionAskAdded()
	app.mu.Unlock()
}

// currentSideChatTab 返回当前可复用的激活辅助对话 tab（对齐原版 activeSelectionSideChatSessionId）。
// 只有当前激活页签本身是辅助对话、且属于当前主会话时才返回它；否则返回 nil 表示需要新建。
func (app *ChatApp) currentSideChatTab() *SidePaneTab {
	app.mu.Lock()
	defer app.mu.Unlock()
	parent := app.CurrentSession
	if parent == nil || parent.ID == "" || app.ActiveSidePaneTabID == "" {
		return nil
	}
	for _, t := range app.SidePaneTabs {
		if t == nil || t.ID != app.ActiveSidePaneTabID {
			continue
		}
		data := sideChatTabData(t)
		if data != nil && data.ParentSessionID == parent.ID {
			return t
		}
		return nil
	}
	return nil
}

// formatSelectionQuote 把选区排成模型与人都好读的引用块。
//
// 用 Markdown 引用块而不是自由文本：辅助对话继承主历史，模型需要能一眼
// 分清「哪段是引用、从哪儿来」，引用块是天然的分隔标记。
// 编码格式与 extractSideChatQuotesFromHistory 严格对称。
func formatSelectionQuote(m *ChatMessageItem, quote string) string {
	return formatSideChatQuoteBlock(selectionQuoteRoleLabel(m), quote)
}

// selectionQuoteRoleLabel 给引用标注来源角色，模型据此区分引用的是谁的输出。
func selectionQuoteRoleLabel(m *ChatMessageItem) string {
	switch {
	case m == nil:
		return locales.SelectionAskRoleConversation()
	case m.Role == types.RoleUser:
		return locales.SelectionAskRoleUser()
	case m.Origin != nil:
		return locales.SelectionAskRoleCrossSession()
	default:
		return locales.SelectionAskRoleAssistant()
	}
}
