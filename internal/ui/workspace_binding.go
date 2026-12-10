package ui

import (
	"strings"

	"liyp.cc/cofellow/internal/plugin"
)

// 本文件负责把「当前任务的执行目录与项目主目录」同步给 Agent 运行时。
//
// 修复背景：侧栏项目、历史会话都带 WorkspacePath，但运行时只在启动时绑定一次
// （cmd/app/main.go 里的 "."）。切换项目后 bash 的 cwd、文件工具的解析基准、
// 系统提示词里的 Working Directory 都没变，实际读写仍落在启动目录。
//
// worktree 任务让两个概念分开：执行目录是 worktree 内的 cwd，项目主目录是源仓库。
// 工具与终端跟执行目录走，而记忆库/项目设置跟项目主目录走。

// rebindWorkspaceLocked 通知运行时切换工作区，并接管新的记忆库指针。
// 调用方必须持有 app.mu（内部会写 app.MemoryStore）。
func (app *ChatApp) rebindWorkspaceLocked(path string) {
	app.rebindWorkspaceForLocked(path, "")
}

// rebindWorkspaceForLocked 用「执行目录 + 项目主目录」重绑运行时。
// projectRoot 为空表示两者相同。
func (app *ChatApp) rebindWorkspaceForLocked(path, projectRoot string) {
	path = strings.TrimSpace(path)
	if path == "" || app.OnWorkspaceChanged == nil {
		return
	}
	if projectRoot = strings.TrimSpace(projectRoot); projectRoot == "" {
		projectRoot = path
	}
	// 若当前已经绑定该执行目录且记忆库有效，跳过重复重绑，杜绝无意义的技能重扫与插件投影重建。
	if path == app.boundWorkspacePath && app.MemoryStore != nil {
		return
	}
	// P4：不再因为「有会话在跑」跳过重绑。
	//
	// 正式会话的执行参数已经固定在各自的 SessionScope / TurnRunner 里
	// （workspace、AGENTS、技能、hooks、插件/MCP 工具面），这里的重绑只影响
	// UI 全局态（设置页作用域、/ 菜单、记忆页）与主 TurnLoop，不会改到
	// 正在运行的会话。跳过反而会让设置页与 / 菜单停留在上一个项目。
	if ms := app.OnWorkspaceChanged(path, projectRoot); ms != nil {
		app.MemoryStore = ms
		app.boundWorkspacePath = path
		app.boundProjectPath = plugin.NormalizeWorkspaceKey(projectRoot)
		// 插件技能/命令与项目级启停覆盖随工作区变化，缓存必须失效；
		// 否则 / 菜单会继续展示上一个项目的插件命令。
		app.InvalidateSkillsCache()
	}
}
