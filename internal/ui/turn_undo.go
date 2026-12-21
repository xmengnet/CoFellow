package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/feedback"

	"liyp.cc/cofellow/internal/filecheckpoint"
	"liyp.cc/cofellow/locales"
)

// 本文件实现「撤销本轮文件修改」的界面状态与执行路径。
//
// 数据来源是写文件工具落盘的写前镜像（internal/filecheckpoint），不是从
// edit 入参反推：反推在 apply_patch、同文件多次改写、外部改动下都会失真。
// 摘要只负责把「本轮哪些调用改过哪些文件」交给存储层，还原规则只有一份。

// TurnUndoState 表示本轮文件摘要的撤销态。
//
// 不持久化：每次加载按快照索引重算，避免把「曾经可撤销」写进会话历史。
type TurnUndoState int

const (
	// TurnUndoNone 没有可撤销的写前镜像（旧轮次或宿主未启用）。
	TurnUndoNone TurnUndoState = iota
	// TurnUndoAvailable 至少一个文件能还原到本轮开始前。
	TurnUndoAvailable
	// TurnUndoDone 本轮已经撤销过，按钮收起，只留状态提示。
	TurnUndoDone
)

// undoTurnTarget 是待确认的撤销请求。Changes 持有本轮摘要的切片，
// 确认时按其中的调用 ID 还原，不再回头扫 transcript。
type undoTurnTarget struct {
	Open      bool
	SessionID string
	MessageID int
	Changes   []*TurnFileChange
}

// turnCallIDs 汇总本轮所有成功写入的工具调用 ID（去重、保序）。
func turnCallIDs(changes []*TurnFileChange) []string {
	seen := make(map[string]bool, len(changes))
	ids := make([]string, 0, len(changes))
	for _, change := range changes {
		if change == nil {
			continue
		}
		for _, id := range change.ToolCallIDs {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// computeTurnUndoState 读取快照索引，得到本轮摘要的撤销态。
//
// 每轮只在构建摘要时算一次（加载历史/轮次收尾），不参与逐帧渲染——
// 否则每帧都读一次索引文件。
func (app *ChatApp) computeTurnUndoState(changes []*TurnFileChange) TurnUndoState {
	sessionID := ""
	if app.CurrentSession != nil {
		sessionID = app.CurrentSession.ID
	}
	return app.computeTurnUndoStateFor(sessionID, changes)
}

// computeTurnUndoStateFor 按显式会话 ID 计算撤销态。
//
// 轮次收尾时用户可能已经切到别的会话，CurrentSession 不再是本轮所属会话；
// 用显式 ID 才不会把「另一个会话的快照」错配到本轮。
func (app *ChatApp) computeTurnUndoStateFor(sessionID string, changes []*TurnFileChange) TurnUndoState {
	if sessionID == "" || len(changes) == 0 {
		return TurnUndoNone
	}
	available, undone := filecheckpoint.Default().Status(sessionID, turnCallIDs(changes))
	switch {
	case available:
		return TurnUndoAvailable
	case undone:
		return TurnUndoDone
	default:
		return TurnUndoNone
	}
}

// refreshUndoStates 在历史加载完成后统一补撤销态。
func (app *ChatApp) refreshUndoStates(messages []*ChatMessageItem) {
	for _, m := range messages {
		if m == nil || len(m.FileChanges) == 0 {
			continue
		}
		m.UndoState = app.computeTurnUndoState(m.FileChanges)
	}
}

// RequestUndoTurn 打开撤销确认框。
func (app *ChatApp) RequestUndoTurn(m *ChatMessageItem) {
	if m == nil || len(m.FileChanges) == 0 {
		return
	}
	sessionID := ""
	if app.CurrentSession != nil {
		sessionID = app.CurrentSession.ID
	}
	if sessionID == "" {
		return
	}
	app.undoTurn = undoTurnTarget{
		Open:      true,
		SessionID: sessionID,
		MessageID: m.ID,
		Changes:   m.FileChanges,
	}
}

// renderUndoTurnConfirm 渲染撤销二次确认框。
//
// 撤销会用写前镜像整份覆盖磁盘文件，属于破坏性操作：本轮之后用户手工改过的
// 同一文件也会被一并还原，因此必须先确认，并在文案里说明这一点。
func (app *ChatApp) renderUndoTurnConfirm(c *ui.Context) {
	target := &app.undoTurn
	if !target.Open {
		return
	}
	paths := make([]string, 0, len(target.Changes))
	for _, change := range target.Changes {
		if change == nil {
			continue
		}
		paths = append(paths, change.Path)
	}
	appConfirm(c, &target.Open, 480, appConfirmProps{
		Title:        locales.TurnUndoConfirmTitle(),
		Description:  locales.TurnUndoConfirmDescription(),
		Items:        paths,
		ConfirmLabel: locales.TurnUndoConfirmAction(),
		Danger:       true,
		OnConfirm: func() {
			app.applyUndoTurn(*target)
		},
	})
}

// applyUndoTurn 执行还原并更新界面事实。
func (app *ChatApp) applyUndoTurn(target undoTurnTarget) {
	results, err := filecheckpoint.Default().Restore(target.SessionID, turnCallIDs(target.Changes))
	if err != nil {
		app.toast(feedback.ToastError, locales.TurnUndoFailed(), err.Error())
		return
	}

	restoredPaths := make(map[string]bool, len(results))
	restored, failed := 0, 0
	for _, res := range results {
		restoredPaths[res.Path] = true
		if res.Err != nil {
			failed++
			continue
		}
		restored++
		// 已还原的文件不能在预览里继续显示旧内容。
		app.CloseSidePaneTab("diff:" + res.Path)
		app.CloseSidePaneTab("file:" + res.Path)
	}

	workspaceRoot := app.resolveCurrentWorkspaceRoot()
	skipped := 0
	for _, change := range target.Changes {
		if change == nil {
			continue
		}
		if !restoredPaths[resolveTurnChangePath(workspaceRoot, change.Path)] {
			skipped++
		}
	}

	for _, m := range app.Messages {
		if m.ID == target.MessageID {
			m.UndoState = TurnUndoDone
			break
		}
	}

	switch {
	case failed > 0:
		app.toast(feedback.ToastError, locales.TurnUndoPartialFailure(),
			locales.TurnUndoPartialFailureDetail(restored, failed))
	case skipped > 0:
		app.toast(feedback.ToastWarning, locales.TurnUndoSkipped(),
			locales.TurnUndoSkippedDetail(skipped))
	default:
		app.toast(feedback.ToastSuccess, locales.TurnUndoDone(), locales.TurnUndoRestoredCount(restored))
	}
}
