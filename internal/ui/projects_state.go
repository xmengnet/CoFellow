package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"zcode-go/internal/config"
)

// 项目清单持久化：新建项目要跨重启保留，所以落在 ~/.cofellow/projects.json。
// 与侧栏折叠偏好（ui-state.json）分开：项目是业务实体，UI 折叠只是展示偏好。

type projectFile struct {
	Projects []*ProjectItem `json:"projects"`
}

var projectsFileMu sync.Mutex

// projectsStatePath 项目清单文件路径。
func projectsStatePath() string {
	return filepath.Join(config.AppHome(), "projects.json")
}

// LoadProjects 读取项目清单。
//
// 文件缺失（首次启动或用户删掉 ~/.cofellow）与清单为空都返回空列表：项目是用户
// 自行创建的业务实体，没有出厂默认值。JSON 损坏同样按空处理并保留原文件，
// 让用户在界面上重新建项目，而不是被静默写回一份种子数据。
func LoadProjects() []*ProjectItem {
	projectsFileMu.Lock()
	defer projectsFileMu.Unlock()

	data, err := os.ReadFile(projectsStatePath())
	if err != nil {
		return nil
	}
	var parsed projectFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil
	}
	return parsed.Projects
}

// SaveProjects 原子写回项目清单。
//
// 写盘经 config.GuardedWrite：测试进程若没隔离 AppHome 会直接报错，
// 而不是把测试夹具数据写进用户真实的 ~/.cofellow（曾导致项目全丢）。
func SaveProjects(projects []*ProjectItem) error {
	projectsFileMu.Lock()
	defer projectsFileMu.Unlock()

	return config.GuardedWrite("projects.json", func() error {
		return saveProjectsLocked(projects)
	})
}

// saveProjectsLocked 是 SaveProjects 的实际写盘部分（调用方需持有 projectsFileMu）。
func saveProjectsLocked(projects []*ProjectItem) error {
	dir := filepath.Dir(projectsStatePath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(projectFile{Projects: projects}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".projects-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, projectsStatePath())
}

// uniqueProjectID 生成不重复的项目 ID：优先用名称，冲突时追加序号。
// 调用方需自行持锁。
func (app *ChatApp) uniqueProjectID(name string) string {
	id := name
	for i := 2; ; i++ {
		conflict := false
		for _, p := range app.Projects {
			if p.ID == id || p.Name == name {
				conflict = true
				break
			}
		}
		if !conflict {
			return id
		}
		id = fmt.Sprintf("%s-%d", name, i)
	}
}

// AddProject 登记新项目：写内存列表 + 持久化，并默认展开。
// 新项目放在列表最前面（原版侧栏新建的项目/任务都在顶部可见）。
func (app *ChatApp) AddProject(p *ProjectItem) {
	app.mu.Lock()
	app.Projects = append([]*ProjectItem{p}, app.Projects...)
	if app.ExpandedProjects == nil {
		app.ExpandedProjects = make(map[string]bool)
	}
	app.ExpandedProjects[p.ID] = true
	projects := append([]*ProjectItem(nil), app.Projects...)
	app.mu.Unlock()

	_ = SaveProjects(projects)
	app.saveSidebarState()
}

// RemoveProject 移除单个项目（对齐原版「移除」语义）：只从项目清单/侧栏移除，
// 会话退回「任务」区，不删除会话、记忆或磁盘文件。
func (app *ChatApp) RemoveProject(id string) {
	app.RemoveProjects([]string{id})
}

// RemoveProjects 批量移除项目。写盘与侧栏偏好各只做一次，避免批量操作留下中间态；
// 当前草稿与打开会话若属于被移除项目，先同步脱离，防止下一条消息把旧 ProjectID 写回。
func (app *ChatApp) RemoveProjects(ids []string) {
	if len(ids) == 0 {
		return
	}
	removed := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			removed[id] = true
		}
	}
	if len(removed) == 0 {
		return
	}

	app.mu.Lock()
	var remaining []*ProjectItem
	count := 0
	for _, p := range app.Projects {
		if removed[p.ID] {
			count++
			continue
		}
		remaining = append(remaining, p)
	}
	if count == 0 {
		app.mu.Unlock()
		return
	}
	app.Projects = remaining
	for id := range removed {
		delete(app.ExpandedProjects, id)
	}
	if removed[app.DraftProjectID] {
		app.DraftProjectID = ""
		app.DraftProjectName = ""
		app.DraftWorkspacePath = config.DefaultWorkspaceDir()
	}
	if app.CurrentSession != nil && removed[app.CurrentSession.ProjectID] {
		app.CurrentSession.ProjectID = ""
	}
	app.mu.Unlock()

	// 会话事实不在项目清单里：只改归属，不删会话。
	if app.SessionStore != nil {
		if list, err := app.SessionStore.ListSessions(); err == nil {
			for _, m := range list {
				if removed[m.ProjectID] {
					_ = app.SessionStore.UpdateSessionProjectAndGroup(m.ID, "", m.GroupID)
				}
			}
		}
	}

	_ = SaveProjects(remaining)
	app.saveSidebarState()
	app.mu.Lock()
	app.SettingsDraft.ProjectManager.clear()
	app.StatusMessage = fmt.Sprintf("已移除 %d 个项目", count)
	app.mu.Unlock()
}
