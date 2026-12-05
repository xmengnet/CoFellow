package ui

import "liyp.cc/cofellow/internal/core/plan"

// interaction_badge.go：侧栏任务行的「等待确认」提示。
//
// 事实来源与手机端 /api/sessions 的 awaitingInteraction 一致（见
// internal/agent/service/activity.go）：权限审批走内核请求表，
// 提问与方案审批走各自的 plan.Controller。区别只是这里在 UI 线程上直接读内存，
// 不经过 HTTP。
//
// 为什么要在帧首集中算一次：侧栏每个任务行都会问「这条在等我吗」，
// 若每行都去扫请求表与注册表就是 O(行数 × 请求数)。这里先把答案收成
// 一个集合，行渲染只剩一次 map 查询。

// awaitingSessions 由 refreshAwaitingInteractions 每帧重算，
// 键为会话 ID，值为 true 表示该会话正等用户确认/回答。
//
// 只存有信号的会话：大多数任务没有待办，空集合让查询保持廉价。
type awaitingSessions map[string]bool

// refreshAwaitingInteractions 收集「正在等用户响应」的会话。
//
// 调用方（View）已在 UI 线程；本函数只读内存状态，需要 app.mu 的地方自己加锁。
func (app *ChatApp) refreshAwaitingInteractions() awaitingSessions {
	set := make(awaitingSessions, 4)

	app.mu.Lock()
	for _, st := range app.PendingPermissions {
		if st != nil && st.SessionID != "" {
			set[st.SessionID] = true
		}
	}
	planReg := app.PlanReg
	planCtrl := app.PlanCtrl
	currentID := ""
	if app.CurrentSession != nil {
		currentID = app.CurrentSession.ID
	}
	app.mu.Unlock()

	// 提问与方案审批：每会话一份 Controller，逐个问一次状态。
	// SessionIDs 只返回「确实建过 Controller」的会话，规模等于并发会话数。
	if planReg != nil {
		for _, id := range planReg.SessionIDs() {
			if ctrl := planReg.Get(id); ctrl != nil && planAwaitingUser(ctrl) {
				set[id] = true
			}
		}
	} else if planCtrl != nil && planAwaitingUser(planCtrl) {
		// 单例兼容路径（CLI / 测试）：Controller 没有会话身份，标记当前会话。
		if currentID != "" {
			set[currentID] = true
		}
	}

	return set
}

// planAwaitingUser 判断该 Controller 是否有待作答的提问或待审方案。
func planAwaitingUser(ctrl *plan.Controller) bool {
	if ctrl == nil {
		return false
	}
	if len(ctrl.GetPendingQuestions()) > 0 {
		return true
	}
	return ctrl.GetStatus() == plan.StatusPendingReview
}

// isSessionAwaiting 报告某会话是否正等用户响应（侧栏画「等待确认」胶囊用）。
func (app *ChatApp) isSessionAwaiting(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	return app.awaitingSessions[sessionID]
}
