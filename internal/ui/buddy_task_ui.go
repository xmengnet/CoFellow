package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// buddy_task_ui.go：伙伴委派任务的三个展示面（胶囊、会话内任务卡、右侧实时页签）。
//
// 设计口径（与用户确认过的稿一致）：
//   - 任务卡与「回报卡」共用同一骨架（圆角卡 + 左色条 + 头部 + 一行正文）：
//     未完成时展示进度，完成后由既有 buddy_report 回报卡承接，不隐藏真实消息；
//   - 胶囊并入状态胶囊行做第 4 枚，点开 300px 浮层列出任务，点一行在右侧开只读页签；
//   - 右侧页签与子智能体详情同构：落盘 transcript 重建 + 事件续写，不跨重启恢复。

// sidePaneBuddyTaskTabID 是每个任务的固定 tab ID：重复打开只聚焦。
func sidePaneBuddyTaskTabID(sessionID string) string {
	return "buddy-task:" + sessionID
}

// buddyTaskStatusTagColor 返回浮层里的状态标签颜色。
func buddyTaskStatusTagColor(status string) display.TagColor {
	switch status {
	case buddy.TaskRunAwaiting, buddy.TaskRunRetrying, buddy.TaskRunQueued:
		return display.TagWarning
	case buddy.TaskRunFailed:
		return display.TagError
	case buddy.TaskRunCompleted:
		return display.TagSuccess
	default:
		return display.TagProcessing
	}
}

// buddyTaskStatusIcon 返回状态对应的图标与是否旋转。
func buddyTaskStatusIcon(status string) (*ui.SVG, bool) {
	switch status {
	case buddy.TaskRunRunning, buddy.TaskRunRetrying:
		return lucide.LoaderCircle(), true
	case buddy.TaskRunAwaiting:
		return lucide.CircleAlert(), false
	case buddy.TaskRunQueued:
		return lucide.Clock(), false
	case buddy.TaskRunCompleted:
		return lucide.CircleCheck(), false
	case buddy.TaskRunFailed:
		return lucide.CircleAlert(), false
	case buddy.TaskRunStopped:
		return lucide.CircleStop(), false
	default:
		return lucide.LoaderCircle(), true
	}
}

// buddyTaskCapsule 是输入框上方的第 4 枚状态胶囊：「伙伴任务 [N]」。
//
// 只在该会话是某个伙伴的主会话时出现；一有任务（含历史落盘）就在，点开是任务列表。
func (app *ChatApp) buddyTaskCapsule(c *ui.Context, tk *theme.Tokens) {
	views := app.currentBuddyTasks()
	if len(views) == 0 {
		return
	}
	active := 0
	awaiting := 0
	spinning := false
	for _, v := range views {
		if !v.active() {
			continue
		}
		active++
		switch v.Status {
		case buddy.TaskRunAwaiting:
			awaiting++
		case buddy.TaskRunRunning, buddy.TaskRunRetrying:
			spinning = true
		}
	}

	icon := lucide.Bot()
	spin := false
	switch {
	case spinning:
		icon, spin = lucide.LoaderCircle(), true
	case awaiting > 0:
		icon = lucide.CircleAlert()
	}
	count := ""
	if active > 0 {
		count = fmt.Sprintf("%d", active)
	}

	pill := app.statusCapsuleShell(c, &app.StatusBuddyTasksOpen)
	pill.Children(func() {
		display.Icon(c, icon, display.IconProps{Size: display.IconSmall, Spin: spin}).
			TextColor(tk.TextSecondary)
		display.Text(c, locales.BuddyTaskPillLabel(), display.TextProps{FontSize: FontCaption})
		if count != "" {
			display.Text(c, count, display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary, Strong: true,
			})
		}
	})

	if app.StatusBuddyTasksOpen {
		app.statusCapsulePanel(c, tk, pill, &app.StatusBuddyTasksOpen, func() {
			app.buddyTaskDetails(c, tk, views)
		})
	}
}

// buddyTaskDetails 是胶囊浮层：分区标题 + 任务行列表（与活跃胶囊同一套皮肤）。
func (app *ChatApp) buddyTaskDetails(c *ui.Context, tk *theme.Tokens, views []buddyTaskView) {
	if len(views) == 0 {
		display.Text(c, locales.BuddyTaskEmpty(), display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption,
		})
		return
	}
	running, awaiting := 0, 0
	for _, v := range views {
		switch v.Status {
		case buddy.TaskRunAwaiting:
			awaiting++
		case buddy.TaskRunRunning, buddy.TaskRunRetrying, buddy.TaskRunQueued:
			running++
		}
	}
	summary := locales.BuddyTaskSummaryTotal(len(views))
	switch {
	case running+awaiting > 0:
		parts := []string{}
		if running > 0 {
			parts = append(parts, locales.BuddyTaskSummaryRunning(running))
		}
		if awaiting > 0 {
			parts = append(parts, locales.BuddyTaskSummaryAwaiting(awaiting))
		}
		summary = strings.Join(parts, " · ")
	}

	ui.Row(c).Padding(6, 8).AlignItems(ui.Center).Gap(6).Children(func() {
		display.Icon(c, lucide.Bot(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, locales.BuddyTaskPillLabel(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		ui.Spacer(c)
		display.Text(c, summary, display.TextProps{
			FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
		})
	})

	ui.Scroll(c).Vertical().MaxHeight(260).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for _, v := range popoverBuddyTaskViews(views) {
				app.buddyTaskActivityRow(c, tk, v)
			}
		})
	})
}

// buddyTaskActivityRow 是浮层里的一条任务：图标 + 标题 +（步数·耗时 或 状态标签）+ 页签图标。
// 点击打开右侧只读实时页签（与子智能体胶囊的交互一致）。
func (app *ChatApp) buddyTaskActivityRow(c *ui.Context, tk *theme.Tokens, v buddyTaskView) {
	row := ui.Row(c).FillWidth().MinHeight(28).Padding(2, 4).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Gap(6).AlignSelf(ui.Stretch)
	hovered := row.Hovered()
	if hovered {
		row.Background(tk.FillTertiary)
	}
	row.Children(func() {
		open := ui.ButtonBase(c).Grow(1).Basis(0).MinWidth(0).Height(24).Padding(2, 4).
			Radius(tk.BorderRadiusSM).AlignItems(ui.Center).Gap(6).
			Cursor(ui.CursorPointer).Label(locales.BuddyTaskViewDetails())
		open.Children(func() {
			icon, spin := buddyTaskStatusIcon(v.Status)
			display.Icon(c, icon, display.IconProps{Size: display.IconSmall, Spin: spin}).
				TextColor(v.accentColor(tk)).Shrink(0)
			title := v.Title
			if title == "" {
				title = locales.BuddyTaskUntitled()
			}
			display.Text(c, title, display.TextProps{FontSize: FontSmall, Rows: 1}).
				Grow(1).Basis(0).MinWidth(0)
		})
		if open.Clicked() {
			app.StatusBuddyTasksOpen = false
			app.OpenBuddyTaskTab(v.SessionID, v.Title)
		}

		if v.active() {
			if meta := v.metaText(); meta != "" {
				display.Text(c, meta, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				}).Shrink(0)
			}
			if v.Status == buddy.TaskRunAwaiting {
				display.Tag(c, locales.BuddyTaskStatusAwaiting(), display.TagProps{Size: theme.Small, Color: display.TagWarning})
			}
		} else {
			display.Tag(c, v.statusLabel(), display.TagProps{
				Size: theme.Small, Color: buddyTaskStatusTagColor(v.Status),
			})
			if elapsed := v.metaText(); elapsed != "" {
				display.Text(c, elapsed, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				}).Shrink(0)
			}
		}
		display.Icon(c, lucide.PanelRightOpen(), display.IconProps{Size: 12}).
			TextColor(tk.TextTertiary).Shrink(0)
	})
}

// ---- 会话内任务卡 ----

// renderBuddyTaskCards 在会话流末尾渲染当前伙伴的进行中任务卡。
//
// 由 renderChatWorkflow 在最后一条消息下方调用（只在该会话是伙伴主会话、
// 且存在进行中/刚结束且无回报的任务时才有内容）。
func (app *ChatApp) renderBuddyTaskCards(c *ui.Context, contentWidth float32) {
	views := app.currentBuddyTasks()
	if len(views) == 0 {
		return
	}
	cards := conversationBuddyTaskCards(views, time.Now())
	if len(cards) == 0 {
		return
	}
	tk := themeutil.Of(c)
	for _, v := range cards {
		app.renderBuddyTaskCard(c, tk, v, contentWidth)
	}
}

// renderBuddyTaskCard 画一张任务卡：与「回报卡」同骨架（圆角 + 描边 + 左色条 + 头部 + 一行正文）。
func (app *ChatApp) renderBuddyTaskCard(c *ui.Context, tk *theme.Tokens, v buddyTaskView, contentWidth float32) {
	cardWidth := min(contentWidth*0.85, 576)
	accent := v.accentColor(tk)
	icon, spin := buddyTaskStatusIcon(v.Status)

	ui.Row(c).Width(contentWidth).Children(func() {
		ui.Column(c).Width(cardWidth).Children(func() {
			card := ui.Column(c).Radius(12).Background(tk.BgElevated).
				Border(1, tk.BorderSecondary).
				Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.18))
			card.Children(func() {
				ui.Row(c).Children(func() {
					ui.Column(c).Padding(11, 13).Gap(7).Children(func() {
						ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
							// 头部主体：图标 + 任务标题 + 状态词 + 步数/耗时，整段点击开右侧实时页签。
							main := ui.ButtonBase(c).Row().Grow(1).Basis(0).MinWidth(0).
								AlignItems(ui.Center).Gap(7).Padding(0).
								Cursor(ui.CursorPointer).Label(locales.BuddyTaskOpenInSidebar(v.Title))
							main.Children(func() {
								ui.Box(c).Size(22, 22).Shrink(0).Radius(7).Background(accent.Alpha(0.16)).
									AlignItems(ui.Center).Justify(ui.Center).Children(func() {
									display.Icon(c, icon, display.IconProps{Size: 13, Spin: spin}).
										TextColor(accent)
								})
								title := v.Title
								if title == "" {
									title = locales.BuddyTaskUntitled()
								}
								ui.Text(c, locales.BuddyTaskCardTitle(title)).FontSize(FontSmall).TextColor(tk.Text).MaxLines(1)
								display.Text(c, v.statusLabel(), display.TextProps{
									Type: display.TextSecondary, FontSize: FontSmall, Rows: 1,
								}).Shrink(0)
								ui.Spacer(c)
								if meta := v.metaText(); meta != "" {
									display.Text(c, meta, display.TextProps{
										Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
									}).Shrink(0)
								}
							})
							if main.Clicked() {
								app.OpenBuddyTaskTab(v.SessionID, v.Title)
							}
							// 右上角：跳到任务会话本身（进会话处理审批/继续对话）。
							jump := ui.ButtonBase(c).Size(22, 22).Shrink(0).Radius(tk.BorderRadiusSM).
								AlignItems(ui.Center).Justify(ui.Center).
								Cursor(ui.CursorPointer).Label(locales.BuddyTaskOpenSession())
							jump.Children(func() {
								color := tk.TextTertiary
								if jump.Hovered() {
									color = tk.Text
								}
								display.Icon(c, lucide.ArrowUpRight(), display.IconProps{Size: 13}).TextColor(color)
							})
							if jump.Clicked() {
								app.SelectSession(v.SessionID)
							}
						})

						// 第二行：当前动作（工具命令等宽）/ 状态说明。
						if body := v.bodyText(); body != "" {
							bodyBtn := ui.ButtonBase(c).Row().FillWidth().Padding(0).
								Cursor(ui.CursorPointer).Label(locales.BuddyTaskViewTask(v.Title))
							bodyBtn.Children(func() {
								display.Text(c, body, display.TextProps{
									Type: display.TextSecondary, FontSize: FontSmall, Rows: 1, Code: v.ActivityCode,
								}).Grow(1).Basis(0).MinWidth(0)
							})
							if bodyBtn.Clicked() {
								app.OpenBuddyTaskTab(v.SessionID, v.Title)
							}
						}
					})
					ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).Width(3).Background(accent)
				})
			})
		})
	})
}

// ---- 右侧只读实时任务页签 ----

// BuddyTaskTabData 是伙伴任务页签的载荷：任务会话完整对话（只读）。
type BuddyTaskTabData struct {
	SessionID string
	Title     string
	// Streaming 表示任务仍在执行（决定末端运行提示与增量挂接）。
	Streaming bool
	// TurnStartedAt 是当前运行轮的起跑时刻（来自 Seat）：hydrate 据此判断末尾
	// 助手消息是否属于本轮的检查点半成品，避免把上一轮已完成回答误翻成运行中。
	TurnStartedAt time.Time
	// ownerKey 记录页签数据当前属于哪个会话的侧栏所有者：切走再切回时该值
	// 变化，渲染层据此按落盘 transcript 重建一次（切走期间事件不会路由到这里）。
	ownerKey  string
	Messages  []*ChatMessageItem
	nextMsgID int
}

func (data *BuddyTaskTabData) hydrate(history []types.ModelMessage) {
	if data == nil {
		return
	}
	data.nextMsgID = 0
	data.Messages = hydrateMessages(history, hydrateOptions{
		nextMsgID: func() int {
			data.nextMsgID++
			return data.nextMsgID
		},
	})
	if !data.Streaming || !hasAssistantAfterLastUser(history) {
		return
	}
	// 运行中：hydrate 可能把当前轮的半成品算成已完成，翻回未完成以便续写。
	// 只翻「不早于本轮起跑」的末尾助手行：新轮刚起跑、检查点还没写下新用户消息时，
	// 历史末尾仍是上一轮的完整回答，不能把它标成运行中（否则新输出会并进旧回答）。
	tailStart := runningTurnStartedAt(history)
	if tailStart.IsZero() {
		tailStart = data.TurnStartedAt
	}
	for i := len(data.Messages) - 1; i >= 0; i-- {
		m := data.Messages[i]
		if m == nil {
			continue
		}
		if m.Role != types.RoleAssistant {
			return
		}
		// 时间不可判定（缺 CreatedAt）时保守不翻：ensureActiveAssist 会为新轮另起一行，
		// 宁可多一行也不把上一轮已完成回答并进新输出。
		if !data.TurnStartedAt.IsZero() &&
			(m.CreatedAt.IsZero() || m.CreatedAt.Before(data.TurnStartedAt.Add(-steerBubbleTolerance))) {
			return
		}
		m.Done = false
		m.TurnDurationMs = 0
		if m.TurnStartedAt.IsZero() {
			if !data.TurnStartedAt.IsZero() {
				m.TurnStartedAt = data.TurnStartedAt
			} else if !tailStart.IsZero() {
				m.TurnStartedAt = tailStart
			} else {
				m.TurnStartedAt = time.Now()
			}
		}
		return
	}
}

// activeAssist 返回该页签最后一条仍在接收增量的 assistant 消息。
func (data *BuddyTaskTabData) activeAssist() *ChatMessageItem {
	if data == nil {
		return nil
	}
	for i := len(data.Messages) - 1; i >= 0; i-- {
		m := data.Messages[i]
		if m == nil {
			continue
		}
		if m.Role != types.RoleAssistant {
			return nil
		}
		if !m.Done {
			return m
		}
		return nil
	}
	return nil
}

// ensureActiveAssist 保证流式增量有落点：必要时新建一条未完成 assistant 行。
//
// 没有未完成行是正常情况（运行中才打开页签、错过了 turn.started；或上一条是
// 上一轮已完成回答）：只要 Streaming 为真，就为当前轮新开一行承接增量。
func (data *BuddyTaskTabData) ensureActiveAssist() *ChatMessageItem {
	if data == nil || !data.Streaming {
		return nil
	}
	if m := data.activeAssist(); m != nil {
		return m
	}
	data.nextMsgID++
	started := data.TurnStartedAt
	if started.IsZero() {
		started = time.Now()
	}
	row := &ChatMessageItem{
		ID:            data.nextMsgID,
		Role:          types.RoleAssistant,
		Done:          false,
		TurnStartedAt: started,
	}
	data.Messages = append(data.Messages, row)
	return row
}

// OpenBuddyTaskTab 打开（或聚焦）某委派任务的只读实时页签。
func (app *ChatApp) OpenBuddyTaskTab(sessionID, title string) {
	if sessionID == "" {
		return
	}
	app.mu.Lock()
	streaming := app.isSessionRunningLocked(sessionID)
	turnStarted := time.Time{}
	if streaming {
		if seat := app.Seats.Get(sessionID); seat != nil {
			turnStarted = seat.StartedAt()
		}
	}
	title = strings.TrimSpace(title)
	store := app.SessionStore
	app.mu.Unlock()

	data := &BuddyTaskTabData{
		SessionID:     sessionID,
		Title:         title,
		Streaming:     streaming,
		TurnStartedAt: turnStarted,
	}
	if store != nil {
		if sess, err := store.LoadSession(sessionID); err == nil && sess != nil {
			if data.Title == "" {
				data.Title = sess.Title
			}
			data.hydrate(sess.Messages)
		}
	}
	if data.Title == "" {
		data.Title = locales.BuddyTaskDefaultTitle()
	}
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       sidePaneBuddyTaskTabID(sessionID),
		Kind:     SidePaneTabBuddyTask,
		Title:    data.Title,
		Subtitle: locales.BuddyTaskPillLabel(),
		Closable: true,
		Data:     data,
	})
	app.mu.Lock()
	if app.sidePaneOwnerKey != "" {
		data.ownerKey = app.sidePaneOwnerKey
	}
	app.mu.Unlock()
}

// BuddyTaskTabForSession 返回展示指定任务会话的页签（事件路由用）。
func (app *ChatApp) BuddyTaskTabForSession(sessionID string) *SidePaneTab {
	if sessionID == "" {
		return nil
	}
	app.mu.Lock()
	defer app.mu.Unlock()
	for _, t := range app.SidePaneTabs {
		if t == nil || t.Kind != SidePaneTabBuddyTask {
			continue
		}
		data, ok := t.Data.(*BuddyTaskTabData)
		if ok && data != nil && data.SessionID == sessionID {
			return t
		}
	}
	return nil
}

// applyBuddyTaskSessionEvent 把任务会话事件写进对应的任务页签（只读实时视图）。
func (app *ChatApp) applyBuddyTaskSessionEvent(tab *SidePaneTab, ev types.TurnEvent) {
	app.dispatchUI(func() {
		data, _ := tab.Data.(*BuddyTaskTabData)
		if data == nil {
			return
		}
		switch ev.Kind {
		case types.EventTurnStarted:
			data.Streaming = true
			data.TurnStartedAt = eventTime(ev)
			data.nextMsgID++
			data.Messages = append(data.Messages, &ChatMessageItem{
				ID:            data.nextMsgID,
				Role:          types.RoleAssistant,
				Done:          false,
				TurnStartedAt: eventTime(ev),
			})
		case types.EventText:
			var p types.DeltaPayload
			if err := ev.DecodePayload(&p); err == nil && p.Text != "" {
				if active := data.ensureActiveAssist(); active != nil {
					appendTextDelta(active, strings.TrimSpace(p.Text))
				}
			}
		case types.EventReasoning:
			var p types.DeltaPayload
			if err := ev.DecodePayload(&p); err == nil && p.Text != "" {
				if active := data.ensureActiveAssist(); active != nil {
					appendReasoningDelta(active, strings.TrimSpace(p.Text))
				}
			}
		case types.EventToolStart:
			var p types.ToolStartPayload
			if err := ev.DecodePayload(&p); err == nil {
				if active := data.ensureActiveAssist(); active != nil {
					upsertToolStart(active, p.CallID, p.Name, p.Input)
				}
			}
		case types.EventToolEnd:
			var p types.ToolEndPayload
			if err := ev.DecodePayload(&p); err == nil {
				if active := data.ensureActiveAssist(); active != nil {
					upsertToolEnd(active, p.CallID, p.Name, p.Output, p.Err != "")
				}
			}
		case types.EventTurnFinished:
			data.Streaming = false
			if active := data.activeAssist(); active != nil {
				active.Done = true
				if !active.TurnStartedAt.IsZero() {
					active.TurnDurationMs = time.Since(active.TurnStartedAt)
				}
				rebuildDerived(active)
			}
		}
	})
}

// refreshBuddyTaskTabFromStore 按落盘 transcript 重建任务页签（自愈用）。
func (app *ChatApp) refreshBuddyTaskTabFromStore(data *BuddyTaskTabData, streaming bool) {
	if data == nil {
		return
	}
	data.Streaming = streaming
	app.mu.Lock()
	store := app.SessionStore
	if streaming && app.Seats != nil {
		if seat := app.Seats.Get(data.SessionID); seat != nil {
			if started := seat.StartedAt(); !started.IsZero() {
				data.TurnStartedAt = started
			}
		}
	}
	app.mu.Unlock()
	if store == nil {
		return
	}
	if sess, err := store.LoadSession(data.SessionID); err == nil && sess != nil {
		if data.Title == "" {
			data.Title = sess.Title
		}
		data.hydrate(sess.Messages)
	}
}

// renderBuddyTaskView 渲染伙伴任务页签：顶部状态头 + 只读会话时间线。
func (app *ChatApp) renderBuddyTaskView(c *ui.Context, tab *SidePaneTab) {
	tk := themeutil.Of(c)
	data, _ := tab.Data.(*BuddyTaskTabData)
	if data == nil {
		data = &BuddyTaskTabData{}
	}
	var view buddyTaskView
	found := false
	for _, v := range app.currentBuddyTasks() {
		if v.SessionID == data.SessionID {
			view = v
			found = true
			break
		}
	}
	if !found {
		if data.Streaming {
			view.Status = buddy.TaskRunRunning
		} else {
			view.Status = buddy.TaskRunStopped
		}
		view.Title = data.Title
	}
	app.mu.Lock()
	ownerKey := app.sidePaneOwnerKey
	app.mu.Unlock()
	staleOwner := ownerKey != "" && data.ownerKey != ownerKey
	if found && (view.active() != data.Streaming || staleOwner) {
		// 自愈：页签属于当前会话的侧栏快照，切走期间事件不会路由到这里；
		// 切回来时（或运行态与任务真实状态不一致时）按落盘 transcript 重建一次
		// （之后继续由实时事件续写），避免停在打开那一刻的快照。
		app.refreshBuddyTaskTabFromStore(data, view.active())
		if ownerKey != "" {
			data.ownerKey = ownerKey
		}
	} else if staleOwner {
		data.ownerKey = ownerKey
	}

	ui.Column(c).Fill().Children(func() {
		sidePaneHeaderRow(c, tk).Children(func() {
			icon, spin := buddyTaskStatusIcon(view.Status)
			sidePaneHeaderChip(display.Icon(c, icon, display.IconProps{Size: display.IconSmall, Spin: spin}).
				TextColor(view.accentColor(tk)))
			title := view.Title
			if title == "" {
				title = data.Title
			}
			sidePaneHeaderTitle(c, title, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			ui.Spacer(c)
			if meta := view.metaText(); meta != "" {
				sidePaneHeaderMeta(c, meta, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
			}
			sidePaneHeaderChip(display.Tag(c, view.statusLabel(), display.TagProps{
				Size: theme.Small, Color: buddyTaskStatusTagColor(view.Status),
			}))
		})

		if len(data.Messages) == 0 {
			app.sidePaneBody(c, func() {
				display.Text(c, locales.BuddyTaskNoMessages(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontBody,
				})
			})
			return
		}
		contentWidth := subagentPaneContentWidth(app.sidePaneWidth(c))
		app.sidePaneBody(c, func() {
			ui.Column(c).FillWidth().Gap(14).Children(func() {
				c.Key("buddy-task-conv:" + tab.ID)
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
						display.Text(c, locales.BuddyTaskRunning(), display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption,
						})
					})
				}
			})
		})
	})
}
