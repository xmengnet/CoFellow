package ui

// 顶栏前进/后退的导航历史。
//
// 只记录「路径级位置」：当前视图 tab + 当前会话（或草稿归属）。弹窗、输入内容、
// 滚动位置、侧栏/面板开关都属于瞬时 UI 状态，不进历史，否则用户点两次就会退回到
// 一个难以理解的中间态。
//
// 历史不持久化：重启后从当前会话重新开始，与浏览器新标签页语义一致。

// navHistoryLimit 防止长时间使用后历史无限增长。
const navHistoryLimit = 50

// navRoute 是导航历史中的一项。
type navRoute struct {
	Tab       int
	Draft     bool
	SessionID string
	// 以下字段只在 Draft 为 true 时有效：后退要能回到同一个项目下的新任务草稿。
	ProjectID     string
	ProjectName   string
	WorkspacePath string
}

// currentNavRoute 读取当前界面位置。调用方是 UI 线程（View 帧首或按钮回调）。
func (app *ChatApp) currentNavRoute() navRoute {
	r := navRoute{Tab: app.ActiveTab}
	switch {
	case app.CurrentSession != nil:
		r.SessionID = app.CurrentSession.ID
	case app.Draft:
		r.Draft = true
		r.ProjectID = app.DraftProjectID
		r.ProjectName = app.DraftProjectName
		r.WorkspacePath = app.DraftWorkspacePath
	}
	return r
}

// syncNavigationHistory 在每帧 View 开始时把新位置记入历史。
// 采用帧首比较而不是在每个写入点手工 push：ActiveTab 的写入点很多（侧栏、顶栏
// 视图切换、插件市场等），集中比较才能保证「任何一条路径」都可后退。
func (app *ChatApp) syncNavigationHistory() {
	if app.navSuppressSync {
		// 本次变化来自 goBack/goForward 主动恢复，不应再次入栈。
		app.navSuppressSync = false
		return
	}

	route := app.currentNavRoute()
	if app.navIndex >= 0 && app.navIndex < len(app.navHistory) && app.navHistory[app.navIndex] == route {
		return
	}

	// 草稿提交首条 Prompt 后变成会话：原地替换栈顶的草稿路由，
	// 否则后退会回到一个已经发送过、内容为空的草稿视图。
	if app.navReplaceDraft {
		app.navReplaceDraft = false
		if n := len(app.navHistory); n > 0 && app.navIndex == n-1 && app.navHistory[n-1].Draft {
			app.navHistory[n-1] = route
			return
		}
	}

	// 从历史中间发起新导航：丢弃游标之后的前进历史。
	if app.navIndex+1 < len(app.navHistory) {
		app.navHistory = app.navHistory[:app.navIndex+1]
	}
	app.navHistory = append(app.navHistory, route)
	app.navIndex = len(app.navHistory) - 1

	if len(app.navHistory) > navHistoryLimit {
		drop := len(app.navHistory) - navHistoryLimit
		app.navHistory = append([]navRoute(nil), app.navHistory[drop:]...)
		app.navIndex -= drop
	}
}

// canGoBack 报告是否存在可回退的历史位置。
func (app *ChatApp) canGoBack() bool {
	return app.navIndex > 0 && app.navIndex < len(app.navHistory)
}

// canGoForward 报告是否存在可前进的历史位置（后退之后未发生新导航）。
func (app *ChatApp) canGoForward() bool {
	return app.navIndex >= 0 && app.navIndex+1 < len(app.navHistory)
}

// goBack 后退到上一个位置。
func (app *ChatApp) goBack() {
	if !app.canGoBack() {
		return
	}
	app.navIndex--
	app.applyNavRoute(app.navHistory[app.navIndex])
}

// goForward 前进到下一个位置。
func (app *ChatApp) goForward() {
	if !app.canGoForward() {
		return
	}
	app.navIndex++
	app.applyNavRoute(app.navHistory[app.navIndex])
}

// applyNavRoute 恢复一个历史位置。
// 复用 SelectSession / enterDraft，保证草稿暂存、工作区重绑、状态机复位只有一条路径；
// tab 在恢复后覆盖，因为 activateSessionLocked 会强制切回对话视图。
func (app *ChatApp) applyNavRoute(r navRoute) {
	app.navSuppressSync = true
	if r.Draft {
		app.enterDraft(r.ProjectID, r.ProjectName, r.WorkspacePath)
	} else if r.SessionID != "" {
		app.SelectSession(r.SessionID)
	}
	app.ActiveTab = r.Tab
}
