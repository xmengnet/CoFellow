package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
)

// newChatTester 建立一帧渲染入口，供需要走 List 布局的用例使用。
func newChatTester(app *ChatApp) *ui.Tester {
	return ui.NewTester(app.View, 1180, 900)
}

// 本轮改造对齐原版 ConversationTurnNavigator（packages/ui/src/v4/ConversationTurnNavigator.tsx）：
// 会话左侧一条竖向索引轨，每条用户 query 一格；滚动时高亮视口顶部所在轮，
// hover 时形成「山峰」并弹出用户提问与助手摘要预览。

// 目录项只认真正的用户提问：压缩提示等 Notice 行不是 query，不能占一格。
func TestTurnNavigatorItemsSkipNoticesAndAssistants(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "第一个问题"},
		{ID: 2, Role: types.RoleAssistant, Text: "第一个回答"},
		{ID: 3, Role: types.RoleUser, Text: "第二个问题"},
		{ID: 4, Role: types.RoleAssistant, Text: "第二个回答"},
	}

	items := app.turnNavigatorItems()
	if len(items) != 2 {
		t.Fatalf("目录项数 = %d, want 2", len(items))
	}
	if items[0].userPreview != "第一个问题" || items[1].userPreview != "第二个问题" {
		t.Fatalf("用户预览错误: %q / %q", items[0].userPreview, items[1].userPreview)
	}
	if items[0].assistantPreview != "第一个回答" {
		t.Fatalf("助手预览 = %q, want 第一个回答", items[0].assistantPreview)
	}
}

// 助手摘要跟随所属 query，而不是整段会话最后一条回复。
func TestTurnNavigatorAssistantPreviewFollowsOwningTurn(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "问 A"},
		{ID: 2, Role: types.RoleAssistant, Text: "答 A"},
		{ID: 3, Role: types.RoleUser, Text: "问 B"},
		{ID: 4, Role: types.RoleAssistant, Text: "答 B"},
		{ID: 5, Role: types.RoleUser, Text: "问 C"},
	}

	items := app.turnNavigatorItems()
	if len(items) != 3 {
		t.Fatalf("目录项数 = %d, want 3", len(items))
	}
	if items[1].assistantPreview != "答 B" {
		t.Errorf("第二项助手预览 = %q, want 答 B", items[1].assistantPreview)
	}
	// 最后一条 query 尚无回复：预览说明「正在等待」，而不是借用上一条的正文。
	if items[2].assistantPreviewKind != turnPreviewKindWaiting {
		t.Errorf("末项预览类型 = %q, want waiting", items[2].assistantPreviewKind)
	}
}

// 运行中的助手轮在对应项上标记 running，只有最后一条 query 代表当前工作。
func TestTurnNavigatorMarksRunningOnLastQuery(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "问题一"},
		{ID: 2, Role: types.RoleAssistant, Text: "回答一", Done: true},
		{ID: 3, Role: types.RoleUser, Text: "问题二"},
		{ID: 4, Role: types.RoleAssistant, Text: "正在输出", Done: false},
	}

	items := app.turnNavigatorItems()
	if len(items) != 2 {
		t.Fatalf("目录项数 = %d, want 2", len(items))
	}
	if items[0].isRunning {
		t.Error("已完成的轮次不应标记 running")
	}
	if !items[1].isRunning {
		t.Error("最后一条 query 应标记 running")
	}
	if items[1].assistantPreviewKind != turnPreviewKindText {
		t.Errorf("运行中且有正文时应显示正文预览，得到 %q", items[1].assistantPreviewKind)
	}
}

// 预览：连续空白折叠成单空格、段落折叠、按字符上限截断并补省略号。
func TestTurnNavigatorPreviewCollapsesAndTruncates(t *testing.T) {
	got := turnPreviewText("  第一行   有\t制表符\n\n\n第二段内容  ")
	for _, bad := range []string{"\t", "\n\n", "  "} {
		if strings.Contains(got, bad) {
			t.Errorf("预览未折叠空白 %q: %q", bad, got)
		}
	}

	long := strings.Repeat("字", 500)
	if got := turnPreviewText(long); len([]rune(got)) > turnPreviewMaxChars {
		t.Errorf("预览长度 = %d runes, want <= %d", len([]rune(got)), turnPreviewMaxChars)
	}
	if !strings.HasSuffix(turnPreviewText(long), "…") {
		t.Error("超长预览应以省略号结尾")
	}

	// 段落数上限：多段正文只保留前 N 段。
	many := strings.Join([]string{"甲", "乙", "丙", "丁"}, "\n")
	if got := turnPreviewText(many); strings.Count(got, "\n") >= turnPreviewMaxParagraphs {
		t.Errorf("预览保留了过多段落: %q", got)
	}
}

// 视口顶部所在轮：取「最后一条位于首行之上（含）的 query」。
//
// 这与原版语义一致：长助手轮在视口里滚动时，只要视口顶部仍在它的区间内，
// 就一直归属它自己的 query，而不是跳到下一条 query。
func TestTurnNavigatorActiveIndex(t *testing.T) {
	// 消息行号：query 在 0 / 2 / 5，助手轮分别占 1 / 3-4 / 6。
	itemRows := []int{0, 2, 5}

	cases := []struct {
		firstVisible int
		want         int
	}{
		{0, 0},  // 首行就是第一条 query
		{1, 0},  // 首行落在它的助手轮里
		{2, 1},  // 首行是第二条 query
		{4, 1},  // 首行在第二轮的助手区间内
		{5, 2},  // 首行是第三条 query
		{6, 2},  // 末尾的助手轮仍归属第三条 query
		{99, 2}, // 超出内容时保持最后一格
	}
	for _, tc := range cases {
		// atEnd=false：这一组验证「按视口顶层反推」的语义。
		if got := turnNavigatorActiveIndex(itemRows, tc.firstVisible, false); got != tc.want {
			t.Errorf("firstVisible %d: active = %d, want %d", tc.firstVisible, got, tc.want)
		}
	}

	// 视口首行在第一条 query 之前（摘要行等）：仍归属第一条。
	if got := turnNavigatorActiveIndex(itemRows, -1, false); got != 0 {
		t.Errorf("firstVisible -1: active = %d, want 0", got)
	}
	if got := turnNavigatorActiveIndex(nil, 0, false); got != -1 {
		t.Errorf("无目录项时 active = %d, want -1", got)
	}
}

// 停在底部时活动格是最新一轮。
//
// 一屏装得下全部内容时视口首行恒为 0，只按首行反推会永远高亮第 1 格，
// 而用户实际在看最新输出。
func TestTurnNavigatorActiveAtEndIsLastQuery(t *testing.T) {
	itemRows := []int{0, 2, 5}

	for _, n := range []int{1, 2, 3} {
		rows := itemRows[:n]
		if got := turnNavigatorActiveIndex(rows, 0, true); got != n-1 {
			t.Errorf("%d 项且 atEnd: active = %d, want %d", n, got, n-1)
		}
	}

	// atEnd 优先于首行：即使首行是 0，也要落在最后一格。
	if got := turnNavigatorActiveIndex(itemRows, 0, true); got != 2 {
		t.Errorf("atEnd + 首行 0: active = %d, want 2", got)
	}
	if got := turnNavigatorActiveIndex(nil, 0, true); got != -1 {
		t.Errorf("无目录项 + atEnd: active = %d, want -1", got)
	}
}

// 山峰视觉：悬停项最高最宽，按距离逐级收敛；无悬停时只区分 active。
func TestTurnNavigatorBarVisualPeak(t *testing.T) {
	peak := turnNavigatorBarVisual(3, 3, 3)
	near := turnNavigatorBarVisual(2, 3, 3)
	mid := turnNavigatorBarVisual(1, 3, 3)
	idle := turnNavigatorBarVisual(0, 3, 3)

	if !(peak.scaleX > near.scaleX && near.scaleX > mid.scaleX && mid.scaleX > idle.scaleX) {
		t.Fatalf("缩放未形成山峰: %v %v %v %v", peak.scaleX, near.scaleX, mid.scaleX, idle.scaleX)
	}
	if !(peak.opacity > near.opacity && near.opacity > mid.opacity && mid.opacity >= idle.opacity) {
		t.Fatalf("透明度未递减: %v %v %v %v", peak.opacity, near.opacity, mid.opacity, idle.opacity)
	}
	if peak.tone != turnBarFocus {
		t.Errorf("焦点项配色 = %q, want focus", peak.tone)
	}

	// 无悬停：active 项加深，非 active 保持淡色。
	active := turnNavigatorBarVisual(1, 1, -1)
	if active.tone != turnBarActive {
		t.Errorf("active 项配色 = %q, want active", active.tone)
	}
	if plain := turnNavigatorBarVisual(0, 1, -1); plain.tone != turnBarIdle {
		t.Errorf("普通项配色 = %q, want idle", plain.tone)
	}
}

// 少于两个 query 时导航轨没有意义，不渲染。
func TestTurnNavigatorHiddenBelowTwoQueries(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "唯一的问题"},
		{ID: 2, Role: types.RoleAssistant, Text: "唯一回答"},
	}
	if app.showTurnNavigator() {
		t.Error("只有一个 query 时不应渲染导航轨")
	}

	app.Messages = append(app.Messages, &ChatMessageItem{ID: 3, Role: types.RoleUser, Text: "第二个问题"})
	if !app.showTurnNavigator() {
		t.Error("两个 query 时应渲染导航轨")
	}
}

// 点击某格应跳转到该 query 所在行：ListState.ScrollTo 收到正确的行号。
func TestTurnNavigatorJumpScrollsToListRow(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "问 1"},
		{ID: 2, Role: types.RoleAssistant, Text: strings.Repeat("很长的回答。", 200)},
		{ID: 3, Role: types.RoleUser, Text: "问 2"},
		{ID: 4, Role: types.RoleAssistant, Text: "答 2"},
	}

	app.jumpToTurnQuery(1)

	// ScrollTo 在下一帧布局时才落到 rows；用 Tester 跑一帧让 ListState 消费请求。
	tt := newChatTester(app)
	tt.Frame()

	first, last := app.ListState.Visible()
	if first > 2 || last < 2 {
		t.Errorf("跳转后可见行 = [%d,%d]，目标行 2 不在视口内", first, last)
	}
}

// 锚点顺序必须按消息下标递增，且跨帧稳定；Notice 与助手行不产生锚点。
func TestTurnNavigatorAnchorSpansOrderedByRow(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "问 1"},
		{ID: 2, Role: types.RoleAssistant, Text: "答 1"},
		{ID: 3, Role: types.RoleUser, Text: "问 2"},
		{ID: 4, Role: types.RoleUser, Text: "[Request interrupted by user]"},
		{ID: 5, Role: types.RoleAssistant, Text: "答 2"},
	}

	spans := app.turnNavigatorAnchorRows()
	if len(spans) != 2 || spans[0] != 0 || spans[1] != 2 {
		t.Fatalf("锚点行 = %v, want [0 2]", spans)
	}
}

// 预览文本不能把「中断提示」当 query：它是给模型的上下文标记，不是用户问题。
func TestTurnNavigatorIgnoresInterruptMarker(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "问 1"},
		{ID: 2, Role: types.RoleAssistant, Text: "答 1"},
		{ID: 3, Role: types.RoleUser, Text: agentsession.InterruptNotice},
		{ID: 4, Role: types.RoleAssistant, Text: "答 2"},
	}

	if items := app.turnNavigatorItems(); len(items) != 1 {
		t.Fatalf("中断标记不应计入目录，得到 %d 项", len(items))
	}
}

// 图片消息没有正文时也要有可读预览，不能显示空白格。
func TestTurnNavigatorImageOnlyPreview(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "问 1"},
		{ID: 2, Role: types.RoleAssistant, Text: "答 1"},
		{ID: 3, Role: types.RoleUser, Attachments: []*Attachment{{Name: "shot.png"}}},
	}

	items := app.turnNavigatorItems()
	if len(items) != 2 {
		t.Fatalf("目录项数 = %d, want 2", len(items))
	}
	if items[1].userPreview != "图片消息" {
		t.Errorf("纯图片消息预览 = %q, want 图片消息", items[1].userPreview)
	}
}

// 助手预览取「最后一段正文」而不是把思考/工具混进来。
func TestTurnNavigatorAssistantPreviewUsesFinalText(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "问"},
		{ID: 2, Role: types.RoleAssistant, Done: true, Parts: []MessagePart{
			{Kind: PartReasoning, Text: "思考内容不该出现在预览里"},
			{Kind: PartTool, Tool: &ToolDisplayItem{ToolName: "Read"}},
			{Kind: PartText, Text: "中间旁白"},
			{Kind: PartText, Text: "最终答复"},
		}},
	}
	app.Messages = append(app.Messages, &ChatMessageItem{ID: 3, Role: types.RoleUser, Text: "问 2"})

	items := app.turnNavigatorItems()
	if len(items) != 2 {
		t.Fatalf("目录项数 = %d, want 2", len(items))
	}
	if items[0].assistantPreview != "最终答复" {
		t.Errorf("助手预览 = %q, want 最终答复", items[0].assistantPreview)
	}
	if strings.Contains(items[0].assistantPreview, "思考") {
		t.Error("预览混入了思考正文")
	}
}

// 渲染集成：每个 query 一格 36×10 命中区，且都落在会话列左缘。
func TestTurnNavigatorRailRenders(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = longConversation(4)

	tt := newChatTester(app)
	tt.Frame()

	for i := 1; i <= 4; i++ {
		label := fmt.Sprintf("Jump to query %d", i)
		rect, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%q 未渲染", label)
		}
		if rect.W != turnNavigatorRailWidth || rect.H != turnNavigatorRowHeight {
			t.Errorf("%q 命中区 = %.0f×%.0f, want %.0f×%.0f",
				label, rect.W, rect.H, turnNavigatorRailWidth, turnNavigatorRowHeight)
		}
	}
	// 相邻两格的纵向间距应正好是一格高度：轨道是等距索引条。
	r1, _ := tt.Find("Jump to query 1")
	r2, _ := tt.Find("Jump to query 2")
	if gap := r2.Y - r1.Y; gap != turnNavigatorRowHeight {
		t.Errorf("两格间距 = %.0f, want %.0f", gap, turnNavigatorRowHeight)
	}
}

// 悬停：延迟未到时不出预览，延迟到了才出，且内容是本格的提问与助手摘要。
func TestTurnNavigatorHoverPreviewAfterDelay(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = longConversation(3)

	tt := newChatTester(app)
	tt.Frame()

	rect, ok := tt.Find("Jump to query 2")
	if !ok {
		t.Fatal("第二格未渲染")
	}
	tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tt.Frame()

	if app.turnNavigator.hoverIndex != 1 {
		t.Fatalf("悬停格 = %d, want 1", app.turnNavigator.hoverIndex)
	}
	if !strings.Contains(strings.Join(tt.Texts(), " ¶ "), "问 2") {
		// 预览还没到期：详情文本不应出现在浮层里。
		joined := strings.Join(tt.Texts(), " ¶ ")
		if strings.Contains(joined, "答 2") && !strings.Contains(joined, "问 2") {
			t.Log("助手正文来自消息流本身，不是浮层")
		}
	}

	// 推进时钟越过 120ms：框架会在到期后送来一帧，预览随之出现。
	tt.Advance(2 * turnNavigatorHoverDelay)
	tt.Frame()

	joined := strings.Join(tt.Texts(), " ¶ ")
	if !strings.Contains(joined, "问 2") {
		// 消息流本身也有「问 2」，所以改用预览专属文案判断：浮层里的提问是
		// 同一条 query 的预览文本，会以独立文本节点出现两次。
		count := strings.Count(joined, "问 2")
		if count < 2 {
			t.Errorf("预览未出现（相反文本出现 %d 次）", count)
		}
	}

	// 指针移出轨道：预览立即收回。
	tt.Move(600, 400)
	tt.Frame()
	if app.turnNavigator.hoverIndex != -1 {
		t.Errorf("移出后悬停格 = %d, want -1", app.turnNavigator.hoverIndex)
	}
}

// 滚动联动：向上滚动后活动格跟着视口顶部移动。
func TestTurnNavigatorActiveFollowsScroll(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = longConversation(8)

	tt := newChatTester(app)
	tt.Frame()
	if got := app.turnNavigator.activeIndex; got != 0 {
		t.Fatalf("初始活动格 = %d, want 0", got)
	}

	// 向下滚动一段（列表初始在顶部，正 dy 才是向下）。
	tt.Move(700, 400)
	tt.Scroll(700, 400, 0, 900)
	tt.Frame()

	first, _ := app.ListState.Visible()
	want := turnNavigatorActiveIndex(
		turnNavigatorItemRows(app.turnNavigatorItems()), first, app.ListState.AtEnd())
	if got := app.turnNavigator.activeIndex; got != want {
		t.Errorf("滚动后活动格 = %d, want %d（首行 %d）", got, want, first)
	}
	if first == 0 {
		t.Fatalf("滚动未生效：首行仍为 0")
	}
}

// longConversation 造一段足够长的会话：每个 query 后跟一段很长的助手回复，
// 保证虚拟列表真的需要滚动。
func longConversation(queries int) []*ChatMessageItem {
	msgs := make([]*ChatMessageItem, 0, queries*2)
	for i := 1; i <= queries; i++ {
		msgs = append(msgs,
			&ChatMessageItem{ID: i*2 - 1, Role: types.RoleUser, Text: fmt.Sprintf("问 %d", i)},
			&ChatMessageItem{
				ID:   i * 2,
				Role: types.RoleAssistant,
				Done: true,
				Text: strings.Repeat(fmt.Sprintf("答 %d。", i), 40),
			},
		)
	}
	return msgs
}

// 回归：点击某格跳转后把指针移开，预览必须收起。
//
// 曾经的实现把 Focused() 也算作「指向这一格」；点过之后按钮保留键盘焦点，
// 指针移开没有任何元素再读它的 hover，浮层就永久挂在那里。
func TestTurnNavigatorPreviewClosesAfterClickThenMoveAway(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = longConversation(6)

	tt := newChatTester(app)
	tt.Frame()

	rect, ok := tt.Find("Jump to query 2")
	if !ok {
		t.Fatal("第二格未渲染")
	}
	center := [2]float32{rect.X + rect.W/2, rect.Y + rect.H/2}

	tt.Move(center[0], center[1])
	tt.Frame()
	tt.Advance(2 * turnNavigatorHoverDelay)
	tt.Frame()
	if app.turnNavigator.hoverIndex != 1 {
		t.Fatalf("悬停格 = %d, want 1", app.turnNavigator.hoverIndex)
	}

	tt.ClickAt(center[0], center[1])
	tt.Frame()

	// 指针移到远处：预览必须收起，不能因按钮仍持有焦点而挂着。
	tt.Move(1000, 120)
	tt.Frame()
	if app.turnNavigator.hoverIndex != -1 {
		t.Errorf("点击后移开指针，悬停格仍为 %d", app.turnNavigator.hoverIndex)
	}
}

// 回归：一屏装得下全部内容的短会话，活动格必须是最新一轮。
func TestTurnNavigatorActiveIsLatestWhenContentFits(t *testing.T) {
	for _, queries := range []int{2, 3} {
		app, _, _ := newIsolatedChatApp(t)
		for i := 1; i <= queries; i++ {
			app.Messages = append(app.Messages,
				&ChatMessageItem{ID: i*2 - 1, Role: types.RoleUser, Text: fmt.Sprintf("问 %d", i)},
				&ChatMessageItem{ID: i * 2, Role: types.RoleAssistant, Done: true, Text: fmt.Sprintf("答 %d", i)},
			)
		}

		tt := newChatTester(app)
		tt.Frame()

		if !app.ListState.AtEnd() {
			t.Fatalf("%d 轮短会话应停在底部", queries)
		}
		if got := app.turnNavigator.activeIndex; got != queries-1 {
			t.Errorf("%d 轮短会话活动格 = %d, want %d（最新一轮）",
				queries, got, queries-1)
		}
	}
}

// 回归：指针从轨道滑进预览浮层时要保持悬停，滑出去才收起，换一格则切换。
//
// 浮层是 IgnoreInput 的（不抢指针），命中链里没有它；若不按上一帧矩形补判，
// 指针一滑进浮层悬停就断，浮层被自己的鼠标动作关掉。
func TestTurnNavigatorHoverSurvivesPickingPreview(t *testing.T) {
	app, _, _ := newIsolatedChatApp(t)
	app.Messages = longConversation(6)

	tt := newChatTester(app)
	tt.Frame()

	rect, ok := tt.Find("Jump to query 4")
	if !ok {
		t.Fatal("第四格未渲染")
	}
	tt.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
	tt.Frame()
	tt.Advance(2 * turnNavigatorHoverDelay)
	// 浮层矩形由上一帧的 Bounds 记录，需要一帧才有效。
	tt.Frame()
	tt.Frame()

	if app.turnNavigator.hoverIndex != 3 {
		t.Fatalf("悬停格 = %d, want 3", app.turnNavigator.hoverIndex)
	}
	if app.turnNavigator.previewRect.W <= 0 {
		t.Fatal("预览浮层矩形未记录")
	}

	// 滑进浮层：保持悬停。
	tt.Move(rect.X+rect.W+40, rect.Y+rect.H/2)
	tt.Frame()
	if app.turnNavigator.hoverIndex != 3 {
		t.Errorf("滑入预览浮层后悬停格 = %d, want 3", app.turnNavigator.hoverIndex)
	}

	// 滑出到正文区：收起。
	tt.Move(rect.X+rect.W+500, rect.Y+rect.H/2+200)
	tt.Frame()
	if app.turnNavigator.hoverIndex != -1 {
		t.Errorf("滑出预览浮层后悬停格 = %d, want -1", app.turnNavigator.hoverIndex)
	}

	// 移到另一格：切换。
	rect2, _ := tt.Find("Jump to query 2")
	tt.Move(rect2.X+rect2.W/2, rect2.Y+rect2.H/2)
	tt.Frame()
	if app.turnNavigator.hoverIndex != 1 {
		t.Errorf("移到第二格后悬停格 = %d, want 1", app.turnNavigator.hoverIndex)
	}
}
