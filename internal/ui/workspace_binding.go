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
	// 执行中不重绑：TurnLoop 在整轮期间持有自己的锁，切换会阻塞 UI 线程。
	// 等下一轮提交时 ensureSessionForSubmit 还会再调用一次。
	if app.IsStreaming {
		return
	}
	if ms := app.OnWorkspaceChanged(path); ms != nil {
		app.MemoryStore = ms
	}
}
