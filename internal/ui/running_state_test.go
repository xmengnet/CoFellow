package ui

import (
	"liyp.cc/cofellow/internal/session"
)

// 本文件是「运行态」相关测试的唯一装配入口。
//
// 改造后 RunningSessionID 是唯一事实，IsStreaming 是它相对当前会话的派生值
// （见 chat.go 的 syncStreamingFlagsLocked）。测试若直接写 IsStreaming，
// 会在下一次 View 帧首被重算覆盖，断言就会失真且难以定位——
// 因此统一走这里的 helper。

// markSessionRunning 把 app 置为「会话 sess 正在执行一轮」的状态。
// 传 nil 表示用当前会话；都没有时建一个纯内存会话，便于纯渲染测试。
func markSessionRunning(app *ChatApp, sess *session.Session) *session.Session {
	app.mu.Lock()
	defer app.mu.Unlock()
	if sess == nil {
		sess = app.CurrentSession
	}
	if sess == nil {
		sess = &session.Session{ID: "sess_test_running", Title: "running"}
		app.CurrentSession = sess
	}
	app.setRunningTurnLocked(sess.ID, func(error) {})
	return sess
}

// clearSessionRunning 回到「没有轮次在跑」的状态。
func clearSessionRunning(app *ChatApp) {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.clearRunningTurnLocked(app.RunningSessionID)
}
