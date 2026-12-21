package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件实现会话左缘的问题导航轨（对齐原版 ConversationTurnNavigator，
// packages/ui/src/v4/ConversationTurnNavigator.tsx）：
//
//	│ ▭  ← 每条用户 query 一格，固定 10 DIP 行高
//	│ ┃  ← 活动项（视口顶部所在轮）配色加深
//	│ ╷
//	│ ▭
//
//   - 每条用户 query 一格，固定 10 DIP 行高、12 DIP 短横条；
//   - hover/focus 形成「山峰」：焦点 2.6×、邻 1.7×、次邻 1.25×，透明度 0.58→1；
//   - 滚动时把视口顶部所在轮标为 active，点击精确跳到该 query；
//   - 悬停 120ms 后浮层展示用户提问 + 助手摘要预览。
//
// 与原版的关键差异：原版在 React 里靠 TanStack Virtual 的 render unit 做目录并逐帧
// 量像素几何；这里消息本身就是虚拟 List 的行，「视口顶部所在轮」可以直接由
// ListState.Visible() 的首行反推，跳转复用 ListState.ScrollTo——不需要第二套几何。

// 导航轨几何与文案常量。
const (
	// turnNavigatorRowHeight 是一格的高度（原版 estimateSize: 10）。
	turnNavigatorRowHeight float32 = 10
	// turnNavigatorBarWidth 是短横条常态宽度（原版 w-3 = 12px）。
	turnNavigatorBarWidth float32 = 12
	// turnNavigatorBarHeight 是短横条厚度（原版 h-0.5 = 2px）。
	turnNavigatorBarHeight float32 = 2
	// turnNavigatorRailWidth 是整条轨道的命中与绘制宽度（原版 w-9 = 36px）。
	turnNavigatorRailWidth float32 = 36
	// turnNavigatorBarInset 是短横条距轨道左缘的缩进（原版 left-3 = 12px）。
	turnNavigatorBarInset float32 = 12
	// turnNavigatorMaxRows 是轨道最多容纳的格数：更多时轨道内部滚动，
	// 与原版「max-h-[calc(100%-6rem)] overflow-y-auto」等价。
	turnNavigatorMaxRows = 40
	// turnNavigatorMinQueries 是显示导航轨所需的最少 query 数（原版 < 2 时返回 null）。
	turnNavigatorMinQueries = 2

	// turnPreviewMaxChars 是预览的字符上限（原版 maxPreviewChars = 220）。
	turnPreviewMaxChars = 220
	// turnPreviewMaxParagraphs 是预览保留的段落数上限（原版为 2）。
	turnPreviewMaxParagraphs = 2

	// turnNavigatorHoverDelay 是悬停多久后弹出预览（原版 openDelay: 120ms）。
	turnNavigatorHoverDelay = 120 * time.Millisecond
)

// turnPreviewKind 说明助手预览的内容类型，决定预览的配色。
type turnPreviewKind string

const (
	turnPreviewKindText    turnPreviewKind = "text"
	turnPreviewKindRunning turnPreviewKind = "running"
	turnPreviewKindWaiting turnPreviewKind = "waiting"
	turnPreviewKindEmpty   turnPreviewKind = "empty"
)

// turnBarTone 是短横条的配色语义。
type turnBarTone string

const (
	turnBarFocus  turnBarTone = "focus"
	turnBarActive turnBarTone = "active"
	turnBarIdle   turnBarTone = "idle"
)

// turnNavigatorItem 是导航轨上的一格，对应一条用户 query。
type turnNavigatorItem struct {
	// row 是这条 query 在 Messages 里的下标，跳转时直接用它。
	row                  int
	userPreview          string
	assistantPreview     string
	assistantPreviewKind turnPreviewKind
	isRunning            bool
}

// turnBarVisual 是一格短横条的外观。
type turnBarVisual struct {
	tone    turnBarTone
	opacity float32
	scaleX  float32
}

// turnNavigatorState 是导航轨的运行时状态（按会话重置）。
type turnNavigatorState struct {
	// hoverIndex 是悬停或聚焦的格下标；-1 表示没有。
	hoverIndex int
	// hoverArmedAt 是安排延迟帧的帧时刻；零值表示这一次悬停还没安排过。
	hoverArmedAt time.Time
	// activeIndex 是视口顶部所在格，每帧由可见行反推。
	activeIndex int
	// previewRect 是上一帧预览浮层相对轨道覆盖层的矩形（零值表示没显示）。
	// 指针滑进浮层时据此保持悬停，浮层不会因为「自己挡住轨道」而闪灭。
	previewRect ui.Rect
	// pointerOverPreview 是「指针此刻落在浮层内」，每帧在渲染轨道前算出。
	pointerOverPreview bool
	// railScroll 是轨道自身的滚动偏移：格数超过可视高度时用。
	railScroll ui.ScrollState
}

// resetTurnNavigatorState 在切换会话时调用：悬停、活动格与轨道滚动都不该跨会话继承。
func (s *turnNavigatorState) reset() {
	*s = turnNavigatorState{hoverIndex: -1, activeIndex: -1}
}

// hovering 报告某格当前是否处于悬停或键盘聚焦态。
func (s *turnNavigatorState) hovering(index int) bool {
	return index >= 0 && index == s.hoverIndex
}

// leaveHover 结束当前悬停：清空目标并收回预览，未到期的延迟随之作废。
func (s *turnNavigatorState) leaveHover() {
	s.hoverIndex = -1
	s.hoverArmedAt = time.Time{}
}

// enterHover 开始悬停某格并同步安排延迟。
//
// 指针静止悬停不会再产生新帧，延迟不能逐帧读时间——那需要帧一直跑。
// 用 Context.After 明确请求「d 之后再来一帧」，只在悬停开始时唤醒一次；
// 到期帧里若指针已经离开，hoverArmedAt 已被 leaveHover 清空，就不会弹预览。
func (app *ChatApp) enterHover(c *ui.Context, index int) {
	st := &app.turnNavigator
	st.hoverIndex = index
	st.hoverArmedAt = c.Now()
	c.After(turnNavigatorHoverDelay)
}

// hoverDelayElapsed 报告延迟是否已经走完，可以弹出预览。
func (s *turnNavigatorState) hoverDelayElapsed(now time.Time) bool {
	if s.hoverIndex < 0 || s.hoverArmedAt.IsZero() {
		return false
	}
	return !now.Before(s.hoverArmedAt.Add(turnNavigatorHoverDelay))
}

// revealTurnNavigatorActive 把活动格带进轨道视口。
// 只在它已越界时移动一格对齐，不打断用户正在看的那一段。
func (app *ChatApp) revealTurnNavigatorActive(railHeight float32) {
	index := app.turnNavigator.activeIndex
	if index < 0 {
		return
	}
	st := &app.turnNavigator.railScroll
	top := float32(index) * turnNavigatorRowHeight
	bottom := top + turnNavigatorRowHeight
	switch {
	case top < st.Y:
		st.Y = top
	case bottom > st.Y+railHeight:
		st.Y = bottom - railHeight
	}
}

// turnPreviewText 把一段正文压成预览：连续空白折叠成单空格，再按段落数与
// 字符数截断。与原版的预览规则一致，避免流式吐字时预览无限增长。
func turnPreviewText(raw string) string {
	paragraphs := turnPreviewParagraphs(raw)
	if len(paragraphs) == 0 {
		return ""
	}
	if len(paragraphs) > turnPreviewMaxParagraphs {
		paragraphs = paragraphs[:turnPreviewMaxParagraphs]
	}
	joined := strings.Join(paragraphs, "\n")
	runes := []rune(joined)
	if len(runes) <= turnPreviewMaxChars {
		return joined
	}
	return strings.TrimRight(string(runes[:turnPreviewMaxChars-1]), " ") + "…"
}

// turnPreviewParagraphs 按行切段，段内空白折叠成单空格。
//
// 空行被丢弃而不是折叠成段落分隔：原版预览同样把连续空白压成单空格，
// 保留空行会让浮层出现只隔一行的两段，读起来像两个句子而不是两段。
func turnPreviewParagraphs(raw string) []string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	blocks := strings.Split(raw, "\n")
	out := make([]string, 0, len(blocks))
	for _, block := range blocks {
		line := strings.Join(strings.Fields(block), " ")
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}

// turnNavigatorAssistantText 取一条助手消息的最终正文：
// 最后一段 PartText 优先（过程旁白不进预览），没有 Parts 时回退到派生 Text。
func turnNavigatorAssistantText(m *ChatMessageItem) string {
	if m == nil {
		return ""
	}
	if idx := lastTextPartIndex(m); idx >= 0 {
		return strings.TrimSpace(m.Parts[idx].Text)
	}
	return strings.TrimSpace(m.Text)
}

// isUserQuery 报告一条消息是否代表用户主动提问。
// Notice 行是压缩提示等状态分隔行；中断标记是写着给模型的上下文，都不是提问。
func isUserQuery(m *ChatMessageItem) bool {
	if m == nil || m.Role != types.RoleUser || m.Notice != "" {
		return false
	}
	return strings.TrimSpace(m.Text) != agentsession.InterruptNotice
}

// turnNavigatorItems 把消息流收敛成导航目录：每条用户 query 一格。
//
// 助手摘要取「所属 query 之后、下一条 query 之前」的最后一段正文，
// 与原版一致；中断标记不是用户提问，不占格。
func (app *ChatApp) turnNavigatorItems() []turnNavigatorItem {
	items := make([]turnNavigatorItem, 0, len(app.Messages)/2+1)

	for i, m := range app.Messages {
		if !isUserQuery(m) {
			continue
		}

		item := turnNavigatorItem{
			row:                  i,
			userPreview:          turnPreviewText(m.Text),
			assistantPreview:     locales.TurnNavigatorWaitingReply(),
			assistantPreviewKind: turnPreviewKindWaiting,
		}
		if item.userPreview == "" {
			// 纯附件消息没有正文：给一个可读的占位，避免轨道出现无法辨认的空格。
			item.userPreview = locales.TurnNavigatorImageMessage()
		}

		// 收集本轮助手轮的最后一段正文。
		var assistantText string
		hasAssistant := false
		running := false
		for j := i + 1; j < len(app.Messages); j++ {
			next := app.Messages[j]
			if next == nil {
				continue
			}
			if next.Role == types.RoleUser {
				break
			}
			if next.Role != types.RoleAssistant {
				continue
			}
			hasAssistant = true
			if t := turnNavigatorAssistantText(next); t != "" {
				assistantText = t
			}
			if !next.Done {
				running = true
			}
		}

		switch {
		case assistantText != "":
			item.assistantPreview = turnPreviewText(assistantText)
			item.assistantPreviewKind = turnPreviewKindText
		case running:
			item.assistantPreview = locales.TurnNavigatorAssistantWorking()
			item.assistantPreviewKind = turnPreviewKindRunning
		case hasAssistant:
			// 有助手消息但没有正文（纯工具轮、已停止等）：说明这轮确实结束了。
			item.assistantPreview = locales.TurnNavigatorNoAssistantText()
			item.assistantPreviewKind = turnPreviewKindEmpty
		default:
			// 还没有任何助手消息：请求刚发出，等它开始产出。
			item.assistantPreview = locales.TurnNavigatorWaitingReply()
			item.assistantPreviewKind = turnPreviewKindWaiting
		}

		items = append(items, item)
	}

	// 只有最后一条 query 代表当前工作：同轮多条 query 不一起呈现 running 强调。
	if n := len(items); n > 0 {
		last := &items[n-1]
		for j := last.row + 1; j < len(app.Messages); j++ {
			next := app.Messages[j]
			if next == nil || next.Role == types.RoleUser {
				break
			}
			if next.Role == types.RoleAssistant && !next.Done {
				last.isRunning = true
				break
			}
		}
	}

	return items
}

// turnNavigatorItemRows 返回各格对应的消息下标，是「活动格」纯函数的输入。
func turnNavigatorItemRows(items []turnNavigatorItem) []int {
	rows := make([]int, len(items))
	for i, item := range items {
		rows[i] = item.row
	}
	return rows
}

// turnNavigatorAnchorRows 返回产生导航格的消息下标，供测试与内部一致性检查。
func (app *ChatApp) turnNavigatorAnchorRows() []int {
	return turnNavigatorItemRows(app.turnNavigatorItems())
}

// showTurnNavigator 报告导航轨是否该出现：至少两条 query。
//
// 宽度阈值（原版 @min-[864px]/conversation）没有在这里复刻：轨道贴在列左缘
// 36 DIP 内，而消息列居中限宽 1000 且随窗口收缩，窄窗口下两者也不会重叠，
// 少一条「窄屏就消失」的隐藏规则反而更可预期。
func (app *ChatApp) showTurnNavigator() bool {
	count := 0
	for _, m := range app.Messages {
		if isUserQuery(m) {
			count++
			if count >= turnNavigatorMinQueries {
				return true
			}
		}
	}
	return false
}

// turnNavigatorActiveIndex 由「各格的消息行号」「视口首行」与「是否停在底部」
// 算出活动格。
//
// 停在底部时取最后一格：此时用户关注的是最新输出，而一屏装得下全部内容时
// 视口首行恒为 0，只按首行反推会永远停在第 1 格——用户明明在看最新一轮，
// 轨道却高亮上一轮。
//
// 不在底部时对齐原版 resolveConversationTurnNavigatorActiveQueryRowId：
// 取视口顶部所覆盖的那一轮，而不是「离顶部最近的格」——长助手轮在视口里
// 滚动时，只要顶部还在它的区间内就一直归属它自己的 query。
func turnNavigatorActiveIndex(itemRows []int, firstVisible int, atEnd bool) int {
	if len(itemRows) == 0 {
		return -1
	}
	if atEnd {
		return len(itemRows) - 1
	}
	if firstVisible < 0 {
		return 0
	}
	active := -1
	for i, row := range itemRows {
		if row <= firstVisible {
			active = i
		} else {
			break
		}
	}
	// 首行落在第一条 query 之前（例如摘要行或系统提示）：仍归属第一条。
	if active < 0 {
		return 0
	}
	return active
}

// turnNavigatorBarVisual 给出一格的短横条外观。
//
// hoverIndex >= 0 时按「离悬停格的距离」形成山峰（原版
// resolveConversationTurnNavigatorBarVisualState）；否则只区分 active 与常态。
func turnNavigatorBarVisual(index, activeIndex, hoverIndex int) turnBarVisual {
	if hoverIndex >= 0 {
		switch distance := turnBarDistance(index, hoverIndex); {
		case distance == 0:
			return turnBarVisual{tone: turnBarFocus, opacity: 1, scaleX: 2.6}
		case distance == 1:
			return turnBarVisual{tone: turnBarIdle, opacity: 0.86, scaleX: 1.7}
		case distance == 2:
			return turnBarVisual{tone: turnBarIdle, opacity: 0.72, scaleX: 1.25}
		default:
			return turnBarVisual{tone: turnBarIdle, opacity: 0.58, scaleX: 1}
		}
	}
	if index == activeIndex {
		return turnBarVisual{tone: turnBarActive, opacity: 0.9, scaleX: 1}
	}
	return turnBarVisual{tone: turnBarIdle, opacity: 0.58, scaleX: 1}
}

// turnBarDistance 是两格之间的视觉距离绝对值。
func turnBarDistance(a, b int) int {
	if a < b {
		return b - a
	}
	return a - b
}

// jumpToTurnQuery 跳到第 index 条 query 所在的消息行。
// 复用 ListState.ScrollTo：列表在下一帧布局时把它滚到顶部，和原版
// scrollToQuery 的「把 query 对齐到视口顶部」语义一致。
func (app *ChatApp) jumpToTurnQuery(index int) {
	items := app.turnNavigatorItems()
	if index < 0 || index >= len(items) {
		return
	}
	// 用户主动跳转：先脱离吸底，否则下一帧 FollowEnd 又把视图拽回末尾。
	app.ListState.FollowEnd = false
	app.ListState.HoldPlace()
	app.ListState.ScrollTo(items[index].row, ui.Start)
	app.turnNavigator.activeIndex = index
	app.StatusMessage = fmt.Sprintf("Jumped to query %d", index+1)
}

// renderTurnNavigator 绘制左缘导航轨与悬停预览。
//
// 结构（自下而上）：
//
//	绝对定位覆盖层（贴会话列左缘、纵向居中）
//	└─ 轨道（格数超过上限时内部滚动）
//	   └─ 每格：10 DIP 高、36 DIP 命中宽，12 DIP 处一条短横条
//
// 覆盖层只占左缘 36 DIP；消息列居中限宽，两者在会话列里不会互相遮挡。
func (app *ChatApp) renderTurnNavigator(c *ui.Context) {
	if !app.showTurnNavigator() {
		return
	}
	items := app.turnNavigatorItems()
	if len(items) < turnNavigatorMinQueries {
		return
	}

	tk := themeutil.Of(c)

	// 先判「指针是否还停在上一帧的预览浮层内」：浮层本身 IgnoreInput，
	// 命中链里没有它，若不补这一条，指针从轨道滑进浮层时悬停就断了。
	app.turnNavigator.pointerOverPreview = false

	// 活动格来自上一帧的布局：ListState 在布局末尾才更新，读到的正是
	// 用户此刻看到的顶部行与是否停在底部。
	firstVisible, _ := app.ListState.Visible()
	app.turnNavigator.activeIndex = turnNavigatorActiveIndex(
		turnNavigatorItemRows(items), firstVisible, app.ListState.AtEnd())

	// 格数超过上限时轨道自己滚动，只保留一段，避免窄高窗口被轨道顶满。
	visible := len(items)
	if visible > turnNavigatorMaxRows {
		visible = turnNavigatorMaxRows
	}
	railHeight := float32(visible) * turnNavigatorRowHeight

	// 活动格被滚出轨道视口时把它带回来（原版 railVirtualizer.scrollToIndex
	// 的 align:auto 语义）：只在必要时移动，不打断用户正在看的这一段。
	app.revealTurnNavigatorActive(railHeight)

	var hoveredRow ui.Element
	var hoveredItem turnNavigatorItem
	var hoveredIndex = -1

	overlay := ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).
		Width(turnNavigatorRailWidth).AlignItems(ui.Center).Justify(ui.Center)
	overlayRect := overlay.Bounds()
	// 指针是否停在上一帧的预览浮层内。
	//
	// 坐标系必须统一：PointerPosition 给的是相对 overlay 的坐标（且指针不在其
	// 之上时也返回绝对位置），而 panel.Bounds() 记录的是窗口坐标。这里把 overlay
	// 自己的窗口矩形用作原点，两者换算到同一空间再判定。
	if rect := app.turnNavigator.previewRect; rect.W > 0 {
		if x, y, _ := overlay.PointerPosition(); overlayRect.W > 0 {
			windowX := overlayRect.X + x
			windowY := overlayRect.Y + y
			if rect.Contains(windowX, windowY) {
				app.turnNavigator.pointerOverPreview = true
			}
		}
	}
	overlay.Children(func() {
		rail := ui.Scroll(c).Width(turnNavigatorRailWidth).Height(railHeight).
			TrackScroll(&app.turnNavigator.railScroll).
			Scrollbars(false)
		rail.Children(func() {
			ui.Column(c).Width(turnNavigatorRailWidth).Children(func() {
				for i := range items {
					rowEl, isHovered := app.renderTurnNavigatorRow(c, tk, i, items)
					if isHovered {
						hoveredRow, hoveredIndex = rowEl, i
					}
				}
			})
		})
	})

	// 预览浮层：延迟到期后吸附在悬停格右侧。只读，不参与命中测试。
	app.turnNavigator.previewRect = ui.Rect{}
	if hoveredIndex >= 0 && app.turnNavigator.hoverDelayElapsed(c.Now()) {
		hoveredItem = items[hoveredIndex]
		ui.Overlay(c, func() {
			panel := app.renderTurnNavigatorPreview(c, tk, hoveredRow, hoveredItem)
			// 记录上一帧矩形（Bounds 是上一帧的值），下一帧用它判断指针是否
			// 落在浮层上。首次显示时为上一帧不存在 → 空矩形，下一次悬停帧补上。
			if b := panel.Bounds(); b.W > 0 {
				app.turnNavigator.previewRect = b
			}
		})
	}
}

// renderTurnNavigatorRow 画一格，并报告它当前是否被悬停或聚焦。
func (app *ChatApp) renderTurnNavigatorRow(c *ui.Context, tk *theme.Tokens, index int, items []turnNavigatorItem) (ui.Element, bool) {
	item := items[index]
	hover := -1
	if app.turnNavigator.hovering(index) {
		hover = index
	}
	visual := turnNavigatorBarVisual(index, app.turnNavigator.activeIndex, hover)

	// 命中区是整格 36×10：悬停判定要在按钮上做，短横条本身只有 12 DIP 宽。
	row := ui.ButtonBase(c).Width(turnNavigatorRailWidth).Height(turnNavigatorRowHeight).
		AlignItems(ui.Center).Justify(ui.Start).Padding(0, 0, 0, turnNavigatorBarInset).
		Cursor(ui.CursorPointer).
		Label(fmt.Sprintf("Jump to query %d", index+1))
	row.Description(item.userPreview)

	// 只认指针悬停，不把键盘焦点算进来。
	//
	// 点击某格跳转后按钮会保留键盘焦点；若把 Focused() 也算作「指向」，
	// 指针移开也没有任何元素再读它的 hover，预览浮层就会一直挂在那里
	// ——用户实测到的「悬停有展示，鼠标移走不恢复」正是这个原因。
	// 键盘用户仍可用 Tab 聚焦 + Enter 跳转，只是不弹预览（与原版 HoverCard 一致）。
	pointed := row.Hovered()
	if !pointed && app.turnNavigator.hovering(index) {
		// 指针从这一格滑到它自己的预览浮层上：浮层是 IgnoreInput 的，
		// 命中链里没有它，这里按上一帧矩形补上，浮层才不会被"滑过去"关掉。
		pointed = app.turnNavigator.pointerOverPreview
	}
	switch {
	case pointed && !app.turnNavigator.hovering(index):
		app.enterHover(c, index)
	case !pointed && app.turnNavigator.hovering(index):
		app.turnNavigator.leaveHover()
	}

	// 短横条：宽度按山峰缩放，颜色按 tone；缩放围绕左缘展开，与轨道左对齐。
	row.Children(func() {
		bar := ui.Box(c).Width(turnNavigatorBarWidth*visual.scaleX).
			Height(turnNavigatorBarHeight).
			Radius(turnNavigatorBarHeight/2).
			TransformOrigin(0, 0.5)
		// 配色对齐原版：hover 焦点与活动格都用最高对比色（原版 focus / active 都是
		// bg-foreground），其余用最淡的一档，两者的层级差才够大。
		switch visual.tone {
		case turnBarFocus, turnBarActive:
			bar.Background(tk.Text)
		default:
			bar.Background(tk.TextQuaternary)
		}
		bar.Opacity(visual.opacity)
	})

	if row.Clicked() {
		app.jumpToTurnQuery(index)
	}
	return row, pointed
}

// renderTurnNavigatorPreview 画悬停预览：用户提问两行 + 助手摘要三行。
//
// 面板 IgnoreInput：指针滑到它上面时穿透回轨道所在行，悬停不变，
// 预览不会被自己挡住而闪灭（与原版 HoverCard 的内容不抢 hover 一致）。
func (app *ChatApp) renderTurnNavigatorPreview(c *ui.Context, tk *theme.Tokens, anchor ui.Element, item turnNavigatorItem) ui.Element {
	panel := ui.Box(c).Absolute().Width(320).Padding(12).
		AttachTo(anchor, ui.AnchorRight, ui.AnchorLeft).
		Margin(0, 8, 0, 0).
		IgnoreInput(true).
		Radius(tk.BorderRadius).Background(tk.BgElevated)
	tk.Elevate(panel, theme.BoxShadowSecondary)
	panel.Children(func() {
		ui.Column(c).Width(320 - 24).Gap(6).Children(func() {
			display.Text(c, item.userPreview, display.TextProps{
				FontSize: tk.FontSize,
				Strong:   true,
				Rows:     2,
			}).TextColor(tk.Text)

			// 助手摘要的配色区分「已回复 / 仍在跑 / 还没回」，
			// 与用户提问的强色调拉开层级。
			color := tk.TextSecondary
			if item.assistantPreviewKind != turnPreviewKindText {
				color = tk.TextTertiary
			}
			display.Text(c, item.assistantPreview, display.TextProps{
				FontSize: tk.FontSizeSM,
				Rows:     3,
			}).TextColor(color)
		})
	})
	return panel
}
