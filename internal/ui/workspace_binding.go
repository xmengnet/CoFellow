package ui

import "strings"

// 本文件负责把「当前任务的工作区」同步给 Agent 运行时。
//
// 修复背景：侧栏项目、历史会话都带 WorkspacePath，但运行时只在启动时绑定一次
// （cmd/app/main.go 里的 "."）。切换项目后 bash 的 cwd、文件工具的解析基准、
// 系统提示词里的 Working Directory 都没变，实际读写仍落在启动目录。
// ChatApp 通过 OnWorkspaceChanged 把路径交给 Runtime.SetWorkspace 完成重绑。

// rebindWorkspaceLocked 通知运行时切换工作区，并接管新的记忆库指针。
// 调用方必须持有 app.mu（内部会写 app.MemoryStore）。
func (app *ChatApp) rebindWorkspaceLocked(path string) {
	path = strings.TrimSpace(path)
	if path == "" || app.OnWorkspaceChanged == nil {
		return
	}
	// 若当前已经绑定该工作区且记忆库有效，跳过重复重绑，杜绝无意义的技能重扫与插件投影重建。
	if path == app.boundWorkspacePath && app.MemoryStore != nil {
		return
	}
	// 有任意会话在执行时**不重绑**。两个理由：
	//
	// 1. 正确性：SetWorkspace 改的是 Runtime 级共享的工具根。会话 A 正在跑时
	//    切到 B，若按「当前显示的会话是否在跑」判断（旧的 isStreamingLocked），
	//    会得出「空闲」结论并重绑，把 A 正在用的工具根换成 B 的目录——
	//    A 后续的读写就落到别处。
	// 2. 响应性：SetWorkspace 要重扫技能目录、重建插件投影与记忆库，
	//    而本方法在 UI 线程（持 app.mu）上执行，这些操作会卡住整个界面。
	//
	// 不重绑不会让新会话「用错工作区」：它第一次提交轮次时
	// ensureSessionForSubmitContent 会再调用一次，届时引擎空闲，重绑会生效。
	if app.isEngineBusyLocked() {
		return
	}
	if ms := app.OnWorkspaceChanged(path); ms != nil {
		app.MemoryStore = ms
		app.boundWorkspacePath = path
	}
}
