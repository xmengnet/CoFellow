package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
)

// 本文件统一应用内的「一次性结果提示」：保存成功、连接测试结果等，
// 都走 Lobe 的 Toast，而不是塞进按钮旁边把布局挤歪。
//
// 约定：
//   - 只在 UI 线程调用 toast（按钮回调、或经 Dispatcher 回到 UI 线程的回调）；
//   - 队列在每帧 View 末尾由 flushToasts 交给 ToastHost。

// uiToast 是一条待展示的轻提示。
type uiToast struct {
	kind        feedback.ToastType
	title       string
	description string
}

// toast 记录一条轻提示，下一帧展示。
func (app *ChatApp) toast(kind feedback.ToastType, title, description string) {
	app.toasts = append(app.toasts, uiToast{kind: kind, title: title, description: description})
}

// flushToasts 把待展示的提示交给 ToastHost（每帧 View 调用一次）。
func (app *ChatApp) flushToasts(c *ui.Context) {
	if len(app.toasts) == 0 {
		return
	}
	for _, t := range app.toasts {
		feedback.ShowToast(c, feedback.ToastProps{
			Type:        t.kind,
			Title:       t.title,
			Description: t.description,
		})
	}
	app.toasts = nil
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
	app.toast(feedback.ToastInfo, "CoFellow 已在运行", "已为你切换到前台")
}
