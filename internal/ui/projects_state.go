package ui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
	"zcode-go/internal/config"
)

// 项目清单持久化：新建项目要跨重启保留。
// 优先沉淀在统一的 SQLite 数据库 (~/.cofellow/db.sqlite) 的 projects 表中；
// 首次启动时自动幂等导入旧版 projects.json，不删除原文件。
// 与侧栏折叠偏好（ui-state.json）分开：项目是业务实体，UI 折叠只是展示偏好。

type projectFile struct {
	Projects []*ProjectItem `json:"projects"`
}

var projectsFileMu sync.Mutex

// projectsStatePath 项目清单文件路径（仅用于老数据迁移与安全检查）。
func projectsStatePath() string {
	return filepath.Join(config.AppHome(), "projects.json")
}

func openProjectsDBLocked() (*sql.DB, error) {
	dbPath := config.DBPath()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)", filepath.ToSlash(dbPath))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	schema := `
	CREATE TABLE IF NOT EXISTS storage_migrations (
		id TEXT PRIMARY KEY,
		applied_at TIMESTAMP NOT NULL
	);
	CREATE TABLE IF NOT EXISTS projects (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		path TEXT NOT NULL,
		pinned INTEGER NOT NULL DEFAULT 0,
		execution_json TEXT,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_projects_sort ON projects(pinned DESC, updated_at DESC);
	`
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init projects schema: %w", err)
	}
	return db, nil
}

// loadProjectsFromLegacyJSONLocked 读取旧版 JSON 项目清单（仅供无损迁移使用，严禁删除原文件）。
func loadProjectsFromLegacyJSONLocked() []*ProjectItem {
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

// LoadProjects 读取项目清单。
//
// 优先从 SQLite projects 表读取。首次运行时若 SQLite 为空，自动无损导入 projects.json；
// 若文件缺失或损坏均按空处理并保留原文件，不回填出厂种子。
func LoadProjects() []*ProjectItem {
	projectsFileMu.Lock()
	defer projectsFileMu.Unlock()

	db, err := openProjectsDBLocked()
	if err != nil {
		return loadProjectsFromLegacyJSONLocked()
	}
	defer db.Close()

	// 检查是否已完成旧 JSON 迁移标记
	var migrated int
	_ = db.QueryRow("SELECT COUNT(*) FROM storage_migrations WHERE id = 'projects_json_migrated'").Scan(&migrated)
	if migrated == 0 {
		legacy := loadProjectsFromLegacyJSONLocked()
		if len(legacy) > 0 {
			_ = saveProjectsToDBLocked(db, legacy)
		}
		_, _ = db.Exec("INSERT OR REPLACE INTO storage_migrations (id, applied_at) VALUES ('projects_json_migrated', ?)", time.Now())
	}

	rows, err := db.Query("SELECT id, name, path, pinned, execution_json FROM projects ORDER BY pinned DESC, updated_at ASC")
	if err != nil {
		return nil
	}
	defer rows.Close()

	var projects []*ProjectItem
	for rows.Next() {
		var p ProjectItem
		var pinnedInt int
		var execJSON sql.NullString
		if err := rows.Scan(&p.ID, &p.Name, &p.Path, &pinnedInt, &execJSON); err != nil {
			continue
		}
		p.Pinned = pinnedInt != 0
		if execJSON.Valid && strings.TrimSpace(execJSON.String) != "" {
			var exec ProjectExecution
			if err := json.Unmarshal([]byte(execJSON.String), &exec); err == nil {
				p.Execution = &exec
			}
		}
		projects = append(projects, &p)
	}
	return projects
}

// SaveProjects 原子写回项目清单到 SQLite。
//
// 写盘经 config.GuardedWrite：测试进程若没隔离 AppHome 会直接报错，
// 避免污染用户真实数据。
func SaveProjects(projects []*ProjectItem) error {
	projectsFileMu.Lock()
	defer projectsFileMu.Unlock()

	return config.GuardedWrite("projects.json", func() error {
		db, err := openProjectsDBLocked()
		if err != nil {
			return err
		}
		defer db.Close()

		return saveProjectsToDBLocked(db, projects)
	})
}

// saveProjectsToDBLocked 在事务内原子更新 projects 表
func saveProjectsToDBLocked(db *sql.DB, projects []*ProjectItem) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec("DELETE FROM projects"); err != nil {
		return err
	}

	now := time.Now()
	stmt, err := tx.Prepare("INSERT INTO projects (id, name, path, pinned, execution_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer stmt.Close()

	for i, p := range projects {
		pinnedInt := 0
		if p.Pinned {
			pinnedInt = 1
		}
		var execJSON string
		if p.Execution != nil {
			if data, err := json.Marshal(p.Execution); err == nil {
				execJSON = string(data)
			}
		}
		itemTime := now.Add(time.Duration(i) * time.Millisecond)
		if _, err := stmt.Exec(p.ID, p.Name, p.Path, pinnedInt, execJSON, itemTime, itemTime); err != nil {
			return err
		}
	}

	return tx.Commit()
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
