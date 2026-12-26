package ui

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"

	"liyp.cc/cofellow/locales"
)

// 本文件统一应用内的「一次性结果提示」：保存成功、连接测试结果等，
// 都走 Lobe 的 Toast，而不是塞进按钮旁边把布局挤歪。
//
// 约定：
//   - 正常只在 UI 线程调用 toast（按钮回调、或经 Dispatcher 回到 UI 线程的回调）；
//   - 队列在每帧 View 末尾由 flushToasts 交给 ToastHost。
//
// 队列自带锁：后台协程（如分享图的保存回调）也会调 toast，而无头测试与
// CLI 的 Dispatcher 是同步直通的，此时「经 Dispatcher 回 UI 线程」并不能真正
// 换线程。队列是唯一跨线程共享的状态，在这里加锁比要求每个调用点自己保证更稳。

// uiToast 是一条待展示的轻提示。
type uiToast struct {
	kind        feedback.ToastType
	title       string
	description string
	action      string
	onAction    func()
}

// toast 记录一条轻提示，下一帧展示。可从任意协程调用。
func (app *ChatApp) toast(kind feedback.ToastType, title, description string) {
	app.toastsMu.Lock()
	app.toasts = append(app.toasts, uiToast{kind: kind, title: title, description: description})
	app.toastsMu.Unlock()
}

// toastWithAction 记录一条带操作按钮（如「撤销」/「重做」）的轻提示。
func (app *ChatApp) toastWithAction(kind feedback.ToastType, title, description, action string, onAction func()) {
	app.toastsMu.Lock()
	app.toasts = append(app.toasts, uiToast{kind: kind, title: title, description: description, action: action, onAction: onAction})
	app.toastsMu.Unlock()
}

// flushToasts 把待展示的提示交给 ToastHost（每帧 View 调用一次）。
func (app *ChatApp) flushToasts(c *ui.Context) {
	app.toastsMu.Lock()
	pending := app.toasts
	app.toasts = nil
	app.toastsMu.Unlock()
	for _, t := range pending {
		props := feedback.ToastProps{
			Type:        t.kind,
			Title:       t.title,
			Description: t.description,
			Action:      t.action,
			OnAction:    t.onAction,
		}
		if t.action != "" {
			props.Timeout = 8 * time.Second
		}
		feedback.ShowToast(c, props)
	}
}

// NotifySecondInstance 提示用户「程序已在运行，已切到前台」。
//
// 由宿主在 App.OnSecondInstance 回调里调用。该回调经 mygo 的 postMain
// 投递到主线程，因此这里不取 app.mu（无竞争），但仍走 toast 队列，
// 与其他一次性提示同一套呈现路径。
//
// 文案只讲用户关心的事：窗口已经到跟前了。不提「没有重复启动」这类
// 进程层面的实现细节——用户不需要知道，读起来也像在解释自己。
func (app *ChatApp) NotifySecondInstance() {
	app.toast(feedback.ToastInfo, locales.ToastAlreadyRunning(), locales.ToastSwitchedToFront())
}
