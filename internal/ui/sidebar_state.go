package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"zcode-go/internal/config"
)

// uiStateMu 串行化侧栏偏好写盘。
// 不能用「每次改动起一个 goroutine 各写一遍」：并发写会让后完成的旧快照覆盖新状态，
// 表现为重启后偶发没恢复到上次的展开态。
var uiStateMu sync.Mutex

// 侧栏折叠状态需要在两次启动之间保持（原版把项目展开态与分区展开态存进用户偏好，
// docs/ui-reference/02-sidebar.md §7「视图切换…存偏好」）。这里落在
// ~/.cofellow/ui-state.json，只存 UI 偏好，不碰会话事实。

// sidebarState 侧栏持久化偏好 + 按会话 Composer 草稿。
// Drafts 的键是 sessionId（新任务态为 __new_task__），值就是输入框原文。
type sidebarState struct {
	ProjectsExpanded bool              `json:"projectsExpanded"`
	TasksExpanded    bool              `json:"tasksExpanded"`
	ShowMoreTasks    bool              `json:"showMoreTasks"`
	ExpandedProjects map[string]bool   `json:"expandedProjects"`
	Drafts           map[string]string `json:"drafts,omitempty"`
	// SidebarView 是侧栏任务区的视图（projects/grouped/timeline/unread，见 sidebar_filter.go）。
	// 缺字段或未知值回落到 projects，已有用户的 ui-state.json 不需要迁移。
	SidebarView string `json:"sidebarView,omitempty"`
	// OnboardingDone 标记首启引导已结束（点过「跳过」或完成导入）。
	// 缺字段按 false 处理：已有用户的 ui-state.json 没有这个键，会再看一次引导；
	// 引导不阻塞，跳过即永久消失，因此不需要额外的迁移逻辑。
	OnboardingDone bool `json:"onboardingDone,omitempty"`
}

// sidebarStatePath 侧栏偏好文件路径。
func sidebarStatePath() string {
	return filepath.Join(config.AppHome(), "ui-state.json")
}

// loadSidebarState 读取上次退出时的侧栏状态；文件缺失或损坏时返回 nil（由调用方给默认值）。
// 只在 NewChatApp 里调用一次；不用包级缓存，避免测试里切换 COFELLOW_HOME 后读到旧状态。
func loadSidebarState() *sidebarState {
	data, err := os.ReadFile(sidebarStatePath())
	if err != nil {
		return nil
	}
	var parsed sidebarState
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil
	}
	return &parsed
}

// saveSidebarState 把侧栏状态写回磁盘（原子写；同步执行，避免并发写覆盖）。
func (app *ChatApp) saveSidebarState() {
	uiStateMu.Lock()
	defer uiStateMu.Unlock()

	st := sidebarState{
		ProjectsExpanded: app.ProjectsExpanded,
		TasksExpanded:    app.TasksExpanded,
		ShowMoreTasks:    app.ShowMoreTasks,
		ExpandedProjects: app.ExpandedProjects,
		Drafts:           app.InputDrafts,
		// 视图是侧栏的持久偏好；只写非默认值，保持文件对老版本可读。
		SidebarView: persistedSidebarView(app.SidebarFilter.View),
		// 引导状态与其它 UI 偏好一起落盘：唯一写入方是 completeOnboarding。
		OnboardingDone: app.onboardingDone,
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	dir := filepath.Dir(sidebarStatePath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".ui-state-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	_ = os.Rename(tmpName, sidebarStatePath())
}

// SaveDrafts 在窗口关闭前把按会话草稿落到 ui-state.json。
// 自绘关闭按钮会调用；系统强制杀进程时不保证执行。
func (app *ChatApp) SaveDrafts() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.saveSidebarState()
}

// ToggleAllProjects 折叠/展开全部项目：
// 只要有任一项目展开就全部收起，全收起时再点击则全部展开（与原版 Fold 按钮语义一致）。
func (app *ChatApp) ToggleAllProjects() {
	app.mu.Lock()
	defer app.mu.Unlock()

	anyExpanded := false
	for _, p := range app.Projects {
		if app.ExpandedProjects[p.ID] {
			anyExpanded = true
			break
		}
	}

	if anyExpanded {
		app.ExpandedProjects = make(map[string]bool)
		app.StatusMessage = "已折叠全部项目"
	} else {
		next := make(map[string]bool, len(app.Projects))
		for _, p := range app.Projects {
			next[p.ID] = true
		}
		app.ExpandedProjects = next
		app.StatusMessage = "已展开全部项目"
	}
	app.saveSidebarState()
}

// SetProjectsExpanded 设置「项目」分区展开态并持久化。
func (app *ChatApp) SetProjectsExpanded(expanded bool) {
	app.ProjectsExpanded = expanded
	app.saveSidebarState()
}

// SetTasksExpanded 设置「任务」分区展开态并持久化。
func (app *ChatApp) SetTasksExpanded(expanded bool) {
	app.TasksExpanded = expanded
	app.saveSidebarState()
}

// SetProjectExpanded 设置单个项目展开态并持久化。
func (app *ChatApp) SetProjectExpanded(id string, expanded bool) {
	app.mu.Lock()
	if app.ExpandedProjects == nil {
		app.ExpandedProjects = make(map[string]bool)
	}
	app.ExpandedProjects[id] = expanded
	app.mu.Unlock()
	app.saveSidebarState()
}

// AnyProjectExpanded 判断当前是否存在展开的项目（决定折叠按钮的语义与图标）。
func (app *ChatApp) AnyProjectExpanded() bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	for _, p := range app.Projects {
		if app.ExpandedProjects[p.ID] {
			return true
		}
	}
	return false
}
