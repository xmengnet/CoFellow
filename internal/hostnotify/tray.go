// Package hostnotify 的托盘部分：状态栏图标 + 常驻后台。
//
// 用户诉求（对齐其它 Agent 客户端的常见形态）：
//   - 状态栏图标常驻，关掉主窗口后应用继续在后台跑任务；
//   - 图标菜单给快捷入口：最近几个任务、新建任务、打开窗口、退出；
//   - 设置里能选「关闭主窗口时最小化还是退出」。
//
// 分层同通知：平台能力（mygo.NewTray）只在这里出现，
// 菜单内容由 internal/ui 提供的纯数据快照决定（TrayTaskItem）。
package hostnotify

import (
	_ "embed"
	"fmt"
	"sync"

	"github.com/egoist/mygo"

	internalui "liyp.cc/cofellow/internal/ui"
	"liyp.cc/cofellow/locales"
)

// trayIcon32 是托盘图标（32×32 PNG，Retina 与高分屏用）。
//
// 用 go:embed 而不是运行时读盘：单二进制分发下不能依赖资源目录存在。
// 由 assets/icon/cofellow-icon.svg 经 rsvg-convert 生成。
//
//go:embed tray-32.png
var trayIcon32 []byte

// TrayTaskLimit 是托盘菜单里「最近任务」的条数上限。
//
// 5 条：托盘菜单是快捷入口而不是任务管理器，条数再多反而难找；
// 更早的任务从主窗口的侧栏进。
const TrayTaskLimit = 5

// Tray 管理状态栏图标与「关窗到后台」行为。
type Tray struct {
	mu     sync.Mutex
	native *mygo.Tray
	app    *internalui.ChatApp

	// window 是主窗口（托盘菜单要唤回它）。
	window *mygo.Window

	// onQuit 由宿主注入：真正退出前的清理（保存草稿、停调度器）。
	onQuit func()

	// quitting 标记「正在真正退出」。
	//
	// 为什么需要它：mygo.App.Quit 会先关闭所有窗口，于是 win.OnClose 回调被触发，
	// 而 HandleWindowClose 会按用户的「关闭主窗口时」设置判定——若设置是「最小化」，
	// 它就会 PreventDefault 把这次关闭拦下，退出被取消。表现是点托盘的「退出 CoFellow」
	// 之后窗口只是隐藏，用户再也退不出去。退出期间必须绕过那个设置。
	quitting bool
}

// NewTray 创建托盘。app 提供菜单数据来源（最近任务）。
//
// 必须在 App.WhenReady 之后调用（mygo.NewTray 要求应用就绪）。
// 平台不支持托盘时返回 nil（不是错误）：应用照常可用，只是没有常驻图标。
func NewTray(app *internalui.ChatApp) (*Tray, error) {
	t := &Tray{app: app}
	native, err := mygo.NewTray(mygo.TrayOptions{
		// 固定 ID：Linux 上它是 StatusNotifierItem ID，面板按它记住
		// 用户是否隐藏该图标；固定之后用户的面板设置能跨启动保留。
		ID:             "cofellow-main",
		Icon:           trayIcon32,
		IconIsTemplate: false, // 我们的图标是彩色的，不要系统染色
		ToolTip:        "CoFellow",
	})
	if err != nil {
		// 缺少 libayatana-appindicator3 之类：降级为无托盘，不算致命。
		return nil, fmt.Errorf("create tray: %w", err)
	}
	t.native = native
	t.refreshMenu()
	return t, nil
}

// AttachWindow 绑定主窗口（窗口在 App.WhenReady 里才创建，晚于托盘）。
func (t *Tray) AttachWindow(win *mygo.Window) {
	t.mu.Lock()
	t.window = win
	t.mu.Unlock()
	t.refreshMenu()
}

// SetOnQuit 注入「真正退出」前的清理动作。
func (t *Tray) SetOnQuit(fn func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.onQuit = fn
}

// Available 报告托盘是否真的可用。
func (t *Tray) Available() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.native != nil
}

// refreshMenu 重建托盘菜单。
//
// 每次都要重建而不是原地改：最近任务的集合与运行态一直在变，
// 平台菜单项不支持逐项热改（mygo 的 SetMenu 是整棵替换）。
func (t *Tray) refreshMenu() {
	t.mu.Lock()
	native := t.native
	onQuit := t.onQuit
	t.mu.Unlock()
	if native == nil {
		return
	}

	items := make([]*mygo.MenuItem, 0, TrayTaskLimit+8)

	// 1. 最近任务
	tasks := t.app.RecentTasksForTray(TrayTaskLimit)
	if len(tasks) > 0 {
		items = append(items, &mygo.MenuItem{
			Label:   locales.TrayRecentTasks(),
			Submenu: t.taskMenuItems(tasks),
		})
	} else {
		items = append(items, &mygo.MenuItem{Label: locales.TrayRecentTasks(), Disabled: true})
	}

	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			Label: locales.TrayNewTask(),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				// 菜单回调在平台线程上；ShowMainWindow 内部会切到 UI 线程。
				t.showMainWindow()
				t.app.NewTask()
			},
		},
		&mygo.MenuItem{
			Label: locales.TrayOpenWindow(),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				t.showMainWindow()
			},
		},
		mygo.Separator(),
		&mygo.MenuItem{
			Label: locales.TrayQuit(),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				// 先置「退出中」：随后 App.Quit 关闭窗口会触发 OnClose，
				// 没有这个标记就会被「关闭主窗口时=最小化」的设置拦下，
				// 用户点了退出却只是隐藏窗口，再也退不出去。
				t.markQuitting()
				if onQuit != nil {
					onQuit()
				}
				mygo.App.Quit()
			},
		},
	)

	native.SetMenu(mygo.NewMenu(items))
}

// taskMenuItems 把任务快照翻译成菜单项。
//
// 运行中的任务加一个「· 运行中」副标题：托盘菜单没有 spinner，
// 文字是唯一能表达「这条还在跑」的方式。未读用 Badge 圆点。
func (t *Tray) taskMenuItems(tasks []internalui.TrayTaskItem) []*mygo.MenuItem {
	items := make([]*mygo.MenuItem, 0, len(tasks))
	for _, task := range tasks {
		task := task // 捕获循环变量（Go 1.22 前的老习惯，这里显式声明更安全）
		item := &mygo.MenuItem{
			Label: task.Title,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				t.showMainWindow()
				t.app.SelectSession(task.ID)
			},
		}
		if task.Running {
			item.Subtitle = locales.TrayRunning()
		} else if task.Unread {
			item.Badge = "●"
		}
		items = append(items, item)
	}
	return items
}

// Refresh 让宿主在会话状态变化后刷新菜单（不等下次打开托盘）。
//
// 托盘菜单通常在点击图标时才弹出，但 Linux 的某些面板会缓存菜单快照；
// 状态一变就重建最省心，代价是几次字符串拼接。
func (t *Tray) Refresh() {
	if t == nil {
		return
	}
	t.refreshMenu()
}

// showMainWindow 显示并聚焦主窗口（从托盘唤回）。
//
// 最小化后需要先 Restore 再 Show，否则某些窗口管理器只把任务栏图标点亮
// 而窗口仍停在最小化状态。
func (t *Tray) showMainWindow() {
	t.mu.Lock()
	win := t.window
	t.mu.Unlock()
	if win == nil {
		return
	}
	if win.IsMinimized() {
		win.Restore()
	}
	win.Show()
	win.Focus()
}

// MountTray 创建托盘并接好「关窗到后台」链路。
//
// 返回 nil 表示平台不支持托盘（缺 libayatana-appindicator3 等）——
// 此时关窗行为退化为「询问后退出」，功能不缺席只是没有常驻图标。
func MountTray(app *internalui.ChatApp) *Tray {
	tray, err := NewTray(app)
	if err != nil {
		// 降级不报错：这是可选能力，不能因为它让应用起不来。
		return nil
	}
	tray.SetOnQuit(func() { app.SaveDrafts() })
	return tray
}

// ResolveCloseChoice 执行用户在询问弹窗里的选择。
//
// 由 UI 层经 ChatApp.OnCloseChoiceResolved 回调进来（见 main.go 的装配）：
// 即刻模式渲染没有「弹窗完成」事件，用户点按钮时直接回调是唯一可靠时机。
//
// tray 可以为 nil（平台无托盘时询问后仍要能退出）：带 tray 的退出路径会置
// 「退出中」标记，避免 App.Quit 关窗时又被关闭行为设置拦下。
func ResolveCloseChoice(app *internalui.ChatApp, win *mygo.Window, tray *Tray, choice string) {
	switch choice {
	case "minimize":
		if win != nil {
			win.Hide()
		}
	case "quit":
		tray.markQuitting()
		app.SaveDrafts()
		mygo.App.Quit()
	}
}

// HandleWindowClose 把「用户点了关闭」翻译成 hide / ask / quit。
//
// 返回 true 表示宿主已处理（不要再走默认关闭）。
//
// ask 情况下窗口保持打开并弹询问；用户选完由 WatchCloseConfirm 执行。
func (t *Tray) HandleWindowClose(app *internalui.ChatApp) bool {
	// 退出流程关闭窗口时不再拦截：这是 App.Quit 的正常步骤，
	// 不是用户点关闭按钮。返回 false 让本次关闭照常执行。
	if t != nil && t.IsQuitting() {
		return false
	}
	hide, ask, quit := app.HandleCloseRequest()
	switch {
	case hide:
		if t != nil {
			t.mu.Lock()
			win := t.window
			t.mu.Unlock()
			if win != nil {
				win.Hide()
			}
		}
		return true
	case ask:
		// 窗口保持打开，等用户在弹窗里选。
		return true
	case quit:
		// 必须先在「退出中」打标再 Quit：App.Quit 会走 prepareQuit →
		// Window.close → 再次触发本函数。没有这个标记，IsQuitting 恒为 false，
		// 就会无限重入：每轮都重新 SaveDrafts（完整 SQLite 事务 + JSON 备份），
		// 实测 8 秒内跑了 12000+ 次、每秒读盘约 38MB，CPU 线性爬升，
		// 表现为「点关闭按钮整个软件卡死，只能强杀」。
		// 标记之后重入的那一次从函数开头直接返回 false，让窗口真正销毁。
		t.markQuitting()
		app.SaveDrafts()
		mygo.App.Quit()
		return true
	default:
		return false
	}
}

// markQuitting 置位「正在真正退出」。
//
// 只在托盘「退出 CoFellow」菜单里调用：那是用户明确要求结束进程，
// 与「点窗口关闭按钮」是两回事，必须绕过关闭行为设置。
func (t *Tray) markQuitting() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.quitting = true
}

// IsQuitting 报告是否处于真正退出流程中。
func (t *Tray) IsQuitting() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.quitting
}
