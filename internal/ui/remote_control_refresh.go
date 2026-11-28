package ui

// remote_control_refresh.go：远控状态的刷新时机。
//
// 为什么要单独一个文件讲「何时刷新」：
//
// 远程状态有两个来源——本地开关（remote.json，变化很慢）与网关连接
// （隧道回调，变化可能是秒级）。如果每帧都读，渲染路径会变成加锁 + IO；
// 如果只在开关时读，「手机已连接」这件事永远不会显示出来。
//
// 因此：渲染只读缓存（RemoteStatus / RemotePairing / RemoteDevices），
// 刷新由一个显式的 Tick 驱动，且**只在需要时轮询**——
// 面板打开或设置页停在「远程设备」时才轮询，其它时候完全静默。

import (
	"time"

	"zcode-go/internal/remotehost"
	"zcode-go/internal/webapi"
)

// remoteRefreshDue 判断是否该刷新（按 remoteStatusRefresh 节流）。
func (app *ChatApp) remoteRefreshDue() bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.RemoteCtrl == nil {
		return false
	}
	// 只有「用户正在看」的两种情形才值得每秒轮询。
	if !app.RemotePanelOpen && app.ActiveSettingsSection != SettingsSectionRemote {
		return false
	}
	return time.Since(app.remotePairingAt) >= remoteStatusRefresh
}

// TickRemoteControl 由主循环按帧调用：到点就刷新一次状态。
//
// 幂等且非阻塞：刷新只读 ctrl 的缓存（Status 内部只有短锁 + 内存读取），
// 不做网络请求，因此可以在渲染线程里安全调用。
func (app *ChatApp) TickRemoteControl() {
	if !app.remoteRefreshDue() {
		return
	}
	app.remoteRefreshNow()
}

// remoteRefreshNow 刷新状态、二维码与设备列表快照。
//
// 覆盖掉 remote_control.go 里那份只刷 Status 的简化实现——
// 设备列表同样需要人读文案（LastSeen），三样一起刷最省事。
func (app *ChatApp) remoteRefreshAll() {
	ctrl := app.RemoteCtrl
	if ctrl == nil {
		return
	}

	status := ctrl.Status()
	// 手机在线与否由内嵌 web 的请求探针决定，不在 controller 的状态里：
	// controller 只管隧道与凭据，看不到手机打过来的 HTTP 请求。
	// 这里在桌面进程内直接读，代价是一次加锁 + 时间比较。
	status.PhoneOnline = webapi.PhoneOnline()
	app.mu.Lock()
	prevURL := app.RemotePairing.URL
	app.mu.Unlock()

	// 二维码只在 URL 变化时重算：Encode 一次约 1ms，
	// 每秒重算是浪费，但轮换/改网关后必须立刻失效。
	var pair remotehost.Pairing
	if statusEnabled(status) && ctrl.PairingURLForFirstDevice() != prevURL {
		pair = ctrl.PairingQR()
	} else {
		app.mu.Lock()
		pair = app.RemotePairing
		app.mu.Unlock()
	}

	devices := app.remoteDeviceViews(ctrl)

	app.mu.Lock()
	app.RemoteStatus = status
	app.RemotePairing = pair
	app.RemoteDevices = devices
	app.remotePairingAt = time.Now()
	app.mu.Unlock()
}

// statusEnabled 报告远控是否开启。
func statusEnabled(st remotehost.Status) bool { return st.Enabled }

// remoteDeviceViews 把设备表转成展示数据。
func (app *ChatApp) remoteDeviceViews(ctrl *remotehost.Controller) []remoteDeviceView {
	st := ctrl.State()
	now := time.Now()
	out := make([]remoteDeviceView, 0, len(st.Devices))
	for _, d := range st.Devices {
		out = append(out, remoteDeviceView{
			DeviceID:     d.DeviceID,
			Label:        d.Label,
			LastSeen:     remotehost.LastSeenText(d.LastSeenAt, now),
			Generation:   d.Generation,
			Pending:      d.PendingApproval(),
			ApprovedFrom: d.ApprovedFrom,
		})
	}
	return out
}
