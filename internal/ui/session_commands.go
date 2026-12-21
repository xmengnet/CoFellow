package ui

// session_commands.go：/clear 与 /compact 的 UI 投影。
//
// 语义对齐 Cindy：
//   - /clear 原地清空当前会话上下文，不新建、不切走；
//   - /compact 用现有摘要器把上下文压成 summary + 最近一轮，transcript 保留。
//
// 两者都只处理「当前显示的会话」。内核动作在 agent/service（TruncateAt /
// ClearSession / CompactSession），UI 只清展示态与给回执。

import (
	"context"
	"fmt"

	"github.com/lobehub/lobe-mygo/pkg/feedback"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/locales"
)

// ClearCurrentSession 原地清空当前会话的消息、用量与投影（/clear）。
func (app *ChatApp) ClearCurrentSession() {
	app.mu.Lock()
	if app.CurrentSession == nil {
		app.StatusMessage = locales.SessionCommandsNoSessionToClear()
		app.mu.Unlock()
		return
	}
	if app.isStreamingLocked() {
		app.StatusMessage = locales.SessionCommandsStopBeforeClear()
		app.mu.Unlock()
		return
	}
	sess := app.CurrentSession
	sessID := sess.ID
	sess.Messages = nil
	sess.TurnUsages = nil
	session.InvalidateCompaction(sess)
	sess.LastBreakdown = nil
	app.Messages = nil
	app.LastPromptTokens = 0
	app.LastBreakdown = types.ContextBreakdown{}
	app.clearStepUsageLocked()
	app.resetTurnMachineLocked()
	app.StatusMessage = locales.SessionCommandsCleared()
	app.mu.Unlock()

	if app.Service != nil {
		if err := app.Service.ClearSession(context.Background(), sessID); err != nil {
			app.toast(feedback.ToastError, locales.SessionCommandsClearFailed(), err.Error())
			return
		}
	} else if app.SessionStore != nil {
		if err := app.SessionStore.SaveSession(sess); err != nil {
			app.toast(feedback.ToastError, locales.SessionCommandsClearFailed(), err.Error())
			return
		}
	}
	app.toast(feedback.ToastSuccess, locales.SessionCommandsCleared(), "")
}

// CompactCurrentSession 手动压缩当前会话上下文（/compact [instructions]）。
//
// instructions 是用户在命令后面写的要求（例如「重点保留测试输出」），
// 直接透传给摘要模型（原版 customInstructions 的同一语义）。
//
// 摘要是一次模型调用，可能几十秒：放后台协程，完成后经 Dispatcher 回到
// UI 线程更新状态。transcript 不变，所以不清空 app.Messages。
func (app *ChatApp) CompactCurrentSession(instructions string) {
	app.mu.Lock()
	if app.CurrentSession == nil {
		app.StatusMessage = locales.SessionCommandsNoSessionToCompact()
		app.mu.Unlock()
		return
	}
	if app.isStreamingLocked() {
		app.StatusMessage = locales.SessionCommandsStopBeforeCompact()
		app.mu.Unlock()
		return
	}
	if app.Service == nil {
		app.StatusMessage = locales.SessionCommandsCompactUnsupported()
		app.mu.Unlock()
		return
	}
	sessID := app.CurrentSession.ID
	app.StatusMessage = locales.SessionCommandsCompacting()
	app.mu.Unlock()

	go func() {
		res, err := app.Service.CompactSession(context.Background(), sessID, instructions)
		app.Dispatcher(func() {
			app.mu.Lock()
			defer app.mu.Unlock()
			if err != nil {
				app.StatusMessage = locales.SessionCommandsCompactFailed()
				app.toast(feedback.ToastError, locales.SessionCommandsCompactFailed(), err.Error())
				return
			}
			// 压缩只改投影，不动 transcript；同步内存副本，切会话前后一致。
			if app.CurrentSession != nil && app.CurrentSession.ID == sessID {
				app.CurrentSession.ActiveContext = append([]types.ModelMessage(nil), res.ActiveContext...)
				app.CurrentSession.CompactBoundary = res.Boundary
				app.CurrentSession.LastBreakdown = nil
				app.LastPromptTokens = res.PostTokens
				// 分类占用按旧上下文算的，压缩后立即作废；下一轮重新采集。
				app.LastBreakdown = types.ContextBreakdown{}
				// 压缩前后水位不可比：单步缓存口径一并作废（与事件路径同语义）。
				app.clearStepUsageLocked()
			}
			app.StatusMessage = locales.SessionCommandsCompacted()
			app.toast(feedback.ToastSuccess, locales.SessionCommandsCompacted(),
				fmt.Sprintf("%d → %d tokens", res.PreTokens, res.PostTokens))
		})
	}()
}
