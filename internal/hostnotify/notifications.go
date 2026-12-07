// Package hostnotify 把「通知策略层」（internal/notify）接到 mygo 桌面平台。
//
// 分层：策略在 internal/notify（纯 Go、可测、不依赖 mygo）；
// 平台能力（D-Bus / UNUserNotificationCenter / win32）只在本包出现。
// 这样 CLI 与 Web 入口不需要任何通知依赖，headless 测试也不会碰窗口。
package hostnotify

import (
	"github.com/egoist/mygo"

	"liyp.cc/cofellow/internal/notify"
	internalui "liyp.cc/cofellow/internal/ui"
)

// Sender 是 notify.Sender 的 mygo 实现。
//
// 关键点：
//   - 用固定的消息 ID（notify.NotificationID 生成）：同一会话的终态通知会替换
//     而不是堆叠；通知 ID 也能跨进程存活（macOS 通知中心保留上次运行的通知）。
//   - Show 失败（平台不支持 / 用户拒绝 / 无 D-Bus）一律静默：通知是旁路能力，
//     不能因为弹不出通知就打断主流程。
//   - 对象强引用由 mygo 内部的 byID 表维持（modules.go 的 notifications.byID），
//     用固定 ID 即可保证点击监听不会因对象被回收而丢失。
type Sender struct {
	// activate 把主窗口提到前台（Restore → Show → Focus）。
	//
	// 由宿主注入而不是本包自己拿窗口：窗口在 App.WhenReady 里才创建，晚于
	// Mount，且 hostnotify 不该持有窗口引用。可能为 nil（Web/CLI/无窗口宿主）。
	activate func()
}

// playSound 是 Show 里的发声动作，抽成变量以便测试断言「哪种情况该响」。
//
// 不直接调 PlayNotificationSound 的原因：测试要能在无声卡环境下判定
// 「有没有要求发声」，而不是去听。生产值见 sounds.go。
var playSound = PlayNotificationSound

// shouldPlaySound 决定一条通知要不要出声：用户关掉提示音（Silent）就不响。
//
// 抽成纯函数而不是写在 Show 里：Show 会碰 mygo 的平台通知能力，
// 在没有窗口/事件循环的测试进程里会阻塞；而这个判定才是真正要锁住的语义。
func shouldPlaySound(m notify.Message) bool { return !m.Silent }

// Show 展示一条通知。
func (s *Sender) Show(m notify.Message) {
	// 提示音由 CoFellow 自己播，不交给通知守护进程。
	//
	// 顺序与理由见 sounds.go：系统通知的「静音」标记只对部分守护进程
	// 生效，用户在我们这边打开了提示音却仍听不到。自播放在最前面，
	// 保证「通知弹不出来（无 D-Bus / 权限被拒）但声音该响」时也能听到。
	if shouldPlaySound(m) {
		playSound()
	}
	if !mygo.NotificationsSupported() {
		// macOS 未打包、Linux 无 D-Bus 会话都属于正常情况，静默跳过。
		return
	}
	// 系统通知一律带 Silent：声音已由上面自己播，不能再让守护进程叠一层，
	// 否则在那些实现了 suppress-sound 的桌面（KDE / GNOME）会响两声。
	//
	// 不注册 per-notification 的 OnClick：点击统一走 App 级的
	// OnNotificationClick（见 Mount）。mygo 在通知被点击时会先触发
	// per-notification 监听、再触发 App 级监听，两处都注册会导致同一击
	// 触发两次激活；而 App 级还能兜住「上次运行遗留、当前进程没有对应
	// Notification 对象」的跨进程通知，覆盖面严格更大。
	_ = mygo.NewNotification(mygo.NotificationOptions{
		ID:     m.ID,
		Title:  m.Title,
		Body:   m.Body,
		Silent: true,
	}).Show()
}

// Close 撤销一条通知（用户答复后调用）。
func (s *Sender) Close(id string) {
	if !mygo.NotificationsSupported() {
		return
	}
	// mygo 的 Close 是 *Notification 的方法：用同名 ID 构造再 Close，
	// 等价于撤销系统中那条（byID 表按 ID 索引，见 modules.go）。
	mygo.NewNotification(mygo.NotificationOptions{ID: id}).Close()
}

// Clear 清空本应用的全部通知。
func (s *Sender) Clear() {
	if !mygo.NotificationsSupported() {
		return
	}
	mygo.ClearNotifications()
}

// Mount 装配通知能力并注入 ChatApp。
//
// 步骤：
//  1. 构造 mygo Sender 与 Notifier，注入 app（此后 applyTurnEvent 会转发事件）；
//  2. 点击通知 → 先把主窗口提到前台，再按 ID 切到对应会话 / 自动化页；
//  3. 窗口重新获得焦点 → 清空通知中心残留（原版 App.OnDidBecomeActive 语义）。
//
// activate 由宿主注入（把主窗口 Restore→Show→Focus）。它不能由本包自己
// 实现：窗口在 App.WhenReady 里才创建，晚于 Mount。为 nil 时点击只切会话
// 不提窗口（无窗口宿主，如 Web/CLI）。
//
// 必须在 App.Run 之前调用（OnDidBecomeActive 的监听要求）。
func Mount(app *internalui.ChatApp, activate func()) *notify.Notifier {
	sender := &Sender{activate: activate}
	n := notify.New(sender)
	// 判定所需的运行态（焦点 + 当前会话 + 标题）由 UI 提供；这里只接线。
	n.SetInput(app.NotificationInput)
	// 轮次终态自动置未读（侧栏蓝点）：与通知总开关无关，关掉通知后仍工作。
	n.SetOnUnread(app.MarkSessionUnreadFromTurn)
	app.Notifier = n
	// 启动期把磁盘里的通知偏好投影到策略层。ChatApp 构造时还没有 Notifier，
	// 因此这一步必须在这里补上，否则默认偏好要等用户点一次开关才生效。
	n.UpdateSettings(app.NotificationsSettings())

	// 点击统一在 App 级处理，而不是每条通知各注册一个 OnClick：
	//   - 同一击只走一次（两处都注册会触发两次激活）；
	//   - 能兜住跨进程通知：上次运行留在通知中心的那条，本进程没有对应
	//     Notification 对象，per-notification 监听根本不会被调用。
	mygo.App.OnNotificationClick(func(id string) {
		parsed, ok := notify.ParseNotificationID(id)
		if !ok {
			return
		}
		// 先把窗口提上来：通知只会弹在「应用不在前台」时，此时窗口可能
		// 已最小化或收进托盘，光切会话用户看不见。
		if activate != nil {
			activate()
		}
		switch parsed.Topic() {
		case notify.TopicTerminal, notify.TopicAsk:
			// SelectSession 失败（会话已删/来自上次运行）时静默忽略：
			// 用户至少已被带回应用。
			app.FocusSessionFromNotification(parsed.SessionID)
		case notify.TopicAutomation:
			// 自动化通知没有会话可切，落到自动化列表页。
			app.FocusAutomationFromNotification()
		}
	})

	// 回到前台清空通知中心残留。
	//
	// 两个信号都接：OnDidBecomeActive 只有 darwin / mobile 会发（Linux 后端
	// 没有实现，注册了在那里是死代码），而窗口焦点事件全平台都有。两者都是
	// 同一语义，ClearAll 幂等，重复触发无害。
	mygo.App.OnDidBecomeActive(func() { n.ClearAll() })

	// 未读角标：宿主是唯一的平台写入点（Dock badge / 任务栏数字 / launcher 徽标）。
	// 与通知开关无关——用户关掉系统通知后，角标仍要告诉他有几个任务跑完了。
	// SetBadgeCount 要求 App 已初始化：Mount 在 App.Run 之前调用，
	// 因此这里延迟到 WhenReady。
	app.OnUnreadCountChanged = func(count int) {
		mygo.App.WhenReady(func() { mygo.App.SetBadgeCount(count) })
	}
	// 启动播种：已存在未读任务时角标要立刻正确，不能等下一次状态变化。
	mygo.App.WhenReady(func() { mygo.App.SetBadgeCount(app.UnreadSessionCount()) })
	return n
}

// TrackWindowFocus 订阅窗口焦点事件，维护 ui 侧的焦点快照。
//
// 不用 win.IsFocused() 轮询：它经 onMainValue 阻塞到主线程，事件密集时是热点。
// 焦点变化由 OnFocus/OnBlur 推送，这里只写一个布尔值（UI 侧字段只读）。
// 同时承担「回到前台清空通知中心」：这是全平台可用的焦点信号，
// 用它替代 Linux 上不存在的 App.OnDidBecomeActive。
func TrackWindowFocus(win *mygo.Window, app *internalui.ChatApp) {
	if win == nil {
		return
	}
	// 播种真实值：构造期窗口还不存在，UI 里的零值（未聚焦）未必正确。
	app.SetWindowFocused(win.IsFocused())
	win.OnFocus(func() {
		app.SetWindowFocused(true)
		// 用户已经回到应用，通知中心里的残留不该再挂着。
		app.ClearNotificationsOnFocusRegain()
	})
	win.OnBlur(func() { app.SetWindowFocused(false) })
}
