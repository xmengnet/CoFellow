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
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/code"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/remotehost"
)

// remoteDeviceView 是设备列表的一行展示数据。
//
// 为什么不直接用 remote.Device：LastSeen 需要「3 分钟前」这类人读文案，
// 而 remote.Device 存的是 time.Time。把格式化收在刷新时做一次，
// 渲染路径就不用每帧比较时间。
type remoteDeviceView struct {
	DeviceID   string
	Label      string
	LastSeen   string
	Generation uint64
	// Pending 表示这台设备还没被批准：界面要显示「允许」按钮。
	// capability 可能泄露，「知道串」不等于「允许使用」。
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

		st, err := ctrl.SetEnabled(ctx, enabled)
		app.dispatchUI(func() {
			app.mu.Lock()
			app.RemoteBusy = false
			if err != nil {
				app.RemoteError = err.Error()
			} else {
				app.RemoteError = ""
				app.RemoteStatus = remotehost.Status{
					Enabled:     st.Enabled,
					DeviceCount: len(st.Devices),
					GatewayURL:  st.Gateway,
				}
			}
			app.mu.Unlock()
		})
		app.remoteRefreshNow()
	}()
}

// remoteApproveDevice 批准一台待准入的设备。
//
// 与其它远控动作一样在后台跑：批准要重启隧道（让网关的 register 帧
// 带上新的准入状态），那是一个网络往返，不能卡住 UI 线程。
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

// remoteAddDevice 新增一台设备（用于新手机）。
//
// 新设备从「未批准」开始，所以这是一条可验证的准入流程：
// 扫码 → 手机看到「等待你允许」→ 桌面上点「允许」→ 隧道重连后手机才可用。
// 二维码会自动切到这台新设备（见 remotehost.pairingTarget）。
func (app *ChatApp) remoteAddDevice() {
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
		if _, _, err := ctrl.AddDevice(ctx, ""); err != nil {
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
			// 二维码内容变了：清掉缓存让它下一帧重算。
			app.RemotePairing = remotehost.Pairing{}
			app.mu.Unlock()
		})
		app.remoteRefreshNow()
	}()
}

// remoteRotateDevice 轮换指定设备的凭据。
func (app *ChatApp) remoteRotateDevice(deviceID string) {
	ctrl := app.RemoteCtrl
	if ctrl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := ctrl.RotateDevice(ctx, deviceID); err != nil {
			app.dispatchUI(func() {
				app.mu.Lock()
				app.RemoteError = err.Error()
				app.mu.Unlock()
			})
			return
		}
		// 轮换后二维码必须失效重算：旧码里的 capability 已经作废。
		app.mu.Lock()
		app.RemotePairing = remotehost.Pairing{}
		app.mu.Unlock()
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
		app.mu.Lock()
		app.RemotePairing = remotehost.Pairing{}
		app.mu.Unlock()
		app.remoteRefreshNow()
	}()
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
		return "移动端远程控制（正在启动…）"
	case !enabled:
		return "移动端远程控制（未开启，点击开启）"
	case phoneOnline:
		return "移动端远程控制（手机已连接，点击查看）"
	default:
		return "移动端远程控制（已开启，等待手机连接）"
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
	tk := theme.TokensOf(c)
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
			display.Text(c, "移动端远程控制", display.TextProps{FontSize: FontTitle, Strong: true})
			display.Text(c, "扫码或在手机上打开链接，即可远程控制当前工作区。",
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
			display.Text(c, "手机扫码连接", display.TextProps{FontSize: FontBody, Strong: true})
		})

		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, remoteStateLabel(st), display.TextProps{FontSize: FontBody, Strong: true})
			display.Tag(c, remoteStateBadge(st), display.TagProps{
				Size:  theme.Small,
				Color: remoteStateBadgeColor(st),
			})
			ui.Spacer(c)
			if st.Enabled {
				if action.Button(c, "停止", action.ButtonProps{Size: theme.Small}).
					Disabled(busy).Clicked() {
					app.remoteToggleEnabled(false)
				}
			} else {
				if action.Button(c, "开启", action.ButtonProps{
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
				display.Text(c, "开启后显示二维码", display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
		case pair.URL == "":
			display.Text(c, "二维码不可用，请复制链接手动输入", display.TextProps{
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
				display.Text(c, "无法扫码？可以在手机上打开链接。",
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
				ui.Spacer(c)
				if action.Button(c, "复制链接", action.ButtonProps{Size: theme.Small}).Clicked() {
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
			display.Text(c, "设备管理", display.TextProps{FontSize: FontBody, Strong: true})
		})

		settingsCardGroup(c, tk, "", "", func() {
			settingsCardInfoRow(c, tk, "网关", remoteOrDefault(st.GatewayURL, "未配置"), func() {
				c.WriteClipboard(st.GatewayURL)
			})
			settingsCardDivider(c, tk)
			settingsCardInfoRow(c, tk, "已配对设备", fmt.Sprintf("%d 台", st.DeviceCount), nil)
			if st.LocalURL != "" {
				settingsCardDivider(c, tk)
				settingsCardInfoRow(c, tk, "本地服务", st.LocalURL, func() {
					c.WriteClipboard(st.LocalURL)
				})
			}
		})

		if action.Button(c, "打开远程设备设置", action.ButtonProps{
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
		settingsPageIntro(c, "远程设备",
			"用手机控制这台电脑上的 CoFellow。手机经网关接入，网关只转发、不解密业务之外的内容。")

		settingsCardGroup(c, tk, "移动端远程控制",
			"开启后本机会在回环上起一个本地服务，并主动连上网关；关掉桌面或关掉开关，手机即断开。", func() {
				settingsCardRow(c, "允许手机连接",
					"持有配对链接的人即可控制这台机器——等同本机完全控制权。只在需要时开启。", func() {
						app.renderRemoteToggle(c, tk, st.Enabled, busy)
					})
				settingsCardDivider(c, tk)
				settingsCardInfoRow(c, tk, "网关", remoteOrDefault(st.GatewayURL, "未配置"), func() {
					c.WriteClipboard(st.GatewayURL)
				})
				settingsCardDivider(c, tk)
				settingsCardRow(c, "连接状态", remoteStatusDetail(st), func() {
					display.Tag(c, remoteStateBadge(st), display.TagProps{
						Size: theme.Small, Color: remoteStateBadgeColor(st),
					})
				})
				if errMsg != "" {
					settingsCardDivider(c, tk)
					settingsCardRow(c, "错误", errMsg, func() {
						display.Tag(c, "失败", display.TagProps{Size: theme.Small, Color: display.TagRed})
					})
				}
			})

		if st.Enabled {
			settingsCardGroup(c, tk, "手机扫码连接",
				"用手机相机扫码，或把链接复制到手机浏览器打开。", func() {
					ui.Row(c).FillWidth().Justify(ui.Center).Padding(8, 0).Children(func() {
						if pair.URL == "" {
							display.Text(c, "二维码不可用", display.TextProps{
								Type: display.TextDanger, FontSize: FontSmall,
							})
							return
						}
						code.QRCode(c, pair.URL, code.QRCodeProps{Size: remotehost.QRSize})
					})
					if pair.URL != "" {
						settingsCardDivider(c, tk)
						settingsCardInfoRow(c, tk, "配对链接", pair.URL, func() {
							c.WriteClipboard(pair.URL)
						})
					}
				})
		}

		if len(devices) > 0 {
			settingsCardGroup(c, tk, "已配对设备",
				"吊销后该设备的凭据立刻失效；轮换会重新发一条新链接，旧链接作废。", func() {
					for i, d := range devices {
						if i > 0 {
							settingsCardDivider(c, tk)
						}
						app.renderRemoteDeviceRow(c, tk, d)
					}
					// 添加设备是唯一能让「准入」流程跑起来的入口：
					// 新设备从未批准开始，手机扫码后会先停在「等待你允许」。
					settingsCardDivider(c, tk)
					settingsCardRow(c, "添加一台设备",
						"给另一台手机用。新设备需要你在这里点「允许」之后才能控制这台电脑。", func() {
							if action.Button(c, "添加", action.ButtonProps{
								Size: theme.Small, Variant: action.Text,
							}).Disabled(busy).Clicked() {
								app.remoteAddDevice()
							}
						})
				})
		}
	})
}

// renderRemoteToggle 渲染远控总开关。
//
// 用 settingsToggle（即 choice.Switch）而不是文字按钮：
// 设置页里所有布尔偏好都是 Switch，这里用按钮会让「这个开关」看起来
// 像一次性动作（像「立即开启」），而它其实是一个持久状态。
func (app *ChatApp) renderRemoteToggle(c *ui.Context, tk *theme.Tokens, enabled, busy bool) {
	if busy {
		// 起停服务需要几秒，期间把开关画成禁用态并给一句说明，
		// 而不是让用户点了没反应。
		display.Text(c, "处理中…", display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall,
		})
		return
	}
	settingsToggle(c, tk, enabled, "", func() {
		app.remoteToggleEnabled(!enabled)
	})
}

// renderRemoteDeviceRow 渲染单台设备行（名称 / 最后活跃 / 轮换 / 吊销）。
func (app *ChatApp) renderRemoteDeviceRow(c *ui.Context, tk *theme.Tokens, d remoteDeviceView) {
	// 待批准的设备排在最前，用醒目文案说明「它在等你点头」：
	// 用户看到一条设备却连不上时，最需要的正是这句话。
	title := remoteOrDefault(d.Label, d.DeviceID)
	subtitle := ""
	if d.Pending {
		subtitle = "等待你允许 · 允许后才能控制这台电脑"
	}
	settingsCardRow(c, title, subtitle, func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			if d.Pending {
				// 「允许」用 Primary 变体：与右端常规的 Text 按钮拉开层级，
				// 这是这一行里唯一需要用户决策的动作。
				if action.Button(c, "允许", action.ButtonProps{
					Size: theme.Small, Variant: action.Primary,
				}).Clicked() {
					app.remoteApproveDevice(d.DeviceID)
				}
			} else {
				display.Text(c, d.LastSeen, display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			}
			// 「轮换」「吊销」用 Text 变体：它们嵌在行内，带边框的按钮
			// 会让紧凑的设备行变得很吵；危险动作靠文案本身表达语义。
			if action.Button(c, "轮换", action.ButtonProps{
				Size: theme.Small, Variant: action.Text,
			}).Clicked() {
				app.remoteRotateDevice(d.DeviceID)
			}
			if action.Button(c, "吊销", action.ButtonProps{
				Size: theme.Small, Variant: action.Text,
			}).Clicked() {
				app.remoteRemoveDevice(d.DeviceID)
			}
		})
	})
}

// remoteStateLabel 返回状态主文案。
func remoteStateLabel(st remotehost.Status) string {
	switch {
	case !st.Enabled:
		return "未开启"
	case !st.Running:
		return "正在启动"
	case !st.AgentConnected:
		return "等待网关连接"
	default:
		return "等待手机连接"
	}
}

// remoteStateBadge 返回状态徽标文案。
func remoteStateBadge(st remotehost.Status) string {
	switch {
	case !st.Enabled:
		return "已停止"
	case !st.Running:
		return "启动中"
	case !st.AgentConnected:
		return "网关离线"
	default:
		return "已就绪"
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
		return "关。开启后手机才能连接。"
	case !st.Running:
		return "内嵌服务正在启动，请稍候。"
	case !st.AgentConnected:
		return "本地服务已就绪，但网关未连上——检查网关地址与网络。"
	default:
		return "已连上网关，等待手机扫码。"
	}
}

// remoteOrDefault 返回 v，空值时返回 def。
func remoteOrDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
