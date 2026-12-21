package ui

import (
	"strings"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 本文件承载子智能体的「右侧面板详情」视图（parity spec §10.4）。
//
// 为什么单独开一种 Tab：工具卡的展开体只有 320px 高，长报告要滚来滚去；
// 侧栏能给全高视图，同时保留状态/步数/最近工具这些运行期信息。
// 不复用 Terminal Tab——终端渲染器会按 `$` 前缀与 error 关键字给行文本着色，
// 子代理报告天然含这些词，会被误判成命令输出。

// sidePaneSubagentTabID 是每个实例固定的 Tab ID：同一子代理重复打开只聚焦。
func sidePaneSubagentTabID(agentID string) string {
	return "subagent:" + agentID
}

// loadSubagentChildSessionFor 反查子智能体对应的只读子会话 ID。
//
// 两条来源，顺序不能反：
//  1. AgentID 直接命中（运行时卡与落盘记录都写它）；
//  2. 历史回填的卡可能缺 AgentID，用工具调用 ID 反查（它由内核在派生时写入）。
//
// 为什么显式传父会话：侧栏 tab 属于某个会话（OpenSubagentTab 时已确定），
// 而 app.CurrentSession 可能已经切走。继续读 CurrentSession 会让「切到别的会话
// 再回来看这个 tab」反查到错误的父会话，从而拿不到子会话、退回摘要视图。
//
// 返回空串表示这次执行没有落盘（旧数据或落盘失败），调用方退回摘要视图。
func (app *ChatApp) loadSubagentChildSessionFor(parentID, agentID, toolCallID string) string {
	app.mu.Lock()
	svc := app.Service
	if parentID == "" && app.CurrentSession != nil {
		parentID = app.CurrentSession.ID
	}
	app.mu.Unlock()
	if svc == nil || parentID == "" {
		return ""
	}

	items, err := svc.ListSubagents(parentID)
	if err != nil {
		return ""
	}
	for _, item := range items {
		if agentID != "" && item.AgentID == agentID {
			return item.ChildSessionID
		}
	}
	// AgentID 在历史卡上可能缺失：用工具调用 ID 反查（它由内核在派生时写入）。
	if toolCallID != "" {
		for _, item := range items {
			if item.ParentToolCallID == toolCallID {
				return item.ChildSessionID
			}
		}
	}
	return ""
}

// currentSessionID 返回当前打开会话的 ID（草稿态返回空串）。
func (app *ChatApp) currentSessionID() string {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.CurrentSession == nil {
		return ""
	}
	return app.CurrentSession.ID
}

// hydrateSubagentTab 按子会话历史填充 tab 的消息列表。
//
// 与主对话共用 hydrateMessages：同一份 transcript 在侧栏与主会话里必须
// 呈现相同的轮次切分，否则用户会看到「同一个助手回复在两个地方长得不一样」。
func (app *ChatApp) hydrateSubagentTab(data *SubagentTabData, history []types.ModelMessage) {
	if data == nil {
		return
	}
	data.Messages = hydrateMessages(history, hydrateOptions{
		nextMsgID: func() int {
			data.nextMsgID++
			return data.nextMsgID
		},
	})
	data.markRunningTail(history)
}

// markRunningTail 把「仍在运行」的末尾轮标回未完成。
//
// 为什么必须在水合时就标记：子会话落盘只写稳定前缀（未闭合的工具调用一律
// 不写），hydrateMessages 因此会把正在跑的末尾轮算成 Done。详情页第一帧
// 会画成收起的「已工作 不到 1 秒」，等第一个流式增量到达才被
// ensureActiveSubagentAssist 翻回「工作中」并强制展开——用户看到的就是
// 「先折叠、过一会儿自己展开」的跳变。
//
// 原版把运行态挂在会话投影上（ConversationTurnGroup: open = turnRunning || …），
// 打开第一帧就是展开的。这里按同一口径在入口处定态：之后整轮保持展开，
// 直到 turn.finished 重新水合才回落成「已工作 N 秒」。
//
// 只在「最后一条真实用户消息之后已经产生 assistant 消息」时标记：
// 用户刚插话、assistant 还没起跑时，末尾那条已完成的轮次不能被误翻成运行中。
func (data *SubagentTabData) markRunningTail(history []types.ModelMessage) {
	if data == nil || !data.Streaming || !hasAssistantAfterLastUser(history) {
		return
	}
	for i := len(data.Messages) - 1; i >= 0; i-- {
		m := data.Messages[i]
		if m == nil {
			continue
		}
		if m.Role != types.RoleAssistant {
			return
		}
		m.Done = false
		// 子会话历史不落盘轮次耗时（messages 表没有 duration 列），水合出来的
		// TurnDurationMs 只能来自最后一条 assistant 的单步耗时。运行中拿它当
		// 整轮工时会让「工作中 N 秒」定格，必须清掉、改用起点推算的实时计时。
		m.TurnDurationMs = 0
		if m.TurnStartedAt.IsZero() {
			if started := runningTurnStartedAt(history); !started.IsZero() {
				m.TurnStartedAt = started
			} else {
				m.TurnStartedAt = time.Now()
			}
		}
		return
	}
}

// hasAssistantAfterLastUser 报告 transcript 最后一条真实用户消息之后是否已产出
// assistant 消息。子会话里的 synthetic user 是宿主注入的上下文，不开启新轮。
func hasAssistantAfterLastUser(history []types.ModelMessage) bool {
	for i := len(history) - 1; i >= 0; i-- {
		switch history[i].Role {
		case types.RoleAssistant:
			return true
		case types.RoleUser:
			if !history[i].Synthetic {
				return false
			}
		}
	}
	return false
}

// runningTurnStartedAt 从子会话 transcript 反推末尾这段运行轮的起点。
//
// 子会话没有 turn header，能用的只有消息时间：最后一条真实用户消息
// （首次 prompt 或运行中 steer）就是这一段的时间线起点；它的 CreatedAt
// 缺失时（记录器建会话时没写）退到其后第一条带时间的消息。
// 返回零值表示整段都没有时间戳，由调用方回落到打开时刻。
func runningTurnStartedAt(history []types.ModelMessage) time.Time {
	start := -1
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == types.RoleUser && !history[i].Synthetic {
			start = i
			break
		}
	}
	if start < 0 {
		return time.Time{}
	}
	if !history[start].CreatedAt.IsZero() {
		return history[start].CreatedAt
	}
	for i := start + 1; i < len(history); i++ {
		if !history[i].CreatedAt.IsZero() {
			return history[i].CreatedAt
		}
	}
	return time.Time{}
}

// OpenSubagentTab 打开或聚焦子智能体详情（从工具卡的「展开到右侧面板」进入）。
// 数据来自卡片上已有的进度与报告，不阻塞地读 Runtime 实例表。
func (app *ChatApp) OpenSubagentTab(tool *ToolDisplayItem) {
	if tool == nil {
		return
	}
	agentID := ""
	if tool.Subagent != nil {
		agentID = tool.Subagent.AgentID
	}
	if agentID == "" {
		// 历史回填的卡没有运行时进度：用调用 ID 当标签，避免和别的卡混在一起。
		agentID = tool.ToolCallID
	}

	title := locales.SubagentPaneTitle()
	if tool.Subagent != nil && tool.Subagent.Description != "" {
		title = tool.Subagent.Description
	} else if _, description := parseAgentInput(tool.Input); description != "" {
		title = description
	}

	toolType, _ := parseAgentInput(tool.Input)
	if tool.Subagent != nil && tool.Subagent.Type != "" {
		toolType = tool.Subagent.Type
	}
	prompt := parseJSONField(tool.Input, "prompt")

	status, _ := subagentPresentation(tool, tool.Subagent)
	data := &SubagentTabData{
		AgentID:      agentID,
		SubagentType: toolType,
		Description:  title,
		Status:       status,
		Prompt:       prompt,
		Report:       subagentReport(tool.Output),
	}
	if tool.Subagent != nil {
		data.Steps = tool.Subagent.Step
		if tool.Subagent.RecentTool != "" {
			data.RecentTools = []string{tool.Subagent.RecentTool}
		}
		if len(tool.Subagent.Activity) > 0 {
			data.RecentText = strings.Join(tool.Subagent.Activity, "")
		}
	}
	// 运行态必须在水合之前定下来：hydrateSubagentTab 据此把末尾仍在跑的一轮
	// 标回未完成，否则第一帧画成收起的「已工作 N 秒」，等第一个流式增量
	// 才被翻开（用户报障的「先折叠、过一会儿自己展开」）。
	data.Streaming = status == "Running"

	// 反查只读子会话并按它的历史填充消息：这是「像对话一样看输出」的主体。
	// 查不到（旧数据 / 落盘失败 / 非子会话环境）时保持空，渲染层退回摘要视图，
	// 但保留 ParentSessionID——记录器是异步写入的，打开面板那一刻子会话可能
	// 还没落库。渲染层会在仍处于兜底视图时按这个 ID 再试一次自愈（见
	// retrySubagentChildLookup），否则一次瞬时未命中就会永久停在摘要视图。
	if parentID := app.currentSessionID(); parentID != "" {
		data.ParentSessionID = parentID
	}
	data.lookupAgentID = agentID
	data.lookupToolCallID = tool.ToolCallID
	if childID := app.loadSubagentChildSessionFor(data.ParentSessionID, agentID, tool.ToolCallID); childID != "" {
		data.ChildSessionID = childID
		if history := app.loadSubagentHistory(childID); len(history) > 0 {
			app.hydrateSubagentTab(data, history)
		}
	}
	// 首查没拿到可渲染的对话就安排退避重试。两种常见的瞬时未命中：
	// 子会话还没建（记录器在 Spawn 里异步创建），或会话已建但记录器
	// 还没写第一批消息（快照间隔 3s）。不重试的话，这个 tab 会永远
	// 停在摘要视图——用户看到的就是「明明有完整对话却只显示摘要」。
	if len(data.Messages) == 0 {
		data.scheduleChildLookup()
	}

	app.OpenSidePaneTab(&SidePaneTab{
		ID:       sidePaneSubagentTabID(agentID),
		Kind:     SidePaneTabSubagent,
		Title:    title,
		Subtitle: locales.SubagentPaneSubtitle(),
		Closable: true,
		Data:     data,
	})
}

// loadSubagentHistory 读子会话的完整 transcript（只读）。
//
// 读不到时返回 nil 而不是报错：侧栏会退回摘要视图，用户至少还能看到
// 状态、最近工具与最终报告，不会因为一次读盘失败就永远打不开。
func (app *ChatApp) loadSubagentHistory(childSessionID string) []types.ModelMessage {
	app.mu.Lock()
	store := app.SessionStore
	app.mu.Unlock()
	if store == nil || childSessionID == "" {
		return nil
	}
	sess, err := store.LoadSession(childSessionID)
	if err != nil || sess == nil {
		return nil
	}
	return sess.Messages
}

// renderSubagentView 子智能体详情。
//
// 主路径（对齐原版 SubagentSessionSidePane）：把子会话的完整对话按主对话的
// 渲染规则画出来（Markdown 正文、折叠思考、工具卡、用户气泡），并且**不加**
// 「类型 / 步数 / 最近工具」这类摘要头——原版详情就是一段只读会话，状态与进度
// 由会话内的行本身表达。兜底路径：没有子会话（旧数据 / 落盘失败）时才退回
// 摘要块 + 状态头，至少能看到任务、最近工具与最终报告。
func (app *ChatApp) renderSubagentView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	data, _ := tab.Data.(*SubagentTabData)
	if data == nil {
		data = &SubagentTabData{}
	}

	// 自愈：仍停在摘要视图时，按退避重试反查子会话。
	// 必须在渲染前做——查到之后同一帧就能走主路径，用户不会看到
	// 「先兜底、过一会儿才变成对话」的跳变。
	app.retrySubagentChildLookup(data)

	ui.Column(c).Fill().Children(func() {
		if len(data.Messages) > 0 {
			app.renderSubagentConversation(c, tab, data)
			return
		}
		// 只有「拿不到可渲染子会话」才显示状态头 + 摘要块。
		app.renderSubagentHeader(c, tk, data)
		app.renderSubagentFallback(c, tk, data)
	})
}

// 子智能体详情的消息列宽度契约。
//
// 侧栏是按面板宽度排版的容器，不是窗口：内容必须跟着面板收缩，否则面板
// 比上限窄时右侧会被外层的 Clip() 切掉一块（现场：工具卡右缘的展开箭头
// 只剩半个、状态徽标贴着切边）。原版这里是容器查询（容器宽 + w-full），
// mygo 没有容器查询，只能显式把面板宽度传进去。
//
// 上限 720 保持不变：面板可以拖得很宽（最宽 = 窗口 − 侧栏 − 会话列最小宽），
// 但阅读型正文超过 ~720 就会拉成长行，反而不如居中窄列好读。
const (
	// subagentConversationMaxWidth 是正文列宽度上限。
	subagentConversationMaxWidth float32 = 720
	// subagentConversationMinWidth 是正文列下限：再窄正文就只剩几个字一行，
	// 宁可让水平内边距先被吃掉，也不让 Markdown 挤成竖排。
	subagentConversationMinWidth float32 = 220
	// subagentConversationPaddingX 是正文列左右内边距之和（Padding(14, 16)）。
	subagentConversationPaddingX float32 = 16 * 2
)

// subagentPaneContentWidth 由右侧面板宽度换算出正文列宽度。
//
// 纯函数：宽度换算不依赖渲染上下文，便于用表格测试锁住契约
// （面板 240/420/800/1440 各自应该得到什么宽度）。
func subagentPaneContentWidth(paneWidth float32) float32 {
	width := paneWidth - subagentConversationPaddingX
	return min(max(width, subagentConversationMinWidth), subagentConversationMaxWidth)
}

// maxChildLookupAttempts 是自愈重试的次数上限。
//
// 取 6 次（0.5s/1s/2s/4s/8s/16s，合计约半分钟）：
// 覆盖「记录器刚建好子会话」「SQLite 短暂写锁」这类瞬时失败，
// 又不至于让真正没有子会话的旧数据永远每帧打库。
const maxChildLookupAttempts = 6

// childLookupBackoff 返回第 n 次重试的等待时长（封顶 30s）。
func childLookupBackoff(attempt int) time.Duration {
	if attempt <= 0 {
		return 0
	}
	d := time.Duration(1<<uint(attempt-1)) * 500 * time.Millisecond
	if d > 30*time.Second {
		return 30 * time.Second
	}
	return d
}

// scheduleChildLookup 安排下一次反查（调用方持有 data，不需要锁）。
//
// 只要还没拿到可渲染的消息就算「未完成」：可能子会话还没建（ChildSessionID
// 为空），也可能会话已建但记录器还没写第一批消息（3s 间隔快照）。两种情况
// 都必须重试，否则会停在兜底视图。
func (data *SubagentTabData) scheduleChildLookup() {
	if data == nil || len(data.Messages) > 0 {
		return
	}
	if data.childLookupAttempts >= maxChildLookupAttempts {
		return
	}
	data.childLookupAttempts++
	data.nextChildLookup = time.Now().Add(childLookupBackoff(data.childLookupAttempts))
}

// retrySubagentChildLookup 在兜底视图里按退避重查子会话与它的消息。
//
// 由渲染线程调用：查到后直接填充 data（与 OpenSubagentTab 的填充路径相同），
// 同一帧即切换到对话视图。两条恢复路径：
//  1. ChildSessionID 为空 → 反查会话 ID，再读消息；
//  2. ChildSessionID 已有但消息为空（记录器还没写快照）→ 只重读消息。
func (app *ChatApp) retrySubagentChildLookup(data *SubagentTabData) {
	if data == nil || len(data.Messages) > 0 {
		return
	}
	if data.childLookupAttempts == 0 || data.childLookupAttempts > maxChildLookupAttempts {
		return
	}
	if !data.nextChildLookup.IsZero() && time.Now().Before(data.nextChildLookup) {
		return
	}

	childID := data.ChildSessionID
	if childID == "" {
		childID = app.loadSubagentChildSessionFor(data.ParentSessionID, data.lookupAgentID, data.lookupToolCallID)
	}
	if childID == "" {
		data.scheduleChildLookup()
		return
	}
	data.ChildSessionID = childID
	// 与 OpenSubagentTab 同一口径：运行态先于水合确定，末尾运行轮才不会
	// 先被画成「已工作 N 秒」再翻转。
	if data.Status == "Running" {
		data.Streaming = true
	}

	if history := app.loadSubagentHistory(childID); len(history) > 0 {
		app.hydrateSubagentTab(data, history)
	}
	if len(data.Messages) == 0 {
		// 会话有了但还没有可渲染的消息：继续退避重试，别停在兜底视图。
		data.scheduleChildLookup()
	}
}

// renderSubagentHeader 兜底视图的状态条：类型 + 描述 + 步数 + 状态徽标。
//
// 只在「拿不到可渲染的子会话」时出现；主路径（对齐原版）直接画只读会话、
// 不加这个摘要头。只有描述可收缩，类型药丸/步数/状态徽标一律 Shrink(0)。
func (app *ChatApp) renderSubagentHeader(c *ui.Context, tk *theme.Tokens, data *SubagentTabData) {
	sidePaneHeaderRow(c, tk).Children(func() {
		icon := lucide.Bot()
		spinning := false
		if data.Status == "Running" {
			icon = lucide.LoaderCircle()
			spinning = true
		}
		sidePaneHeaderChip(display.Icon(c, icon, display.IconProps{Size: display.IconSmall, Spin: spinning}).TextColor(tk.TextSecondary))
		if label := subagentTypeLabel(data.SubagentType); label != "" {
			// 与消息流里的子代理卡保持一致用 Gray：类型不是运行状态，
			// 用 Processing 蓝会和 Running 徽标撞语义（同一屏上两种蓝）。
			sidePaneHeaderChip(display.Tag(c, label, display.TagProps{Size: theme.Small, Color: display.TagGray}))
		}
		sidePaneHeaderTitle(c, data.Description, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
		ui.Spacer(c)
		if data.Status == "Running" && data.Steps > 0 {
			sidePaneHeaderMeta(c, locales.SubagentPaneStep(data.Steps), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		}
		sidePaneHeaderChip(display.Tag(c, data.Status, display.TagProps{
			Size: theme.Small, Color: subagentStatusTagColor(data.Status),
		}))
	})
}

// renderSubagentConversation 渲染子会话的完整对话。
//
// 只读：不渲染操作栏（复制/编辑/重试/删除）——子智能体的记录是证据，
// 不是可以再编辑的对话；隐藏它们同时避免了「点了没反应」的困惑。
func (app *ChatApp) renderSubagentConversation(c *ui.Context, tab *SidePaneTab, data *SubagentTabData) {
	contentWidth := subagentPaneContentWidth(app.sidePaneWidth(c))
	app.sidePaneBody(c, func() {
		ui.Column(c).FillWidth().Gap(14).Children(func() {
			if data.ChildSessionID != "" {
				c.Key("subagent-conv:" + tab.ID)
			}
			for i, m := range data.Messages {
				if m == nil {
					continue
				}
				isFirst := i == 0 || data.Messages[i-1].Role != types.RoleAssistant
				isLast := i == len(data.Messages)-1 || data.Messages[i+1].Role != types.RoleAssistant
				app.renderConversationRow(c, m, contentWidth, isFirst, isLast)
			}
			if data.Streaming {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.LoaderCircle(), display.IconProps{Size: 12, Spin: true}).
						TextColor(themeutil.Of(c).TextSecondary)
					display.Text(c, locales.SubagentPaneRunning(), display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption,
					})
				})
			}
		})
	})
}

// renderSubagentFallback 在没有子会话时展示摘要块。
//
// 保留它而不是「查不到就空白」：旧数据与落盘失败都会走到这里，
// 用户至少要知道这次子智能体做了什么、结论是什么。
func (app *ChatApp) renderSubagentFallback(c *ui.Context, tk *theme.Tokens, data *SubagentTabData) {
	layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
		// 与消息流里的展开体同构：圆角浅底 + 细边框的分组框，
		// 让「同一份内容」在卡片和侧栏里看起来是一套设计。
		ui.Column(c).FillWidth().Radius(10).
			Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).
			Padding(14, 16).Children(func() {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				if data.AgentID != "" {
					display.Text(c, locales.SubagentPaneInstanceID(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					// 值用主色：ID/任务/报告是面板的主体内容，不该用描述色（浅色主题约 3.4:1）。
					display.Text(c, data.AgentID, display.TextProps{
						FontSize: FontSmall, Code: true,
					})
				}
				if data.Prompt != "" {
					display.Text(c, locales.SubagentPaneTask(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					display.Text(c, truncateInline(data.Prompt, 2000), display.TextProps{
						FontSize: FontSmall,
					})
				}
				if len(data.RecentTools) > 0 && data.RecentTools[0] != "" {
					display.Text(c, locales.SubagentPaneRecentToolStep(data.Steps),
						display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					display.Text(c, data.RecentTools[0], display.TextProps{
						FontSize: FontSmall, Code: true,
					})
				}
				if data.Report != "" {
					display.Text(c, locales.SubagentPaneReport(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					display.Text(c, data.Report, display.TextProps{FontSize: FontBody})
				} else if data.RecentText != "" {
					label := locales.SubagentPaneLiveOutput()
					if data.Status == "Running" && data.Steps > 0 {
						label = locales.SubagentPaneLiveOutputStep(data.Steps)
					}
					display.Text(c, label, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					ui.Column(c).FillWidth().Padding(10, 12).Radius(6).
						Background(tk.FillTertiary).Border(1, tk.BorderSecondary).Children(func() {
						display.Text(c, data.RecentText, display.TextProps{
							FontSize: FontSmall,
						})
					})
				}
				if data.Report == "" && data.RecentText == "" && data.Prompt == "" {
					display.Text(c, locales.SubagentPaneEmpty(), display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
				}
			})
		})
		// 同上：顶栏占固定高度，滚动区必须 Grow+Basis(0) 才能不溢出底部。
	}).FillWidth().Grow(1).Basis(0).MinHeight(0).Padding(16, 18)
}

// SubagentTabForSession 返回展示指定子会话的 tab（事件路由用）。
//
// 与辅助对话同一套路由思路：事件按 SessionID 精确定位到 tab，
// 用户切到别的会话时，子智能体的增量仍然写进它自己的那一个。
func (app *ChatApp) SubagentTabForSession(childSessionID string) *SidePaneTab {
	if childSessionID == "" {
		return nil
	}
	app.mu.Lock()
	defer app.mu.Unlock()
	for _, t := range app.SidePaneTabs {
		if t == nil || t.Kind != SidePaneTabSubagent {
			continue
		}
		data, ok := t.Data.(*SubagentTabData)
		if ok && data != nil && data.ChildSessionID == childSessionID {
			return t
		}
	}
	return nil
}

// applySubagentSessionEvent 把子会话事件写进对应的侧栏 tab。
//
// 语义与主对话一致（正文追加、工具卡起止配对、终态收尾），只是没有操作栏：
// 子智能体的记录是只读证据，不提供编辑/重试。
func (app *ChatApp) applySubagentSessionEvent(tab *SidePaneTab, ev types.TurnEvent) {
	app.dispatchUI(func() {
		data, _ := tab.Data.(*SubagentTabData)
		if data == nil {
			return
		}
		switch ev.Kind {
		case types.EventTurnStarted:
			// 新一轮（首次派发或 SendMessage 续跑）：开一条空 assistant 行，
			// 后续增量与工具卡都挂在它上面，收尾时置 Done。
			data.Streaming = true
			data.nextMsgID++
			data.Messages = append(data.Messages, &ChatMessageItem{
				ID:            data.nextMsgID,
				Role:          types.RoleAssistant,
				Done:          false,
				TurnStartedAt: time.Now(),
			})
		case types.EventText:
			var p types.DeltaPayload
			if err := ev.DecodePayload(&p); err == nil && p.Text != "" {
				if active := ensureActiveSubagentAssist(data); active != nil {
					// 用增量版而不是 appendText：后者只写 parts，不维护派生 Text，
					// 侧栏正文取自派生字段，会「收到了却不显示」。
					appendTextDelta(active, strings.TrimSpace(p.Text))
				}
			}
		case types.EventReasoning:
			var p types.DeltaPayload
			if err := ev.DecodePayload(&p); err == nil && p.Text != "" {
				if active := ensureActiveSubagentAssist(data); active != nil {
					appendReasoningDelta(active, strings.TrimSpace(p.Text))
				}
			}
		case types.EventToolStart:
			var p types.ToolStartPayload
			if err := ev.DecodePayload(&p); err == nil {
				if active := ensureActiveSubagentAssist(data); active != nil {
					upsertToolStart(active, p.CallID, p.Name, p.Input)
				}
			}
		case types.EventToolEnd:
			var p types.ToolEndPayload
			if err := ev.DecodePayload(&p); err == nil {
				if active := ensureActiveSubagentAssist(data); active != nil {
					upsertToolEnd(active, p.CallID, p.Name, p.Output, p.Err != "")
				}
			}
		case types.EventTurnFinished:
			data.Streaming = false
			if active := activeSubagentAssist(data); active != nil {
				active.Done = true
			}
			// 终态以落盘的全量 transcript 为准：记录器在发 turn.finished 之前
			// 已先写 Finish（见 Manager.runInstance 的结算顺序）。重新 hydrate
			// 一次，补上「打开后、命中的最后一条快照之后」产生的正文/工具卡，
			// 与原版「订阅子会话拿到完整终态」一致，而不是停在启动时的那份快照。
			app.refreshSubagentTabFromStore(data)
		}
	})
}

// refreshSubagentTabFromStore 用子会话的落盘 transcript 重建 tab 的消息。
//
// 只在终态调用：运行期靠事件增量续写，避免每个 delta 都打库。
func (app *ChatApp) refreshSubagentTabFromStore(data *SubagentTabData) {
	if data == nil || data.ChildSessionID == "" {
		return
	}
	if history := app.loadSubagentHistory(data.ChildSessionID); len(history) > 0 {
		app.hydrateSubagentTab(data, history)
	}
}

// activeSubagentAssist 返回该 tab 最后一条仍在接收增量的 assistant 消息。
func activeSubagentAssist(data *SubagentTabData) *ChatMessageItem {
	if data == nil {
		return nil
	}
	for i := len(data.Messages) - 1; i >= 0; i-- {
		m := data.Messages[i]
		if m == nil {
			continue
		}
		if m.Role != types.RoleAssistant {
			continue
		}
		if !m.Done {
			return m
		}
		return nil
	}
	return nil
}

// ensureActiveSubagentAssist 返回「这条增量该写进哪条 assistant 行」。
//
// 为什么要它而不是 activeSubagentAssist：子代理详情可能在运行中才打开，
// 此时我们错过了本轮的 turn.started，落盘快照里最后一条 assistant 又因为
// 稳定前缀闭合了工具调用而被 hydrate 成 Done。若直接丢弃增量，详情页会停在
// 打开时的那份快照上（看起来像卡住）。这里按「最后一条消息是谁」决定：
//   - 最后是 assistant 且仍在流式：把它翻回未完成，续写同一段正文；
//   - 最后是 user（新一轮还没出正文）：开一条新的 assistant 行；
//   - 已停止流式或最后是已完成轮：不新建，返回 nil（保持只读证据不变）。
func ensureActiveSubagentAssist(data *SubagentTabData) *ChatMessageItem {
	if data == nil {
		return nil
	}
	for i := len(data.Messages) - 1; i >= 0; i-- {
		m := data.Messages[i]
		if m == nil {
			continue
		}
		if m.Role == types.RoleUser {
			// 最后一段是用户消息：本轮 assistant 尚未开始，需要新建。
			break
		}
		if m.Role == types.RoleAssistant {
			if data.Streaming {
				m.Done = false
			}
			if m.Done {
				return nil
			}
			return m
		}
	}
	if !data.Streaming {
		return nil
	}
	data.nextMsgID++
	row := &ChatMessageItem{
		ID:            data.nextMsgID,
		Role:          types.RoleAssistant,
		Done:          false,
		TurnStartedAt: time.Now(),
	}
	data.Messages = append(data.Messages, row)
	return row
}

// subagentStatusTagColor 状态 → 标签色，与工具卡口径一致。
func subagentStatusTagColor(status string) display.TagColor {
	switch status {
	case "Running":
		return display.TagProcessing
	case "Success":
		return display.TagSuccess
	case "Failed":
		return display.TagError
	default:
		return display.TagWarning
	}
}
