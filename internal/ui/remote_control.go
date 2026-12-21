package ui

// remote_control.go：手机远控的界面接线。
//
// 三处入口（对齐原版 ZCode 的信息架构）：
//
//  1. 侧栏底部状态图标：灰色=未开启、黄色=已开启（与设置齿轮并排）。
//     点击后打开下方第 3 点的面板，不是跳到设置页——扫一次码就能用，
//     跳设置会多两步。
//
//  2. 设置 → 基础设置 → 远程设备：完整的设备管理（开关、二维码、
//     配对链接、设备列表、轮换与吊销）。
//
//  3. 远程控制面板（浮层）：从图标点开时的轻量版，只做「扫码/复制/停止」。
//
// 为什么图标要状态色而不是纯灰：远控开着意味着**任何人都能通过网关
// 控制这台机器**（持有 capability 即可）。这是个安全状态，必须一眼可见。
// 灰色=安全，黄色=对外可达。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/code"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/remote"
	"liyp.cc/cofellow/internal/remotehost"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// remoteDeviceView 是设备列表的一行展示数据。
//
// 为什么不直接用 remote.Device：LastSeen 需要「3 分钟前」这类人读文案，
// 而 remote.Device 存的是 time.Time。把格式化收在刷新时做一次，
// 渲染路径就不用每帧比较时间。
type remoteDeviceView struct {
	DeviceID string
	// Name 是设备展示名（手机型号/设备名；Web 端为 UA 归纳）。
	Name string
	// Kind 是设备类型（mobile/web）。
	Kind string
	// UserAgent 是最近一次看到 UA（展示用）。
	UserAgent string
	// RemoteAddr 是最近一次来源地址（展示用）。
	RemoteAddr string
	LastSeen   string
	// Pending 表示这台设备还没被批准：界面要显示「允许」按钮。
	// 配对码可能泄露，「够得到」不等于「允许使用」。
	Pending bool
	// ApprovedFrom 是批准时的来源（仅展示）。
	ApprovedFrom string
}

// remoteStatusRefresh 是面板打开时的状态刷新间隔。
//
// 1 秒的理由：配对是一次性动作，用户点开面板 → 扫码 → 手机连上，
// 整个过程希望「连上」这件事在 UI 上立刻反映出来。
// 面板关闭时不完整刷新（见 TickRemoteControl：只同步手机在线位）。
const remoteStatusRefresh = time.Second

// remotePresenceRefresh 是侧栏图标「手机在线」位的刷新间隔。
//
// 侧栏图标始终可见，不能只在面板打开时才更新；2 秒既能让连上/断开
// 很快变色，又不必每帧读全局状态或重建二维码/设备列表。
const remotePresenceRefresh = 2 * time.Second

// remoteControlClose 关闭远程控制面板。
func (app *ChatApp) remoteControlClose() {
	app.mu.Lock()
	app.RemotePanelOpen = false
	app.mu.Unlock()
}

// remoteControlOpen 打开远程控制面板。
func (app *ChatApp) remoteControlOpen() {
	app.mu.Lock()
	app.RemotePanelOpen = true
	app.mu.Unlock()
	app.remoteRefreshNow()
}

// remoteRefreshNow 立即刷新一次远控状态（实现见 remote_control_refresh.go）。
func (app *ChatApp) remoteRefreshNow() {
	app.remoteRefreshAll()
}

// SetRemoteController 注入远控控制器（宿主入口调用一次）。
func (app *ChatApp) SetRemoteController(ctrl *remotehost.Controller) {
	app.mu.Lock()
	app.RemoteCtrl = ctrl
	app.mu.Unlock()
}

// remoteToggleEnabled 切换远控开关。
//
// 开关动作会真的起停服务（内嵌 web + 隧道），因此放到后台协程：
// 起服务涉及端口绑定与 TCP 连接，在 UI 线程里同步做会让界面卡住。
func (app *ChatApp) remoteToggleEnabled(enabled bool) {
	ctrl := app.RemoteCtrl
	if ctrl == nil {
		return
	}
	app.mu.Lock()
	app.RemoteBusy = true
	app.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		_, err := ctrl.SetEnabled(ctx, enabled)
		app.dispatchUI(func() {
			app.mu.Lock()
			app.RemoteBusy = false
			if err != nil {
				app.RemoteError = err.Error()
			} else {
				app.RemoteError = ""
				// 整份取 Status()：手写结构体会漏字段（LANAccess / LANURL
				// 这些后加的字段就是这样被静默丢掉的）。
				app.RemoteStatus = ctrl.Status()
			}
			app.mu.Unlock()
		})
		app.remoteRefreshNow()
	}()
}

// remoteToggleLAN 切换局域网访问开关。
//
// 与 remoteToggleEnabled 一样放后台：开或关都会重启监听（地址与鉴权链
// 在 Start 时确定），同步做会卡住 UI 线程。
func (app *ChatApp) remoteToggleLAN(enabled bool) {
	ctrl := app.RemoteCtrl
	if ctrl == nil {
		return
	}
	app.mu.Lock()
	app.RemoteBusy = true
	app.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		// 端口传 0 表示沿用已保存的设置（或默认 5735）。
		_, err := ctrl.SetLANAccess(ctx, enabled, 0)
		app.dispatchUI(func() {
			app.mu.Lock()
			app.RemoteBusy = false
			if err != nil {
				app.RemoteError = err.Error()
			} else {
				app.RemoteError = ""
				app.RemoteStatus = ctrl.Status()
			}
			app.mu.Unlock()
		})
		app.remoteRefreshNow()
	}()
}

// remoteApproveDevice 批准一台待准入的设备。
//
// 批准在内嵌 web 的鉴权层即时生效（下一次请求就不再 403），不需要重启隧道；
// 但仍放到后台协程并落盘，避免持锁做 IO 卡住 UI 线程。
func (app *ChatApp) remoteApproveDevice(deviceID string) {
	ctrl := app.RemoteCtrl
	if ctrl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := ctrl.ApproveDevice(ctx, deviceID, ""); err != nil {
			app.dispatchUI(func() {
				app.mu.Lock()
				app.RemoteError = err.Error()
				app.mu.Unlock()
			})
			return
		}
		// 批准后手机那边会从 403 变成可用，界面要立刻反映。
		app.remoteRefreshNow()
	}()
}

// remoteResetPairingCode 重置配对码（所有设备共用的那条）。
//
// 语义：旧链接全部失效，已登记的设备保持批准状态（拿到新链接重新配对即可）。
// 重置要重启隧道让网关换路由，所以走后台协程；成功后清掉二维码缓存重算。
func (app *ChatApp) remoteResetPairingCode() {
	ctrl := app.RemoteCtrl
	if ctrl == nil {
		return
	}
	app.mu.Lock()
	app.RemoteBusy = true
	app.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, _, err := ctrl.ResetPairingCode(ctx); err != nil {
			app.dispatchUI(func() {
				app.mu.Lock()
				app.RemoteBusy = false
				app.RemoteError = err.Error()
				app.mu.Unlock()
			})
			return
		}
		app.dispatchUI(func() {
			app.mu.Lock()
			app.RemoteBusy = false
			app.RemoteError = ""
			// 二维码内容变了：清掉缓存让它下一帧重算。
			app.RemotePairing = remotehost.Pairing{}
			app.mu.Unlock()
		})
		app.remoteRefreshNow()
	}()
}

// remoteRemoveDevice 吊销指定设备。
func (app *ChatApp) remoteRemoveDevice(deviceID string) {
	ctrl := app.RemoteCtrl
	if ctrl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := ctrl.RemoveDevice(ctx, deviceID); err != nil {
			app.dispatchUI(func() {
				app.mu.Lock()
				app.RemoteError = err.Error()
				app.mu.Unlock()
			})
			return
		}
		app.remoteRefreshNow()
	}()
}

// remoteResetGateway 把网关地址恢复为构建时注入的默认值。
//
// 与保存共用同一条后台路径（都要重启隧道）：ResetGateway 内部就是
// SetGateway(默认值)，所以这里的「忙碌 / 错误 / 二维码失效」处理与保存
// 完全一致，不再重复一份——两份实现迟早会在某个细节上分叉。
//
// 与保存的唯一差别是成功后还弹一条说明，告诉用户「重置到了什么」：
// 默认值可能为空（构建时没注入），此时界面会显示「未配置」，
// 不说一句用户会以为重置失败了。
func (app *ChatApp) remoteResetGateway() {
	app.remoteGatewayAction(func(ctx context.Context) (remote.State, error) {
		return app.RemoteCtrl.ResetGateway(ctx)
	}, locales.RemoteControlGatewayReset(), locales.RemoteControlGatewayResetEmpty())
}

// remoteGatewayAction 是所有「改网关地址」动作共用的后台执行体。
//
// 收在一处的原因：保存与重置在持久化、隧道重启、二维码失效、错误呈现上
// 必须完全一致；而它们只有「调用哪个方法」和「成功后说什么」不同。
func (app *ChatApp) remoteGatewayAction(
	call func(ctx context.Context) (remote.State, error),
	okTitle, okEmptyDetail string,
) {
	ctrl := app.RemoteCtrl
	if ctrl == nil {
		return
	}

	app.mu.Lock()
	if app.RemoteGatewayBusy {
		app.mu.Unlock()
		return
	}
	app.RemoteGatewayBusy = true
	app.RemoteGatewayError = ""
	// 在启动协程前读一次：构造后不再变化的只读字段，在协程里读它也安全，
	// 但在这里读更明确地表达「它的值来自 UI 线程」。
	async := app.asyncDispatcher
	app.mu.Unlock()
	app.remoteRefreshNow()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		st, err := call(ctx)
		app.dispatchUI(func() {
			app.mu.Lock()
			app.RemoteGatewayBusy = false
			if err != nil {
				app.RemoteGatewayError = err.Error()
			} else {
				// 写回规范化后的值：用户填 `gw.example`，输入框应显示
				// `wss://gw.example/agent`，否则看起来像「没保存成功」。
				app.RemoteGatewayDraft = st.Gateway
				app.remoteGatewayDraftFor = st.Gateway
				app.RemoteGatewayError = ""
				app.RemotePairing = remotehost.Pairing{}
			}
			app.mu.Unlock()
		})
		// toast 按约定只能在 UI 线程调用（它写的是渲染线程会读的队列）。
		// 没有真实派发器时 dispatchUI 会内联执行在**这个后台协程**里，
		// 与渲染帧竞争（-race 实测会报 data race）——所以此时只保留页面上的
		// 状态与错误行，不弹 toast。有派发器时闭包真的被投递到 UI 线程，安全。
		if async {
			if err != nil {
				app.dispatchUI(func() {
					app.toast(feedback.ToastError, locales.RemoteControlGatewayInvalid(), err.Error())
				})
			} else {
				app.dispatchUI(func() {
					app.toast(feedback.ToastSuccess, okTitle,
						remoteOrDefault(st.Gateway, okEmptyDetail))
				})
			}
		}
		app.remoteRefreshNow()
	}()
}

// remoteSaveGateway 把设置页里的网关地址写盘并重启隧道。
//
// 与开关/轮换/准许一样在后台跑：保存动作的实质是**重启隧道**（要拨一次
// TCP + WS 握手），在 UI 线程里同步做会卡住界面几秒。
//
// 成功后无条件清空二维码缓存：配对链接里嵌着网关主机名，地址一换旧码
// 就指向错误的地方，而它是长期挂在设置页上的——不清就会有人扫到旧码。
func (app *ChatApp) remoteSaveGateway(raw string) {
	app.remoteGatewayAction(func(ctx context.Context) (remote.State, error) {
		return app.RemoteCtrl.SetGateway(ctx, raw)
	}, locales.RemoteControlGatewayUpdated(), locales.RemoteControlGatewayCleared())
}

// gatewayDraftResync 是「下一帧用磁盘值强制重灌草稿」的哨兵值。
//
// 为什么不能拿空串当哨兵：清空输入框是**合法编辑**（语义是不连网关），
// 所以「草稿 == 空串」不能等同于「没有未保存的编辑」。
const gatewayDraftResync = "\x00resync"

// syncRemoteGatewayDraft 让输入框跟随磁盘上的地址，但不打断用户正在输入的内容。
//
// 判定依据是 remoteGatewayDraftFor：它记录「输入框内容对应哪个已保存地址」。
// 只有两者一致（用户没动过）时才用最新值刷新输入框——否则用户在输入框里
// 打到一半时，1 秒一次的远控刷新会把草稿冲掉。
//
// 哨兵值用于「刚打开设置页」：此时要把草稿拉回磁盘值，丢弃上次未保存的编辑。
// 不这样做的话，「清空输入框 → 不保存 → 离开 → 再进来」会看到一个空输入框，
// 而磁盘上仍有地址；用户接着点保存就会误清网关配置。
func (app *ChatApp) syncRemoteGatewayDraft(saved string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.remoteGatewayDraftFor == gatewayDraftResync ||
		app.RemoteGatewayDraft == app.remoteGatewayDraftFor {
		app.RemoteGatewayDraft = saved
	}
	app.remoteGatewayDraftFor = saved
}

// renderSidebarRemoteIcon 渲染侧栏底部的手机图标。
//
// 状态色语义（三态，一眼能看出「有没有手机在用」）：
//
//	灰 = 未开启（安全，外部不可达）
//	黄 = 已开启但当前没有手机连着（对外可达，但没人用）
//	绿 = 已开启且有手机在线（正在被使用）
//
// 用 Active 让面板打开时保持 hover 填充，与设置齿轮的交互一致。
func (app *ChatApp) renderSidebarRemoteIcon(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	enabled := app.RemoteStatus.Enabled
	phoneOnline := app.RemoteStatus.PhoneOnline
	busy := app.RemoteBusy
	panelOpen := app.RemotePanelOpen
	hasCtrl := app.RemoteCtrl != nil
	app.mu.Unlock()

	if !hasCtrl {
		return
	}

	icon := action.ActionIcon(c, lucide.Smartphone(), action.ActionIconProps{
		Size:   theme.Small,
		Title:  remoteIconTitle(enabled, busy, phoneOnline),
		Active: panelOpen,
	})
	switch {
	case busy:
		// 启动中：不给状态色，避免和「已连接」的绿混淆。
		icon.TextColor(tk.TextTertiary)
	case !enabled:
		// 灰 = 未开启，外部不可达。
		icon.TextColor(tk.TextTertiary)
	case phoneOnline:
		// 绿 = 有手机真的在用。这是唯一一个「可以放心」的状态。
		icon.TextColor(remoteOnlineColor(tk))
	default:
		// 黄 = 开着但没人用。语义是「对外可达」——是个需要注意的安全状态，
		// 而不是「一切正常」，所以用警示色而不是绿色。
		icon.TextColor(remoteEnabledColor(tk))
	}
	if icon.Clicked() && !busy {
		if panelOpen {
			app.remoteControlClose()
		} else {
			app.remoteControlOpen()
		}
	}
}

// remoteIconTitle 生成图标 tooltip。
func remoteIconTitle(enabled, busy, phoneOnline bool) string {
	switch {
	case busy:
		return locales.RemoteControlIconStarting()
	case !enabled:
		return locales.RemoteControlIconOff()
	case phoneOnline:
		return locales.RemoteControlIconConnected()
	default:
		return locales.RemoteControlIconWaiting()
	}
}

// remoteOnlineColor 返回「手机已连接」的颜色。
//
// 优先用主题的成功色；主题没有时回落到固定的绿色。
// 与 remoteEnabledColor 的黄色形成明确对比：绿=有人用，黄=空转。
func remoteOnlineColor(tk *theme.Tokens) ui.Color {
	if tk.Success != (ui.Color{}) {
		return tk.Success
	}
	return ui.RGB(34, 197, 94)
}

// remoteEnabledColor 返回「已开启」的强调色。
func remoteEnabledColor(tk *theme.Tokens) ui.Color {
	// 优先用主题的警示色；主题没有时回落到固定的琥珀色，
	// 保证在任意主题下都明显区别于灰态。
	if tk.Warning != (ui.Color{}) {
		return tk.Warning
	}
	return ui.RGB(245, 158, 11)
}

// renderRemotePanel 渲染远程控制浮层面板。
//
// 布局对齐原版 ZCode：左侧扫码区（状态 + 二维码 + 复制链接），
// 右侧暂时只放「设备管理」入口——Bot Channel 不在本期范围（见实施计划 §5.7）。
func (app *ChatApp) renderRemotePanel(c *ui.Context) {
	tk := themeutil.Of(c)
	app.mu.Lock()
	open := app.RemotePanelOpen
	st := app.RemoteStatus
	pair := app.RemotePairing
	errMsg := app.RemoteError
	busy := app.RemoteBusy
	app.mu.Unlock()

	if !open {
		return
	}

	// 复用 appModal：点遮罩 / Esc 关闭的语义与其它弹窗一致，
	// 不用自己画遮罩（那会绕开 DialogBase 的焦点与 Esc 处理）。
	//
	// 指针指向一个局部变量是必需的（DialogBase 要 *bool），但**必须每帧
	// 从 app.RemotePanelOpen 重新取初值**，并在 DialogBase 把它改成 false
	// 后立刻写回——否则关闭要等下一帧才生效，表现为「点了 × 面板还在」。
	openFlag := app.RemotePanelOpen
	appModal(c, &openFlag, 760, func() {
		if !openFlag {
			app.remoteControlClose()
			return
		}
		ui.Column(c).FillWidth().Gap(16).Children(func() {
			app.renderRemotePanelHeader(c, tk)
			ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Start).Children(func() {
				app.renderRemotePanelScanColumn(c, tk, st, pair, errMsg, busy)
				app.renderRemotePanelSideColumn(c, tk, st)
			})
		})
	})
	// DialogBase 可能在本帧内把 openFlag 置 false（点遮罩 / Esc）。
	// 在 build 回调返回后同步回 ChatApp，使下一帧的初值就是关闭态。
	if !openFlag {
		app.remoteControlClose()
	}
}

// renderRemotePanelHeader 面板标题栏。
func (app *ChatApp) renderRemotePanelHeader(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
		display.Icon(c, lucide.Smartphone(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
		ui.Column(c).Gap(2).Children(func() {
			display.Text(c, locales.RemoteControlTitle(), display.TextProps{FontSize: FontTitle, Strong: true})
			display.Text(c, locales.RemoteControlPanelIntro(),
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
		})
		ui.Spacer(c)
	})
}

// renderRemotePanelScanColumn 左侧扫码区。
func (app *ChatApp) renderRemotePanelScanColumn(c *ui.Context, tk *theme.Tokens, st remotehost.Status, pair remotehost.Pairing, errMsg string, busy bool) {
	ui.Column(c).Grow(1).Basis(0).Gap(10).Children(func() {
		// 卡片标题 + 状态徽标 + 开始/停止按钮
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.QrCode(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
			display.Text(c, locales.RemoteControlScanTitle(), display.TextProps{FontSize: FontBody, Strong: true})
		})

		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, remoteStateLabel(st), display.TextProps{FontSize: FontBody, Strong: true})
			display.Tag(c, remoteStateBadge(st), display.TagProps{
				Size:  theme.Small,
				Color: remoteStateBadgeColor(st),
			})
			ui.Spacer(c)
			if st.Enabled {
				if action.Button(c, locales.RemoteControlStop(), action.ButtonProps{Size: theme.Small}).
					Disabled(busy).Clicked() {
					app.remoteToggleEnabled(false)
				}
			} else {
				if action.Button(c, locales.RemoteControlStart(), action.ButtonProps{
					Size: theme.Small, Variant: action.Primary,
				}).Disabled(busy).Clicked() {
					app.remoteToggleEnabled(true)
				}
			}
		})

		if errMsg != "" {
			display.Text(c, errMsg, display.TextProps{
				Type: display.TextDanger, FontSize: FontSmall,
			})
		}

		// 二维码区：Lobe 的 code.QRCode 自带白底卡片与 16 DIP 内边距，
		// 深色主题下也能保持足够对比度。
		switch {
		case !st.Enabled:
			qrBox := ui.Box(c).FillWidth().Padding(16).Radius(10).
				Background(ui.RGB(255, 255, 255)).AlignItems(ui.Center).Justify(ui.Center)
			qrBox.Children(func() {
				display.Text(c, locales.RemoteControlQRDisabled(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
		case pair.URL == "":
			display.Text(c, locales.RemoteControlQRUnavailableCopy(), display.TextProps{
				Type: display.TextDanger, FontSize: FontSmall,
			})
		default:
			ui.Row(c).Justify(ui.Center).Children(func() {
				code.QRCode(c, pair.URL, code.QRCodeProps{Size: remotehost.QRSize})
			})
		}

		// 链接行：复制按钮（不展示完整 URL，太长的串在窄面板里会挤爆布局）
		if st.Enabled && pair.URL != "" {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				display.Text(c, locales.RemoteControlCantScan(),
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
				ui.Spacer(c)
				if action.Button(c, locales.RemoteControlCopyLink(), action.ButtonProps{Size: theme.Small}).Clicked() {
					c.WriteClipboard(pair.URL)
				}
			})
		}
	})
}

// renderRemotePanelSideColumn 右侧设备管理区。
//
// 本期只放设备信息与「去设置」入口：Bot Channel（微信/飞书/TG）
// 属于后续期次（实施计划 §5.7），这里不画空壳卡片。
func (app *ChatApp) renderRemotePanelSideColumn(c *ui.Context, tk *theme.Tokens, st remotehost.Status) {
	ui.Column(c).Width(300).Gap(10).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.Settings2(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
			display.Text(c, locales.RemoteControlDeviceManagement(), display.TextProps{FontSize: FontBody, Strong: true})
		})

		settingsCardGroup(c, tk, "", "", func() {
			settingsCardInfoRow(c, tk, locales.RemoteControlGateway(), remoteOrDefault(st.GatewayURL, locales.RemoteControlNotConfigured()), func() {
				c.WriteClipboard(st.GatewayURL)
			})
			settingsCardDivider(c, tk)
			settingsCardInfoRow(c, tk, locales.RemoteControlPairedDevices(), locales.RemoteControlDeviceCount(st.DeviceCount), nil)
			if st.LocalURL != "" {
				settingsCardDivider(c, tk)
				settingsCardInfoRow(c, tk, locales.RemoteControlLocalService(), st.LocalURL, func() {
					c.WriteClipboard(st.LocalURL)
				})
			}
		})

		if action.Button(c, locales.RemoteControlOpenSettings(), action.ButtonProps{
			Size: theme.Middle,
		}).FillWidth().Clicked() {
			app.remoteControlClose()
			app.OpenSettings(SettingsSectionRemote)
		}
	})
}

// renderSettingsRemote 设置 → 基础设置 → 远程设备。
func (app *ChatApp) renderSettingsRemote(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	st := app.RemoteStatus
	pair := app.RemotePairing
	errMsg := app.RemoteError
	busy := app.RemoteBusy
	devices := app.RemoteDevices
	app.mu.Unlock()

	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, locales.RemoteControlSectionTitle(),
			locales.RemoteControlSectionIntro())

		settingsCardGroup(c, tk, locales.RemoteControlTitle(),
			locales.RemoteControlGroupDescription(), func() {
				settingsCardRow(c, locales.RemoteControlAllowPhone(),
					locales.RemoteControlAllowPhoneDescription(), func() {
						app.renderRemoteToggle(c, tk, st.Enabled, busy)
					})
				settingsCardDivider(c, tk)
				app.renderRemoteGatewayRow(c, tk, st)
				settingsCardDivider(c, tk)
				settingsCardRow(c, locales.RemoteControlConnectionStatus(), remoteStatusDetail(st), func() {
					display.Tag(c, remoteStateBadge(st), display.TagProps{
						Size: theme.Small, Color: remoteStateBadgeColor(st),
					})
				})
				if errMsg != "" {
					settingsCardDivider(c, tk)
					settingsCardRow(c, locales.RemoteControlError(), errMsg, func() {
						display.Tag(c, locales.RemoteControlFailed(), display.TagProps{Size: theme.Small, Color: display.TagRed})
					})
				}
			})

		settingsCardGroup(c, tk, locales.RemoteControlLANGroup(),
			locales.RemoteControlLANGroupDescription(), func() {
				settingsCardRow(c, locales.RemoteControlAllowLAN(),
					locales.RemoteControlAllowLANDescription(), func() {
						app.renderRemoteToggleWith(c, tk, st.LANAccess, busy, func() {
							app.remoteToggleLAN(!st.LANAccess)
						})
					})
				if st.LANAccess {
					settingsCardDivider(c, tk)
					if st.LANURL == "" || len(st.LANAddrs) == 0 {
						settingsCardRow(c, locales.RemoteControlAccessAddress(), locales.RemoteControlNoLANAddress(), func() {
							display.Tag(c, locales.RemoteControlUnavailable(), display.TagProps{Size: theme.Small, Color: display.TagOrange})
						})
					} else {
						settingsCardInfoRow(c, tk, locales.RemoteControlAccessAddress(), st.LANURL, func() {
							c.WriteClipboard(st.LANURL)
						})
						// 多网卡时一并列出：自动挑一个猜错的话，
						// 用户会以为功能坏了而不知道换一个试。
						if len(st.LANAddrs) > 1 {
							port := st.LANPort
							if port <= 0 {
								port = remotehost.DefaultLANPort
							}
							for _, addr := range st.LANAddrs {
								origin := fmt.Sprintf("http://%s:%d/", addr, port)
								settingsCardInfoRow(c, tk, locales.RemoteControlCandidateAddress(), origin, func() {
									c.WriteClipboard(origin)
								})
							}
						}
					}
				}
			})

		if st.Enabled {
			settingsCardGroup(c, tk, locales.RemoteControlScanTitle(),
				locales.RemoteControlScanDescription(), func() {
					ui.Row(c).FillWidth().Justify(ui.Center).Padding(8, 0).Children(func() {
						if pair.URL == "" {
							display.Text(c, locales.RemoteControlQRUnavailable(), display.TextProps{
								Type: display.TextDanger, FontSize: FontSmall,
							})
							return
						}
						code.QRCode(c, pair.URL, code.QRCodeProps{Size: remotehost.QRSize})
					})
					if pair.URL != "" {
						settingsCardDivider(c, tk)
						settingsCardInfoRow(c, tk, locales.RemoteControlPairingLink(), pair.URL, func() {
							c.WriteClipboard(pair.URL)
						})
					}
					settingsCardDivider(c, tk)
					settingsCardRow(c, locales.RemoteControlResetPairing(),
						locales.RemoteControlResetPairingDescription(), func() {
							if action.Button(c, locales.RemoteControlReset(), action.ButtonProps{
								Size: theme.Small, Variant: action.Text,
							}).Disabled(busy).Clicked() {
								app.remoteResetPairingCode()
							}
						})
				})
		}

		if len(devices) > 0 {
			settingsCardGroup(c, tk, locales.RemoteControlConnectedDevices(),
				locales.RemoteControlConnectedDevicesDescription(), func() {
					for i, d := range devices {
						if i > 0 {
							settingsCardDivider(c, tk)
						}
						app.renderRemoteDeviceRow(c, tk, d)
					}
				})
		} else if st.Enabled {
			settingsCardGroup(c, tk, locales.RemoteControlConnectedDevices(),
				locales.RemoteControlNoDevices(), func() {
					settingsCardRow(c, locales.RemoteControlWaitingDevice(), locales.RemoteControlWaitingDeviceDescription(), func() {})
				})
		}
	})
}

// renderRemoteGatewayRow 渲染「网关地址」可编辑行：输入框 + 保存按钮。
//
// 为什么这一行必须可编辑（此前只能靠编译期 ldflags 或手改 remote.json）：
//
//   - 网关地址是**部署事实**，但同一个二进制可能被用在多个部署上
//     （自建域名、反代子路径、局域网直连），把地址钉死在产物里
//     等于每次换地址都要重新打包。原版 ZCode 的手机远控也是运行时填。
//   - 更要紧的是排错：地址填错时界面只会显示「网关离线」，
//     而用户没有任何入口去核对/修正它——只能去翻 remote.json。
//
// 语义边界：
//   - 保存即生效（重启隧道），不是「等保存并设置」的表单字段；
//   - 允许留空，语义是「只起本机服务、不连网关」（本机浏览器调试用）；
//   - 格式由 remotehost.NormalizeGatewayURL 兜底：`gw.example`、
//     `https://gw.example` 都会被补成隧道能拨的 wss 形式；
//   - 改过之后可以一键恢复构建时的默认值（见「恢复默认」按钮）。
func (app *ChatApp) renderRemoteGatewayRow(c *ui.Context, tk *theme.Tokens, st remotehost.Status) {
	// 输入框内容跟随磁盘值，但不覆盖正在编辑的草稿（见 syncRemoteGatewayDraft）。
	app.syncRemoteGatewayDraft(st.GatewayURL)

	app.mu.Lock()
	draft := &app.RemoteGatewayDraft
	busy := app.RemoteGatewayBusy
	errMsg := app.RemoteGatewayError
	app.mu.Unlock()

	// 「恢复默认」只在**确实偏离默认值**时出现。
	//
	// 两个细节：
	//   - 用已保存地址（st.GatewayURL）比较，而不是正在编辑的草稿：重置的语义
	//     是「把配置改回默认」，当前配置本来就在默认值上时这个按钮没有意义，
	//     而拿草稿比较会在用户只是打字改了一半时冒出来，点了反而丢弃输入；
	//   - 默认值为空（构建时没注入）时不提供重置——没有「默认」可回。
	defaultURL := remotehost.NormalizedDefaultGatewayURL()
	showReset := defaultURL != "" && st.GatewayURL != defaultURL

	settingsCardRow(c, locales.RemoteControlGatewayAddress(),
		locales.RemoteControlGatewayAddressDescription(), func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				update := field.Input(c, draft, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize,
					Placeholder: "wss://gw.example.com/agent",
					Invalid:     errMsg != "",
				}).Width(240)
				// 回车等同点保存：这一行只有一个动作，回车不该另有含义。
				if update.Submitted() {
					app.remoteSaveGateway(*draft)
				}

				if showReset {
					// 用 Text 变体：它与「保存」是主次关系，不该抢主按钮的视觉。
					reset := action.Button(c, locales.RemoteControlRestoreDefault(), action.ButtonProps{
						Variant: action.Text, Size: theme.Middle,
					})
					if busy {
						reset.Disabled(true)
					}
					if reset.Clicked() {
						app.remoteResetGateway()
					}
				}

				save := action.Button(c, locales.RemoteControlSave(), action.ButtonProps{
					Variant: action.Primary, Size: theme.Middle,
				})
				if busy {
					save.Disabled(true)
				}
				if save.Clicked() {
					app.remoteSaveGateway(*draft)
				}
			})
		})

	if errMsg != "" {
		settingsCardDivider(c, tk)
		settingsCardRow(c, locales.RemoteControlAddressInvalid(), errMsg, func() {
			display.Tag(c, locales.RemoteControlNotSaved(), display.TagProps{Size: theme.Small, Color: display.TagRed})
		})
	}
}

// renderRemoteToggle 渲染远控总开关。
//
// 用 settingsToggle（即 choice.Switch）而不是文字按钮：
// 设置页里所有布尔偏好都是 Switch，这里用按钮会让「这个开关」看起来
// 像一次性动作（像「立即开启」），而它其实是一个持久状态。
// renderRemoteToggleWith 渲染一个开关并指定点击动作。
//
// 抽出 onToggle 是为了让「允许手机连接」（网关）与「允许局域网访问」共用
// 同一套 busy/禁用外观——两个开关的视觉必须一致，写两份迟早漂移。
func (app *ChatApp) renderRemoteToggleWith(
	c *ui.Context, tk *theme.Tokens, enabled, busy bool, onToggle func(),
) {
	if busy {
		display.Text(c, locales.RemoteControlProcessing(), display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall,
		})
		return
	}
	settingsToggle(c, tk, enabled, "", onToggle)
}

func (app *ChatApp) renderRemoteToggle(c *ui.Context, tk *theme.Tokens, enabled, busy bool) {
	if busy {
		// 起停服务需要几秒，期间把开关画成禁用态并给一句说明，
		// 而不是让用户点了没反应。
		display.Text(c, locales.RemoteControlProcessing(), display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall,
		})
		return
	}
	settingsToggle(c, tk, enabled, "", func() {
		app.remoteToggleEnabled(!enabled)
	})
}

// renderRemoteDeviceRow 渲染单台设备行（名称 / 类型 / 最后活跃 / 允许 / 吊销）。
func (app *ChatApp) renderRemoteDeviceRow(c *ui.Context, tk *theme.Tokens, d remoteDeviceView) {
	// 标题优先用设备名（手机型号/浏览器归纳），退化到「类型 · 短 ID」。
	title := d.Name
	if title == "" {
		title = remotehost.DeviceKindText(d.Kind) + " · " + shortDeviceID(d.DeviceID)
	}
	// 副标题：待批准时给醒目的指引；否则给「类型 · 最后活跃 · 来源」。
	subtitle := ""
	if d.Pending {
		subtitle = locales.RemoteControlPendingDevice()
	} else {
		parts := []string{remotehost.DeviceKindText(d.Kind)}
		if d.LastSeen != "" {
			parts = append(parts, d.LastSeen)
		}
		if d.RemoteAddr != "" {
			parts = append(parts, d.RemoteAddr)
		}
		subtitle = strings.Join(parts, " · ")
	}
	settingsCardRow(c, title, subtitle, func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			if d.Pending {
				// 「允许」用 Primary 变体：与右端常规的 Text 按钮拉开层级，
				// 这是这一行里唯一需要用户决策的动作。
				if action.Button(c, locales.RemoteControlAllow(), action.ButtonProps{
					Size: theme.Small, Variant: action.Primary,
				}).Clicked() {
					app.remoteApproveDevice(d.DeviceID)
				}
			}
			// 「吊销」用 Text 变体：它嵌在行内，带边框的按钮会让紧凑的
			// 设备行变得很吵；危险动作靠文案本身表达语义。
			if action.Button(c, locales.RemoteControlRevoke(), action.ButtonProps{
				Size: theme.Small, Variant: action.Text,
			}).Clicked() {
				app.remoteRemoveDevice(d.DeviceID)
			}
		})
	})
}

// shortDeviceID 截短设备 ID 用于展示（ID 由客户端上报，可能较长）。
func shortDeviceID(id string) string {
	if len(id) <= 10 {
		return id
	}
	return id[:10] + "…"
}

// remoteStateLabel 返回状态主文案。
func remoteStateLabel(st remotehost.Status) string {
	switch {
	case !st.Enabled:
		return locales.RemoteControlStateOff()
	case !st.Running:
		return locales.RemoteControlStateStarting()
	case !st.AgentConnected:
		return locales.RemoteControlStateWaitingGateway()
	default:
		return locales.RemoteControlStateWaitingPhone()
	}
}

// remoteStateBadge 返回状态徽标文案。
func remoteStateBadge(st remotehost.Status) string {
	switch {
	case !st.Enabled:
		return locales.RemoteControlBadgeStopped()
	case !st.Running:
		return locales.RemoteControlBadgeStarting()
	case !st.AgentConnected:
		return locales.RemoteControlBadgeGatewayOffline()
	default:
		return locales.RemoteControlBadgeReady()
	}
}

// remoteStateBadgeColor 返回徽标配色。
func remoteStateBadgeColor(st remotehost.Status) display.TagColor {
	switch {
	case !st.Enabled:
		return display.TagGray
	case !st.Running || !st.AgentConnected:
		return display.TagRed
	default:
		return display.TagGreen
	}
}

// remoteStatusDetail 返回设置页里的状态详情句。
func remoteStatusDetail(st remotehost.Status) string {
	switch {
	case !st.Enabled:
		return locales.RemoteControlDetailOff()
	case !st.Running:
		return locales.RemoteControlDetailStarting()
	case !st.AgentConnected:
		return locales.RemoteControlDetailGatewayOffline()
	default:
		return locales.RemoteControlDetailReady()
	}
}

// remoteOrDefault 返回 v，空值时返回 def。
func remoteOrDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
