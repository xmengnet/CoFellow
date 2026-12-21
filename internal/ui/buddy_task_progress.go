package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/buddy"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/locales"
)

// buddy_task_progress.go：伙伴委派任务的实时进度 fold 与落盘快照。
//
// 为什么放在 UI 层（桌面先做）：桌面 OnEvent（applyTurnEvent）拿到的是**所有会话**
// 的事件，一条旁路观察就能得到完整实时进度，不需要改内核、不需要新的事件类型。
// 进度 fold 写成纯函数（buddyTaskFoldEvent），Web/手机要做同一套时整体上移到
// agent/service 即可，不返工。
//
// 边界：
//   - 落盘只写事实快照（状态/步数/最后动作/起止时间/错误），给重启后「方便查看」；
//   - 「是否在跑 / 是否在等确认」仍以运行时为准（Seat / awaitingSessions），
//     落盘只在状态转换时按节流写入，不在每帧或每个 delta 写库。

const (
	// buddyTaskLinger 是会话内任务卡在「终态且无回报」时的停留时长。
	buddyTaskLinger = 5 * time.Minute
	// buddyTaskStoreTTL 是持久化任务清单/快照的兜底刷新间隔。
	// 实时进度由内存 fold 驱动，持久化快照只在轮次起止（脏标记）或等这么久后才重查，
	// 避免渲染热路径频繁打库。
	buddyTaskStoreTTL = 15 * time.Second
	// buddyTaskPersistMinInterval 是运行中进度写库的最小间隔（工具步进很密）。
	buddyTaskPersistMinInterval = 800 * time.Millisecond
	// buddyTaskPopoverLimit 是胶囊浮层最多列出的任务数。
	buddyTaskPopoverLimit = 8
)

// buddyTaskLive 是某个委派任务最近一次运行的进程内进度折叠结果。
type buddyTaskLive struct {
	sessionID    string
	buddyID      string
	title        string
	status       string
	step         int
	activity     string
	activityCode bool
	startedAt    time.Time
	finishedAt   time.Time
	errText      string
	reported     bool
	updatedAt    time.Time

	// phase 只在「思考中/生成回答」之间去抖：text.delta 高频到达，不能每条都重绘。
	phase       string
	lastPersist time.Time
}

func (l *buddyTaskLive) terminal() bool {
	if l == nil {
		return true
	}
	switch l.status {
	case buddy.TaskRunCompleted, buddy.TaskRunFailed, buddy.TaskRunStopped:
		return true
	}
	return false
}

// observeBuddyTaskEvent 是轮次事件的旁路观察入口（在 applyTurnEvent 最前面调用）。
//
// 只处理与委派任务相关的会话：首次见到某会话时反查一次 link（非任务会话缓存负结果），
// 之后全部走内存 fold；状态有可见变化时派发一次重绘，并按节流把事实快照写库。
func (app *ChatApp) observeBuddyTaskEvent(ev types.TurnEvent) {
	if app == nil || app.BuddyService == nil || ev.SessionID == "" {
		return
	}
	switch ev.Kind {
	case types.EventTurnStarted, types.EventReasoning, types.EventText,
		types.EventModelStep, types.EventToolStart, types.EventToolEnd, types.EventRetrying,
		types.EventPermissionAsked, types.EventQuestionAsked, types.EventPlanApprovalAsked,
		types.EventPermissionSettled, types.EventQuestionSettled, types.EventPlanApprovalSettled,
		types.EventTurnFinished:
	default:
		return
	}

	sid := ev.SessionID
	app.mu.Lock()
	live := app.buddyTaskLive[sid]
	ignored := app.buddyTaskIgnored[sid]
	app.mu.Unlock()
	if ignored {
		return
	}

	if live == nil {
		// 只有轮次起跑/首次工具事件才触发反查：任务会话一定有 turn.started。
		if ev.Kind != types.EventTurnStarted && ev.Kind != types.EventToolStart {
			return
		}
		buddyID, ok := app.BuddyService.TaskBuddyID(sid)
		if !ok {
			app.mu.Lock()
			if app.buddyTaskIgnored == nil {
				app.buddyTaskIgnored = make(map[string]bool)
			}
			app.buddyTaskIgnored[sid] = true
			app.mu.Unlock()
			return
		}
		live = &buddyTaskLive{
			sessionID: sid,
			buddyID:   buddyID,
			title:     app.sessionTitleByID(sid),
			status:    buddy.TaskRunQueued,
			updatedAt: eventTime(ev),
		}
		app.mu.Lock()
		if app.buddyTaskLive == nil {
			app.buddyTaskLive = make(map[string]*buddyTaskLive)
		}
		// 同会话的两个事件并发首见时只保留一份 fold 状态。
		if existing := app.buddyTaskLive[sid]; existing != nil {
			live = existing
		} else {
			app.buddyTaskLive[sid] = live
		}
		app.mu.Unlock()
	}

	persistSnap, changed := app.foldBuddyTaskInPlace(live, ev)
	if !changed {
		// 高频 delta（思考/正文/重复事件）没有可见变化：不唤醒重绘、不查库。
		return
	}
	if persistSnap != nil {
		app.enqueueBuddyTaskPersist(*persistSnap)
	}
	// 持久化任务清单/快照只在轮次起止时失效：普通进度事件由内存 fold 直接驱动，
	// 若也置脏，流式输出期间每一帧都会重新查库刷新持久化快照。
	if ev.Kind == types.EventTurnStarted || ev.Kind == types.EventTurnFinished {
		app.markBuddyTaskCacheDirty()
	}
	app.dispatchUI(func() {})
}

// foldBuddyTaskInPlace 在 app.mu 下把事件折进 live，并在需要落盘时返回快照。
// changed 表示有可见变化（决定是否唤醒重绘）。
func (app *ChatApp) foldBuddyTaskInPlace(live *buddyTaskLive, ev types.TurnEvent) (*buddy.TaskRun, bool) {
	app.mu.Lock()
	defer app.mu.Unlock()
	changed, persist := buddyTaskFoldEvent(live, ev)
	if !changed {
		return nil, false
	}
	// 终态必须立刻落盘，不能被节流吞掉（否则重启后看到的是一个永远跑着的旧快照，
	// 或任务明明结束却查不到终态）。
	if persist && (ev.Kind == types.EventTurnFinished || live.lastPersist.IsZero() ||
		time.Since(live.lastPersist) >= buddyTaskPersistMinInterval) {
		live.lastPersist = time.Now()
		snap := live.toTaskRun()
		return &snap, true
	}
	return nil, true
}

// buddyTaskFoldEvent 把一条事件折进 live（纯函数，便于单测）。
// 返回 changed（是否有可见变化）与 persistNow（是否应立即落盘）。
func buddyTaskFoldEvent(live *buddyTaskLive, ev types.TurnEvent) (changed, persistNow bool) {
	if live == nil {
		return false, false
	}
	now := eventTime(ev)
	switch ev.Kind {
	case types.EventTurnStarted:
		live.status = buddy.TaskRunRunning
		live.step = 0
		live.activity = ""
		live.activityCode = false
		live.startedAt = now
		live.finishedAt = time.Time{}
		live.errText = ""
		live.reported = false
		live.phase = ""
		live.updatedAt = now
		return true, true
	case types.EventReasoning:
		changed := false
		if live.status == buddy.TaskRunRetrying {
			live.status = buddy.TaskRunRunning
			live.activity = ""
			live.activityCode = false
			live.phase = ""
			changed = true
		}
		if live.status == buddy.TaskRunRunning && live.phase != "thinking" {
			live.phase = "thinking"
			live.activity = locales.BuddyTaskActivityThinking()
			live.activityCode = false
			changed = true
		}
		return changed, false
	case types.EventModelStep:
		if live.status == buddy.TaskRunRetrying {
			live.status = buddy.TaskRunRunning
			live.activity = ""
			live.activityCode = false
			live.phase = ""
			live.updatedAt = now
			return true, true
		}
	case types.EventText:
		changed := false
		if live.status == buddy.TaskRunRetrying {
			live.status = buddy.TaskRunRunning
			live.activity = ""
			live.activityCode = false
			live.phase = ""
			changed = true
		}
		if live.status == buddy.TaskRunRunning && live.phase != "generating" {
			live.phase = "generating"
			live.activity = locales.BuddyTaskActivityGenerating()
			live.activityCode = false
			changed = true
		}
		return changed, false
	case types.EventToolStart:
		var p types.ToolStartPayload
		if err := ev.DecodePayload(&p); err != nil {
			return false, false
		}
		live.status = buddy.TaskRunRunning
		live.phase = ""
		if p.Step > 0 {
			live.step = p.Step
		}
		live.activity = summarizeToolCall(p.Name, p.Input)
		live.activityCode = true
		live.updatedAt = now
		return true, true
	case types.EventToolEnd:
		var p types.ToolEndPayload
		if err := ev.DecodePayload(&p); err != nil {
			return false, false
		}
		if strings.EqualFold(p.Name, "ReportToBuddy") {
			live.reported = true
			return false, false
		}
		if p.Step > live.step {
			live.step = p.Step
			return true, true
		}
	case types.EventRetrying:
		var p types.RetryingPayload
		if err := ev.DecodePayload(&p); err != nil {
			return false, false
		}
		live.status = buddy.TaskRunRetrying
		live.activity = buddyRetryActivity(p)
		live.activityCode = false
		live.updatedAt = now
		return true, true
	case types.EventPermissionAsked:
		var p types.PermissionAskedPayload
		_ = ev.DecodePayload(&p)
		live.status = buddy.TaskRunAwaiting
		tool := strings.TrimSpace(p.ToolName)
		if tool == "" {
			tool = locales.BuddyTaskToolFallback()
		}
		live.activity = locales.BuddyTaskToolNeedsConfirm(tool)
		live.activityCode = false
		live.updatedAt = now
		return true, true
	case types.EventQuestionAsked:
		live.status = buddy.TaskRunAwaiting
		live.activity = locales.BuddyTaskWaitingAnswer()
		live.activityCode = false
		live.updatedAt = now
		return true, true
	case types.EventPlanApprovalAsked:
		live.status = buddy.TaskRunAwaiting
		live.activity = locales.BuddyTaskWaitingPlanApproval()
		live.activityCode = false
		live.updatedAt = now
		return true, true
	case types.EventPermissionSettled, types.EventQuestionSettled, types.EventPlanApprovalSettled:
		if live.status == buddy.TaskRunAwaiting {
			live.status = buddy.TaskRunRunning
			live.activity = ""
			live.activityCode = false
			live.updatedAt = now
			return true, true
		}
	case types.EventTurnFinished:
		var p types.TurnFinishedPayload
		_ = ev.DecodePayload(&p)
		live.finishedAt = now
		live.activity = ""
		live.activityCode = false
		live.phase = ""
		switch p.Status {
		case "error":
			live.status = buddy.TaskRunFailed
			live.errText = strings.TrimSpace(p.ErrTitle)
			if live.errText == "" {
				live.errText = strings.TrimSpace(p.ErrMessage)
			}
		case "cancelled":
			live.status = buddy.TaskRunStopped
		default:
			live.status = buddy.TaskRunCompleted
		}
		live.updatedAt = now
		return true, true
	}
	return false, false
}

// buddyRetryActivity 把重试载荷翻成一句可读进度（限流时用户不再干等）。
func buddyRetryActivity(p types.RetryingPayload) string {
	attempt := p.Attempt
	if attempt < 1 {
		attempt = 1
	}
	wait := ""
	if p.WaitMs > 0 {
		secs := int((p.WaitMs + 999) / 1000)
		if secs < 1 {
			secs = 1
		}
		wait = locales.BuddyTaskRetryWait(secs)
	}
	reason := locales.BuddyTaskReasonRequestFailed()
	switch {
	case p.StatusCode == 429:
		reason = locales.BuddyTaskReasonRateLimited()
	case p.Kind == "stream_recovery":
		reason = locales.BuddyTaskReasonStreamInterrupted()
	case p.StatusCode >= 500:
		reason = locales.BuddyTaskReasonUpstreamError()
	}
	return locales.BuddyTaskRetryActivity(reason, wait, attempt)
}

func eventTime(ev types.TurnEvent) time.Time {
	if !ev.At.IsZero() {
		return ev.At
	}
	return time.Now()
}

func (l *buddyTaskLive) toTaskRun() buddy.TaskRun {
	if l == nil {
		return buddy.TaskRun{}
	}
	updated := l.updatedAt
	if updated.IsZero() {
		updated = time.Now()
	}
	return buddy.TaskRun{
		TaskSessionID: l.sessionID,
		BuddyID:       l.buddyID,
		Title:         l.title,
		Status:        l.status,
		Step:          l.step,
		Activity:      l.activity,
		ActivityCode:  l.activityCode,
		StartedAt:     l.startedAt,
		FinishedAt:    l.finishedAt,
		Error:         l.errText,
		UpdatedAt:     updated,
	}
}

// enqueueBuddyTaskPersist 把快照交给单写协程按序落盘（不阻塞事件/渲染路径）。
func (app *ChatApp) enqueueBuddyTaskPersist(run buddy.TaskRun) {
	if app == nil || run.TaskSessionID == "" {
		return
	}
	app.buddyTaskWriterOnce.Do(func() {
		app.buddyTaskWriteCh = make(chan buddy.TaskRun, 64)
		go app.runBuddyTaskWriter()
	})
	// 有界阻塞发送：队列满时等一下单写协程（每次写入通常 <1ms）。
	// 不能非阻塞丢弃——终态被丢后不会再有事件补写，数据库会永远停在运行态。
	app.buddyTaskWriteCh <- run
}

func (app *ChatApp) runBuddyTaskWriter() {
	for run := range app.buddyTaskWriteCh {
		app.mu.Lock()
		svc := app.BuddyService
		app.mu.Unlock()
		if svc == nil {
			continue
		}
		_ = svc.SaveTaskRun(context.Background(), &run)
	}
}

// markBuddyTaskCacheDirty 让下一次渲染重新读取持久化任务清单/快照。
func (app *ChatApp) markBuddyTaskCacheDirty() {
	app.mu.Lock()
	app.buddyTaskCacheDirty = true
	app.mu.Unlock()
}

// sessionTitleByID 从会话元数据缓存里取标题（不加载整份会话，任务会话可能很大）。
func (app *ChatApp) sessionTitleByID(sessionID string) string {
	if sessionID == "" || app.SessionStore == nil {
		return ""
	}
	for _, m := range app.sessionMetasCached() {
		if m.ID == sessionID {
			return m.Title
		}
	}
	return ""
}

// ---- 视图合成（渲染层唯一读入口） ----

// buddyTaskView 是任务卡 / 胶囊 / 浮层 / 页签头共用的展示视图。
type buddyTaskView struct {
	SessionID    string
	BuddyID      string
	Title        string
	Status       string
	Activity     string
	ActivityCode bool
	Step         int
	StartedAt    time.Time
	FinishedAt   time.Time
	Error        string
	Reported     bool
	UpdatedAt    time.Time
	Elapsed      time.Duration
}

// active 报告该视图是否处于进行态（未落终态）。
func (v buddyTaskView) active() bool {
	switch v.Status {
	case buddy.TaskRunQueued, buddy.TaskRunRunning, buddy.TaskRunAwaiting, buddy.TaskRunRetrying:
		return true
	}
	return false
}

// statusLabel 返回头部状态词。
func (v buddyTaskView) statusLabel() string {
	switch v.Status {
	case buddy.TaskRunQueued:
		return locales.BuddyTaskStatusQueued()
	case buddy.TaskRunRunning:
		return locales.BuddyTaskStatusRunning()
	case buddy.TaskRunAwaiting:
		return locales.BuddyTaskStatusAwaiting()
	case buddy.TaskRunRetrying:
		return locales.BuddyTaskStatusRetrying()
	case buddy.TaskRunCompleted:
		return locales.BuddyTaskStatusCompleted()
	case buddy.TaskRunFailed:
		return locales.BuddyTaskStatusFailed()
	case buddy.TaskRunStopped:
		return locales.BuddyTaskStatusStopped()
	default:
		return locales.BuddyTaskStatusRunning()
	}
}

// accentColor 返回卡片左色条与状态图标的主色。
func (v buddyTaskView) accentColor(tk *theme.Tokens) ui.Color {
	switch v.Status {
	case buddy.TaskRunAwaiting, buddy.TaskRunRetrying:
		return tk.Warning
	case buddy.TaskRunFailed:
		return tk.Error
	case buddy.TaskRunStopped, buddy.TaskRunQueued:
		return tk.TextTertiary
	case buddy.TaskRunCompleted:
		return tk.Success
	default:
		return tk.Primary
	}
}

// bodyText 返回卡片第二行正文。
func (v buddyTaskView) bodyText() string {
	switch v.Status {
	case buddy.TaskRunQueued:
		return locales.BuddyTaskBodyQueued()
	case buddy.TaskRunFailed:
		if strings.TrimSpace(v.Error) != "" {
			return locales.BuddyTaskBodyFailedDetail(v.Error)
		}
		return locales.BuddyTaskBodyFailed()
	case buddy.TaskRunStopped:
		return locales.BuddyTaskBodyStopped()
	case buddy.TaskRunCompleted:
		if !v.Reported {
			return locales.BuddyTaskBodyCompletedUnreported()
		}
		return locales.BuddyTaskStatusCompleted()
	}
	return v.Activity
}

// metaText 返回头部右侧的步数/耗时文案。
func (v buddyTaskView) metaText() string {
	var parts []string
	if v.active() && v.Step > 0 {
		parts = append(parts, locales.BuddyTaskStepCount(v.Step))
	}
	if v.Elapsed >= time.Second {
		parts = append(parts, shortDuration(v.Elapsed))
	}
	return strings.Join(parts, " · ")
}

// shortDuration 是紧凑耗时文案（「12s」「1m10s」）。
func shortDuration(d time.Duration) string {
	if d < time.Second {
		return "0s"
	}
	total := int(d.Seconds())
	if total < 60 {
		return fmt.Sprintf("%ds", total)
	}
	if total < 3600 {
		m, s := total/60, total%60
		if s == 0 {
			return fmt.Sprintf("%dm", m)
		}
		return fmt.Sprintf("%dm%ds", m, s)
	}
	h, m := total/3600, total%3600/60
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh%dm", h, m)
}

// currentBuddyTasks 返回当前显示的伙伴主会话对应的任务视图列表。
//
// 只在当前会话是某个伙伴的 canonical 会话时返回；其它会话返回 nil。
// 排序：进行态在前（按开始时间），已结束按结束时间倒序。持久化任务清单
// 与快照按 TTL 缓存，不在每帧查库。
func (app *ChatApp) currentBuddyTasks() []buddyTaskView {
	if app == nil || app.BuddyService == nil || app.CurrentSession == nil {
		return nil
	}
	sessionID := app.CurrentSession.ID
	buddyID := app.currentBuddyIDForSession(sessionID)
	if buddyID == "" {
		return nil
	}
	app.refreshBuddyTaskStore(buddyID)
	return app.composeBuddyTaskViews(buddyID)
}

// currentBuddyIDForSession 返回「该会话是哪个伙伴的主会话」；不是则空串。
func (app *ChatApp) currentBuddyIDForSession(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	app.mu.Lock()
	defer app.mu.Unlock()
	for _, p := range app.Buddies {
		if p != nil && p.CanonicalSessionID == sessionID {
			return p.ID
		}
	}
	return ""
}

// refreshBuddyTaskStore 按 TTL / 脏标记刷新持久化任务清单与运行快照。
func (app *ChatApp) refreshBuddyTaskStore(buddyID string) {
	app.mu.Lock()
	dirty := app.buddyTaskCacheDirty
	if dirty {
		// 先消费脏标记：查询期间若事件线程再次置脏，下一帧还会刷新。
		app.buddyTaskCacheDirty = false
	}
	app.mu.Unlock()
	fresh := app.buddyTaskCacheBuddy == buddyID && !dirty &&
		time.Since(app.buddyTaskCacheAt) < buddyTaskStoreTTL
	if fresh {
		return
	}
	// 渲染线程上的兜底查询给个短超时：数据库此刻若被写协程占着，宁可沿用上一份
	// 快照，也不让 UI 帧被 fsync 卡住（实时进度由内存 fold 提供，不依赖这次查询）。
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if app.buddyTaskCacheBuddy != buddyID {
		app.buddyTaskCacheIDs = nil
		app.buddyTaskCacheRuns = nil
	}
	ids, idsErr := app.BuddyService.DelegatedTaskIDs(ctx, buddyID)
	runs, runsErr := app.BuddyService.TaskRuns(ctx, buddyID, 50)
	app.buddyTaskCacheBuddy = buddyID
	app.buddyTaskCacheAt = time.Now()
	if idsErr == nil {
		app.buddyTaskCacheIDs = ids
	}
	if runsErr == nil {
		next := make(map[string]*buddy.TaskRun, len(runs))
		for _, r := range runs {
			if r != nil {
				next[r.TaskSessionID] = r
			}
		}
		app.buddyTaskCacheRuns = next
	}
	// 查询失败（超时/锁竞争）时保留上一份缓存，下一帧/下一轮继续沿用，
	// 不把已展示的历史任务瞬间清空。
}

// composeBuddyTaskViews 把「link 清单 ∪ 落盘快照 ∪ 内存实时 fold」合成为视图。
func (app *ChatApp) composeBuddyTaskViews(buddyID string) []buddyTaskView {
	seen := make(map[string]bool)
	var ids []string
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	for _, id := range app.buddyTaskCacheIDs {
		add(id)
	}
	for id := range app.buddyTaskCacheRuns {
		add(id)
	}
	app.mu.Lock()
	liveCopies := make(map[string]buddyTaskLive, len(app.buddyTaskLive))
	for id, live := range app.buddyTaskLive {
		if live != nil && live.buddyID == buddyID {
			liveCopies[id] = *live
			add(id)
		}
	}
	app.mu.Unlock()

	// 只收集任务 ID 的会话元数据（侧栏可能有几百个会话，不做全量 map 重建）。
	metas := make(map[string]sessionMetaLite, len(ids))
	for _, m := range app.sessionMetasCached() {
		if seen[m.ID] {
			metas[m.ID] = sessionMetaLite{Title: m.Title, Archived: m.Archived, Found: true}
		}
	}

	now := time.Now()
	views := make([]buddyTaskView, 0, len(ids))
	for _, id := range ids {
		meta := metas[id]
		if meta.Archived {
			continue
		}
		run := app.buddyTaskCacheRuns[id]
		live, hasLive := liveCopies[id]
		hasRun := run != nil
		if !hasLive && !hasRun {
			// 只有 link、没有任何运行痕迹（历史任务从没跑过或从未启动）：不进列表。
			continue
		}
		if !hasLive && !meta.Found {
			// 会话已被删除、本进程也没有实时态：残留的落盘快照不再展示。
			continue
		}

		v := buddyTaskView{SessionID: id, BuddyID: buddyID}
		if live.buddyID != "" {
			v.Title = live.title
			v.Status = live.status
			v.Activity = live.activity
			v.ActivityCode = live.activityCode
			v.Step = live.step
			v.StartedAt = live.startedAt
			v.FinishedAt = live.finishedAt
			v.Error = live.errText
			v.Reported = live.reported
			v.UpdatedAt = live.updatedAt
		}
		if v.Title == "" && meta.Title != "" {
			v.Title = meta.Title
		}
		if run != nil {
			if v.Title == "" {
				v.Title = run.Title
			}
			if v.Status == "" {
				v.Status = run.Status
				v.Activity = run.Activity
				v.ActivityCode = run.ActivityCode
				v.Step = run.Step
				v.StartedAt = run.StartedAt
				v.FinishedAt = run.FinishedAt
				v.Error = run.Error
				v.UpdatedAt = run.UpdatedAt
			}
			if v.StartedAt.IsZero() {
				v.StartedAt = run.StartedAt
			}
		}
		if v.Title == "" {
			v.Title = locales.BuddyTaskUntitled()
		}
		if v.Status == "" {
			v.Status = buddy.TaskRunQueued
		}

		// 运行时事实优先：Seat 决定「是否真的在跑」，awaitingSessions 决定「是否在等人」。
		app.mu.Lock()
		running := app.isSessionRunningLocked(id)
		seat := app.Seats.Get(id)
		app.mu.Unlock()
		startedAtSeat := time.Time{}
		if seat != nil {
			startedAtSeat = seat.StartedAt()
		}
		awaiting := app.isSessionAwaiting(id)

		switch {
		case awaiting:
			v.Status = buddy.TaskRunAwaiting
			if v.Activity == "" {
				v.Activity = locales.BuddyTaskAwaitingYou()
			}
			v.ActivityCode = false
		case running:
			// 正在跑：无论 fold 是否漏了新一轮的 turn.started，都以运行态为准；
			// 但「重试中」是运行态下的子状态（模型 429 退避时 seat 仍是 running），
			// 不能被这里覆盖掉。
			if v.Status != buddy.TaskRunRetrying {
				v.Status = buddy.TaskRunRunning
			}
			if v.StartedAt.IsZero() {
				v.StartedAt = startedAtSeat
			}
		default:
			// 没有轮次在跑也不在等人：清掉可能过期的进行态（重启遗留 / 收尾事件遗失）。
			switch v.Status {
			case buddy.TaskRunRunning, buddy.TaskRunAwaiting, buddy.TaskRunRetrying:
				v.Status = buddy.TaskRunStopped
				if v.FinishedAt.IsZero() {
					v.FinishedAt = now
				}
				v.Activity = ""
				v.ActivityCode = false
			case buddy.TaskRunQueued:
				if seat != nil && seat.QueueLen() > 0 {
					break // 确实在排队
				}
				// 刚派发还没起跑的极短窗口保留排队态；持久化遗留的排队态收口为已停止。
				if !hasLive || now.Sub(v.UpdatedAt) > 15*time.Second {
					v.Status = buddy.TaskRunStopped
					if v.FinishedAt.IsZero() {
						v.FinishedAt = v.UpdatedAt
					}
					v.Activity = ""
					v.ActivityCode = false
				}
			}
		}

		// 没有实时 fold 的持久化完成记录：报告卡已在会话里（或早已落地），
		// 会话内不再重复出任务卡（胶囊浮层仍可查看历史）。
		if !hasLive && v.Status == buddy.TaskRunCompleted {
			v.Reported = true
		}

		// 耗时：进行中按现在算，终态按起止算。
		base := v.StartedAt
		if base.IsZero() {
			base = startedAtSeat
		}
		if !base.IsZero() {
			if v.active() {
				v.Elapsed = now.Sub(base)
				if v.Elapsed < 0 {
					v.Elapsed = 0
				}
			} else if !v.FinishedAt.IsZero() && v.FinishedAt.After(base) {
				v.Elapsed = v.FinishedAt.Sub(base)
			}
		}
		views = append(views, v)
	}

	// 排序：进行态（等待确认最前，其次运行/重试/排队，按开始时间）→ 终态按结束时间倒序。
	rank := func(s string) int {
		switch s {
		case buddy.TaskRunAwaiting:
			return 0
		case buddy.TaskRunRunning:
			return 1
		case buddy.TaskRunRetrying:
			return 2
		case buddy.TaskRunQueued:
			return 3
		default:
			return 4
		}
	}
	sortBuddyTasks(views, rank)
	return views
}

type sessionMetaLite struct {
	Title    string
	Archived bool
	Found    bool
}

// sortBuddyTasks 对任务视图做两段排序（进行态优先，终态按结束时间倒序）。
func sortBuddyTasks(views []buddyTaskView, rank func(string) int) {
	for i := 1; i < len(views); i++ {
		for j := i; j > 0; j-- {
			a, b := views[j-1], views[j]
			ra, rb := rank(a.Status), rank(b.Status)
			swap := false
			if ra != rb {
				swap = ra > rb
			} else if ra < 4 {
				swap = a.StartedAt.After(b.StartedAt)
			} else {
				swap = a.FinishedAt.Before(b.FinishedAt)
			}
			if !swap {
				break
			}
			views[j-1], views[j] = views[j], views[j-1]
		}
	}
}

// conversationBuddyTaskCards 筛选当前应显示在会话流里的任务卡：
// 进行态全部显示；终态只保留「无回报的完成 / 失败 / 已停止」且未超过停留时长。
func conversationBuddyTaskCards(views []buddyTaskView, now time.Time) []buddyTaskView {
	var out []buddyTaskView
	for _, v := range views {
		if v.active() {
			out = append(out, v)
			continue
		}
		if v.FinishedAt.IsZero() || now.Sub(v.FinishedAt) > buddyTaskLinger {
			continue
		}
		if v.Status == buddy.TaskRunCompleted && v.Reported {
			// 已完成且已回报：会话里马上会出现（或已经出现）回报卡，任务卡让位。
			continue
		}
		out = append(out, v)
	}
	return out
}

// popoverBuddyTaskViews 是胶囊浮层的列表：进行态 + 最近结束的若干条（持久化可查）。
func popoverBuddyTaskViews(views []buddyTaskView) []buddyTaskView {
	if len(views) > buddyTaskPopoverLimit {
		return views[:buddyTaskPopoverLimit]
	}
	return views
}
