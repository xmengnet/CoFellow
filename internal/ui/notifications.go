package ui

// notifications.go：UI 层与通知策略层（internal/notify）的接缝。
//
// 边界：UI 不做通知判定（那是 notify 的事），只负责四件事：
//   1. 把内核事件转发给 Notifier（applyTurnEvent 里调用）；
//   2. 提供判定所需的事实（窗口焦点、当前会话、按会话查标题）；
//   3. 交互请求结算时撤销对应通知；
//   4. 设置页开关的写盘与热应用。
//
// 平台能力（mygo.NewNotification）只出现在宿主入口，本文件不 import mygo 的通知 API，
// 这样 headless 测试与 CLI 都不会因为通知能力而分叉。

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/notify"
	"liyp.cc/cofellow/locales"
)

// NotificationSettingsDraft 是设置页里通知开关的草稿态。
//
// 它是投影而不是事实：唯一事实在 config.json 的 notifications 段。
// 打开设置时由 SettingsFromConfig 从磁盘读入，点击开关时先写盘再回填。
type NotificationSettingsDraft struct {
	Enabled      bool
	Sound        bool
	OnAsk        bool
	OnAutomation bool
}

// Settings 重建为策略层可用的偏好。
func (d NotificationSettingsDraft) Settings() notify.Settings {
	return notify.Settings{
		Enabled:      d.Enabled,
		Sound:        d.Sound,
		OnAsk:        d.OnAsk,
		OnAutomation: d.OnAutomation,
	}
}

// view 生成配置投影（写盘与宿主热应用时用）。
func (d NotificationSettingsDraft) view() config.NotificationSettingsView {
	return config.NotificationSettingsView{
		Enabled:      d.Enabled,
		Sound:        d.Sound,
		OnAsk:        d.OnAsk,
		OnAutomation: d.OnAutomation,
	}
}

// draftFromConfig 从磁盘配置装配草稿（缺失字段按开启处理，与 Normalize 同口径）。
func notificationDraftFromConfig(cfg *config.AppConfig) NotificationSettingsDraft {
	v := cfg.DefaultNotificationsSettings()
	return NotificationSettingsDraft{
		Enabled:      v.Enabled,
		Sound:        v.Sound,
		OnAsk:        v.OnAsk,
		OnAutomation: v.OnAutomation,
	}
}

// forwardTurnEventToNotifier 把一条内核事件交给通知策略层。
//
// 在 applyTurnEvent 的最前面调用：事件是旁路能力，通知判定再出错也不能
// 影响消息渲染。Notifier 内部只做判定与去重，平台调用由宿主 Sender 完成。
func (app *ChatApp) forwardTurnEventToNotifier(ev types.TurnEvent) {
	app.mu.Lock()
	n := app.Notifier
	app.mu.Unlock()
	if n == nil {
		return
	}
	n.HandleEvent(ev)
}

// notificationInput 组装判定所需的运行态快照。
//
// 这是 Notifier 的 SetInput 回调，可能在执行协程上被调用：只读 app 字段，
// 不做 IO。会话标题经 SessionTitleFor 惰性查询（只对要通知的事件查一次）。
func (app *ChatApp) notificationInput() notify.Input {
	app.mu.Lock()
	focused := app.WindowFocused
	idle := app.userIdleLocked(time.Now())
	activeSessionID := ""
	if app.CurrentSession != nil && !app.Draft {
		activeSessionID = app.CurrentSession.ID
	}
	app.mu.Unlock()

	return notify.Input{
		Focused:         focused,
		Idle:            idle,
		ActiveSessionID: activeSessionID,
		SessionTitleFor: app.sessionTitleForNotifications,
	}
}

// presenceWindow 是「人还在电脑前」的判定窗口。
//
// 最近一次真实输入（键/文本/指针按下）在这个窗口内，就认为人在场；
// 超过则视为离开（电脑放着没人）。取 2 分钟：足够覆盖「读一段长回答」
// 这种没有输入的停顿，又不会把「离开半小时」误判成还在看。
const presenceWindow = 2 * time.Minute

// noteUserInput 记录一次真实用户输入的时刻（根容器 ObserveInput 调用）。
//
// 只记时刻，不做别的：在场判定在读取时按 presenceWindow 现算，
// 避免为「是否在场」维护一个需要定时翻转的布尔状态。
func (app *ChatApp) noteUserInput(at time.Time) {
	if at.IsZero() {
		at = time.Now()
	}
	app.mu.Lock()
	if at.After(app.lastInputAt) {
		app.lastInputAt = at
	}
	app.mu.Unlock()
}

// userIdleLocked 判断此刻人是否不在电脑前（调用方须持有 app.mu）。
//
// 从未记录过输入（刚启动、或宿主没接 ObserveInput）时按「在场」处理：
// 宁可少打扰，也不要因为缺少信号就把通知全弹出来。
func (app *ChatApp) userIdleLocked(now time.Time) bool {
	if app.lastInputAt.IsZero() {
		return false
	}
	return now.Sub(app.lastInputAt) > presenceWindow
}

// markViewedIfPresent 在「人真的在电脑前且正在看某会话」时向手机广播查看信号。
//
// 判据与通知策略同源：窗口聚焦 + 未空闲 + 当前显示该会话（非草稿）。
// 广播按 viewedBroadcastInterval 节流（在 service 层），这里只做在场判定。
// 由 View 帧首调用（UI 线程），因此可以安全读 app 字段。
//
// UI 侧再节流一次（viewedMarkInterval）：View 每帧都调，若每帧都进 service
// 会带来无谓的锁竞争与 map 写。2 秒一次足够让手机端「PC 已看过」保持新鲜。
func (app *ChatApp) markViewedIfPresent() {
	if app.Service == nil {
		return
	}
	now := time.Now()
	app.mu.Lock()
	if !app.lastViewedMark.IsZero() && now.Sub(app.lastViewedMark) < viewedMarkInterval {
		app.mu.Unlock()
		return
	}
	focused := app.WindowFocused
	idle := app.userIdleLocked(now)
	sessionID := ""
	if app.CurrentSession != nil && !app.Draft {
		sessionID = app.CurrentSession.ID
	}
	if focused && !idle && sessionID != "" {
		app.lastViewedMark = now
	}
	app.mu.Unlock()

	if !focused || idle || sessionID == "" {
		return
	}
	app.Service.MarkSessionViewed(sessionID, now)
}

// viewedMarkInterval 是 UI 侧调用 MarkSessionViewed 的最小间隔（见 markViewedIfPresent）。
const viewedMarkInterval = 2 * time.Second

// sessionTitleForNotifications 返回某会话的标题（用于通知正文）。
//
// 取 ListSessions 的元数据索引：它是内存缓存，不读盘、不反序列化整条历史。
// 找不到时返回空串，通知正文自动回落到兜底文案。
func (app *ChatApp) sessionTitleForNotifications(sessionID string) string {
	if sessionID == "" || app.SessionStore == nil {
		return ""
	}
	metas, err := app.SessionStore.ListSessions()
	if err != nil {
		return ""
	}
	for _, m := range metas {
		if m.ID == sessionID {
			return m.Title
		}
	}
	return ""
}

// NotifyAskSettled 撤销某次交互请求对应的通知（答复或请求被取消后调用）。
//
// 答复可能来自任何 adapter（桌面卡片、Web、CLI、手机），因此撤销不能只挂
// 在桌面按钮上：内核的 OnSettled 与 plan 控制器都会走到这里。幂等。
func (app *ChatApp) NotifyAskSettled(requestID string) {
	app.mu.Lock()
	n := app.Notifier
	app.mu.Unlock()
	if n != nil {
		n.ClearAsk(requestID)
	}
}

// ClearNotificationsOnFocusRegain 回到前台时清空通知中心里的残留
// （原版语义：App.OnDidBecomeActive → ClearNotifications）。
func (app *ChatApp) ClearNotificationsOnFocusRegain() {
	app.mu.Lock()
	n := app.Notifier
	app.mu.Unlock()
	if n != nil {
		n.ClearAll()
	}
}

// SetNotificationSettings 保存通知偏好：写盘 → 回填草稿 → 热应用策略层。
//
// 与记忆开关同一套顺序（settings-spec.md「UI 写盘 → 通知 Runtime 热更新」）：
// 写盘失败时不翻转 UI，也不改策略层，界面与磁盘保持一致。
func (app *ChatApp) SetNotificationSettings(next NotificationSettingsDraft) {
	app.mu.Lock()
	defer app.mu.Unlock()

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	enabled, sound, onAsk, onAutomation := next.Enabled, next.Sound, next.OnAsk, next.OnAutomation
	cfg.Notifications.Enabled = &enabled
	cfg.Notifications.Sound = &sound
	cfg.Notifications.OnAsk = &onAsk
	cfg.Notifications.OnAutomation = &onAutomation
	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, locales.NotificationsSaveFailed(), err.Error())
		return
	}

	app.SettingsDraft.Notifications = next
	if app.Notifier != nil {
		app.Notifier.UpdateSettings(next.Settings())
	}
	if app.OnNotificationPreferencesChanged != nil {
		app.OnNotificationPreferencesChanged(next.view())
	}

	switch {
	case !next.Enabled:
		app.toast(feedback.ToastWarning, locales.NotificationsDisabledTitle(), locales.NotificationsDisabledDesc())
	case !next.OnAsk:
		app.toast(feedback.ToastSuccess, locales.NotificationsSavedQuietTitle(), locales.NotificationsSavedQuietDesc())
	default:
		app.toast(feedback.ToastSuccess, locales.NotificationsSavedQuietTitle(), locales.NotificationsSavedAllDesc())
	}
}

// renderNotificationSettings 「设置 → 常规」里的通知卡片组。
//
// 四个开关都是即时生效的：点击即写盘并热应用策略层，不做「保存」按钮——
// 通知偏好是偏好，不是需要一整套表单一起提交的业务配置
// （与记忆开关同一套交互，见 settings_memory.go）。
func (app *ChatApp) renderNotificationSettings(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft.Notifications

	settingsCardGroup(c, tk, locales.NotificationsGroup(),
		locales.NotificationsGroupDesc(), func() {
			settingsCardRow(c, locales.NotificationsSystem(),
				locales.NotificationsSystemDesc(), func() {
					settingsToggle(c, tk, d.Enabled, locales.NotificationsToggle(), func() {
						next := *d
						next.Enabled = !next.Enabled
						app.SetNotificationSettings(next)
					})
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, locales.NotificationsSound(),
				locales.NotificationsSoundDesc(), func() {
					// 提示音是总开关的子能力：关掉通知后它没有意义，
					// 这里显式展示禁用态，而不是让用户点一个永不生效的开关。
					if !d.Enabled {
						display.Tag(c, locales.NotificationsOffWithMaster(), display.TagProps{Size: theme.Small, Color: display.TagGray})
						return
					}
					settingsToggle(c, tk, d.Sound, locales.NotificationsSoundToggle(), func() {
						next := *d
						next.Sound = !next.Sound
						app.SetNotificationSettings(next)
					})
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, locales.NotificationsOnAsk(),
				locales.NotificationsOnAskDesc(), func() {
					if !d.Enabled {
						display.Tag(c, locales.NotificationsOffWithMaster(), display.TagProps{Size: theme.Small, Color: display.TagGray})
						return
					}
					settingsToggle(c, tk, d.OnAsk, locales.NotificationsAskToggle(), func() {
						next := *d
						next.OnAsk = !next.OnAsk
						app.SetNotificationSettings(next)
					})
				})

			settingsCardDivider(c, tk)

			settingsCardRow(c, locales.NotificationsOnAutomation(),
				locales.NotificationsOnAutomationDesc(), func() {
					if !d.Enabled {
						display.Tag(c, locales.NotificationsOffWithMaster(), display.TagProps{Size: theme.Small, Color: display.TagGray})
						return
					}
					settingsToggle(c, tk, d.OnAutomation, locales.NotificationsAutomationToggle(), func() {
						next := *d
						next.OnAutomation = !next.OnAutomation
						app.SetNotificationSettings(next)
					})
				})
		})
}

// SetWindowFocused 更新窗口焦点快照。唯一写入方是宿主（mygo OnFocus/OnBlur）。
//
// 用 ui 锁保护：判定路径在执行协程上读它，焦点事件在主线程写它。
func (app *ChatApp) SetWindowFocused(focused bool) {
	app.mu.Lock()
	app.WindowFocused = focused
	app.mu.Unlock()
}

// NotificationInput 暴露判定所需的运行态快照（宿主接线用）。
func (app *ChatApp) NotificationInput() notify.Input { return app.notificationInput() }

// NotificationsSettings 返回当前生效的通知偏好（宿主接线时投影到策略层用）。
func (app *ChatApp) NotificationsSettings() notify.Settings {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.SettingsDraft.Notifications.Settings()
}

// FocusSessionFromNotification 由通知点击触发：切换到目标会话。
//
// 「把窗口带到前台」由宿主在调用本方法之前完成（见 hostnotify.Mount 的
// activate 回调）——UI 层不持有窗口，也不该知道窗口怎么提上来。
//
// 会话可能已删除或来自上次运行（跨进程存活的通知），此时切换失败；
// 静默忽略即可，用户至少已被带回应用。
func (app *ChatApp) FocusSessionFromNotification(sessionID string) {
	if sessionID == "" {
		return
	}
	app.Dispatcher(func() {
		app.SelectSession(sessionID)
	})
}

// FocusAutomationFromNotification 由自动化通知点击触发：打开自动化列表页。
//
// 自动化/闲时任务的终态通知没有会话可切（任务身份不是会话 ID），
// 落到「自动化」主视图是最接近的落点，用户能在那里看到运行历史。
func (app *ChatApp) FocusAutomationFromNotification() {
	app.Dispatcher(func() {
		app.mu.Lock()
		// Tab 1 是自动化主视图（0 对话 / 1 自动化 / 2 插件市场）。
		app.ActiveTab = 1
		// 进入自动化页要先退出可能的列表/编辑子态，落到列表而不是上次的编辑草稿。
		app.CloseAutomationEdit()
		app.mu.Unlock()
	})
}

// markSessionUnreadFromTurn 轮次终态自动置未读（Notifier 的 onUnread 回调）。
//
// 与右键菜单的 MarkSessionUnread 分开：那个是用户显式动作，会写状态栏提示；
// 这里是静默的后台行为，不能因为「后台任务跑完了」就改状态栏文案。
//
// 注意规则已由 notify.ShouldMarkUnread 判定过（完成/失败 + 用户没在看），
// 这里只负责落库与刷新角标。
func (app *ChatApp) MarkSessionUnreadFromTurn(sessionID string) {
	if sessionID == "" || app.SessionStore == nil {
		return
	}

	app.mu.Lock()
	// 用户正在这个会话里看着：未读标记无意义（打开即清除，见 SelectSession）。
	alreadyOpen := app.CurrentSession != nil && !app.Draft && app.CurrentSession.ID == sessionID
	app.mu.Unlock()
	if alreadyOpen {
		return
	}

	if err := app.SessionStore.SetSessionUnread(sessionID, true); err != nil {
		// 未读是旁路展示状态，写失败不该影响任何主流程，也不弹错误。
		return
	}
	app.refreshUnreadBadge()
	app.dispatchUI(func() {})
}

// refreshUnreadBadge 重算未读总数并交给宿主更新应用角标（自己加锁）。
//
// 角标是「不打扰的注意力机制」，与通知开关无关：用户关掉通知后，
// Dock/任务栏上的数字仍应告诉他有几个任务跑完了。
func (app *ChatApp) refreshUnreadBadge() {
	app.mu.Lock()
	count := app.refreshUnreadBadgeLocked()
	app.mu.Unlock()
	app.notifyUnreadCount(count)
}

// refreshUnreadBadgeLocked 是持有 app.mu 时的版本：只算数，调用方在解锁后
// 用返回的计数调宿主回调。
//
// 不在这里直接调回调：宿主实现会同步到 UI 主线程（mygo.SetBadgeCount），
// 在锁内调用会与主线程上的 View 互等。
func (app *ChatApp) refreshUnreadBadgeLocked() int {
	return app.UnreadSessionCount()
}

// notifyUnreadCount 把计数交给宿主（必须在 app.mu 之外调用）。
func (app *ChatApp) notifyUnreadCount(count int) {
	if app.OnUnreadCountChanged != nil {
		app.OnUnreadCountChanged(count)
	}
}

// UnreadSessionCount 返回未归档的未读会话数（角标与侧栏「未读」视图同源）。
func (app *ChatApp) UnreadSessionCount() int {
	if app.SessionStore == nil {
		return 0
	}
	metas, err := app.SessionStore.ListSessions()
	if err != nil {
		return 0
	}
	n := 0
	for _, m := range metas {
		if m.Unread && !m.Archived {
			n++
		}
	}
	return n
}

// TrayTaskItem 是托盘「最近任务」菜单里的一条纯数据快照。
//
// 只存渲染需要的事实（标题 / 是否在跑 / 是否未读），不持有 Session 引用：
// 托盘菜单在平台线程上重建，不能碰内核对象。
type TrayTaskItem struct {
	ID      string
	Title   string
	Running bool
	Unread  bool
}

// RecentTasksForTray 返回托盘菜单用的最近任务（已归档的不进）。
//
// 排序与侧栏一致（置顶优先 + 更新时间倒序），但只取前 limit 条：
// 托盘菜单是快捷入口，不是任务管理器。标题已剥离项目名前缀。
func (app *ChatApp) RecentTasksForTray(limit int) []TrayTaskItem {
	if limit <= 0 || app.SessionStore == nil {
		return nil
	}
	metas, err := app.SessionStore.ListSessions()
	if err != nil {
		return nil
	}

	app.mu.Lock()
	defer app.mu.Unlock()

	out := make([]TrayTaskItem, 0, limit)
	for _, m := range metas {
		if m.Archived {
			continue
		}
		out = append(out, TrayTaskItem{
			ID:      m.ID,
			Title:   app.displaySessionTitle(m),
			Running: app.isSessionRunningLocked(m.ID),
			Unread:  m.Unread,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}
